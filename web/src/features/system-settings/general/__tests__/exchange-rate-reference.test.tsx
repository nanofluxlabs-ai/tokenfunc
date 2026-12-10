/*
tokenfunc 二开：挂牌汇率字段的参考行情按钮。
保护点：参考值只回填输入框，不会自己保存；汇率字段在 TOKENS 展示模式下也可见。
*/
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import {
  createMemoryHistory,
  createRootRoute,
  createRouter,
  RouterProvider,
} from '@tanstack/react-router'
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useState } from 'react'
import { beforeEach, expect, test, vi } from 'vitest'

import { api } from '@/lib/api'

import { SettingsPageProvider } from '../../components/settings-page-context'
import { PricingSection } from '../pricing-section'

function Fixture(props: { displayType: 'USD' | 'TOKENS' }) {
  const [container, setContainer] = useState<HTMLDivElement | null>(null)
  return (
    <>
      <div ref={setContainer} />
      <SettingsPageProvider actionsContainer={container}>
        <PricingSection
          defaultValues={{
            QuotaPerUnit: 500000,
            USDExchangeRate: 6.68,
            DisplayInCurrencyEnabled: true,
            DisplayTokenStatEnabled: true,
            general_setting: {
              quota_display_type: props.displayType,
              custom_currency_symbol: '¤',
              custom_currency_exchange_rate: 1,
            },
          }}
        />
      </SettingsPageProvider>
    </>
  )
}

async function renderPricing(displayType: 'USD' | 'TOKENS' = 'USD') {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  const router = createRouter({
    routeTree: createRootRoute({
      component: () => <Fixture displayType={displayType} />,
    }),
    history: createMemoryHistory({ initialEntries: ['/'] }),
  })
  render(
    <QueryClientProvider client={client}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  )
  return screen.findByRole('spinbutton', {
    name: 'Pegged exchange rate (1 USD = N CNY)',
  })
}

beforeEach(() => {
  vi.spyOn(api, 'put').mockResolvedValue({ data: { success: true } })
  vi.spyOn(api, 'get').mockResolvedValue({
    data: {
      success: true,
      data: {
        source: 'European Central Bank reference rate',
        date: '2026-12-10',
        market_rate: 7.05,
        suggested_rate: 7.19,
        current_rate: 6.68,
      },
    },
  })
})

test('fetching the reference rate shows market and suggested values without saving', async () => {
  const user = userEvent.setup()
  const input = await renderPricing()
  expect(input).toHaveValue(6.68)

  await user.click(screen.getByRole('button', { name: 'Fetch reference rate' }))

  const result = await screen.findByTestId('exchange-rate-reference-result')
  expect(result).toHaveTextContent('7.0500')
  expect(result).toHaveTextContent('7.19')
  expect(api.get).toHaveBeenCalledWith(
    '/api/tokenfunc/exchange-rate/reference'
  )
  expect(input).toHaveValue(6.68)
  expect(api.put).not.toHaveBeenCalled()
})

test('applying the suggested rate fills the input and saves only when the form is submitted', async () => {
  const user = userEvent.setup()
  const input = await renderPricing()
  await user.click(screen.getByRole('button', { name: 'Fetch reference rate' }))
  await user.click(
    await screen.findByRole('button', { name: 'Apply suggested rate' })
  )
  expect(input).toHaveValue(7.19)
  expect(api.put).not.toHaveBeenCalled()

  await user.click(screen.getByRole('button', { name: 'Save Changes' }))
  await waitFor(() =>
    expect(api.put).toHaveBeenCalledWith('/api/option/', {
      key: 'USDExchangeRate',
      value: '7.19',
    })
  )
})

test('the pegged rate field stays visible in TOKENS display mode because top-ups still use it', async () => {
  const input = await renderPricing('TOKENS')
  expect(input).toBeVisible()
})
