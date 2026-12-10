import { describe, expect, it } from 'vitest'

import type { TopNavLink } from '../../types'
import { isTopNavLinkActive, markActiveTopNavLinks } from '../top-nav-active'

const links: TopNavLink[] = [
  { title: 'Home', href: '/' },
  { title: 'Console', href: '/dashboard' },
  { title: 'Model Square', href: '/pricing' },
  { title: 'Docs', href: '/docs' },
  { title: 'External docs', href: 'https://example.com/docs', external: true },
]

function activeTitles(pathname: string, consoleActive?: boolean): string[] {
  return markActiveTopNavLinks(links, pathname, { consoleActive })
    .filter((link) => link.isActive)
    .map((link) => link.title)
}

describe('top nav active state', () => {
  it('highlights only Home on the root path', () => {
    expect(activeTitles('/')).toEqual(['Home'])
  })

  it('highlights Model Square on /pricing and leaves Home dark', () => {
    expect(activeTitles('/pricing')).toEqual(['Model Square'])
  })

  it('highlights Docs on a nested docs path', () => {
    expect(activeTitles('/docs/api/chat')).toEqual(['Docs'])
  })

  it('highlights Console on /dashboard without the console flag', () => {
    expect(activeTitles('/dashboard')).toEqual(['Console'])
  })

  it('highlights Console on a console sub page when the console layout says so', () => {
    expect(activeTitles('/keys', true)).toEqual(['Console'])
    expect(activeTitles('/wallet', true)).toEqual(['Console'])
  })

  it('does not highlight Console on a console sub page outside the console layout', () => {
    expect(activeTitles('/keys')).toEqual([])
  })

  it('never highlights an external link even when the pathname shares its suffix', () => {
    const external = links[4]
    expect(isTopNavLinkActive('/docs', external, links)).toBe(false)
  })

  it('does not treat a longer sibling path as a prefix match', () => {
    expect(activeTitles('/pricing-plans')).toEqual([])
  })
})
