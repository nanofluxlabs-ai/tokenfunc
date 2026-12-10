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
// TokenFunc 二开：可编辑的规则列表（表格 + 新增 / 编辑 / 删除 / 调序），全局与渠道覆盖共用
import { Plus } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import type { UpstreamErrorRule } from '@/lib/upstream-error-policy'

import { UpstreamErrorRuleEditorDialog } from './rule-editor-dialog'
import { UpstreamErrorRulesTable } from './rules-table'

type UpstreamErrorRulesEditorProps = {
  rules: UpstreamErrorRule[]
  onChange: (rules: UpstreamErrorRule[]) => void
  ariaLabel: string
  emptyDescription?: string
  showChannelTypes?: boolean
  disabled?: boolean
}

export function UpstreamErrorRulesEditor(props: UpstreamErrorRulesEditorProps) {
  const { t } = useTranslation()
  // editing: null = 关闭，-1 = 新增，>= 0 = 编辑该下标
  const [editing, setEditing] = useState<number | null>(null)

  const save = (rule: UpstreamErrorRule) => {
    if (editing === null) return
    if (editing < 0) {
      props.onChange([...props.rules, rule])
      return
    }
    props.onChange(props.rules.map((item, i) => (i === editing ? rule : item)))
  }
  const move = (index: number, offset: -1 | 1) => {
    const target = index + offset
    if (target < 0 || target >= props.rules.length) return
    const next = [...props.rules]
    ;[next[index], next[target]] = [next[target], next[index]]
    props.onChange(next)
  }

  return (
    <div className='space-y-3'>
      <UpstreamErrorRulesTable
        rules={props.rules}
        ariaLabel={props.ariaLabel}
        emptyDescription={props.emptyDescription}
        readOnly={props.disabled}
        onEdit={(index) => setEditing(index)}
        onDelete={(index) =>
          props.onChange(props.rules.filter((_, i) => i !== index))
        }
        onMove={move}
      />
      {props.disabled ? null : (
        <Button type='button' variant='outline' onClick={() => setEditing(-1)}>
          <Plus aria-hidden='true' />
          {t('Add Rule')}
        </Button>
      )}
      <UpstreamErrorRuleEditorDialog
        open={editing !== null}
        onOpenChange={(open) => {
          if (!open) setEditing(null)
        }}
        rule={editing !== null && editing >= 0 ? props.rules[editing] : null}
        onSave={save}
        showChannelTypes={props.showChannelTypes}
      />
    </div>
  )
}
