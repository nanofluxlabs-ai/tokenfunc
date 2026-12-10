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
// TokenFunc 二开：上游错误识别规则表；只读模式用于展示内置规则
import { ArrowDown, ArrowUp, Edit, ListFilter, Trash2 } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { StaticDataTable, TruncatedCell } from '@/components/data-table'
import { EmptyState } from '@/components/empty-state'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import type { UpstreamErrorRule } from '@/lib/upstream-error-policy'

import { upstreamErrorCategoryLabel } from './labels'

type UpstreamErrorRulesTableProps = {
  rules: UpstreamErrorRule[]
  ariaLabel: string
  readOnly?: boolean
  emptyDescription?: string
  onEdit?: (index: number) => void
  onDelete?: (index: number) => void
  onMove?: (index: number, offset: -1 | 1) => void
}

export function UpstreamErrorRulesTable(props: UpstreamErrorRulesTableProps) {
  const { t } = useTranslation()
  if (props.rules.length === 0) {
    return (
      <EmptyState
        icon={ListFilter}
        title={t('No rules yet')}
        description={props.emptyDescription}
        className='min-h-40'
      />
    )
  }
  return (
    <StaticDataTable
      className='overflow-x-auto'
      containerProps={{
        role: 'region',
        'aria-label': props.ariaLabel,
        tabIndex: 0,
      }}
      tableClassName='min-w-[880px] table-fixed [&_td]:py-3 [&_code]:font-mono!'
      data={props.rules}
      getRowKey={(rule, index) => `${index}:${rule.name}`}
      columns={[
        {
          id: 'order',
          header: '#',
          className: 'w-10',
          cellClassName: 'text-muted-foreground tabular-nums',
          cell: (_rule, index) => index + 1,
        },
        {
          id: 'name',
          header: t('Name'),
          className: 'w-[22%]',
          cell: (rule) => (
            <TruncatedCell tabIndex={0}>{rule.name || '—'}</TruncatedCell>
          ),
        },
        {
          id: 'category',
          header: t('Category'),
          className: 'w-32',
          cell: (rule) => (
            <div className='flex flex-wrap gap-1'>
              <Badge variant='secondary'>
                {upstreamErrorCategoryLabel(t, rule.category)}
              </Badge>
              {rule.cooldown === false ? (
                <Badge variant='outline'>{t('No cooldown')}</Badge>
              ) : null}
            </div>
          ),
        },
        {
          id: 'conditions',
          header: t('Match conditions'),
          cell: (rule) => (
            <div className='flex min-w-0 flex-col gap-1 text-xs'>
              {conditionLines(rule).map((line) => (
                <TruncatedCell
                  key={line.label}
                  tabIndex={0}
                  tooltipContent={line.value}
                >
                  <span className='text-muted-foreground'>
                    {t(line.label)}:{' '}
                  </span>
                  <code>{line.value}</code>
                </TruncatedCell>
              ))}
            </div>
          ),
        },
        ...(props.readOnly
          ? []
          : [
              {
                id: 'actions',
                header: t('Actions'),
                className: 'w-40 text-right',
                cell: (rule: UpstreamErrorRule, index: number) => (
                  <div
                    role='group'
                    aria-label={t('Actions for {{name}}', { name: rule.name })}
                    className='flex items-center justify-end gap-0.5'
                  >
                    <Button
                      variant='ghost'
                      size='icon'
                      aria-label={t('Move up')}
                      disabled={index === 0}
                      onClick={() => props.onMove?.(index, -1)}
                    >
                      <ArrowUp aria-hidden='true' />
                    </Button>
                    <Button
                      variant='ghost'
                      size='icon'
                      aria-label={t('Move down')}
                      disabled={index === props.rules.length - 1}
                      onClick={() => props.onMove?.(index, 1)}
                    >
                      <ArrowDown aria-hidden='true' />
                    </Button>
                    <Button
                      variant='ghost'
                      size='icon'
                      aria-label={t('Edit Rule')}
                      onClick={() => props.onEdit?.(index)}
                    >
                      <Edit aria-hidden='true' />
                    </Button>
                    <Button
                      variant='ghost'
                      size='icon'
                      aria-label={t('Delete Rule')}
                      onClick={() => props.onDelete?.(index)}
                    >
                      <Trash2 aria-hidden='true' />
                    </Button>
                  </div>
                ),
              },
            ]),
      ]}
    />
  )
}

function conditionLines(rule: UpstreamErrorRule) {
  const lines: { label: string; value: string }[] = []
  if (rule.source) lines.push({ label: 'Source', value: rule.source })
  if (rule.status_codes?.length) {
    lines.push({ label: 'Status codes', value: rule.status_codes.join(', ') })
  }
  if (rule.error_codes?.length) {
    lines.push({ label: 'Error codes', value: rule.error_codes.join(', ') })
  }
  if (rule.keywords?.length) {
    lines.push({ label: 'Keywords', value: rule.keywords.join(', ') })
  }
  if (rule.message_regex?.length) {
    lines.push({
      label: 'Message regex',
      value: rule.message_regex.join(' | '),
    })
  }
  if (rule.channel_types?.length) {
    lines.push({ label: 'Channel types', value: rule.channel_types.join(', ') })
  }
  return lines
}
