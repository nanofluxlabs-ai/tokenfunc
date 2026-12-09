import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import type { Row } from '@tanstack/react-table'
import { cleanup, render, screen } from '@testing-library/react'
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

function renderActions(status: number) {
  const channel: Channel = channelSchema.parse({
    id: 3,
    name: 'Channel',
    type: 1,
    key: '',
    status,
    created_time: 1,
    test_time: 0,
    response_time: 0,
    balance_updated_time: 0,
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

test('the disable button of an enabled channel only turns red on hover', () => {
  renderActions(1)
  const button = screen.getByRole('button', { name: 'Disable' })
  expect(button).toHaveClass('hover:text-destructive')
  expect(button).not.toHaveClass('text-destructive')
})

test('the enable button of a disabled channel only turns green on hover', () => {
  renderActions(2)
  const button = screen.getByRole('button', { name: 'Enable' })
  expect(button).toHaveClass('hover:text-success')
  expect(button).not.toHaveClass('text-success')
})
