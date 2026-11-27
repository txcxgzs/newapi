package common

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	appconstant "github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSanitizeResponsesWSEventPayload(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Set(common.RequestIdKey, "req-ws-1")
	common.SetContextKey(c, appconstant.ContextKeyChannelSetting, dto.ChannelSettings{UpstreamPrivacySanitize: true})

	info := &RelayInfo{
		OriginModelName: "gpt-4.1",
		ChannelMeta: &ChannelMeta{
			UpstreamModelName: "vendor-4.1",
			ChannelSetting:    dto.ChannelSettings{UpstreamPrivacySanitize: true},
		},
	}

	raw := []byte(`{"type":"response.completed","response":{"id":"resp_1","model":"vendor-4.1"}}`)
	sanitized := SanitizeResponsesWSEventPayload(c, info, raw)
	assert.Contains(t, string(sanitized), `"model":"gpt-4.1"`)
	assert.NotContains(t, string(sanitized), "vendor-4.1")

	rawErr := []byte(`{"type":"error","status":502,"error":{"type":"upstream_error","message":"Post https://secret.upstream.local/v1 failed"}}`)
	sanitizedErr := SanitizeResponsesWSEventPayload(c, info, rawErr)
	assert.Contains(t, string(sanitizedErr), "Upstream service error (status 502)")
	assert.Contains(t, string(sanitizedErr), "req-ws-1")
	assert.NotContains(t, string(sanitizedErr), "secret.upstream.local")
}

func TestSanitizeClientRelayErrorForContext(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cEnabled, _ := gin.CreateTestContext(httptest.NewRecorder())
	cEnabled.Set(common.RequestIdKey, "req-ctx-1")
	common.SetContextKey(cEnabled, appconstant.ContextKeyChannelSetting, dto.ChannelSettings{UpstreamPrivacySanitize: true})

	upstreamErr := types.NewOpenAIError(errors.New("dial https://vendor.internal/v1 failed"), types.ErrorCodeDoRequestFailed, http.StatusBadGateway)
	sanitized := SanitizeClientRelayErrorForContext(cEnabled, upstreamErr)
	require.NotNil(t, sanitized)
	assert.Equal(t, "Upstream service error (status 502) (request id: req-ctx-1)", sanitized.Error())
	assert.NotContains(t, sanitized.Error(), "vendor.internal")

	cDisabled, _ := gin.CreateTestContext(httptest.NewRecorder())
	common.SetContextKey(cDisabled, appconstant.ContextKeyChannelSetting, dto.ChannelSettings{UpstreamPrivacySanitize: false})
	untouched := SanitizeClientRelayErrorForContext(cDisabled, upstreamErr)
	assert.Equal(t, upstreamErr, untouched)
}
