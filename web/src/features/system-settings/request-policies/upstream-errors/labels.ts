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
// TokenFunc 二开：上游错误策略的类别、模式文案（t 字面量便于 i18n 扫描）
import type { TFunction } from 'i18next'

import type {
  UpstreamErrorCategory,
  UpstreamErrorMode,
} from '@/lib/upstream-error-policy'

export function upstreamErrorCategoryLabel(
  t: TFunction,
  category: UpstreamErrorCategory
): string {
  switch (category) {
    case 'client_error':
      return t('Client error')
    case 'provider_fault':
      return t('Provider fault')
    case 'rate_limit':
      return t('Rate limited')
    case 'content_policy':
      return t('Content policy')
    default:
      return t('Unknown')
  }
}

export function upstreamErrorCategoryDescription(
  t: TFunction,
  category: UpstreamErrorCategory
): string {
  switch (category) {
    case 'client_error':
      return t(
        'The request itself is invalid, such as bad parameters or an oversized context.'
      )
    case 'provider_fault':
      return t(
        'The channel itself failed: balance, credentials, banned account, missing model or upstream 5xx.'
      )
    case 'rate_limit':
      return t('The upstream is rate limited or overloaded.')
    case 'content_policy':
      return t('The upstream content safety policy rejected the request.')
    default:
      return t('No rule matched; handled like a provider fault.')
  }
}

export function upstreamErrorModeLabel(
  t: TFunction,
  mode: UpstreamErrorMode
): string {
  switch (mode) {
    case 'observe':
      return t('Observe only')
    case 'enforce':
      return t('Enforce')
    default:
      return t('Off')
  }
}

export function upstreamErrorModeDescription(
  t: TFunction,
  mode: UpstreamErrorMode
): string {
  switch (mode) {
    case 'observe':
      return t(
        'Classify errors into the logs without changing retries or responses.'
      )
    case 'enforce':
      return t('Retry, rewrite responses and cool down channels by category.')
    default:
      return t('Upstream errors are passed through as before.')
  }
}
