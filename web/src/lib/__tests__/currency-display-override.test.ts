/*
tokenfunc 二开：浏览者在模型广场选的展示货币（设备级）覆盖站点设置。
保护点：覆盖生效、覆盖可取消、/api/status 刷新不冲掉覆盖。
*/
import { afterEach, beforeEach, describe, expect, it } from 'vitest'

import {
  formatCurrencyFromUSD,
  getCurrencyLabel,
  getEffectiveDisplayType,
} from '@/lib/currency'
import {
  DEFAULT_CURRENCY_CONFIG,
  useSystemConfigStore,
  type CurrencyDisplayType,
} from '@/stores/system-config-store'

function setSiteCurrency(quotaDisplayType: CurrencyDisplayType) {
  useSystemConfigStore.getState().setConfig({
    currency: {
      ...DEFAULT_CURRENCY_CONFIG,
      quotaDisplayType,
      usdExchangeRate: 6.68,
    },
  })
}

describe('viewer display currency override', () => {
  beforeEach(() => {
    useSystemConfigStore.getState().setViewerDisplayType(undefined)
    setSiteCurrency('USD')
  })

  afterEach(() => {
    useSystemConfigStore.getState().setViewerDisplayType(undefined)
  })

  it('formats in CNY at the pegged rate when the viewer picks CNY on a USD site', () => {
    useSystemConfigStore.getState().setViewerDisplayType('CNY')
    expect(formatCurrencyFromUSD(1)).toBe('¥6.68')
    expect(getCurrencyLabel()).toBe('CNY')
  })

  it('formats in USD when the viewer picks USD on a CNY site', () => {
    setSiteCurrency('CNY')
    useSystemConfigStore.getState().setViewerDisplayType('USD')
    expect(formatCurrencyFromUSD(1)).toBe('$1')
    expect(getCurrencyLabel()).toBe('USD')
  })

  it('falls back to the site setting when the viewer has not picked anything', () => {
    setSiteCurrency('CNY')
    expect(formatCurrencyFromUSD(1)).toBe('¥6.68')
    useSystemConfigStore.getState().setViewerDisplayType(undefined)
    expect(
      getEffectiveDisplayType(useSystemConfigStore.getState().config.currency)
    ).toBe('CNY')
  })

  it('keeps the viewer choice when a status refresh rewrites the site currency config', () => {
    useSystemConfigStore.getState().setViewerDisplayType('CNY')
    setSiteCurrency('USD')
    expect(
      useSystemConfigStore.getState().config.currency.viewerDisplayType
    ).toBe('CNY')
    expect(formatCurrencyFromUSD(2)).toBe('¥13.36')
  })
})
