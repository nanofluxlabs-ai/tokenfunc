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
// TokenFunc 二开：请求策略页「诊断与追踪」分区：请求头记录与请求结构摘要（每次上游调用一行系统日志）、抓包任务（L3）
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
  type DebugCapture,
  invalidHeaderNames,
  normalizeHeaderList,
  SUMMARY_MODES,
  type SummaryMode,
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

type TraceValues = {
  recordHeaders: boolean
  headerDenylist: string
  summaryMode: SummaryMode
}

function traceValues(options: Record<string, string>): TraceValues {
  const mode = options[TRACE_OPTION_KEYS.summaryMode]
  return {
    recordHeaders: options[TRACE_OPTION_KEYS.recordHeaders] !== 'false',
    headerDenylist: options[TRACE_OPTION_KEYS.headerDenylist] ?? '',
    summaryMode: (SUMMARY_MODES as readonly string[]).includes(mode ?? '')
      ? (mode as SummaryMode)
      : 'errors',
  }
}

function summaryModeLabel(t: (key: string) => string, mode: SummaryMode) {
  if (mode === 'off') return t('Off')
  if (mode === 'all') return t('All')
  return t('Failed only')
}

function summaryModeDescription(t: (key: string) => string, mode: SummaryMode) {
  if (mode === 'off') return t('Record no summary')
  if (mode === 'all') {
    return t(
      'Every upstream call. Needed for replies that succeed but look wrong, such as truncated output'
    )
  }
  return t(
    'Upstream status 400 and above or connection failures. Replies that return 200 but look wrong are not recorded'
  )
}

// 请求结构摘要示例（老曾 stop 截断案例）：down 客户端请求、up 转换后发给上游的请求、resp 上游响应。
// 这是日志里 summary 字段的实际样子，不翻译
const SUMMARY_EXAMPLE = `{
  "down": {"protocol":"claude","model":"glm-5.3","max_tokens":2048,"stop_sequences":"array[1]","messages":"2: system[text] user[text]","chars":1832},
  "up":   {"protocol":"openai","model":"glm-5.3","max_tokens":2048,"stop":"array[1]","messages":"2: system[text] user[text]","chars":1832},
  "resp": {"status":200,"finish":"stop","reasoning":57,"text":"absent","usage":{"prompt_tokens":20,"completion_tokens":13}}
}`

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
    () => traceValues(props.config.options),
    [props.config.options]
  )
  const [values, setValues] = useState<TraceValues>(defaults)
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

  const denylistInvalid = invalidHeaderNames(values.headerDenylist, true)

  const save = async () => {
    if (denylistInvalid.length > 0) {
      toast.error(t('Correct the invalid settings before saving.'))
      return
    }
    const next: Record<string, string> = {
      [TRACE_OPTION_KEYS.recordHeaders]: String(values.recordHeaders),
      [TRACE_OPTION_KEYS.headerDenylist]: normalizeHeaderList(
        values.headerDenylist
      ),
      [TRACE_OPTION_KEYS.summaryMode]: values.summaryMode,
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
          title={t('Request and response headers')}
          description={t(
            'For every upstream call, writes the downstream request headers, the upstream request headers and the upstream response headers to system logs (CLS); look them up by request ID. They are not written to usage logs.'
          )}
          className='shadow-none'
        >
          <div className='grid gap-4'>
            <SettingsSwitchField
              controlId='trace-record-headers'
              checked={values.recordHeaders}
              onCheckedChange={(checked) =>
                setValues((current) => ({ ...current, recordHeaders: checked }))
              }
              label={t('Record request and response headers')}
              description={t(
                'Off stops recording headers. The upstream request ID is still recorded in usage logs.'
              )}
            />
            <div className='grid gap-2'>
              <Label htmlFor='trace-header-denylist'>
                {t('Header denylist')}
              </Label>
              <Textarea
                id='trace-header-denylist'
                rows={3}
                spellCheck={false}
                className='font-mono text-xs'
                placeholder='X-Internal-*'
                value={values.headerDenylist}
                aria-invalid={denylistInvalid.length > 0}
                onChange={(event) =>
                  setValues((current) => ({
                    ...current,
                    headerDenylist: event.target.value,
                  }))
                }
              />
              <p
                className={
                  denylistInvalid.length > 0
                    ? 'text-destructive text-xs'
                    : 'text-muted-foreground text-xs'
                }
              >
                {denylistInvalid.length > 0
                  ? t('Invalid header name: {{names}}', {
                      names: denylistInvalid.join(', '),
                    })
                  : t(
                      'Headers on the denylist are recorded by name only, with the value written as ***. Credentials such as Authorization, X-Api-Key, Cookie and any header whose name contains auth, token, key or secret (except rate-limit and request ID headers) are always on the denylist and cannot be removed. Add more here, one per line; a trailing * matches a prefix.'
                    )}
              </p>
            </div>
          </div>
        </SettingsCard>

        <SettingsCard
          title={t('Request structure summary')}
          description={t(
            'For every upstream call, records the structure of the client request (down), the request sent upstream (up) and the upstream response (resp): parameters, message roles and block types, lengths, finish reason and usage. No content is recorded. Written to the same system log line as the headers. Channels can override the mode.'
          )}
          className='shadow-none'
        >
          <div className='grid gap-4'>
            <RadioGroup
              aria-label={t('Request structure summary')}
              value={values.summaryMode}
              onValueChange={(value) =>
                setValues((current) => ({
                  ...current,
                  summaryMode: value as SummaryMode,
                }))
              }
              className='gap-2 sm:grid-cols-3'
            >
              {SUMMARY_MODES.map((mode) => (
                <div key={mode} className='rounded-lg border'>
                  <Label
                    htmlFor={`trace-summary-${mode}`}
                    className='hover:bg-muted/30 flex h-full cursor-pointer items-start gap-3 rounded-lg px-4 py-3 font-normal'
                  >
                    <RadioGroupItem
                      id={`trace-summary-${mode}`}
                      value={mode}
                      aria-describedby={`trace-summary-${mode}-description`}
                    />
                    <span className='flex min-w-0 flex-col gap-1'>
                      <span>{summaryModeLabel(t, mode)}</span>
                      <span
                        id={`trace-summary-${mode}-description`}
                        className='text-muted-foreground text-xs'
                      >
                        {summaryModeDescription(t, mode)}
                      </span>
                    </span>
                  </Label>
                </div>
              ))}
            </RadioGroup>
            {/* 示例默认折叠、弱化展示：主角是档位选择，示例只帮助理解日志长什么样 */}
            <details className='text-muted-foreground text-xs'>
              <summary className='hover:text-foreground w-fit cursor-pointer select-none'>
                {t('View a log example')}
              </summary>
              <div className='mt-2 grid gap-2'>
                <pre className='bg-muted/30 overflow-x-auto rounded-md p-3 font-mono text-[11px] leading-relaxed'>
                  {SUMMARY_EXAMPLE}
                </pre>
                <p>
                  {t(
                    'This example shows the client sent one stop sequence and it reached upstream as an array; the reply has 57 characters of reasoning and no text, finishing with stop. That points to the upstream ending the reply early.'
                  )}
                </p>
              </div>
            </details>
          </div>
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
