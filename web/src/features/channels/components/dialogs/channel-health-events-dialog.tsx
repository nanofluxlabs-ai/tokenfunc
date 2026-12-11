import { useQuery } from '@tanstack/react-query'
import type { TFunction } from 'i18next'
import { useTranslation } from 'react-i18next'

import { StaticDataTable } from '@/components/data-table'
import { Dialog } from '@/components/dialog'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { StatusBadge } from '@/components/status-badge'
import { formatTimestampToDate } from '@/lib/format'
import { requireServerSuccess } from '@/lib/server-error-message'

import { getChannelHealthEvents } from '../../api'
import type { ChannelHealthEvent } from '../../types'
import { useChannels } from '../channels-provider'

type EventTone = 'danger' | 'success' | 'warning' | 'neutral'

/** 事件类型的显示文案与色调；未知类型原样显示 */
function channelHealthEventKindLabel(
  t: TFunction,
  kind: string
): { label: string; tone: EventTone } {
  switch (kind) {
    case 'dispatch_paused':
      return { label: t('Dispatch paused'), tone: 'danger' }
    case 'dispatch_resumed':
      return { label: t('Dispatch resumed'), tone: 'success' }
    case 'model_paused':
      return { label: t('Model paused'), tone: 'warning' }
    case 'model_resumed':
      return { label: t('Model resumed'), tone: 'success' }
    case 'model_missing':
      return { label: t('Model not provided upstream'), tone: 'danger' }
    case 'escalated':
      return { label: t('Escalated to channel'), tone: 'danger' }
    case 'probe_conflict':
      return { label: t('Probe conflict'), tone: 'warning' }
    case 'api_failed':
      return { label: t('API probe failed'), tone: 'warning' }
    case 'api_recovered':
      return { label: t('API recovered'), tone: 'success' }
    case 'relay_failed':
      return { label: t('Request failed'), tone: 'neutral' }
    case 'probe_failed':
      return { label: t('Probe failed'), tone: 'neutral' }
    default:
      return { label: kind, tone: 'neutral' }
  }
}

function channelHealthSourceLabel(t: TFunction, source: string) {
  switch (source) {
    case 'relay':
      return t('Live traffic')
    case 'scheduled_test':
      return t('Scheduled test')
    case 'fast_probe':
      return t('API probe')
    case 'probe_confirm':
      return t('Inference check')
    case 'manual_test':
      return t('Manual test')
    case 'manual':
      return t('Manual resume')
    default:
      return source
  }
}

/** 外部渠道健康事件流水：渠道级与模型级的暂停、恢复、失败记录（最近 100 条） */
export function ChannelHealthEventsDialog(props: {
  open: boolean
  onOpenChange: (open: boolean) => void
}) {
  const { t } = useTranslation()
  const { currentRow } = useChannels()
  const channelId = currentRow?.id ?? 0
  const query = useQuery({
    queryKey: ['channel-health-events', channelId],
    queryFn: async () =>
      requireServerSuccess(await getChannelHealthEvents(channelId)),
    enabled: props.open && channelId > 0,
  })
  const events = query.data?.data?.events ?? []

  let body: React.ReactNode
  if (query.isLoading) {
    body = <LoadingState />
  } else if (query.isError) {
    body = <ErrorState onRetry={() => query.refetch()} />
  } else if (events.length === 0) {
    body = (
      <div className='text-muted-foreground py-12 text-center text-sm'>
        {t('No health events yet')}
      </div>
    )
  } else {
    body = (
      <StaticDataTable<ChannelHealthEvent>
        tableClassName='min-w-[720px]'
        data={events}
        getRowKey={(event) => event.id}
        columns={[
          {
            id: 'time',
            header: t('Time'),
            className: 'w-40',
            cellClassName: 'text-xs whitespace-nowrap',
            cell: (event) => formatTimestampToDate(event.created_at),
          },
          {
            id: 'kind',
            header: t('Event'),
            className: 'w-36',
            cell: (event) => {
              const kind = channelHealthEventKindLabel(t, event.kind)
              return (
                <StatusBadge
                  label={kind.label}
                  variant={kind.tone}
                  size='sm'
                  copyable={false}
                />
              )
            },
          },
          {
            id: 'scope',
            header: t('Scope'),
            className: 'w-40',
            cellClassName: 'text-xs',
            cell: (event) =>
              event.model ? (
                <span className='font-mono'>{event.model}</span>
              ) : (
                t('Whole channel')
              ),
          },
          {
            id: 'source',
            header: t('Source'),
            className: 'w-28',
            cellClassName: 'text-xs',
            cell: (event) => channelHealthSourceLabel(t, event.source),
          },
          {
            id: 'detail',
            header: t('Detail'),
            cellClassName: 'text-xs whitespace-normal wrap-anywhere',
            cell: (event) => event.detail || '-',
          },
        ]}
      />
    )
  }

  return (
    <Dialog
      open={props.open}
      onOpenChange={props.onOpenChange}
      title={t('Health events')}
      description={currentRow?.name}
      contentClassName='sm:max-w-4xl'
    >
      {body}
    </Dialog>
  )
}
