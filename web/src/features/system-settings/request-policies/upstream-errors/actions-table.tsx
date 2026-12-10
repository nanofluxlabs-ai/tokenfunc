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
// TokenFunc 二开：上游错误类别 → 动作表。全局模式下五行都可编辑；
// 渠道覆盖模式下每行先勾选「覆盖」，未勾选时显示继承的全局动作。
import { useTranslation } from 'react-i18next'

import { StaticDataTable } from '@/components/data-table'
import { Checkbox } from '@/components/ui/checkbox'
import { Input } from '@/components/ui/input'
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'
import { Switch } from '@/components/ui/switch'
import {
  DEFAULT_UPSTREAM_ERROR_ACTIONS,
  UPSTREAM_ERROR_CATEGORIES,
  type UpstreamErrorAction,
  type UpstreamErrorActions,
  type UpstreamErrorCategory,
  validateUpstreamErrorAction,
} from '@/lib/upstream-error-policy'

import {
  upstreamErrorCategoryDescription,
  upstreamErrorCategoryLabel,
} from './labels'

type UpstreamErrorActionsTableProps = {
  value: UpstreamErrorActions
  onChange: (value: UpstreamErrorActions) => void
  // 渠道覆盖模式：传入全局动作，未覆盖的类别显示继承值
  inherited?: Record<UpstreamErrorCategory, UpstreamErrorAction>
  disabled?: boolean
}

export function UpstreamErrorActionsTable(
  props: UpstreamErrorActionsTableProps
) {
  const { t } = useTranslation()
  const overrideMode = props.inherited !== undefined

  const update = (
    category: UpstreamErrorCategory,
    action: UpstreamErrorAction | undefined
  ) => {
    const next = { ...props.value }
    if (action === undefined) delete next[category]
    else next[category] = action
    props.onChange(next)
  }

  return (
    <StaticDataTable
      className='overflow-x-auto'
      containerProps={{
        role: 'region',
        'aria-label': t('Actions by category'),
        tabIndex: 0,
      }}
      tableClassName='min-w-[720px] [&_td]:py-3'
      data={[...UPSTREAM_ERROR_CATEGORIES]}
      getRowKey={(category) => category}
      columns={[
        {
          id: 'category',
          header: t('Category'),
          className: 'w-[38%]',
          cell: (category) => (
            <div className='flex min-w-0 flex-col gap-1'>
              <span className='font-medium'>
                {upstreamErrorCategoryLabel(t, category)}
              </span>
              <span className='text-muted-foreground text-xs whitespace-normal'>
                {upstreamErrorCategoryDescription(t, category)}
              </span>
            </div>
          ),
        },
        ...(overrideMode
          ? [
              {
                id: 'override',
                header: t('Override'),
                className: 'w-24',
                cell: (category: UpstreamErrorCategory) => (
                  <Checkbox
                    aria-label={t('Override {{category}}', {
                      category: upstreamErrorCategoryLabel(t, category),
                    })}
                    disabled={props.disabled}
                    checked={props.value[category] !== undefined}
                    onCheckedChange={(checked) =>
                      update(
                        category,
                        checked
                          ? (props.inherited?.[category] ??
                              DEFAULT_UPSTREAM_ERROR_ACTIONS[category])
                          : undefined
                      )
                    }
                  />
                ),
              },
            ]
          : []),
        {
          id: 'retry',
          header: t('Switch channel'),
          className: 'w-32',
          cell: (category) => {
            const action = effectiveAction(props, category)
            return (
              <Switch
                aria-label={t('Switch channel for {{category}}', {
                  category: upstreamErrorCategoryLabel(t, category),
                })}
                disabled={props.disabled || !editable(props, category)}
                checked={action.retry}
                onCheckedChange={(checked) =>
                  update(category, { ...action, retry: checked })
                }
              />
            )
          },
        },
        {
          id: 'response',
          header: t('Response to client'),
          className: 'w-44',
          cell: (category) => {
            const action = effectiveAction(props, category)
            return (
              <NativeSelect
                aria-label={t('Response for {{category}}', {
                  category: upstreamErrorCategoryLabel(t, category),
                })}
                className='w-full'
                disabled={props.disabled || !editable(props, category)}
                value={action.response}
                onChange={(event) => {
                  const response = event.target
                    .value as UpstreamErrorAction['response']
                  update(category, {
                    ...action,
                    response,
                    fallback_status:
                      response === 'fallback'
                        ? (action.fallback_status ??
                          DEFAULT_UPSTREAM_ERROR_ACTIONS[category]
                            .fallback_status ??
                          0)
                        : undefined,
                  })
                }}
              >
                <NativeSelectOption value='passthrough'>
                  {t('Pass through')}
                </NativeSelectOption>
                <NativeSelectOption value='fallback'>
                  {t('Unified message')}
                </NativeSelectOption>
              </NativeSelect>
            )
          },
        },
        {
          id: 'status',
          header: t('Fallback status'),
          className: 'w-36',
          cell: (category) => {
            const action = effectiveAction(props, category)
            if (action.response !== 'fallback') {
              return <span className='text-muted-foreground'>—</span>
            }
            const error = validateUpstreamErrorAction(action)
            return (
              <div className='grid gap-1'>
                <Input
                  type='number'
                  min={0}
                  max={599}
                  aria-label={t('Fallback status for {{category}}', {
                    category: upstreamErrorCategoryLabel(t, category),
                  })}
                  aria-invalid={error ? true : undefined}
                  disabled={props.disabled || !editable(props, category)}
                  value={action.fallback_status ?? 0}
                  onChange={(event) =>
                    update(category, {
                      ...action,
                      fallback_status: Number(event.target.value) || 0,
                    })
                  }
                />
                <span className='text-muted-foreground text-xs'>
                  {error ? t(error) : t('0 keeps the upstream status')}
                </span>
              </div>
            )
          },
        },
      ]}
    />
  )
}

function editable(
  props: UpstreamErrorActionsTableProps,
  category: UpstreamErrorCategory
): boolean {
  return props.inherited === undefined || props.value[category] !== undefined
}

function effectiveAction(
  props: UpstreamErrorActionsTableProps,
  category: UpstreamErrorCategory
): UpstreamErrorAction {
  return (
    props.value[category] ??
    props.inherited?.[category] ??
    DEFAULT_UPSTREAM_ERROR_ACTIONS[category]
  )
}
