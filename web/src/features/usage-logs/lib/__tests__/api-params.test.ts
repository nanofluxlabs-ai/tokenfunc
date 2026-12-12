import { describe, expect, test } from 'vitest'

import { buildApiParams } from '../utils'

// TokenFunc：按请求 ID / 上游请求 ID 查日志时不叠加时间范围，跨天的请求也能搜到
describe('usage log api params by request id', () => {
  const base = { page: 1, pageSize: 20, isAdmin: true }

  test('adds the default time range when no request id is given', () => {
    const params = buildApiParams({ ...base, searchParams: {} })
    expect(params.start_timestamp).toEqual(expect.any(Number))
    expect(params.end_timestamp).toEqual(expect.any(Number))
  })

  test('drops the time range when a request id is given', () => {
    const params = buildApiParams({
      ...base,
      searchParams: { requestId: 'rid-1', startTime: 1_700_000_000_000 },
    })
    expect(params.request_id).toBe('rid-1')
    expect(params.start_timestamp).toBeUndefined()
    expect(params.end_timestamp).toBeUndefined()
  })

  test('drops the time range when an upstream request id is given', () => {
    const params = buildApiParams({
      ...base,
      searchParams: { upstreamRequestId: 'up-1', endTime: 1_700_000_000_000 },
    })
    expect(params.upstream_request_id).toBe('up-1')
    expect(params.start_timestamp).toBeUndefined()
    expect(params.end_timestamp).toBeUndefined()
  })
})
