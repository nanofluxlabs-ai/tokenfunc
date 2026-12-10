/*
tokenfunc 二开：个人资料「展示货币」偏好卡片。
保护点：默认显示跟随站点、选 CNY 保存到账号并更新 store、选回跟随站点清掉覆盖。
*/
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'
import { useAuthStore } from '@/stores/auth-store'
import {
  DEFAULT_CURRENCY_CONFIG,
  useSystemConfigStore,
} from '@/stores/system-config-store'

import { CurrencyPreferencesCard } from '../components/currency-preferences-card'

describe('CurrencyPreferencesCard', () => {
  beforeEach(() => {
    useSystemConfigStore.getState().setConfig({
      currency: {
        ...DEFAULT_CURRENCY_CONFIG,
        quotaDisplayType: 'USD',
        usdExchangeRate: 6.68,
      },
    })
    useSystemConfigStore.getState().setViewerDisplayType(undefined)
    useAuthStore
      .getState()
      .auth.setUser({
        id: 7,
        username: 'carol',
        role: 1,
        setting: '{"language":"zhCN"}',
      })
    vi.spyOn(api, 'put').mockResolvedValue({ data: { success: true } })
  })

  afterEach(() => {
    useSystemConfigStore.getState().setViewerDisplayType(undefined)
    useAuthStore.getState().auth.setUser(null)
    vi.restoreAllMocks()
  })

  it('shows "follow site" by default and names the site currency', () => {
    render(<CurrencyPreferencesCard onProfileUpdate={vi.fn()} />)
    expect(screen.getByRole('combobox')).toHaveValue(
      'Follow site setting (USD)'
    )
  })

  it('selecting CNY saves the account preference, keeps other settings and updates the store', async () => {
    const onProfileUpdate = vi.fn()
    const user = userEvent.setup()
    render(<CurrencyPreferencesCard onProfileUpdate={onProfileUpdate} />)

    await user.click(screen.getByRole('combobox'))
    await user.click(screen.getByRole('option', { name: 'CNY' }))

    await waitFor(() =>
      expect(api.put).toHaveBeenCalledWith('/api/user/self', {
        quota_display_currency: 'CNY',
      })
    )
    expect(
      useSystemConfigStore.getState().config.currency.viewerDisplayType
    ).toBe('CNY')
    const setting = JSON.parse(
      String(useAuthStore.getState().auth.user?.setting)
    )
    expect(setting).toEqual({ language: 'zhCN', quota_display_currency: 'CNY' })
    expect(onProfileUpdate).toHaveBeenCalled()
  })

  it('selecting "follow site" clears the override', async () => {
    useSystemConfigStore.getState().setViewerDisplayType('CNY')
    const user = userEvent.setup()
    render(<CurrencyPreferencesCard onProfileUpdate={vi.fn()} />)
    expect(screen.getByRole('combobox')).toHaveValue('CNY')

    await user.click(screen.getByRole('combobox'))
    await user.click(
      screen.getByRole('option', { name: 'Follow site setting (USD)' })
    )

    await waitFor(() =>
      expect(api.put).toHaveBeenCalledWith('/api/user/self', {
        quota_display_currency: '',
      })
    )
    expect(
      useSystemConfigStore.getState().config.currency.viewerDisplayType
    ).toBeUndefined()
  })
})
