// TokenFunc 二开：owned_by 别名表 JSON ↔ 行 的纯函数回归
import { describe, expect, test } from 'vitest'

import {
  parseOwnedByAliases,
  serializeOwnedByAliases,
  validateOwnedByAliasRow,
  type OwnedByAliasRow,
} from '../lib/owned-by-aliases'

describe('parseOwnedByAliases', () => {
  test.each(['', '   ', '{}', '[]', 'not json', '"str"', 'null'])(
    'returns no rows for %j',
    (input) => {
      expect(parseOwnedByAliases(input)).toEqual([])
    }
  )

  test('turns each numeric key into a row and skips invalid entries', () => {
    const rows = parseOwnedByAliases(
      '{"59":"custom","60":"system","abc":"x","0":"y","7":12}'
    )
    expect(rows).toEqual([
      { id: 'alias_type_59', channelType: 59, alias: 'custom' },
      { id: 'alias_type_60', channelType: 60, alias: 'system' },
    ])
  })
})

describe('serializeOwnedByAliases', () => {
  test('outputs {} when there are no complete rows', () => {
    const rows: OwnedByAliasRow[] = [
      { id: 'a', channelType: null, alias: 'custom' },
      { id: 'b', channelType: 59, alias: '   ' },
    ]
    expect(serializeOwnedByAliases([])).toBe('{}')
    expect(serializeOwnedByAliases(rows)).toBe('{}')
  })

  test('keeps only complete rows and trims the alias', () => {
    const rows: OwnedByAliasRow[] = [
      { id: 'a', channelType: 59, alias: ' custom ' },
      { id: 'b', channelType: null, alias: 'ignored' },
      { id: 'c', channelType: 60, alias: 'system' },
    ]
    expect(JSON.parse(serializeOwnedByAliases(rows))).toEqual({
      '59': 'custom',
      '60': 'system',
    })
  })

  test('round-trips through parse without changes', () => {
    const json = serializeOwnedByAliases([
      { id: 'a', channelType: 59, alias: 'custom' },
    ])
    expect(serializeOwnedByAliases(parseOwnedByAliases(json))).toBe(json)
  })
})

describe('validateOwnedByAliasRow', () => {
  const row = (patch: Partial<OwnedByAliasRow>): OwnedByAliasRow => ({
    id: 'r',
    channelType: 59,
    alias: 'custom',
    ...patch,
  })

  test('accepts a complete unique row', () => {
    expect(validateOwnedByAliasRow(row({}), [60])).toBeNull()
  })

  test('reports a missing channel type before anything else', () => {
    expect(validateOwnedByAliasRow(row({ channelType: null, alias: '' }), [])).toBe(
      'type_required'
    )
  })

  test('reports a duplicate channel type', () => {
    expect(validateOwnedByAliasRow(row({}), [59])).toBe('duplicate')
  })

  test('reports an empty alias', () => {
    expect(validateOwnedByAliasRow(row({ alias: '   ' }), [])).toBe(
      'alias_required'
    )
  })

  test.each(['a b', 'a\tb', 'x'.repeat(65)])(
    'rejects alias %j that breaks the backend pattern',
    (alias) => {
      expect(validateOwnedByAliasRow(row({ alias }), [])).toBe('alias_pattern')
    }
  )

  test('accepts a 64 character alias', () => {
    expect(validateOwnedByAliasRow(row({ alias: 'x'.repeat(64) }), [])).toBeNull()
  })
})
