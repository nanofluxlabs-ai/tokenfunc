# 系统设置 / 模型定价 / 分组定价保存时审计记录变更前后值

- 日期：2026-12-10
- 分支：main
- PR：（直接在 main 开发）
- 关键 commit：d6142fe7d（后端）、见下一条（前端 + 本文）

## 背景

生产审计表实测 869 条里，三块配置保存"有记录、没内容"：

- 系统设置 `PUT /api/option/`（计费与支付页也是逐 key 走这条）：上游埋点 `option.update` 只记 key 名，怕泄漏支付私钥等，刻意不记值。
- 模型定价 `PATCH /api/option/model_pricing`：只记模型名。
- 分组定价 `PUT /api/tokenfunc/groups/settings` 及用户分组增删改排序：全部落到鉴权链路的 `generic` 兜底，内容就是 "PUT 路由"。

另外生产侧栏「审计日志」入口被 `SidebarModulesAdmin.console.audit=false` 关掉了（黑鹰之前手动关的），root 也看不到；决定随本次发版一起打开，不单独改生产配置。

## 变更

后端（`controller/audit_change.go` 新增，其余为埋点改动）：

- `auditOptionChange(key, before, after)` 统一口径：密钥类 key（`Token` / `Secret` / `Key` 后缀，小写 `secret` / `api_key` / `private_key` / `_token` / `password` 后缀）只记是否设置、值打码为 `[redacted]`；两边都是 JSON 对象时只记逐键差异 `diff: {k: {from, to}}`（上限 50 条，多出的记 `diff_truncated`），空串与对象比较按空对象处理；其余记原值，超过 4KB 只记长度与 sha256 前缀。
- `option.update` 改为带 before / after 或 diff；before 取保存前的内存 OptionMap。
- `model.pricing.update` 保存前后各取一次 `GetModelPricingSnapshot`，记每个模型 `configured` 的逐键差异，并补了 Go / 前端的文案模板（之前列表只能显示 action 原文）。
- 分组定价页：统一保存按是否带定价表分成 `group_settings.update` / `group_pricing.update`；option 记逐键差异，定价表用新加的 `service.DiffUserGroupPricing` 记每个渠道分组「可见性 / 实际倍率」前后对比（顺序调整不算变化）。单组定价 `PUT /user/:key/pricing` 同样记对比；用户分组增删改排序改为手动埋点 `user_group.create / update / delete / reorder`。

前端：

- `audit-details.ts` 补 `before / after / diff / rows / user_group / channel_group ...` 的字段标签；现有递归字段渲染已能展开嵌套对象，不新加组件。
- `tokenfunc-audit-templates.ts` 加 7 个 action 的列表文案；7 个 TokenFunc 语言包同步补 12 个 key，`bun run i18n:sync` 归位。

## 验证

- `go build ./...`、`gofmt -l` 无输出；`go test ./controller ./service` 全过（含新增 `TestAuditOptionChange*`、`TestAuditValuesDiff*`、`TestAuditModelPricingChanges*`、`TestDiffUserGroupPricing*`）。
- 前端：`bunx vitest run src/features/usage-logs/audit/__tests__/details.test.tsx` 59 过（新增 3 例：普通 before/after、JSON diff 嵌套展示、分组定价对比）；`bun check -b` 无类型错误；`oxlint` / `oxfmt --check` 改动文件无 error。
- 本地 `make api` 冒烟（管理员 PAT）：`QuotaForNewUser` 0→1→0 两条 `option.update` 记到 `{"key","before","after"}`；原值保存 `GroupRatio` 记到 `group_settings.update` 的 `options[0].diff = {}`；原值保存 gpt-4o 定价记到 `model.pricing.update` 的 `changes[0].diff = {}`。
- `PUT /api/tokenfunc/groups/user/default/pricing` 本地 PAT 缺 `group_pricing` scope 被 403 拦下，没有冒烟到；行对比逻辑由 `TestDiffUserGroupPricing*` 覆盖。

## 遗留

- 发版时把生产 `SidebarModulesAdmin.console.audit` 改回 `true`，否则入口仍不显示。
- `PATCH /api/option/request_policy`（请求策略页）与 `PUT /api/option/passkey/domains` 之外的少数系统设置写接口仍走 `generic` 兜底，这次没动。
- 分组定价 before 取本副本内存，多副本下最多落后数据库一个 SYNC_FREQUENCY，审计里可能把别的副本刚写的改动算到本次；接受。
- 审计详情里 `from` / `to` 为 `null`（渠道分组新增 / 删除）时那一行不渲染，只看得到另一侧；可读性待改。
