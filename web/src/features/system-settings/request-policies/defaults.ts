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
import { DEFAULT_UPSTREAM_REQUEST_ID_HEADERS } from '@/lib/trace-setting'

import type { ChannelAffinitySettings } from '../general/channel-affinity/types'

export type RetrySettings = {
  RetryTimes: number
  AutomaticRetryStatusCodes: string
}
export type HealthSettings = {
  ChannelDisableThreshold: string
  AutomaticDisableChannelEnabled: boolean
  AutomaticEnableChannelEnabled: boolean
  AutomaticDisableKeywords: string
  AutomaticDisableStatusCodes: string
  'monitor_setting.auto_test_channel_enabled': boolean
  'monitor_setting.auto_test_channel_minutes': number
  'monitor_setting.channel_test_concurrency': number
  'monitor_setting.channel_test_mode':
    | 'scheduled_all'
    | 'auto_ban_only'
    | 'passive_recovery'
  // TokenFunc 二开：外部渠道接口探测与推理判定阈值（推理探测并入定时测试）
  'monitor_setting.external_channel_fast_probe_enabled': boolean
  'monitor_setting.external_channel_fast_probe_seconds': number
  'monitor_setting.external_channel_fast_probe_fail_threshold': number
  'monitor_setting.external_channel_fast_probe_recover_threshold': number
  'monitor_setting.external_channel_inference_fail_threshold': number
  'monitor_setting.external_channel_inference_recover_threshold': number
  // 模型级屏蔽与升级
  'monitor_setting.external_channel_model_health_enabled': boolean
  'monitor_setting.external_channel_model_fail_threshold': number
  'monitor_setting.external_channel_model_reprobes_per_round': number
  'monitor_setting.external_channel_escalate_failed_models': number
  'monitor_setting.external_channel_escalate_window_seconds': number
}
// TokenFunc 二开：上游响应头默认放行名单（与后端 setting/response_header_setting.DefaultAllowlist 一致）
export const DEFAULT_RESPONSE_HEADER_ALLOWLIST = [
  'Content-Type',
  'Content-Encoding',
  'Content-Language',
  'Content-Disposition',
  'Content-Range',
  'Accept-Ranges',
  'Cache-Control',
  'Expires',
  'Pragma',
  'ETag',
  'Last-Modified',
  'Retry-After',
  'Vary',
  'X-Reasoning-Included',
  'X-Codex-Turn-State',
].join('\n')
export type ResponseHeaderSettings = {
  'response_header_setting.filter_enabled': boolean
  'response_header_setting.default_allowlist': string
}
// TokenFunc 二开：响应体剥离名单（与后端 setting/response_body_setting.DefaultStripFields 一致）
export const DEFAULT_RESPONSE_BODY_STRIP_FIELDS = [
  '**.billing_usage',
  '**.usage_semantic',
  '**.usage_source',
  '**.usage.cost',
  'routing',
  '**.usage.latency_checkpoint',
].join('\n')
export type ResponseBodySettings = {
  'response_body_setting.filter_enabled': boolean
  'response_body_setting.strip_fields': string
  'response_body_setting.restore_model_name': boolean
  'response_body_setting.replace_response_id': boolean
}
// TokenFunc 二开：上游请求 ID 头名（与「响应头与响应体」页一起维护），其余追踪选项在「诊断与追踪」页
export type TraceHeaderSettings = {
  'trace_setting.upstream_request_id_headers': string
}
export type RequestPolicySettings = RetrySettings &
  HealthSettings &
  ResponseHeaderSettings &
  ResponseBodySettings &
  TraceHeaderSettings &
  Pick<ChannelAffinitySettings, keyof ChannelAffinitySettings>

export const defaultRequestPolicySettings: RequestPolicySettings = {
  RetryTimes: 0,
  AutomaticRetryStatusCodes:
    '100-199,300-399,401-407,409-499,500-503,505-523,525-599',
  ChannelDisableThreshold: '',
  AutomaticDisableChannelEnabled: false,
  AutomaticEnableChannelEnabled: false,
  AutomaticDisableKeywords: '',
  AutomaticDisableStatusCodes: '401',
  'monitor_setting.auto_test_channel_enabled': false,
  'monitor_setting.auto_test_channel_minutes': 10,
  'monitor_setting.channel_test_concurrency': 1,
  'monitor_setting.channel_test_mode': 'scheduled_all',
  'monitor_setting.external_channel_fast_probe_enabled': false,
  'monitor_setting.external_channel_fast_probe_seconds': 30,
  'monitor_setting.external_channel_fast_probe_fail_threshold': 3,
  'monitor_setting.external_channel_fast_probe_recover_threshold': 2,
  'monitor_setting.external_channel_inference_fail_threshold': 2,
  'monitor_setting.external_channel_inference_recover_threshold': 1,
  'monitor_setting.external_channel_model_health_enabled': true,
  'monitor_setting.external_channel_model_fail_threshold': 2,
  'monitor_setting.external_channel_model_reprobes_per_round': 10,
  'monitor_setting.external_channel_escalate_failed_models': 3,
  'monitor_setting.external_channel_escalate_window_seconds': 600,
  'channel_affinity_setting.enabled': false,
  'channel_affinity_setting.session_mode': '',
  'channel_affinity_setting.switch_on_success': true,
  'channel_affinity_setting.keep_on_channel_disabled': false,
  'channel_affinity_setting.max_entries': 100000,
  'channel_affinity_setting.default_ttl_seconds': 3600,
  'channel_affinity_setting.rules': '[]',
  'response_header_setting.filter_enabled': true,
  'response_header_setting.default_allowlist':
    DEFAULT_RESPONSE_HEADER_ALLOWLIST,
  'response_body_setting.filter_enabled': true,
  'response_body_setting.strip_fields': DEFAULT_RESPONSE_BODY_STRIP_FIELDS,
  'response_body_setting.restore_model_name': true,
  'response_body_setting.replace_response_id': false,
  'trace_setting.upstream_request_id_headers':
    DEFAULT_UPSTREAM_REQUEST_ID_HEADERS,
}
