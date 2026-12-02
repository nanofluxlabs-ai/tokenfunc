// TokenFunc 二开：/v1/models owned_by 别名表的纯函数。
// option 值是 {"<渠道类型>":"<对外名>"} 的 JSON 字符串，这里拆成可编辑的行再写回；
// 行级校验规则与后端 ValidateOwnedByAliasesJSON 保持一致（1-64 字符、不含空白与控制字符）。

export type OwnedByAliasRow = {
  /** 行的稳定标识：已有映射用渠道类型，新建行用临时 id */
  id: string
  channelType: number | null
  alias: string
}

export type OwnedByAliasError =
  | 'type_required'
  | 'alias_required'
  | 'alias_pattern'
  | 'duplicate'

export const OWNED_BY_ALIAS_MAX_LENGTH = 64

/** 与后端一致：不允许空白与控制字符 */
// eslint-disable-next-line no-control-regex
const INVALID_ALIAS_CHARS = /[\s\u0000-\u001f\u007f]/

let newRowCounter = 0

/** 新建行的临时 id，保证同一页面内唯一 */
export function createOwnedByAliasRowId(): string {
  newRowCounter += 1
  return `alias_new_${newRowCounter}`
}

/** 把 option JSON 解析成行；非法 JSON、非对象、非数字键一律忽略 */
export function parseOwnedByAliases(json: string): OwnedByAliasRow[] {
  if (!json || !json.trim()) return []
  let parsed: unknown
  try {
    parsed = JSON.parse(json)
  } catch {
    return []
  }
  if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) return []
  const rows: OwnedByAliasRow[] = []
  for (const [key, value] of Object.entries(parsed as Record<string, unknown>)) {
    const channelType = Number(key)
    if (!Number.isInteger(channelType) || channelType <= 0) continue
    if (typeof value !== 'string') continue
    rows.push({ id: `alias_type_${channelType}`, channelType, alias: value })
  }
  return rows
}

/** 只收完整且合法的行；没有行时输出 {} */
export function serializeOwnedByAliases(
  rows: readonly OwnedByAliasRow[]
): string {
  const result: Record<string, string> = {}
  for (const row of rows) {
    if (row.channelType === null) continue
    const alias = row.alias.trim()
    if (!alias) continue
    result[String(row.channelType)] = alias
  }
  return JSON.stringify(result, null, 2)
}

/** 校验一行；otherTypes 为同页其它行已选的渠道类型 */
export function validateOwnedByAliasRow(
  row: OwnedByAliasRow,
  otherTypes: readonly number[]
): OwnedByAliasError | null {
  if (row.channelType === null) return 'type_required'
  if (otherTypes.includes(row.channelType)) return 'duplicate'
  const alias = row.alias.trim()
  if (!alias) return 'alias_required'
  if (alias.length > OWNED_BY_ALIAS_MAX_LENGTH || INVALID_ALIAS_CHARS.test(alias)) {
    return 'alias_pattern'
  }
  return null
}
