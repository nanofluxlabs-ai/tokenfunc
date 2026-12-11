package service

import (
	"fmt"
	"strings"
	"sync"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
)

// 外部渠道健康态状态机（TokenFunc 二开）。
// 所有写路径（快探 / 定时测试 / relay / 手动测试）都经这里：更新计数与维度健康、写事件、同步暂停派发集合。
// 失败处置统一为「软屏蔽」：不改 channels.status，只在分发时跳过；恢复后自动继续派发。
// 渠道级只由推理维度决定是否暂停；api 维度只作信息与触发推理确认。模型级见 channel_model_health.go。
// 推理成功（定时测试 / relay / 手动测试）证明 base_url 可达且 key 有效，正是接口探测要验证的全部：
// 推理维度判定为 ok 时，api 维度若处于 failed 一并恢复；反向不联动（推理失败不能推出接口不通）。

// ChannelHealthTransition 一次记录引起的状态变化
type ChannelHealthTransition struct {
	Paused        bool // 本次从可派发变为暂停派发
	Resumed       bool // 本次从暂停派发恢复
	EnteredFailed bool // 本次记录的维度进入 failed（api 维度不暂停派发，靠它触发推理确认）
}

// healthDimension 把 api / inference 两个维度的字段抽成同一套游标，状态流转逻辑只写一份
type healthDimension struct {
	name             string
	health           *string
	failCount        *int
	successCount     *int
	lastProbeAt      *int64
	lastError        *string
	failThreshold    int
	recoverThreshold int
}

func apiDimension(state *model.ChannelHealthState, setting *operation_setting.MonitorSetting) healthDimension {
	return healthDimension{
		name:             model.ChannelHealthDimensionApi,
		health:           &state.ApiHealth,
		failCount:        &state.ApiFailCount,
		successCount:     &state.ApiSuccessCount,
		lastProbeAt:      &state.LastApiProbeAt,
		lastError:        &state.LastApiError,
		failThreshold:    setting.ExternalChannelFastProbeFailThreshold,
		recoverThreshold: setting.ExternalChannelFastProbeRecoverThreshold,
	}
}

func inferenceDimension(state *model.ChannelHealthState, setting *operation_setting.MonitorSetting) healthDimension {
	return healthDimension{
		name:             model.ChannelHealthDimensionInference,
		health:           &state.InferenceHealth,
		failCount:        &state.InferenceFailCount,
		successCount:     &state.InferenceSuccessCount,
		lastProbeAt:      &state.LastInferenceProbeAt,
		lastError:        &state.LastInferenceError,
		failThreshold:    setting.ExternalChannelInferenceFailThreshold,
		recoverThreshold: setting.ExternalChannelInferenceRecoverThreshold,
	}
}

// applyHealthResult 单维度流转。immediate=true 时成功直接置 ok（relay / 手动测试）、失败直接置 failed（永久故障），
// 否则成功要在 failed 态下连续达恢复阈值，失败要连续达失败阈值。返回 (本次进入 failed, 本次离开 failed)。
func applyHealthResult(dim healthDimension, ok bool, immediate bool, detail string, now int64) (bool, bool) {
	*dim.lastProbeAt = now
	if ok {
		*dim.lastError = ""
		wasFailed := *dim.health == model.ChannelHealthFailed
		if wasFailed && !immediate {
			*dim.successCount++
			if *dim.successCount < dim.recoverThreshold {
				return false, false
			}
		}
		*dim.health = model.ChannelHealthOK
		*dim.failCount = 0
		*dim.successCount = 0
		return false, wasFailed
	}
	*dim.lastError = detail
	*dim.successCount = 0
	*dim.failCount++
	if *dim.health == model.ChannelHealthFailed {
		return false, false
	}
	if immediate || *dim.failCount >= dim.failThreshold {
		*dim.health = model.ChannelHealthFailed
		return true, false
	}
	return false, false
}

// channelHealthLocks 同一渠道的读改写串行化，避免快探与 relay 并发时互相覆盖计数
var channelHealthLocks sync.Map

func lockChannelHealth(channelId int) func() {
	value, _ := channelHealthLocks.LoadOrStore(channelId, &sync.Mutex{})
	mu := value.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}

// recordChannelHealth 把一次判定写入状态机。verdict 为 ignore 时不碰状态；immediateSuccess 只对成功生效（relay / 手动测试一次成功即恢复）。
func recordChannelHealth(channel *model.Channel, pick func(*model.ChannelHealthState, *operation_setting.MonitorSetting) healthDimension, verdict ChannelHealthVerdict, immediateSuccess bool, source string, detail string) (ChannelHealthTransition, error) {
	transition := ChannelHealthTransition{}
	if channel == nil || !channel.GetIsExternal() || verdict == ChannelHealthVerdictIgnore {
		return transition, nil
	}
	ok := verdict == ChannelHealthVerdictOK
	immediate := (ok && immediateSuccess) || verdict == ChannelHealthVerdictPermanent
	unlock := lockChannelHealth(channel.Id)
	defer unlock()

	state, err := model.GetChannelHealthState(channel.Id)
	if err != nil {
		return transition, err
	}
	setting := operation_setting.GetMonitorSetting()
	dim := pick(state, setting)
	pausedBefore := state.IsDispatchPaused()
	enteredFailed, leftFailed := applyHealthResult(dim, ok, immediate, detail, common.GetTimestamp())
	// 推理维度最终判定为 ok 时联动 api 维度：failed 置 ok 并清零；ok 态只清零未达阈值的失败计数；
	// unknown（从未探测）不动，不凭推理结果冒出「接口可用」徽章。LastApiProbeAt 保持，这不是一次探测。
	apiLeftFailed := false
	if ok && dim.name == model.ChannelHealthDimensionInference && state.InferenceHealth == model.ChannelHealthOK && state.ApiHealth != model.ChannelHealthUnknown {
		apiLeftFailed = state.ApiHealth == model.ChannelHealthFailed
		state.ApiHealth = model.ChannelHealthOK
		state.ApiFailCount = 0
		state.ApiSuccessCount = 0
		state.LastApiError = ""
	}
	if err := model.SaveChannelHealthState(state); err != nil {
		return transition, err
	}
	pausedAfter := state.IsDispatchPaused()
	transition.Paused = !pausedBefore && pausedAfter
	transition.Resumed = pausedBefore && !pausedAfter
	transition.EnteredFailed = enteredFailed

	// api 维度不参与派发判定，进入 / 离开 failed 用单独的事件类型
	pausedKind, resumedKind := model.ChannelHealthEventDispatchPaused, model.ChannelHealthEventDispatchResumed
	if dim.name == model.ChannelHealthDimensionApi {
		pausedKind, resumedKind = model.ChannelHealthEventApiFailed, model.ChannelHealthEventApiRecovered
	}
	switch {
	case enteredFailed:
		recordHealthEvent(channel.Id, "", dim.name, pausedKind, source, detail)
	case leftFailed:
		recordHealthEvent(channel.Id, "", dim.name, resumedKind, source, "")
	case !ok && source == model.ChannelHealthSourceRelay:
		recordHealthEvent(channel.Id, "", dim.name, model.ChannelHealthEventRelayFailed, source, detail)
	case !ok:
		recordHealthEvent(channel.Id, "", dim.name, model.ChannelHealthEventProbeFailed, source, detail)
	}
	if apiLeftFailed {
		recordHealthEvent(channel.Id, "", model.ChannelHealthDimensionApi, model.ChannelHealthEventApiRecovered, source, "inference succeeded")
	}
	if transition.Paused {
		notifyChannelHealth(channel, fmt.Sprintf("外部渠道「%s」（#%d）已暂停派发", channel.Name, channel.Id), fmt.Sprintf("维度：%s，来源：%s，原因：%s", dim.name, source, common.LocalLogPreview(detail)))
	}
	if transition.Resumed {
		notifyChannelHealth(channel, fmt.Sprintf("外部渠道「%s」（#%d）已恢复派发", channel.Name, channel.Id), fmt.Sprintf("维度：%s，来源：%s", dim.name, source))
	}
	return transition, nil
}

func recordHealthEvent(channelId int, modelName, dimension, kind, source, detail string) {
	if err := model.RecordChannelHealthEvent(channelId, modelName, dimension, kind, source, detail); err != nil {
		common.SysLog(fmt.Sprintf("failed to record channel health event: channel_id=%d, kind=%s, error=%v", channelId, kind, err))
	}
}

func notifyChannelHealth(channel *model.Channel, subject, content string) {
	common.SysLog(subject + "，" + content)
	NotifyRootUser(fmt.Sprintf("channel_health_%d", channel.Id), subject, content)
}

// RecordChannelApiProbe 记录一次接口探测（快探）结果。api 维度不参与派发判定，进入 failed 时由调用方发起推理确认
func RecordChannelApiProbe(channel *model.Channel, verdict ChannelHealthVerdict, detail string) (ChannelHealthTransition, error) {
	return recordChannelHealth(channel, apiDimension, verdict, false, model.ChannelHealthSourceFastProbe, detail)
}

// RecordChannelInferenceProbe 记录一次定时测试（活性探针或定向复探）的推理结果；modelName 为被测模型
func RecordChannelInferenceProbe(channel *model.Channel, modelName string, verdict ChannelHealthVerdict, scope ChannelHealthScope, detail string) (ChannelHealthTransition, error) {
	return recordChannelInferenceOutcome(channel, modelName, verdict, scope, false, model.ChannelHealthSourceScheduledTest, detail)
}

// RecordChannelManualTestSuccess 手动测试成功：渠道级推理维度与被测模型直接置 ok；失败不计数（手动测试可能带错模型）
func RecordChannelManualTestSuccess(channel *model.Channel, modelName string) {
	if _, err := recordChannelInferenceOutcome(channel, modelName, ChannelHealthVerdictOK, ChannelHealthScopeChannel, true, model.ChannelHealthSourceManualTest, ""); err != nil {
		common.SysLog(fmt.Sprintf("failed to record manual test success: channel_id=%d, error=%v", channel.Id, err))
	}
}

// resolveExternalChannel relay 循环首次尝试拿到的 channel 只有 Id / Type / Name（分发中间件已选好渠道），
// 不带 IsExternal 等字段；按 Id 从渠道缓存取完整渠道再判断是否外部渠道。
func resolveExternalChannel(channel *model.Channel) *model.Channel {
	if channel == nil {
		return nil
	}
	if channel.IsExternal == nil {
		cached, err := model.CacheGetChannel(channel.Id)
		if err != nil {
			return nil
		}
		channel = cached
	}
	if !channel.GetIsExternal() {
		return nil
	}
	return channel
}

// RecordExternalChannelRelaySuccess relay 成功：渠道级推理维度与该模型直接置 ok 并清零计数。
// 只对有待清除状态的渠道 / 模型写库，避免热路径每个请求都落一次 DB。
func RecordExternalChannelRelaySuccess(channel *model.Channel, modelName string) {
	if channel == nil || (!model.IsChannelInferencePending(channel.Id) && !model.IsChannelModelPending(channel.Id, modelName)) {
		return
	}
	channel = resolveExternalChannel(channel)
	if channel == nil {
		return
	}
	if _, err := recordChannelInferenceOutcome(channel, modelName, ChannelHealthVerdictOK, ChannelHealthScopeChannel, true, model.ChannelHealthSourceRelay, ""); err != nil {
		common.SysLog(fmt.Sprintf("failed to record relay success: channel_id=%d, error=%v", channel.Id, err))
	}
}

// RecordExternalChannelRelayFailure relay 失败：按分类器判定写入渠道级或该模型（临时故障按阈值，永久故障立即暂停整渠道）
func RecordExternalChannelRelayFailure(channel *model.Channel, modelName string, err *types.NewAPIError) {
	verdict := ClassifyChannelHealthFailure(err, ChannelHealthFailureFromRelay)
	if verdict == ChannelHealthVerdictOK || verdict == ChannelHealthVerdictIgnore {
		return
	}
	channel = resolveExternalChannel(channel)
	if channel == nil {
		return
	}
	detail := fmt.Sprintf("HTTP %d: %s", err.StatusCode, err.MaskSensitiveErrorWithStatusCode())
	if _, recordErr := recordChannelInferenceOutcome(channel, modelName, verdict, ClassifyChannelHealthScope(err, verdict), false, model.ChannelHealthSourceRelay, detail); recordErr != nil {
		common.SysLog(fmt.Sprintf("failed to record relay failure: channel_id=%d, error=%v", channel.Id, recordErr))
	}
}

// ExternalChannelTestModel 外部渠道定时测试用的模型：配置了测试模型就用它；否则在渠道模型里挑基准价最低的按量计费模型
// （倍率 × (1 + 补全倍率)，按次计费与未定价的跳过，避免拿图片 / 视频模型探活）；都不满足时取第一个模型。
// 它只回答「渠道活着吗」，模型级问题由真实流量负责。
func ExternalChannelTestModel(channel *model.Channel) string {
	if channel.TestModel != nil && strings.TrimSpace(*channel.TestModel) != "" {
		return strings.TrimSpace(*channel.TestModel)
	}
	models := channel.GetModels()
	cheapest := ""
	cheapestCost := 0.0
	for _, name := range models {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		if _, perCall := ratio_setting.GetModelPrice(name, false); perCall {
			continue
		}
		ratio, priced, _ := ratio_setting.GetModelRatio(name)
		if !priced {
			continue
		}
		cost := ratio * (1 + ratio_setting.GetCompletionRatio(name))
		if cheapest == "" || cost < cheapestCost {
			cheapest, cheapestCost = name, cost
		}
	}
	if cheapest != "" {
		return cheapest
	}
	for _, name := range models {
		if name = strings.TrimSpace(name); name != "" {
			return name
		}
	}
	return ""
}

// isExternalChannel 按渠道缓存判断是否外部渠道；缓存取不到时按非外部处理（保持上游行为）
func isExternalChannel(channelId int) bool {
	channel, err := model.CacheGetChannel(channelId)
	return err == nil && channel.GetIsExternal()
}
