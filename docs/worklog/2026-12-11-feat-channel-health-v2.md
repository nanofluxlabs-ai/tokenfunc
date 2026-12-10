# 渠道可用性 v2 P1：外部渠道推理探测并入定时测试，单 key 外部渠道只由健康状态机裁定

- 日期：2026-12-11
- 分支：worktree-feat-channel-health-v2
- PR：
- 关键 commit：b4bed66a3（后端）、e9d9d3864（前端）

## 背景

方案见 `docs/report/2026-12-11-channel-health-v2-model-scope.md`，本次是 P1「一个调度器、一个裁判、测试模型必填」。v1 有两处重叠：二开慢探（external_slow_probe）与上游定时测试（channel_test）是两个调度器调同一个 `testChannel`，靠「慢探开着就跳过外部渠道」避让；外部渠道的 relay 失败同时被健康状态机（软屏蔽）和上游 `ShouldDisableChannel`（硬禁用）判一次，双裁判让软屏蔽的自动恢复可被硬禁用绕过。

## 变更

后端：

- 删除慢探系统任务与 `external_channel_slow_probe_enabled / _seconds`；推理阈值改名 `external_channel_inference_fail_threshold / _recover_threshold`。
- `selectChannelsForAutomaticTest`：外部渠道在任何测试模式下都入选（模式只约束非外部渠道），手动禁用仍跳过。
- `testChannelForHealthCheck`：外部渠道走 `probeExternalChannelInference`，结果只写健康状态机，不调 DisableChannel、不看响应时间阈值；推理成功仍可自动启用历史上被硬禁用的外部渠道（受「自动启用」开关控制）。事件来源由 `slow_probe` 改为 `scheduled_test`。
- `ProcessChannelError`：单 key 外部渠道跳过 `ShouldDisableChannel`。多 key 外部渠道保留上游行为，因为它禁用的是出错的那把 key，比整渠道软屏蔽精确。余额查询任务（`channel_balance`）与插件主动禁用不在本次范围，仍按上游。
- 测试模型：外部渠道保存时测试模型留空，自动选渠道模型里基准价最低的按量计费模型（倍率 × (1 + 补全倍率)，按次计费与未定价的跳过，都不满足取第一个）；定时测试按同一规则兜底存量空值。
- 定时测试间隔下限 0.5 分钟（handler 里钳制）。
- 启动迁移 `MigrateExternalSlowProbeOptions`（主节点、InitOptionMap 之前）：旧阈值迁到新 key（新 key 已存在不覆盖）；慢探开着而定时测试关着时打开定时测试，间隔 = 慢探秒数 / 60，模式置 `passive_recovery`（外部渠道全测、非外部渠道只测已被自动禁用的，尽量贴近迁移前「非外部渠道不测」）；定时测试本来开着则不动；删四个旧 key 与未完成的慢探任务行。

前端：

- 请求策略「渠道健康」：删推理探测开关与间隔，两个阈值放进「推理健康」分组；外部渠道分区说明改为只由健康状态判定、单 key 外部渠道不受自动禁用规则约束，并按定时测试开关提示「任何模式都会测外部渠道」或「只按正常流量判定」；定时测试间隔允许 0.5。
- 渠道抽屉：外部渠道时测试模型说明改为「定时测试用它探活，留空自动选基准价最低模型」；外部渠道开关说明同步。
- 七语言二开文案；上游 locale 无改动。

## 验证

- `make test-db`（全部 Go 包，真实 PG + Redis，worktree slot 3 独立 schema）：54 个包 ok，无失败。`go vet ./service/ ./controller/ ./model/ ./setting/...` 通过；品牌门禁 `git grep` 无命中。
- 新增 / 改写用例：`TestMigrateExternalSlowProbeOptions`（三种初始状态 + 重复执行幂等）、`TestExternalChannelTestModelPicksCheapestPricedModel`、`TestProcessChannelErrorLeavesExternalChannelToHealthStateMachine`（外部 401 只暂停不改 status，非外部仍被自动禁用）、`TestSelectChannelsForAutomaticTestAlwaysIncludesExternalChannels`、`TestScheduledTestHandlesExternalChannelsBySoftBlock`（替换原慢探用例：成功自动启用、开关关闭不改 status、401 + 响应时间阈值 1ms 下仍不禁用只暂停）。
- 前端：`bun run typecheck` 无错误；`vitest` request-policies + channels 57 个文件 573 个用例通过（新增：无推理探测开关 / 间隔、定时测试关闭提示、间隔 0.5 保存写原 key）；改动文件 oxfmt 通过，oxlint 无新增 error（channels 目录里 `data-table-bulk-actions.tsx`、`channel-type-tabs.test.tsx` 的 error 是既有问题）；`bun run i18n:sync` 后上游 locale 无 diff、`_extras` 为空。
- 本地 3003 冒烟（worktree schema）：写入旧慢探 option（开、120 秒、阈值 3/1）后启动 API，日志打出迁移说明，option 变为 `auto_test_channel_enabled=true / minutes=2 / mode=passive_recovery / inference_fail_threshold=3`，旧 key 消失；再把间隔改 0.5、开自动禁用，插入指向本地 401 模拟上游的外部渠道与非外部渠道，定时测试一轮后：外部渠道 status 仍为 1、`inference_health=failed`、事件 `dispatch_paused / scheduled_test`，任务结果 `tested=1 failed=1 disabled=0`；非外部渠道在 passive_recovery 下未被测。冒烟数据已清理。

## 遗留

- 生产发版后迁移会按生产慢探配置自动打开定时测试（若慢探开着）；发版报告里要提示管理员确认间隔与模式。
- 与 `feat-upstream-error-policy` 合入的 provider_fault 渠道冷却存在重叠：冷却是第三个「暂时不派发」机制（按 provider_fault 计数、全渠道生效）。P1 不受影响；P2（模型级软屏蔽 + 升级）设计前要先定冷却与健康状态机的分工，避免三套计数。
- P2–P4 未做：证据分层（渠道级 / 模型级）、单表主键迁移、定向复探、快探降为触发器、前端模型级徽章。
- `docs/tokenfunc/channel-availability.md`（外部 = 软屏蔽状态机、非外部 = 上游自动禁用）待黑鹰同意后新增。
