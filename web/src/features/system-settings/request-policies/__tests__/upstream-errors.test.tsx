import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import {
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useState } from 'react'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'

import { SettingsPageProvider } from '../../components/settings-page-context'
import { UpstreamErrorsSection } from '../upstream-errors/upstream-errors-section'

const PREFIX = 'tokenfunc_upstream_error_setting.'
const customRule = {
  name: 'relay throttled',
  category: 'rate_limit',
  status_codes: ['403'],
  keywords: ['too many requests'],
  future_field: { retained: true },
}
const baseOptions: Record<string, string> = {
  [`${PREFIX}mode`]: 'off',
  [`${PREFIX}builtin_rules_enabled`]: 'true',
  [`${PREFIX}rules`]: JSON.stringify([customRule]),
  [`${PREFIX}actions`]: JSON.stringify({
    client_error: { retry: false, response: 'passthrough' },
    provider_fault: { retry: true, response: 'fallback', fallback_status: 503 },
    rate_limit: { retry: true, response: 'fallback', fallback_status: 429 },
    content_policy: { retry: false, response: 'passthrough' },
    unknown: { retry: true, response: 'fallback', fallback_status: 503 },
  }),
  [`${PREFIX}strict_override_categories`]: JSON.stringify([
    'provider_fault',
    'rate_limit',
    'unknown',
  ]),
}
const builtinRules = [
  {
    name: 'builtin:provider-account-text',
    category: 'provider_fault',
    keywords: ['insufficient balance'],
  },
]

let client: QueryClient
let currentOptions: Record<string, string>

beforeEach(() => {
  client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  currentOptions = { ...baseOptions }
  vi.spyOn(api, 'get').mockImplementation(async () => ({
    data: {
      success: true,
      data: {
        options: currentOptions,
        upstream_error_builtin_rules: builtinRules,
      },
    },
  }))
  vi.spyOn(api, 'patch').mockImplementation(async (_url, request) => {
    currentOptions = {
      ...currentOptions,
      ...(request as { options: Record<string, string> }).options,
    }
    return { data: { success: true, data: { options: currentOptions } } }
  })
})

afterEach(() => {
  cleanup()
  client.clear()
  vi.restoreAllMocks()
})

function Workspace() {
  const [container, setContainer] = useState<HTMLDivElement | null>(null)
  return (
    <>
      <div ref={setContainer} />
      <SettingsPageProvider actionsContainer={container}>
        <UpstreamErrorsSection />
      </SettingsPageProvider>
    </>
  )
}

async function show() {
  render(
    <QueryClientProvider client={client}>
      <Workspace />
    </QueryClientProvider>
  )
  return screen.findByRole('button', { name: 'Save Changes' })
}

function patchedOptions() {
  const lastCall = vi.mocked(api.patch).mock.calls.at(-1)
  if (!lastCall) throw new Error('no PATCH request was sent')
  return (lastCall[1] as { options: Record<string, string> }).options
}

it('saving unchanged values does not write options', async () => {
  const save = await show()
  await userEvent.click(save)
  await waitFor(() => expect(save).toBeEnabled())
  expect(api.patch).not.toHaveBeenCalled()
})

it('has no channel cooldown settings because dispatch pausing belongs to channel health', async () => {
  await show()
  expect(screen.queryByText('Channel cooldown')).not.toBeInTheDocument()
  expect(
    screen.queryByRole('switch', { name: 'Enable channel cooldown' })
  ).not.toBeInTheDocument()
})

it('switching the mode writes only the mode key', async () => {
  const save = await show()
  await userEvent.click(screen.getByRole('radio', { name: /Observe only/ }))
  await userEvent.click(save)
  await waitFor(() => expect(api.patch).toHaveBeenCalledTimes(1))
  expect(patchedOptions()).toEqual({ [`${PREFIX}mode`]: 'observe' })
})

it('changing one action writes the complete action table only', async () => {
  const save = await show()
  await userEvent.click(
    screen.getByRole('switch', { name: 'Switch channel for Rate limited' })
  )
  await userEvent.click(save)
  await waitFor(() => expect(api.patch).toHaveBeenCalledTimes(1))
  const options = patchedOptions()
  expect(Object.keys(options)).toEqual([`${PREFIX}actions`])
  const actions = JSON.parse(options[`${PREFIX}actions`])
  expect(actions.rate_limit).toEqual({
    retry: false,
    response: 'fallback',
    fallback_status: 429,
  })
  expect(actions.client_error).toEqual({
    retry: false,
    response: 'passthrough',
  })
})

it('an out-of-range fallback status blocks saving', async () => {
  const save = await show()
  const status = screen.getByRole('spinbutton', {
    name: 'Fallback status for Provider fault',
  })
  fireEvent.change(status, { target: { value: '200' } })
  expect(status).toHaveAttribute('aria-invalid', 'true')
  await userEvent.click(save)
  expect(api.patch).not.toHaveBeenCalled()
})

it('adding a custom rule keeps the extension fields of existing rules', async () => {
  const save = await show()
  await userEvent.click(screen.getByRole('button', { name: 'Add Rule' }))
  const dialog = within(await screen.findByRole('dialog'))
  await userEvent.type(dialog.getByLabelText(/^Name/), 'balance text')
  await userEvent.type(dialog.getByLabelText('Status codes'), '402')
  await userEvent.click(dialog.getByRole('button', { name: 'Save' }))
  await userEvent.click(save)
  await waitFor(() => expect(api.patch).toHaveBeenCalledTimes(1))
  const options = patchedOptions()
  expect(Object.keys(options)).toEqual([`${PREFIX}rules`])
  const rules = JSON.parse(options[`${PREFIX}rules`])
  expect(rules).toHaveLength(2)
  expect(rules[0]).toEqual(customRule)
  expect(rules[1]).toEqual({
    name: 'balance text',
    category: 'provider_fault',
    status_codes: ['402'],
  })
})

it('a rule without any condition is rejected in the editor', async () => {
  await show()
  await userEvent.click(screen.getByRole('button', { name: 'Add Rule' }))
  const dialog = within(await screen.findByRole('dialog'))
  await userEvent.type(dialog.getByLabelText(/^Name/), 'empty rule')
  await userEvent.click(dialog.getByRole('button', { name: 'Save' }))
  expect(await screen.findByRole('alert')).toHaveTextContent(
    'Add at least one match condition'
  )
  expect(screen.getByRole('dialog')).toBeVisible()
})

it('the built-in rules are listed read-only', async () => {
  await show()
  await userEvent.click(
    screen.getByRole('button', { name: /View built-in rules/ })
  )
  const table = await screen.findByRole('region', {
    name: 'Built-in upstream error rules',
  })
  expect(table).toHaveTextContent('builtin:provider-account-text')
  expect(table).toHaveTextContent('insufficient balance')
  expect(
    within(table).queryByRole('button', { name: 'Delete Rule' })
  ).not.toBeInTheDocument()
})
