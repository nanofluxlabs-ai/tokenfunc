/*
tokenfunc 二开：模型广场展示货币快捷切换。
保护点：选中项高亮且 aria-pressed 一致、悬停提示挂牌汇率、游客只写本地、登录用户保存到账号、挂牌汇率未配时不显示。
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

import { DisplayCurrencyToggle } from '../components/display-currency-toggle'

function setSiteCurrency(usdExchangeRate: number) {
  useSystemConfigStore.getState().setConfig({
    currency: {
      ...DEFAULT_CURRENCY_CONFIG,
      quotaDisplayType: 'USD',
      usdExchangeRate,
    },
  })
}

describe('DisplayCurrencyToggle', () => {
  beforeEach(() => {
    useSystemConfigStore.getState().setViewerDisplayType(undefined)
    useAuthStore.getState().auth.setUser(null)
    setSiteCurrency(6.68)
    vi.spyOn(api, 'put').mockResolvedValue({ data: { success: true } })
  })

  afterEach(() => {
    useSystemConfigStore.getState().setViewerDisplayType(undefined)
    useAuthStore.getState().auth.setUser(null)
    vi.restoreAllMocks()
  })

  it('highlights the effective currency and reports it through aria-pressed', () => {
    render(<DisplayCurrencyToggle />)
    const usd = screen.getByRole('button', { name: 'USD' })
    const cny = screen.getByRole('button', { name: 'CNY' })
    expect(usd).toHaveAttribute('aria-pressed', 'true')
    expect(cny).toHaveAttribute('aria-pressed', 'false')
    expect(usd.className).not.toEqual(cny.className)
  })

  it('shows the pegged rate only on hover, not inline', async () => {
    const user = userEvent.setup()
    render(<DisplayCurrencyToggle />)
    expect(screen.queryByText(/1 USD = 6.68 CNY/)).not.toBeInTheDocument()
    await user.hover(screen.getByRole('group', { name: 'Display currency' }))
    expect(await screen.findByText(/1 USD = 6.68 CNY/)).toBeInTheDocument()
  })

  it('as a guest, selecting CNY only changes the local store', async () => {
    const user = userEvent.setup()
    render(<DisplayCurrencyToggle />)
    await user.click(screen.getByRole('button', { name: 'CNY' }))
    expect(
      useSystemConfigStore.getState().config.currency.viewerDisplayType
    ).toBe('CNY')
    expect(screen.getByRole('button', { name: 'CNY' })).toHaveAttribute(
      'aria-pressed',
      'true'
    )
    expect(api.put).not.toHaveBeenCalled()
  })

  it('when signed in, selecting CNY saves the preference to the account', async () => {
    useAuthStore
      .getState()
      .auth.setUser({ id: 7, username: 'carol', role: 1, setting: '{}' })
    const user = userEvent.setup()
    render(<DisplayCurrencyToggle />)
    await user.click(screen.getByRole('button', { name: 'CNY' }))
    await waitFor(() =>
      expect(api.put).toHaveBeenCalledWith('/api/user/self', {
        quota_display_currency: 'CNY',
      })
    )
    expect(
      useSystemConfigStore.getState().config.currency.viewerDisplayType
    ).toBe('CNY')
    const setting = useAuthStore.getState().auth.user?.setting
    expect(JSON.parse(String(setting)).quota_display_currency).toBe('CNY')
  })

  it('rolls the local choice back when the account save fails', async () => {
    useAuthStore
      .getState()
      .auth.setUser({ id: 7, username: 'carol', role: 1, setting: '{}' })
    vi.spyOn(api, 'put').mockResolvedValue({
      data: { success: false, message: 'nope' },
    })
    const user = userEvent.setup()
    render(<DisplayCurrencyToggle />)
    await user.click(screen.getByRole('button', { name: 'CNY' }))
    await waitFor(() =>
      expect(
        useSystemConfigStore.getState().config.currency.viewerDisplayType
      ).toBeUndefined()
    )
  })

  it('renders nothing while the pegged rate is still the placeholder 1', () => {
    setSiteCurrency(1)
    const { container } = render(<DisplayCurrencyToggle />)
    expect(container).toBeEmptyDOMElement()
  })
})
