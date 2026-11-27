package controller

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func resetR2CaptureStateForControllerTest(t *testing.T, setting operation_setting.R2CaptureSetting) {
	t.Helper()
	prevSetting := operation_setting.GetR2CaptureSetting()
	prevOptionMap := maps.Clone(common.OptionMap)
	if common.OptionMap == nil {
		common.OptionMap = map[string]string{}
	}

	apply := func(s operation_setting.R2CaptureSetting) {
		cfg := config.GlobalConfig.Get("r2_capture")
		if ptr, ok := cfg.(*operation_setting.R2CaptureSetting); ok && ptr != nil {
			*ptr = s
		}
	}
	apply(setting)

	t.Cleanup(func() {
		apply(prevSetting)
		common.OptionMap = prevOptionMap
	})
}

func TestR2CaptureOptionsSecretMaskingAndValidation(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, _ := newAuditTestDatabase(t, "sqlite", "")
	useLogExportDatabases(t, db, db, common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	require.NoError(t, db.AutoMigrate(&model.Option{}, &model.SystemTask{}, &model.AuditLog{}, &model.User{}))
	resetR2CaptureStateForControllerTest(t, operation_setting.R2CaptureSetting{
		Region:       "auto",
		PathPrefix:   "relay-captures",
		CaptureMode:  operation_setting.R2CaptureModeAll,
		MaxBodyKB:    128,
		MaxStorageMB: 1024,
	})

	common.OptionMap["r2_capture.endpoint"] = "https://acct.r2.cloudflarestorage.com"
	common.OptionMap["r2_capture.bucket"] = "captures"
	common.OptionMap["r2_capture.access_key_id"] = "ak-test"
	common.OptionMap["r2_capture.secret_access_key"] = "super-secret-value"

	// GetOptions must hide r2_capture.secret_access_key and expose secret_configured=true.
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/option/", nil)
	GetOptions(c)
	require.Equal(t, http.StatusOK, rec.Code)

	var optResp struct {
		Success bool           `json:"success"`
		Data    []model.Option `json:"data"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &optResp))
	require.True(t, optResp.Success)
	foundMap := make(map[string]string, len(optResp.Data))
	for _, item := range optResp.Data {
		foundMap[item.Key] = item.Value
	}
	assert.NotContains(t, foundMap, "r2_capture.secret_access_key")
	assert.NotContains(t, rec.Body.String(), "super-secret-value")
	assert.Equal(t, "true", foundMap["r2_capture.secret_configured"])

	// Enabling r2_capture.enabled when credentials are incomplete must fail.
	updateRec := httptest.NewRecorder()
	uc, _ := gin.CreateTestContext(updateRec)
	uc.Request = httptest.NewRequest(http.MethodPut, "/api/option/", strings.NewReader(`{"key":"r2_capture.enabled","value":"true"}`))
	uc.Request.Header.Set("Content-Type", "application/json")
	UpdateOption(uc)
	require.Equal(t, http.StatusOK, updateRec.Code)
	var errResp struct {
		Success bool   `json:"success"`
		Message string `json:"message"`
	}
	require.NoError(t, json.Unmarshal(updateRec.Body.Bytes(), &errResp))
	assert.False(t, errResp.Success)

	// Invalid max_storage_mb must be rejected.
	badStorageRec := httptest.NewRecorder()
	bc, _ := gin.CreateTestContext(badStorageRec)
	bc.Request = httptest.NewRequest(http.MethodPut, "/api/option/", strings.NewReader(`{"key":"r2_capture.max_storage_mb","value":"1"}`))
	bc.Request.Header.Set("Content-Type", "application/json")
	UpdateOption(bc)
	require.NoError(t, json.Unmarshal(badStorageRec.Body.Bytes(), &errResp))
	assert.False(t, errResp.Success)
}

func TestR2CaptureControllerEndpoints(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, _ := newAuditTestDatabase(t, "sqlite", "")
	useLogExportDatabases(t, db, db, common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	require.NoError(t, db.AutoMigrate(&model.Option{}, &model.Log{}, &model.RelayPayloadCapture{}, &model.SystemTask{}, &model.AuditLog{}, &model.User{}))

	var mu sync.Mutex
	objects := map[string][]byte{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := strings.TrimPrefix(r.URL.Path, "/my-bucket")
		key = strings.TrimPrefix(key, "/")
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
		case r.Method == http.MethodPost && r.URL.RawQuery == "delete=":
			raw, _ := io.ReadAll(r.Body)
			var req struct {
				Objects []struct {
					Key string `xml:"Key"`
				} `xml:"Object"`
			}
			_ = xml.Unmarshal(raw, &req)
			type deletedItem struct {
				Key string `xml:"Key"`
			}
			type delResult struct {
				XMLName xml.Name      `xml:"DeleteResult"`
				Deleted []deletedItem `xml:"Deleted"`
			}
			resp := delResult{}
			mu.Lock()
			for _, obj := range req.Objects {
				delete(objects, obj.Key)
				resp.Deleted = append(resp.Deleted, deletedItem{Key: obj.Key})
			}
			mu.Unlock()
			w.Header().Set("Content-Type", "application/xml")
			_ = xml.NewEncoder(w).Encode(resp)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	cfg := operation_setting.R2CaptureSetting{
		Enabled:         true,
		Endpoint:        server.URL,
		Bucket:          "my-bucket",
		Region:          "auto",
		AccessKeyID:     "ak",
		SecretAccessKey: "sk",
		PathPrefix:      "relay-captures",
		CaptureMode:     operation_setting.R2CaptureModeAll,
		MaxBodyKB:       128,
		MaxStorageMB:    10,
		StripMedia:      true,
		CompactSSE:      true,
	}
	resetR2CaptureStateForControllerTest(t, cfg)

	// Upload one sample capture & seed Log row.
	archive := service.CapturedPayloadArchive{
		Version:      1,
		RequestID:    "req-ctrl-1",
		Method:       http.MethodPost,
		Path:         "/v1/chat/completions",
		Model:        "gpt-4o",
		HTTPStatus:   200,
		RequestBody:  `{"model":"gpt-4o","messages":[{"role":"user","content":"hi"}]}`,
		ResponseBody: `{"choices":[{"message":{"content":"hello"}}]}`,
		RawBytes:     120,
		CapturedAt:   time.Now().Unix(),
	}
	zst, err := service.EncodeR2CaptureArchive(archive)
	require.NoError(t, err)
	key := "relay-captures/2026/11/27/req-ctrl-1.json.zst"
	objects[key] = zst

	logRow := model.Log{
		UserId:    1,
		Username:  "root",
		CreatedAt: time.Now().Unix(),
		Type:      model.LogTypeConsume,
		ModelName: "gpt-4o",
		RequestId: "req-ctrl-1",
	}
	require.NoError(t, db.Create(&logRow).Error)
	require.NoError(t, model.UpsertRelayPayloadCapture(&model.RelayPayloadCapture{
		RequestID:       "req-ctrl-1",
		UserID:          1,
		ModelName:       "gpt-4o",
		HTTPStatus:      200,
		ObjectKey:       key,
		RawBytes:        120,
		CompressedBytes: int64(len(zst)),
		CreatedAt:       logRow.CreatedAt,
	}))

	// 1. Fetch by log_id
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/log/capture?log_id=1", nil)
	GetLogPayloadCapture(c)
	require.Equal(t, http.StatusOK, rec.Code)
	var captureResp struct {
		Success bool `json:"success"`
		Data    struct {
			Found   bool                           `json:"found"`
			Archive service.CapturedPayloadArchive `json:"archive"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &captureResp))
	assert.True(t, captureResp.Success)
	assert.True(t, captureResp.Data.Found)
	assert.Equal(t, "req-ctrl-1", captureResp.Data.Archive.RequestID)
	assert.Contains(t, captureResp.Data.Archive.ResponseBody, "hello")

	// 2. Missing request_id returns found=false cleanly
	missRec := httptest.NewRecorder()
	mc, _ := gin.CreateTestContext(missRec)
	mc.Request = httptest.NewRequest(http.MethodGet, "/api/log/capture?request_id=does-not-exist", nil)
	GetLogPayloadCapture(mc)
	require.NoError(t, json.Unmarshal(missRec.Body.Bytes(), &captureResp))
	assert.True(t, captureResp.Success)
	assert.False(t, captureResp.Data.Found)

	// 3. Stats & connection test
	statsRec := httptest.NewRecorder()
	sc, _ := gin.CreateTestContext(statsRec)
	sc.Request = httptest.NewRequest(http.MethodGet, "/api/option/r2_capture/stats", nil)
	GetR2CaptureStats(sc)
	var statsResp struct {
		Success bool `json:"success"`
		Data    struct {
			ObjectCount          int64 `json:"object_count"`
			TotalCompressedBytes int64 `json:"total_compressed_bytes"`
			Ready                bool  `json:"ready"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(statsRec.Body.Bytes(), &statsResp))
	assert.True(t, statsResp.Success)
	assert.Equal(t, int64(1), statsResp.Data.ObjectCount)
	assert.True(t, statsResp.Data.Ready)

	testRec := httptest.NewRecorder()
	tc, _ := gin.CreateTestContext(testRec)
	tc.Request = httptest.NewRequest(http.MethodPost, "/api/option/r2_capture/test", bytes.NewReader([]byte(`{}`)))
	TestR2CaptureConnection(tc)
	var testResp struct {
		Success bool `json:"success"`
	}
	require.NoError(t, json.Unmarshal(testRec.Body.Bytes(), &testResp))
	assert.True(t, testResp.Success)

	// 4. Purge all
	pruneRec := httptest.NewRecorder()
	pc, _ := gin.CreateTestContext(pruneRec)
	pc.Request = httptest.NewRequest(http.MethodPost, "/api/option/r2_capture/prune?mode=all", nil)
	PruneR2CaptureStorage(pc)
	var pruneResp struct {
		Success bool `json:"success"`
		Data    struct {
			Deleted int `json:"deleted"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(pruneRec.Body.Bytes(), &pruneResp))
	assert.True(t, pruneResp.Success)
	assert.Equal(t, 1, pruneResp.Data.Deleted)
	assert.Empty(t, objects)
}
