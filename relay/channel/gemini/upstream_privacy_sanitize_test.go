package gemini

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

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

func TestGeminiHandlersSanitizeModelAndErrors(t *testing.T) {
	gin.SetMode(gin.TestMode)

	t.Run("non-stream gemini chat replaces model and modelVersion", func(t *testing.T) {
		for _, format := range []types.RelayFormat{types.RelayFormatOpenAI, types.RelayFormatGemini} {
			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
			common.SetContextKey(c, appconstant.ContextKeyChannelSetting, dto.ChannelSettings{UpstreamPrivacySanitize: true})

			info := &relaycommon.RelayInfo{
				OriginModelName: "gemini-2.5-pro",
				RelayFormat:     format,
				RelayMode:       relayconstant.RelayModeChatCompletions,
				ChannelMeta: &relaycommon.ChannelMeta{
					UpstreamModelName: "m9/vendor-gemini-pro",
					ChannelSetting:    dto.ChannelSettings{UpstreamPrivacySanitize: true},
				},
			}
			respBody := `{"candidates":[{"content":{"role":"model","parts":[{"text":"ok"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":2,"candidatesTokenCount":3,"totalTokenCount":5},"modelVersion":"vendor-gemini-exp-001"}`
			resp := &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}, "X-Vendor-Node": []string{"us-west-9"}},
				Body:       io.NopCloser(strings.NewReader(respBody)),
			}

			usage, apiErr := GeminiChatHandler(c, info, resp)
			require.Nil(t, apiErr)
			require.NotNil(t, usage)
			assert.Empty(t, recorder.Header().Get("X-Vendor-Node"))
			assert.Contains(t, recorder.Body.String(), "gemini-2.5-pro")
			assert.NotContains(t, recorder.Body.String(), "vendor-gemini")
		}
	})

	t.Run("gemini empty candidates sanitizes error message", func(t *testing.T) {
		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Set(common.RequestIdKey, "req-gem-1")
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
		common.SetContextKey(c, appconstant.ContextKeyChannelSetting, dto.ChannelSettings{UpstreamPrivacySanitize: true})

		info := &relaycommon.RelayInfo{
			OriginModelName: "gemini-2.5-pro",
			RelayFormat:     types.RelayFormatOpenAI,
			RelayMode:       relayconstant.RelayModeChatCompletions,
			ChannelMeta: &relaycommon.ChannelMeta{
				UpstreamModelName: "m9/vendor-gemini-pro",
				ChannelSetting:    dto.ChannelSettings{UpstreamPrivacySanitize: true},
			},
		}
		respBody := `{"candidates":[],"promptFeedback":{"blockReason":"SAFETY"}}`
		resp := &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(respBody)),
		}

		usage, apiErr := GeminiChatHandler(c, info, resp)
		require.Nil(t, apiErr)
		require.NotNil(t, usage)
		assert.Contains(t, recorder.Body.String(), "Upstream service error (status 400)")
		assert.NotContains(t, recorder.Body.String(), "Gemini API")
	})
}
