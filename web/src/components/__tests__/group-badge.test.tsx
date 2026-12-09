import { cleanup, render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it } from 'vitest'

import { GroupBadge } from '../group-badge'

afterEach(() => {
  cleanup()
})

describe('GroupBadge', () => {
  it('renders every ordinary group in the neutral colour instead of a hashed one', () => {
    // 这几个名字在旧哈希取色下分别落在不同颜色桶里
    for (const group of ['pool_cn', 'official_gpt', 'azure_gpt', 'idc_glm']) {
      render(<GroupBadge group={group} />)
      const badge = screen.getByText(group).closest('[data-slot=status-badge]')
      expect(badge).toHaveClass('text-muted-foreground')
      expect(badge?.className).not.toMatch(
        /text-(chart-\d|success|warning|destructive|info)\b/
      )
      cleanup()
    }
  })

  it('prefers the label override over the group key', () => {
    render(<GroupBadge group='pool_cn' label='【订阅】国产 混合' />)
    expect(screen.getByText('【订阅】国产 混合')).toBeInTheDocument()
    expect(screen.queryByText('pool_cn')).toBeNull()
  })

  it('keeps the special labels for auto and empty groups', () => {
    render(<GroupBadge group='auto' />)
    expect(screen.getByText('Auto')).toHaveClass('leading-normal')
    cleanup()
    render(<GroupBadge group='' />)
    expect(screen.getByText('User Group')).toBeInTheDocument()
  })
})
