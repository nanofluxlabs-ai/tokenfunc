// tokenfunc 二开：上游响应头默认放行名单（请求处理 → 响应头）
import { zodResolver } from '@hookform/resolvers/zod'
import { useEffect, useMemo, useRef } from 'react'
import { useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import * as z from 'zod'

import { Button } from '@/components/ui/button'
import {
  Form,
  FormControl,
  FormDescription,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Textarea } from '@/components/ui/textarea'
import { handleServerError } from '@/lib/handle-server-error'

import { SettingsForm } from '../components/settings-form-layout'
import { SettingsPageFormActions } from '../components/settings-page-context'
import { SettingsSection } from '../components/settings-section'
import { useResetForm } from '../hooks/use-reset-form'
import {
  DEFAULT_RESPONSE_HEADER_ALLOWLIST,
  type ResponseHeaderSettings,
} from './defaults'
import { useSavePolicy } from './use-save-policy'

const OPTION_KEY = 'response_header_setting.default_allowlist' as const
// RFC 7230 token 字符；与后端按换行 / 逗号切分后逐项 trim 的解析一致
const HEADER_NAME = /^[!#$%&'*+.^_`|~0-9A-Za-z-]+$/

/** 规范化成「一行一个」：拆换行与逗号、去空白、去空行 */
function normalizeHeaderAllowlist(text: string): string {
  return text
    .split(/[\n,]/)
    .map((item) => item.trim())
    .filter(Boolean)
    .join('\n')
}

function invalidHeaderNames(text: string): string[] {
  return normalizeHeaderAllowlist(text)
    .split('\n')
    .filter((name) => name && !HEADER_NAME.test(name))
}

type ResponseHeadersSectionProps = {
  defaultValues: ResponseHeaderSettings
}

export function ResponseHeadersSection({
  defaultValues,
}: ResponseHeadersSectionProps) {
  const { t } = useTranslation()
  const savePolicy = useSavePolicy()
  const schema = useMemo(
    () =>
      z.object({
        allowlist: z.string().superRefine((value, ctx) => {
          const invalid = invalidHeaderNames(value)
          if (invalid.length > 0) {
            ctx.addIssue({
              code: 'custom',
              message: t('Invalid header name: {{names}}', {
                names: invalid.join(', '),
              }),
            })
          }
        }),
      }),
    [t]
  )
  type FormValues = z.infer<typeof schema>

  const formDefaults = useMemo<FormValues>(
    () => ({
      allowlist: (defaultValues[OPTION_KEY] ?? '').replaceAll('\r\n', '\n'),
    }),
    [defaultValues]
  )
  const baselineRef = useRef(normalizeHeaderAllowlist(formDefaults.allowlist))
  const form = useForm<FormValues>({
    resolver: zodResolver(schema),
    defaultValues: formDefaults,
  })
  useResetForm(form, formDefaults)
  useEffect(() => {
    baselineRef.current = normalizeHeaderAllowlist(formDefaults.allowlist)
  }, [formDefaults])

  const onSubmit = async (values: FormValues) => {
    const normalized = normalizeHeaderAllowlist(values.allowlist)
    if (normalized === baselineRef.current) {
      toast.info(t('No changes to save'))
      return
    }
    try {
      await savePolicy.mutateAsync({ [OPTION_KEY]: normalized })
      baselineRef.current = normalized
      form.setValue('allowlist', normalized)
    } catch (error) {
      handleServerError(error)
    }
  }

  return (
    <SettingsSection title={t('Response headers')}>
      <div className='text-muted-foreground space-y-1 text-sm'>
        <p>
          {t(
            'Upstream response headers outside this list are dropped before reaching the client. Channel rules in Response Header Override can still allow, remove or rewrite individual headers.'
          )}
        </p>
      </div>
      <Form {...form}>
        <SettingsForm onSubmit={form.handleSubmit(onSubmit)}>
          <SettingsPageFormActions
            onSave={form.handleSubmit(onSubmit)}
            isSaving={form.formState.isSubmitting}
          />
          <FormField
            control={form.control}
            name='allowlist'
            render={({ field }) => (
              <FormItem>
                <div className='flex flex-wrap items-center justify-between gap-2'>
                  <FormLabel>
                    {t('Default upstream response header allowlist')}
                  </FormLabel>
                  <Button
                    type='button'
                    variant='ghost'
                    size='sm'
                    onClick={() =>
                      form.setValue(
                        'allowlist',
                        DEFAULT_RESPONSE_HEADER_ALLOWLIST,
                        { shouldDirty: true, shouldValidate: true }
                      )
                    }
                  >
                    {t('Restore defaults')}
                  </Button>
                </div>
                <FormControl>
                  <Textarea
                    {...field}
                    rows={14}
                    spellCheck={false}
                    className='font-mono text-xs'
                    placeholder='Content-Type'
                  />
                </FormControl>
                <FormDescription>
                  {t(
                    'One header name per line, case-insensitive. Keep Content-Type; X-Reasoning-Included and X-Codex-Turn-State are required by Codex CLI.'
                  )}
                </FormDescription>
                <FormMessage />
              </FormItem>
            )}
          />
        </SettingsForm>
      </Form>
    </SettingsSection>
  )
}
