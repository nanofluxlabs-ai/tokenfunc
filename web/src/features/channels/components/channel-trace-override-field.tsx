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
// TokenFunc 二开：渠道级调用追踪覆盖（上游请求 ID 头名、骨架档位）。留空 / 继承时不写入，沿用全局设置。
import { useTranslation } from 'react-i18next'

import { TagInput } from '@/components/tag-input'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Label } from '@/components/ui/label'
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'
import {
  invalidHeaderNames,
  parseTraceOverride,
  serializeTraceOverride,
  type SkeletonMode,
} from '@/lib/trace-setting'

type ChannelTraceOverrideFieldProps = {
  value: string
  onChange: (value: string) => void
  disabled?: boolean
}

export function ChannelTraceOverrideField(
  props: ChannelTraceOverrideFieldProps
) {
  const { t } = useTranslation()
  const override = parseTraceOverride(props.value)
  if (override === null) {
    return (
      <Alert variant='destructive'>
        <AlertDescription className='flex flex-wrap items-center justify-between gap-2'>
          <span>{t('The trace override is not valid JSON')}</span>
          <Button
            type='button'
            size='sm'
            variant='outline'
            disabled={props.disabled}
            onClick={() => props.onChange('')}
          >
            {t('Reset to inherit')}
          </Button>
        </AlertDescription>
      </Alert>
    )
  }
  const headers = override.upstream_request_id_headers ?? []
  const invalid = invalidHeaderNames(headers.join('\n'), false)
  return (
    <div className='grid gap-4 sm:grid-cols-2'>
      <div className='grid gap-2'>
        <Label>{t('Upstream request ID headers')}</Label>
        <TagInput
          value={headers}
          disabled={props.disabled}
          placeholder={t('Inherit global')}
          onChange={(names) =>
            props.onChange(
              serializeTraceOverride({
                ...override,
                upstream_request_id_headers: names,
              })
            )
          }
        />
        <p
          className={
            invalid.length > 0
              ? 'text-destructive text-xs'
              : 'text-muted-foreground text-xs'
          }
        >
          {invalid.length > 0
            ? t('Invalid header name: {{names}}', { names: invalid.join(', ') })
            : t('Replaces the global list for this channel; tried in order')}
        </p>
      </div>
      <div className='grid gap-2'>
        <Label htmlFor='channel-trace-skeleton'>{t('Request skeleton')}</Label>
        <NativeSelect
          id='channel-trace-skeleton'
          className='w-full'
          disabled={props.disabled}
          value={override.skeleton_mode ?? ''}
          onChange={(event) =>
            props.onChange(
              serializeTraceOverride({
                ...override,
                skeleton_mode: (event.target.value || undefined) as
                  | SkeletonMode
                  | undefined,
              })
            )
          }
        >
          <NativeSelectOption value=''>
            {t('Inherit global')}
          </NativeSelectOption>
          <NativeSelectOption value='off'>{t('Off')}</NativeSelectOption>
          <NativeSelectOption value='errors'>
            {t('Failed attempts only')}
          </NativeSelectOption>
          <NativeSelectOption value='all'>
            {t('All attempts')}
          </NativeSelectOption>
        </NativeSelect>
        <p className='text-muted-foreground text-xs'>
          {t(
            'Turn on all attempts on a channel you are investigating to catch replies that succeed but look wrong'
          )}
        </p>
      </div>
    </div>
  )
}
