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
import { TraceSection } from '../trace/trace-section'

const CAPTURES_KEY = 'trace_setting.debug_captures'
const LAST_REQUEST_ID = '202612110551076247729778268d9d6vhm8C3dE'
const nowSeconds = () => Math.floor(Date.now() / 1000)

let client: QueryClient
let currentOptions: Record<string, string>

function baseOptions(): Record<string, string> {
  return {
    'trace_setting.record_headers': 'true',
    'trace_setting.header_denylist': '',
    'trace_setting.summary_mode': 'errors',
    [CAPTURES_KEY]: JSON.stringify([
      {
        id: 'cap-user',
        channel_id: 0,
        user_id: 22,
        token_id: 0,
        reason: 'stop truncation',
        created_by: 1,
        created_at: nowSeconds() - 60,
        expires_at: nowSeconds() + 3600,
      },
      {
        id: 'cap-channel',
        channel_id: 34,
        user_id: 0,
        token_id: 0,
        reason: 'whole channel',
        created_by: 1,
        created_at: nowSeconds() - 60,
        expires_at: nowSeconds() + 3600,
      },
    ]),
  }
}

beforeEach(() => {
  client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  currentOptions = baseOptions()
  vi.spyOn(api, 'get').mockImplementation(async (url: string) => {
    if (url.endsWith('/debug_captures/progress')) {
      return {
        data: {
          success: true,
          data: {
            'cap-user': {
              count: 37,
              last_request_id: LAST_REQUEST_ID,
              last_at: nowSeconds(),
              skipped: 0,
              dropped: 2,
            },
          },
        },
      }
    }
    if (url === '/api/channel') {
      return {
        data: {
          success: true,
          data: { items: [{ id: 34, name: 'glm tokenwoo' }], total: 1 },
        },
      }
    }
    return { data: { success: true, data: { options: currentOptions } } }
  })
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
        <TraceSection />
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
  return screen.findByRole('table', { name: 'Capture tasks' })
}

function lastPatch() {
  const lastCall = vi.mocked(api.patch).mock.calls.at(-1)
  if (!lastCall) throw new Error('no PATCH request was sent')
  return lastCall[1] as {
    options: Record<string, string>
    expected?: Record<string, string>
  }
}

it('stopping a task saves it expired now and sends the original value for conflict detection', async () => {
  const table = await show()
  const original = currentOptions[CAPTURES_KEY]
  const row = within(table).getByText('stop truncation').closest('tr')
  if (!row) throw new Error('task row not found')
  await userEvent.click(within(row).getByRole('button', { name: 'Stop' }))

  await waitFor(() => expect(api.patch).toHaveBeenCalledTimes(1))
  const request = lastPatch()
  expect(request.expected).toEqual({ [CAPTURES_KEY]: original })
  const saved = JSON.parse(request.options[CAPTURES_KEY]) as Array<{
    id: string
    expires_at: number
  }>
  const stopped = saved.find((item) => item.id === 'cap-user')
  expect(stopped?.expires_at).toBeLessThanOrEqual(nowSeconds())
  expect(saved.find((item) => item.id === 'cap-channel')?.expires_at).toBe(
    JSON.parse(original)[1].expires_at
  )
})

it('shows progress and marks a channel-only task as capturing all users', async () => {
  const table = await show()
  const channelRow = within(table).getByText('whole channel').closest('tr')
  if (!channelRow) throw new Error('channel row not found')
  expect(
    await within(channelRow).findByText('#34 glm tokenwoo')
  ).toBeInTheDocument()
  expect(within(channelRow).getByText('All users')).toBeInTheDocument()

  const userRow = within(table).getByText('stop truncation').closest('tr')
  if (!userRow) throw new Error('user row not found')
  expect(await within(userRow).findByText('37')).toBeInTheDocument()
  expect(
    within(userRow).getByText(LAST_REQUEST_ID.slice(-12))
  ).toBeInTheDocument()
})

it('invalid JSON blocks switching back to the visual editor and saving', async () => {
  await show()
  await userEvent.click(screen.getByRole('tab', { name: 'JSON' }))
  const editor = screen.getByRole('textbox', { name: 'Capture tasks JSON' })
  // 编辑器监听 input 事件
  fireEvent.input(editor, { target: { value: '[{"id":"x"' } })
  const alert = await screen.findByRole('alert')
  expect(within(alert).getByText('Invalid JSON')).toBeInTheDocument()

  expect(
    screen.getByRole('button', { name: 'Save capture tasks' })
  ).toBeDisabled()
  await userEvent.click(screen.getByRole('tab', { name: 'Visual' }))
  expect(
    screen.queryByRole('table', { name: 'Capture tasks' })
  ).not.toBeInTheDocument()
  expect(api.patch).not.toHaveBeenCalled()
})

it('saving the summary mode writes only that option', async () => {
  await show()
  await userEvent.click(screen.getByRole('radio', { name: /^All/ }))
  await userEvent.click(screen.getByRole('button', { name: 'Save Changes' }))
  await waitFor(() => expect(api.patch).toHaveBeenCalledTimes(1))
  expect(lastPatch()).toEqual({
    options: { 'trace_setting.summary_mode': 'all' },
  })
})

it('turning headers off and adding a denylist saves both; invalid names block saving', async () => {
  await show()
  await userEvent.click(
    screen.getByRole('switch', { name: 'Record request and response headers' })
  )
  const denylist = screen.getByRole('textbox', { name: 'Header denylist' })
  await userEvent.type(denylist, 'X Bad')
  expect(denylist).toHaveAttribute('aria-invalid', 'true')
  await userEvent.click(screen.getByRole('button', { name: 'Save Changes' }))
  expect(api.patch).not.toHaveBeenCalled()

  await userEvent.clear(denylist)
  await userEvent.type(
    denylist,
    'X-Internal-*{Enter}x-internal-*{Enter}X-Phone'
  )
  await userEvent.click(screen.getByRole('button', { name: 'Save Changes' }))
  await waitFor(() => expect(api.patch).toHaveBeenCalledTimes(1))
  expect(lastPatch()).toEqual({
    options: {
      'trace_setting.record_headers': 'false',
      'trace_setting.header_denylist': 'X-Internal-*\nX-Phone',
    },
  })
})

it('picks the token from the selected user and creates a task scoped to it', async () => {
  const get = vi.mocked(api.get)
  const fallback = get.getMockImplementation()
  if (!fallback) throw new Error('api.get mock missing')
  get.mockImplementation(async (url, config) => {
    if (url.startsWith('/api/user/search')) {
      return {
        data: {
          success: true,
          data: {
            items: [{ id: 22, username: 'alice', display_name: '', role: 1 }],
            total: 1,
          },
        },
      }
    }
    if (url.endsWith('/debug_captures/tokens')) {
      expect(config).toEqual({ params: { user_id: 22 } })
      return {
        data: {
          success: true,
          data: [
            { id: 5, name: 'claude code', status: 1 },
            { id: 3, name: 'old', status: 2 },
          ],
        },
      }
    }
    return fallback(url, config)
  })
  await show()
  await userEvent.click(
    screen.getByRole('button', { name: 'New capture task' })
  )
  const dialog = await screen.findByRole('dialog')
  const tokenInput = dialog.querySelector<HTMLInputElement>('#capture-token')
  if (!tokenInput) throw new Error('token input not found')
  // 没选用户前令牌不可选
  expect(tokenInput).toBeDisabled()

  await userEvent.click(within(dialog).getByRole('combobox', { name: 'User' }))
  await userEvent.click(
    await screen.findByRole('option', { name: /alice #22/ })
  )
  await waitFor(() => expect(tokenInput).toBeEnabled())

  await userEvent.click(tokenInput)
  expect(
    await screen.findByRole('option', { name: /old #3/ })
  ).toHaveTextContent('Disabled')
  await userEvent.click(screen.getByRole('option', { name: /claude code #5/ }))
  await userEvent.type(
    within(dialog).getByRole('textbox', { name: 'Reason' }),
    'truncated replies'
  )
  await userEvent.click(within(dialog).getByRole('button', { name: 'Create' }))

  await waitFor(() => expect(api.patch).toHaveBeenCalledTimes(1))
  const saved = JSON.parse(lastPatch().options[CAPTURES_KEY]) as Array<{
    user_id: number
    token_id: number
    reason: string
  }>
  expect(
    saved.find((item) => item.reason === 'truncated replies')
  ).toMatchObject({ user_id: 22, token_id: 5 })
})
