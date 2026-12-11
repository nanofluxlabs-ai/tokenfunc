// tokenfunc 二开：调用日志详情的「计费过程」，按结算时记录的计费 token 与表达式单价逐项还原算式
import { useTranslation } from 'react-i18next'

import { BILLING_PRICING_VARS } from '@/features/pricing/lib/billing-expr'
import {
  getCachePriceLabels,
  getTierCachePricingMode,
} from '@/features/pricing/lib/cache-pricing'
import {
  formatBillingCurrencyFromUSD,
  getCurrencyDisplay,
} from '@/lib/currency'

import type { UsageLog } from '../../data/schema'
import { getTieredBillingSummary } from '../../lib/format'
import type { LogOtherData } from '../../types'
import { DetailSection } from './log-detail-layout'

const PRICE_OPTS = { digitsLarge: 6, digitsSmall: 6, abbreviate: false }

function formatFactor(value: number): string {
  return String(Number(value.toFixed(4)))
}

export function BillingProcess(props: { log: UsageLog; other: LogOtherData }) {
  const { t } = useTranslation()
  const { log, other } = props
  const tokens = other.billing_tokens
  if (!tokens || other.billing_unit === 'request') return null
  const summary = getTieredBillingSummary(other, log.model_name)
  if (!summary) return null
  const { tier, tiers } = summary
  if (tier.billingUnit === 'request') return null

  const cacheMode = getTierCachePricingMode(tiers, log.model_name)
  const terms: string[] = []
  let baseUSD = 0
  for (const variable of BILLING_PRICING_VARS) {
    if (!variable.field) continue
    const count = tokens[variable.key]
    const price = Number(tier[variable.field as keyof typeof tier])
    if (!count || !Number.isFinite(count) || !Number.isFinite(price)) continue
    baseUSD += (count * price) / 1_000_000
    terms.push(
      `${t(getCachePriceLabels(variable, cacheMode).shortLabel)} ${count.toLocaleString()} tokens / 1M × ${formatBillingCurrencyFromUSD(price, PRICE_OPTS)}`
    )
  }
  if (terms.length === 0) return null

  const factors: string[] = []
  let totalUSD = baseUSD
  for (const rule of other.request_rules ?? []) {
    if (!rule.matched || !Number.isFinite(rule.multiplier)) continue
    totalUSD *= rule.multiplier
    factors.push(`${t('Request rule')} ${formatFactor(rule.multiplier)}`)
  }
  const userGR = other.user_group_ratio
  const isUserGR = userGR != null && Number.isFinite(userGR) && userGR !== -1
  const groupRatio = isUserGR ? userGR : other.group_ratio
  if (groupRatio != null && Number.isFinite(groupRatio)) {
    totalUSD *= groupRatio
    factors.push(
      `${isUserGR ? t('User Exclusive Ratio') : t('Group Ratio')} ${formatFactor(groupRatio)}`
    )
  }

  const sum = terms.join(' + ')
  const formula = [
    terms.length > 1 && factors.length > 0 ? `(${sum})` : sum,
    ...factors,
  ].join(' × ')

  // 表达式含 tier 之外的结构（如 max()）时算式与实扣可能不同，差额超过 1 quota 就补一行实扣
  const { quotaPerUnit } = getCurrencyDisplay().config
  const quota = log.quota ?? 0
  const showActual = Math.abs(totalUSD * quotaPerUnit - quota) > 1

  return (
    <DetailSection label={t('Billing Process')}>
      <div className='space-y-1 font-mono text-xs break-all sm:wrap-break-word'>
        <p>
          {formula} = {formatBillingCurrencyFromUSD(totalUSD, PRICE_OPTS)}
        </p>
        {showActual && (
          <p>
            {t('Actual charge')}{' '}
            {formatBillingCurrencyFromUSD(quota / quotaPerUnit, PRICE_OPTS)}
          </p>
        )}
        <p className='text-muted-foreground font-sans'>
          {t('For reference only; the actual charge prevails')}
        </p>
      </div>
    </DetailSection>
  )
}
