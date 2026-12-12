# 请求策略保存写入逐键审计：记录改了哪些键与前后值

- 日期：2026-12-12
- 分支：main
- PR：
- 关键 commit：

## 背景

排查「12-11 20:40 渠道 45 的 402 `insufficient balance` 为何原样透传」时，需要确认上游错误策略的 enforce 开关是什么时候打开的。审计日志里只有三条 `PATCH /api/option/request_policy` 的 generic 记录（12-11 13:57、13:58，12-12 00:49），没有变更键和前后值，最后靠错误日志里 `admin_info.upstream_error` 首次出现的时间旁证才定位到 00:49。换一个没有副作用的配置就查不出来了。

请求策略保存接口 `UpdateRequestPolicy` 原来只给抓包任务写专门审计（`trace.debug_capture.update`），其余键全靠中间件兜底的 generic 一条。而系统设置 `option.update`、分组设置 `group_settings.update` 已有「保存前快照 → 逐键 diff → 写 params」的口径（`controller/audit_change.go`）。

## 变更

后端：

- `controller/request_policy.go`：保存前取 `model.CurrentRequestPolicy().Options`（含默认值）作为 before，保存成功后对提交的每个键比较，只把**值真正变化**的键按 `auditOptionChange(key, before, after)` 写进新动作 `request_policy.update` 的 params（`keys` 逗号串 + `options` 变更列表），敏感键打码、大 JSON 逐键 diff 的口径与系统设置一致。抓包任务键排除在外，仍由 `trace.debug_capture.update` 按任务逐条记录；两者都没变化时不手动埋点，保持中间件兜底。
- `controller/audit.go`：`auditContentTemplates` 新增 `request_policy.update` → `Updated request policy: ${keys}`。

前端：

- `tokenfunc-audit-templates.ts` 新增同名模板；七种语言的 `locales/tokenfunc/*.json` 新增 `Updated request policy: {{keys}}` 文案。详情弹窗复用已有的 `options` / `before` / `after` / `diff` 字段渲染，无需改组件。

## 验证

- `go test ./controller/ -count=1` 全部通过（55.7s）；新增用例 `TestUpdateRequestPolicyAuditsChangedKeysWithBeforeAndAfter`（sqlite 内存库）：提交 mode 从 off → enforce 与一个值未变的键，断言只产生 1 条 `request_policy.update`，content 为 `Updated request policy: tokenfunc_upstream_error_setting.mode`，params 含 `{"after":"enforce","before":"off","key":...}`，未变化的键不出现。
- `go vet ./controller/` 通过；`gofmt -l controller/` 无输出。
- 前端：`bunx vitest run src/features/usage-logs/audit` 3 个文件 94 个用例通过；`bun check -b` 无类型错误；`oxlint` 改动文件无 error；`bun run i18n:sync` 后上游 locale 无 diff。
- 品牌门禁 `git grep` 无命中。

未做：生产验证（发版后在后台改一次请求策略，到审计日志详情里看「设置」下的前后值）。

## 遗留

- 审计详情里 `keys` 字段的标签复用了 `Order`（用户分组排序的文案），对分组设置与请求策略两条都不贴切，可后续按动作区分标签。
- 12-11 13:57 / 13:58 两次保存改了什么已无法追溯。
