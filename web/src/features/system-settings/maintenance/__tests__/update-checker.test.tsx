import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { cleanup, render, screen } from '@testing-library/react'
import type { ReactNode } from 'react'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'

import { api } from '@/lib/api'
import { STATUS_QUERY_KEY } from '@/lib/status-query'

import { UpdateCheckerSection } from '../update-checker-section'

// 系统维护页的版本卡片：上游 new-api 基线来自 /api/status 的 upstream_version（二开，构建时注入）

let client: QueryClient

function Wrapper(props: { children: ReactNode }) {
  return (
    <QueryClientProvider client={client}>{props.children}</QueryClientProvider>
  )
}

function renderWithStatus(status: Record<string, unknown>) {
  client.setQueryData(STATUS_QUERY_KEY, status)
  vi.spyOn(api, 'get').mockResolvedValue({
    data: { success: true, data: status },
  })
  render(
    <UpdateCheckerSection
      currentVersion={status.version as string}
      startTime={1_700_000_000}
    />,
    { wrapper: Wrapper }
  )
}

beforeEach(() => {
  client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  // 上游更新检查按钮会请求 GitHub，这里返回空列表即可
  vi.stubGlobal(
    'fetch',
    vi.fn(
      async () =>
        new Response('[]', { headers: { 'Content-Type': 'application/json' } })
    )
  )
})

afterEach(() => {
  cleanup()
  client.clear()
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
})

test('shows the injected upstream baseline beside the current version', () => {
  renderWithStatus({
    version: 'v2026.12.09.1',
    upstream_version: 'v1.0.0-rc.51',
  })

  expect(screen.getByText('Current version')).toBeInTheDocument()
  expect(screen.getByText('v2026.12.09.1')).toBeInTheDocument()
  expect(screen.getByText('Upstream baseline')).toBeInTheDocument()
  expect(screen.getByText('v1.0.0-rc.51')).toBeInTheDocument()
})

test('falls back to Unknown when the build did not inject an upstream baseline', () => {
  renderWithStatus({ version: 'v2026.12.09.1', upstream_version: '  ' })

  const label = screen.getByText('Upstream baseline')
  expect(label.parentElement).toHaveTextContent('Unknown')
  expect(screen.queryByText('v1.0.0-rc.51')).not.toBeInTheDocument()
})
