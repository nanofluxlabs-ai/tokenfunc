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
// TokenFunc 二开：渠道级上游错误策略覆盖的可视化编辑（规则先于全局匹配，动作只覆盖勾选的类别）
import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Dialog } from '@/components/dialog'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import {
  completeUpstreamErrorActions,
  normalizeUpstreamErrorAction,
  parseUpstreamErrorActions,
  parseUpstreamErrorOverride,
  serializeUpstreamErrorOverride,
  UPSTREAM_ERROR_CATEGORIES,
  type UpstreamErrorActions,
  type UpstreamErrorOverride,
  validateUpstreamErrorAction,
} from '@/lib/upstream-error-policy'

import { getPolicyConfig } from '../../../system-settings/request-policies/api'
import { UpstreamErrorActionsTable } from '../../../system-settings/request-policies/upstream-errors/actions-table'
import { UpstreamErrorRulesEditor } from '../../../system-settings/request-policies/upstream-errors/rules-editor'

export type UpstreamErrorOverrideEditorDialogProps = {
  open: boolean
  value: string
  onOpenChange: (open: boolean) => void
  onSave: (value: string) => void
}

function parseInitial(value: string): {
  override: UpstreamErrorOverride
  invalid: boolean
} {
  try {
    return { override: parseUpstreamErrorOverride(value), invalid: false }
  } catch {
    return { override: { rules: [], actions: {} }, invalid: true }
  }
}

export function UpstreamErrorOverrideEditorDialog(
  props: UpstreamErrorOverrideEditorDialogProps
) {
  const { t } = useTranslation()
  // 弹窗按需挂载，初始化一次即可
  const [initial] = useState(() => parseInitial(props.value))
  const [override, setOverride] = useState(initial.override)
  // 全局动作只用于展示继承值；没有读权限时退回默认动作，不弹错
  const policy = useQuery({
    queryKey: ['request-policy'],
    queryFn: getPolicyConfig,
    staleTime: Infinity,
    retry: false,
    meta: { errorToast: false },
  })
  let globalActions: UpstreamErrorActions = {}
  try {
    globalActions = parseUpstreamErrorActions(
      policy.data?.options['tokenfunc_upstream_error_setting.actions']
    )
  } catch {
    globalActions = {}
  }
  const inherited = completeUpstreamErrorActions(globalActions)
  const actionError = UPSTREAM_ERROR_CATEGORIES.map((category) => {
    const action = override.actions[category]
    return action ? validateUpstreamErrorAction(action) : ''
  }).find(Boolean)

  const save = () => {
    if (actionError) return
    const actions = Object.fromEntries(
      Object.entries(override.actions).map(([category, action]) => [
        category,
        normalizeUpstreamErrorAction(action),
      ])
    )
    props.onSave(serializeUpstreamErrorOverride({ ...override, actions }))
    props.onOpenChange(false)
  }

  return (
    <Dialog
      open={props.open}
      onOpenChange={props.onOpenChange}
      title={t('Upstream error override')}
      description={t(
        'Rules here are checked before the global rules for this channel only; actions override only the checked categories.'
      )}
      contentClassName='sm:max-w-5xl'
      footer={
        <>
          <Button
            type='button'
            variant='outline'
            onClick={() => props.onOpenChange(false)}
          >
            {t('Cancel')}
          </Button>
          <Button type='button' disabled={Boolean(actionError)} onClick={save}>
            {t('Save')}
          </Button>
        </>
      }
    >
      <div className='min-w-0 space-y-6'>
        {initial.invalid ? (
          <Alert>
            <AlertDescription>
              {t(
                'The current JSON could not be parsed. Saving here replaces it.'
              )}
            </AlertDescription>
          </Alert>
        ) : null}
        <section className='space-y-3'>
          <h3 className='text-sm font-medium'>{t('Channel rules')}</h3>
          <UpstreamErrorRulesEditor
            rules={override.rules}
            onChange={(rules) =>
              setOverride((current) => ({ ...current, rules }))
            }
            ariaLabel={t('Channel upstream error rules')}
            emptyDescription={t('The global rules apply to this channel.')}
          />
        </section>
        <section className='space-y-3'>
          <h3 className='text-sm font-medium'>{t('Actions by category')}</h3>
          <UpstreamErrorActionsTable
            value={override.actions}
            inherited={inherited}
            onChange={(actions) =>
              setOverride((current) => ({ ...current, actions }))
            }
          />
          {actionError ? (
            <p role='alert' className='text-destructive text-sm'>
              {t(actionError)}
            </p>
          ) : null}
        </section>
      </div>
    </Dialog>
  )
}
