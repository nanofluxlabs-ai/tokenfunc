import {
  focusManager,
  onlineManager,
  QueryClientProvider,
  type QueryClient,
} from '@tanstack/react-query'
import { cleanup, renderHook, waitFor } from '@testing-library/react'
import type { ReactNode } from 'react'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'

import { api } from '@/lib/api'
import { createAppQueryClient } from '@/lib/query-client'
import { ROLE } from '@/lib/roles'
import { STATUS_QUERY_KEY } from '@/lib/status-query'
import { useAuthStore } from '@/stores/auth-store'

import { useSystemUpdateStore } from '../store'
import { useSystemUpdate } from '../use-system-update'

// 二开：更新检查的比较基准是 /api/status 的 upstream_version（同步到的上游 rc 基线），不是自家 v2026.x 版本号

let client: QueryClient

function Wrapper(props: { children: ReactNode }) {
  return (
    <QueryClientProvider client={client}>{props.children}</QueryClientProvider>
  )
}

function arrange(status: Record<string, string>, latestTag: string) {
  client.setQueryData(STATUS_QUERY_KEY, status)
  vi.spyOn(api, 'get').mockResolvedValue({
    data: { success: true, data: status },
  })
  vi.stubGlobal(
    'fetch',
    vi.fn(
      async () =>
        new Response(
          JSON.stringify([
            {
              tag_name: latestTag,
              draft: false,
              prerelease: true,
              published_at: '2026-11-28T00:00:00Z',
              body: '',
            },
          ]),
          { headers: { 'Content-Type': 'application/json' } }
        )
    )
  )
  return renderHook(useSystemUpdate, { wrapper: Wrapper })
}

beforeEach(() => {
  localStorage.clear()
  useSystemUpdateStore.setState({ snapshot: null })
  useAuthStore
    .getState()
    .auth.setUser({ id: 1, username: 'admin', role: ROLE.ADMIN })
  focusManager.setFocused(true)
  onlineManager.setOnline(true)
  client = createAppQueryClient()
})

afterEach(() => {
  cleanup()
  client.clear()
  useSystemUpdateStore.setState({ snapshot: null })
  useAuthStore.getState().auth.reset()
  localStorage.clear()
  focusManager.setFocused(undefined)
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
})

test('compares the upstream baseline with the latest upstream release and reports an update', async () => {
  const hook = arrange(
    { version: 'v2026.12.09.1', upstream_version: 'v1.0.0-rc.51' },
    'v1.0.0-rc.52'
  )

  await waitFor(() => expect(hook.result.current.release).not.toBeNull())
  expect(hook.result.current.currentVersion).toBe('v1.0.0-rc.51')
  expect(hook.result.current.hasUpdate).toBe(true)
  expect(hook.result.current.shouldNotify).toBe(true)
})

test('reports no update when the upstream baseline already equals the latest release', async () => {
  const hook = arrange(
    { version: 'v2026.12.09.1', upstream_version: 'v1.0.0-rc.52' },
    'v1.0.0-rc.52'
  )

  await waitFor(() => expect(hook.result.current.release).not.toBeNull())
  expect(hook.result.current.comparison).toBe(0)
  expect(hook.result.current.hasUpdate).toBe(false)
})

test('falls back to the own version when no upstream baseline was injected', async () => {
  const hook = arrange(
    { version: 'v1.0.0-rc.35', upstream_version: '' },
    'v1.0.0-rc.36'
  )

  await waitFor(() => expect(hook.result.current.release).not.toBeNull())
  expect(hook.result.current.currentVersion).toBe('v1.0.0-rc.35')
  expect(hook.result.current.hasUpdate).toBe(true)
})
