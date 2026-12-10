# 顶部菜单「控制台」在控制台页面不高亮

- 日期：2026-12-10
- 分支：main
- PR：无（直接提交 main）
- 关键 commit：37ac4fbd1

## 背景

黑鹰反馈：进入控制台及其子页面时，顶部菜单栏的「控制台」没有高亮。

## Bug 根因

上游 rc.52 自带的缺陷，两处叠加：
- `hooks/use-top-nav-links.ts` 给控制台的 href 是 `/dashboard`，而控制台页面散落在 `/keys`、`/wallet`、`/usage-logs` 等根路径下；`public-header.tsx` 两处（桌面导航、移动抽屉）用 `pathname === link.href` 精确比较，离开 `/dashboard` 就不等，`/docs/xxx` 这类子路径同样不亮。
- 控制台布局 `AuthenticatedLayout` → `AppHeader` → `TopNav`，`AppHeader` 把链接原样传入，`top-nav.tsx` 第 47 行把 `isActive` 默认为 `false` 且无人赋值，所以连 `/dashboard` 本身也不亮。

## 变更

- 新增二开文件 `web/src/components/layout/lib/top-nav-active.ts`：`isTopNavLinkActive` 按最长路径前缀匹配（`/` 只精确匹配，外链永不亮，`/pricing-plans` 不算 `/pricing` 的前缀）；`markActiveTopNavLinks` 给链接副本写 `isActive`，`consoleActive` 为 true 时把 `/dashboard` 那条置亮。
- `public-header.tsx` 两处 `pathname === link.href` 改为 `isTopNavLinkActive(pathname, link, links)`。
- `app-header.tsx` 用 `useRouterState` 取 pathname，`TopNav` 收到的链接经 `markActiveTopNavLinks(..., { consoleActive: true })`：控制台布局内所有页面都属于「控制台」。`top-nav.tsx` 不改。

## 验证

- 新增 `web/src/components/layout/lib/__tests__/top-nav-active.test.ts` 8 个用例：`/` 只亮首页；`/pricing` 只亮模型广场；`/docs/api/chat` 亮文档；`/dashboard` 亮控制台；控制台布局内 `/keys`、`/wallet` 亮控制台；公开布局下 `/keys` 不亮；外链不亮；`/pricing-plans` 不被 `/pricing` 命中。
- `bun check -b` 无类型错误；`oxlint` 四个文件无 error；`bun run test -- src/components/layout` 3 文件 15 用例通过。
- 未做浏览器实机点击（本地无管理员密码登录控制台），逻辑由单测覆盖，发版后在生产 `/dashboard` → `/keys` 看一眼即可。

## 遗留

无。
