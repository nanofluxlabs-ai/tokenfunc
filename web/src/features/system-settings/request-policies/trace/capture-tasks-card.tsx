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
// TokenFunc 二开：抓包任务卡片。可视化与 JSON 两种模式编辑同一份任务数组：
// 可视化的新建 / 停止 / 删除立即保存；JSON 模式改完点保存。JSON 不合法时禁止切回可视化与保存。
import { useEffect, useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { CopyButton } from '@/components/copy-button'
import { JsonCodeEditor } from '@/components/json-code-editor'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import { Tabs, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'
import {
  type DebugCapture,
  isCaptureActive,
  isChannelOnlyCapture,
  parseDebugCaptures,
  serializeDebugCaptures,
} from '@/lib/trace-setting'

import type { DebugCaptureProgress } from '../api'
import {
  type CaptureChannelOption,
  CaptureTaskDialog,
} from './capture-task-dialog'

type CaptureTasksCardProps = {
  /** 已保存的任务 JSON（请求策略选项原值） */
  saved: string
  progress: Record<string, DebugCaptureProgress>
  channels: CaptureChannelOption[]
  currentUserId: number
  /** 保存新的任务数组（带原值做冲突检测），成功返回 true */
  onSave: (next: DebugCapture[]) => Promise<boolean>
  nowSeconds: number
}

type Mode = 'visual' | 'json'

/** 剩余时间：1h 12m / 5m / 已过期 */
function remainingLabel(expiresAt: number, nowSeconds: number): string | null {
  const seconds = expiresAt - nowSeconds
  if (seconds <= 0) return null
  const hours = Math.floor(seconds / 3600)
  const minutes = Math.max(1, Math.floor((seconds % 3600) / 60))
  return hours > 0 ? `${hours}h ${minutes}m` : `${minutes}m`
}

export function CaptureTasksCard(props: CaptureTasksCardProps) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const [mode, setMode] = useState<Mode>('visual')
  const [jsonDraft, setJsonDraft] = useState(() =>
    serializeDebugCaptures(parseDebugCaptures(props.saved).captures)
  )
  const [dialogOpen, setDialogOpen] = useState(false)
  const [saving, setSaving] = useState(false)

  const savedCaptures = useMemo(
    () => parseDebugCaptures(props.saved).captures,
    [props.saved]
  )
  useEffect(() => {
    setJsonDraft(serializeDebugCaptures(savedCaptures))
  }, [savedCaptures])

  const draft = parseDebugCaptures(jsonDraft, props.nowSeconds)
  const channelName = useMemo(
    () => new Map(props.channels.map((option) => [option.value, option.label])),
    [props.channels]
  )

  const save = async (next: DebugCapture[]) => {
    setSaving(true)
    try {
      return await props.onSave(next)
    } finally {
      setSaving(false)
    }
  }

  const switchMode = (next: Mode) => {
    if (next === 'visual' && draft.issues.length > 0) {
      toast.error(
        t('Fix the JSON errors before switching to the visual editor')
      )
      return
    }
    setMode(next)
  }

  const jsonDirty =
    serializeDebugCaptures(draft.captures) !==
    serializeDebugCaptures(savedCaptures)

  const scopeLabel = (capture: DebugCapture) => {
    const parts: string[] = []
    if (capture.channel_id) {
      parts.push(
        channelName.get(String(capture.channel_id)) ?? `#${capture.channel_id}`
      )
    }
    if (capture.user_id) parts.push(t('User #{{id}}', { id: capture.user_id }))
    if (capture.token_id) {
      parts.push(t('Token #{{id}}', { id: capture.token_id }))
    }
    return parts.join(' · ')
  }

  return (
    <div className='space-y-3'>
      <div className='flex flex-wrap items-center justify-between gap-2'>
        <Tabs value={mode} onValueChange={(value) => switchMode(value as Mode)}>
          <TabsList>
            <TabsTrigger value='visual'>{t('Visual')}</TabsTrigger>
            <TabsTrigger value='json'>{t('JSON')}</TabsTrigger>
          </TabsList>
        </Tabs>
        {mode === 'visual' ? (
          <Button size='sm' onClick={() => setDialogOpen(true)}>
            {t('New capture task')}
          </Button>
        ) : (
          <Button
            size='sm'
            disabled={saving || draft.issues.length > 0 || !jsonDirty}
            onClick={() => void save(draft.captures)}
          >
            {t('Save capture tasks')}
          </Button>
        )}
      </div>

      {mode === 'visual' ? (
        <div className='overflow-x-auto rounded-md border'>
          <Table aria-label={t('Capture tasks')}>
            <TableHeader>
              <TableRow>
                <TableHead>{t('Scope')}</TableHead>
                <TableHead>{t('Reason')}</TableHead>
                <TableHead>{t('Remaining')}</TableHead>
                <TableHead>{t('Captured')}</TableHead>
                <TableHead>{t('Latest request')}</TableHead>
                <TableHead className='text-end'>{t('Actions')}</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {savedCaptures.length === 0 && (
                <TableRow>
                  <TableCell
                    colSpan={6}
                    className='text-muted-foreground py-6 text-center text-sm'
                  >
                    {t('No capture tasks')}
                  </TableCell>
                </TableRow>
              )}
              {savedCaptures.map((capture) => {
                const active = isCaptureActive(capture, props.nowSeconds)
                const progress = props.progress[capture.id]
                const remaining = remainingLabel(
                  capture.expires_at,
                  props.nowSeconds
                )
                return (
                  <TableRow key={capture.id}>
                    <TableCell className='min-w-48'>
                      <div className='flex flex-wrap items-center gap-1.5'>
                        <span>{scopeLabel(capture)}</span>
                        {isChannelOnlyCapture(capture) && (
                          <Badge variant='destructive'>{t('All users')}</Badge>
                        )}
                      </div>
                    </TableCell>
                    <TableCell
                      className='max-w-64 truncate'
                      title={capture.reason}
                    >
                      {capture.reason}
                    </TableCell>
                    <TableCell>
                      {remaining ?? (
                        <Badge variant='secondary'>{t('Expired')}</Badge>
                      )}
                    </TableCell>
                    <TableCell>
                      <div>{formatNumber(progress?.count ?? 0, locale)}</div>
                      {progress?.skipped || progress?.dropped ? (
                        <div className='text-muted-foreground text-xs'>
                          {t('Skipped {{skipped}} · Dropped {{dropped}}', {
                            skipped: formatNumber(progress.skipped, locale),
                            dropped: formatNumber(progress.dropped, locale),
                          })}
                        </div>
                      ) : null}
                    </TableCell>
                    <TableCell>
                      {progress?.last_request_id ? (
                        <div className='flex items-center gap-1'>
                          <span className='font-mono text-xs'>
                            {progress.last_request_id.slice(-12)}
                          </span>
                          <CopyButton
                            value={progress.last_request_id}
                            size='icon-sm'
                            aria-label={t('Copy request ID')}
                          />
                        </div>
                      ) : (
                        <span className='text-muted-foreground'>-</span>
                      )}
                    </TableCell>
                    <TableCell className='text-end'>
                      <Button
                        size='sm'
                        variant='outline'
                        disabled={saving}
                        onClick={() =>
                          void save(
                            active
                              ? savedCaptures.map((item) =>
                                  item.id === capture.id
                                    ? { ...item, expires_at: props.nowSeconds }
                                    : item
                                )
                              : savedCaptures.filter(
                                  (item) => item.id !== capture.id
                                )
                          )
                        }
                      >
                        {active ? t('Stop') : t('Delete')}
                      </Button>
                    </TableCell>
                  </TableRow>
                )
              })}
            </TableBody>
          </Table>
        </div>
      ) : (
        <div className='space-y-2'>
          <JsonCodeEditor
            value={jsonDraft}
            onChange={setJsonDraft}
            heightClassName='h-[320px] min-h-[320px] max-h-[320px]'
            aria-invalid={draft.issues.length > 0}
            ariaLabel={t('Capture tasks JSON')}
          />
          {draft.issues.length > 0 && (
            <Alert variant='destructive'>
              <AlertDescription>
                <ul className='list-disc space-y-0.5 ps-4'>
                  {draft.issues.map((issue) => (
                    <li key={`${issue.index}-${issue.message}`}>
                      {issue.index >= 0
                        ? t('Task {{index}}: {{message}}', {
                            index: issue.index + 1,
                            message: t(issue.message),
                          })
                        : t(issue.message)}
                    </li>
                  ))}
                </ul>
              </AlertDescription>
            </Alert>
          )}
        </div>
      )}

      <CaptureTaskDialog
        open={dialogOpen}
        onOpenChange={setDialogOpen}
        channels={props.channels}
        currentUserId={props.currentUserId}
        onCreate={(capture) => save([...savedCaptures, capture])}
      />
    </div>
  )
}
