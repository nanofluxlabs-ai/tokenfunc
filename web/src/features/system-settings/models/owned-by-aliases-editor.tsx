// TokenFunc 二开：owned_by 别名编辑器（渠道类型 → 对外名 的可增删行列表）。
// 受控组件：value 是 option 的 JSON 字符串，每次编辑把完整行序列化后回写；
// 行级校验结果通过 onValidityChange 通知表单，用于禁用保存。
import { Plus, Trash2 } from 'lucide-react'
import { useCallback, useEffect, useId, useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { EmptyState } from '@/components/empty-state'
import { Button } from '@/components/ui/button'
import { Combobox } from '@/components/ui/combobox'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { CHANNEL_TYPE_OPTIONS } from '@/features/channels/constants'

import {
  createOwnedByAliasRowId,
  parseOwnedByAliases,
  serializeOwnedByAliases,
  validateOwnedByAliasRow,
  type OwnedByAliasError,
  type OwnedByAliasRow,
} from './lib/owned-by-aliases'

type OwnedByAliasesEditorProps = {
  value: string
  onChange: (json: string) => void
  onValidityChange: (valid: boolean) => void
}

const fieldGridClassName =
  'grid min-w-0 flex-1 grid-cols-1 gap-2 sm:grid-cols-[minmax(0,1fr)_minmax(0,1fr)] sm:items-start'

function errorMessage(
  t: (key: string) => string,
  error: OwnedByAliasError | null
): string | null {
  if (error === 'type_required') return t('Select a channel type')
  if (error === 'alias_required') return t('Owner name is required')
  if (error === 'alias_pattern') {
    return t('Owner name must be 64 characters or fewer with no spaces')
  }
  if (error === 'duplicate') return t('Duplicate channel type')
  return null
}

type OwnedByAliasRowItemProps = {
  row: OwnedByAliasRow
  error: OwnedByAliasError | null
  onUpdate: (id: string, patch: Partial<OwnedByAliasRow>) => void
  onDelete: (id: string) => void
}

function OwnedByAliasRowItem(props: OwnedByAliasRowItemProps) {
  const { t } = useTranslation()
  const baseId = useId()
  const row = props.row
  const message = errorMessage(t, props.error)
  const typeInvalid =
    props.error === 'type_required' || props.error === 'duplicate'
  const aliasInvalid =
    props.error === 'alias_required' || props.error === 'alias_pattern'
  const channelTypeOptions = useMemo(
    () =>
      CHANNEL_TYPE_OPTIONS.map((option) => ({
        value: String(option.value),
        label: t(option.label),
      })),
    [t]
  )

  return (
    <div
      data-slot='owned-by-alias-row'
      className='bg-background flex min-w-0 flex-col gap-2 rounded-lg border p-2 sm:flex-row sm:items-start'
    >
      <div className={fieldGridClassName}>
        <div className='flex min-w-0 flex-col gap-1'>
          <Label htmlFor={`${baseId}-type`} className='text-xs sm:sr-only'>
            {t('Channel type')}
          </Label>
          <Combobox
            id={`${baseId}-type`}
            aria-label={t('Channel type')}
            aria-invalid={typeInvalid || undefined}
            options={channelTypeOptions}
            value={row.channelType === null ? null : String(row.channelType)}
            onValueChange={(value) =>
              props.onUpdate(row.id, {
                channelType: value ? Number(value) : null,
              })
            }
            placeholder={t('Select a channel type')}
          />
        </div>
        <div className='flex min-w-0 flex-col gap-1'>
          <Label htmlFor={`${baseId}-alias`} className='text-xs sm:sr-only'>
            {t('Public owner name')}
          </Label>
          <Input
            id={`${baseId}-alias`}
            value={row.alias}
            placeholder='custom'
            autoComplete='off'
            spellCheck={false}
            className='font-mono'
            aria-label={t('Public owner name')}
            aria-invalid={aliasInvalid || undefined}
            aria-describedby={message ? `${baseId}-error` : undefined}
            onChange={(event) =>
              props.onUpdate(row.id, { alias: event.target.value })
            }
          />
        </div>
        {message && (
          <p
            id={`${baseId}-error`}
            className='text-destructive text-xs sm:col-span-2'
          >
            {message}
          </p>
        )}
      </div>
      <Button
        type='button'
        variant='ghost'
        size='icon'
        aria-label={t('Delete')}
        className='self-end sm:self-start'
        onClick={() => props.onDelete(row.id)}
      >
        <Trash2 aria-hidden='true' />
      </Button>
    </div>
  )
}

export function OwnedByAliasesEditor(props: OwnedByAliasesEditorProps) {
  const { t } = useTranslation()
  const value = props.value
  const [rows, setRows] = useState<OwnedByAliasRow[]>(() =>
    parseOwnedByAliases(value)
  )

  // 表单字段被外部改动（reset）时重建行；自己写回的改动序列化后无差异，不重建
  useEffect(() => {
    setRows((current) =>
      serializeOwnedByAliases(current) ===
      serializeOwnedByAliases(parseOwnedByAliases(value))
        ? current
        : parseOwnedByAliases(value)
    )
  }, [value])

  const onChange = props.onChange
  const emitRows = useCallback(
    (next: OwnedByAliasRow[]) => {
      setRows(next)
      onChange(serializeOwnedByAliases(next))
    },
    [onChange]
  )

  // 重复只标在后出现的行上，先配置的那行保持有效
  const errors = useMemo(() => {
    const result = new Map<string, OwnedByAliasError | null>()
    const seenTypes: number[] = []
    for (const row of rows) {
      result.set(row.id, validateOwnedByAliasRow(row, seenTypes))
      if (row.channelType !== null) seenTypes.push(row.channelType)
    }
    return result
  }, [rows])
  const hasInvalidRows = [...errors.values()].some((error) => error !== null)

  const onValidityChange = props.onValidityChange
  useEffect(() => {
    onValidityChange(!hasInvalidRows)
  }, [hasInvalidRows, onValidityChange])

  const updateRow = useCallback(
    (id: string, patch: Partial<OwnedByAliasRow>) => {
      emitRows(rows.map((row) => (row.id === id ? { ...row, ...patch } : row)))
    },
    [emitRows, rows]
  )

  const deleteRow = useCallback(
    (id: string) => emitRows(rows.filter((row) => row.id !== id)),
    [emitRows, rows]
  )

  const addRow = useCallback(() => {
    emitRows([
      ...rows,
      { id: createOwnedByAliasRowId(), channelType: null, alias: '' },
    ])
  }, [emitRows, rows])

  return (
    <div className='space-y-2'>
      {rows.length > 0 && (
        <div
          className={`${fieldGridClassName} hidden pr-10 text-xs font-medium sm:grid`}
          aria-hidden='true'
        >
          <span>{t('Channel type')}</span>
          <span>{t('Public owner name')}</span>
        </div>
      )}
      {rows.length === 0 ? (
        <EmptyState
          title={t('No aliases configured')}
          description={t('Unmapped channel types keep their adaptor name.')}
        />
      ) : (
        <div className='space-y-2'>
          {rows.map((row) => (
            <OwnedByAliasRowItem
              key={row.id}
              row={row}
              error={errors.get(row.id) ?? null}
              onUpdate={updateRow}
              onDelete={deleteRow}
            />
          ))}
        </div>
      )}
      <Button type='button' variant='outline' size='sm' onClick={addRow}>
        <Plus aria-hidden='true' />
        {t('Add alias')}
      </Button>
    </div>
  )
}
