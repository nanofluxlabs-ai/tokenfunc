import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import type { Row } from '@tanstack/react-table'
import { cleanup, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'

import { TooltipProvider } from '@/components/ui/tooltip'
import { api } from '@/lib/api'
import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

import { channelSchema, type Channel } from '../../types'
import { ChannelsProvider } from '../channels-provider'
import { DataTableRowActions } from '../data-table-row-actions'

const originalAuth = useAuthStore.getState().auth

beforeEach(() => {
  useAuthStore.setState({
    auth: {
      ...originalAuth,
      user: { id: 1, username: 'root', role: ROLE.SUPER_ADMIN },
    },
  })
  vi.spyOn(api, 'get').mockResolvedValue({
    data: { success: true, data: [] },
  })
})

afterEach(() => {
  cleanup()
  useAuthStore.setState({ auth: originalAuth })
  vi.restoreAllMocks()
})

function renderActions(overrides: Record<string, unknown>) {
  const channel: Channel = channelSchema.parse({
    id: 3,
    name: 'Relay',
    type: 1,
    key: '',
    status: 1,
    created_time: 1,
    test_time: 0,
    response_time: 0,
    balance_updated_time: 0,
    ...overrides,
  })
  render(
    <QueryClientProvider client={new QueryClient()}>
      <ChannelsProvider>
        <TooltipProvider>
          <DataTableRowActions row={{ original: channel } as Row<Channel>} />
        </TooltipProvider>
      </ChannelsProvider>
    </QueryClientProvider>
  )
}

async function openMenu() {
  await userEvent.click(screen.getByRole('button', { name: 'Open menu' }))
}

test('an external channel with a paused model offers health events and resume dispatch', async () => {
  renderActions({
    is_external: true,
    model_health_states: [
      {
        channel_id: 3,
        model: 'o3',
        inference_health: 'failed',
        inference_fail_count: 2,
      },
    ],
  })
  await openMenu()
  expect(
    await screen.findByRole('menuitem', { name: /Health events/ })
  ).toBeInTheDocument()
  expect(
    screen.getByRole('menuitem', { name: /Resume dispatch/ })
  ).toBeInTheDocument()
})

test('a healthy external channel offers health events but no resume dispatch', async () => {
  renderActions({
    is_external: true,
    health_state: {
      channel_id: 3,
      api_health: 'failed',
      inference_health: 'ok',
    },
  })
  await openMenu()
  expect(
    await screen.findByRole('menuitem', { name: /Health events/ })
  ).toBeInTheDocument()
  expect(
    screen.queryByRole('menuitem', { name: /Resume dispatch/ })
  ).not.toBeInTheDocument()
})

test('a non-external channel has neither health item', async () => {
  renderActions({ is_external: false })
  await openMenu()
  await screen.findByRole('menuitem', { name: /Test Connection/ })
  expect(
    screen.queryByRole('menuitem', { name: /Health events/ })
  ).not.toBeInTheDocument()
})

test('confirming resume dispatch posts to the resume endpoint', async () => {
  const post = vi
    .spyOn(api, 'post')
    .mockResolvedValue({ data: { success: true, data: { changed: true } } })
  renderActions({
    is_external: true,
    health_state: { channel_id: 3, inference_health: 'failed' },
  })
  await openMenu()
  await userEvent.click(
    await screen.findByRole('menuitem', { name: /Resume dispatch/ })
  )
  const confirmButtons = await screen.findAllByRole('button', {
    name: 'Resume dispatch',
  })
  await userEvent.click(confirmButtons[confirmButtons.length - 1])
  await waitFor(() =>
    expect(post).toHaveBeenCalledWith(
      '/api/channel/3/health/resume',
      {},
      expect.anything()
    )
  )
})
