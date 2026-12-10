import { describe, expect, it } from 'vitest'

import {
  completeUpstreamErrorActions,
  DEFAULT_UPSTREAM_ERROR_ACTIONS,
  normalizeUpstreamErrorAction,
  parseUpstreamErrorOverride,
  serializeUpstreamErrorOverride,
  type UpstreamErrorRule,
  validateUpstreamErrorAction,
  validateUpstreamErrorRule,
} from '../upstream-error-policy'

describe('upstream error override JSON', () => {
  it('round-trips rules with extension fields and actions', () => {
    const raw = JSON.stringify({
      rules: [
        {
          name: 'relay throttled',
          category: 'rate_limit',
          status_codes: ['403'],
          future_field: { kept: true },
        },
      ],
      actions: {
        rate_limit: { retry: true, response: 'fallback', fallback_status: 503 },
      },
    })
    const parsed = parseUpstreamErrorOverride(raw)
    expect(JSON.parse(serializeUpstreamErrorOverride(parsed))).toEqual(
      JSON.parse(raw)
    )
  })

  it('treats empty input as no override and serializes an empty override to an empty string', () => {
    for (const empty of ['', '  ', 'null']) {
      expect(parseUpstreamErrorOverride(empty)).toEqual({
        rules: [],
        actions: {},
      })
    }
    expect(serializeUpstreamErrorOverride({ rules: [], actions: {} })).toBe('')
  })

  it('rejects JSON that is not an object', () => {
    expect(() => parseUpstreamErrorOverride('[1]')).toThrow()
    expect(() => parseUpstreamErrorOverride('{bad')).toThrow()
  })
})

describe('upstream error validation', () => {
  it.each([
    [
      { name: '', category: 'client_error', status_codes: ['400'] },
      'Rule name is required',
    ],
    [
      { name: 'x', category: 'unknown', status_codes: ['400'] },
      'Choose a category',
    ],
    [
      { name: 'x', category: 'client_error', status_codes: ['700'] },
      'Invalid status code rules',
    ],
    [
      { name: 'x', category: 'client_error', message_regex: ['('] },
      'Invalid regular expression',
    ],
    [
      { name: 'x', category: 'client_error' },
      'Add at least one match condition',
    ],
    [{ name: 'x', category: 'provider_fault', source: 'transport' }, ''],
    [{ name: 'x', category: 'rate_limit', keywords: ['too many'] }, ''],
  ] as [UpstreamErrorRule, string][])('rule %j → %s', (rule, expected) => {
    expect(validateUpstreamErrorRule(rule)).toBe(expected)
  })

  it('accepts 0 or 400-599 as the fallback status', () => {
    expect(
      validateUpstreamErrorAction({
        retry: true,
        response: 'fallback',
        fallback_status: 0,
      })
    ).toBe('')
    expect(
      validateUpstreamErrorAction({
        retry: true,
        response: 'fallback',
        fallback_status: 503,
      })
    ).toBe('')
    expect(
      validateUpstreamErrorAction({
        retry: true,
        response: 'fallback',
        fallback_status: 200,
      })
    ).not.toBe('')
    expect(
      validateUpstreamErrorAction({
        retry: false,
        response: 'passthrough',
        fallback_status: 200,
      })
    ).toBe('')
  })

  it('drops the fallback status from passthrough actions and fills missing categories', () => {
    expect(
      normalizeUpstreamErrorAction({
        retry: false,
        response: 'passthrough',
        fallback_status: 503,
      })
    ).toEqual({ retry: false, response: 'passthrough' })
    const complete = completeUpstreamErrorActions({
      rate_limit: { retry: false, response: 'passthrough' },
    })
    expect(complete.rate_limit).toEqual({
      retry: false,
      response: 'passthrough',
    })
    expect(complete.provider_fault).toEqual(
      DEFAULT_UPSTREAM_ERROR_ACTIONS.provider_fault
    )
  })
})
