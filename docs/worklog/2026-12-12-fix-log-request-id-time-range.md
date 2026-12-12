# 日志页按请求 ID 查询不再受时间范围限制

- 日期：2026-12-12
- 分支：main
- PR：
- 关键 commit：

## 背景

root 在日志页按请求 ID `2026121112…QXkQb5F` 搜不到记录，但 `GET /api/log/?request_id=` 直查能命中。原因是 `buildApiParams` 不论是否填了请求 ID 都附带时间范围，未手动改日期时默认是「今天 00:00 → 现在 +1h」（`getDefaultTimeRange`），而这条请求在前一天，被 `created_at >= 今天 00:00` 过滤掉。

## 变更

前端 `web/src/features/usage-logs/lib/utils.ts`：`buildApiParams` 在 `requestId` 或 `upstreamRequestId` 非空时不再拼 `start_timestamp` / `end_timestamp`（显式选过的日期也忽略：两个 ID 都是全局唯一精确键，时间条件只会漏不会准）。影响日志列表、统计卡；导出弹窗自己强制覆盖时间范围，行为不变。后端不改，`LogFilter` 仍按传入的条件都生效。

## Bug 根因

见背景。触发条件：按请求 ID 查跨天记录且未把日期拉到那一天；影响所有用户的日志页。

## 验证

- 新增 `web/src/features/usage-logs/lib/__tests__/api-params.test.ts` 3 个用例：无 ID 时带默认时间范围；填 requestId / upstreamRequestId 时即使带 startTime / endTime 也不输出时间参数。
- `bunx vitest run src/features/usage-logs`：32 个文件 497 个用例通过；`bun check -b` 无类型错误；oxlint / oxfmt 改动文件通过。
- 线上对照（改前）：同一 request_id 带「今天 00:00」起点查 0 条，不带时间 1 条。

## 遗留

- 日期选择器在填了请求 ID 时仍显示默认范围，只是不参与查询；要不要置灰提示另议。
