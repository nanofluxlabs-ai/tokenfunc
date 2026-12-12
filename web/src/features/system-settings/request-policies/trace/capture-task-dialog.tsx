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
// TokenFunc 二开：新建抓包任务弹窗。只选渠道（整渠道抓取）时，保存前先估算近 24 小时流量并二次确认。
import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { Dialog } from '@/components/dialog'
import { Button } from '@/components/ui/button'
import { Combobox } from '@/components/ui/combobox'
import { Label } from '@/components/ui/label'
import { Textarea } from '@/components/ui/textarea'
import { ToggleGroup, ToggleGroupItem } from '@/components/ui/toggle-group'
import { type PickedUser, UserPicker } from '@/components/user-picker'
import { handleServerError } from '@/lib/handle-server-error'
import {
  CAPTURE_TTL_PRESETS_HOURS,
  type DebugCapture,
  type DebugCaptureEstimate,
  MAX_CAPTURE_REASON,
  newCaptureId,
} from '@/lib/trace-setting'

import { getDebugCaptureEstimate, getDebugCaptureTokens } from '../api'

export type CaptureChannelOption = { value: string; label: string }

type CaptureTaskDialogProps = {
  open: boolean
  onOpenChange: (open: boolean) => void
  channels: CaptureChannelOption[]
  currentUserId: number
  onCreate: (capture: DebugCapture) => Promise<boolean>
}

export function CaptureTaskDialog(props: CaptureTaskDialogProps) {
  const { t } = useTranslation()
  const [channelId, setChannelId] = useState<string | null>(null)
  const [user, setUser] = useState<PickedUser | null>(null)
  const [tokenId, setTokenId] = useState<string | null>(null)
  const [reason, setReason] = useState('')
  const [hours, setHours] = useState<number>(1)
  const [estimate, setEstimate] = useState<DebugCaptureEstimate | null>(null)
  const [busy, setBusy] = useState(false)

  const tokenNumber = tokenId ? Number(tokenId) : 0
  const channelNumber = channelId ? Number(channelId) : 0
  const userNumber = user?.id ?? 0
  // 令牌只能在选定用户后从其令牌列表里选，避免手填 ID 填错或填成密钥
  const tokensQuery = useQuery({
    queryKey: ['debug-capture-tokens', userNumber],
    queryFn: () => getDebugCaptureTokens(userNumber),
    enabled: props.open && userNumber > 0,
  })
  const tokenStatusLabel = (status: number) => {
    if (status === 2) return t('Disabled')
    if (status === 3) return t('Expired')
    if (status === 4) return t('Exhausted')
    return undefined
  }
  const userTokens = tokensQuery.data ?? []
  // 首项「任意令牌」用于清空已选令牌（下拉框本身不支持清空）；用户没有令牌时留空，显示空状态文案
  const tokenOptions =
    userTokens.length === 0
      ? []
      : [
          { value: '', label: t('Any token') },
          ...userTokens.map((token) => ({
            value: String(token.id),
            label: `${token.name || t('Token')} #${token.id}`,
            description: tokenStatusLabel(token.status),
          })),
        ]
  const hasScope = channelNumber > 0 || userNumber > 0 || tokenNumber > 0
  const reasonInvalid =
    reason.trim() === '' || [...reason.trim()].length > MAX_CAPTURE_REASON
  const channelOnly = channelNumber > 0 && userNumber === 0 && tokenNumber === 0

  const buildCapture = (withEstimate?: DebugCaptureEstimate): DebugCapture => {
    const nowMs = Date.now()
    const now = Math.floor(nowMs / 1000)
    return {
      id: newCaptureId(nowMs),
      channel_id: channelNumber,
      user_id: userNumber,
      token_id: tokenNumber,
      reason: reason.trim(),
      created_by: props.currentUserId,
      created_at: now,
      expires_at: now + hours * 3600,
      ...(withEstimate ? { estimate: withEstimate } : {}),
    }
  }

  const reset = () => {
    setChannelId(null)
    setUser(null)
    setTokenId(null)
    setReason('')
    setHours(1)
    setEstimate(null)
  }

  const create = async (withEstimate?: DebugCaptureEstimate) => {
    setBusy(true)
    try {
      if (await props.onCreate(buildCapture(withEstimate))) {
        reset()
        props.onOpenChange(false)
      }
    } finally {
      setBusy(false)
    }
  }

  const submit = async () => {
    if (!hasScope || reasonInvalid) return
    if (!channelOnly) {
      await create()
      return
    }
    setBusy(true)
    try {
      setEstimate(await getDebugCaptureEstimate(channelNumber))
    } catch (error) {
      handleServerError(error)
    } finally {
      setBusy(false)
    }
  }

  return (
    <>
      <Dialog
        open={props.open}
        onOpenChange={props.onOpenChange}
        title={t('New capture task')}
        description={t(
          'Captures the raw request and response of matching requests into system logs (CLS). Narrow the scope to the user or token you are investigating.'
        )}
        footer={
          <>
            <Button variant='outline' onClick={() => props.onOpenChange(false)}>
              {t('Cancel')}
            </Button>
            <Button
              onClick={() => void submit()}
              disabled={busy || !hasScope || reasonInvalid}
            >
              {t('Create')}
            </Button>
          </>
        }
      >
        <div className='grid gap-4'>
          <div className='grid gap-2'>
            <Label htmlFor='capture-channel'>{t('Channel')}</Label>
            <Combobox
              id='capture-channel'
              options={props.channels}
              value={channelId}
              onValueChange={setChannelId}
              className='w-full min-w-0'
              placeholder={t('Any channel')}
            />
          </div>
          <div className='grid gap-2'>
            <Label>{t('User')}</Label>
            <UserPicker
              value={user}
              onChange={(next) => {
                setUser(next)
                // 换用户后原来选的令牌不再属于该用户
                setTokenId(null)
              }}
              aria-label={t('User')}
            />
          </div>
          <div className='grid gap-2'>
            <Label htmlFor='capture-token'>{t('Token')}</Label>
            <Combobox
              id='capture-token'
              options={tokenOptions}
              value={tokenId}
              onValueChange={setTokenId}
              disabled={userNumber === 0}
              className='w-full min-w-0'
              placeholder={
                userNumber === 0 ? t('Select a user first') : t('Any token')
              }
              emptyText={
                tokensQuery.isLoading
                  ? t('Loading...')
                  : t('This user has no tokens')
              }
            />
          </div>
          {!hasScope && (
            <p className='text-muted-foreground text-xs'>
              {t('Select at least one of channel, user or token')}
            </p>
          )}
          <div className='grid gap-2'>
            <Label htmlFor='capture-reason'>{t('Reason')}</Label>
            <Textarea
              id='capture-reason'
              rows={2}
              value={reason}
              maxLength={MAX_CAPTURE_REASON}
              onChange={(event) => setReason(event.target.value)}
              placeholder={t('For example: customer reports truncated replies')}
            />
          </div>
          <div className='grid gap-2'>
            <Label>{t('Validity')}</Label>
            <ToggleGroup
              aria-label={t('Validity')}
              value={[String(hours)]}
              onValueChange={(value: string[]) => {
                const next = Number(
                  value.find((item) => item !== String(hours))
                )
                if (next) setHours(next)
              }}
              variant='outline'
            >
              {CAPTURE_TTL_PRESETS_HOURS.map((preset) => (
                <ToggleGroupItem
                  key={preset}
                  value={String(preset)}
                  className='aria-pressed:border-primary/30 aria-pressed:bg-primary/10 aria-pressed:text-primary aria-pressed:hover:bg-primary/15'
                >
                  {t('{{count}}h', { count: preset })}
                </ToggleGroupItem>
              ))}
            </ToggleGroup>
          </div>
        </div>
      </Dialog>
      <ConfirmDialog
        open={estimate !== null}
        onOpenChange={(open) => {
          if (!open) setEstimate(null)
        }}
        title={t('Capture all traffic of this channel?')}
        desc={
          estimate && estimate.requests >= 0
            ? t(
                'In the last 24 hours this channel served about {{requests}} requests from {{users}} users. The raw content of every request will be captured until the task expires.',
                { requests: estimate.requests, users: estimate.users }
              )
            : t(
                'The traffic of this channel could not be estimated in time. The raw content of every request will be captured until the task expires.'
              )
        }
        confirmText={t('Capture')}
        destructive
        isLoading={busy}
        handleConfirm={() => {
          // 估算失败（-1）时不把无效数字写进任务
          const confirmed =
            estimate && estimate.requests >= 0 ? estimate : undefined
          setEstimate(null)
          void create(confirmed)
        }}
      />
    </>
  )
}
