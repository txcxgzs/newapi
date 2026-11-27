package common

import (
	"fmt"
	"net/http"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"

	"github.com/MoeForge/moego/ojson"
	"github.com/gin-gonic/gin"
)

// ShouldSanitizeUpstreamPrivacy reports whether this request's bound channel
// enables upstream privacy sanitization.
func (info *RelayInfo) ShouldSanitizeUpstreamPrivacy() bool {
	return info != nil && info.ChannelMeta != nil && info.ChannelSetting.UpstreamPrivacySanitize
}

// ClientVisibleModel returns OriginModelName when upstream privacy sanitization
// is active and OriginModelName is set; otherwise it returns fallback unchanged.
func (info *RelayInfo) ClientVisibleModel(fallback string) string {
	if info.ShouldSanitizeUpstreamPrivacy() && info.OriginModelName != "" {
		return info.OriginModelName
	}
	return fallback
}

// SanitizeJSONFieldModel rewrites each existing model JSON path in payload to
// info.OriginModelName when upstream privacy sanitization is enabled.
func SanitizeJSONFieldModel(info *RelayInfo, payload []byte, paths ...string) []byte {
	if !info.ShouldSanitizeUpstreamPrivacy() || info.OriginModelName == "" || len(payload) == 0 {
		return payload
	}
	for _, path := range paths {
		if path == "" || !ojson.GetBytes(payload, path).Exists() {
			continue
		}
		if patched, err := ojson.SetBytes(payload, path, info.OriginModelName); err == nil {
			payload = patched
		}
	}
	return payload
}

// SanitizeOpenAIJSONPayload rewrites OpenAI-compatible JSON responses in place
// so fields unrelated to upstream identity (such as logprobs or citations) stay
// intact while model, system_fingerprint, and provider are sanitized.
func SanitizeOpenAIJSONPayload(info *RelayInfo, payload []byte) []byte {
	if !info.ShouldSanitizeUpstreamPrivacy() || len(payload) == 0 {
		return payload
	}
	payload = SanitizeJSONFieldModel(info, payload, "model")
	for _, field := range []string{"system_fingerprint", "provider"} {
		if ojson.GetBytes(payload, field).Exists() {
			if patched, err := ojson.DeleteBytes(payload, field); err == nil {
				payload = patched
			}
		}
	}
	return payload
}

// SanitizeClaudeChunkData rewrites upstream model fields in raw Claude SSE JSON
// strings when upstream privacy sanitization is active.
func SanitizeClaudeChunkData(info *RelayInfo, data string) string {
	if !info.ShouldSanitizeUpstreamPrivacy() || info.OriginModelName == "" || data == "" {
		return data
	}
	patched := SanitizeJSONFieldModel(info, []byte(data), "model", "message.model")
	return string(patched)
}

// SanitizeClaudeResponse rewrites upstream model declarations on a parsed
// ClaudeResponse when upstream privacy sanitization is active.
func SanitizeClaudeResponse(info *RelayInfo, resp *dto.ClaudeResponse) {
	if resp == nil || !info.ShouldSanitizeUpstreamPrivacy() || info.OriginModelName == "" {
		return
	}
	if resp.Model != "" {
		resp.Model = info.OriginModelName
	}
	if resp.Message != nil && resp.Message.Model != "" {
		resp.Message.Model = info.OriginModelName
	}
}

// SanitizeResponsesWSEventPayload sanitizes upstream model and error text
// inside raw Responses WebSocket JSON frames before forwarding to clients.
func SanitizeResponsesWSEventPayload(c *gin.Context, info *RelayInfo, payload []byte) []byte {
	if !common.ShouldSanitizeUpstreamPrivacy(c) && !info.ShouldSanitizeUpstreamPrivacy() {
		return payload
	}
	payload = SanitizeJSONFieldModel(info, payload, "model", "response.model")
	if ojson.GetBytes(payload, "type").Str == "error" {
		status := int(ojson.GetBytes(payload, "status").Int())
		if status <= 0 {
			status = http.StatusBadGateway
		}
		reqID := ""
		if c != nil {
			reqID = c.GetString(common.RequestIdKey)
		}
		sanitizedMsg := common.MessageWithRequestId(fmt.Sprintf("Upstream service error (status %d)", status), reqID)
		if sanitizedMsg == "" {
			sanitizedMsg = fmt.Sprintf("Upstream service error (status %d)", status)
		}
		if ojson.GetBytes(payload, "error.message").Exists() {
			if patched, err := ojson.SetBytes(payload, "error.message", sanitizedMsg); err == nil {
				payload = patched
			}
		}
		if ojson.GetBytes(payload, "message").Exists() {
			if patched, err := ojson.SetBytes(payload, "message", sanitizedMsg); err == nil {
				payload = patched
			}
		}
	}
	return payload
}

// IsClientSafeRelayError reports whether apiErr originated from local
// validation, auth, moderation, or quota enforcement and is safe to show raw.
func IsClientSafeRelayError(apiErr *types.NewAPIError) bool {
	if apiErr == nil || apiErr.GetErrorType() != types.ErrorTypeNewAPIError {
		return false
	}
	switch apiErr.GetErrorCode() {
	case types.ErrorCodeInvalidRequest,
		types.ErrorCodeBadRequestBody,
		types.ErrorCodeReadRequestBodyFailed,
		types.ErrorCodeAccessDenied,
		types.ErrorCodeSensitiveWordsDetected,
		types.ErrorCodeInsufficientUserQuota,
		types.ErrorCodePreConsumeTokenQuotaFailed,
		types.ErrorCodeModelNotFound:
		return true
	default:
		return false
	}
}

// SanitizeClientRelayError replaces non-local relay errors with a generic
// status-only message carrying requestId so upstream details stay hidden.
func SanitizeClientRelayError(apiErr *types.NewAPIError, requestId string) *types.NewAPIError {
	if apiErr == nil {
		return nil
	}
	if IsClientSafeRelayError(apiErr) {
		apiErr.SetMessage(common.MessageWithRequestId(apiErr.Error(), requestId))
		return apiErr
	}
	statusCode := apiErr.StatusCode
	if statusCode <= 0 {
		statusCode = http.StatusBadGateway
	}
	msg := common.MessageWithRequestId(fmt.Sprintf("Upstream service error (status %d)", statusCode), requestId)
	return types.NewOpenAIError(
		fmt.Errorf("%s", msg),
		types.ErrorCodeBadResponse,
		statusCode,
	)
}

// SanitizeClientRelayErrorForContext applies SanitizeClientRelayError only when
// the channel bound to c enables upstream privacy sanitization.
func SanitizeClientRelayErrorForContext(c *gin.Context, apiErr *types.NewAPIError) *types.NewAPIError {
	if apiErr == nil || !common.ShouldSanitizeUpstreamPrivacy(c) {
		return apiErr
	}
	requestId := ""
	if c != nil {
		requestId = c.GetString(common.RequestIdKey)
	}
	return SanitizeClientRelayError(apiErr, requestId)
}
