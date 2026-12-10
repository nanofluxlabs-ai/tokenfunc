import { describe, expect, test } from 'vitest'

import {
  createResponseHeaderRule,
  parseResponseHeaderRules,
  serializeResponseHeaderRules,
  validateResponseHeaderRules,
} from '../response-header-rules'

describe('response header rules', () => {
  test('parses every rule kind and round-trips through serialize', () => {
    const json = JSON.stringify({
      'X-Vendor-Id': true,
      'cache-control': false,
      'X-Request-Id': '{request_id}',
      're:^anthropic-ratelimit-.*$': true,
      '*': 'ignored-rewrite',
    })
    const { rules, error } = parseResponseHeaderRules(json)
    expect(error).toBeNull()
    expect(rules.map(({ id: _id, ...rest }) => rest)).toEqual([
      { match: 'name', pattern: 'X-Vendor-Id', action: 'allow', value: '' },
      { match: 'name', pattern: 'cache-control', action: 'remove', value: '' },
      {
        match: 'name',
        pattern: 'X-Request-Id',
        action: 'rewrite',
        value: '{request_id}',
      },
      {
        match: 'regex',
        pattern: '^anthropic-ratelimit-.*$',
        action: 'allow',
        value: '',
      },
      { match: 'all', pattern: '', action: 'allow', value: '' },
    ])
    expect(JSON.parse(serializeResponseHeaderRules(rules))).toEqual({
      'X-Vendor-Id': true,
      'cache-control': false,
      'X-Request-Id': '{request_id}',
      're:^anthropic-ratelimit-.*$': true,
      '*': true,
    })
  })

  test('empty input and blank rows serialize to an empty string', () => {
    expect(parseResponseHeaderRules('   ')).toEqual({ rules: [], error: null })
    expect(serializeResponseHeaderRules([createResponseHeaderRule()])).toBe('')
  })

  test('reports invalid JSON and non-object JSON', () => {
    expect(parseResponseHeaderRules('{').error).toBe('invalid_json')
    expect(parseResponseHeaderRules('[1]').error).toBe('not_object')
  })

  test('validation catches missing names, bad regex and empty rewrite values', () => {
    const rules = [
      createResponseHeaderRule({ match: 'name', pattern: '' }),
      createResponseHeaderRule({ match: 'regex', pattern: '^(x-' }),
      createResponseHeaderRule({
        match: 'name',
        pattern: 'X-Id',
        action: 'rewrite',
        value: ' ',
      }),
      createResponseHeaderRule({ match: 'all' }),
    ]
    expect(validateResponseHeaderRules(rules).map((i) => i.code)).toEqual([
      'pattern_required',
      'invalid_regex',
      'value_required',
    ])
  })
})
