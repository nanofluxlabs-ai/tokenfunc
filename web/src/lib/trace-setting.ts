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
// TokenFunc 二开：调用追踪（诊断与追踪）的前端结构、校验与 JSON 转换。
// 校验规则与后端 setting/trace_setting 一致：结构规则 + 保存时的时间规则（有效期 ≤ 24h、生效 ≤ 20 个）。

export const TRACE_OPTION_KEYS = {
  upstreamRequestIdHeaders: 'trace_setting.upstream_request_id_headers',
  requestHeaderAllowlist: 'trace_setting.request_header_allowlist',
  upstreamResponseHeaderAllowlist:
    'trace_setting.upstream_response_header_allowlist',
  recordUpstreamHeaderNames: 'trace_setting.record_upstream_header_names',
  skeletonMode: 'trace_setting.skeleton_mode',
  debugCaptures: 'trace_setting.debug_captures',
} as const

// 与后端 trace_setting.DefaultUpstreamRequestIDHeaders / DefaultRequestHeaderAllowlist 一致
export const DEFAULT_UPSTREAM_REQUEST_ID_HEADERS = [
  'X-Oneapi-Request-Id',
  'X-Request-Id',
  'Request-Id',
  'X-Trace-Id',
].join('\n')
export const DEFAULT_REQUEST_HEADER_ALLOWLIST = [
  'User-Agent',
  'Anthropic-Beta',
  'Anthropic-Version',
  'OpenAI-Beta',
  'X-Stainless-*',
].join('\n')

export const SKELETON_MODES = ['off', 'errors', 'all'] as const
export type SkeletonMode = (typeof SKELETON_MODES)[number]

export const MAX_CAPTURE_TTL_SECONDS = 24 * 3600
export const MAX_ACTIVE_CAPTURES = 20
export const MAX_CAPTURE_REASON = 200
export const CAPTURE_TTL_PRESETS_HOURS = [1, 4, 12, 24] as const

// 头名只允许字母、数字与 - _ .；allowWildcard 时允许末尾一个 *
const HEADER_NAME = /^[A-Za-z0-9._-]+$/
const CAPTURE_ID = /^[A-Za-z0-9_-]{1,64}$/

/** 规范化头名列表：按换行与逗号切分、去空白与空行、去重（不区分大小写，保留首次出现） */
export function normalizeHeaderList(text: string): string {
  const seen = new Set<string>()
  const names: string[] = []
  for (const item of text.split(/[\n,]/)) {
    const name = item.trim()
    if (!name || name.startsWith('#') || seen.has(name.toLowerCase())) continue
    seen.add(name.toLowerCase())
    names.push(name)
  }
  return names.join('\n')
}

/** 返回不合法的头名 */
export function invalidHeaderNames(
  text: string,
  allowWildcard: boolean
): string[] {
  return normalizeHeaderList(text)
    .split('\n')
    .filter((name) => {
      if (!name) return false
      const check =
        allowWildcard && name.endsWith('*') ? name.slice(0, -1) : name
      return !HEADER_NAME.test(check)
    })
}

export type DebugCaptureEstimate = { requests: number; users: number }

export type DebugCapture = {
  id: string
  channel_id: number
  user_id: number
  token_id: number
  reason: string
  created_by: number
  created_at: number
  expires_at: number
  estimate?: DebugCaptureEstimate
}

export function isChannelOnlyCapture(capture: DebugCapture): boolean {
  return capture.channel_id > 0 && !capture.user_id && !capture.token_id
}

export function isCaptureActive(capture: DebugCapture, nowSeconds: number) {
  return capture.expires_at > nowSeconds
}

/** 剩余时间：1h / 1h 5m / 12m（不足一分钟按 1m 显示）；已过期返回 null */
export function formatCaptureRemaining(
  expiresAt: number,
  nowSeconds: number
): string | null {
  const seconds = expiresAt - nowSeconds
  if (seconds <= 0) return null
  const hours = Math.floor(seconds / 3600)
  const minutes = Math.floor((seconds % 3600) / 60)
  if (hours > 0) return minutes > 0 ? `${hours}h ${minutes}m` : `${hours}h`
  return `${Math.max(1, minutes)}m`
}

export type CaptureIssue = { index: number; message: string }

function asNonNegativeInt(value: unknown): number | null {
  if (value === undefined || value === null) return 0
  if (typeof value !== 'number' || !Number.isInteger(value) || value < 0) {
    return null
  }
  return value
}

/**
 * 解析并校验抓包任务 JSON。message 是 i18n 键（调用方用 t() 渲染），index 从 0 开始，-1 表示整体错误。
 * nowSeconds 给定时额外做保存时的时间规则（与后端 PrepareDebugCapturesForSave 一致，已过期的任务不计入生效数）。
 */
export function parseDebugCaptures(
  text: string,
  nowSeconds?: number
): { captures: DebugCapture[]; issues: CaptureIssue[] } {
  const trimmed = text.trim()
  if (!trimmed || trimmed === 'null') return { captures: [], issues: [] }
  let raw: unknown
  try {
    raw = JSON.parse(trimmed)
  } catch {
    return { captures: [], issues: [{ index: -1, message: 'Invalid JSON' }] }
  }
  if (!Array.isArray(raw)) {
    return {
      captures: [],
      issues: [{ index: -1, message: 'Capture tasks must be a JSON array' }],
    }
  }
  const issues: CaptureIssue[] = []
  const captures: DebugCapture[] = []
  const seen = new Set<string>()
  raw.forEach((item: unknown, index) => {
    if (!item || typeof item !== 'object' || Array.isArray(item)) {
      issues.push({ index, message: 'Each task must be a JSON object' })
      return
    }
    const record = item as Record<string, unknown>
    const id = typeof record.id === 'string' ? record.id : ''
    const channelId = asNonNegativeInt(record.channel_id)
    const userId = asNonNegativeInt(record.user_id)
    const tokenId = asNonNegativeInt(record.token_id)
    const reason = typeof record.reason === 'string' ? record.reason.trim() : ''
    const expiresAt = asNonNegativeInt(record.expires_at)
    if (!CAPTURE_ID.test(id)) {
      issues.push({ index, message: 'Task ID is invalid' })
    } else if (seen.has(id)) {
      issues.push({ index, message: 'Task ID is duplicated' })
    }
    seen.add(id)
    if (channelId === null || userId === null || tokenId === null) {
      issues.push({ index, message: 'Scope IDs must be non-negative integers' })
    } else if (!channelId && !userId && !tokenId) {
      issues.push({
        index,
        message: 'Select at least one of channel, user or token',
      })
    }
    if (!reason || [...reason].length > MAX_CAPTURE_REASON) {
      issues.push({
        index,
        message: 'Reason is required (up to 200 characters)',
      })
    }
    if (!expiresAt) {
      issues.push({ index, message: 'Expiry time is required' })
    } else if (
      nowSeconds !== undefined &&
      expiresAt > nowSeconds &&
      expiresAt > nowSeconds + MAX_CAPTURE_TTL_SECONDS + 60
    ) {
      issues.push({ index, message: 'Validity must not exceed 24 hours' })
    }
    const estimate = record.estimate as DebugCaptureEstimate | undefined
    captures.push({
      id,
      channel_id: channelId ?? 0,
      user_id: userId ?? 0,
      token_id: tokenId ?? 0,
      reason,
      created_by: asNonNegativeInt(record.created_by) ?? 0,
      created_at: asNonNegativeInt(record.created_at) ?? 0,
      expires_at: expiresAt ?? 0,
      ...(estimate ? { estimate } : {}),
    })
  })
  if (nowSeconds !== undefined) {
    const active = captures.filter((capture) =>
      isCaptureActive(capture, nowSeconds)
    ).length
    if (active > MAX_ACTIVE_CAPTURES) {
      issues.push({
        index: -1,
        message: 'At most 20 capture tasks can be active at the same time',
      })
    }
  }
  return { captures, issues }
}

export function serializeDebugCaptures(captures: DebugCapture[]): string {
  return JSON.stringify(captures, null, 2)
}

/** 生成任务 ID：cap- + 时间戳 36 进制 + 随机后缀 */
export function newCaptureId(nowMs: number): string {
  const random = Math.floor(Math.random() * 36 ** 4)
    .toString(36)
    .padStart(4, '0')
  return `cap-${nowMs.toString(36)}-${random}`
}

export type TraceOverride = {
  upstream_request_id_headers?: string[]
  skeleton_mode?: SkeletonMode
}

/** 解析渠道 trace_override；不合法时返回 null（调用方提示并保留原文） */
export function parseTraceOverride(text: string): TraceOverride | null {
  const trimmed = text.trim()
  if (!trimmed || trimmed === 'null') return {}
  try {
    const raw = JSON.parse(trimmed) as unknown
    if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return null
    const record = raw as Record<string, unknown>
    const out: TraceOverride = {}
    if (Array.isArray(record.upstream_request_id_headers)) {
      out.upstream_request_id_headers = record.upstream_request_id_headers
        .filter((name): name is string => typeof name === 'string')
        .map((name) => name.trim())
        .filter(Boolean)
    }
    if (
      typeof record.skeleton_mode === 'string' &&
      (SKELETON_MODES as readonly string[]).includes(record.skeleton_mode)
    ) {
      out.skeleton_mode = record.skeleton_mode as SkeletonMode
    }
    return out
  } catch {
    return null
  }
}

/** 序列化渠道 trace_override；全部继承时返回空串（后端视为未配置） */
export function serializeTraceOverride(override: TraceOverride): string {
  const out: TraceOverride = {}
  if (override.upstream_request_id_headers?.length) {
    out.upstream_request_id_headers = override.upstream_request_id_headers
  }
  if (override.skeleton_mode) out.skeleton_mode = override.skeleton_mode
  return Object.keys(out).length === 0 ? '' : JSON.stringify(out)
}
