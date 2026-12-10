import type { TopNavLink } from '../types'

/**
 * 顶部导航高亮判定（TokenFunc 二开）。
 * 上游用 `pathname === href` 精确比较，进了 `/docs/xxx` 这类子路径就不亮；
 * 控制台链接指向 `/dashboard`，而控制台页面散落在 `/keys`、`/wallet` 等根路径下，
 * 所以控制台布局内由调用方声明 `consoleActive`，公开页按最长前缀匹配。
 */
export const CONSOLE_NAV_HREF = '/dashboard'

function matchesPath(pathname: string, href: string): boolean {
  if (href === '/') return pathname === '/'
  return pathname === href || pathname.startsWith(`${href}/`)
}

export function isTopNavLinkActive(
  pathname: string,
  link: TopNavLink,
  links: readonly TopNavLink[]
): boolean {
  if (link.external || !matchesPath(pathname, link.href)) return false
  // 多条链接都命中时只亮前缀最长的那条，避免 `/` 与子页面同时高亮
  const longest = links
    .filter((item) => !item.external && matchesPath(pathname, item.href))
    .reduce(
      (best, item) => (item.href.length > best.length ? item.href : best),
      ''
    )
  return link.href === longest
}

export function markActiveTopNavLinks(
  links: readonly TopNavLink[],
  pathname: string,
  options: { consoleActive?: boolean } = {}
): TopNavLink[] {
  return links.map((link) => ({
    ...link,
    isActive:
      (options.consoleActive === true && link.href === CONSOLE_NAV_HREF) ||
      isTopNavLinkActive(pathname, link, links),
  }))
}
