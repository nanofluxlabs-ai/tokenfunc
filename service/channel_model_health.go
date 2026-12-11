package service

import (
	"fmt"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/operation_setting"
)

// 外部渠道的模型级健康态（TokenFunc 二开）。与渠道级同在 channel_health_states：model 列为模型名的行即模型级。
//
//	推理结果 ──ok──→ 渠道级推理维度置 ok（v1 语义）+ 该模型置 ok
//	        └─失败─→ 渠道级证据（401 / 连不上 / 渠道配置坏 / 账户关键词）→ 渠道级计数，达阈值整渠道暂停
//	                 模型级证据（5xx / 408 / 探测 4xx）→ 该模型计数，达阈值只屏蔽该模型
//	                     └─ 同渠道多个模型短时间内一起坏 → 升级为整渠道暂停
//
// 模型级开关关闭或拿不到模型名时，模型级证据按 v1 计入渠道级。

// recordChannelInferenceOutcome 把一次推理结果按范围写入渠道级或模型级，返回渠道级的状态变化
func recordChannelInferenceOutcome(channel *model.Channel, modelName string, verdict ChannelHealthVerdict, scope ChannelHealthScope, immediateSuccess bool, source, detail string) (ChannelHealthTransition, error) {
	if channel == nil || !channel.GetIsExternal() || verdict == ChannelHealthVerdictIgnore {
		return ChannelHealthTransition{}, nil
	}
	modelName = strings.TrimSpace(modelName)
	modelLevel := modelName != "" && operation_setting.GetMonitorSetting().ExternalChannelModelHealthEnabled
	if verdict == ChannelHealthVerdictOK {
		// 任意模型推理成功都证明渠道活着：渠道级照 v1 恢复；该模型若有故障痕迹一并清除
		transition, err := recordChannelHealth(channel, inferenceDimension, verdict, immediateSuccess, source, detail)
		if err != nil {
			return transition, err
		}
		if modelName != "" && model.IsChannelModelPending(channel.Id, modelName) {
			if _, err := recordChannelModelHealth(channel, modelName, verdict, source, ""); err != nil {
				return transition, err
			}
		}
		return transition, nil
	}
	if verdict == ChannelHealthVerdictModelMissing {
		// 配置问题只算到该模型上；拿不到模型名或模型级关闭时忽略，不把配置错算到整渠道头上（与 v1 对 404 的处理一致）
		if !modelLevel {
			return ChannelHealthTransition{}, nil
		}
		_, err := recordChannelModelHealth(channel, modelName, verdict, source, detail)
		return ChannelHealthTransition{}, err
	}
	if scope == ChannelHealthScopeChannel || !modelLevel {
		return recordChannelHealth(channel, inferenceDimension, verdict, false, source, detail)
	}
	enteredFailed, err := recordChannelModelHealth(channel, modelName, verdict, source, detail)
	if err != nil || !enteredFailed {
		return ChannelHealthTransition{}, err
	}
	return escalateChannelIfManyModelsFailed(channel, source)
}

// recordChannelModelHealth 模型级单次流转：故障连续达阈值进入 failed，「上游不提供该模型」立即 failed，成功一次即恢复。
// 返回本次是否因故障进入 failed（model_missing 不返回 true，不参与升级）
func recordChannelModelHealth(channel *model.Channel, modelName string, verdict ChannelHealthVerdict, source, detail string) (bool, error) {
	ok := verdict == ChannelHealthVerdictOK
	missing := verdict == ChannelHealthVerdictModelMissing
	unlock := lockChannelHealth(channel.Id)
	defer unlock()

	state, err := model.GetChannelModelHealthState(channel.Id, modelName)
	if err != nil {
		return false, err
	}
	now := common.GetTimestamp()
	// 模型级行与渠道级共用推理维度字段，只是阈值不同：连败按模型级阈值，成功一次即恢复
	setting := operation_setting.GetMonitorSetting()
	dim := inferenceDimension(state, setting)
	dim.failThreshold = setting.ExternalChannelModelFailThreshold
	dim.recoverThreshold = 1
	enteredFailed, leftFailed := applyHealthResult(dim, ok, ok || missing, detail, now)
	if enteredFailed {
		state.FailedSince = now
	}
	// 原因跟着最近一次失败走：之前因 5xx 暂停、后来上游说没有这个模型，也改记为 model_missing
	newlyMissing := missing && state.FailReason != model.ChannelHealthFailReasonModelMissing
	switch {
	case ok:
		state.FailReason = ""
		state.FailedSince = 0
	case missing:
		state.FailReason = model.ChannelHealthFailReasonModelMissing
	default:
		state.FailReason = ""
	}
	if err := model.SaveChannelHealthState(state); err != nil {
		return false, err
	}
	if newlyMissing {
		recordHealthEvent(channel.Id, modelName, model.ChannelHealthDimensionInference, model.ChannelHealthEventModelMissing, source, detail)
		notifyChannelModelMissing(channel, modelName, detail)
		return false, nil
	}
	switch {
	case missing:
		// 已记过 model_missing，同一原因不重复记事件
	case enteredFailed:
		recordHealthEvent(channel.Id, modelName, model.ChannelHealthDimensionInference, model.ChannelHealthEventModelPaused, source, detail)
	case leftFailed:
		recordHealthEvent(channel.Id, modelName, model.ChannelHealthDimensionInference, model.ChannelHealthEventModelResumed, source, "")
	case !ok && source == model.ChannelHealthSourceRelay:
		recordHealthEvent(channel.Id, modelName, model.ChannelHealthDimensionInference, model.ChannelHealthEventRelayFailed, source, detail)
	case !ok:
		recordHealthEvent(channel.Id, modelName, model.ChannelHealthDimensionInference, model.ChannelHealthEventProbeFailed, source, detail)
	}
	return enteredFailed, nil
}

// notifyChannelModelMissing 上游不提供该模型：通知 Root 去改渠道配置（限频键按渠道 + 模型，频率受系统通知限频约束）
func notifyChannelModelMissing(channel *model.Channel, modelName, detail string) {
	subject := fmt.Sprintf("外部渠道「%s」（#%d）的上游不提供模型 %s", channel.Name, channel.Id, modelName)
	content := fmt.Sprintf("该模型已在此渠道上暂停派发（其他模型不受影响）。请从渠道模型列表移除 %s，或检查上游分组；上游加回后定时测试复探成功会自动恢复。上游返回：%s",
		modelName, common.LocalLogPreview(detail))
	common.SysLog(subject + "，" + content)
	NotifyRootUser(fmt.Sprintf("channel_model_missing_%d_%s", channel.Id, modelName), subject, content)
}

// escalateChannelIfManyModelsFailed 升级规则：failed 模型数 ≥ min(阈值, 渠道模型数)，且其中 ≥ min(2, 该数) 个在窗口内进入 failed，
// 说明是渠道整体故障而不是个别模型，整渠道暂停。渠道已暂停时不重复升级。
func escalateChannelIfManyModelsFailed(channel *model.Channel, source string) (ChannelHealthTransition, error) {
	if model.IsChannelDispatchPaused(channel.Id) {
		return ChannelHealthTransition{}, nil
	}
	setting := operation_setting.GetMonitorSetting()
	rows, err := model.ListFailedChannelModels(channel.Id, 0)
	if err != nil {
		return ChannelHealthTransition{}, err
	}
	// 上游不提供的模型是配置问题，不代表渠道故障：既不计入 failed，也不计入渠道模型总数
	failed := make([]*model.ChannelHealthState, 0, len(rows))
	missing := 0
	for _, row := range rows {
		if row.FailReason == model.ChannelHealthFailReasonModelMissing {
			missing++
			continue
		}
		failed = append(failed, row)
	}
	need := min(setting.ExternalChannelEscalateFailedModels, max(len(channel.GetModels())-missing, 1))
	if len(failed) < need {
		return ChannelHealthTransition{}, nil
	}
	windowStart := common.GetTimestamp() - int64(setting.ExternalChannelEscalateWindowSeconds)
	recent := 0
	names := make([]string, 0, len(failed))
	for _, state := range failed {
		names = append(names, state.Model)
		if state.FailedSince >= windowStart {
			recent++
		}
	}
	if recent < min(2, need) {
		return ChannelHealthTransition{}, nil
	}
	detail := fmt.Sprintf("%d models failed within %ds: %s", len(failed), setting.ExternalChannelEscalateWindowSeconds, strings.Join(names, ", "))
	recordHealthEvent(channel.Id, "", model.ChannelHealthDimensionInference, model.ChannelHealthEventEscalated, source, detail)
	return recordChannelHealth(channel, inferenceDimension, ChannelHealthVerdictPermanent, false, source, detail)
}

// RecordChannelProbeConfirmation 接口探测连败后推理确认的结果：
//   - 成功 → 接口探测误判，api 维度随推理恢复并记 probe_conflict
//   - 渠道级失败（连不上 / 401 / 渠道配置坏）→ 接口与推理两个独立证据，整渠道立即暂停
//   - 模型级失败（测试模型 5xx 等）→ 只说明测试模型坏，按普通推理结果计入该模型，避免一个坏测试模型拖停整渠道
func RecordChannelProbeConfirmation(channel *model.Channel, modelName string, verdict ChannelHealthVerdict, scope ChannelHealthScope, detail string) error {
	switch {
	case verdict == ChannelHealthVerdictIgnore:
		return nil
	case verdict == ChannelHealthVerdictOK:
		if _, err := recordChannelInferenceOutcome(channel, modelName, verdict, ChannelHealthScopeChannel, true, model.ChannelHealthSourceProbeConfirm, ""); err != nil {
			return err
		}
		recordHealthEvent(channel.Id, "", model.ChannelHealthDimensionApi, model.ChannelHealthEventProbeConflict, model.ChannelHealthSourceProbeConfirm,
			"api probe failed but inference succeeded; check the probe path")
		return nil
	case scope == ChannelHealthScopeChannel:
		_, err := recordChannelHealth(channel, inferenceDimension, ChannelHealthVerdictPermanent, false, model.ChannelHealthSourceProbeConfirm,
			"api probe failed and inference confirmation failed: "+detail)
		return err
	default:
		_, err := recordChannelInferenceOutcome(channel, modelName, verdict, scope, false, model.ChannelHealthSourceProbeConfirm, detail)
		return err
	}
}

// ResumeChannelDispatch 管理员手动恢复派发：渠道级推理 / 接口维度置 ok 并清零，清掉全部模型级状态。返回是否有状态被清除
func ResumeChannelDispatch(channel *model.Channel) (bool, error) {
	if channel == nil || !channel.GetIsExternal() {
		return false, nil
	}
	unlock := lockChannelHealth(channel.Id)
	state, err := model.GetChannelHealthState(channel.Id)
	if err != nil {
		unlock()
		return false, err
	}
	wasPaused := state.IsDispatchPaused()
	apiWasFailed := state.ApiHealth == model.ChannelHealthFailed
	changed := wasPaused || apiWasFailed || state.InferenceFailCount > 0 || state.ApiFailCount > 0
	if changed {
		if state.InferenceHealth == model.ChannelHealthFailed {
			state.InferenceHealth = model.ChannelHealthOK
		}
		if apiWasFailed {
			state.ApiHealth = model.ChannelHealthOK
		}
		state.InferenceFailCount, state.InferenceSuccessCount, state.LastInferenceError = 0, 0, ""
		state.ApiFailCount, state.ApiSuccessCount, state.LastApiError = 0, 0, ""
		if err := model.SaveChannelHealthState(state); err != nil {
			unlock()
			return false, err
		}
	}
	models, err := model.DeleteChannelModelHealthStates(channel.Id)
	unlock()
	if err != nil {
		return changed, err
	}
	if wasPaused {
		recordHealthEvent(channel.Id, "", model.ChannelHealthDimensionInference, model.ChannelHealthEventDispatchResumed, model.ChannelHealthSourceManual, "")
	}
	if apiWasFailed {
		recordHealthEvent(channel.Id, "", model.ChannelHealthDimensionApi, model.ChannelHealthEventApiRecovered, model.ChannelHealthSourceManual, "")
	}
	for _, modelName := range models {
		recordHealthEvent(channel.Id, modelName, model.ChannelHealthDimensionInference, model.ChannelHealthEventModelResumed, model.ChannelHealthSourceManual, "")
	}
	return changed || len(models) > 0, nil
}
