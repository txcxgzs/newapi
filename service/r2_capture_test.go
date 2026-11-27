package service

import (
	"encoding/json"
	"encoding/xml"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCompactCapturedPayloadAndSSE(t *testing.T) {
	b64Payload := strings.Repeat("QUJDREVGR0hJSktMTU5PUFFSU1RVVldYWVo=", 12)
	reqJSON := `{
		"model": "gpt-4o",
		"messages": [
			{"role": "user", "content": [
				{"type": "text", "text": "describe this"},
				{"type": "image_url", "image_url": {"url": "data:image/png;base64,` + b64Payload + `"}}
			]}
		],
		"extra": {"b64_json": "` + b64Payload + `"}
	}`

	compactedReq, truncated := CompactCapturedPayload([]byte(reqJSON), true, 64*1024)
	assert.False(t, truncated)
	assert.Contains(t, compactedReq, "[media omitted:")
	assert.Contains(t, compactedReq, "[base64 omitted:")
	assert.Less(t, len(compactedReq), 300)

	// Verify multi-chunk OpenAI Chat SSE shrinks down to one structured reply.
	var sseBuilder strings.Builder
	for i := 0; i < 40; i++ {
		sseBuilder.WriteString(`data: {"id":"chatcmpl-1","object":"chat.completion.chunk","model":"gpt-4o","choices":[{"index":0,"delta":{"content":"hello "}}]}` + "\n\n")
	}
	sseBuilder.WriteString(`data: {"id":"chatcmpl-1","object":"chat.completion.chunk","model":"gpt-4o","choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":40,"total_tokens":50}}` + "\n\n")
	sseBuilder.WriteString("data: [DONE]\n\n")

	compactedSSE, ok := CompactSSEPayload([]byte(sseBuilder.String()), 64*1024)
	require.True(t, ok)
	assert.Contains(t, compactedSSE, `"sse_compacted":true`)
	assert.Contains(t, compactedSSE, strings.Repeat("hello ", 40))
	assert.Less(t, len(compactedSSE), 500)

	// Verify Zstd roundtrip compresses well under raw input size.
	archive := CapturedPayloadArchive{
		Version:      1,
		RequestID:    "req-zstd-1",
		Method:       "POST",
		Path:         "/v1/chat/completions",
		Model:        "gpt-4o",
		HTTPStatus:   200,
		IsStream:     true,
		RawBytes:     int64(len(reqJSON) + sseBuilder.Len()),
		RequestBody:  compactedReq,
		ResponseBody: compactedSSE,
		CapturedAt:   time.Now().Unix(),
	}
	zst, err := EncodeR2CaptureArchive(archive)
	require.NoError(t, err)
	assert.Less(t, len(zst), 400)

	decoded, err := DecodeR2CaptureArchive(zst)
	require.NoError(t, err)
	assert.Equal(t, archive.RequestID, decoded.RequestID)
	assert.Equal(t, archive.ResponseBody, decoded.ResponseBody)
}

func TestR2UploadFetchAndRollingBudgetEviction(t *testing.T) {
	prevDB, prevLogDB := model.DB, model.LOG_DB
	prevType, prevLogType := common.MainDatabaseType(), common.LogDatabaseType()
	prevSQLite := common.SQLitePath
	t.Cleanup(func() {
		model.DB, model.LOG_DB = prevDB, prevLogDB
		common.SetDatabaseTypes(prevType, prevLogType)
		common.SQLitePath = prevSQLite
	})

	t.Setenv("SQL_DSN", "")
	t.Setenv("LOG_SQL_DSN", "")
	common.SQLitePath = filepath.Join(t.TempDir(), "r2_capture.db")
	require.NoError(t, model.InitDB())
	sqlDB, err := model.DB.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	model.LOG_DB = model.DB
	common.SetLogDatabaseType(common.MainDatabaseType())
	require.NoError(t, model.DB.AutoMigrate(&model.RelayPayloadCapture{}, &model.Log{}))

	var mu sync.Mutex
	objects := make(map[string][]byte)
	sawSigV4 := false

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.Header.Get("Authorization"), "AWS4-HMAC-SHA256") {
			mu.Lock()
			sawSigV4 = true
			mu.Unlock()
		}
		trimmed := strings.TrimPrefix(r.URL.Path, "/test-bucket")
		key := strings.TrimPrefix(trimmed, "/")

		switch {
		case r.Method == http.MethodHead && key == "":
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodPut && key != "":
			body, _ := io.ReadAll(r.Body)
			mu.Lock()
			objects[key] = body
			mu.Unlock()
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodGet && key != "":
			mu.Lock()
			data, ok := objects[key]
			mu.Unlock()
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(data)
		case r.Method == http.MethodPost && r.URL.RawQuery != "" && strings.HasPrefix(r.URL.RawQuery, "delete"):
			body, _ := io.ReadAll(r.Body)
			var req s3DeleteRequestXML
			require.NoError(t, xml.Unmarshal(body, &req))
			var resp s3DeleteResultXML
			mu.Lock()
			for _, obj := range req.Objects {
				delete(objects, obj.Key)
				resp.Deleted = append(resp.Deleted, struct {
					Key string `xml:"Key"`
				}{Key: obj.Key})
			}
			mu.Unlock()
			w.Header().Set("Content-Type", "application/xml")
			w.WriteHeader(http.StatusOK)
			_ = xml.NewEncoder(w).Encode(resp)
		default:
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer srv.Close()

	setting := operation_setting.R2CaptureSetting{
		Enabled:         true,
		Endpoint:        srv.URL,
		Bucket:          "test-bucket",
		Region:          "auto",
		AccessKeyID:     "AKIA_TEST",
		SecretAccessKey: "SECRET_TEST",
		PathPrefix:      "captures",
		CaptureMode:     operation_setting.R2CaptureModeAll,
		MaxBodyKB:       128,
		MaxStorageMB:    10,
		StripMedia:      true,
		CompactSSE:      true,
	}
	client, err := NewR2S3Client(setting)
	require.NoError(t, err)
	require.NoError(t, client.HeadBucket(t.Context()))

	// Upload one real compressed capture and verify round-trip decode + DB index.
	err = ProcessAndUploadR2Capture(t.Context(), R2CaptureJob{
		RequestID:    "req-live-1",
		UserID:       7,
		TokenID:      12,
		ChannelID:    3,
		ModelName:    "claude-sonnet-4",
		Method:       http.MethodPost,
		Path:         "/v1/messages",
		HTTPStatus:   200,
		ContentType:  "application/json",
		RequestBody:  []byte(`{"model":"claude-sonnet-4","messages":[{"role":"user","content":"hi"}]}`),
		ResponseBody: []byte(`{"id":"msg_1","content":[{"type":"text","text":"hello there"}]}`),
		CapturedAt:   1700000100,
	}, setting, client)
	require.NoError(t, err)
	assert.True(t, sawSigV4)

	rec, err := model.GetRelayPayloadCaptureByRequestID("req-live-1")
	require.NoError(t, err)
	require.NotNil(t, rec)
	zstObj, err := client.GetObject(t.Context(), rec.ObjectKey)
	require.NoError(t, err)
	decoded, err := DecodeR2CaptureArchive(zstObj)
	require.NoError(t, err)
	assert.Contains(t, decoded.RequestBody, `"hi"`)
	assert.Contains(t, decoded.ResponseBody, `"hello there"`)

	// Simulate hitting the 10MB budget with older entries and verify oldest are evicted first.
	for i := 0; i < 4; i++ {
		key := BuildR2ObjectKey("captures", int64(1699990000+i*100), "old-"+string(rune('a'+i)))
		mu.Lock()
		objects[key] = []byte("dummy-zst")
		mu.Unlock()
		require.NoError(t, model.UpsertRelayPayloadCapture(&model.RelayPayloadCapture{
			RequestID:       "old-" + string(rune('a'+i)),
			ObjectKey:       key,
			RawBytes:        5 * 1024 * 1024,
			CompressedBytes: 3 * 1024 * 1024, // 4 * 3MB = 12MB > 10MB budget
			CreatedAt:       int64(1699990000 + i*100),
		}))
	}

	deleted, freed, err := EnforceR2StorageBudget(t.Context(), client, setting, false)
	require.NoError(t, err)
	assert.GreaterOrEqual(t, deleted, 2)
	assert.GreaterOrEqual(t, freed, int64(3*1024*1024))

	stats, err := model.GetRelayPayloadCaptureStats()
	require.NoError(t, err)
	assert.LessOrEqual(t, stats.TotalCompressedBytes, (setting.MaxStorageBytes()*90)/100)

	// Oldest record should be gone while newest real capture remains intact.
	_, err = model.GetRelayPayloadCaptureByRequestID("old-a")
	assert.Error(t, err)
	kept, err := model.GetRelayPayloadCaptureByRequestID("req-live-1")
	require.NoError(t, err)
	assert.Equal(t, "req-live-1", kept.RequestID)

	// Confirm raw JSON helper still marshals stats cleanly.
	_, err = json.Marshal(stats)
	require.NoError(t, err)
}
