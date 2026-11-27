package model

import (
	"errors"
	"math/rand"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/relaykit/types"
)

// DefaultMultiKey429Cooldown bounds temporary per-key isolation after an HTTP
// 429 rate-limit response when the key is not permanently auto-disabled.
const DefaultMultiKey429Cooldown = 60 * time.Second

type multiKeyCooldownEntry struct {
	Until  time.Time
	Reason string
}

// multiKeyRuntimeStateMu is a leaf mutex protecting in-memory per-key
// cooldowns and consecutive-failure counters. It must never be held while
// acquiring GetChannelPollingLock or calling into DB/channel caches so callers
// already holding GetChannelPollingLock (such as ManageMultiKeys) cannot deadlock.
var multiKeyRuntimeStateMu sync.Mutex

// multiKeyCooldownStore tracks active per-key cooldowns keyed by channel ID.
var multiKeyCooldownStore sync.Map // map[int]map[int]multiKeyCooldownEntry

// multiKeyFailCountStore tracks consecutive failures per (channelId, keyIndex).
var multiKeyFailCountStore sync.Map // map[int]map[int]int

// RecordMultiKeyAttemptSuccess resets the consecutive failure counter for (channelId, keyIndex).
func RecordMultiKeyAttemptSuccess(channelId int, keyIndex int) {
	if channelId <= 0 || keyIndex < 0 {
		return
	}
	multiKeyRuntimeStateMu.Lock()
	defer multiKeyRuntimeStateMu.Unlock()
	if raw, ok := multiKeyFailCountStore.Load(channelId); ok {
		delete(raw.(map[int]int), keyIndex)
	}
}

// RecordMultiKeyAttemptFailure increments and returns the consecutive failure count.
func RecordMultiKeyAttemptFailure(channelId int, keyIndex int) int {
	if channelId <= 0 || keyIndex < 0 {
		return 0
	}
	multiKeyRuntimeStateMu.Lock()
	defer multiKeyRuntimeStateMu.Unlock()
	raw, _ := multiKeyFailCountStore.LoadOrStore(channelId, make(map[int]int))
	m := raw.(map[int]int)
	m[keyIndex]++
	return m[keyIndex]
}

// GetMultiKeyConsecutiveFails returns the current consecutive failure count for (channelId, keyIndex).
func GetMultiKeyConsecutiveFails(channelId int, keyIndex int) int {
	if channelId <= 0 || keyIndex < 0 {
		return 0
	}
	multiKeyRuntimeStateMu.Lock()
	defer multiKeyRuntimeStateMu.Unlock()
	if raw, ok := multiKeyFailCountStore.Load(channelId); ok {
		return raw.(map[int]int)[keyIndex]
	}
	return 0
}

// ClearMultiKeyConsecutiveFails clears consecutive failure counts for one key.
func ClearMultiKeyConsecutiveFails(channelId int, keyIndex int) {
	if channelId <= 0 || keyIndex < 0 {
		return
	}
	multiKeyRuntimeStateMu.Lock()
	defer multiKeyRuntimeStateMu.Unlock()
	if raw, ok := multiKeyFailCountStore.Load(channelId); ok {
		delete(raw.(map[int]int), keyIndex)
	}
}

// ClearAllMultiKeyConsecutiveFails clears all consecutive failure counts for channelId.
func ClearAllMultiKeyConsecutiveFails(channelId int) {
	if channelId <= 0 {
		return
	}
	multiKeyRuntimeStateMu.Lock()
	defer multiKeyRuntimeStateMu.Unlock()
	multiKeyFailCountStore.Delete(channelId)
}

// GetKeyByIndex returns the key at keyIndex if valid.
func (channel *Channel) GetKeyByIndex(keyIndex int) (string, bool) {
	if channel == nil || keyIndex < 0 {
		return "", false
	}
	if !channel.ChannelInfo.IsMultiKey {
		if keyIndex == 0 {
			return channel.Key, true
		}
		return "", false
	}
	keys := channel.GetKeys()
	if keyIndex >= len(keys) {
		return "", false
	}
	return keys[keyIndex], true
}

// FindMultiKeyIndex returns the 0-based index of usingKey in keys, or -1.
func FindMultiKeyIndex(keys []string, usingKey string) int {
	if usingKey == "" {
		return -1
	}
	trimmedUsing := strings.TrimSpace(usingKey)
	for i, key := range keys {
		if key == usingKey || (trimmedUsing != "" && strings.TrimSpace(key) == trimmedUsing) {
			return i
		}
	}
	return -1
}

// SetMultiKeyCooldown temporarily skips keyIndex on channelId for duration.
func SetMultiKeyCooldown(channelId int, keyIndex int, duration time.Duration, reason string) {
	if channelId <= 0 || keyIndex < 0 {
		return
	}
	if duration <= 0 {
		duration = DefaultMultiKey429Cooldown
	}
	multiKeyRuntimeStateMu.Lock()
	defer multiKeyRuntimeStateMu.Unlock()

	raw, _ := multiKeyCooldownStore.LoadOrStore(channelId, make(map[int]multiKeyCooldownEntry))
	m := raw.(map[int]multiKeyCooldownEntry)
	m[keyIndex] = multiKeyCooldownEntry{
		Until:  time.Now().Add(duration),
		Reason: reason,
	}
}

// ClearMultiKeyCooldown removes any active temporary cooldown on (channelId, keyIndex).
func ClearMultiKeyCooldown(channelId int, keyIndex int) {
	if channelId <= 0 || keyIndex < 0 {
		return
	}
	multiKeyRuntimeStateMu.Lock()
	defer multiKeyRuntimeStateMu.Unlock()
	clearMultiKeyCooldownLocked(channelId, keyIndex)
}

func clearMultiKeyCooldownLocked(channelId int, keyIndex int) {
	raw, ok := multiKeyCooldownStore.Load(channelId)
	if !ok {
		return
	}
	delete(raw.(map[int]multiKeyCooldownEntry), keyIndex)
}

// ClearAllMultiKeyCooldowns removes all temporary cooldown entries for channelId.
func ClearAllMultiKeyCooldowns(channelId int) {
	if channelId <= 0 {
		return
	}
	multiKeyRuntimeStateMu.Lock()
	defer multiKeyRuntimeStateMu.Unlock()
	multiKeyCooldownStore.Delete(channelId)
}

// GetMultiKeyCooldown reports whether keyIndex on channelId is currently cooling down.
func GetMultiKeyCooldown(channelId int, keyIndex int) (untilUnix int64, reason string, active bool) {
	if channelId <= 0 || keyIndex < 0 {
		return 0, "", false
	}
	multiKeyRuntimeStateMu.Lock()
	defer multiKeyRuntimeStateMu.Unlock()
	return getMultiKeyCooldownLocked(channelId, keyIndex, time.Now())
}

func getMultiKeyCooldownState(channelId int, keyIndex int, now time.Time) (int64, string, bool) {
	if channelId <= 0 || keyIndex < 0 {
		return 0, "", false
	}
	multiKeyRuntimeStateMu.Lock()
	defer multiKeyRuntimeStateMu.Unlock()
	return getMultiKeyCooldownLocked(channelId, keyIndex, now)
}

func getMultiKeyCooldownLocked(channelId int, keyIndex int, now time.Time) (int64, string, bool) {
	raw, ok := multiKeyCooldownStore.Load(channelId)
	if !ok {
		return 0, "", false
	}
	m := raw.(map[int]multiKeyCooldownEntry)
	entry, exists := m[keyIndex]
	if !exists {
		return 0, "", false
	}
	if !entry.Until.After(now) {
		delete(m, keyIndex)
		return 0, "", false
	}
	return entry.Until.Unix(), entry.Reason, true
}

// MarkMultiKeyAutoDisabledInCache immediately marks usingKey as auto-disabled
// in the in-memory channel cache so synchronous retries skip it before async DB
// persistence finishes.
func MarkMultiKeyAutoDisabledInCache(channelId int, usingKey string, reason string) bool {
	if channelId <= 0 || usingKey == "" || !common.MemoryCacheEnabled {
		return false
	}
	pollingLock := GetChannelPollingLock(channelId)
	pollingLock.Lock()
	defer pollingLock.Unlock()

	channelCache, _ := CacheGetChannel(channelId)
	if channelCache == nil || !channelCache.ChannelInfo.IsMultiKey {
		return false
	}
	beforeStatus := channelCache.Status
	changed := handlerMultiKeyUpdate(channelCache, usingKey, common.ChannelStatusAutoDisabled, reason)
	if beforeStatus != channelCache.Status {
		CacheUpdateChannelStatus(channelId, channelCache.Status)
	}
	return changed
}

func (channel *Channel) collectSelectableKeyIndexesLocked(keys []string, excluded map[int]struct{}, ignoreCooldown bool) []int {
	statusList := channel.ChannelInfo.MultiKeyStatusList
	getStatus := func(idx int) int {
		if statusList == nil {
			return common.ChannelStatusEnabled
		}
		if status, ok := statusList[idx]; ok {
			return status
		}
		return common.ChannelStatusEnabled
	}
	now := time.Now()
	available := make([]int, 0, len(keys))
	for i := range keys {
		if excluded != nil {
			if _, skip := excluded[i]; skip {
				continue
			}
		}
		if getStatus(i) != common.ChannelStatusEnabled {
			continue
		}
		if !ignoreCooldown {
			if _, _, cooling := getMultiKeyCooldownState(channel.Id, i, now); cooling {
				continue
			}
		}
		available = append(available, i)
	}
	return available
}

// HasUntriedEnabledKey reports whether this channel still has at least one
// enabled, non-cooling key not present in excluded.
func (channel *Channel) HasUntriedEnabledKey(excluded map[int]struct{}) bool {
	if channel == nil || !channel.ChannelInfo.IsMultiKey {
		return false
	}
	keys := channel.GetKeys()
	if len(keys) == 0 {
		return false
	}
	lock := GetChannelPollingLock(channel.Id)
	lock.Lock()
	defer lock.Unlock()
	return len(channel.collectSelectableKeyIndexesLocked(keys, excluded, false)) > 0
}

// GetNextEnabledKeyExcluding selects an enabled, non-cooling key that is not
// in excluded, advancing the polling cursor when MultiKeyModePolling is set.
func (channel *Channel) GetNextEnabledKeyExcluding(excluded map[int]struct{}) (string, int, *types.NewAPIError) {
	if !channel.ChannelInfo.IsMultiKey {
		return channel.Key, 0, nil
	}

	keys := channel.GetKeys()
	if len(keys) == 0 {
		return "", 0, types.NewError(errors.New("no keys available"), types.ErrorCodeChannelNoAvailableKey)
	}

	lock := GetChannelPollingLock(channel.Id)
	lock.Lock()
	defer lock.Unlock()

	enabledIdx := channel.collectSelectableKeyIndexesLocked(keys, excluded, false)
	if len(enabledIdx) == 0 {
		return "", 0, types.NewError(errors.New("no enabled keys"), types.ErrorCodeChannelNoAvailableKey)
	}

	enabledSet := make(map[int]struct{}, len(enabledIdx))
	for _, idx := range enabledIdx {
		enabledSet[idx] = struct{}{}
	}

	switch channel.ChannelInfo.MultiKeyMode {
	case constant.MultiKeyModeRandom:
		selectedIdx := enabledIdx[rand.Intn(len(enabledIdx))]
		return keys[selectedIdx], selectedIdx, nil
	case constant.MultiKeyModePolling:
		channelInfo, err := CacheGetChannelInfo(channel.Id)
		if err != nil {
			return "", 0, types.NewError(err, types.ErrorCodeGetChannelFailed, types.ErrOptionWithSkipRetry())
		}
		defer func() {
			if common.DebugEnabled {
				logger.LogDebug(nil, "channel %d polling index: %d", channel.Id, channelInfo.MultiKeyPollingIndex)
			}
			if !common.MemoryCacheEnabled {
				_ = channel.SaveChannelInfo()
			}
		}()

		start := channelInfo.MultiKeyPollingIndex
		if start < 0 || start >= len(keys) {
			start = 0
		}
		for i := range keys {
			idx := (start + i) % len(keys)
			if _, ok := enabledSet[idx]; ok {
				next := (idx + 1) % len(keys)
				channel.ChannelInfo.MultiKeyPollingIndex = next
				channelInfo.MultiKeyPollingIndex = next
				return keys[idx], idx, nil
			}
		}
		return keys[enabledIdx[0]], enabledIdx[0], nil
	default:
		return keys[enabledIdx[0]], enabledIdx[0], nil
	}
}
