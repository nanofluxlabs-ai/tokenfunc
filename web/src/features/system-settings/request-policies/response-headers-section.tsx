// tokenfunc 二开：上游响应头过滤 + 响应体字段剥离（请求处理 → 响应头与响应体）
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
  DEFAULT_UPSTREAM_REQUEST_ID_HEADERS,
  invalidHeaderNames as invalidTraceHeaderNames,
  normalizeHeaderList,
} from '@/lib/trace-setting'

import {
  SettingsControlGroup,
  SettingsForm,
  SettingsSwitchContent,
  SettingsSwitchItem,
} from '../components/settings-form-layout'
import { SettingsPageFormActions } from '../components/settings-page-context'
import { SettingsSection } from '../components/settings-section'
import { useResetForm } from '../hooks/use-reset-form'
import {
  DEFAULT_RESPONSE_BODY_STRIP_FIELDS,
  DEFAULT_RESPONSE_HEADER_ALLOWLIST,
  type ResponseBodySettings,
  type ResponseHeaderSettings,
  type TraceHeaderSettings,
} from './defaults'
import { useSavePolicy } from './use-save-policy'

const ENABLED_KEY = 'response_header_setting.filter_enabled' as const
const ALLOWLIST_KEY = 'response_header_setting.default_allowlist' as const
const BODY_ENABLED_KEY = 'response_body_setting.filter_enabled' as const
const STRIP_FIELDS_KEY = 'response_body_setting.strip_fields' as const
const RESTORE_MODEL_KEY = 'response_body_setting.restore_model_name' as const
const REPLACE_ID_KEY = 'response_body_setting.replace_response_id' as const
// TokenFunc 二开：提取上游请求 ID 的头名（写入日志 upstream_request_id）
const UPSTREAM_ID_HEADERS_KEY =
  'trace_setting.upstream_request_id_headers' as const
// 与后端 ParseStripFields 一致：点分段、不允许空段；# 开头为注释
const STRIP_FIELD_PATH = /^[^.\s]+(\.[^.\s]+)*$/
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

/** 规范化剥离名单：去每行首尾空白与空行 */
function normalizeStripFields(text: string): string {
  return text
    .split('\n')
    .map((item) => item.trim())
    .filter(Boolean)
    .join('\n')
}

function invalidStripFields(text: string): string[] {
  return normalizeStripFields(text)
    .split('\n')
    .filter(
      (line) => line && !line.startsWith('#') && !STRIP_FIELD_PATH.test(line)
    )
}

type NormalizedValues = {
  [ENABLED_KEY]: boolean
  [ALLOWLIST_KEY]: string
  [BODY_ENABLED_KEY]: boolean
  [STRIP_FIELDS_KEY]: string
  [RESTORE_MODEL_KEY]: boolean
  [REPLACE_ID_KEY]: boolean
  [UPSTREAM_ID_HEADERS_KEY]: string
}

type ResponseHeadersSectionProps = {
  defaultValues: ResponseHeaderSettings &
    ResponseBodySettings &
    TraceHeaderSettings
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
        body_filter_enabled: z.boolean(),
        strip_fields: z.string().superRefine((value, ctx) => {
          const invalid = invalidStripFields(value)
          if (invalid.length > 0) {
            ctx.addIssue({
              code: 'custom',
              message: t('Invalid field path: {{paths}}', {
                paths: invalid.join(', '),
              }),
            })
          }
        }),
        restore_model_name: z.boolean(),
        replace_response_id: z.boolean(),
        upstream_id_headers: z.string().superRefine((value, ctx) => {
          const invalid = invalidTraceHeaderNames(value, false)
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
      body_filter_enabled: defaultValues[BODY_ENABLED_KEY] ?? true,
      strip_fields: (defaultValues[STRIP_FIELDS_KEY] ?? '').replaceAll(
        '\r\n',
        '\n'
      ),
      restore_model_name: defaultValues[RESTORE_MODEL_KEY] ?? true,
      replace_response_id: defaultValues[REPLACE_ID_KEY] ?? false,
      upstream_id_headers: (
        defaultValues[UPSTREAM_ID_HEADERS_KEY] ?? ''
      ).replaceAll('\r\n', '\n'),
    }),
    [defaultValues]
  )
  const normalize = (values: FormValues): NormalizedValues => ({
    [ENABLED_KEY]: values.filter_enabled,
    [ALLOWLIST_KEY]: normalizeHeaderAllowlist(values.allowlist),
    [BODY_ENABLED_KEY]: values.body_filter_enabled,
    [STRIP_FIELDS_KEY]: normalizeStripFields(values.strip_fields),
    [RESTORE_MODEL_KEY]: values.restore_model_name,
    [REPLACE_ID_KEY]: values.replace_response_id,
    [UPSTREAM_ID_HEADERS_KEY]: normalizeHeaderList(values.upstream_id_headers),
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
  const bodyFilterEnabled = form.watch('body_filter_enabled')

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
      form.setValue('strip_fields', normalized[STRIP_FIELDS_KEY])
      form.setValue('upstream_id_headers', normalized[UPSTREAM_ID_HEADERS_KEY])
    } catch (error) {
      handleServerError(error)
    }
  }

  return (
    <SettingsSection title={t('Response headers and body')}>
      <Form {...form}>
        <SettingsForm onSubmit={form.handleSubmit(onSubmit)}>
          <SettingsPageFormActions
            onSave={form.handleSubmit(onSubmit)}
            isSaving={form.formState.isSubmitting}
          />
          <SettingsControlGroup>
            <div className='space-y-1'>
              <h4 className='text-sm font-semibold'>{t('Response headers')}</h4>
              <p className='text-muted-foreground text-sm'>
                {t(
                  'Upstream response headers outside this list are dropped before reaching the client. Channel rules in Response Header Override can still allow, remove or rewrite individual headers.'
                )}
              </p>
            </div>
            <FormField
              control={form.control}
              name='filter_enabled'
              render={({ field }) => (
                <SettingsSwitchItem>
                  <SettingsSwitchContent>
                    <FormLabel>
                      {t('Filter upstream response headers')}
                    </FormLabel>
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
                      aria-label={t(
                        'Default upstream response header allowlist'
                      )}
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
            <FormField
              control={form.control}
              name='upstream_id_headers'
              render={({ field }) => (
                <FormItem>
                  <div className='flex flex-wrap items-center justify-between gap-2'>
                    <FormLabel>{t('Upstream request ID headers')}</FormLabel>
                    <Button
                      type='button'
                      variant='ghost'
                      size='sm'
                      onClick={() =>
                        form.setValue(
                          'upstream_id_headers',
                          DEFAULT_UPSTREAM_REQUEST_ID_HEADERS,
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
                      rows={4}
                      spellCheck={false}
                      className='font-mono text-xs'
                      placeholder='X-Oneapi-Request-Id'
                      aria-label={t('Upstream request ID headers')}
                    />
                  </FormControl>
                  <FormDescription>
                    {t(
                      "One header name per line, tried in order. The first non-empty value is saved as the log's upstream request ID for tracing with the provider. These headers are never returned to clients unless allowed above. Channels can override the list."
                    )}
                  </FormDescription>
                  <FormMessage />
                </FormItem>
              )}
            />
          </SettingsControlGroup>
          <SettingsControlGroup>
            <div className='space-y-1'>
              <h4 className='text-sm font-semibold'>{t('Response body')}</h4>
              <p className='text-muted-foreground text-sm'>
                {t(
                  'Fields matching the strip list are removed from relay responses (JSON and each streaming event) before reaching the client. Billing uses the upstream usage before stripping. Other fields pass through so vendor features such as reasoning content keep working.'
                )}
              </p>
            </div>
            <FormField
              control={form.control}
              name='body_filter_enabled'
              render={({ field }) => (
                <SettingsSwitchItem>
                  <SettingsSwitchContent>
                    <FormLabel>{t('Filter response body')}</FormLabel>
                    <FormDescription>
                      {t(
                        'When off, response bodies are written to the client as produced by the gateway, including internal billing fields'
                      )}
                    </FormDescription>
                  </SettingsSwitchContent>
                  <FormControl>
                    <Switch
                      checked={field.value}
                      onCheckedChange={field.onChange}
                      aria-label={t('Filter response body')}
                    />
                  </FormControl>
                </SettingsSwitchItem>
              )}
            />
            {!bodyFilterEnabled && (
              <Alert variant='destructive'>
                <AlertDescription>
                  {t(
                    'Response body filtering is off: internal billing fields, upstream cost and upstream model names may reach the client'
                  )}
                </AlertDescription>
              </Alert>
            )}
            <FormField
              control={form.control}
              name='strip_fields'
              render={({ field }) => (
                <FormItem>
                  <div className='flex flex-wrap items-center justify-between gap-2'>
                    <FormLabel>{t('Response body strip list')}</FormLabel>
                    <Button
                      type='button'
                      variant='ghost'
                      size='sm'
                      disabled={!bodyFilterEnabled}
                      onClick={() =>
                        form.setValue(
                          'strip_fields',
                          DEFAULT_RESPONSE_BODY_STRIP_FIELDS,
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
                      rows={8}
                      spellCheck={false}
                      disabled={!bodyFilterEnabled}
                      className='font-mono text-xs'
                      placeholder='usage.cost'
                      aria-label={t('Response body strip list')}
                    />
                  </FormControl>
                  <FormDescription>
                    {t(
                      'One JSON path per line as seen by the client, segments separated by dots. * matches one segment (including array items), ** matches any depth, for example **.usage.cost or choices.*.message.vendor_field. Lines starting with # are comments.'
                    )}
                  </FormDescription>
                  <FormMessage />
                </FormItem>
              )}
            />
            <FormField
              control={form.control}
              name='restore_model_name'
              render={({ field }) => (
                <SettingsSwitchItem>
                  <SettingsSwitchContent>
                    <FormLabel>{t('Restore requested model name')}</FormLabel>
                    <FormDescription>
                      {t(
                        'Rewrite the model field in responses back to the model the client requested, so mapped upstream model names are not exposed'
                      )}
                    </FormDescription>
                  </SettingsSwitchContent>
                  <FormControl>
                    <Switch
                      checked={field.value}
                      onCheckedChange={field.onChange}
                      disabled={!bodyFilterEnabled}
                      aria-label={t('Restore requested model name')}
                    />
                  </FormControl>
                </SettingsSwitchItem>
              )}
            />
            <FormField
              control={form.control}
              name='replace_response_id'
              render={({ field }) => (
                <SettingsSwitchItem>
                  <SettingsSwitchContent>
                    <FormLabel>{t('Replace response id')}</FormLabel>
                    <FormDescription>
                      {t(
                        'Replace the id of Chat Completions and Claude Messages responses with one derived from the gateway request id. Responses API ids are kept because clients send them back as previous_response_id.'
                      )}
                    </FormDescription>
                  </SettingsSwitchContent>
                  <FormControl>
                    <Switch
                      checked={field.value}
                      onCheckedChange={field.onChange}
                      disabled={!bodyFilterEnabled}
                      aria-label={t('Replace response id')}
                    />
                  </FormControl>
                </SettingsSwitchItem>
              )}
            />
          </SettingsControlGroup>
        </SettingsForm>
      </Form>
    </SettingsSection>
  )
}
