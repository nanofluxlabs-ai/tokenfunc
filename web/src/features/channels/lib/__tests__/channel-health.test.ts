import { describe, expect, it } from 'vitest'

import type { ChannelHealthState } from '../../types'
import {
  hasResumableHealthBlock,
  isDispatchPaused,
  isExternalChannel,
  isUpstreamModelMissing,
  pausedChannelModels,
} from '../channel-health'

function state(
  overrides: Partial<ChannelHealthState> = {}
): ChannelHealthState {
  return {
    channel_id: 1,
    model: '',
    api_health: 'unknown',
    inference_health: 'unknown',
    api_fail_count: 0,
    inference_fail_count: 0,
    last_api_probe_at: 0,
    last_inference_probe_at: 0,
    last_api_error: '',
    last_inference_error: '',
    failed_since: 0,
    fail_reason: '',
    updated_at: 0,
    dispatch_paused: false,
    ...overrides,
  }
}

/** 模型级行：与渠道级同结构，只用推理维度字段 */
function modelState(
  model: string,
  health: ChannelHealthState['inference_health']
): ChannelHealthState {
  return state({
    model,
    inference_health: health,
    inference_fail_count: health === 'failed' ? 2 : 1,
    dispatch_paused: health === 'failed',
  })
}

describe('isExternalChannel', () => {
  it('treats only an explicit true flag as external', () => {
    expect(isExternalChannel({ is_external: true })).toBe(true)
    expect(isExternalChannel({ is_external: false })).toBe(false)
    expect(isExternalChannel({ is_external: null })).toBe(false)
    expect(isExternalChannel({})).toBe(false)
  })
})

describe('isDispatchPaused', () => {
  it('never pauses a non-external channel even with a failed state', () => {
    expect(
      isDispatchPaused({
        is_external: false,
        health_state: state({
          inference_health: 'failed',
          dispatch_paused: true,
        }),
      })
    ).toBe(false)
  })

  it('does not pause when only the API probe failed', () => {
    expect(
      isDispatchPaused({
        is_external: true,
        health_state: state({ api_health: 'failed' }),
      })
    ).toBe(false)
  })

  it('pauses when inference failed or the server already derived it', () => {
    expect(
      isDispatchPaused({
        is_external: true,
        health_state: state({ inference_health: 'failed' }),
      })
    ).toBe(true)
    expect(
      isDispatchPaused({
        is_external: true,
        health_state: state({ dispatch_paused: true }),
      })
    ).toBe(true)
  })

  it('does not pause an external channel without a state or with healthy dimensions', () => {
    expect(isDispatchPaused({ is_external: true, health_state: null })).toBe(
      false
    )
    expect(
      isDispatchPaused({
        is_external: true,
        health_state: state({ api_health: 'ok', inference_health: 'ok' }),
      })
    ).toBe(false)
  })
})

describe('pausedChannelModels', () => {
  it('lists only failed models of an external channel, sorted by name', () => {
    const channel = {
      is_external: true,
      model_health_states: [
        modelState('o3', 'failed'),
        modelState('gpt-4o', 'ok'),
        modelState('claude', 'failed'),
      ],
    }
    expect(pausedChannelModels(channel).map((s) => s.model)).toEqual([
      'claude',
      'o3',
    ])
    expect(pausedChannelModels({ ...channel, is_external: false })).toEqual([])
    expect(pausedChannelModels({ is_external: true })).toEqual([])
  })
})

describe('hasResumableHealthBlock', () => {
  it('is true for a paused channel or any paused model, false otherwise', () => {
    expect(
      hasResumableHealthBlock({
        is_external: true,
        health_state: state({ inference_health: 'failed' }),
      })
    ).toBe(true)
    expect(
      hasResumableHealthBlock({
        is_external: true,
        health_state: state(),
        model_health_states: [modelState('o3', 'failed')],
      })
    ).toBe(true)
    expect(
      hasResumableHealthBlock({
        is_external: true,
        health_state: state({ api_health: 'failed' }),
        model_health_states: [modelState('o3', 'ok')],
      })
    ).toBe(false)
  })
})

describe('isUpstreamModelMissing', () => {
  it('is true only for the model_missing reason', () => {
    expect(isUpstreamModelMissing({ fail_reason: 'model_missing' })).toBe(true)
    expect(isUpstreamModelMissing({ fail_reason: '' })).toBe(false)
  })
})
