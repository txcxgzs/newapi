package relay

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestChannelForcedResponseValidationAndMatching(t *testing.T) {
	rule := &dto.ChannelForcedResponse{
		Enabled:     true,
		TriggerMode: dto.ForcedResponseTriggerAlways,
		StatusCode:  200,
		Content:     "此渠道将在 3 分钟后恢复，API 地址：https://example.com",
		UserIDs:     "10, 20",
		TokenIDs:    "300",
	}
	require.NoError(t, rule.Validate())
	assert.True(t, rule.MatchesScope(10, 999))
	assert.True(t, rule.MatchesScope(99, 300))
	assert.False(t, rule.MatchesScope(99, 999))

	unscoped := &dto.ChannelForcedResponse{Enabled: true, Content: "hello"}
	require.NoError(t, unscoped.Validate())
	assert.Equal(t, dto.ForcedResponseTriggerAlways, unscoped.NormalizedTriggerMode())
	assert.Equal(t, 200, unscoped.NormalizedStatusCode())
	assert.True(t, unscoped.MatchesScope(123, 456))

	onStatus := &dto.ChannelForcedResponse{
		Enabled:          true,
		TriggerMode:      dto.ForcedResponseTriggerOnStatus,
		MatchStatusCodes: "429, 503",
		StatusCode:       200,
	}
	require.NoError(t, onStatus.Validate())
	assert.True(t, onStatus.MatchesUpstreamStatus(429))
	assert.True(t, onStatus.MatchesUpstreamStatus(503))
	assert.False(t, onStatus.MatchesUpstreamStatus(500))

	wildcard := &dto.ChannelForcedResponse{
		Enabled:          true,
		TriggerMode:      dto.ForcedResponseTriggerOnStatus,
		MatchStatusCodes: "*",
	}
	require.NoError(t, wildcard.Validate())
	assert.True(t, wildcard.MatchesUpstreamStatus(502))
	assert.False(t, wildcard.MatchesUpstreamStatus(200))

	missingCodes := &dto.ChannelForcedResponse{
		Enabled:     true,
		TriggerMode: dto.ForcedResponseTriggerOnStatus,
	}
	require.Error(t, missingCodes.Validate())

	badStatus := &dto.ChannelForcedResponse{Enabled: true, StatusCode: 999}
	require.Error(t, badStatus.Validate())

	badUser := &dto.ChannelForcedResponse{Enabled: true, UserIDs: "abc"}
	require.Error(t, badUser.Validate())
}

func TestForcedResponseTriggersAndScopes(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)

	info := &relaycommon.RelayInfo{
		UserId:  42,
		TokenId: 77,
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelSetting: dto.ChannelSettings{
				ForcedResponse: &dto.ChannelForcedResponse{
					Enabled:     true,
					TriggerMode: dto.ForcedResponseTriggerAlways,
					UserIDs:     "42",
					StatusCode:  200,
					Content:     "fixed reply",
				},
			},
		},
	}
	assert.True(t, ShouldApplyPreAttemptForcedResponse(c, info))

	info.UserId = 99
	assert.False(t, ShouldApplyPreAttemptForcedResponse(c, info))

	info.ChannelSetting.ForcedResponse = &dto.ChannelForcedResponse{
		Enabled:          true,
		TriggerMode:      dto.ForcedResponseTriggerOnStatus,
		MatchStatusCodes: "429,500",
		StatusCode:       200,
		Content:          "fallback reply",
	}
	assert.False(t, ShouldApplyPreAttemptForcedResponse(c, info))
	assert.True(t, ShouldApplyPostAttemptForcedResponse(c, info, types.NewOpenAIError(errors.New("rate limited"), types.ErrorCodeDoRequestFailed, http.StatusTooManyRequests)))
	assert.False(t, ShouldApplyPostAttemptForcedResponse(c, info, types.NewOpenAIError(errors.New("bad request"), types.ErrorCodeInvalidRequest, http.StatusBadRequest)))
}

func TestWriteForcedSuccessHTTPResponseProtocols(t *testing.T) {
	gin.SetMode(gin.TestMode)
	usage := &dto.Usage{PromptTokens: 12, CompletionTokens: 8, TotalTokens: 20}
	content := "此渠道将在 3 分钟后恢复，API 地址：https://airouter.txcxgzs.com"

	t.Run("OpenAI Chat JSON", func(t *testing.T) {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
		c.Set(common.RequestIdKey, "req123")
		info := &relaycommon.RelayInfo{OriginModelName: "gpt-4o"}

		writeForcedSuccessHTTPResponse(c, types.RelayFormatOpenAI, info, http.StatusOK, content, "gpt-4o", usage)
		assert.Equal(t, http.StatusOK, w.Code)
		var resp dto.TextResponse
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
		assert.Equal(t, "gpt-4o", resp.Model)
		require.Len(t, resp.Choices, 1)
		assert.Equal(t, content, resp.Choices[0].Message.StringContent())
		assert.Equal(t, 20, resp.Usage.TotalTokens)
	})

	t.Run("OpenAI Chat SSE", func(t *testing.T) {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
		c.Set(common.RequestIdKey, "reqsse")
		info := &relaycommon.RelayInfo{IsStream: true, ShouldIncludeUsage: true, OriginModelName: "gpt-4o"}

		writeForcedSuccessHTTPResponse(c, types.RelayFormatOpenAI, info, http.StatusOK, content, "gpt-4o", usage)
		assert.Equal(t, http.StatusOK, w.Code)
		assert.Contains(t, w.Header().Get("Content-Type"), "text/event-stream")
		body := w.Body.String()
		assert.Contains(t, body, "chat.completion.chunk")
		assert.Contains(t, body, content)
		assert.Contains(t, body, "[DONE]")
	})

	t.Run("Claude Messages JSON & SSE", func(t *testing.T) {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
		c.Set(common.RequestIdKey, "reqc")
		info := &relaycommon.RelayInfo{OriginModelName: "claude-sonnet-4"}

		writeForcedSuccessHTTPResponse(c, types.RelayFormatClaude, info, http.StatusOK, content, "claude-sonnet-4", usage)
		assert.Equal(t, http.StatusOK, w.Code)
		var resp dto.ClaudeResponse
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
		assert.Equal(t, "claude-sonnet-4", resp.Model)
		require.Len(t, resp.Content, 1)
		assert.Equal(t, content, resp.Content[0].GetText())

		wsse := httptest.NewRecorder()
		csse, _ := gin.CreateTestContext(wsse)
		csse.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
		csse.Set(common.RequestIdKey, "reqcsse")
		writeForcedSuccessHTTPResponse(csse, types.RelayFormatClaude, &relaycommon.RelayInfo{IsStream: true, OriginModelName: "claude-sonnet-4"}, http.StatusOK, content, "claude-sonnet-4", usage)
		assert.Contains(t, wsse.Body.String(), "event: content_block_delta")
		assert.Contains(t, wsse.Body.String(), "event: message_stop")
		assert.Contains(t, wsse.Body.String(), content)
	})

	t.Run("OpenAI Responses JSON & SSE", func(t *testing.T) {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
		c.Set(common.RequestIdKey, "reqr")
		info := &relaycommon.RelayInfo{OriginModelName: "gpt-5"}

		writeForcedSuccessHTTPResponse(c, types.RelayFormatOpenAIResponses, info, http.StatusOK, content, "gpt-5", usage)
		assert.Equal(t, http.StatusOK, w.Code)
		var resp dto.OpenAIResponsesResponse
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
		assert.Equal(t, "gpt-5", resp.Model)
		require.Len(t, resp.Output, 1)
		require.Len(t, resp.Output[0].Content, 1)
		assert.Equal(t, content, resp.Output[0].Content[0].Text)

		wsse := httptest.NewRecorder()
		csse, _ := gin.CreateTestContext(wsse)
		csse.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
		csse.Set(common.RequestIdKey, "reqrsse")
		writeForcedSuccessHTTPResponse(csse, types.RelayFormatOpenAIResponses, &relaycommon.RelayInfo{IsStream: true, OriginModelName: "gpt-5"}, http.StatusOK, content, "gpt-5", usage)
		assert.Contains(t, wsse.Body.String(), "event: response.output_text.delta")
		assert.Contains(t, wsse.Body.String(), "event: response.completed")
	})

	t.Run("Gemini & Error & RawBody", func(t *testing.T) {
		wg := httptest.NewRecorder()
		cg, _ := gin.CreateTestContext(wg)
		cg.Request = httptest.NewRequest(http.MethodPost, "/v1beta/models/gemini-2.5-pro:generateContent", nil)
		writeForcedSuccessHTTPResponse(cg, types.RelayFormatGemini, &relaycommon.RelayInfo{OriginModelName: "gemini-2.5-pro"}, http.StatusOK, content, "gemini-2.5-pro", usage)
		var gresp dto.GeminiChatResponse
		require.NoError(t, json.Unmarshal(wg.Body.Bytes(), &gresp))
		require.Len(t, gresp.Candidates, 1)
		require.Len(t, gresp.Candidates[0].Content.Parts, 1)
		assert.Equal(t, content, gresp.Candidates[0].Content.Parts[0].Text)

		we := httptest.NewRecorder()
		ce, _ := gin.CreateTestContext(we)
		ce.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
		writeForcedErrorHTTPResponse(ce, types.RelayFormatOpenAI, http.StatusServiceUnavailable, "维护中")
		assert.Equal(t, http.StatusServiceUnavailable, we.Code)
		assert.Contains(t, we.Body.String(), "维护中")

		wr := httptest.NewRecorder()
		cr, _ := gin.CreateTestContext(wr)
		cr.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
		writeForcedRawBodyResponse(cr, http.StatusTooManyRequests, `{"custom":"blocked"}`)
		assert.Equal(t, http.StatusTooManyRequests, wr.Code)
		assert.True(t, strings.HasPrefix(wr.Header().Get("Content-Type"), "application/json"))
		assert.Equal(t, `{"custom":"blocked"}`, wr.Body.String())

		// Verify context setting lookup also works when ChannelMeta is nil.
		wc := httptest.NewRecorder()
		cc, _ := gin.CreateTestContext(wc)
		cc.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
		common.SetContextKey(cc, constant.ContextKeyChannelSetting, dto.ChannelSettings{
			ForcedResponse: &dto.ChannelForcedResponse{Enabled: true, Content: "ctx fallback"},
		})
		assert.True(t, ShouldApplyPreAttemptForcedResponse(cc, &relaycommon.RelayInfo{}))
	})
}
