import { useTranslation } from 'react-i18next'

import { StatusBadge } from '@/components/status-badge'
import {
  Tooltip,
  TooltipContent,
  TooltipProvider,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import { formatTimestampToDate } from '@/lib/format'

import {
  isExternalChannel,
  isUpstreamModelMissing,
  pausedChannelModels,
  type ChannelHealthValue,
} from '../lib/channel-health'
import type { Channel } from '../types'

/** 小号浅底圆角标签：比表格正文小一号，不抢渠道名称的视觉 */
const HEALTH_BADGE_CLASS =
  // 表格对 td 内所有元素强制 font-size: inherit，这里要用 ! 才能压到 12px
  'h-4 rounded-md bg-current/10 px-1 text-xs! leading-none font-medium'

type HealthDimensionBadgeProps = {
  label: string
  /** 该维度 failed 时 tooltip 的说明：推理维度暂停派发，接口维度只触发推理确认 */
  failedHint: string
  health: ChannelHealthValue
  lastProbeAt: number
  lastError: string
  failCount: number
}

/** 单个维度的「↑ / ↓」徽标；unknown（从未探测）不显示 */
function HealthDimensionBadge(props: HealthDimensionBadgeProps) {
  const { t } = useTranslation()
  if (props.health === 'unknown') {
    return null
  }
  const failed = props.health === 'failed'
  const label = `${props.label} ${failed ? '↓' : '↑'}`
  return (
    <TooltipProvider delay={100}>
      <Tooltip>
        <TooltipTrigger render={<span />}>
          <StatusBadge
            label={label}
            variant={failed ? 'danger' : 'success'}
            size='sm'
            copyable={false}
            className={HEALTH_BADGE_CLASS}
            aria-label={
              failed
                ? t('{{dimension}} unavailable', { dimension: props.label })
                : t('{{dimension}} available', { dimension: props.label })
            }
          />
        </TooltipTrigger>
        <TooltipContent side='top' className='max-w-xs'>
          <div className='space-y-1 text-xs'>
            <div>{failed ? props.failedHint : t('Last probe succeeded.')}</div>
            {props.lastProbeAt > 0 && (
              <div>
                {t('Time:')} {formatTimestampToDate(props.lastProbeAt)}
              </div>
            )}
            {props.failCount > 0 && (
              <div>
                {t('Consecutive failures:')} {props.failCount}
              </div>
            )}
            {props.lastError && (
              <div className='wrap-anywhere'>
                {t('Reason:')} {props.lastError}
              </div>
            )}
          </div>
        </TooltipContent>
      </Tooltip>
    </TooltipProvider>
  )
}

/** 「N 个模型暂停」：该渠道上被屏蔽的模型，tooltip 列出模型、原因与时间 */
function PausedModelsBadge(props: { channel: Channel }) {
  const { t } = useTranslation()
  const paused = pausedChannelModels(props.channel)
  if (paused.length === 0) {
    return null
  }
  return (
    <TooltipProvider delay={100}>
      <Tooltip>
        <TooltipTrigger render={<span />}>
          <StatusBadge
            label={t('{{count}} models paused', { count: paused.length })}
            variant='warning'
            size='sm'
            copyable={false}
            className={HEALTH_BADGE_CLASS}
          />
        </TooltipTrigger>
        <TooltipContent side='top' className='max-w-sm'>
          <div className='space-y-2 text-xs'>
            <div>
              {t(
                'These models are skipped on this channel; other models still dispatch. Each recovers after one successful request or reprobe.'
              )}
            </div>
            {paused.map((state) => (
              <div key={state.model} className='space-y-0.5'>
                <div className='font-mono font-medium'>{state.model}</div>
                {state.failed_since > 0 && (
                  <div>
                    {t('Since:')} {formatTimestampToDate(state.failed_since)}
                  </div>
                )}
                {isUpstreamModelMissing(state) && (
                  <div className='text-destructive'>
                    {t(
                      'The upstream does not provide this model. Remove it from the channel model list or check the upstream group.'
                    )}
                  </div>
                )}
                {state.last_inference_error && (
                  <div className='wrap-anywhere'>
                    {t('Reason:')} {state.last_inference_error}
                  </div>
                )}
              </div>
            ))}
          </div>
        </TooltipContent>
      </Tooltip>
    </TooltipProvider>
  )
}

/** 渠道名称下方的外部渠道徽标行：外部 / 接口 ↑↓ / 推理 ↑↓ / N 个模型暂停（TokenFunc 二开） */
export function ChannelHealthBadges(props: { channel: Channel }) {
  const { t } = useTranslation()
  if (!isExternalChannel(props.channel)) {
    return null
  }
  const state = props.channel.health_state
  return (
    <div className='flex flex-wrap items-center gap-1'>
      <TooltipProvider delay={100}>
        <Tooltip>
          <TooltipTrigger render={<span />}>
            <StatusBadge
              label={t('External')}
              variant='neutral'
              size='sm'
              copyable={false}
              className={HEALTH_BADGE_CLASS}
            />
          </TooltipTrigger>
          <TooltipContent side='top' className='max-w-xs'>
            {t(
              'External channel: judged by its health state. Inference failures pause the channel or only the failing model; API probe failures just trigger an inference check.'
            )}
          </TooltipContent>
        </Tooltip>
      </TooltipProvider>
      {state && (
        <>
          <HealthDimensionBadge
            label={t('API')}
            failedHint={t(
              'API probe failed. This alone does not pause dispatch; an inference check decides.'
            )}
            health={state.api_health}
            lastProbeAt={state.last_api_probe_at}
            lastError={state.last_api_error}
            failCount={state.api_fail_count}
          />
          <HealthDimensionBadge
            label={t('Inference')}
            failedHint={t(
              'Last probe failed; dispatch is paused on this channel.'
            )}
            health={state.inference_health}
            lastProbeAt={state.last_inference_probe_at}
            lastError={state.last_inference_error}
            failCount={state.inference_fail_count}
          />
        </>
      )}
      <PausedModelsBadge channel={props.channel} />
    </div>
  )
}
