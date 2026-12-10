package model

import (
	"context"
	"strconv"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
)

// TokenFunc 二开：渠道冷却。
//
// 上游错误策略把一次失败判为 provider_fault 后在这里计数：固定窗口内达到阈值的渠道进入冷却，
// 冷却期间随机选渠道与亲和路径都跳过它，到期自动回池。不改 channels.status，和自动禁用（永久）、
// 外部渠道健康暂停（靠探测恢复）并存。
//
// 存储：Redis 为真相（多实例一致），每个实例定期把「冷却中」集合刷到本地 map，读路径零 Redis 调用；
// Redis 不可用时退化为进程内计数与状态，单实例仍然工作。

const (
	channelCooldownFailKeyPrefix  = "tokenfunc:channel_cooldown:fail:"
	channelCooldownUntilKeyPrefix = "tokenfunc:channel_cooldown:until:"
	channelCooldownActiveKey      = "tokenfunc:channel_cooldown:active"
	// ChannelCooldownRefreshInterval 各实例从 Redis 刷新本地冷却快照的间隔
	ChannelCooldownRefreshInterval = 5 * time.Second
	channelCooldownBypassLogGap    = time.Minute
)

// 窗口内计数：首次计数时设置窗口过期
const channelCooldownCountScript = `
local n = redis.call('INCR', KEYS[1])
if n == 1 then redis.call('EXPIRE', KEYS[1], ARGV[1]) end
return n`

type channelCooldownLocalCounter struct {
	count     int
	windowEnd time.Time
}

var (
	channelCooldownMu sync.RWMutex
	// channelCooldownUntil 本地快照：channelId → 冷却到期时间
	channelCooldownUntil = map[int]time.Time{}
	// channelCooldownCounters 无 Redis 时的计数
	channelCooldownCounters = map[int]*channelCooldownLocalCounter{}
	// channelCooldownPending 本实例计过数、成功时需要清零的渠道
	channelCooldownPending = map[int]struct{}{}
	// channelCooldownBypassLogged 软排除回退的限频日志：channelId → 上次记录时间
	channelCooldownBypassLogged sync.Map
	// ChannelCooldownBypassHook 软排除回退时的回调（service 层挂事件记录），可为 nil
	ChannelCooldownBypassHook func(channelIDs []int)
)

func channelCooldownRedisReady() bool {
	return common.RedisEnabled && common.RDB != nil
}

// RecordChannelCooldownFailure 记一次 provider_fault。窗口内计数达到阈值时进入冷却并清零计数。
// 返回当前计数、本次是否由本实例让渠道进入冷却、冷却到期时间（未进入冷却时为零值）。
func RecordChannelCooldownFailure(channelID, threshold int, window, cooldown time.Duration) (count int, entered bool, until time.Time) {
	if channelID <= 0 || threshold <= 0 || window <= 0 || cooldown <= 0 {
		return 0, false, time.Time{}
	}
	if existing, cooling := channelCooldownUntilOf(channelID); cooling {
		return 0, false, existing
	}
	count = incrementChannelCooldownFailure(channelID, window)
	if count < threshold {
		return count, false, time.Time{}
	}
	until, entered = enterChannelCooldown(channelID, cooldown)
	resetChannelCooldownFailure(channelID)
	return count, entered, until
}

// ClearChannelCooldownFailures relay 成功后清零本实例计过数的渠道（只对计过数的渠道写，避免热路径每次成功都碰 Redis）
func ClearChannelCooldownFailures(channelID int) {
	channelCooldownMu.Lock()
	_, pending := channelCooldownPending[channelID]
	delete(channelCooldownPending, channelID)
	delete(channelCooldownCounters, channelID)
	channelCooldownMu.Unlock()
	if !pending || !channelCooldownRedisReady() {
		return
	}
	if err := common.RDB.Del(context.Background(), channelCooldownFailKeyPrefix+strconv.Itoa(channelID)).Err(); err != nil {
		common.SysLog(common.LogText("channel cooldown counter reset failed: channel_id=%d, err=%v", channelID, err))
	}
}

// IsChannelCoolingDown 渠道是否在冷却中（读本地快照）
func IsChannelCoolingDown(channelID int) bool {
	_, cooling := channelCooldownUntilOf(channelID)
	return cooling
}

// ChannelCooldownRemaining 冷却剩余时长；不在冷却中返回 0
func ChannelCooldownRemaining(channelID int) time.Duration {
	until, cooling := channelCooldownUntilOf(channelID)
	if !cooling {
		return 0
	}
	return time.Until(until)
}

// IsChannelDispatchBlocked 健康暂停或冷却中，派发都要绕开
func IsChannelDispatchBlocked(channelID int) bool {
	return IsChannelDispatchPaused(channelID) || IsChannelCoolingDown(channelID)
}

func channelCooldownUntilOf(channelID int) (time.Time, bool) {
	channelCooldownMu.RLock()
	until, ok := channelCooldownUntil[channelID]
	channelCooldownMu.RUnlock()
	if !ok || !time.Now().Before(until) {
		return time.Time{}, false
	}
	return until, true
}

func incrementChannelCooldownFailure(channelID int, window time.Duration) int {
	channelCooldownMu.Lock()
	channelCooldownPending[channelID] = struct{}{}
	channelCooldownMu.Unlock()
	if channelCooldownRedisReady() {
		result, err := common.RDB.Eval(context.Background(), channelCooldownCountScript,
			[]string{channelCooldownFailKeyPrefix + strconv.Itoa(channelID)}, int(window.Seconds())).Int()
		if err == nil {
			return result
		}
		common.SysLog(common.LogText("channel cooldown counter failed, falling back to local: channel_id=%d, err=%v", channelID, err))
	}
	now := time.Now()
	channelCooldownMu.Lock()
	defer channelCooldownMu.Unlock()
	counter, ok := channelCooldownCounters[channelID]
	if !ok || !now.Before(counter.windowEnd) {
		counter = &channelCooldownLocalCounter{windowEnd: now.Add(window)}
		channelCooldownCounters[channelID] = counter
	}
	counter.count++
	return counter.count
}

func resetChannelCooldownFailure(channelID int) {
	channelCooldownMu.Lock()
	delete(channelCooldownCounters, channelID)
	delete(channelCooldownPending, channelID)
	channelCooldownMu.Unlock()
	if channelCooldownRedisReady() {
		_ = common.RDB.Del(context.Background(), channelCooldownFailKeyPrefix+strconv.Itoa(channelID)).Err()
	}
}

// enterChannelCooldown 让渠道进入冷却；多实例同时到阈值时只有 SET NX 成功的实例算「本次进入」，负责通知
func enterChannelCooldown(channelID int, cooldown time.Duration) (time.Time, bool) {
	until := time.Now().Add(cooldown)
	entered := true
	if channelCooldownRedisReady() {
		ctx := context.Background()
		key := channelCooldownUntilKeyPrefix + strconv.Itoa(channelID)
		set, err := common.RDB.SetNX(ctx, key, strconv.FormatInt(until.Unix(), 10), cooldown).Result()
		if err != nil {
			common.SysLog(common.LogText("channel cooldown enter failed, falling back to local: channel_id=%d, err=%v", channelID, err))
		} else {
			entered = set
			if !set {
				if raw, err := common.RDB.Get(ctx, key).Result(); err == nil {
					if existing, err := strconv.ParseInt(raw, 10, 64); err == nil {
						until = time.Unix(existing, 0)
					}
				}
			}
			if err := common.RDB.HSet(ctx, channelCooldownActiveKey, strconv.Itoa(channelID), strconv.FormatInt(until.Unix(), 10)).Err(); err != nil {
				common.SysLog(common.LogText("channel cooldown snapshot write failed: channel_id=%d, err=%v", channelID, err))
			}
		}
	}
	channelCooldownMu.Lock()
	if existing, ok := channelCooldownUntil[channelID]; ok && time.Now().Before(existing) && !channelCooldownRedisReady() {
		until, entered = existing, false
	}
	channelCooldownUntil[channelID] = until
	channelCooldownMu.Unlock()
	return until, entered
}

// RefreshChannelCooldownSnapshot 从 Redis 重建本地「冷却中」集合，并顺手删掉已过期的字段；无 Redis 时只清理本地过期项
func RefreshChannelCooldownSnapshot() {
	now := time.Now()
	if !channelCooldownRedisReady() {
		channelCooldownMu.Lock()
		for id, until := range channelCooldownUntil {
			if !now.Before(until) {
				delete(channelCooldownUntil, id)
			}
		}
		channelCooldownMu.Unlock()
		return
	}
	ctx := context.Background()
	fields, err := common.RDB.HGetAll(ctx, channelCooldownActiveKey).Result()
	if err != nil {
		common.SysLog(common.LogText("channel cooldown snapshot read failed: err=%v", err))
		return
	}
	fresh := make(map[int]time.Time, len(fields))
	for field, raw := range fields {
		id, idErr := strconv.Atoi(field)
		untilUnix, untilErr := strconv.ParseInt(raw, 10, 64)
		until := time.Unix(untilUnix, 0)
		if idErr != nil || untilErr != nil || !now.Before(until) {
			_ = common.RDB.HDel(ctx, channelCooldownActiveKey, field).Err()
			continue
		}
		// until 键的 TTL 才是真相：到期或被管理员手工删除（提前解除冷却）都以它为准
		if exists, err := common.RDB.Exists(ctx, channelCooldownUntilKeyPrefix+field).Result(); err == nil && exists == 0 {
			_ = common.RDB.HDel(ctx, channelCooldownActiveKey, field).Err()
			continue
		}
		fresh[id] = until
	}
	channelCooldownMu.Lock()
	channelCooldownUntil = fresh
	channelCooldownMu.Unlock()
}

// StartChannelCooldownRefresher 周期刷新本地冷却快照，随进程生命周期运行
func StartChannelCooldownRefresher() {
	ticker := time.NewTicker(ChannelCooldownRefreshInterval)
	defer ticker.Stop()
	for range ticker.C {
		RefreshChannelCooldownSnapshot()
	}
}

// excludeCoolingDownIDs 软排除：去掉冷却中的渠道；去空了就回退原候选（单渠道分组不能因冷却全模型 503）
func excludeCoolingDownIDs(ids []int) []int {
	if len(ids) == 0 {
		return ids
	}
	channelCooldownMu.RLock()
	empty := len(channelCooldownUntil) == 0
	channelCooldownMu.RUnlock()
	if empty {
		return ids
	}
	kept := make([]int, 0, len(ids))
	for _, id := range ids {
		if IsChannelCoolingDown(id) {
			continue
		}
		kept = append(kept, id)
	}
	if len(kept) == 0 {
		noteChannelCooldownBypass(ids)
		return ids
	}
	return kept
}

// excludeCoolingDownAbilities DB 分发路径的软排除，语义同 excludeCoolingDownIDs
func excludeCoolingDownAbilities(abilities []Ability) []Ability {
	if len(abilities) == 0 {
		return abilities
	}
	channelCooldownMu.RLock()
	empty := len(channelCooldownUntil) == 0
	channelCooldownMu.RUnlock()
	if empty {
		return abilities
	}
	kept := make([]Ability, 0, len(abilities))
	for _, ability := range abilities {
		if IsChannelCoolingDown(ability.ChannelId) {
			continue
		}
		kept = append(kept, ability)
	}
	if len(kept) == 0 {
		ids := make([]int, 0, len(abilities))
		for _, ability := range abilities {
			ids = append(ids, ability.ChannelId)
		}
		noteChannelCooldownBypass(ids)
		return abilities
	}
	return kept
}

func noteChannelCooldownBypass(ids []int) {
	now := time.Now()
	if last, ok := channelCooldownBypassLogged.Load(ids[0]); ok && now.Sub(last.(time.Time)) < channelCooldownBypassLogGap {
		return
	}
	channelCooldownBypassLogged.Store(ids[0], now)
	common.SysLog(common.LogText("all candidate channels are cooling down, dispatching to them anyway: channels=%v", ids))
	if ChannelCooldownBypassHook != nil {
		ChannelCooldownBypassHook(ids)
	}
}

// ResetChannelCooldownForTest 清空进程内冷却状态（测试夹具用，跨包测试也要用）
func ResetChannelCooldownForTest() {
	channelCooldownMu.Lock()
	channelCooldownUntil = map[int]time.Time{}
	channelCooldownCounters = map[int]*channelCooldownLocalCounter{}
	channelCooldownPending = map[int]struct{}{}
	channelCooldownMu.Unlock()
	channelCooldownBypassLogged = sync.Map{}
}
