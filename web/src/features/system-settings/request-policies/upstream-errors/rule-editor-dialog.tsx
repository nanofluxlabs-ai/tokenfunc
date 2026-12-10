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
// TokenFunc 二开：上游错误识别规则编辑弹窗（全局规则与渠道覆盖规则共用）
import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Dialog } from '@/components/dialog'
import { TagInput } from '@/components/tag-input'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'
import { Textarea } from '@/components/ui/textarea'
import { parseHttpStatusCodeRules } from '@/lib/http-status-code-rules'
import {
  UPSTREAM_ERROR_RULE_CATEGORIES,
  type UpstreamErrorRule,
  validateUpstreamErrorRule,
} from '@/lib/upstream-error-policy'

import { SettingsSwitchField } from '../../components/settings-form-layout'
import { upstreamErrorCategoryLabel } from './labels'

const RULE_FORM_ID = 'upstream-error-rule-form'

type Draft = {
  name: string
  category: UpstreamErrorRule['category']
  source: NonNullable<UpstreamErrorRule['source']>
  statusCodes: string
  errorCodes: string[]
  keywords: string[]
  messageRegex: string
  channelTypes: string
  cooldown: boolean
}

function toDraft(rule: UpstreamErrorRule | null): Draft {
  return {
    name: rule?.name ?? '',
    category: rule?.category ?? 'provider_fault',
    source: rule?.source ?? '',
    statusCodes: (rule?.status_codes ?? []).join(','),
    errorCodes: rule?.error_codes ?? [],
    keywords: rule?.keywords ?? [],
    messageRegex: (rule?.message_regex ?? []).join('\n'),
    channelTypes: (rule?.channel_types ?? []).join(','),
    cooldown: rule?.cooldown !== false,
  }
}

// 草稿 → 规则：保留原规则上的未知扩展字段，空条件不写出
function fromDraft(
  draft: Draft,
  original: UpstreamErrorRule | null
): UpstreamErrorRule {
  const rule: UpstreamErrorRule = {
    ...original,
    name: draft.name.trim(),
    category: draft.category,
  }
  const statusCodes = parseHttpStatusCodeRules(draft.statusCodes).tokens
  const messageRegex = draft.messageRegex
    .split('\n')
    .map((line) => line.trim())
    .filter(Boolean)
  const channelTypes = draft.channelTypes
    .split(/[,，\s]+/)
    .map((value) => Number(value))
    .filter((value) => Number.isInteger(value) && value > 0)
  const assign = <K extends keyof UpstreamErrorRule>(
    key: K,
    value: UpstreamErrorRule[K] | undefined
  ) => {
    const empty =
      value === undefined ||
      value === '' ||
      (Array.isArray(value) && value.length === 0)
    if (empty) delete rule[key]
    else rule[key] = value
  }
  assign('source', draft.source || undefined)
  assign(
    'status_codes',
    parseHttpStatusCodeRules(draft.statusCodes).ok
      ? statusCodes
      : draft.statusCodes.split(',').map((s) => s.trim())
  )
  assign('error_codes', draft.errorCodes)
  assign('keywords', draft.keywords)
  assign('message_regex', messageRegex)
  assign('channel_types', channelTypes)
  assign('cooldown', draft.cooldown ? undefined : false)
  return rule
}

type UpstreamErrorRuleEditorDialogProps = {
  open: boolean
  onOpenChange: (open: boolean) => void
  rule: UpstreamErrorRule | null
  onSave: (rule: UpstreamErrorRule) => void
  // 渠道覆盖里规则只对本渠道生效，不展示渠道类型条件
  showChannelTypes?: boolean
}

export function UpstreamErrorRuleEditorDialog(
  props: UpstreamErrorRuleEditorDialogProps
) {
  const { t } = useTranslation()
  const [draft, setDraft] = useState<Draft>(() => toDraft(props.rule))
  const [error, setError] = useState('')

  useEffect(() => {
    if (props.open) {
      setDraft(toDraft(props.rule))
      setError('')
    }
  }, [props.open, props.rule])

  const set = <K extends keyof Draft>(key: K, value: Draft[K]) =>
    setDraft((current) => ({ ...current, [key]: value }))

  const submit = (event: React.FormEvent) => {
    event.preventDefault()
    const rule = fromDraft(draft, props.rule)
    const problem = validateUpstreamErrorRule(rule)
    if (problem) {
      setError(problem)
      return
    }
    props.onSave(rule)
    props.onOpenChange(false)
  }

  return (
    <Dialog
      open={props.open}
      onOpenChange={props.onOpenChange}
      title={props.rule ? t('Edit Rule') : t('Add Rule')}
      description={t(
        'All filled conditions must match; any value within one condition matches.'
      )}
      contentClassName='sm:max-w-3xl'
      footer={
        <>
          <Button
            type='button'
            variant='outline'
            onClick={() => props.onOpenChange(false)}
          >
            {t('Cancel')}
          </Button>
          <Button type='submit' form={RULE_FORM_ID}>
            {t('Save')}
          </Button>
        </>
      }
    >
      <form id={RULE_FORM_ID} onSubmit={submit} className='min-w-0 space-y-4'>
        <div className='grid gap-3 sm:grid-cols-2'>
          <div className='grid gap-1.5'>
            <Label required htmlFor='upstream-error-rule-name'>
              {t('Name')}
            </Label>
            <Input
              id='upstream-error-rule-name'
              value={draft.name}
              placeholder='relay balance exhausted'
              onChange={(event) => set('name', event.target.value)}
            />
          </div>
          <div className='grid gap-1.5'>
            <Label htmlFor='upstream-error-rule-category'>
              {t('Category')}
            </Label>
            <NativeSelect
              id='upstream-error-rule-category'
              className='w-full'
              value={draft.category}
              onChange={(event) =>
                set('category', event.target.value as Draft['category'])
              }
            >
              {UPSTREAM_ERROR_RULE_CATEGORIES.map((category) => (
                <NativeSelectOption key={category} value={category}>
                  {upstreamErrorCategoryLabel(t, category)}
                </NativeSelectOption>
              ))}
            </NativeSelect>
          </div>
        </div>

        <div className='grid gap-3 sm:grid-cols-2'>
          <div className='grid gap-1.5'>
            <Label htmlFor='upstream-error-rule-status'>
              {t('Status codes')}
            </Label>
            <Input
              id='upstream-error-rule-status'
              value={draft.statusCodes}
              placeholder='403,500-599'
              onChange={(event) => set('statusCodes', event.target.value)}
            />
          </div>
          <div className='grid gap-1.5'>
            <Label htmlFor='upstream-error-rule-source'>{t('Source')}</Label>
            <NativeSelect
              id='upstream-error-rule-source'
              className='w-full'
              value={draft.source}
              onChange={(event) =>
                set('source', event.target.value as Draft['source'])
              }
            >
              <NativeSelectOption value=''>
                {t('Any source')}
              </NativeSelectOption>
              <NativeSelectOption value='upstream'>
                {t('Upstream response')}
              </NativeSelectOption>
              <NativeSelectOption value='transport'>
                {t('Connection failure')}
              </NativeSelectOption>
            </NativeSelect>
          </div>
        </div>

        <div className='grid gap-1.5'>
          <Label>{t('Error codes')}</Label>
          <TagInput
            value={draft.errorCodes}
            onChange={(value) => set('errorCodes', value)}
            placeholder={t('Upstream error code or type, press Enter to add')}
          />
        </div>
        <div className='grid gap-1.5'>
          <Label>{t('Keywords')}</Label>
          <TagInput
            value={draft.keywords}
            onChange={(value) => set('keywords', value)}
            placeholder={t(
              'Case-insensitive text in the message, press Enter to add'
            )}
          />
        </div>
        <div className='grid gap-1.5'>
          <Label htmlFor='upstream-error-rule-regex'>
            {t('Message regex (one per line)')}
          </Label>
          <Textarea
            id='upstream-error-rule-regex'
            rows={3}
            value={draft.messageRegex}
            onChange={(event) => set('messageRegex', event.target.value)}
          />
        </div>
        {props.showChannelTypes ? (
          <div className='grid gap-1.5'>
            <Label htmlFor='upstream-error-rule-channel-types'>
              {t('Channel types')}
            </Label>
            <Input
              id='upstream-error-rule-channel-types'
              value={draft.channelTypes}
              placeholder='14,1'
              onChange={(event) => set('channelTypes', event.target.value)}
            />
            <span className='text-muted-foreground text-xs'>
              {t('Channel type IDs separated by commas; empty matches all.')}
            </span>
          </div>
        ) : null}
        <SettingsSwitchField
          controlId='upstream-error-rule-cooldown'
          checked={draft.cooldown}
          onCheckedChange={(checked) => set('cooldown', checked)}
          label={t('Count toward channel cooldown')}
          description={t(
            'Turn off for single-model failures such as a missing model.'
          )}
        />
        {error ? (
          <p role='alert' className='text-destructive text-sm'>
            {t(error)}
          </p>
        ) : null}
      </form>
    </Dialog>
  )
}
