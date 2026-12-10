/*
tokenfunc 二开：额度展示货币偏好（USD / CNY / 跟随站点）。
偏好属于账号：登录用户保存到 /api/user/self 的 quota_display_currency，随账号跨设备同步；
游客只写本地 store。个人资料的偏好卡片与模型广场的快捷切换共用这一个入口。
*/
import { useCallback, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { api } from '@/lib/api'
import { getEffectiveDisplayType } from '@/lib/currency'
import { handleServerError } from '@/lib/handle-server-error'
import { createServerError } from '@/lib/server-error-message'
import { useAuthStore, type AuthUser } from '@/stores/auth-store'
import {
  useSystemConfigStore,
  type ViewerDisplayType,
} from '@/stores/system-config-store'

/** 空串表示跟随站点设置 */
export type DisplayCurrencyPreference = ViewerDisplayType | ''

export function isDisplayCurrencyPreference(
  value: unknown
): value is DisplayCurrencyPreference {
  return value === '' || value === 'USD' || value === 'CNY'
}

/** 从 /api/user/self 返回的 setting（字符串或对象）里取出偏好；非法值按跟随站点处理 */
export function readDisplayCurrencyPreference(
  setting: AuthUser['setting'] | undefined
): DisplayCurrencyPreference {
  let parsed: Record<string, unknown> | undefined
  if (typeof setting === 'string') {
    try {
      parsed = JSON.parse(setting) as Record<string, unknown>
    } catch {
      parsed = undefined
    }
  } else {
    parsed = setting
  }
  const value = parsed?.quota_display_currency
  return isDisplayCurrencyPreference(value) ? value : ''
}

/** 偏好已在服务端保存后，同步到本地 store 与 auth user 的 setting（个人资料表单与广场快捷切换共用） */
export function applyDisplayCurrencyPreference(
  next: DisplayCurrencyPreference
) {
  useSystemConfigStore.getState().setViewerDisplayType(next || undefined)
  const { auth } = useAuthStore.getState()
  if (!auth.user) return
  const existingSetting =
    typeof auth.user.setting === 'string'
      ? (JSON.parse(auth.user.setting || '{}') as Record<string, unknown>)
      : (auth.user.setting ?? {})
  auth.setUser({
    ...auth.user,
    setting: JSON.stringify({
      ...existingSetting,
      quota_display_currency: next,
    }),
  })
}

export function useDisplayCurrencyPreference() {
  const { t } = useTranslation()
  const currency = useSystemConfigStore((state) => state.config.currency)
  const setViewerDisplayType = useSystemConfigStore(
    (state) => state.setViewerDisplayType
  )
  const { auth } = useAuthStore()
  const [saving, setSaving] = useState(false)

  const preference: DisplayCurrencyPreference = currency.viewerDisplayType ?? ''

  const save = useCallback(
    async (next: DisplayCurrencyPreference) => {
      const previous = preference
      if (next === previous) return true
      // 先切本地，页面立刻变；登录态再落到账号，失败回滚
      setViewerDisplayType(next || undefined)
      if (!auth.user) return true

      setSaving(true)
      try {
        const response = await api.put('/api/user/self', {
          quota_display_currency: next,
        })
        if (!response.data?.success) {
          throw createServerError(response.data, t('Failed to update settings'))
        }
        applyDisplayCurrencyPreference(next)
        return true
      } catch (error) {
        setViewerDisplayType(previous || undefined)
        handleServerError(error, t('Failed to update settings'))
        return false
      } finally {
        setSaving(false)
      }
    },
    [auth, preference, setViewerDisplayType, t]
  )

  return {
    /** 账号 / 本地保存的偏好，空串为跟随站点 */
    preference,
    /** 实际生效的展示类型（偏好优先，其次站点设置） */
    effective: getEffectiveDisplayType(currency),
    siteDisplayType: currency.quotaDisplayType,
    usdExchangeRate: currency.usdExchangeRate,
    /** 挂牌汇率还是占位的 1 时，人民币折算没有意义 */
    cnyAvailable: currency.usdExchangeRate > 1,
    saving,
    save,
  }
}
