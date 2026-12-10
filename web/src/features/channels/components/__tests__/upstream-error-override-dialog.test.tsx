import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { cleanup, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'

import { UpstreamErrorOverrideEditorDialog } from '../dialogs/upstream-error-override-editor-dialog'

const channelRule = {
  name: 'relay throttled',
  category: 'rate_limit',
  status_codes: ['403'],
  keywords: ['too many requests'],
  future_field: 1,
}

let client: QueryClient

beforeEach(() => {
  client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  vi.spyOn(api, 'get').mockResolvedValue({
    data: {
      success: true,
      data: {
        options: {
          'tokenfunc_upstream_error_setting.actions': JSON.stringify({
            provider_fault: {
              retry: true,
              response: 'fallback',
              fallback_status: 503,
            },
          }),
        },
      },
    },
  })
})

afterEach(() => {
  cleanup()
  client.clear()
  vi.restoreAllMocks()
})

function show(value: string, onSave = vi.fn()) {
  render(
    <QueryClientProvider client={client}>
      <UpstreamErrorOverrideEditorDialog
        open
        value={value}
        onOpenChange={() => undefined}
        onSave={onSave}
      />
    </QueryClientProvider>
  )
  return onSave
}

it('overriding one category keeps the channel rules and leaves other categories inherited', async () => {
  const onSave = show(JSON.stringify({ rules: [channelRule] }))
  expect(await screen.findByText('relay throttled')).toBeVisible()
  const providerSwitch = screen.getByRole('switch', {
    name: 'Switch channel for Provider fault',
  })
  // Base UI 的开关是 span，禁用态体现在 aria-disabled
  expect(providerSwitch).toHaveAttribute('aria-disabled', 'true')
  expect(providerSwitch).toBeChecked()

  await userEvent.click(
    screen.getByRole('checkbox', { name: 'Override Provider fault' })
  )
  await waitFor(() =>
    expect(providerSwitch).not.toHaveAttribute('aria-disabled', 'true')
  )
  await userEvent.click(providerSwitch)
  await userEvent.click(screen.getByRole('button', { name: 'Save' }))

  expect(onSave).toHaveBeenCalledTimes(1)
  expect(JSON.parse(onSave.mock.calls[0][0])).toEqual({
    rules: [channelRule],
    actions: {
      provider_fault: {
        retry: false,
        response: 'fallback',
        fallback_status: 503,
      },
    },
  })
})

it('removing every override saves an empty value so the channel follows the global policy', async () => {
  const onSave = show(
    JSON.stringify({
      actions: { rate_limit: { retry: false, response: 'passthrough' } },
    })
  )
  const override = await screen.findByRole('checkbox', {
    name: 'Override Rate limited',
  })
  expect(override).toBeChecked()
  await userEvent.click(override)
  await userEvent.click(screen.getByRole('button', { name: 'Save' }))
  expect(onSave).toHaveBeenCalledWith('')
})

it('unparseable JSON is reported and replaced only on save', async () => {
  const onSave = show('{not json')
  expect(
    await screen.findByText(
      'The current JSON could not be parsed. Saving here replaces it.'
    )
  ).toBeVisible()
  await userEvent.click(screen.getByRole('button', { name: 'Save' }))
  expect(onSave).toHaveBeenCalledWith('')
})
