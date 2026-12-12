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
import { createSectionRegistry } from '../utils/section-registry'
import { ChannelHealthSection } from './channel-health-section'
import type { RequestPolicySettings } from './defaults'
import { ResponseHeadersSection } from './response-headers-section'
import { RoutingPolicySection } from './routing-section'
import { TraceSection } from './trace/trace-section'
import { UpstreamErrorsSection } from './upstream-errors/upstream-errors-section'

const POLICY_SECTIONS = [
  {
    id: 'routing',
    titleKey: 'Sessions and retries',
    build: () => <RoutingPolicySection />,
  },
  // TokenFunc 二开：上游错误策略
  {
    id: 'upstream-errors',
    titleKey: 'Upstream errors',
    build: () => <UpstreamErrorsSection />,
  },
  {
    id: 'health',
    titleKey: 'Channel health',
    build: (settings: RequestPolicySettings) => (
      <ChannelHealthSection defaultValues={settings} />
    ),
  },
  {
    // tokenfunc 二开：上游响应头放行名单 + 响应体字段剥离
    id: 'response-headers',
    titleKey: 'Response headers and body',
    build: (settings: RequestPolicySettings) => (
      <ResponseHeadersSection defaultValues={settings} />
    ),
  },
  // TokenFunc 二开：上下游调用追踪（请求头、请求结构摘要、抓包任务）
  {
    id: 'trace',
    titleKey: 'Diagnostics and tracing',
    build: () => <TraceSection />,
  },
] as const

export type PolicySectionId = (typeof POLICY_SECTIONS)[number]['id']
const registry = createSectionRegistry<PolicySectionId, RequestPolicySettings>({
  sections: POLICY_SECTIONS,
  defaultSection: 'routing',
  basePath: '/system-settings/request-policies',
  urlStyle: 'path',
})
export const POLICY_SECTION_IDS = registry.sectionIds
export const getPolicySectionNavItems = registry.getSectionNavItems
export const getPolicySectionContent = registry.getSectionContent
export const getPolicySectionMeta = registry.getSectionMeta
