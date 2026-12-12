import { api } from '@/lib/api'
import { requireServerSuccess } from '@/lib/server-error-message'
import type { UpstreamErrorRule } from '@/lib/upstream-error-policy'

export type PolicyConfig = {
  options: Record<string, string>
  // TokenFunc 二开：内置上游错误识别表（只读）
  upstream_error_builtin_rules?: UpstreamErrorRule[]
}
export type PolicyDecision = { action: string; reason: string; source: string }
export type PolicyEvent = {
  attempt: number
  channel_id?: number
  group?: string
  rule?: string
  status?: number
  error_code?: string
  error_source?: string
  elapsed_ms: number
  decision: PolicyDecision
  health?: string
}
type Response<T> = { success: boolean; message?: string; data: T }
export async function getPolicyConfig() {
  const response = await api.get<Response<PolicyConfig>>(
    '/api/option/request_policy'
  )
  return requireServerSuccess(response.data).data
}
export async function savePolicyConfig(
  options: Record<string, string>,
  // TokenFunc 二开：编辑时看到的原值，后端发现已被他人修改时返回 409
  expected?: Record<string, string>
) {
  const response = await api.patch<Response<PolicyConfig>>(
    '/api/option/request_policy',
    expected ? { options, expected } : { options }
  )
  return requireServerSuccess(response.data).data
}

// TokenFunc 二开：抓包任务进度与整渠道抓取估算
export type DebugCaptureProgress = {
  count: number
  last_request_id: string
  last_at: number
  skipped: number
  dropped: number
}
export async function getDebugCaptureProgress() {
  const response = await api.get<
    Response<Record<string, DebugCaptureProgress>>
  >('/api/option/request_policy/debug_captures/progress')
  return requireServerSuccess(response.data).data
}
export type DebugCaptureTokenOption = {
  id: number
  name: string
  status: number
}
// 新建抓包任务时按用户列出其令牌（不含密钥）
export async function getDebugCaptureTokens(userId: number) {
  const response = await api.get<Response<DebugCaptureTokenOption[]>>(
    '/api/option/request_policy/debug_captures/tokens',
    { params: { user_id: userId } }
  )
  return requireServerSuccess(response.data).data
}
export async function getDebugCaptureEstimate(channelId: number) {
  const response = await api.get<Response<{ requests: number; users: number }>>(
    '/api/option/request_policy/debug_captures/estimate',
    { params: { channel_id: channelId } }
  )
  return requireServerSuccess(response.data).data
}
