// tokenfunc 二开：日志详情「计费过程」算式还原
import { render, screen } from '@testing-library/react'
import { describe, expect, test } from 'vitest'

import type { UsageLog } from '../../data/schema'
import type { LogOtherData } from '../../types'
import { BillingProcess } from '../dialogs/billing-process'

const b64 = (expr: string) => btoa(expr)

function makeLog(quota: number): UsageLog {
  return {
    id: 1,
    user_id: 1,
    created_at: 1,
    type: 2,
    content: '',
    username: 'user',
    token_name: 'token',
    model_name: 'gpt-6-sol',
    quota,
    prompt_tokens: 0,
    completion_tokens: 0,
    use_time: 0,
    is_stream: false,
    channel: 1,
    channel_name: '',
    token_id: 1,
    group: 'default',
    ip: '',
    other: '',
    request_id: 'req-1',
    upstream_request_id: '',
  }
}

function tieredOther(extra: Partial<LogOtherData>): LogOtherData {
  return {
    billing_mode: 'tiered_expr',
    expr_b64: b64('tier("standard", p * 10 + c * 50 + cr * 0.25 + cc * 12.5)'),
    matched_tier: 'standard',
    billing_unit: 'token',
    group_ratio: 1,
    user_group_ratio: -1,
    ...extra,
  } as LogOtherData
}

describe('BillingProcess', () => {
  test('rebuilds input + output with the exclusive ratio', () => {
    // 5510 × $10 + 598 × $50 = $0.08500 → × 0.55 = $0.046750 → 23375 quota
    render(
      <BillingProcess
        log={makeLog(23375)}
        other={tieredOther({
          billing_tokens: { p: 5510, c: 598 },
          group_ratio: 0.55,
          user_group_ratio: 0.55,
        })}
      />
    )
    expect(screen.getByText('Billing Process')).toBeInTheDocument()
    const formula = screen.getByText(/= \$0\.04675/)
    expect(formula.textContent).toContain('5,510 tokens / 1M × $10')
    expect(formula.textContent).toContain('598 tokens / 1M × $50')
    expect(formula.textContent).toContain('User Exclusive Ratio 0.55')
    expect(screen.queryByText(/Actual charge/)).toBeNull()
    expect(
      screen.getByText('For reference only; the actual charge prevails')
    ).toBeInTheDocument()
  })

  test('includes cache terms and matched request rules, shows actual charge on mismatch', () => {
    // (1000×10 + 2000×0.25 + 400×12.5 + 100×50)/1e6 = 0.0205 × 2 = 0.041
    render(
      <BillingProcess
        log={makeLog(1)}
        other={tieredOther({
          billing_tokens: { p: 1000, cr: 2000, cc: 400, c: 100 },
          cache_tokens: 2000,
          request_rules: [
            { cond: 'param("fast") == true', multiplier: 2, matched: true },
            { cond: 'param("slow") == true', multiplier: 3, matched: false },
          ],
        })}
      />
    )
    const formula = screen.getByText(/= \$0\.041/)
    expect(formula.textContent).toContain('2,000 tokens / 1M × $0.25')
    expect(formula.textContent).toContain('400 tokens / 1M × $12.5')
    expect(formula.textContent).toContain('Request rule 2')
    expect(formula.textContent).not.toContain('Request rule 3')
    expect(formula.textContent).toContain('Group Ratio 1')
    expect(screen.getByText(/Actual charge/)).toBeInTheDocument()
  })

  test('renders nothing without billing tokens or for per-request billing', () => {
    const { container, rerender } = render(
      <BillingProcess log={makeLog(0)} other={tieredOther({})} />
    )
    expect(container).toBeEmptyDOMElement()
    rerender(
      <BillingProcess
        log={makeLog(0)}
        other={tieredOther({
          billing_unit: 'request',
          billing_tokens: { p: 100 },
        })}
      />
    )
    expect(container).toBeEmptyDOMElement()
  })
})
