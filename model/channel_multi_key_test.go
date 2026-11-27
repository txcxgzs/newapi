package model

import (
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestMultiKeyExcludeCooldownAndAutoDisable(t *testing.T) {
	prevDB := DB
	prevMem := common.MemoryCacheEnabled
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	require.NoError(t, db.AutoMigrate(&Channel{}, &Ability{}))
	DB = db
	common.MemoryCacheEnabled = false
	t.Cleanup(func() {
		DB = prevDB
		common.MemoryCacheEnabled = prevMem
		require.NoError(t, sqlDB.Close())
	})

	ch := &Channel{
		Id:     701,
		Name:   "multi-key-test",
		Status: common.ChannelStatusEnabled,
		Key:    "sk-key-zero-1111\r\nsk-key-one-2222\r\nsk-key-two-3333\r\n",
		ChannelInfo: ChannelInfo{
			IsMultiKey:   true,
			MultiKeySize: 3,
			MultiKeyMode: constant.MultiKeyModeRandom,
		},
	}
	require.NoError(t, db.Create(ch).Error)
	ClearAllMultiKeyCooldowns(ch.Id)
	t.Cleanup(func() { ClearAllMultiKeyCooldowns(ch.Id) })

	// CRLF and trailing empty lines are cleaned.
	keys := ch.GetKeys()
	assert.Equal(t, []string{"sk-key-zero-1111", "sk-key-one-2222", "sk-key-two-3333"}, keys)

	// Excluding keys 0 and 1 leaves only key 2.
	excluded := map[int]struct{}{0: {}, 1: {}}
	assert.True(t, ch.HasUntriedEnabledKey(excluded))
	pickedKey, pickedIdx, apiErr := ch.GetNextEnabledKeyExcluding(excluded)
	require.Nil(t, apiErr)
	assert.Equal(t, 2, pickedIdx)
	assert.Equal(t, "sk-key-two-3333", pickedKey)

	// Cooling down key 2 on 429 leaves no untried keys while keys 0,1 are excluded.
	SetMultiKeyCooldown(ch.Id, 2, 30*time.Second, "429 rate limited")
	assert.False(t, ch.HasUntriedEnabledKey(excluded))
	_, _, apiErr = ch.GetNextEnabledKeyExcluding(excluded)
	require.NotNil(t, apiErr)

	// Without exclusions, key 2 is skipped during cooldown so only 0 or 1 can be picked.
	for range 10 {
		_, idx, kErr := ch.GetNextEnabledKeyExcluding(nil)
		require.Nil(t, kErr)
		assert.NotEqual(t, 2, idx)
	}

	// Disabling one key persists even though channel.Status remains Enabled,
	// and re-enabling that single key clears its status even when channel.Status is already Enabled.
	written := UpdateChannelStatus(ch.Id, "sk-key-one-2222", common.ChannelStatusAutoDisabled, "401 unauthorized")
	assert.True(t, written)
	reloaded, err := GetChannelById(ch.Id, true)
	require.NoError(t, err)
	assert.Equal(t, common.ChannelStatusEnabled, reloaded.Status)
	assert.Equal(t, common.ChannelStatusAutoDisabled, reloaded.ChannelInfo.MultiKeyStatusList[1])

	writtenReenable := UpdateChannelStatus(ch.Id, "sk-key-one-2222", common.ChannelStatusEnabled, "")
	assert.True(t, writtenReenable)
	reloaded2, err := GetChannelById(ch.Id, true)
	require.NoError(t, err)
	assert.Equal(t, common.ChannelStatusEnabled, reloaded2.Status)
	_, stillDisabled := reloaded2.ChannelInfo.MultiKeyStatusList[1]
	assert.False(t, stillDisabled)
}
