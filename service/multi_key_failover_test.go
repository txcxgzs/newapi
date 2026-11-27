package service

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestMultiKeyThresholdCooldownDisablePerfAndLogTrail(t *testing.T) {
	gin.SetMode(gin.TestMode)
	prevDB := model.DB
	prevRetryTimes := common.RetryTimes
	prevAutoDisable := common.AutomaticDisableChannelEnabled
	prevMem := common.MemoryCacheEnabled

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	require.NoError(t, db.AutoMigrate(&model.Channel{}, &model.Ability{}, &model.ChannelKeyPerfMetric{}))
	model.DB = db
	common.MemoryCacheEnabled = false
	common.AutomaticDisableChannelEnabled = false // Multi-key individual AutoBan works even when global channel ban is off.
	t.Cleanup(func() {
		model.DB = prevDB
		common.RetryTimes = prevRetryTimes
		common.AutomaticDisableChannelEnabled = prevAutoDisable
		common.MemoryCacheEnabled = prevMem
		require.NoError(t, sqlDB.Close())
	})

	ch := &model.Channel{
		Id:      888,
		Type:    1,
		Name:    "multi-pool",
		Status:  common.ChannelStatusEnabled,
		AutoBan: common.GetPointer(1),
		Key:     "sk-alpha-1111\nsk-beta-2222\nsk-gamma-3333",
		ChannelInfo: model.ChannelInfo{
			IsMultiKey:   true,
			MultiKeySize: 3,
			MultiKeyMode: constant.MultiKeyModePolling,
		},
	}
	require.NoError(t, db.Create(ch).Error)
	model.ClearAllMultiKeyCooldowns(ch.Id)
	model.ClearAllMultiKeyConsecutiveFails(ch.Id)
	t.Cleanup(func() {
		model.ClearAllMultiKeyCooldowns(ch.Id)
		model.ClearAllMultiKeyConsecutiveFails(ch.Id)
	})

	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)

	// Select key #1 (index 0).
	key0, idx0, apiErr := ch.GetNextEnabledKeyExcluding(GetTriedMultiKeyIndexes(c, ch.Id))
	require.Nil(t, apiErr)
	common.SetContextKey(c, constant.ContextKeyChannelIsMultiKey, true)
	common.SetContextKey(c, constant.ContextKeyChannelMultiKeyIndex, idx0)
	common.SetContextKey(c, constant.ContextKeyChannelKey, key0)
	RecordSelectedChannelKeyForLog(c, ch, key0, idx0)

	err429 := types.NewOpenAIError(errors.New("rate limit exceeded"), types.ErrorCodeBadResponseStatusCode, http.StatusTooManyRequests)

	// 1. Respect global RetryTimes=0 strictly ("1，受到限制").
	common.RetryTimes = 0
	_, retrySameAtZero := ShouldRetryCurrentMultiKey(c, ch, err429, common.RetryTimes)
	assert.False(t, retrySameAtZero)
	assert.False(t, CanRetryMultiKeySameChannel(c, ch, err429, 0, common.RetryTimes))

	// 2. With RetryTimes=4 and default K=2, first 429 does NOT switch/cool key #1 yet ("不能一出错马上就换key").
	common.RetryTimes = 4
	assert.Equal(t, 2, operation_setting.GetMultiKeySetting().FailSwitchThreshold)
	ProcessChannelError(c, *types.NewChannelError(ch.Id, ch.Type, ch.Name, true, key0, true), err429, nil)
	_, _, coolingAfterFirst := model.GetMultiKeyCooldown(ch.Id, idx0)
	assert.False(t, coolingAfterFirst)
	pinnedIdx, shouldKeepSame := ShouldRetryCurrentMultiKey(c, ch, err429, common.RetryTimes)
	assert.True(t, shouldKeepSame)
	assert.Equal(t, idx0, pinnedIdx)

	// 3. Second failure hits K=2 -> key #1 enters temporary cooldown, and retry switches to key #2 ("优先换k").
	ProcessChannelError(c, *types.NewChannelError(ch.Id, ch.Type, ch.Name, true, key0, true), err429, nil)
	_, _, coolingAfterSecond := model.GetMultiKeyCooldown(ch.Id, idx0)
	assert.True(t, coolingAfterSecond)
	_, shouldKeepSameAfterK := ShouldRetryCurrentMultiKey(c, ch, err429, common.RetryTimes-1)
	assert.False(t, shouldKeepSameAfterK)
	assert.True(t, CanRetryMultiKeySameChannel(c, ch, err429, 0, common.RetryTimes-1))

	key1, idx1, apiErr := ch.GetNextEnabledKeyExcluding(GetTriedMultiKeyIndexes(c, ch.Id))
	require.Nil(t, apiErr)
	assert.NotEqual(t, idx0, idx1)
	common.SetContextKey(c, constant.ContextKeyChannelMultiKeyIndex, idx1)
	common.SetContextKey(c, constant.ContextKeyChannelKey, key1)
	RecordSelectedChannelKeyForLog(c, ch, key1, idx1)

	// 4. Fatal 401 with channel AutoBan=true disables ONLY that single key ("2.禁用").
	err401 := types.NewOpenAIError(errors.New("invalid api key"), types.ErrorCodeBadResponseStatusCode, http.StatusUnauthorized)
	assert.True(t, ShouldDisableMultiKey(err401, true))
	model.UpdateChannelStatus(ch.Id, key1, common.ChannelStatusAutoDisabled, "401 invalid")
	reloaded, err := model.GetChannelById(ch.Id, true)
	require.NoError(t, err)
	assert.Equal(t, common.ChannelStatusEnabled, reloaded.Status)
	assert.Equal(t, common.ChannelStatusAutoDisabled, reloaded.ChannelInfo.MultiKeyStatusList[idx1])

	// 5. Perf metrics recorded the 2 ProcessChannelError failures plus the 2 sync probes (1/4 = 25%).
	model.RecordChannelKeyPerfOutcomeSync(ch.Id, idx0, false, 300)
	model.RecordChannelKeyPerfOutcomeSync(ch.Id, idx0, true, 100)
	summaries := model.GetChannelKeyPerfSummaries(ch.Id, 24)
	s0, ok := summaries[idx0]
	require.True(t, ok)
	assert.Equal(t, int64(4), s0.RequestCount)
	assert.Equal(t, int64(1), s0.SuccessCount)
	assert.InDelta(t, 25.0, s0.SuccessRate, 0.01)
	assert.NotEmpty(t, s0.RecentSuccessSeries)

	// 6. Admin log records 1-based #N key labels and key retry trail.
	other := model.NewLogOther()
	AppendRelayLogAdminInfo(c, nil, other)
	m := other.Snapshot()
	adminInfo, ok := m["admin_info"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, true, adminInfo["is_multi_key"])
	assert.Equal(t, idx1, adminInfo["multi_key_index"])
	assert.Equal(t, common.MaskKeyPreview(key1), adminInfo["channel_key_mask"])
	useKey, ok := adminInfo["use_key"].([]string)
	require.True(t, ok)
	require.Len(t, useKey, 2)
	assert.Contains(t, useKey[0], "#1 (")
	assert.Contains(t, useKey[0], common.MaskKeyPreview(key0))
	assert.Contains(t, useKey[1], "#2 (")
	assert.Contains(t, useKey[1], common.MaskKeyPreview(key1))
}
