// tokenfunc 二开：上游响应头过滤开关 + 默认放行名单（请求处理 → 响应头）
import { zodResolver } from '@hookform/resolvers/zod'
import { useEffect, useMemo, useRef } from 'react'
import { useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import * as z from 'zod'

import { Alert, AlertDescription } from '@/components/ui/alert'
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
import { Switch } from '@/components/ui/switch'
import { Textarea } from '@/components/ui/textarea'
import { handleServerError } from '@/lib/handle-server-error'

import {
  SettingsForm,
  SettingsSwitchContent,
  SettingsSwitchItem,
} from '../components/settings-form-layout'
import { SettingsPageFormActions } from '../components/settings-page-context'
import { SettingsSection } from '../components/settings-section'
import { useResetForm } from '../hooks/use-reset-form'
import {
  DEFAULT_RESPONSE_HEADER_ALLOWLIST,
  type ResponseHeaderSettings,
} from './defaults'
import { useSavePolicy } from './use-save-policy'

const ENABLED_KEY = 'response_header_setting.filter_enabled' as const
const ALLOWLIST_KEY = 'response_header_setting.default_allowlist' as const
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

type NormalizedValues = {
  [ENABLED_KEY]: boolean
  [ALLOWLIST_KEY]: string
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
        filter_enabled: z.boolean(),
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
      filter_enabled: defaultValues[ENABLED_KEY] ?? true,
      allowlist: (defaultValues[ALLOWLIST_KEY] ?? '').replaceAll('\r\n', '\n'),
    }),
    [defaultValues]
  )
  const normalize = (values: FormValues): NormalizedValues => ({
    [ENABLED_KEY]: values.filter_enabled,
    [ALLOWLIST_KEY]: normalizeHeaderAllowlist(values.allowlist),
  })
  const baselineRef = useRef<NormalizedValues>(normalize(formDefaults))
  const form = useForm<FormValues>({
    resolver: zodResolver(schema),
    defaultValues: formDefaults,
  })
  useResetForm(form, formDefaults)
  useEffect(() => {
    baselineRef.current = normalize(formDefaults)
  }, [formDefaults])

  const filterEnabled = form.watch('filter_enabled')

  const onSubmit = async (values: FormValues) => {
    const normalized = normalize(values)
    const updates = (Object.keys(normalized) as Array<keyof NormalizedValues>)
      .filter((key) => normalized[key] !== baselineRef.current[key])
      .map((key) => [key, String(normalized[key])] as const)
    if (updates.length === 0) {
      toast.info(t('No changes to save'))
      return
    }
    try {
      await savePolicy.mutateAsync(Object.fromEntries(updates))
      baselineRef.current = normalized
      form.setValue('allowlist', normalized[ALLOWLIST_KEY])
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
            name='filter_enabled'
            render={({ field }) => (
              <SettingsSwitchItem>
                <SettingsSwitchContent>
                  <FormLabel>{t('Filter upstream response headers')}</FormLabel>
                  <FormDescription>
                    {t(
                      'When off, every upstream response header is forwarded to the client; channel rules that remove or rewrite headers still apply'
                    )}
                  </FormDescription>
                </SettingsSwitchContent>
                <FormControl>
                  <Switch
                    checked={field.value}
                    onCheckedChange={field.onChange}
                    aria-label={t('Filter upstream response headers')}
                  />
                </FormControl>
              </SettingsSwitchItem>
            )}
          />
          {!filterEnabled && (
            <Alert variant='destructive'>
              <AlertDescription>
                {t(
                  'Filtering is off: upstream response headers are forwarded as-is and may expose the upstream provider'
                )}
              </AlertDescription>
            </Alert>
          )}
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
                    disabled={!filterEnabled}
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
                    disabled={!filterEnabled}
                    className='font-mono text-xs'
                    placeholder='Content-Type'
                    aria-label={t('Default upstream response header allowlist')}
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
