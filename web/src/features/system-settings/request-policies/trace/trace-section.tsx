/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
// TokenFunc 二开：请求策略页「诊断与追踪」分区：头部元信息（L1）、请求骨架（L2）、抓包任务（L3）
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useEffect, useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { Label } from '@/components/ui/label'
import { RadioGroup, RadioGroupItem } from '@/components/ui/radio-group'
import { Textarea } from '@/components/ui/textarea'
import { getChannels } from '@/features/channels/api'
import { handleServerError } from '@/lib/handle-server-error'
import {
  DEFAULT_REQUEST_HEADER_ALLOWLIST,
  type DebugCapture,
  invalidHeaderNames,
  normalizeHeaderList,
  SKELETON_MODES,
  type SkeletonMode,
  TRACE_OPTION_KEYS,
} from '@/lib/trace-setting'
import { useAuthStore } from '@/stores/auth-store'

import { SettingsCard } from '../../components/settings-card'
import { SettingsSwitchField } from '../../components/settings-form-layout'
import { SettingsPageFormActions } from '../../components/settings-page-context'
import {
  getDebugCaptureProgress,
  getPolicyConfig,
  type PolicyConfig,
  savePolicyConfig,
} from '../api'
import { useSavePolicy } from '../use-save-policy'
import { CaptureTasksCard } from './capture-tasks-card'

export function TraceSection() {
  const { t } = useTranslation()
  const query = useQuery({
    queryKey: ['request-policy'],
    queryFn: getPolicyConfig,
    staleTime: Infinity,
  })
  if (query.isPending) return <LoadingState />
  if (query.isError) {
    return (
      <ErrorState
        title={t('Failed to load settings')}
        onRetry={() => void query.refetch()}
      />
    )
  }
  return <TraceEditor config={query.data} />
}

type HeaderValues = {
  requestHeaderAllowlist: string
  upstreamResponseHeaderAllowlist: string
  recordUpstreamHeaderNames: boolean
  skeletonMode: SkeletonMode
}

function headerValues(options: Record<string, string>): HeaderValues {
  const mode = options[TRACE_OPTION_KEYS.skeletonMode]
  return {
    requestHeaderAllowlist:
      options[TRACE_OPTION_KEYS.requestHeaderAllowlist] ?? '',
    upstreamResponseHeaderAllowlist:
      options[TRACE_OPTION_KEYS.upstreamResponseHeaderAllowlist] ?? '',
    recordUpstreamHeaderNames:
      options[TRACE_OPTION_KEYS.recordUpstreamHeaderNames] !== 'false',
    skeletonMode: (SKELETON_MODES as readonly string[]).includes(mode ?? '')
      ? (mode as SkeletonMode)
      : 'errors',
  }
}

function skeletonModeLabel(t: (key: string) => string, mode: SkeletonMode) {
  if (mode === 'off') return t('Off')
  if (mode === 'all') return t('All attempts')
  return t('Failed attempts only')
}

function skeletonModeDescription(
  t: (key: string) => string,
  mode: SkeletonMode
) {
  if (mode === 'off') return t('Record no skeleton')
  if (mode === 'all') {
    return t(
      'Also catches replies that succeed but look wrong, such as truncated output'
    )
  }
  return t('Upstream status 400 and above or connection failures')
}

/** 每 30 秒刷新一次「当前时间」，用于剩余时间与过期判断；保存后调用 refresh 立即更新 */
function useNowSeconds() {
  const [now, setNow] = useState(() => Math.floor(Date.now() / 1000))
  useEffect(() => {
    const timer = window.setInterval(
      () => setNow(Math.floor(Date.now() / 1000)),
      30_000
    )
    return () => window.clearInterval(timer)
  }, [])
  return [now, () => setNow(Math.floor(Date.now() / 1000))] as const
}

function TraceEditor(props: { config: PolicyConfig }) {
  const { t } = useTranslation()
  const client = useQueryClient()
  const mutation = useSavePolicy()
  const currentUserId = useAuthStore((s) => s.auth.user?.id ?? 0)
  const [nowSeconds, refreshNow] = useNowSeconds()
  const defaults = useMemo(
    () => headerValues(props.config.options),
    [props.config.options]
  )
  const [values, setValues] = useState<HeaderValues>(defaults)
  useEffect(() => setValues(defaults), [defaults])

  const progressQuery = useQuery({
    queryKey: ['request-policy', 'debug-capture-progress'],
    queryFn: getDebugCaptureProgress,
    refetchInterval: 10_000,
  })
  const channelsQuery = useQuery({
    queryKey: ['request-policy', 'capture-channels'],
    queryFn: () => getChannels({ p: 1, page_size: 100, id_sort: true }),
    staleTime: 60_000,
  })
  const channelOptions = useMemo(
    () =>
      (channelsQuery.data?.data?.items ?? []).map((channel) => ({
        value: String(channel.id),
        label: `#${channel.id} ${channel.name}`,
      })),
    [channelsQuery.data]
  )

  const requestInvalid = invalidHeaderNames(values.requestHeaderAllowlist, true)
  const responseInvalid = invalidHeaderNames(
    values.upstreamResponseHeaderAllowlist,
    true
  )

  const save = async () => {
    if (requestInvalid.length > 0 || responseInvalid.length > 0) {
      toast.error(t('Correct the invalid settings before saving.'))
      return
    }
    const next: Record<string, string> = {
      [TRACE_OPTION_KEYS.requestHeaderAllowlist]: normalizeHeaderList(
        values.requestHeaderAllowlist
      ),
      [TRACE_OPTION_KEYS.upstreamResponseHeaderAllowlist]: normalizeHeaderList(
        values.upstreamResponseHeaderAllowlist
      ),
      [TRACE_OPTION_KEYS.recordUpstreamHeaderNames]: String(
        values.recordUpstreamHeaderNames
      ),
      [TRACE_OPTION_KEYS.skeletonMode]: values.skeletonMode,
    }
    const delta = Object.fromEntries(
      Object.entries(next).filter(
        ([key, value]) => value !== (props.config.options[key] ?? '')
      )
    )
    if (Object.keys(delta).length === 0) {
      toast.info(t('No changes to save'))
      return
    }
    try {
      await mutation.mutateAsync(delta)
    } catch {
      // 错误提示由 useSavePolicy 统一处理
    }
  }

  // 抓包任务整组保存，带上编辑时看到的原值：别人先改过时后端返回 409，提示刷新
  const saveCaptures = async (next: DebugCapture[]) => {
    const key = TRACE_OPTION_KEYS.debugCaptures
    try {
      const data = await savePolicyConfig(
        { [key]: JSON.stringify(next) },
        { [key]: props.config.options[key] ?? '' }
      )
      client.setQueryData(['request-policy'], data)
      void client.invalidateQueries({
        queryKey: ['request-policy', 'debug-capture-progress'],
      })
      refreshNow()
      toast.success(t('Saved successfully'))
      return true
    } catch (error) {
      handleServerError(error)
      return false
    }
  }

  return (
    <div className='min-w-0 space-y-5'>
      <SettingsPageFormActions
        onSave={() => void save()}
        isSaving={mutation.isPending}
      />
      <div className='min-w-0 space-y-4'>
        <SettingsCard
          title={t('Headers recorded in usage logs')}
          description={t(
            'Each usage log records the names and values of the headers listed below, visible to admins only, to help investigate issues. Credentials such as Authorization and API keys are only recorded as present, never their values. Request and response bodies are not recorded here; use capture tasks below when needed.'
          )}
          className='shadow-none'
        >
          <div className='grid gap-4'>
            <div className='grid gap-2'>
              <Label htmlFor='trace-request-headers'>
                {t('Downstream request headers (name and value)')}
              </Label>
              <Textarea
                id='trace-request-headers'
                rows={5}
                spellCheck={false}
                className='font-mono text-xs'
                placeholder={DEFAULT_REQUEST_HEADER_ALLOWLIST}
                value={values.requestHeaderAllowlist}
                aria-invalid={requestInvalid.length > 0}
                onChange={(event) =>
                  setValues((current) => ({
                    ...current,
                    requestHeaderAllowlist: event.target.value,
                  }))
                }
              />
              <p className='text-muted-foreground text-xs'>
                {requestInvalid.length > 0
                  ? t('Invalid header name: {{names}}', {
                      names: requestInvalid.join(', '),
                    })
                  : t(
                      'One header name per line; a trailing * matches a prefix, for example X-Stainless-*'
                    )}
              </p>
            </div>
            <div className='grid gap-2'>
              <Label htmlFor='trace-response-headers'>
                {t('Upstream response headers (name and value)')}
              </Label>
              <Textarea
                id='trace-response-headers'
                rows={3}
                spellCheck={false}
                className='font-mono text-xs'
                placeholder='X-Ratelimit-*'
                value={values.upstreamResponseHeaderAllowlist}
                aria-invalid={responseInvalid.length > 0}
                onChange={(event) =>
                  setValues((current) => ({
                    ...current,
                    upstreamResponseHeaderAllowlist: event.target.value,
                  }))
                }
              />
              {responseInvalid.length > 0 && (
                <p className='text-destructive text-xs'>
                  {t('Invalid header name: {{names}}', {
                    names: responseInvalid.join(', '),
                  })}
                </p>
              )}
            </div>
            <SettingsSwitchField
              controlId='trace-record-header-names'
              checked={values.recordUpstreamHeaderNames}
              onCheckedChange={(checked) =>
                setValues((current) => ({
                  ...current,
                  recordUpstreamHeaderNames: checked,
                }))
              }
              label={t('Record all upstream response header names')}
              description={t(
                'Names only, without values. Use them to find which header carries the upstream request ID.'
              )}
            />
          </div>
        </SettingsCard>

        <SettingsCard
          title={t('Request skeleton')}
          description={t(
            'For each upstream attempt, writes the shape of the client request, the upstream request and the upstream response to system logs (CLS): parameters, message roles and block types, lengths, finish reason and usage. No content is recorded. Channels can override the mode.'
          )}
          className='shadow-none'
        >
          <RadioGroup
            aria-label={t('Request skeleton')}
            value={values.skeletonMode}
            onValueChange={(value) =>
              setValues((current) => ({
                ...current,
                skeletonMode: value as SkeletonMode,
              }))
            }
            className='gap-2 sm:grid-cols-3'
          >
            {SKELETON_MODES.map((mode) => (
              <div key={mode} className='rounded-lg border'>
                <Label
                  htmlFor={`trace-skeleton-${mode}`}
                  className='hover:bg-muted/30 flex h-full cursor-pointer items-start gap-3 rounded-lg px-4 py-3 font-normal'
                >
                  <RadioGroupItem
                    id={`trace-skeleton-${mode}`}
                    value={mode}
                    aria-describedby={`trace-skeleton-${mode}-description`}
                  />
                  <span className='flex min-w-0 flex-col gap-1'>
                    <span>{skeletonModeLabel(t, mode)}</span>
                    <span
                      id={`trace-skeleton-${mode}-description`}
                      className='text-muted-foreground text-xs'
                    >
                      {skeletonModeDescription(t, mode)}
                    </span>
                  </span>
                </Label>
              </div>
            ))}
          </RadioGroup>
        </SettingsCard>

        <SettingsCard
          title={t('Capture tasks')}
          description={t(
            'Captures the raw request and response (first and last 32 KB of each) of matching requests into system logs (CLS) until the task expires. At most 24 hours per task. Creating, stopping and deleting tasks take effect immediately and are audited.'
          )}
          className='shadow-none'
        >
          <CaptureTasksCard
            saved={
              props.config.options[TRACE_OPTION_KEYS.debugCaptures] ?? '[]'
            }
            progress={progressQuery.data ?? {}}
            channels={channelOptions}
            currentUserId={currentUserId}
            onSave={saveCaptures}
            nowSeconds={nowSeconds}
          />
        </SettingsCard>
      </div>
    </div>
  )
}
