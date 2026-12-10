// 渠道 response_header_override 的 JSON ↔ 可视化规则行互转。
// 后端语义见 service/response_header.go：key 为头名 / re:正则 / *，
// 值 true 放行、false / null / 空串删除、字符串改写（仅精确头名支持改写）。

export type ResponseHeaderRuleMatch = 'name' | 'regex' | 'all'
export type ResponseHeaderRuleAction = 'allow' | 'remove' | 'rewrite'

export type ResponseHeaderRule = {
  id: string
  match: ResponseHeaderRuleMatch
  pattern: string
  action: ResponseHeaderRuleAction
  value: string
}

const REGEX_PREFIXES = ['re:', 'regex:']

let ruleSeq = 0
export function createResponseHeaderRule(
  overrides: Partial<Omit<ResponseHeaderRule, 'id'>> = {}
): ResponseHeaderRule {
  ruleSeq += 1
  return {
    id: `rh-${Date.now().toString(36)}-${ruleSeq}`,
    match: 'name',
    pattern: '',
    action: 'allow',
    value: '',
    ...overrides,
  }
}

function actionFromValue(
  raw: unknown
): Pick<ResponseHeaderRule, 'action' | 'value'> {
  if (raw === true) return { action: 'allow', value: '' }
  if (raw === false || raw === null || raw === undefined) {
    return { action: 'remove', value: '' }
  }
  if (typeof raw === 'string') {
    const trimmed = raw.trim()
    return trimmed
      ? { action: 'rewrite', value: trimmed }
      : { action: 'remove', value: '' }
  }
  return { action: 'rewrite', value: String(raw) }
}

/** 把保存的 JSON 字符串解析成规则行；空串视为无规则。 */
export function parseResponseHeaderRules(json: string): {
  rules: ResponseHeaderRule[]
  error: string | null
} {
  const trimmed = json.trim()
  if (!trimmed) return { rules: [], error: null }
  let parsed: unknown
  try {
    parsed = JSON.parse(trimmed)
  } catch {
    return { rules: [], error: 'invalid_json' }
  }
  if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) {
    return { rules: [], error: 'not_object' }
  }
  const rules: ResponseHeaderRule[] = []
  for (const [rawKey, rawValue] of Object.entries(parsed)) {
    const key = rawKey.trim()
    if (!key) continue
    const lower = key.toLowerCase()
    const { action, value } = actionFromValue(rawValue)
    if (lower === '*') {
      rules.push(
        createResponseHeaderRule({
          match: 'all',
          pattern: '',
          // 通配与正则不支持改写，按放行处理
          action: action === 'rewrite' ? 'allow' : action,
          value: '',
        })
      )
      continue
    }
    const prefix = REGEX_PREFIXES.find((p) => lower.startsWith(p))
    if (prefix) {
      rules.push(
        createResponseHeaderRule({
          match: 'regex',
          pattern: key.slice(prefix.length).trim(),
          action: action === 'rewrite' ? 'allow' : action,
          value: '',
        })
      )
      continue
    }
    rules.push(
      createResponseHeaderRule({ match: 'name', pattern: key, action, value })
    )
  }
  return { rules, error: null }
}

/** 规则行序列化成保存用的 JSON；没有有效规则时返回空串（表示清空）。 */
export function serializeResponseHeaderRules(
  rules: ResponseHeaderRule[]
): string {
  const output: Record<string, boolean | string> = {}
  for (const rule of rules) {
    let key: string
    if (rule.match === 'all') {
      key = '*'
    } else {
      const pattern = rule.pattern.trim()
      if (!pattern) continue
      key = rule.match === 'regex' ? `re:${pattern}` : pattern
    }
    if (rule.action === 'rewrite' && rule.match === 'name') {
      output[key] = rule.value.trim()
    } else {
      output[key] = rule.action !== 'remove'
    }
  }
  return Object.keys(output).length > 0 ? JSON.stringify(output, null, 2) : ''
}

export type ResponseHeaderRuleIssue =
  | { code: 'pattern_required'; ruleId: string }
  | { code: 'invalid_regex'; ruleId: string; pattern: string }
  | { code: 'value_required'; ruleId: string }

/** 保存前校验：头名 / 正则必填，正则要能编译，改写必须有值。 */
export function validateResponseHeaderRules(
  rules: ResponseHeaderRule[]
): ResponseHeaderRuleIssue[] {
  const issues: ResponseHeaderRuleIssue[] = []
  for (const rule of rules) {
    const pattern = rule.pattern.trim()
    if (rule.match !== 'all' && !pattern) {
      issues.push({ code: 'pattern_required', ruleId: rule.id })
      continue
    }
    if (rule.match === 'regex') {
      try {
        new RegExp(pattern, 'i')
      } catch {
        issues.push({ code: 'invalid_regex', ruleId: rule.id, pattern })
      }
    }
    if (
      rule.match === 'name' &&
      rule.action === 'rewrite' &&
      !rule.value.trim()
    ) {
      issues.push({ code: 'value_required', ruleId: rule.id })
    }
  }
  return issues
}
