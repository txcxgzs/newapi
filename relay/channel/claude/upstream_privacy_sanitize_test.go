package claude

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	appconstant "github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestClaudeHandlersSanitizeModelWhenEnabled(t *testing.T) {
	gin.SetMode(gin.TestMode)
	prevTimeout := appconstant.StreamingTimeout
	if appconstant.StreamingTimeout <= 0 {
		appconstant.StreamingTimeout = 30
	}
	t.Cleanup(func() {
		appconstant.StreamingTimeout = prevTimeout
	})

	t.Run("non-stream claude format replaces upstream model", func(t *testing.T) {
		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
		common.SetContextKey(c, appconstant.ContextKeyChannelSetting, dto.ChannelSettings{UpstreamPrivacySanitize: true})

		info := &relaycommon.RelayInfo{
			OriginModelName: "claude-sonnet-4-5",
			RelayFormat:     types.RelayFormatClaude,
			RelayMode:       relayconstant.RelayModeChatCompletions,
			ChannelMeta: &relaycommon.ChannelMeta{
				UpstreamModelName: "m8/vendor-claude-sonnet",
				ChannelSetting:    dto.ChannelSettings{UpstreamPrivacySanitize: true},
			},
		}
		respBody := `{"id":"msg_1","type":"message","role":"assistant","model":"vendor-claude-sonnet-2025","content":[{"type":"text","text":"ok"}],"stop_reason":"end_turn","usage":{"input_tokens":3,"output_tokens":4}}`
		resp := &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}, "Anthropic-Organization-Id": []string{"org-secret"}},
			Body:       io.NopCloser(strings.NewReader(respBody)),
		}

		usage, apiErr := ClaudeHandler(c, resp, info)
		require.Nil(t, apiErr)
		require.NotNil(t, usage)
		require.NotNil(t, info.ResponseModel)
		assert.Equal(t, "vendor-claude-sonnet-2025", info.ResponseModel.ReturnedModel)
		assert.Empty(t, recorder.Header().Get("Anthropic-Organization-Id"))

		var out map[string]any
		require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &out))
		assert.Equal(t, "claude-sonnet-4-5", out["model"])
		assert.NotContains(t, recorder.Body.String(), "vendor-claude-sonnet-2025")
	})

	t.Run("stream claude format and openai conversion replace upstream model", func(t *testing.T) {
		for _, format := range []types.RelayFormat{types.RelayFormatClaude, types.RelayFormatOpenAI} {
			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
			common.SetContextKey(c, appconstant.ContextKeyChannelSetting, dto.ChannelSettings{UpstreamPrivacySanitize: true})

			info := &relaycommon.RelayInfo{
				OriginModelName:    "claude-sonnet-4-5",
				RelayFormat:        format,
				RelayMode:          relayconstant.RelayModeChatCompletions,
				IsStream:           true,
				DisablePing:        true,
				ShouldIncludeUsage: true,
				StartTime:          time.Now(),
				ChannelMeta: &relaycommon.ChannelMeta{
					UpstreamModelName: "m8/vendor-claude-sonnet",
					ChannelSetting:    dto.ChannelSettings{UpstreamPrivacySanitize: true},
				},
			}
			streamBody := strings.Join([]string{
				`data: {"type":"message_start","message":{"id":"msg_1","type":"message","role":"assistant","model":"vendor-claude-sonnet-2025","usage":{"input_tokens":3,"output_tokens":0}}}`,
				"",
				`data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"hi"}}`,
				"",
				`data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":2}}`,
				"",
				`data: {"type":"message_stop"}`,
				"",
			}, "\n")
			resp := &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
				Body:       io.NopCloser(strings.NewReader(streamBody)),
			}

			usage, apiErr := ClaudeStreamHandler(c, resp, info)
			require.Nil(t, apiErr)
			require.NotNil(t, usage)
			body := recorder.Body.String()
			assert.Contains(t, body, "claude-sonnet-4-5")
			assert.NotContains(t, body, "vendor-claude-sonnet-2025")
		}
	})
}
