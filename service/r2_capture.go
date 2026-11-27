package service

import (
	"bufio"
	"bytes"
	"context"
	"crypto/md5"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/aws/aws-sdk-go-v2/aws"
	v4 "github.com/aws/aws-sdk-go-v2/aws/signer/v4"
	"github.com/gin-gonic/gin"
	"github.com/klauspost/compress/zstd"
)

const (
	emptyPayloadSHA256   = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
	r2CaptureQueueCap    = 1024
	r2CaptureMaxRawSSE   = 4 * 1024 * 1024
	r2RollingBatchLimit  = 500
	r2DeleteBatchLimit   = 1000
	r2PruneLowWatermarkP = 90
)

var (
	r2ZstdEncoderOnce sync.Once
	r2ZstdEncoder     *zstd.Encoder
	r2ZstdDecoderOnce sync.Once
	r2ZstdDecoder     *zstd.Decoder

	r2WorkerOnce   sync.Once
	r2CaptureQueue = make(chan R2CaptureJob, r2CaptureQueueCap)
	r2DroppedCount atomic.Int64
	r2PruneMu      sync.Mutex
	r2UploadTicker atomic.Int64
)

func getR2ZstdEncoder() *zstd.Encoder {
	r2ZstdEncoderOnce.Do(func() {
		enc, err := zstd.NewWriter(nil, zstd.WithEncoderLevel(zstd.SpeedBestCompression))
		if err == nil {
			r2ZstdEncoder = enc
		}
	})
	return r2ZstdEncoder
}

func getR2ZstdDecoder() *zstd.Decoder {
	r2ZstdDecoderOnce.Do(func() {
		dec, err := zstd.NewReader(nil)
		if err == nil {
			r2ZstdDecoder = dec
		}
	})
	return r2ZstdDecoder
}

// CapturedPayloadArchive is the compact JSON document compressed with Zstd
// and stored as <prefix>/YYYY/MM/DD/<request_id>.json.zst in Cloudflare R2.
type CapturedPayloadArchive struct {
	Version      int    `json:"v"`
	RequestID    string `json:"request_id"`
	Method       string `json:"method"`
	Path         string `json:"path"`
	Model        string `json:"model,omitempty"`
	HTTPStatus   int    `json:"http_status"`
	ContentType  string `json:"content_type,omitempty"`
	IsStream     bool   `json:"is_stream,omitempty"`
	Truncated    bool   `json:"truncated,omitempty"`
	RawBytes     int64  `json:"raw_bytes"`
	RequestBody  string `json:"request_body,omitempty"`
	ResponseBody string `json:"response_body,omitempty"`
	CapturedAt   int64  `json:"captured_at"`
}

// R2CaptureJob carries bounded raw request/response bytes off the hot path.
type R2CaptureJob struct {
	RequestID    string
	UserID       int
	TokenID      int
	ChannelID    int
	ModelName    string
	Method       string
	Path         string
	HTTPStatus   int
	ContentType  string
	IsStream     bool
	RequestBody  []byte
	ResponseBody []byte
	Truncated    bool
	CapturedAt   int64
}

// CaptureResponseWriter mirrors outgoing response status & bounded bytes
// synchronously without delaying client writes or flushing.
type CaptureResponseWriter struct {
	gin.ResponseWriter
	mu         sync.Mutex
	buf        bytes.Buffer
	limit      int
	totalBytes int64
	truncated  bool
	statusCode int
}

func NewCaptureResponseWriter(w gin.ResponseWriter, limit int) *CaptureResponseWriter {
	if limit <= 0 {
		limit = 512 * 1024
	}
	return &CaptureResponseWriter{
		ResponseWriter: w,
		limit:          limit,
		statusCode:     http.StatusOK,
	}
}

func (w *CaptureResponseWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

func (w *CaptureResponseWriter) WriteHeader(code int) {
	w.mu.Lock()
	w.statusCode = code
	w.mu.Unlock()
	w.ResponseWriter.WriteHeader(code)
}

func (w *CaptureResponseWriter) recordBytes(p []byte) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.totalBytes += int64(len(p))
	remaining := w.limit - w.buf.Len()
	if remaining <= 0 {
		w.truncated = true
		return
	}
	if len(p) > remaining {
		_, _ = w.buf.Write(p[:remaining])
		w.truncated = true
		return
	}
	_, _ = w.buf.Write(p)
}

func (w *CaptureResponseWriter) Write(p []byte) (int, error) {
	w.recordBytes(p)
	return w.ResponseWriter.Write(p)
}

func (w *CaptureResponseWriter) WriteString(s string) (int, error) {
	w.recordBytes([]byte(s))
	return w.ResponseWriter.WriteString(s)
}

func (w *CaptureResponseWriter) Flush() {
	if flusher, ok := w.ResponseWriter.(http.Flusher); ok {
		flusher.Flush()
	}
}

func (w *CaptureResponseWriter) FlushError() error {
	var cur http.ResponseWriter = w.ResponseWriter
	for cur != nil {
		if fe, ok := cur.(interface{ FlushError() error }); ok {
			return fe.FlushError()
		}
		unwrap, ok := cur.(interface{ Unwrap() http.ResponseWriter })
		if !ok {
			break
		}
		cur = unwrap.Unwrap()
	}
	w.Flush()
	return nil
}

func (w *CaptureResponseWriter) Snapshot() (statusCode int, body []byte, totalBytes int64, truncated bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	status := w.statusCode
	if s := w.ResponseWriter.Status(); s > 0 {
		status = s
	}
	copied := append([]byte(nil), w.buf.Bytes()...)
	return status, copied, w.totalBytes, w.truncated
}

// ShouldAttachR2Capture returns true when R2 capture is configured and might
// archive the finished request (including errors_only, which decides at completion).
func ShouldAttachR2Capture(userID int, tokenID int) bool {
	s := operation_setting.GetR2CaptureSetting()
	if !s.IsReady() {
		return false
	}
	if s.CaptureMode == operation_setting.R2CaptureModeTargeted {
		// Wait for channel selection too if targeted channels exist; attaching
		// wrapper is zero-cost up to bounded memory limit.
		return true
	}
	return s.MatchesPreAttempt(userID, tokenID, 0)
}

// ComputeR2CaptureBufferLimit calculates the raw response buffer limit so SSE
// streams have enough headroom to reassemble full assistant text before
// CompactSSEPayload collapses them to ~1-3 KB.
func ComputeR2CaptureBufferLimit(setting operation_setting.R2CaptureSetting) int {
	base := setting.MaxBodyBytes()
	if setting.CompactSSE {
		sseHeadroom := base * 8
		if sseHeadroom < 512*1024 {
			sseHeadroom = 512 * 1024
		}
		if sseHeadroom > r2CaptureMaxRawSSE {
			sseHeadroom = r2CaptureMaxRawSSE
		}
		return sseHeadroom
	}
	return base
}

func StartR2CaptureWorker() {
	r2WorkerOnce.Do(func() {
		go runR2CaptureWorkerLoop()
	})
}

func runR2CaptureWorkerLoop() {
	ticker := time.NewTicker(60 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case job := <-r2CaptureQueue:
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			_ = ProcessAndUploadR2Capture(ctx, job, operation_setting.GetR2CaptureSetting(), nil)
			cancel()
		case <-ticker.C:
			setting := operation_setting.GetR2CaptureSetting()
			if !setting.IsReady() {
				continue
			}
			client, err := NewR2S3Client(setting)
			if err != nil {
				continue
			}
			ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
			_, _, _ = EnforceR2StorageBudget(ctx, client, setting, false)
			cancel()
		}
	}
}

// EnqueueR2Capture pushes a completed request/response capture asynchronously
// and drops cleanly if the queue is full so proxy latency is never impacted.
func EnqueueR2Capture(c *gin.Context, writer *CaptureResponseWriter, channelID int, modelName string, isStream bool) {
	if c == nil || writer == nil {
		return
	}
	requestID := strings.TrimSpace(c.GetString(common.RequestIdKey))
	if requestID == "" {
		return
	}
	userID := common.GetContextKeyInt(c, constant.ContextKeyUserId)
	tokenID := common.GetContextKeyInt(c, constant.ContextKeyTokenId)
	if channelID <= 0 {
		channelID = common.GetContextKeyInt(c, constant.ContextKeyChannelId)
	}
	if modelName == "" {
		modelName = common.GetContextKeyString(c, constant.ContextKeyOriginalModel)
	}

	statusCode, respBytes, _, respTruncated := writer.Snapshot()
	setting := operation_setting.GetR2CaptureSetting()
	if !setting.MatchesFinalOutcome(userID, tokenID, channelID, statusCode) {
		return
	}

	var reqBytes []byte
	reqTruncated := false
	if storage, err := common.GetBodyStorage(c); err == nil && storage != nil {
		if rawReq, readErr := storage.Bytes(); readErr == nil && len(rawReq) > 0 {
			limit := setting.MaxBodyBytes() * 4
			if limit < 512*1024 {
				limit = 512 * 1024
			}
			if len(rawReq) > limit {
				reqBytes = append([]byte(nil), rawReq[:limit]...)
				reqTruncated = true
			} else {
				reqBytes = append([]byte(nil), rawReq...)
			}
		}
	}

	contentType := writer.Header().Get("Content-Type")
	isSSE := isStream || strings.Contains(strings.ToLower(contentType), "text/event-stream")

	StartR2CaptureWorker()
	job := R2CaptureJob{
		RequestID:    requestID,
		UserID:       userID,
		TokenID:      tokenID,
		ChannelID:    channelID,
		ModelName:    modelName,
		Method:       c.Request.Method,
		Path:         c.Request.URL.Path,
		HTTPStatus:   statusCode,
		ContentType:  contentType,
		IsStream:     isSSE,
		RequestBody:  reqBytes,
		ResponseBody: respBytes,
		Truncated:    reqTruncated || respTruncated,
		CapturedAt:   time.Now().Unix(),
	}
	select {
	case r2CaptureQueue <- job:
	default:
		r2DroppedCount.Add(1)
	}
}

// BuildCompactedArchive prepares the minimal archive & stats before Zstd compression.
func BuildCompactedArchive(job R2CaptureJob, setting operation_setting.R2CaptureSetting) CapturedPayloadArchive {
	maxBody := setting.MaxBodyBytes()
	reqCompacted, reqCut := CompactCapturedPayload(job.RequestBody, setting.StripMedia, maxBody)

	var respCompacted string
	var respCut bool
	if setting.CompactSSE && (job.IsStream || strings.Contains(strings.ToLower(job.ContentType), "text/event-stream")) {
		if sseText, ok := CompactSSEPayload(job.ResponseBody, maxBody); ok {
			respCompacted = sseText
			respCut = len(respCompacted) >= maxBody
		}
	}
	if respCompacted == "" {
		respCompacted, respCut = CompactCapturedPayload(job.ResponseBody, setting.StripMedia, maxBody)
	}

	rawBytes := int64(len(job.RequestBody) + len(job.ResponseBody))
	if rawBytes == 0 {
		rawBytes = int64(len(reqCompacted) + len(respCompacted))
	}

	return CapturedPayloadArchive{
		Version:      1,
		RequestID:    job.RequestID,
		Method:       job.Method,
		Path:         job.Path,
		Model:        job.ModelName,
		HTTPStatus:   job.HTTPStatus,
		ContentType:  job.ContentType,
		IsStream:     job.IsStream,
		Truncated:    job.Truncated || reqCut || respCut,
		RawBytes:     rawBytes,
		RequestBody:  reqCompacted,
		ResponseBody: respCompacted,
		CapturedAt:   job.CapturedAt,
	}
}

// ProcessAndUploadR2Capture compacts, Zstd-compresses, uploads to R2, indexes in
// DB, and enforces the rolling storage budget.
func ProcessAndUploadR2Capture(ctx context.Context, job R2CaptureJob, setting operation_setting.R2CaptureSetting, client *R2S3Client) error {
	if !setting.IsReady() || job.RequestID == "" {
		return nil
	}
	if client == nil {
		var err error
		client, err = NewR2S3Client(setting)
		if err != nil {
			return err
		}
	}

	archive := BuildCompactedArchive(job, setting)
	compressed, err := EncodeR2CaptureArchive(archive)
	if err != nil {
		return err
	}

	ts := job.CapturedAt
	if ts <= 0 {
		ts = time.Now().Unix()
	}
	objectKey := BuildR2ObjectKey(setting.PathPrefix, ts, job.RequestID)
	if err := client.PutObject(ctx, objectKey, compressed, "application/zstd"); err != nil {
		return err
	}

	record := &model.RelayPayloadCapture{
		RequestID:       job.RequestID,
		UserID:          job.UserID,
		TokenID:         job.TokenID,
		ChannelID:       job.ChannelID,
		ModelName:       truncateUTF8String(job.ModelName, 128),
		HTTPStatus:      job.HTTPStatus,
		IsStream:        job.IsStream,
		ObjectKey:       truncateUTF8String(objectKey, 255),
		RawBytes:        archive.RawBytes,
		CompressedBytes: int64(len(compressed)),
		Truncated:       archive.Truncated,
		CreatedAt:       ts,
	}
	if err := model.UpsertRelayPayloadCapture(record); err != nil {
		return err
	}

	// Check rolling budget every 5 uploads or immediately for large archives.
	if len(compressed) >= 64*1024 || r2UploadTicker.Add(1)%5 == 0 {
		_, _, _ = EnforceR2StorageBudget(ctx, client, setting, false)
	}
	return nil
}

func BuildR2ObjectKey(prefix string, unixSec int64, requestID string) string {
	t := time.Unix(unixSec, 0).UTC()
	safeReq := strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			return r
		}
		return '_'
	}, requestID)
	datePath := fmt.Sprintf("%04d/%02d/%02d/%s.json.zst", t.Year(), t.Month(), t.Day(), safeReq)
	cleanPrefix := strings.Trim(strings.TrimSpace(prefix), "/")
	if cleanPrefix == "" {
		return datePath
	}
	return cleanPrefix + "/" + datePath
}

// EncodeR2CaptureArchive serializes and Zstd-compresses archive at best compression.
func EncodeR2CaptureArchive(archive CapturedPayloadArchive) ([]byte, error) {
	raw, err := json.Marshal(archive)
	if err != nil {
		return nil, err
	}
	enc := getR2ZstdEncoder()
	if enc == nil {
		return nil, errors.New("zstd encoder unavailable")
	}
	return enc.EncodeAll(raw, make([]byte, 0, len(raw)/2)), nil
}

// DecodeR2CaptureArchive decompresses a Zstd payload object back to CapturedPayloadArchive.
func DecodeR2CaptureArchive(zstBytes []byte) (*CapturedPayloadArchive, error) {
	dec := getR2ZstdDecoder()
	if dec == nil {
		return nil, errors.New("zstd decoder unavailable")
	}
	raw, err := dec.DecodeAll(zstBytes, nil)
	if err != nil {
		return nil, err
	}
	var archive CapturedPayloadArchive
	if err := json.Unmarshal(raw, &archive); err != nil {
		return nil, err
	}
	return &archive, nil
}

// CompactCapturedPayload strips heavy base64 media payloads (when stripMedia is
// true), removes redundant JSON whitespace, and bounds output to maxBytes.
func CompactCapturedPayload(raw []byte, stripMedia bool, maxBytes int) (string, bool) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return "", false
	}

	if stripMedia && (trimmed[0] == '{' || trimmed[0] == '[') {
		var parsed any
		if err := json.Unmarshal(trimmed, &parsed); err == nil {
			stripped := stripBase64MediaInValue("", parsed)
			if reEncoded, mErr := json.Marshal(stripped); mErr == nil {
				trimmed = reEncoded
			}
		}
	} else if trimmed[0] == '{' || trimmed[0] == '[' {
		var compactBuf bytes.Buffer
		if err := json.Compact(&compactBuf, trimmed); err == nil {
			trimmed = compactBuf.Bytes()
		}
	}

	if maxBytes <= 0 || len(trimmed) <= maxBytes {
		return string(trimmed), false
	}
	return truncateUTF8String(string(trimmed), maxBytes), true
}

func stripBase64MediaInValue(fieldName string, val any) any {
	switch v := val.(type) {
	case map[string]any:
		out := make(map[string]any, len(v))
		for k, item := range v {
			out[k] = stripBase64MediaInValue(k, item)
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, item := range v {
			out[i] = stripBase64MediaInValue(fieldName, item)
		}
		return out
	case string:
		if strings.HasPrefix(v, "data:") {
			if idx := strings.Index(v, ";base64,"); idx > 0 && len(v)-idx > 128 {
				return fmt.Sprintf("[media omitted: %d bytes]", len(v)-idx-8)
			}
		}
		lowerKey := strings.ToLower(fieldName)
		if (lowerKey == "b64_json" || lowerKey == "data" || lowerKey == "image_base64") && len(v) > 256 && looksLikeBase64(v) {
			return fmt.Sprintf("[base64 omitted: %d chars]", len(v))
		}
		return v
	default:
		return val
	}
}

func looksLikeBase64(s string) bool {
	if len(s) < 64 {
		return false
	}
	sample := s
	if len(sample) > 256 {
		sample = sample[:256]
	}
	for i := 0; i < len(sample); i++ {
		c := sample[i]
		if (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '+' || c == '/' || c == '=' || c == '-' || c == '_' {
			continue
		}
		return false
	}
	return true
}

type compactedSSEPayload struct {
	SSECompacted bool                   `json:"sse_compacted"`
	Model        string                 `json:"model,omitempty"`
	Text         string                 `json:"text,omitempty"`
	Reasoning    string                 `json:"reasoning,omitempty"`
	ToolCalls    []compactedSSEToolCall `json:"tool_calls,omitempty"`
	FinishReason string                 `json:"finish_reason,omitempty"`
	Usage        any                    `json:"usage,omitempty"`
	Error        any                    `json:"error,omitempty"`
}

type compactedSSEToolCall struct {
	ID        string `json:"id,omitempty"`
	Name      string `json:"name,omitempty"`
	Arguments string `json:"arguments,omitempty"`
}

// CompactSSEPayload collapses verbose multi-frame SSE streams (OpenAI Chat,
// OpenAI Responses, Claude Messages, Gemini) into a compact structured summary.
func CompactSSEPayload(raw []byte, maxBytes int) (string, bool) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return "", false
	}

	var textBuf strings.Builder
	var reasoningBuf strings.Builder
	var summary compactedSSEPayload
	summary.SSECompacted = true
	toolOrder := make([]string, 0)
	toolMap := make(map[string]*compactedSSEToolCall)
	sawAnyFrame := false

	scanner := bufio.NewScanner(bytes.NewReader(raw))
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if payload == "" || payload == "[DONE]" {
			continue
		}
		var chunk map[string]any
		if err := json.Unmarshal([]byte(payload), &chunk); err != nil {
			continue
		}
		sawAnyFrame = true

		if m, ok := chunk["model"].(string); ok && m != "" && summary.Model == "" {
			summary.Model = m
		}
		if u, ok := chunk["usage"]; ok && u != nil {
			summary.Usage = u
		}
		if u, ok := chunk["usageMetadata"]; ok && u != nil {
			summary.Usage = u
		}
		if errObj, ok := chunk["error"]; ok && errObj != nil {
			summary.Error = errObj
		}

		// 1. OpenAI Chat Completions delta
		if choices, ok := chunk["choices"].([]any); ok {
			for _, item := range choices {
				ch, ok := item.(map[string]any)
				if !ok {
					continue
				}
				if fr, ok := ch["finish_reason"].(string); ok && fr != "" {
					summary.FinishReason = fr
				}
				if delta, ok := ch["delta"].(map[string]any); ok {
					if c, ok := delta["content"].(string); ok {
						textBuf.WriteString(c)
					}
					if rc, ok := delta["reasoning_content"].(string); ok {
						reasoningBuf.WriteString(rc)
					} else if r, ok := delta["reasoning"].(string); ok {
						reasoningBuf.WriteString(r)
					}
					if tcs, ok := delta["tool_calls"].([]any); ok {
						for _, tcAny := range tcs {
							tc, ok := tcAny.(map[string]any)
							if !ok {
								continue
							}
							key := fmt.Sprintf("idx_%v", tc["index"])
							entry, exists := toolMap[key]
							if !exists {
								entry = &compactedSSEToolCall{}
								toolMap[key] = entry
								toolOrder = append(toolOrder, key)
							}
							if id, ok := tc["id"].(string); ok && id != "" {
								entry.ID = id
							}
							if fn, ok := tc["function"].(map[string]any); ok {
								if n, ok := fn["name"].(string); ok && n != "" {
									entry.Name += n
								}
								if args, ok := fn["arguments"].(string); ok {
									entry.Arguments += args
								}
							}
						}
					}
				}
			}
		}

		// 2. OpenAI Responses SSE
		if evType, ok := chunk["type"].(string); ok {
			switch evType {
			case "response.output_text.delta":
				if d, ok := chunk["delta"].(string); ok {
					textBuf.WriteString(d)
				}
			case "response.reasoning_summary_text.delta", "response.reasoning_text.delta":
				if d, ok := chunk["delta"].(string); ok {
					reasoningBuf.WriteString(d)
				}
			case "response.completed":
				if respObj, ok := chunk["response"].(map[string]any); ok {
					if m, ok := respObj["model"].(string); ok && m != "" {
						summary.Model = m
					}
					if u, ok := respObj["usage"]; ok && u != nil {
						summary.Usage = u
					}
				}
			case "message_start":
				if msg, ok := chunk["message"].(map[string]any); ok {
					if m, ok := msg["model"].(string); ok && m != "" {
						summary.Model = m
					}
				}
			case "content_block_delta":
				if delta, ok := chunk["delta"].(map[string]any); ok {
					if t, ok := delta["text"].(string); ok {
						textBuf.WriteString(t)
					}
					if th, ok := delta["thinking"].(string); ok {
						reasoningBuf.WriteString(th)
					}
					if pj, ok := delta["partial_json"].(string); ok && len(toolOrder) > 0 {
						lastKey := toolOrder[len(toolOrder)-1]
						toolMap[lastKey].Arguments += pj
					}
				}
			case "content_block_start":
				if cb, ok := chunk["content_block"].(map[string]any); ok && cb["type"] == "tool_use" {
					key := fmt.Sprintf("claude_%v_%d", cb["id"], len(toolOrder))
					id, _ := cb["id"].(string)
					name, _ := cb["name"].(string)
					toolMap[key] = &compactedSSEToolCall{ID: id, Name: name}
					toolOrder = append(toolOrder, key)
				}
			case "message_delta":
				if delta, ok := chunk["delta"].(map[string]any); ok {
					if sr, ok := delta["stop_reason"].(string); ok && sr != "" {
						summary.FinishReason = sr
					}
				}
			}
		}

		// 3. Gemini SSE
		if candidates, ok := chunk["candidates"].([]any); ok {
			for _, candAny := range candidates {
				cand, ok := candAny.(map[string]any)
				if !ok {
					continue
				}
				if fr, ok := cand["finishReason"].(string); ok && fr != "" {
					summary.FinishReason = fr
				}
				if contentObj, ok := cand["content"].(map[string]any); ok {
					if parts, ok := contentObj["parts"].([]any); ok {
						for _, pAny := range parts {
							part, ok := pAny.(map[string]any)
							if !ok {
								continue
							}
							if txt, ok := part["text"].(string); ok {
								textBuf.WriteString(txt)
							}
						}
					}
				}
			}
		}
	}

	if !sawAnyFrame {
		return "", false
	}
	summary.Text = textBuf.String()
	summary.Reasoning = reasoningBuf.String()
	for _, key := range toolOrder {
		summary.ToolCalls = append(summary.ToolCalls, *toolMap[key])
	}
	if summary.Text == "" && summary.Reasoning == "" && len(summary.ToolCalls) == 0 && summary.Error == nil {
		return "", false
	}

	encoded, err := json.Marshal(summary)
	if err != nil {
		return "", false
	}
	if maxBytes > 0 && len(encoded) > maxBytes {
		summary.Text = truncateUTF8String(summary.Text, maxBytes/2)
		summary.Reasoning = truncateUTF8String(summary.Reasoning, maxBytes/4)
		encoded, err = json.Marshal(summary)
		if err != nil || len(encoded) > maxBytes {
			return truncateUTF8String(string(encoded), maxBytes), true
		}
	}
	return string(encoded), true
}

func truncateUTF8String(s string, maxBytes int) string {
	if maxBytes <= 0 || len(s) <= maxBytes {
		return s
	}
	for maxBytes > 0 && !utf8.ValidString(s[:maxBytes]) {
		maxBytes--
	}
	return s[:maxBytes]
}

// EnforceR2StorageBudget deletes the oldest R2 archive objects and their index
// rows until total compressed bytes fits within MaxStorageBytes (at 90% low watermark).
func EnforceR2StorageBudget(ctx context.Context, client *R2S3Client, setting operation_setting.R2CaptureSetting, force bool) (int, int64, error) {
	if !setting.IsReady() && !force {
		return 0, 0, nil
	}
	r2PruneMu.Lock()
	defer r2PruneMu.Unlock()

	if client == nil {
		var err error
		client, err = NewR2S3Client(setting)
		if err != nil {
			return 0, 0, err
		}
	}

	stats, err := model.GetRelayPayloadCaptureStats()
	if err != nil {
		return 0, 0, err
	}
	budget := setting.MaxStorageBytes()
	if stats.TotalCompressedBytes <= budget && !force {
		return 0, 0, nil
	}

	target := (budget * r2PruneLowWatermarkP) / 100
	if force && stats.TotalCompressedBytes <= budget {
		target = budget
	}

	totalDeleted := 0
	var totalFreed int64
	remaining := stats.TotalCompressedBytes

	for remaining > target {
		batch, listErr := model.ListOldestRelayPayloadCaptures(r2RollingBatchLimit)
		if listErr != nil {
			return totalDeleted, totalFreed, listErr
		}
		if len(batch) == 0 {
			break
		}

		needToFree := remaining - target
		selected := make([]model.RelayPayloadCapture, 0, len(batch))
		var plannedFree int64
		for _, item := range batch {
			selected = append(selected, item)
			plannedFree += item.CompressedBytes
			if plannedFree >= needToFree && len(selected) >= 10 {
				break
			}
		}

		deletedIDs, freed, delErr := deleteCapturedBatch(ctx, client, selected)
		if len(deletedIDs) > 0 {
			if dbErr := model.DeleteRelayPayloadCapturesByIDs(deletedIDs); dbErr != nil {
				return totalDeleted, totalFreed, dbErr
			}
			totalDeleted += len(deletedIDs)
			totalFreed += freed
			remaining -= freed
		}
		if delErr != nil {
			return totalDeleted, totalFreed, delErr
		}
		if len(deletedIDs) == 0 {
			break
		}
	}
	return totalDeleted, totalFreed, nil
}

// PurgeAllR2Captures removes all archived R2 objects and clears index rows.
func PurgeAllR2Captures(ctx context.Context, client *R2S3Client, setting operation_setting.R2CaptureSetting) (int, int64, error) {
	r2PruneMu.Lock()
	defer r2PruneMu.Unlock()

	if client == nil {
		var err error
		client, err = NewR2S3Client(setting)
		if err != nil {
			return 0, 0, err
		}
	}

	totalDeleted := 0
	var totalFreed int64
	for {
		batch, err := model.ListOldestRelayPayloadCaptures(r2RollingBatchLimit)
		if err != nil {
			return totalDeleted, totalFreed, err
		}
		if len(batch) == 0 {
			break
		}
		deletedIDs, freed, delErr := deleteCapturedBatch(ctx, client, batch)
		if len(deletedIDs) > 0 {
			if dbErr := model.DeleteRelayPayloadCapturesByIDs(deletedIDs); dbErr != nil {
				return totalDeleted, totalFreed, dbErr
			}
			totalDeleted += len(deletedIDs)
			totalFreed += freed
		}
		if delErr != nil {
			return totalDeleted, totalFreed, delErr
		}
		if len(deletedIDs) == 0 {
			break
		}
	}
	return totalDeleted, totalFreed, nil
}

func deleteCapturedBatch(ctx context.Context, client *R2S3Client, items []model.RelayPayloadCapture) ([]int64, int64, error) {
	byKey := make(map[string]model.RelayPayloadCapture, len(items))
	keys := make([]string, 0, len(items))
	directIDs := make([]int64, 0)
	var directFreed int64

	for _, item := range items {
		if strings.TrimSpace(item.ObjectKey) == "" {
			directIDs = append(directIDs, item.ID)
			directFreed += item.CompressedBytes
			continue
		}
		byKey[item.ObjectKey] = item
		keys = append(keys, item.ObjectKey)
	}

	if len(keys) == 0 {
		return directIDs, directFreed, nil
	}

	deletedKeys, err := client.DeleteObjects(ctx, keys)
	for _, key := range deletedKeys {
		if item, ok := byKey[key]; ok {
			directIDs = append(directIDs, item.ID)
			directFreed += item.CompressedBytes
		}
	}
	return directIDs, directFreed, err
}

// FetchCapturedPayload looks up a capture index by requestID or logID and
// downloads + Zstd-decompresses the payload archive from Cloudflare R2.
func FetchCapturedPayload(ctx context.Context, requestID string, logID int) (*CapturedPayloadArchive, *model.RelayPayloadCapture, error) {
	var rec *model.RelayPayloadCapture
	var err error
	if strings.TrimSpace(requestID) != "" {
		rec, err = model.GetRelayPayloadCaptureByRequestID(strings.TrimSpace(requestID))
	} else if logID > 0 {
		rec, err = model.GetRelayPayloadCaptureByLogID(logID)
	}
	if err != nil || rec == nil {
		return nil, nil, err
	}

	setting := operation_setting.GetR2CaptureSetting()
	client, err := NewR2S3Client(setting)
	if err != nil {
		return nil, rec, err
	}
	zstBytes, err := client.GetObject(ctx, rec.ObjectKey)
	if err != nil {
		return nil, rec, err
	}
	archive, err := DecodeR2CaptureArchive(zstBytes)
	if err != nil {
		return nil, rec, err
	}
	return archive, rec, nil
}

// ----------------------------------------------------------------------------
// Lightweight Cloudflare R2 / S3 SigV4 HTTP Client (zero extra go.mod deps)
// ----------------------------------------------------------------------------

type R2S3Client struct {
	Endpoint   string
	Bucket     string
	Region     string
	Creds      aws.Credentials
	Signer     *v4.Signer
	HTTPClient *http.Client
}

func NewR2S3Client(setting operation_setting.R2CaptureSetting) (*R2S3Client, error) {
	endpoint := strings.TrimRight(strings.TrimSpace(setting.Endpoint), "/")
	bucket := strings.TrimSpace(setting.Bucket)
	if endpoint == "" || bucket == "" {
		return nil, errors.New("r2_capture endpoint and bucket are required")
	}
	parsed, err := url.Parse(endpoint)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return nil, errors.New("invalid r2_capture endpoint URL")
	}
	if strings.TrimSpace(setting.AccessKeyID) == "" || strings.TrimSpace(setting.SecretAccessKey) == "" {
		return nil, errors.New("r2_capture credentials are required")
	}
	region := strings.TrimSpace(setting.Region)
	if region == "" {
		region = "auto"
	}
	return &R2S3Client{
		Endpoint: strings.TrimRight(parsed.String(), "/"),
		Bucket:   bucket,
		Region:   region,
		Creds: aws.Credentials{
			AccessKeyID:     strings.TrimSpace(setting.AccessKeyID),
			SecretAccessKey: strings.TrimSpace(setting.SecretAccessKey),
		},
		Signer:     v4.NewSigner(),
		HTTPClient: &http.Client{Timeout: 20 * time.Second},
	}, nil
}

func (c *R2S3Client) objectURL(key string) string {
	cleanKey := strings.TrimLeft(key, "/")
	if cleanKey == "" {
		return fmt.Sprintf("%s/%s", c.Endpoint, url.PathEscape(c.Bucket))
	}
	segments := strings.Split(cleanKey, "/")
	for i, seg := range segments {
		segments[i] = url.PathEscape(seg)
	}
	return fmt.Sprintf("%s/%s/%s", c.Endpoint, url.PathEscape(c.Bucket), strings.Join(segments, "/"))
}

func (c *R2S3Client) signAndDo(ctx context.Context, method string, targetURL string, body []byte, contentType string, extraHeaders map[string]string) ([]byte, int, error) {
	var bodyReader io.Reader
	payloadHash := emptyPayloadSHA256
	if len(body) > 0 {
		sum := sha256.Sum256(body)
		payloadHash = hex.EncodeToString(sum[:])
		bodyReader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, targetURL, bodyReader)
	if err != nil {
		return nil, 0, err
	}
	req.ContentLength = int64(len(body))
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	req.Header.Set("X-Amz-Content-Sha256", payloadHash)
	for k, v := range extraHeaders {
		req.Header.Set(k, v)
	}
	if err := c.Signer.SignHTTP(ctx, c.Creds, req, payloadHash, "s3", c.Region, time.Now().UTC()); err != nil {
		return nil, 0, err
	}
	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	respBody, err := io.ReadAll(io.LimitReader(resp.Body, 16*1024*1024))
	if err != nil {
		return nil, resp.StatusCode, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg := strings.TrimSpace(string(respBody))
		if len(msg) > 300 {
			msg = msg[:300]
		}
		return respBody, resp.StatusCode, fmt.Errorf("R2 HTTP %d: %s", resp.StatusCode, msg)
	}
	return respBody, resp.StatusCode, nil
}

func (c *R2S3Client) HeadBucket(ctx context.Context) error {
	_, _, err := c.signAndDo(ctx, http.MethodHead, c.objectURL(""), nil, "", nil)
	return err
}

func (c *R2S3Client) PutObject(ctx context.Context, key string, body []byte, contentType string) error {
	_, _, err := c.signAndDo(ctx, http.MethodPut, c.objectURL(key), body, contentType, nil)
	return err
}

func (c *R2S3Client) GetObject(ctx context.Context, key string) ([]byte, error) {
	body, _, err := c.signAndDo(ctx, http.MethodGet, c.objectURL(key), nil, "", nil)
	return body, err
}

type s3DeleteRequestXML struct {
	XMLName xml.Name             `xml:"Delete"`
	Quiet   bool                 `xml:"Quiet"`
	Objects []s3DeleteObjectItem `xml:"Object"`
}

type s3DeleteObjectItem struct {
	Key string `xml:"Key"`
}

type s3DeleteResultXML struct {
	Deleted []struct {
		Key string `xml:"Key"`
	} `xml:"Deleted"`
	Errors []struct {
		Key     string `xml:"Key"`
		Code    string `xml:"Code"`
		Message string `xml:"Message"`
	} `xml:"Error"`
}

func (c *R2S3Client) DeleteObjects(ctx context.Context, keys []string) ([]string, error) {
	if len(keys) == 0 {
		return nil, nil
	}
	deleted := make([]string, 0, len(keys))
	var firstErr error

	for start := 0; start < len(keys); start += r2DeleteBatchLimit {
		end := start + r2DeleteBatchLimit
		if end > len(keys) {
			end = len(keys)
		}
		chunk := keys[start:end]
		payload := s3DeleteRequestXML{Quiet: false, Objects: make([]s3DeleteObjectItem, 0, len(chunk))}
		for _, k := range chunk {
			payload.Objects = append(payload.Objects, s3DeleteObjectItem{Key: k})
		}
		xmlBytes, err := xml.Marshal(payload)
		if err != nil {
			return deleted, err
		}
		md5Sum := md5.Sum(xmlBytes)
		md5B64 := base64.StdEncoding.EncodeToString(md5Sum[:])

		target := c.objectURL("") + "?delete="
		// Cloudflare R2 and S3 accept ?delete with canonical query "delete=".
		respBytes, status, err := c.signAndDo(ctx, http.MethodPost, target, xmlBytes, "application/xml", map[string]string{
			"Content-MD5": md5B64,
		})
		if err != nil {
			// Treat 404 NoSuchKey batch failures gracefully only at item level.
			if status == http.StatusNotFound {
				deleted = append(deleted, chunk...)
				continue
			}
			return deleted, err
		}
		var result s3DeleteResultXML
		if uErr := xml.Unmarshal(respBytes, &result); uErr != nil {
			// If bucket returned 200 without parsable XML body, treat chunk as deleted.
			deleted = append(deleted, chunk...)
			continue
		}
		for _, d := range result.Deleted {
			if d.Key != "" {
				deleted = append(deleted, d.Key)
			}
		}
		for _, itemErr := range result.Errors {
			if itemErr.Code == "NoSuchKey" && itemErr.Key != "" {
				deleted = append(deleted, itemErr.Key)
				continue
			}
			if firstErr == nil {
				firstErr = fmt.Errorf("R2 delete %s failed: %s (%s)", itemErr.Key, itemErr.Code, itemErr.Message)
			}
		}
	}
	return deleted, firstErr
}

// ParsePositiveCaptureIDList is exported for tests.
func ParsePositiveCaptureIDList(raw string) ([]int, error) {
	tokens := strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == ';' || r == '|' || r == ' ' || r == '\t' || r == '\n' || r == '\r'
	})
	ids := make([]int, 0, len(tokens))
	for _, token := range tokens {
		id, err := strconv.Atoi(token)
		if err != nil || id <= 0 {
			return nil, fmt.Errorf("invalid id %q", token)
		}
		ids = append(ids, id)
	}
	return ids, nil
}
