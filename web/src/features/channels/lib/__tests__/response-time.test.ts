import { describe, expect, it } from 'vitest'

import { getResponseTimeConfig } from '../channel-utils'

describe('getResponseTimeConfig', () => {
  it.each([
    { ms: 0, variant: 'neutral' },
    { ms: 800, variant: 'success' },
    { ms: 1000, variant: 'success' },
    { ms: 4999, variant: 'success' },
    { ms: 5000, variant: 'success' },
    { ms: 5001, variant: 'warning' },
    { ms: 15000, variant: 'warning' },
    { ms: 15001, variant: 'danger' },
    { ms: 101440, variant: 'danger' },
  ])('$ms ms is shown as $variant', (item) => {
    expect(getResponseTimeConfig(item.ms).variant).toBe(item.variant)
  })
})
