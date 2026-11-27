package service

import (
	"net/http"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/setting/operation_setting"

	"github.com/bytedance/gopkg/util/gopool"
	"github.com/gin-gonic/gin"
)

// DecideRelayRetry is the single retry decision for relay attempts. The reason
// is recorded in the request policy decision events of the log details.
func DecideRelayRetry(c *gin.Context, err *types.NewAPIError, retryTimes int) PolicyDecision {
	if err == nil {
		return PolicyDecision{Action: "stop", Reason: "request_completed", Source: "system"}
	}
	if ShouldSkipRetryAfterChannelAffinityFailure(c) {
		source := RequestPolicy(c).SessionModeSource
		if source == "" {
			source = "session_rule"
		}
		return PolicyDecision{Action: "stop", Reason: "strict_session", Source: source}
	}
	if GetChannelConstraints(c).SuppressesRetry() {
		return PolicyDecision{Action: "stop", Reason: "pinned_channel", Source: "channel_constraint"}
	}
	if types.IsChannelError(err) {
		return PolicyDecision{Action: "retry", Reason: "channel_error", Source: "system"}
	}
	if types.IsSkipRetryError(err) {
		return PolicyDecision{Action: "stop", Reason: "non_retryable_error", Source: "system"}
	}
	if retryTimes <= 0 {
		return PolicyDecision{Action: "stop", Reason: "attempt_budget_exhausted", Source: "global"}
	}
	code := err.StatusCode
	if code >= 200 && code < 300 {
		return PolicyDecision{Action: "stop", Reason: "system_retry_exclusion", Source: "system"}
	}
	if code < 100 || code > 599 {
		return PolicyDecision{Action: "retry", Reason: "unrecognized_status", Source: "system"}
	}
	if operation_setting.IsAlwaysSkipRetryCode(err.GetErrorCode()) || operation_setting.IsAlwaysSkipRetryStatusCode(code) {
		return PolicyDecision{Action: "stop", Reason: "system_retry_exclusion", Source: "system"}
	}
	if operation_setting.ShouldRetryByStatusCode(code) {
		return PolicyDecision{Action: "retry", Reason: "retry_status_matched", Source: "global"}
	}
	return PolicyDecision{Action: "stop", Reason: "status_not_retryable", Source: "global"}
}

func ShouldRetryRelayError(c *gin.Context, openaiErr *types.NewAPIError, retryTimes int) bool {
	return DecideRelayRetry(c, openaiErr, retryTimes).Action == "retry"
}

// IsRetryableRelayError reports whether err is eligible for a retry attempt
// assuming retry budget remains and pinning rules allow.
func IsRetryableRelayError(c *gin.Context, err *types.NewAPIError) bool {
	if err == nil || ShouldSkipRetryAfterChannelAffinityFailure(c) {
		return false
	}
	if types.IsChannelError(err) {
		return true
	}
	if types.IsSkipRetryError(err) {
		return false
	}
	code := err.StatusCode
	if code >= 200 && code < 300 {
		return false
	}
	if code < 100 || code > 599 {
		return true
	}
	if operation_setting.IsAlwaysSkipRetryCode(err.GetErrorCode()) || operation_setting.IsAlwaysSkipRetryStatusCode(code) {
		return false
	}
	return operation_setting.ShouldRetryByStatusCode(code)
}

// ShouldDisableMultiKey reports whether a single key inside a multi-key
// channel with AutoBan enabled should be permanently disabled on err.
func ShouldDisableMultiKey(err *types.NewAPIError, autoBan bool) bool {
	if err == nil || !autoBan {
		return false
	}
	if types.IsChannelError(err) {
		return true
	}
	if types.IsSkipRetryError(err) {
		return false
	}
	if operation_setting.ShouldDisableByStatusCode(err.StatusCode) {
		return true
	}
	lowerMessage := strings.ToLower(err.Error())
	search, _ := AcSearch(lowerMessage, operation_setting.AutomaticDisableKeywords, true)
	return search
}

// ShouldRetryCurrentMultiKey reports whether the current key has not yet hit
// the configured consecutive failure threshold K, so the next retry should
// retry the same key before switching to another key.
func ShouldRetryCurrentMultiKey(c *gin.Context, channel *model.Channel, err *types.NewAPIError, remainingRetries int) (int, bool) {
	if c == nil || channel == nil || !channel.ChannelInfo.IsMultiKey || remainingRetries <= 0 {
		return -1, false
	}
	if !IsRetryableRelayError(c, err) {
		return -1, false
	}
	keyIdx := common.GetContextKeyInt(c, constant.ContextKeyChannelMultiKeyIndex)
	if keyIdx < 0 {
		return -1, false
	}
	// Permanent key auth/channel errors switch immediately once disabled.
	if ShouldDisableMultiKey(err, channel.GetAutoBan()) {
		return keyIdx, false
	}
	// If the key was already disabled during this attempt (e.g. plugin NeedsLogin),
	// never pin-retry the disabled key; switch immediately to another enabled key.
	if latest, chErr := model.GetChannelById(channel.Id, true); chErr == nil && latest != nil && latest.ChannelInfo.IsMultiKey {
		if st, ok := latest.ChannelInfo.MultiKeyStatusList[keyIdx]; ok && st != common.ChannelStatusEnabled {
			return keyIdx, false
		}
	}
	threshold := operation_setting.GetMultiKeySetting().FailSwitchThreshold
	if threshold <= 1 {
		return keyIdx, false
	}
	fails := model.GetMultiKeyConsecutiveFails(channel.Id, keyIdx)
	return keyIdx, fails > 0 && fails < threshold
}

// CanRetryMultiKeySameChannel reports whether the request should switch to
// another untried enabled key on the same multi-key channel within the global
// retry budget and backend max_switches limit.
func CanRetryMultiKeySameChannel(c *gin.Context, channel *model.Channel, err *types.NewAPIError, sameChannelSwitches int, remainingRetries int) bool {
	if c == nil || channel == nil || !channel.ChannelInfo.IsMultiKey || err == nil || remainingRetries <= 0 {
		return false
	}
	maxSwitches := operation_setting.GetMultiKeySetting().MaxSwitches
	if maxSwitches > 0 && sameChannelSwitches >= maxSwitches {
		return false
	}
	if !IsRetryableRelayError(c, err) {
		return false
	}
	return channel.HasUntriedEnabledKey(GetTriedMultiKeyIndexes(c, channel.Id))
}

func ProcessChannelError(c *gin.Context, channelError types.ChannelError, err *types.NewAPIError, relayInfo *relaycommon.RelayInfo) {
	if err == nil {
		return
	}
	upstreamURLs := common.UpstreamAddresses(c)
	logger.LogError(c, common.LogText("channel error (channel #%d, status code: %d): %s", channelError.ChannelId, err.StatusCode, common.LocalLogPreview(err.MaskSensitiveErrorWithStatusCode(upstreamURLs...))))

	var multiKeyIdx = -1
	var multiKeyFails = 0
	if channelError.IsMultiKey && channelError.ChannelId > 0 {
		if c != nil && common.GetContextKeyBool(c, constant.ContextKeyChannelIsMultiKey) {
			multiKeyIdx = common.GetContextKeyInt(c, constant.ContextKeyChannelMultiKeyIndex)
		}
		if multiKeyIdx < 0 && channelError.UsingKey != "" {
			if ch, chErr := model.CacheGetChannel(channelError.ChannelId); chErr == nil && ch != nil {
				multiKeyIdx = model.FindMultiKeyIndex(ch.GetKeys(), channelError.UsingKey)
			}
		}
		if multiKeyIdx >= 0 {
			latencyMs := int64(0)
			if c != nil {
				if start := common.GetContextKeyTime(c, constant.ContextKeyRequestStartTime); !start.IsZero() {
					latencyMs = time.Since(start).Milliseconds()
				}
			}
			model.RecordChannelKeyPerfOutcome(channelError.ChannelId, multiKeyIdx, false, latencyMs)
			multiKeyFails = model.RecordMultiKeyAttemptFailure(channelError.ChannelId, multiKeyIdx)
		}
	}

	mkSetting := operation_setting.GetMultiKeySetting()
	shouldDisable := ShouldDisableChannel(err) && channelError.AutoBan
	if !shouldDisable && channelError.IsMultiKey && channelError.UsingKey != "" && ShouldDisableMultiKey(err, channelError.AutoBan) {
		if multiKeyFails == 0 || multiKeyFails >= mkSetting.FailSwitchThreshold || err.StatusCode == http.StatusUnauthorized || types.IsChannelError(err) {
			shouldDisable = true
		}
	}

	if shouldDisable {
		reason := err.MaskSensitiveErrorWithStatusCode(upstreamURLs...)
		if channelError.IsMultiKey && channelError.UsingKey != "" {
			model.MarkMultiKeyAutoDisabledInCache(channelError.ChannelId, channelError.UsingKey, reason)
		}
		gopool.Go(func() {
			DisableChannel(channelError, reason)
		})
	} else if channelError.IsMultiKey && channelError.ChannelId > 0 && multiKeyIdx >= 0 && err.StatusCode == http.StatusTooManyRequests {
		if multiKeyFails >= mkSetting.FailSwitchThreshold {
			reason := common.LocalLogPreview(err.MaskSensitiveErrorWithStatusCode(upstreamURLs...))
			model.SetMultiKeyCooldown(channelError.ChannelId, multiKeyIdx, time.Duration(mkSetting.CooldownSeconds)*time.Second, reason)
		}
	}

	RecordRelayErrorLog(c, channelError.ChannelId, err, relayInfo)
}

// RecordRelayErrorLog writes the error log of a failed relay request when
// error logs are on. channelId is 0 for a request that reached no channel.
func RecordRelayErrorLog(c *gin.Context, channelId int, err *types.NewAPIError, relayInfo *relaycommon.RelayInfo) {
	if !constant.ErrorLogEnabled || !types.IsRecordErrorLog(err) {
		return
	}
	userId := c.GetInt("id")
	tokenName := c.GetString("token_name")
	modelName := c.GetString("original_model")
	tokenId := c.GetInt("token_id")
	userGroup := c.GetString("group")
	other := model.NewLogOther()
	if c.Request != nil && c.Request.URL != nil {
		other.SetPublic("request_path", c.Request.URL.Path)
	}
	other.SetPublic("error_type", err.GetErrorType())
	other.SetPublic("error_code", err.GetErrorCode())
	other.SetPublic("status_code", err.StatusCode)
	AppendRelayLogAdminInfo(c, relayInfo, other)
	appendRequestPluginRecord(relayInfo, other)
	AppendResponseModelLogInfo(relayInfo, other)
	AppendTaskPluginContextAuditInfo(c, other)
	startTime := common.GetContextKeyTime(c, constant.ContextKeyRequestStartTime)
	if startTime.IsZero() {
		startTime = time.Now()
	}
	useTimeSeconds := int(time.Since(startTime).Seconds())
	model.RecordErrorLog(c, userId, channelId, modelName, tokenName, err.MaskSensitiveErrorWithStatusCode(common.UpstreamAddresses(c)...), tokenId, useTimeSeconds, common.GetContextKeyBool(c, constant.ContextKeyIsStream), userGroup, other)
}
