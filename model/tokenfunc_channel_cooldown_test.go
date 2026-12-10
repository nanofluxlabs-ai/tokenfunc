package model

import (
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/alicebob/miniredis/v2"
	"github.com/go-redis/redis/v8"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func useCooldownMiniRedis(t *testing.T) *miniredis.Miniredis {
	t.Helper()
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	previousEnabled, previousClient := common.RedisEnabled, common.RDB
	common.RedisEnabled, common.RDB = true, client
	ResetChannelCooldownForTest()
	t.Cleanup(func() {
		common.RedisEnabled, common.RDB = previousEnabled, previousClient
		require.NoError(t, client.Close())
		ResetChannelCooldownForTest()
	})
	return server
}

func TestChannelCooldownEntersOnceAtThresholdAndExpires(t *testing.T) {
	server := useCooldownMiniRedis(t)
	window, cooldown := time.Minute, 5*time.Minute

	for i := 1; i <= 2; i++ {
		count, entered, _ := RecordChannelCooldownFailure(22, 3, window, cooldown)
		assert.Equal(t, i, count)
		assert.False(t, entered)
		assert.False(t, IsChannelCoolingDown(22))
	}
	count, entered, until := RecordChannelCooldownFailure(22, 3, window, cooldown)
	assert.Equal(t, 3, count)
	assert.True(t, entered, "the third failure in the window enters cooldown")
	assert.True(t, IsChannelCoolingDown(22))
	assert.InDelta(t, cooldown.Seconds(), ChannelCooldownRemaining(22).Seconds(), 2)
	assert.False(t, until.IsZero())

	_, entered, _ = RecordChannelCooldownFailure(22, 3, window, cooldown)
	assert.False(t, entered, "failures during cooldown do not re-enter")
	assert.True(t, IsChannelDispatchBlocked(22))

	// 另一个实例：本地快照为空，刷新后从 Redis 看到同一个冷却
	ResetChannelCooldownForTest()
	assert.False(t, IsChannelCoolingDown(22))
	RefreshChannelCooldownSnapshot()
	assert.True(t, IsChannelCoolingDown(22), "instances converge through the shared snapshot")

	server.FastForward(cooldown + time.Second)
	RefreshChannelCooldownSnapshot()
	assert.False(t, IsChannelCoolingDown(22), "the channel returns to the pool when the cooldown expires")
	remaining, _ := server.HKeys(channelCooldownActiveKey)
	assert.Empty(t, remaining, "expired snapshot fields are pruned")
}

func TestChannelCooldownSuccessResetsCounterAndWindowExpires(t *testing.T) {
	server := useCooldownMiniRedis(t)
	window, cooldown := time.Minute, 5*time.Minute

	RecordChannelCooldownFailure(7, 3, window, cooldown)
	RecordChannelCooldownFailure(7, 3, window, cooldown)
	ClearChannelCooldownFailures(7)
	count, entered, _ := RecordChannelCooldownFailure(7, 3, window, cooldown)
	assert.Equal(t, 1, count, "a success clears the failure streak")
	assert.False(t, entered)

	server.FastForward(window + time.Second)
	count, _, _ = RecordChannelCooldownFailure(7, 3, window, cooldown)
	assert.Equal(t, 1, count, "the window expires on its own")
}

func TestChannelCooldownWorksWithoutRedis(t *testing.T) {
	previousEnabled, previousClient := common.RedisEnabled, common.RDB
	common.RedisEnabled, common.RDB = false, nil
	ResetChannelCooldownForTest()
	t.Cleanup(func() {
		common.RedisEnabled, common.RDB = previousEnabled, previousClient
		ResetChannelCooldownForTest()
	})

	RecordChannelCooldownFailure(9, 2, time.Minute, time.Minute)
	_, entered, _ := RecordChannelCooldownFailure(9, 2, time.Minute, time.Minute)
	assert.True(t, entered)
	assert.True(t, IsChannelCoolingDown(9))
	_, entered, _ = RecordChannelCooldownFailure(9, 2, time.Minute, time.Minute)
	assert.False(t, entered)

	channelCooldownMu.Lock()
	channelCooldownUntil[9] = time.Now().Add(-time.Second)
	channelCooldownMu.Unlock()
	RefreshChannelCooldownSnapshot()
	assert.False(t, IsChannelCoolingDown(9))
}

func TestChannelCooldownSoftExclusionFallsBackWhenAllCandidatesCool(t *testing.T) {
	useCooldownMiniRedis(t)
	for range 3 {
		RecordChannelCooldownFailure(9105, 3, time.Minute, time.Minute)
	}
	require.True(t, IsChannelCoolingDown(9105))

	assert.Equal(t, []int{9106}, excludeCoolingDownIDs([]int{9105, 9106}), "cooling channels are skipped while alternatives exist")
	assert.Equal(t, []int{9105}, excludeCoolingDownIDs([]int{9105}), "a lone cooling channel is still dispatched")
	assert.Equal(t, []int{9105}, excludeDispatchPausedIDs([]int{9105}), "the paused gate keeps the cooldown fallback")

	abilities := []Ability{{ChannelId: 9105}, {ChannelId: 9106}}
	kept := excludeCoolingDownAbilities(abilities)
	require.Len(t, kept, 1)
	assert.Equal(t, 9106, kept[0].ChannelId)
	assert.Len(t, excludeCoolingDownAbilities([]Ability{{ChannelId: 9105}}), 1)

	var bypassed []int
	previousHook := ChannelCooldownBypassHook
	ChannelCooldownBypassHook = func(ids []int) { bypassed = append(bypassed, ids...) }
	t.Cleanup(func() { ChannelCooldownBypassHook = previousHook })
	channelCooldownBypassLogged.Delete(9105)
	excludeCoolingDownIDs([]int{9105})
	excludeCoolingDownIDs([]int{9105})
	assert.Equal(t, []int{9105}, bypassed, "the bypass hook fires once per channel within the log gap")
}
