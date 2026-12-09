# 渠道列表配色降噪：分组标签全站改灰、响应阈值放宽、常驻红橙去掉

- 日期：2026-12-09
- 分支：main
- PR：
- 关键 commit：<待补>

## 背景

黑鹰反馈渠道管理列表颜色太多，看得眼花缭乱。排查后发现两类根因：

1. 分组标签按分组名哈希取色（`lib/colors.ts` 的 `stringToColor`，15 个颜色桶）。在 tokenfunc 品牌预设下 `chart-1..5` 和语义色撞车（chart-1 = success 绿、chart-4 = info 蓝、chart-5 = warning 琥珀），15 个桶实际只剩约 6 种颜色，于是「GLM·Kimi·MiniMax 高质量」被分到红色、两个不同的订阅分组都是蓝色。颜色既不稳定，又带误导。
2. 正常行被橙红着色：响应时间阈值是 ≤1s 绿 / 1–2s 橙 / >2s 红，但渠道测试跑的是真实补全，耗时包含上游生成时间，转售渠道 1～4 秒属正常，整列几乎全是橙红；「外部」属性标签常驻橙色；每行的禁用按钮图标常驻红色。

黑鹰定的口径：绿色保留，代表成功 / 正向信息（已启用、API↑ / 推理↑、余额健康、响应 <5s）；橙 = 告警、红 = 故障；没有健康含义的属性一律灰；品牌图标不动。分组标签全站统一改灰，不只改渠道列表。

## 变更

前端，不涉及后端与数据库：

- `web/src/components/group-badge.tsx`：`GroupBadge` 固定 `variant='neutral'`，去掉 `autoColor` 哈希取色。公共组件，令牌、用户、日志、定价、订阅、企业等 15 处调用一并生效。`stringToColor` 仍被模型 / 标签列等 `StatusBadge autoColor` 使用，未删。
- `web/src/features/channels/components/channel-health-badges.tsx`：「外部」标签 `orange` → `neutral`；API / 推理维度仍是 ↑ 绿 ↓ 红。
- `web/src/features/channels/constants.ts` + `lib/channel-utils.ts`：`RESPONSE_TIME_THRESHOLDS` 改为 EXCELLENT 1000 / GOOD 5000 / FAIR 15000，删掉未起作用的 `POOR` 键和 `getResponseTimeConfig` 里的重复分支。结果：0 灰「未测试」、≤5s 绿、5–15s 橙、>15s 红。
- `web/src/features/channels/components/data-table-row-actions.tsx`：启用 / 禁用按钮去掉常驻的 `text-destructive` / `text-success`，只保留悬停变色。
- `web/src/features/channels/components/channels-columns.tsx`：标签列、模型列的 `StatusBadge autoColor` 改为 `variant='neutral'`。本地核对时黑鹰发现标签列还是哈希蓝，它和分组是同一个问题，补进来；渠道列表至此不再有哈希取色。

不改：状态列、余额列（`getBalanceVariant` 与 `BalanceCell` 覆盖逻辑）、类型列品牌图标、`UpstreamUpdateTags`。

## 验证

- 新增 `web/src/components/__tests__/group-badge.test.tsx`（4 个曾落在不同哈希桶的分组名都渲染为 `text-muted-foreground`、label 覆盖、auto / 空分组文案）、`web/src/features/channels/lib/__tests__/response-time.test.ts`（阈值边界 0 / 1000 / 4999 / 5000 / 5001 / 15000 / 15001）、`web/src/features/channels/components/__tests__/row-actions-status-toggle.test.tsx`（按钮默认不带 `text-destructive` / `text-success`，只带 hover 变体）；`channel-health-badges.test.tsx` 补一条「外部」灰、↑ 绿、↓ 红的断言；新增 `channels-columns-attribute-badges.test.tsx`（标签列、模型列徽标为中性色）。
- `bunx vitest run src/features/channels src/components/__tests__ src/features/keys src/features/users src/features/usage-logs src/features/pricing src/features/subscriptions src/features/enterprises src/features/models`：1638 个用例全部通过。
- `bun check -b`：无类型错误。`bunx oxlint -c .oxlintrc.json <改动文件>`、`bunx oxfmt --check <改动文件>`：无 error、格式正确。
- 补改后 `bunx vitest run src/features/channels`：50 个文件 489 个用例通过；`bun check -b`、lint、格式再次通过。
- 本地核对：`:3000` 原被 tokensolo 项目的 air 进程占用，tokenfunc 前端一直代理到它；停掉 tokensolo、`make api` 启动 tokenfunc 后端后，在 `:5173` 用 root 登录核对渠道列表。

## 遗留

- 中性色「已使用」与「剩余」同列相邻，如仍觉得信息密度高，下一步可以考虑把「已使用」降为更小字号而不是加颜色。
