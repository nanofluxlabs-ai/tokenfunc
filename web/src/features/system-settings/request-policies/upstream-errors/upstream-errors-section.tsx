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
// TokenFunc 二开：请求策略页「上游错误」分区
import { useQuery } from '@tanstack/react-query'
import { useEffect, useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { Accordion } from '@/components/ui/accordion'
import { Checkbox } from '@/components/ui/checkbox'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { RadioGroup, RadioGroupItem } from '@/components/ui/radio-group'
import {
  completeUpstreamErrorActions,
  UPSTREAM_ERROR_CATEGORIES,
  UPSTREAM_ERROR_MODES,
  type UpstreamErrorMode,
  validateUpstreamErrorAction,
} from '@/lib/upstream-error-policy'

import { SettingsAccordion } from '../../components/settings-accordion'
import { SettingsCard } from '../../components/settings-card'
import { SettingsSwitchField } from '../../components/settings-form-layout'
import { SettingsPageFormActions } from '../../components/settings-page-context'
import { getPolicyConfig, type PolicyConfig } from '../api'
import { useSavePolicy } from '../use-save-policy'
import { UpstreamErrorActionsTable } from './actions-table'
import {
  sameUpstreamErrorOptionValue,
  type UpstreamErrorFormValues,
  upstreamErrorFormValues,
  upstreamErrorOptions,
} from './form'
import {
  upstreamErrorCategoryLabel,
  upstreamErrorModeDescription,
  upstreamErrorModeLabel,
} from './labels'
import { UpstreamErrorRulesEditor } from './rules-editor'
import { UpstreamErrorRulesTable } from './rules-table'

export function UpstreamErrorsSection() {
  const { t } = useTranslation()
  const query = useQuery({
    queryKey: ['request-policy'],
    queryFn: getPolicyConfig,
    staleTime: Infinity,
  })
  if (query.isPending) return <LoadingState />
  if (query.isError) {
    return (
      <ErrorState
        title={t('Failed to load settings')}
        onRetry={() => void query.refetch()}
      />
    )
  }
  return <UpstreamErrorsEditor config={query.data} />
}

function UpstreamErrorsEditor(props: { config: PolicyConfig }) {
  const { t } = useTranslation()
  const mutation = useSavePolicy()
  const defaults = useMemo(
    () => upstreamErrorFormValues(props.config.options),
    [props.config.options]
  )
  const [values, setValues] = useState<UpstreamErrorFormValues>(defaults)
  useEffect(() => setValues(defaults), [defaults])
  const set = <K extends keyof UpstreamErrorFormValues>(
    key: K,
    value: UpstreamErrorFormValues[K]
  ) => setValues((current) => ({ ...current, [key]: value }))

  const actionError = UPSTREAM_ERROR_CATEGORIES.map((category) =>
    validateUpstreamErrorAction(
      completeUpstreamErrorActions(values.actions)[category]
    )
  ).find(Boolean)
  const numberError = [
    values.cooldownThreshold,
    values.cooldownWindowSeconds,
    values.cooldownMinutes,
  ].some((value) => !Number.isInteger(value) || value < 1)

  const save = async () => {
    if (actionError || numberError) {
      toast.error(t('Correct the invalid settings before saving.'))
      return
    }
    const next = upstreamErrorOptions(values)
    const delta = Object.fromEntries(
      Object.entries(next).filter(
        ([key, value]) =>
          !sameUpstreamErrorOptionValue(key, value, props.config.options[key])
      )
    )
    if (Object.keys(delta).length === 0) {
      toast.info(t('No changes to save'))
      return
    }
    try {
      await mutation.mutateAsync(delta)
    } catch {
      // 错误提示由 useSavePolicy 统一处理
    }
  }

  return (
    <div className='min-w-0 space-y-5'>
      <SettingsPageFormActions
        onSave={() => void save()}
        isSaving={mutation.isPending}
      />
      <div className='min-w-0 space-y-4'>
        <SettingsCard
          title={t('Upstream error policy')}
          description={t(
            'Decide how upstream errors are retried and what clients see. The original upstream message always stays in the error log.'
          )}
          className='shadow-none'
        >
          <RadioGroup
            aria-label={t('Upstream error policy mode')}
            value={values.mode}
            onValueChange={(value) => set('mode', value as UpstreamErrorMode)}
            className='gap-2 sm:grid-cols-3'
          >
            {UPSTREAM_ERROR_MODES.map((mode) => (
              <div key={mode} className='rounded-lg border'>
                <Label
                  htmlFor={`upstream-error-mode-${mode}`}
                  className='hover:bg-muted/30 flex h-full cursor-pointer items-start gap-3 rounded-lg px-4 py-3 font-normal'
                >
                  <RadioGroupItem
                    id={`upstream-error-mode-${mode}`}
                    value={mode}
                    aria-describedby={`upstream-error-mode-${mode}-description`}
                  />
                  <span className='flex min-w-0 flex-col gap-1'>
                    <span>{upstreamErrorModeLabel(t, mode)}</span>
                    <span
                      id={`upstream-error-mode-${mode}-description`}
                      className='text-muted-foreground text-xs'
                    >
                      {upstreamErrorModeDescription(t, mode)}
                    </span>
                  </span>
                </Label>
              </div>
            ))}
          </RadioGroup>
        </SettingsCard>

        <SettingsCard
          title={t('Actions by category')}
          description={t(
            'Channels can override single categories in their own settings.'
          )}
          className='shadow-none'
        >
          <UpstreamErrorActionsTable
            value={values.actions}
            onChange={(actions) => set('actions', actions)}
          />
        </SettingsCard>

        <SettingsCard
          title={t('Strict sessions')}
          description={t(
            'Sessions bound to one channel normally never switch. For these categories they switch channel and rebind on success.'
          )}
          className='shadow-none'
        >
          <div
            role='group'
            aria-label={t('Categories allowed to break a strict session')}
            className='flex flex-wrap gap-x-6 gap-y-3'
          >
            {UPSTREAM_ERROR_CATEGORIES.map((category) => {
              const id = `upstream-error-strict-${category}`
              return (
                <div key={category} className='flex items-center gap-2'>
                  <Checkbox
                    id={id}
                    checked={values.strictOverrideCategories.includes(category)}
                    onCheckedChange={(checked) =>
                      set(
                        'strictOverrideCategories',
                        checked
                          ? [...values.strictOverrideCategories, category]
                          : values.strictOverrideCategories.filter(
                              (item) => item !== category
                            )
                      )
                    }
                  />
                  <Label htmlFor={id} className='font-normal'>
                    {upstreamErrorCategoryLabel(t, category)}
                  </Label>
                </div>
              )
            })}
          </div>
        </SettingsCard>

        <SettingsCard
          title={t('Channel cooldown')}
          description={t(
            'A channel with repeated provider faults stops receiving traffic for a while and returns automatically. If every candidate is cooling down, traffic still goes through.'
          )}
          className='shadow-none'
        >
          <SettingsSwitchField
            controlId='upstream-error-cooldown-enabled'
            checked={values.cooldownEnabled}
            onCheckedChange={(checked) => set('cooldownEnabled', checked)}
            label={t('Enable channel cooldown')}
          />
          <div className='mt-4 grid gap-4 sm:grid-cols-3'>
            {(
              [
                ['cooldownThreshold', t('Provider faults before cooldown')],
                ['cooldownWindowSeconds', t('Counting window (seconds)')],
                ['cooldownMinutes', t('Cooldown duration (minutes)')],
              ] as const
            ).map(([key, label]) => (
              <div key={key} className='grid gap-1.5'>
                <Label htmlFor={`upstream-error-${key}`}>{label}</Label>
                <Input
                  id={`upstream-error-${key}`}
                  type='number'
                  min={1}
                  step={1}
                  aria-invalid={
                    !Number.isInteger(values[key]) || values[key] < 1
                      ? true
                      : undefined
                  }
                  disabled={!values.cooldownEnabled}
                  value={values[key]}
                  onChange={(event) => set(key, Number(event.target.value))}
                />
              </div>
            ))}
          </div>
        </SettingsCard>

        <SettingsCard
          title={t('Custom rules')}
          description={t(
            'Custom rules are checked before the built-in rules; the first match wins.'
          )}
          className='shadow-none'
        >
          <UpstreamErrorRulesEditor
            rules={values.rules}
            onChange={(rules) => set('rules', rules)}
            ariaLabel={t('Custom upstream error rules')}
            emptyDescription={t('The built-in rules cover common providers.')}
            showChannelTypes
          />
        </SettingsCard>

        <SettingsCard
          title={t('Built-in rules')}
          description={t(
            'Maintained in code and updated with releases. Account keywords also include the automatic disable keywords.'
          )}
          className='shadow-none'
        >
          <SettingsSwitchField
            controlId='upstream-error-builtin-enabled'
            checked={values.builtinRulesEnabled}
            onCheckedChange={(checked) => set('builtinRulesEnabled', checked)}
            label={t('Use built-in rules')}
          />
          <Accordion className='mt-4'>
            <SettingsAccordion
              value='upstream-error-builtin-rules'
              title={t('View built-in rules')}
            >
              <UpstreamErrorRulesTable
                rules={props.config.upstream_error_builtin_rules ?? []}
                ariaLabel={t('Built-in upstream error rules')}
                readOnly
              />
            </SettingsAccordion>
          </Accordion>
        </SettingsCard>
      </div>
    </div>
  )
}
