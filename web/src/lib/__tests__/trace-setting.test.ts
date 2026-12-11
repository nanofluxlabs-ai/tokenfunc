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
import { describe, expect, it } from 'vitest'

import {
  formatCaptureRemaining,
  invalidHeaderNames,
  normalizeHeaderList,
  parseDebugCaptures,
  parseTraceOverride,
  serializeTraceOverride,
} from '../trace-setting'

const NOW = 1_800_000_000

function task(fields: Record<string, unknown>) {
  return {
    id: 'cap-1',
    user_id: 22,
    reason: 'stop truncation',
    expires_at: NOW + 3600,
    ...fields,
  }
}

describe('parseDebugCaptures', () => {
  it('accepts a valid task and keeps optional estimate', () => {
    const result = parseDebugCaptures(
      JSON.stringify([
        task({
          channel_id: 34,
          user_id: 0,
          estimate: { requests: 9, users: 2 },
        }),
      ]),
      NOW
    )
    expect(result.issues).toEqual([])
    expect(result.captures[0]).toMatchObject({
      channel_id: 34,
      user_id: 0,
      token_id: 0,
      estimate: { requests: 9, users: 2 },
    })
  })

  it('reports structural problems per task with the backend rules', () => {
    const result = parseDebugCaptures(
      JSON.stringify([
        task({ id: 'bad id', user_id: 0, reason: ' ' }),
        task({ id: 'dup' }),
        task({ id: 'dup', token_id: -1 }),
      ])
    )
    expect(result.issues).toEqual([
      { index: 0, message: 'Task ID is invalid' },
      { index: 0, message: 'Select at least one of channel, user or token' },
      { index: 0, message: 'Reason is required (up to 200 characters)' },
      { index: 2, message: 'Task ID is duplicated' },
      { index: 2, message: 'Scope IDs must be non-negative integers' },
    ])
  })

  it('applies the save-time rules only when the current time is given', () => {
    const tooLong = JSON.stringify([task({ expires_at: NOW + 25 * 3600 })])
    expect(parseDebugCaptures(tooLong).issues).toEqual([])
    expect(parseDebugCaptures(tooLong, NOW).issues).toEqual([
      { index: 0, message: 'Validity must not exceed 24 hours' },
    ])

    const many = JSON.stringify(
      Array.from({ length: 21 }, (_, i) => task({ id: `t${i}` }))
    )
    expect(parseDebugCaptures(many, NOW).issues).toEqual([
      {
        index: -1,
        message: 'At most 20 capture tasks can be active at the same time',
      },
    ])
    // 已过期的任务不计入生效数，也不受 24 小时上限约束
    const expired = JSON.stringify([task({ expires_at: NOW - 10 })])
    expect(parseDebugCaptures(expired, NOW).issues).toEqual([])
  })

  it('rejects non-array JSON and broken JSON', () => {
    expect(parseDebugCaptures('{}').issues[0].message).toBe(
      'Capture tasks must be a JSON array'
    )
    expect(parseDebugCaptures('[').issues[0].message).toBe('Invalid JSON')
    expect(parseDebugCaptures('').captures).toEqual([])
  })
})

describe('header lists', () => {
  it('normalizes separators, comments and case-insensitive duplicates', () => {
    expect(normalizeHeaderList('X-A, x-a\n# note\n\nX-B')).toBe('X-A\nX-B')
  })

  it('allows a trailing wildcard only where wildcards are supported', () => {
    expect(invalidHeaderNames('X-Stainless-*\nUser Agent', true)).toEqual([
      'User Agent',
    ])
    expect(invalidHeaderNames('X-Request-*', false)).toEqual(['X-Request-*'])
  })
})

describe('trace override', () => {
  it('serializes inherit-everything as an empty string', () => {
    expect(serializeTraceOverride({ upstream_request_id_headers: [] })).toBe('')
    expect(
      serializeTraceOverride({
        upstream_request_id_headers: ['Cf-Ray'],
        skeleton_mode: 'all',
      })
    ).toBe('{"upstream_request_id_headers":["Cf-Ray"],"skeleton_mode":"all"}')
  })

  it('returns null for invalid JSON so the editor can offer a reset', () => {
    expect(parseTraceOverride('{bad')).toBeNull()
    expect(parseTraceOverride('')).toEqual({})
    expect(parseTraceOverride('{"skeleton_mode":"sometimes"}')).toEqual({})
  })
})

describe('formatCaptureRemaining', () => {
  it('shows a fresh one-hour task as 1h rather than adding a phantom minute', () => {
    expect(formatCaptureRemaining(NOW + 3600, NOW)).toBe('1h')
    expect(formatCaptureRemaining(NOW + 3605, NOW)).toBe('1h')
    expect(formatCaptureRemaining(NOW + 3900, NOW)).toBe('1h 5m')
  })

  it('rounds the last minute up and reports expiry as null', () => {
    expect(formatCaptureRemaining(NOW + 59, NOW)).toBe('1m')
    expect(formatCaptureRemaining(NOW + 720, NOW)).toBe('12m')
    expect(formatCaptureRemaining(NOW, NOW)).toBeNull()
  })
})
