import type { Channel, ChannelHealthState } from '../types'

export type ChannelHealthValue = ChannelHealthState['api_health']

/** 外部渠道才有健康态；非外部渠道一律视为未标记 */
export function isExternalChannel(channel: Pick<Channel, 'is_external'>) {
  return channel.is_external === true
}

/** 整渠道暂停派发：只看推理维度（与后端 IsDispatchPaused 同口径）；接口维度只是信息 */
export function isDispatchPaused(
  channel: Pick<Channel, 'is_external' | 'health_state'>
) {
  if (!isExternalChannel(channel) || !channel.health_state) {
    return false
  }
  const state = channel.health_state
  return state.dispatch_paused === true || state.inference_health === 'failed'
}

/** 在该渠道上被屏蔽的模型（模型级 failed），按模型名排序 */
export function pausedChannelModels(
  channel: Pick<Channel, 'is_external' | 'model_health_states'>
): ChannelHealthState[] {
  if (!isExternalChannel(channel)) {
    return []
  }
  return (channel.model_health_states ?? [])
    .filter((state) => state.inference_health === 'failed')
    .sort((a, b) => a.model.localeCompare(b.model))
}

/** 模型级暂停是否因为上游不提供该模型（配置问题，需改渠道模型列表） */
export function isUpstreamModelMissing(
  state: Pick<ChannelHealthState, 'fail_reason'>
) {
  return state.fail_reason === 'model_missing'
}

/** 渠道上有可以手动清除的屏蔽（整渠道暂停或任一模型被屏蔽） */
export function hasResumableHealthBlock(
  channel: Pick<Channel, 'is_external' | 'health_state' | 'model_health_states'>
) {
  return isDispatchPaused(channel) || pausedChannelModels(channel).length > 0
}
