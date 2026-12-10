/*
tokenfunc 二开：模型广场展示货币切换。
保护点：选中态反映生效货币、选 CNY 写入设备级覆盖、选回站点默认清掉覆盖、挂牌汇率未配时不显示。
*/
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it } from 'vitest'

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
    setSiteCurrency(6.68)
  })

  afterEach(() => {
    useSystemConfigStore.getState().setViewerDisplayType(undefined)
  })

  it('shows the site currency as selected and the pegged rate beside it', () => {
    render(<DisplayCurrencyToggle />)
    expect(screen.getByRole('button', { name: 'USD' })).toHaveAttribute(
      'aria-pressed',
      'true'
    )
    expect(screen.getByRole('button', { name: 'CNY' })).toHaveAttribute(
      'aria-pressed',
      'false'
    )
    expect(screen.getByText('1 USD = 6.68 CNY')).toBeInTheDocument()
  })

  it('selecting CNY stores a viewer override and selecting the site default clears it', async () => {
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

    await user.click(screen.getByRole('button', { name: 'USD' }))
    expect(
      useSystemConfigStore.getState().config.currency.viewerDisplayType
    ).toBeUndefined()
  })

  it('renders nothing while the pegged rate is still the placeholder 1', () => {
    setSiteCurrency(1)
    const { container } = render(<DisplayCurrencyToggle />)
    expect(container).toBeEmptyDOMElement()
  })
})
