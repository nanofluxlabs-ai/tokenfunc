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
// TokenFunc 二开：上游错误分区的表单值 ↔ 请求策略扁平 option 转换
import {
  completeUpstreamErrorActions,
  normalizeUpstreamErrorAction,
  parseUpstreamErrorActions,
  parseUpstreamErrorRules,
  UPSTREAM_ERROR_CATEGORIES,
  UPSTREAM_ERROR_MODES,
  type UpstreamErrorActions,
  type UpstreamErrorCategory,
  type UpstreamErrorMode,
  type UpstreamErrorRule,
} from '@/lib/upstream-error-policy'

const PREFIX = 'tokenfunc_upstream_error_setting.'

export type UpstreamErrorFormValues = {
  mode: UpstreamErrorMode
  builtinRulesEnabled: boolean
  rules: UpstreamErrorRule[]
  actions: UpstreamErrorActions
  strictOverrideCategories: UpstreamErrorCategory[]
  cooldownEnabled: boolean
  cooldownThreshold: number
  cooldownWindowSeconds: number
  cooldownMinutes: number
}

export function upstreamErrorFormValues(
  options: Record<string, string>
): UpstreamErrorFormValues {
  const parseArray = <T>(raw: string | undefined): T[] => {
    try {
      const value: unknown = JSON.parse(raw || '[]')
      return Array.isArray(value) ? (value as T[]) : []
    } catch {
      return []
    }
  }
  let rules: UpstreamErrorRule[] = []
  let actions: UpstreamErrorActions = {}
  try {
    rules = parseUpstreamErrorRules(options[`${PREFIX}rules`])
  } catch {
    rules = []
  }
  try {
    actions = parseUpstreamErrorActions(options[`${PREFIX}actions`])
  } catch {
    actions = {}
  }
  const mode = options[`${PREFIX}mode`] as UpstreamErrorMode
  return {
    mode: UPSTREAM_ERROR_MODES.includes(mode) ? mode : 'off',
    builtinRulesEnabled: options[`${PREFIX}builtin_rules_enabled`] !== 'false',
    rules,
    actions: completeUpstreamErrorActions(actions),
    strictOverrideCategories: parseArray<UpstreamErrorCategory>(
      options[`${PREFIX}strict_override_categories`]
    ),
    cooldownEnabled: options[`${PREFIX}cooldown_enabled`] === 'true',
    cooldownThreshold: Number(options[`${PREFIX}cooldown_threshold`] || 3),
    cooldownWindowSeconds: Number(
      options[`${PREFIX}cooldown_window_seconds`] || 60
    ),
    cooldownMinutes: Number(options[`${PREFIX}cooldown_minutes`] || 5),
  }
}

export function upstreamErrorOptions(
  values: UpstreamErrorFormValues
): Record<string, string> {
  const actions = Object.fromEntries(
    UPSTREAM_ERROR_CATEGORIES.map((category) => [
      category,
      normalizeUpstreamErrorAction(
        completeUpstreamErrorActions(values.actions)[category]
      ),
    ])
  )
  return {
    [`${PREFIX}mode`]: values.mode,
    [`${PREFIX}builtin_rules_enabled`]: String(values.builtinRulesEnabled),
    [`${PREFIX}rules`]: JSON.stringify(values.rules),
    [`${PREFIX}actions`]: JSON.stringify(actions),
    [`${PREFIX}strict_override_categories`]: JSON.stringify(
      values.strictOverrideCategories
    ),
    [`${PREFIX}cooldown_enabled`]: String(values.cooldownEnabled),
    [`${PREFIX}cooldown_threshold`]: String(values.cooldownThreshold),
    [`${PREFIX}cooldown_window_seconds`]: String(values.cooldownWindowSeconds),
    [`${PREFIX}cooldown_minutes`]: String(values.cooldownMinutes),
  }
}

// JSON 字段按语义比较，避免空白差异被当成改动
export function sameUpstreamErrorOptionValue(
  key: string,
  next: string,
  previous: string | undefined
) {
  if (
    key.endsWith('rules') ||
    key.endsWith('actions') ||
    key.endsWith('categories')
  ) {
    try {
      return (
        JSON.stringify(JSON.parse(next)) ===
        JSON.stringify(JSON.parse(previous || 'null'))
      )
    } catch {
      return false
    }
  }
  return next === previous
}
