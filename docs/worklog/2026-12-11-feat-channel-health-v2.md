# 渠道可用性 v2：推理探测并入定时测试、单裁判、删冷却，模型级屏蔽与快探触发器

- 日期：2026-12-11
- 分支：worktree-feat-channel-health-v2
- PR：
- 关键 commit：P1 b4bed66a3（后端）、e9d9d3864（前端）、9ed9fa3d1（删冷却），已合 main 73db0b4b7；P2–P4 5910baacc（后端）、6e865b224（前端）、9b7a50099（推理确认按范围）、8b4f41b61（改回单表）；上游不提供模型 15667bd86（后端）、71551fca4（前端）

## 背景

方案见 `docs/report/2026-12-11-channel-health-v2-model-scope.md`，本次是 P1「一个调度器、一个裁判、测试模型必填」。v1 有两处重叠：二开慢探（external_slow_probe）与上游定时测试（channel_test）是两个调度器调同一个 `testChannel`，靠「慢探开着就跳过外部渠道」避让；外部渠道的 relay 失败同时被健康状态机（软屏蔽）和上游 `ShouldDisableChannel`（硬禁用）判一次，双裁判让软屏蔽的自动恢复可被硬禁用绕过。

另：error-policy 会话合入的「渠道冷却」（provider_fault 窗口计数 → 冷却 M 分钟，Redis 为真相）在列表不可见、无法解除、事件无处可看，转来评估。结论是冷却与健康状态机功能重叠：外部渠道上同一个 5xx 被两套计数，冷却还是整渠道级（单模型 5xx 冷掉整渠道，正是 v2 要消灭的误伤）；账户类故障（401 / 余额）状态机立即暂停；非外部渠道仍有上游自动禁用，需要临时屏蔽的标为外部渠道即可。黑鹰 12-11 拍板删除冷却，只保留它顺带修好的「亲和路径跳过暂停渠道」。

## 变更

后端：

- 删除慢探系统任务与 `external_channel_slow_probe_enabled / _seconds`；推理阈值改名 `external_channel_inference_fail_threshold / _recover_threshold`。
- `selectChannelsForAutomaticTest`：外部渠道在任何测试模式下都入选（模式只约束非外部渠道），手动禁用仍跳过。
- `testChannelForHealthCheck`：外部渠道走 `probeExternalChannelInference`，结果只写健康状态机，不调 DisableChannel、不看响应时间阈值；推理成功仍可自动启用历史上被硬禁用的外部渠道（受「自动启用」开关控制）。事件来源由 `slow_probe` 改为 `scheduled_test`。
- `ProcessChannelError`：单 key 外部渠道跳过 `ShouldDisableChannel`。多 key 外部渠道保留上游行为，因为它禁用的是出错的那把 key，比整渠道软屏蔽精确。余额查询任务（`channel_balance`）与插件主动禁用不在本次范围，仍按上游。
- 测试模型：外部渠道保存时测试模型留空，自动选渠道模型里基准价最低的按量计费模型（倍率 × (1 + 补全倍率)，按次计费与未定价的跳过，都不满足取第一个）；定时测试按同一规则兜底存量空值。
- 定时测试间隔下限 0.5 分钟（handler 里钳制）。
- 启动迁移 `MigrateExternalSlowProbeOptions`（主节点、InitOptionMap 之前）：旧阈值迁到新 key（新 key 已存在不覆盖）；慢探开着而定时测试关着时打开定时测试，间隔 = 慢探秒数 / 60，模式置 `passive_recovery`（外部渠道全测、非外部渠道只测已被自动禁用的，尽量贴近迁移前「非外部渠道不测」）；定时测试本来开着则不动；删四个旧 key 与未完成的慢探任务行。

删除渠道冷却：

- 删 `model/tokenfunc_channel_cooldown.go`（Redis 计数 / until 键 / active HASH / 5 秒刷新 / 软排除）与测试；分发门只剩健康暂停。
- 错误策略：去掉 verdict 的 `Cooldown`、计数入口、成功清零、bypass 事件、`cooldown_*` 四个配置与规则的 `cooldown` 字段、内置 model-not-found 规则的不计冷却标记；兜底 Retry-After 固定为默认秒数；错误日志 `admin_info.upstream_error` 不再带 `cooldown`。分类、重试决策、strict 破例、兜底改写不变。
- 亲和路径：绑定渠道健康暂停时清绑定重选（strict 不再 503），判断从「暂停或冷却」改为只看暂停。
- 健康事件删 `cooldown_started / cooldown_bypassed`（生产 mode=off，从未产生过）。
- 启动迁移改名 `MigrateChannelHealthOptions`，额外删掉库里遗留的 `tokenfunc_upstream_error_setting.cooldown_*`；规则 JSON 里遗留的 `cooldown` 字段后端忽略，前端编辑保存时去掉。
- 前端请求策略「上游错误」删冷却卡片，规则编辑器删「计入冷却」开关、规则表删「不计冷却」标记；二开语言包删 9 个文案。
- 设计文档 `docs/tokenfunc/upstream-error-policy.md` 删冷却章节与配置，「与现有机制的关系」改为单 key 外部渠道只由状态机裁定。

前端：

- 请求策略「渠道健康」：删推理探测开关与间隔，两个阈值放进「推理健康」分组；外部渠道分区说明改为只由健康状态判定、单 key 外部渠道不受自动禁用规则约束，并按定时测试开关提示「任何模式都会测外部渠道」或「只按正常流量判定」；定时测试间隔允许 0.5。
- 渠道抽屉：外部渠道时测试模型说明改为「定时测试用它探活，留空自动选基准价最低模型」；外部渠道开关说明同步。
- 七语言二开文案；上游 locale 无改动。

## 验证

- `make test-db`（全部 Go 包，真实 PG + Redis，worktree slot 3 独立 schema）：54 个包 ok，无失败。`go vet ./service/ ./controller/ ./model/ ./setting/...` 通过；品牌门禁 `git grep` 无命中。
- 新增 / 改写用例：`TestMigrateExternalSlowProbeOptions`（三种初始状态 + 重复执行幂等）、`TestExternalChannelTestModelPicksCheapestPricedModel`、`TestProcessChannelErrorLeavesExternalChannelToHealthStateMachine`（外部 401 只暂停不改 status，非外部仍被自动禁用）、`TestSelectChannelsForAutomaticTestAlwaysIncludesExternalChannels`、`TestScheduledTestHandlesExternalChannelsBySoftBlock`（替换原慢探用例：成功自动启用、开关关闭不改 status、401 + 响应时间阈值 1ms 下仍不禁用只暂停）。
- 前端：`bun run typecheck` 无错误；`vitest` request-policies + channels 57 个文件 573 个用例通过（新增：无推理探测开关 / 间隔、定时测试关闭提示、间隔 0.5 保存写原 key）；改动文件 oxfmt 通过，oxlint 无新增 error（channels 目录里 `data-table-bulk-actions.tsx`、`channel-type-tabs.test.tsx` 的 error 是既有问题）；`bun run i18n:sync` 后上游 locale 无 diff、`_extras` 为空。
- 本地 3003 冒烟（worktree schema）：写入旧慢探 option（开、120 秒、阈值 3/1）后启动 API，日志打出迁移说明，option 变为 `auto_test_channel_enabled=true / minutes=2 / mode=passive_recovery / inference_fail_threshold=3`，旧 key 消失；再把间隔改 0.5、开自动禁用，插入指向本地 401 模拟上游的外部渠道与非外部渠道，定时测试一轮后：外部渠道 status 仍为 1、`inference_health=failed`、事件 `dispatch_paused / scheduled_test`，任务结果 `tested=1 failed=1 disabled=0`；非外部渠道在 passive_recovery 下未被测。冒烟数据已清理。

删除冷却后：`make test-db PKG='./service ./model ./controller ./setting/... -count=1'` 全部 ok（亲和用例改为「绑定渠道被 401 暂停后 strict 会话重选到健康渠道」，迁移用例补冷却旧 key 删除且不动 `mode`）；前端 typecheck 通过，request-policies + channels 57 个文件 574 个用例通过（新增「上游错误分区不再有冷却设置」）。

## P2–P4：模型级屏蔽、快探降为触发器、前端（同分支后续）

黑鹰 12-11 决定：内测阶段不做影子模式，P2–P4 一次做完上线即生效，只留一个总开关（默认开）作回退。

后端：

- 失败先分范围（`ClassifyChannelHealthScope`）：永久故障（401、渠道配置坏、账户关键词）与连不上上游是渠道级；5xx、408、探测 4xx 只计入请求的那个模型。模型名取 relay 的 `original_model`（与分发缓存键一致），探测取被测模型。
- 模型级状态与渠道级同在 `channel_health_states`（按 12-11 已确认方案）：主键改为 `(channel_id, model)`，`model = ''` 是渠道级行，有模型名的是模型级行（复用推理维度字段，api 列恒为 unknown），新增 `failed_since`。启动时按 PG 系统表判断主键，老表 `DROP CONSTRAINT + ADD PRIMARY KEY`，已是复合主键则跳过；老行 `model` 自动为 `''`，继续作渠道级生效。渠道级读写统一带 `model = ''`；模型级行回到干净状态即删除，表里只留有故障痕迹的模型。连败达阈值（默认 2）只屏蔽该模型；该模型 relay 一次成功、定向复探成功或手动恢复即清除。
  - 过程记录：实施时我曾擅自改用独立新表 `channel_model_health_states`（理由是避开主键迁移），偏离了已拍板的单表方案且事前未请示，黑鹰指出后改回单表（8b4f41b61）。独立表从未进入 main，无需迁移。
- 升级：failed 模型数 ≥ min(3, 渠道模型数) 且其中至少 min(2, 该数) 个在 600s 内进入 failed → 整渠道暂停，记 `escalated` 事件，通知列出模型。
- 分发门：内存缓存路径、DB 路径、亲和路径都加模型级判断；模型级总开关关闭时模型级证据并入渠道级（v1 行为），已有模型级状态也不再挡派发。
- 定时测试：活性探针（测试模型）之后对被屏蔽模型定向复探，最久没测的优先，每轮上限默认 10。
- 快探降为触发器：渠道级只由推理维度暂停，api 维度只作信息；快探进入 failed 时异步发一次推理确认（同渠道去重、已暂停不发）。确认成功 → api 随推理恢复并记 `probe_conflict`（提示检查探测地址）；确认是渠道级失败 → 整渠道立即暂停；确认只是测试模型 5xx → 按普通结果计入该模型（自测发现原方案「确认失败即整渠道暂停」会被一个坏测试模型拖停整渠道，改为按范围）。api 维度事件改用 `api_failed / api_recovered`。
- 新接口 `POST /api/channel/:id/health/resume`（渠道写权限）手动恢复：渠道级推理 / 接口维度置 ok、清全部模型级状态，记 `source=manual` 事件；事件接口带 `model_states`，事件表加 `model` 列。
- 配置：`external_channel_model_health_enabled`（默认 true）/ `_model_fail_threshold`（2）/ `_model_reprobes_per_round`（10）/ `_escalate_failed_models`（3）/ `_escalate_window_seconds`（600，下限 60）。

前端：

- 渠道名称下「N 个模型暂停」徽标（tooltip 列模型、开始时间、原因）；模型列被暂停的模型标警示色；接口维度失败提示改为「不直接暂停，由推理确认决定」；状态列「暂停派发」只看推理维度。
- 行操作：外部渠道「健康事件」弹窗（时间 / 事件 / 范围 / 来源 / 详情，最近 100 条）；有暂停时「恢复派发」（确认弹窗）。
- 请求策略「渠道健康」：新增「按模型暂停」开关与四个参数；接口探测、推理健康说明按新语义改写。七语言二开文案。

验证：

- Go：新增 `TestClassifyChannelHealthScope`、`TestChannelModelHealthBlocksOnlyTheFailingModel`（两条分发路径 + 列表装配 + 精简渠道 relay 成功清除 + 事件带模型名）、`TestChannelModelHealthEscalationAndChannelEvidence`（4 模型渠道升级、2 模型小渠道、窗口外不算、401 直达渠道级、开关关闭退回 v1）、`TestChannelHealthManualResumeAndProbeConfirmation`（手动恢复、确认渠道级失败暂停、确认测试模型 5xx 只计模型、确认成功记 probe_conflict）、controller 定向复探顺序与每轮上限；既有用例按「api 不再暂停」改写。测试夹具补了内存集合重建（跨用例同 Id 渠道的暂停集合残留会互相污染）。`make test-db` 全量 54 个包 ok、无失败；品牌门禁无命中。
- 前端：全量 vitest 403 个文件 3816 个用例通过；新增徽标、行操作（菜单项可见性 + 确认后调 resume 接口）、工具函数、设置区布局与保存用例；typecheck 通过；改动文件 oxlint 无 error；`i18n:sync` 后上游 locale 无 diff。
- 本地 3003 端到端冒烟（worktree schema，模拟上游：GET 一律 500，`bad` 模型 502，其余 200）：relay `bad` 两次 502 后第三次 503、`good` 仍 200，`bad` 模型级 failed、渠道未暂停；快探 3 连败 → `api_failed` → 推理确认成功 → `api_recovered` + `probe_conflict`；上游修好后下一轮定时测试定向复探 → `model_resumed`；再弄坏后列表接口返回 `model_health_states`，`POST /health/resume` 返回 changed=true，模型级行清空、事件 `model_resumed/manual`。本机磁盘 97% 触发网关磁盘保护（503 system_disk_overloaded），冒烟期间只在 worktree schema 把 `performance_setting.monitor_disk_threshold` 调到 99，结束后已删除；冒烟数据已清理。改回单表后同一套冒烟重跑，事件序列与结果一致。
- 单表迁移：`TestMigrateChannelHealthStatePrimaryKeyFromLegacyTable`（手建老结构表 + 老行，AutoMigrate + 主键迁移执行两次：主键为 (channel_id, model)、老行仍作渠道级暂停生效、同渠道可再写模型级行且渠道级读不到）；本地 worktree 库（老结构）实际启动：第一次打出主键迁移日志、老行保留，`DEBUG=true` 第二次启动 `ALTER TABLE` 0 条（SQL 1522 行，证明在打印）。
- 单表重构后全量：`make test-db` 54 个包 ok、无失败；前端全量 vitest 3815/3816 通过，唯一失败是未改动的 `visual-billing-editor.test.tsx`，单独重跑 42/42 通过，属全量负载下的时序抖动。

## 上游不提供模型（model_missing，同分支后续）

背景：黑鹰在开发库用真实外部渠道 #20 验证时发现，#20 模型列表含 `gpt-4o`，上游返回 `404 model_not_found`；按「真实流量 4xx 忽略」健康态毫无变化，每个 `gpt-4o` 请求都先在 #20 失败一次，只有它能接时客户一直收到 404。方案 `docs/report/2026-12-11-channel-health-upstream-model-missing.md`，黑鹰确认：根因是配置，运行时只暂停该模型并提醒改配置，不自动改模型列表；只有它能接时返回 503（方案 A）；通知沿用 `NotifyRootUser`。

- 新判定 `model_missing`：上游错误码 / type 命中 `model_not_found / model_not_exist / not_found_error`，或 400 / 404 且消息命中模型不存在类关键词；只认上游返回（网关自身 404 不算）；真实流量与探测一致；其余 4xx 仍忽略。识别口径从上游错误策略内置规则抽成 `operation_setting.UpstreamModelNotFound*` 两边共用。
- 一次即暂停该模型（模型级），`channel_health_states` 加 `fail_reason` 列（AutoMigrate 加列，老行为空），同原因不重复记事件 / 通知；成功（relay / 复探）或手动恢复即清除。
- 不计入升级：升级时 failed 模型与渠道模型总数都扣掉 `model_missing`，配置问题不拖停整渠道。
- 模型级总开关关闭或拿不到模型名时忽略（与 v1 对 404 一致）。
- 通知 Root：「外部渠道「X」（#N）的上游不提供模型 M…请从渠道模型列表移除或检查上游分组」，限频键按渠道 + 模型。
- 前端：「N 个模型暂停」tooltip 对 `model_missing` 提示改配置；模型列上游不提供的模型标红、故障暂停标黄；健康事件新增「上游不提供模型」；七语言二开文案。

验证：

- Go：新增 `TestClassifyUpstreamModelMissing`（错误码 / 404 文案 / 400 文案命中，400 参数错仍忽略，网关自身 404 不算）、`TestChannelModelHealthUpstreamModelMissing`（一次即暂停、原因落库、同原因不重复事件、3 个 model_missing 不升级而唯一真实模型故障才升级、成功清原因、列表装配带原因、开关关闭忽略）；旧用例「真实流量 404 model not found 忽略」「探测 400 unsupported model 计 transient」按新语义改为 model_missing，并补「真实流量 404 与模型无关仍忽略」。`make test-db` 全量 54 个包 ok、无失败。
- 前端：渠道模块 54 个文件 514 个用例通过（新增 tooltip 原因文案、工具函数）；typecheck 通过；改动文件 oxlint 无 error；`i18n:sync` 后上游 locale 无 diff。
- 开发库实测（本分支 API 跑在 3000 连 dev schema）：#20 上 `gpt-4o` 第一次 404 → 模型级 `failed`、`fail_reason=model_missing`、事件 `model_missing`、日志打出通知内容；第二次 503（分组下无可用渠道）；`gpt-5.6-terra` 仍 200。本地 root（#1）没绑邮箱也没配其他通知方式，日志「用户 1 没有绑定邮箱，未发送邮件通知」，通知未实际送出——生产是否送达取决于 id 最小 root 的通知设置。

## 遗留

- 生产发版后迁移会按生产慢探配置自动打开定时测试（若慢探开着）；发版报告里要提示管理员确认间隔与模式。
- 快探地址系统性失败的渠道：每次进入 api failed 都会发一次推理确认（默认 30s × 3 = 90s 一次），并持续写 `probe_failed / probe_conflict` 事件；看到 `probe_conflict` 应把该渠道的探测地址改成上游真实可达的 GET 接口，或关掉快探。
- 健康通知（渠道暂停 / 恢复、上游不提供模型）只发给 id 最小的 root；发版前确认该账号的通知方式（邮件需 SMTP，或配 Webhook / Bark / Gotify）。
- 只有配错的渠道能接某模型时，`/v1/models` 与模型广场仍列出该模型（两者只看 abilities），客户请求得 503，直到管理员按通知改配置；黑鹰 12-11 决定不做按健康态隐藏。
- 错误策略的其他类别还没接进分类器（目前除模型不存在外，范围判定只看状态码、错误码与账户关键词）。
- 模型级状态按请求模型名计；渠道改名 / 删模型后的遗留行不影响派发（不会命中），只在列表与升级计数里多算，手动恢复可清。
- `docs/tokenfunc/channel-availability.md`（外部 = 软屏蔽状态机、非外部 = 上游自动禁用）待黑鹰同意后新增。
