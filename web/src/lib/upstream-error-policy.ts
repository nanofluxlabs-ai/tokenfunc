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
// TokenFunc 二开：上游错误策略的前端结构与 JSON 转换，请求策略分区与渠道覆盖弹窗共用

import { parseHttpStatusCodeRules } from '@/lib/http-status-code-rules'

export const UPSTREAM_ERROR_CATEGORIES = [
  'client_error',
  'provider_fault',
  'rate_limit',
  'content_policy',
  'unknown',
] as const
export type UpstreamErrorCategory = (typeof UPSTREAM_ERROR_CATEGORIES)[number]
export type UpstreamErrorRuleCategory = Exclude<
  UpstreamErrorCategory,
  'unknown'
>

// 规则只能归到这四类；unknown 是兜底，不能作为规则目标
export const UPSTREAM_ERROR_RULE_CATEGORIES: UpstreamErrorRuleCategory[] = [
  'client_error',
  'provider_fault',
  'rate_limit',
  'content_policy',
]

export const UPSTREAM_ERROR_MODES = ['off', 'observe', 'enforce'] as const
export type UpstreamErrorMode = (typeof UPSTREAM_ERROR_MODES)[number]

export type UpstreamErrorResponse = 'passthrough' | 'fallback'

export type UpstreamErrorRule = {
  name: string
  category: UpstreamErrorCategory
  source?: '' | 'transport' | 'upstream'
  status_codes?: string[]
  error_codes?: string[]
  keywords?: string[]
  message_regex?: string[]
  channel_types?: number[]
  cooldown?: boolean
  // 保留未知扩展字段，保存时原样带回
  [key: string]: unknown
}

export type UpstreamErrorAction = {
  retry: boolean
  response: UpstreamErrorResponse
  fallback_status?: number
}

export type UpstreamErrorActions = Partial<
  Record<UpstreamErrorCategory, UpstreamErrorAction>
>

export type UpstreamErrorOverride = {
  rules: UpstreamErrorRule[]
  actions: UpstreamErrorActions
}

// 与后端 DefaultUpstreamErrorActions 保持一致
export const DEFAULT_UPSTREAM_ERROR_ACTIONS: Record<
  UpstreamErrorCategory,
  UpstreamErrorAction
> = {
  client_error: { retry: false, response: 'passthrough' },
  provider_fault: { retry: true, response: 'fallback', fallback_status: 503 },
  rate_limit: { retry: true, response: 'fallback', fallback_status: 429 },
  content_policy: { retry: false, response: 'passthrough' },
  unknown: { retry: true, response: 'fallback', fallback_status: 503 },
}

function parseJson(raw: string | undefined | null): unknown {
  const text = (raw ?? '').trim()
  if (text === '' || text === 'null') return null
  return JSON.parse(text)
}

export function parseUpstreamErrorRules(
  raw: string | undefined | null
): UpstreamErrorRule[] {
  const value = parseJson(raw)
  if (value === null) return []
  if (!Array.isArray(value)) throw new Error('rules must be an array')
  return value as UpstreamErrorRule[]
}

export function parseUpstreamErrorActions(
  raw: string | undefined | null
): UpstreamErrorActions {
  const value = parseJson(raw)
  if (value === null) return {}
  if (typeof value !== 'object' || Array.isArray(value)) {
    throw new Error('actions must be an object')
  }
  return value as UpstreamErrorActions
}

// 全局动作表：缺的类别补默认值，表格总是五行
export function completeUpstreamErrorActions(
  actions: UpstreamErrorActions
): Record<UpstreamErrorCategory, UpstreamErrorAction> {
  return Object.fromEntries(
    UPSTREAM_ERROR_CATEGORIES.map((category) => [
      category,
      actions[category] ?? DEFAULT_UPSTREAM_ERROR_ACTIONS[category],
    ])
  ) as Record<UpstreamErrorCategory, UpstreamErrorAction>
}

export function parseUpstreamErrorOverride(
  raw: string | undefined | null
): UpstreamErrorOverride {
  const value = parseJson(raw)
  if (value === null) return { rules: [], actions: {} }
  if (typeof value !== 'object' || Array.isArray(value)) {
    throw new Error('override must be an object')
  }
  const record = value as Record<string, unknown>
  return {
    rules: Array.isArray(record.rules)
      ? (record.rules as UpstreamErrorRule[])
      : [],
    actions:
      record.actions && typeof record.actions === 'object'
        ? (record.actions as UpstreamErrorActions)
        : {},
  }
}

// 渠道覆盖序列化：空覆盖存空串，避免存一个无意义的 {}
export function serializeUpstreamErrorOverride(
  override: UpstreamErrorOverride
): string {
  const hasRules = override.rules.length > 0
  const hasActions = Object.keys(override.actions).length > 0
  if (!hasRules && !hasActions) return ''
  const payload: Record<string, unknown> = {}
  if (hasRules) payload.rules = override.rules
  if (hasActions) payload.actions = override.actions
  return JSON.stringify(payload, null, 2)
}

// 与后端校验一致的前端预校验，返回第一条问题（英文原文，调用方用 t() 翻译）
export function validateUpstreamErrorRule(rule: UpstreamErrorRule): string {
  if (!rule.name?.trim()) return 'Rule name is required'
  if (
    !UPSTREAM_ERROR_RULE_CATEGORIES.includes(
      rule.category as UpstreamErrorRuleCategory
    )
  ) {
    return 'Choose a category'
  }
  const statusCodes = (rule.status_codes ?? []).join(',')
  if (!parseHttpStatusCodeRules(statusCodes).ok) {
    return 'Invalid status code rules'
  }
  for (const pattern of rule.message_regex ?? []) {
    try {
      new RegExp(pattern)
    } catch {
      return 'Invalid regular expression'
    }
  }
  const conditions =
    (rule.status_codes?.length ?? 0) +
    (rule.error_codes?.length ?? 0) +
    (rule.keywords?.length ?? 0) +
    (rule.message_regex?.length ?? 0)
  if (conditions === 0 && !rule.source) {
    return 'Add at least one match condition'
  }
  return ''
}

export function validateUpstreamErrorAction(
  action: UpstreamErrorAction
): string {
  if (action.response === 'passthrough') return ''
  const status = action.fallback_status ?? 0
  if (status !== 0 && (status < 400 || status > 599)) {
    return 'Fallback status must be 0 or within 400-599'
  }
  return ''
}

// 把动作写成提交给后端的形状：passthrough 不带状态码
export function normalizeUpstreamErrorAction(
  action: UpstreamErrorAction
): UpstreamErrorAction {
  if (action.response === 'passthrough') {
    return { retry: action.retry, response: 'passthrough' }
  }
  return {
    retry: action.retry,
    response: 'fallback',
    fallback_status: action.fallback_status ?? 0,
  }
}
