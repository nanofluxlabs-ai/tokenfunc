// tokenfunc 二开：渠道「响应头覆盖」的可视化编辑弹窗，与参数覆盖的 Visual edit 并列。
import { Plus, Trash2 } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Dialog } from '@/components/dialog'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'

import {
  createResponseHeaderRule,
  parseResponseHeaderRules,
  serializeResponseHeaderRules,
  validateResponseHeaderRules,
  type ResponseHeaderRule,
  type ResponseHeaderRuleAction,
  type ResponseHeaderRuleMatch,
} from '../../lib/response-header-rules'

export type ResponseHeaderOverrideEditorDialogProps = {
  open: boolean
  value: string
  onOpenChange: (open: boolean) => void
  onSave: (value: string) => void
}

const MATCH_OPTIONS: { value: ResponseHeaderRuleMatch; label: string }[] = [
  { value: 'name', label: 'Response Header Name' },
  { value: 'regex', label: 'Regex' },
  { value: 'all', label: 'All headers' },
]

const ACTION_OPTIONS: { value: ResponseHeaderRuleAction; label: string }[] = [
  { value: 'allow', label: 'Allow' },
  { value: 'remove', label: 'Remove' },
  { value: 'rewrite', label: 'Rewrite' },
]

export function ResponseHeaderOverrideEditorDialog(
  props: ResponseHeaderOverrideEditorDialogProps
) {
  const { t } = useTranslation()
  // 弹窗按需挂载，初始化一次即可
  const [initial] = useState(() => parseResponseHeaderRules(props.value))
  const [rules, setRules] = useState<ResponseHeaderRule[]>(initial.rules)

  const updateRule = (id: string, patch: Partial<ResponseHeaderRule>) => {
    setRules((prev) =>
      prev.map((rule) => {
        if (rule.id !== id) return rule
        const next = { ...rule, ...patch }
        // 正则 / 通配不支持改写，切换匹配方式时把动作收回到放行
        if (next.match !== 'name' && next.action === 'rewrite') {
          next.action = 'allow'
          next.value = ''
        }
        if (next.match === 'all') next.pattern = ''
        return next
      })
    )
  }

  const handleSave = () => {
    const issues = validateResponseHeaderRules(rules)
    const first = issues[0]
    if (first) {
      if (first.code === 'pattern_required') {
        toast.error(t('Header name or regex is required'))
      } else if (first.code === 'invalid_regex') {
        toast.error(t('Invalid regex: {{pattern}}', { pattern: first.pattern }))
      } else {
        toast.error(t('Rewrite value is required'))
      }
      return
    }
    props.onSave(serializeResponseHeaderRules(rules))
    props.onOpenChange(false)
  }

  return (
    <Dialog
      open={props.open}
      onOpenChange={props.onOpenChange}
      title={t('Response Header Override')}
      description={t(
        'Only standard content and cache headers from the upstream reach the client by default; allow, remove or rewrite the rest here'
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
          <Button type='button' onClick={handleSave}>
            {t('Save')}
          </Button>
        </>
      }
    >
      <div className='space-y-3'>
        {initial.error && (
          <Alert variant='destructive'>
            <AlertDescription>
              {t('Existing JSON could not be parsed; saving will replace it')}
            </AlertDescription>
          </Alert>
        )}
        <p className='text-muted-foreground text-xs'>
          {t(
            'Exact header names win over regex rules, which win over "All headers". Rewrite supports {{upstream}} (upstream value) and {{request_id}} (gateway request ID).',
            { upstream: '{upstream}', request_id: '{request_id}' }
          )}
        </p>
        {rules.length > 0 ? (
          <div className='space-y-2'>
            <div className='text-muted-foreground hidden grid-cols-[140px_1fr_120px_1fr_auto] gap-2 text-xs font-medium sm:grid'>
              <div>{t('Match')}</div>
              <div>{t('Response Header Name')}</div>
              <div>{t('Action')}</div>
              <div>{t('Value')}</div>
              <div className='w-9' />
            </div>
            {rules.map((rule) => (
              <div
                key={rule.id}
                className='grid grid-cols-1 gap-2 rounded-md border p-2 sm:grid-cols-[140px_1fr_120px_1fr_auto] sm:border-0 sm:p-0'
              >
                <Select
                  items={MATCH_OPTIONS.map((o) => ({
                    value: o.value,
                    label: t(o.label),
                  }))}
                  value={rule.match}
                  onValueChange={(v) =>
                    v !== null &&
                    updateRule(rule.id, { match: v as ResponseHeaderRuleMatch })
                  }
                >
                  <SelectTrigger className='w-full' aria-label={t('Match')}>
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent alignItemWithTrigger={false}>
                    <SelectGroup>
                      {MATCH_OPTIONS.map((o) => (
                        <SelectItem key={o.value} value={o.value}>
                          {t(o.label)}
                        </SelectItem>
                      ))}
                    </SelectGroup>
                  </SelectContent>
                </Select>
                <Input
                  value={rule.match === 'all' ? '*' : rule.pattern}
                  onChange={(e) =>
                    updateRule(rule.id, { pattern: e.target.value })
                  }
                  disabled={rule.match === 'all'}
                  placeholder={
                    rule.match === 'regex'
                      ? '^anthropic-ratelimit-.*$'
                      : 'X-Request-Id'
                  }
                  aria-label={t('Response Header Name')}
                />
                <Select
                  items={ACTION_OPTIONS.filter(
                    (o) => rule.match === 'name' || o.value !== 'rewrite'
                  ).map((o) => ({ value: o.value, label: t(o.label) }))}
                  value={rule.action}
                  onValueChange={(v) =>
                    v !== null &&
                    updateRule(rule.id, {
                      action: v as ResponseHeaderRuleAction,
                    })
                  }
                >
                  <SelectTrigger className='w-full' aria-label={t('Action')}>
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent alignItemWithTrigger={false}>
                    <SelectGroup>
                      {ACTION_OPTIONS.filter(
                        (o) => rule.match === 'name' || o.value !== 'rewrite'
                      ).map((o) => (
                        <SelectItem key={o.value} value={o.value}>
                          {t(o.label)}
                        </SelectItem>
                      ))}
                    </SelectGroup>
                  </SelectContent>
                </Select>
                <Input
                  value={rule.value}
                  onChange={(e) =>
                    updateRule(rule.id, { value: e.target.value })
                  }
                  disabled={rule.action !== 'rewrite'}
                  placeholder={rule.action === 'rewrite' ? '{request_id}' : '—'}
                  aria-label={t('Value')}
                />
                <Button
                  type='button'
                  variant='ghost'
                  size='icon'
                  className='h-8 w-9'
                  onClick={() =>
                    setRules((prev) => prev.filter((r) => r.id !== rule.id))
                  }
                  aria-label={t('Delete rule')}
                >
                  <Trash2 className='h-4 w-4' aria-hidden='true' />
                </Button>
              </div>
            ))}
          </div>
        ) : (
          <div className='text-muted-foreground flex h-20 items-center justify-center rounded-md border border-dashed text-sm'>
            {t('No response header rules yet')}
          </div>
        )}
        <Button
          type='button'
          variant='outline'
          size='sm'
          className='w-full'
          onClick={() =>
            setRules((prev) => [...prev, createResponseHeaderRule()])
          }
        >
          <Plus className='mr-2 h-4 w-4' />
          {t('Add Rule')}
        </Button>
      </div>
    </Dialog>
  )
}
