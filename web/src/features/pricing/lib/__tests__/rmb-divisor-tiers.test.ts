// tokenfunc 二开：人民币口径表达式（单价 ÷ 挂牌汇率）也能解析成价格表
import { describe, expect, test } from 'vitest'

import { parseTiersFromExpr } from '../billing-expr'

const R = 6.8

describe('parseTiersFromExpr with RMB divisor', () => {
  test('plain tier folds the divisor into each unit price', () => {
    const [tier] = parseTiersFromExpr(
      `tier("standard", p * 4 / ${R} + cr * 0.8 / ${R} + c * 16 / ${R})`
    )
    expect(tier.label).toBe('standard')
    expect(tier.inputPrice).toBeCloseTo(4 / R, 10)
    expect(tier.cacheReadPrice).toBeCloseTo(0.8 / R, 10)
    expect(tier.outputPrice).toBeCloseTo(16 / R, 10)
  })

  test('peak / off-peak time pricing keeps both rows', () => {
    const tiers = parseTiersFromExpr(
      'weekday("Asia/Shanghai") >= 1 && weekday("Asia/Shanghai") <= 5 && ((hour("Asia/Shanghai") >= 9 && hour("Asia/Shanghai") < 12) || (hour("Asia/Shanghai") >= 14 && hour("Asia/Shanghai") < 18)) ? tier("peak", p * 2 / 6.8 + cr * 0.04 / 6.8 + c * 8 / 6.8) : tier("off_peak", p * 1 / 6.8 + cr * 0.02 / 6.8 + c * 4 / 6.8)'
    )
    expect(tiers.map((tier) => tier.label)).toEqual(['peak', 'off_peak'])
    expect(Number(tiers[0].inputPrice) * R).toBeCloseTo(2, 10)
    expect(Number(tiers[0].outputPrice) * R).toBeCloseTo(8, 10)
    expect(Number(tiers[1].cacheReadPrice) * R).toBeCloseTo(0.02, 10)
    expect(tiers[0].conditionText).toContain('hour("Asia/Shanghai")')
  })

  test('rejects division by zero or by a variable', () => {
    expect(parseTiersFromExpr('tier("a", p * 4 / 0 + c * 16)')).toEqual([])
    expect(parseTiersFromExpr('tier("a", p * 4 / c + c * 16)')).toEqual([])
  })
})
