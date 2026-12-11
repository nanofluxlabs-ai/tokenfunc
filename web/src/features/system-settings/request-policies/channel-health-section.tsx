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
import { zodResolver } from '@hookform/resolvers/zod'
import { useMemo, useRef, useEffect } from 'react'
import { useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import * as z from 'zod'

import {
  Form,
  FormControl,
  FormDescription,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Input } from '@/components/ui/input'
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Separator } from '@/components/ui/separator'
import { Switch } from '@/components/ui/switch'
import { Textarea } from '@/components/ui/textarea'
import { handleServerError } from '@/lib/handle-server-error'
import { parseHttpStatusCodeRules } from '@/lib/http-status-code-rules'

import {
  SettingsControlChildren,
  SettingsControlGroup,
  SettingsForm,
  SettingsFormGrid,
  SettingsSwitchContent,
  SettingsSwitchItem,
} from '../components/settings-form-layout'
import { SettingsPageFormActions } from '../components/settings-page-context'
import { SettingsSection } from '../components/settings-section'
import { useResetForm } from '../hooks/use-reset-form'
import { safeNumberFieldProps } from '../utils/numeric-field'
import type { HealthSettings } from './defaults'
import { useSavePolicy } from './use-save-policy'

const numericString = z.string().refine((value) => {
  const trimmed = value.trim()
  if (!trimmed) return true
  return !Number.isNaN(Number(trimmed)) && Number(trimmed) >= 0
}, 'Enter a non-negative number or leave empty')

const channelTestModes = [
  'scheduled_all',
  'auto_ban_only',
  'passive_recovery',
] as const
type ChannelTestMode = (typeof channelTestModes)[number]
const MAX_CHANNEL_TEST_CONCURRENCY = 32
// 与后端 operation_setting 的下限一致
const MIN_FAST_PROBE_SECONDS = 5
// 外部渠道的推理探测并入定时测试，间隔可配到 0.5 分钟（30 秒）
const MIN_AUTO_TEST_MINUTES = 0.5
// 升级窗口下限，与后端 MinExternalChannelEscalateWindowSeconds 一致
const MIN_ESCALATE_WINDOW_SECONDS = 60

const positiveInt = (t: (key: string) => string) =>
  z.coerce
    .number()
    .int(t('Enter a positive integer'))
    .min(1, t('Enter a positive integer'))

const createChannelHealthSchema = (
  t: (key: string, options?: Record<string, unknown>) => string
) =>
  z
    .object({
      ChannelDisableThreshold: numericString,
      AutomaticDisableChannelEnabled: z.boolean(),
      AutomaticEnableChannelEnabled: z.boolean(),
      AutomaticDisableKeywords: z.string(),
      AutomaticDisableStatusCodes: z.string(),
      monitor_setting: z.object({
        auto_test_channel_enabled: z.boolean(),
        auto_test_channel_minutes: z.coerce.number().min(
          MIN_AUTO_TEST_MINUTES,
          t('Interval must be at least {{seconds}} seconds', {
            seconds: MIN_AUTO_TEST_MINUTES * 60,
          })
        ),
        channel_test_concurrency: z.coerce
          .number()
          .int(t('Enter a positive integer'))
          .min(1, t('Channel test concurrency must be between 1 and 32'))
          .max(
            MAX_CHANNEL_TEST_CONCURRENCY,
            t('Channel test concurrency must be between 1 and 32')
          ),
        channel_test_mode: z.enum(channelTestModes),
        external_channel_fast_probe_enabled: z.boolean(),
        external_channel_fast_probe_seconds: z.coerce
          .number()
          .int(t('Enter a positive integer'))
          .min(
            MIN_FAST_PROBE_SECONDS,
            t('Interval must be at least {{seconds}} seconds', {
              seconds: MIN_FAST_PROBE_SECONDS,
            })
          ),
        external_channel_fast_probe_fail_threshold: positiveInt(t),
        external_channel_fast_probe_recover_threshold: positiveInt(t),
        external_channel_inference_fail_threshold: positiveInt(t),
        external_channel_inference_recover_threshold: positiveInt(t),
        external_channel_model_health_enabled: z.boolean(),
        external_channel_model_fail_threshold: positiveInt(t),
        external_channel_model_reprobes_per_round: z.coerce
          .number()
          .int(t('Enter a non-negative integer'))
          .min(0, t('Enter a non-negative integer')),
        external_channel_escalate_failed_models: positiveInt(t),
        external_channel_escalate_window_seconds: z.coerce
          .number()
          .int(t('Enter a positive integer'))
          .min(
            MIN_ESCALATE_WINDOW_SECONDS,
            t('Interval must be at least {{seconds}} seconds', {
              seconds: MIN_ESCALATE_WINDOW_SECONDS,
            })
          ),
      }),
    })
    .superRefine((values, ctx) => {
      const disableParsed = parseHttpStatusCodeRules(
        values.AutomaticDisableStatusCodes
      )
      if (!disableParsed.ok) {
        ctx.addIssue({
          code: 'custom',
          path: ['AutomaticDisableStatusCodes'],
          message: t('Invalid status code rules: {{tokens}}', {
            tokens: disableParsed.invalidTokens.join(', '),
          }),
        })
      }
    })

type ChannelHealthSchema = ReturnType<typeof createChannelHealthSchema>
type ChannelHealthFormValues = z.output<ChannelHealthSchema>
type ChannelHealthFormInput = z.input<ChannelHealthSchema>

type ChannelHealthSectionProps = {
  defaultValues: HealthSettings
}

function normalizeLineEndings(value: string) {
  return value.replaceAll('\r\n', '\n')
}

type NormalizedChannelHealthValues = {
  ChannelDisableThreshold: string
  AutomaticDisableChannelEnabled: boolean
  AutomaticEnableChannelEnabled: boolean
  AutomaticDisableKeywords: string
  AutomaticDisableStatusCodes: string
  'monitor_setting.auto_test_channel_enabled': boolean
  'monitor_setting.auto_test_channel_minutes': number
  'monitor_setting.channel_test_concurrency': number
  'monitor_setting.channel_test_mode': ChannelTestMode
  'monitor_setting.external_channel_fast_probe_enabled': boolean
  'monitor_setting.external_channel_fast_probe_seconds': number
  'monitor_setting.external_channel_fast_probe_fail_threshold': number
  'monitor_setting.external_channel_fast_probe_recover_threshold': number
  'monitor_setting.external_channel_inference_fail_threshold': number
  'monitor_setting.external_channel_inference_recover_threshold': number
  'monitor_setting.external_channel_model_health_enabled': boolean
  'monitor_setting.external_channel_model_fail_threshold': number
  'monitor_setting.external_channel_model_reprobes_per_round': number
  'monitor_setting.external_channel_escalate_failed_models': number
  'monitor_setting.external_channel_escalate_window_seconds': number
}

/** 外部渠道健康态的 monitor_setting 子键：表单嵌套字段名与 option key 后缀相同 */
const externalProbeFields = [
  'external_channel_fast_probe_enabled',
  'external_channel_fast_probe_seconds',
  'external_channel_fast_probe_fail_threshold',
  'external_channel_fast_probe_recover_threshold',
  'external_channel_inference_fail_threshold',
  'external_channel_inference_recover_threshold',
  'external_channel_model_health_enabled',
  'external_channel_model_fail_threshold',
  'external_channel_model_reprobes_per_round',
  'external_channel_escalate_failed_models',
  'external_channel_escalate_window_seconds',
] as const
type ExternalProbeField = (typeof externalProbeFields)[number]
type ExternalProbeValues = {
  [K in ExternalProbeField]: K extends `${string}_enabled` ? boolean : number
}

function pickExternalProbeDefaults(
  defaults: ChannelHealthSectionProps['defaultValues']
): ExternalProbeValues {
  return Object.fromEntries(
    externalProbeFields.map((field) => [
      field,
      defaults[`monitor_setting.${field}`],
    ])
  ) as ExternalProbeValues
}

function flattenExternalProbeValues(
  values: ExternalProbeValues
): Pick<
  NormalizedChannelHealthValues,
  `monitor_setting.${ExternalProbeField}`
> {
  return Object.fromEntries(
    externalProbeFields.map((field) => [
      `monitor_setting.${field}`,
      values[field],
    ])
  ) as Pick<
    NormalizedChannelHealthValues,
    `monitor_setting.${ExternalProbeField}`
  >
}

function normalizeChannelTestMode(value?: string): ChannelTestMode {
  if (value === 'auto_ban_only' || value === 'passive_recovery') {
    return value
  }
  return 'scheduled_all'
}

const buildFormDefaults = (
  defaults: ChannelHealthSectionProps['defaultValues']
): ChannelHealthFormInput => ({
  ChannelDisableThreshold: defaults.ChannelDisableThreshold ?? '',
  AutomaticDisableChannelEnabled: defaults.AutomaticDisableChannelEnabled,
  AutomaticEnableChannelEnabled: defaults.AutomaticEnableChannelEnabled,
  AutomaticDisableKeywords: normalizeLineEndings(
    defaults.AutomaticDisableKeywords ?? ''
  ),
  AutomaticDisableStatusCodes: defaults.AutomaticDisableStatusCodes ?? '',
  monitor_setting: {
    auto_test_channel_enabled:
      defaults['monitor_setting.auto_test_channel_enabled'],
    auto_test_channel_minutes:
      defaults['monitor_setting.auto_test_channel_minutes'],
    channel_test_concurrency:
      defaults['monitor_setting.channel_test_concurrency'],
    channel_test_mode: normalizeChannelTestMode(
      defaults['monitor_setting.channel_test_mode']
    ),
    ...pickExternalProbeDefaults(defaults),
  },
})

const normalizeDefaults = (
  defaults: ChannelHealthSectionProps['defaultValues']
): NormalizedChannelHealthValues => ({
  ChannelDisableThreshold: (defaults.ChannelDisableThreshold ?? '').trim(),
  AutomaticDisableChannelEnabled: defaults.AutomaticDisableChannelEnabled,
  AutomaticEnableChannelEnabled: defaults.AutomaticEnableChannelEnabled,
  AutomaticDisableKeywords: normalizeLineEndings(
    defaults.AutomaticDisableKeywords ?? ''
  ),
  AutomaticDisableStatusCodes: parseHttpStatusCodeRules(
    defaults.AutomaticDisableStatusCodes ?? ''
  ).normalized,
  'monitor_setting.auto_test_channel_enabled':
    defaults['monitor_setting.auto_test_channel_enabled'],
  'monitor_setting.auto_test_channel_minutes':
    defaults['monitor_setting.auto_test_channel_minutes'],
  'monitor_setting.channel_test_concurrency':
    defaults['monitor_setting.channel_test_concurrency'],
  'monitor_setting.channel_test_mode': normalizeChannelTestMode(
    defaults['monitor_setting.channel_test_mode']
  ),
  ...flattenExternalProbeValues(pickExternalProbeDefaults(defaults)),
})

const normalizeFormValues = (
  values: ChannelHealthFormValues
): NormalizedChannelHealthValues => ({
  ChannelDisableThreshold: values.ChannelDisableThreshold.trim(),
  AutomaticDisableChannelEnabled: values.AutomaticDisableChannelEnabled,
  AutomaticEnableChannelEnabled: values.AutomaticEnableChannelEnabled,
  AutomaticDisableKeywords: normalizeLineEndings(
    values.AutomaticDisableKeywords
  ),
  AutomaticDisableStatusCodes: parseHttpStatusCodeRules(
    values.AutomaticDisableStatusCodes
  ).normalized,
  'monitor_setting.auto_test_channel_enabled':
    values.monitor_setting.auto_test_channel_enabled,
  'monitor_setting.auto_test_channel_minutes':
    values.monitor_setting.auto_test_channel_minutes,
  'monitor_setting.channel_test_concurrency':
    values.monitor_setting.channel_test_concurrency,
  'monitor_setting.channel_test_mode': values.monitor_setting.channel_test_mode,
  ...flattenExternalProbeValues(values.monitor_setting),
})

export function ChannelHealthSection({
  defaultValues,
}: ChannelHealthSectionProps) {
  const { t } = useTranslation()
  const updateOption = useSavePolicy()
  const channelHealthSchema = createChannelHealthSchema(t)
  const baselineRef = useRef<NormalizedChannelHealthValues>(
    normalizeDefaults(defaultValues)
  )

  const formDefaults = useMemo(
    () => buildFormDefaults(defaultValues),
    [defaultValues]
  )

  const form = useForm<
    ChannelHealthFormInput,
    unknown,
    ChannelHealthFormValues
  >({
    resolver: zodResolver(channelHealthSchema),
    defaultValues: formDefaults,
  })

  useResetForm(form, formDefaults)
  useEffect(() => {
    baselineRef.current = normalizeDefaults(defaultValues)
  }, [defaultValues])

  const autoDisableStatusCodes = form.watch('AutomaticDisableStatusCodes')
  const channelTestMode = form.watch('monitor_setting.channel_test_mode')
  let channelTestModeDescription: string
  switch (channelTestMode) {
    case 'auto_ban_only':
      channelTestModeDescription = t(
        'Periodically checks only channels with auto-disable enabled, excluding manually disabled channels.'
      )
      break
    case 'passive_recovery':
      channelTestModeDescription = t(
        'Does not check healthy channels. It only rechecks auto-disabled channels and restores them after they recover.'
      )
      break
    default:
      channelTestModeDescription = t(
        'Periodically checks all channels except manually disabled ones to detect failures and recover channels automatically.'
      )
  }
  const autoDisableParsed = useMemo(
    () => parseHttpStatusCodeRules(autoDisableStatusCodes),
    [autoDisableStatusCodes]
  )

  const onSubmit = async (values: ChannelHealthFormValues) => {
    const normalized = normalizeFormValues(values)
    const updates = (
      Object.keys(normalized) as Array<keyof NormalizedChannelHealthValues>
    ).filter((key) => normalized[key] !== baselineRef.current[key])

    if (updates.length === 0) {
      toast.info(t('No changes to save'))
      return
    }

    try {
      await updateOption.mutateAsync(
        Object.fromEntries(updates.map((key) => [key, String(normalized[key])]))
      )
      baselineRef.current = normalized
    } catch (error) {
      handleServerError(error)
    }
  }

  return (
    <SettingsSection title={t('Channel health')}>
      <div className='text-muted-foreground space-y-1 text-sm'>
        <p>{t('Source: global settings. Changes take effect after saving.')}</p>
        <p>
          {form.watch('AutomaticDisableChannelEnabled')
            ? t(
                'Channels must also enable Auto Ban before automatic disabling can take effect.'
              )
            : t(
                'With these settings, automatic disabling is off for all channels.'
              )}
        </p>
        {form.watch('AutomaticEnableChannelEnabled') &&
          !form.watch('monitor_setting.auto_test_channel_enabled') && (
            <p>
              {t(
                'Scheduled recovery is off. Bulk channel tests can still re-enable automatically disabled channels.'
              )}
            </p>
          )}
      </div>
      <Form {...form}>
        <SettingsForm onSubmit={form.handleSubmit(onSubmit)}>
          <SettingsPageFormActions
            onSave={form.handleSubmit(onSubmit)}
            isSaving={form.formState.isSubmitting}
          />

          <div className='flex min-w-0 flex-col gap-4'>
            <h4 className='text-sm font-medium'>
              {t('Channel health checks')}
            </h4>
            <SettingsFormGrid>
              <SettingsControlGroup>
                <FormField
                  control={form.control}
                  name='monitor_setting.auto_test_channel_enabled'
                  render={({ field }) => (
                    <SettingsSwitchItem>
                      <SettingsSwitchContent>
                        <FormLabel>{t('Scheduled channel tests')}</FormLabel>
                        <FormDescription>
                          {t(
                            'Run background checks using the selected test mode'
                          )}
                        </FormDescription>
                      </SettingsSwitchContent>
                      <FormControl>
                        <Switch
                          checked={field.value}
                          onCheckedChange={field.onChange}
                        />
                      </FormControl>
                    </SettingsSwitchItem>
                  )}
                />

                <SettingsControlChildren
                  role='group'
                  aria-label={t('Scheduled test options')}
                  className='grid gap-x-5 gap-y-4 lg:grid-cols-2'
                >
                  <FormField
                    control={form.control}
                    name='monitor_setting.channel_test_mode'
                    render={({ field }) => (
                      <FormItem>
                        <FormLabel>{t('Channel test mode')}</FormLabel>
                        <Select
                          items={[
                            {
                              value: 'scheduled_all',
                              label: t('Actively check all channels'),
                            },
                            {
                              value: 'auto_ban_only',
                              label: t(
                                'Actively check auto-disable-enabled channels'
                              ),
                            },
                            {
                              value: 'passive_recovery',
                              label: t('Check channels awaiting recovery only'),
                            },
                          ]}
                          value={field.value}
                          onValueChange={field.onChange}
                        >
                          <FormControl>
                            <SelectTrigger className='w-full'>
                              <SelectValue />
                            </SelectTrigger>
                          </FormControl>
                          <SelectContent alignItemWithTrigger={false}>
                            <SelectGroup>
                              <SelectItem value='scheduled_all'>
                                {t('Actively check all channels')}
                              </SelectItem>
                              <SelectItem value='auto_ban_only'>
                                {t(
                                  'Actively check auto-disable-enabled channels'
                                )}
                              </SelectItem>
                              <SelectItem value='passive_recovery'>
                                {t('Check channels awaiting recovery only')}
                              </SelectItem>
                            </SelectGroup>
                          </SelectContent>
                        </Select>
                        <FormDescription>
                          {channelTestModeDescription}
                        </FormDescription>
                        <FormMessage />
                      </FormItem>
                    )}
                  />

                  <FormField
                    control={form.control}
                    name='monitor_setting.auto_test_channel_minutes'
                    render={({ field }) => (
                      <FormItem>
                        <FormLabel>{t('Test interval (minutes)')}</FormLabel>
                        <FormControl>
                          <Input
                            type='number'
                            min={MIN_AUTO_TEST_MINUTES}
                            step={MIN_AUTO_TEST_MINUTES}
                            {...safeNumberFieldProps(field)}
                          />
                        </FormControl>
                        <FormDescription>
                          {channelTestMode === 'passive_recovery'
                            ? t(
                                'How frequently the system checks auto-disabled channels for recovery'
                              )
                            : t('Time between scheduled channel checks')}
                        </FormDescription>
                        <FormMessage />
                      </FormItem>
                    )}
                  />
                </SettingsControlChildren>
              </SettingsControlGroup>

              <FormField
                control={form.control}
                name='monitor_setting.channel_test_concurrency'
                render={({ field }) => (
                  <FormItem>
                    <FormLabel>{t('Channel test concurrency')}</FormLabel>
                    <FormControl>
                      <Input
                        type='number'
                        min={1}
                        max={MAX_CHANNEL_TEST_CONCURRENCY}
                        step={1}
                        {...safeNumberFieldProps(field)}
                      />
                    </FormControl>
                    <FormDescription>
                      {t(
                        'Maximum number of channels tested at the same time (1-32)'
                      )}
                    </FormDescription>
                    <FormMessage />
                  </FormItem>
                )}
              />

              <FormField
                control={form.control}
                name='AutomaticEnableChannelEnabled'
                render={({ field }) => (
                  <SettingsSwitchItem>
                    <SettingsSwitchContent>
                      <FormLabel>{t('Re-enable on success')}</FormLabel>
                      <FormDescription>
                        {t(
                          'Successful scheduled or bulk checks can restore automatically disabled channels. Manually disabled channels stay disabled.'
                        )}
                      </FormDescription>
                    </SettingsSwitchContent>
                    <FormControl>
                      <Switch
                        checked={field.value}
                        onCheckedChange={field.onChange}
                      />
                    </FormControl>
                  </SettingsSwitchItem>
                )}
              />
            </SettingsFormGrid>
          </div>

          <Separator />

          <div className='flex min-w-0 flex-col gap-4'>
            <h4 className='text-sm font-medium'>
              {t('External channel probes')}
            </h4>
            <div className='text-muted-foreground space-y-1 text-sm'>
              <p>
                {t(
                  'External channels are judged only by this health state: failures pause dispatch without changing the channel status, and dispatch resumes automatically after recovery. Auto-disable rules do not apply to single-key external channels.'
                )}
              </p>
              <p>
                {form.watch('monitor_setting.auto_test_channel_enabled')
                  ? t(
                      'Scheduled channel tests check external channels in every test mode.'
                    )
                  : t(
                      'Scheduled channel tests are off, so external channels are judged by live traffic only.'
                    )}
              </p>
            </div>
            <SettingsFormGrid>
              <SettingsControlGroup>
                <FormField
                  control={form.control}
                  name='monitor_setting.external_channel_fast_probe_enabled'
                  render={({ field }) => (
                    <SettingsSwitchItem>
                      <SettingsSwitchContent>
                        <FormLabel>{t('API probes')}</FormLabel>
                        <FormDescription>
                          {t(
                            'Send a lightweight GET to the probe path. Network errors, 5xx and 403 count as failures and 401 fails at once; 404, 429 and other 4xx are ignored. A failed API probe does not pause dispatch by itself: it triggers one inference check with the test model, which pauses the channel only if it also fails.'
                          )}
                        </FormDescription>
                      </SettingsSwitchContent>
                      <FormControl>
                        <Switch
                          checked={field.value}
                          onCheckedChange={field.onChange}
                        />
                      </FormControl>
                    </SettingsSwitchItem>
                  )}
                />
                <SettingsControlChildren
                  role='group'
                  aria-label={t('API probe options')}
                  className='grid gap-x-5 gap-y-4 lg:grid-cols-3'
                >
                  <FormField
                    control={form.control}
                    name='monitor_setting.external_channel_fast_probe_seconds'
                    render={({ field }) => (
                      <FormItem>
                        <FormLabel>
                          {t('API probe interval (seconds)')}
                        </FormLabel>
                        <FormControl>
                          <Input
                            type='number'
                            min={MIN_FAST_PROBE_SECONDS}
                            step={1}
                            {...safeNumberFieldProps(field)}
                          />
                        </FormControl>
                        <FormMessage />
                      </FormItem>
                    )}
                  />
                  <FormField
                    control={form.control}
                    name='monitor_setting.external_channel_fast_probe_fail_threshold'
                    render={({ field }) => (
                      <FormItem>
                        <FormLabel>
                          {t('API failures before an inference check')}
                        </FormLabel>
                        <FormControl>
                          <Input
                            type='number'
                            min={1}
                            step={1}
                            {...safeNumberFieldProps(field)}
                          />
                        </FormControl>
                        <FormMessage />
                      </FormItem>
                    )}
                  />
                  <FormField
                    control={form.control}
                    name='monitor_setting.external_channel_fast_probe_recover_threshold'
                    render={({ field }) => (
                      <FormItem>
                        <FormLabel>
                          {t('API successes before resuming')}
                        </FormLabel>
                        <FormControl>
                          <Input
                            type='number'
                            min={1}
                            step={1}
                            {...safeNumberFieldProps(field)}
                          />
                        </FormControl>
                        <FormMessage />
                      </FormItem>
                    )}
                  />
                </SettingsControlChildren>
              </SettingsControlGroup>

              <SettingsControlGroup>
                <div className='flex min-w-0 flex-col gap-1'>
                  <p className='text-sm font-medium'>{t('Inference health')}</p>
                  <p className='text-muted-foreground text-sm'>
                    {t(
                      'Scheduled channel tests send a real request with the channel test model, and live traffic counts too. Channel-wide evidence (connection failures, 401, balance failures, broken channel settings) counts here; 401 and balance failures pause the channel at once. 429, other 4xx and gateway-side errors are ignored. One successful request resumes dispatch.'
                    )}
                  </p>
                </div>
                <SettingsControlChildren
                  role='group'
                  aria-label={t('Inference health options')}
                  className='grid gap-x-5 gap-y-4 lg:grid-cols-2'
                >
                  <FormField
                    control={form.control}
                    name='monitor_setting.external_channel_inference_fail_threshold'
                    render={({ field }) => (
                      <FormItem>
                        <FormLabel>
                          {t('Inference failures before pausing')}
                        </FormLabel>
                        <FormControl>
                          <Input
                            type='number'
                            min={1}
                            step={1}
                            {...safeNumberFieldProps(field)}
                          />
                        </FormControl>
                        <FormMessage />
                      </FormItem>
                    )}
                  />
                  <FormField
                    control={form.control}
                    name='monitor_setting.external_channel_inference_recover_threshold'
                    render={({ field }) => (
                      <FormItem>
                        <FormLabel>
                          {t('Inference successes before resuming')}
                        </FormLabel>
                        <FormControl>
                          <Input
                            type='number'
                            min={1}
                            step={1}
                            {...safeNumberFieldProps(field)}
                          />
                        </FormControl>
                        <FormMessage />
                      </FormItem>
                    )}
                  />
                </SettingsControlChildren>
              </SettingsControlGroup>

              <SettingsControlGroup>
                <FormField
                  control={form.control}
                  name='monitor_setting.external_channel_model_health_enabled'
                  render={({ field }) => (
                    <SettingsSwitchItem>
                      <SettingsSwitchContent>
                        <FormLabel>{t('Per-model pausing')}</FormLabel>
                        <FormDescription>
                          {t(
                            'Server errors (5xx, timeouts) only pause the failing model on that channel; other models keep dispatching. Paused models are reprobed during scheduled tests and recover after one success. When several models fail within the window, the whole channel pauses. Turn off to count every failure against the whole channel.'
                          )}
                        </FormDescription>
                      </SettingsSwitchContent>
                      <FormControl>
                        <Switch
                          checked={field.value}
                          onCheckedChange={field.onChange}
                        />
                      </FormControl>
                    </SettingsSwitchItem>
                  )}
                />
                <SettingsControlChildren
                  role='group'
                  aria-label={t('Per-model pausing options')}
                  className='grid gap-x-5 gap-y-4 lg:grid-cols-2'
                >
                  {(
                    [
                      [
                        'monitor_setting.external_channel_model_fail_threshold',
                        t('Model failures before pausing'),
                        1,
                      ],
                      [
                        'monitor_setting.external_channel_model_reprobes_per_round',
                        t('Model reprobes per channel per round'),
                        0,
                      ],
                      [
                        'monitor_setting.external_channel_escalate_failed_models',
                        t('Failed models before pausing the channel'),
                        1,
                      ],
                      [
                        'monitor_setting.external_channel_escalate_window_seconds',
                        t('Escalation window (seconds)'),
                        MIN_ESCALATE_WINDOW_SECONDS,
                      ],
                    ] as const
                  ).map(([name, label, min]) => (
                    <FormField
                      key={name}
                      control={form.control}
                      name={name}
                      render={({ field }) => (
                        <FormItem>
                          <FormLabel>{label}</FormLabel>
                          <FormControl>
                            <Input
                              type='number'
                              min={min}
                              step={1}
                              {...safeNumberFieldProps(field)}
                            />
                          </FormControl>
                          <FormMessage />
                        </FormItem>
                      )}
                    />
                  ))}
                </SettingsControlChildren>
              </SettingsControlGroup>
            </SettingsFormGrid>
          </div>

          <Separator />

          <div className='flex min-w-0 flex-col gap-4'>
            <h4 className='text-sm font-medium'>{t('Auto-disable rules')}</h4>
            <SettingsFormGrid>
              <FormField
                control={form.control}
                name='AutomaticDisableChannelEnabled'
                render={({ field }) => (
                  <SettingsSwitchItem>
                    <SettingsSwitchContent>
                      <FormLabel>{t('Disable on failure')}</FormLabel>
                      <FormDescription>
                        {t(
                          'Apply disable rules to upstream request errors and scheduled or bulk health checks'
                        )}
                      </FormDescription>
                    </SettingsSwitchContent>
                    <FormControl>
                      <Switch
                        checked={field.value}
                        onCheckedChange={field.onChange}
                      />
                    </FormControl>
                  </SettingsSwitchItem>
                )}
              />

              <FormField
                control={form.control}
                name='ChannelDisableThreshold'
                render={({ field }) => (
                  <FormItem>
                    <FormLabel>
                      {t('Health check timeout threshold (seconds)')}
                    </FormLabel>
                    <FormControl>
                      <Input
                        type='number'
                        min={0}
                        step={1}
                        value={field.value}
                        onChange={(event) => field.onChange(event.target.value)}
                      />
                    </FormControl>
                    <FormDescription>
                      {t(
                        'Scheduled or bulk health checks can disable a channel when this duration is exceeded, if both global and channel auto-disable are enabled.'
                      )}
                    </FormDescription>
                    <FormMessage />
                  </FormItem>
                )}
              />

              <FormField
                control={form.control}
                name='AutomaticDisableStatusCodes'
                render={({ field }) => (
                  <FormItem>
                    <FormLabel>{t('Auto-disable status codes')}</FormLabel>
                    <FormControl>
                      <Input
                        placeholder={t('e.g. 401, 403, 429, 500-599')}
                        value={field.value}
                        onChange={(event) => field.onChange(event.target.value)}
                      />
                    </FormControl>
                    <FormDescription>
                      {t(
                        'Accepts comma-separated status codes and inclusive ranges.'
                      )}{' '}
                      {autoDisableParsed.ok &&
                        autoDisableParsed.normalized &&
                        autoDisableParsed.normalized !== field.value.trim() && (
                          <span className='text-muted-foreground'>
                            {t('Normalized:')} {autoDisableParsed.normalized}
                          </span>
                        )}
                    </FormDescription>
                    <FormMessage />
                  </FormItem>
                )}
              />

              <FormField
                control={form.control}
                name='AutomaticDisableKeywords'
                render={({ field }) => (
                  <FormItem>
                    <FormLabel>{t('Failure keywords')}</FormLabel>
                    <FormControl>
                      <Textarea
                        rows={6}
                        placeholder={t('one keyword per line')}
                        {...field}
                        onChange={(event) => field.onChange(event.target.value)}
                      />
                    </FormControl>
                    <FormDescription>
                      {t(
                        'If an upstream error contains any of these keywords (case insensitive), the channel will be disabled automatically.'
                      )}
                    </FormDescription>
                    <FormMessage />
                  </FormItem>
                )}
              />
            </SettingsFormGrid>
          </div>
        </SettingsForm>
      </Form>
    </SettingsSection>
  )
}
