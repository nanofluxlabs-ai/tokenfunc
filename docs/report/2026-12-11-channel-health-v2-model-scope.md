# 渠道可用性 v2 最终实施方案：一个调度器、一个裁判、模型级软屏蔽

- 日期：2026-12-11
- 类型：方案设计（最终版）
- 状态：已实施（2026-12-11，分支 worktree-feat-channel-health-v2）。与本文的差异——黑鹰已拍板：内测阶段不做影子模式，P2–P4 一次上线、只留总开关回退；error-policy 的渠道冷却已删除，临时屏蔽统一由本状态机负责。实施中调整、黑鹰 12-11 已确认：推理确认失败按范围处理（测试模型 5xx 只计入该模型，不整渠道暂停；4.5 原文是确认失败即整渠道暂停）。细节见 worklog 2026-12-11-feat-channel-health-v2.md
- 前置：`docs/worklog/2026-12-10-fix-channel-health-api-follows-inference.md`（方案 A 止血，已合 main 待发版）
- 涉及：`controller/channel-test.go`、`controller/channel_health_probe.go`、`service/channel_health*.go`、`service/relay_error.go`、`model/channel_health_*.go`、`model/ability.go`、`model/channel_cache.go`、`setting/operation_setting/monitor_setting.go`、`web/src/features/channels`、`web/src/features/system-settings/request-policies/channel-health-section.tsx`

## 0. 结论与决策

一句话：**外部渠道的可用性只由一个状态机裁定（上游自动禁用 / 自动启用对外部渠道退场），证据先分「渠道级 / 模型级」再计数，模型坏只屏蔽模型，渠道坏才屏蔽渠道，两级同一张表；周期推理测试并入上游定时测试调度器，快探只做触发器。**

四个待定点，本方案直接给定（都是推荐默认，可在实施前改）：

| # | 决策 | 定 | 理由 |
|---|---|---|---|
| ① | 外部渠道 relay 失败是否仍走上游硬禁用 | **不走**，只走状态机 | 消灭双裁判；渠道级证据（401 / 连不上 / 余额耗尽）在状态机里同样即时暂停，效果不弱于硬禁用，且能自动恢复 |
| ② | 模型级 → 渠道级升级阈值 | `min(3, 渠道模型数)` 个模型 failed，且其中 ≥ 2 个在 600s 内进入 failed | 兜住「上游整体 5xx 但还没出渠道级证据」；小渠道（≤ 3 个模型）全坏即升级 |
| ③ | 外部渠道测试模型 | **必填一个**，留空保存时自动选基准价最低的模型并提示 | 它只回答「渠道活着吗」，模型级问题由真实流量 + 定向复探负责 |
| ④ | 慢探是否并入上游定时测试 | **并入**，删掉 `external_slow_probe` 任务与整段设置 | 两个调度器调同一个 `testChannel`，只差处置方式；留两套必给维护者制造困惑 |
| ⑤ | 软屏蔽与硬禁用是否合并 | **合并到软屏蔽**：外部渠道的自动禁用 / 自动启用全部由状态机接管，`channels.status` 只剩人工启停；渠道级与模型级共用一张二开表，不借 `abilities.enabled` | 见 4.3；v3 再评估把所有渠道都收进状态机、退掉 `is_external` 开关 |

## 1. 问题回顾（细节见 git 历史里本文件的上一版）

```
v1 现状
  快探 GET ──────────→ api 维度 ──┐
  慢探(1 个模型) ─────→ inference ─┼→ 任一 failed ⇒ 整渠道暂停派发
  relay 任意模型 5xx ─→ inference ─┘
  同时：上游 ShouldDisableChannel 对同一次失败再判一次 ⇒ 硬禁用（双裁判）
  同时：上游定时测试与慢探是两个调度器（靠「慢探开着就跳过外部渠道」避让）
```

三类误伤：① 单模型 5xx（真实流量或恰好是测试模型）暂停整渠道；② 快探 GET 与推理 POST 不一致（探测地址 / 协议 / 多 key）导致误判与震荡；③ 双裁判让模型级屏蔽可被硬禁用绕过。社区（one-api / new-api）同样停留在渠道级，应对是拆渠道或关自动禁用；LiteLLM 的 cooldown 按 deployment（模型 × 提供方）计并按错误类型分阈值，与本方案同构。

## 2. 目标与边界

| 做 | 不做 |
|---|---|
| 单模型故障只影响该模型在该渠道的派发 | 全模型轮探 |
| 渠道级故障 ~90s + 一次推理内发现 | 改上游 `channels.status` 语义（仍是软屏蔽） |
| 快探无独立否决权 | 非外部渠道的模型级健康（沿用上游自动禁用，v3 评估） |
| 一个调度器、一个裁判、一段设置 | 动计费 / 分组定价 |
| 坏模型靶向复探、relay 一次成功即清 | 跨渠道的模型全局下线 |

## 3. 目标架构

```
                 ┌──────────────── 证据来源 ────────────────┐
                 │ relay 失败/成功（带请求模型名）           │
                 │ 定时测试：活性探针（测试模型） + 定向复探 │
                 │ 快探 GET：仅触发「推理确认」              │
                 │ 手动测试                                 │
                 └──────────────┬───────────────────────────┘
                                ▼
                  ClassifyChannelHealthFailure → (Verdict, Scope)
                                │
            ┌───────────────────┼───────────────────┐
            ▼                   ▼                   ▼
      Scope=channel        Scope=model           ignore
   渠道级 inference    (channel, model) 状态    不计数
   连败阈值/永久即停   连败阈值 → model paused
            │                   │
            │        ≥ min(3,N) 个 failed 且 2 个在 600s 内 ──→ 升级为渠道级
            ▼                   ▼
   channelDispatchPaused   channelModelDispatchPaused[ch][model]
            └─────────┬─────────┘
                      ▼
      分发门（内存缓存路径 + DB 路径）跳过
   api 维度 = 纯信息（徽章），不参与派发判定
```

## 4. 详细设计

### 4.1 证据分层

`ClassifyChannelHealthFailure(err, source, model)` 返回 `(Verdict, Scope)`。relay 入口传 `relayInfo.OriginModelName`（与分发缓存键一致），探测入口传被测模型。

```
Scope=channel  IsChannelError（key / 覆盖规则 / 模型映射配置坏）
               ErrorCodeDoRequestFailed（连不上 / TLS / 握手超时）
               401；命中 AutomaticDisableKeywords（余额耗尽、封号、无权限）
Scope=model    5xx（502 / 503 / 504 含）
               探测请求的 4xx（400 / 404 / 422：该模型在该渠道不可用）
               408 / 读响应阶段超时
ignore         429；真实流量的 4xx；网关自身错误（ErrorTypeNewAPIError）
```

### 4.2 调度合并：慢探并入上游 `channel_test`

- 删除 `externalSlowProbeHandler`、`runExternalSlowProbeTask`、`ExternalChannelSlowProbe*` 四个配置项与设置区「推理探测」整段；`systemTaskCleanup` 顺带清理遗留 `external_slow_probe` 任务行。
- `selectChannelsForAutomaticTest`：外部渠道**在任何模式下都入选**（`auto_ban_only` / `passive_recovery` 只约束非外部渠道），去掉「慢探开着就跳过」那段。
- `performChannelTests` → `testChannelForHealthCheck`：外部渠道分支把结果交给 `service.RecordChannelInferenceProbe`（Scope=channel，测试模型即活性探针），不调 `DisableChannel`；成功且渠道处于上游自动禁用态时仍走 `EnableChannel`（接管历史遗留，现有逻辑）。
- 同一轮里追加**定向复探**：对该渠道处于 model failed 的模型逐个 `testChannel(model)`，每渠道每轮上限 `ModelReprobesPerRound`（默认 10，按 `last_probe_at` 最旧优先）；结果 Scope=model。
- 间隔：沿用上游 `AutoTestChannelMinutes`（float，0.5 = 30s），下限改为 0.5；生产当前慢探 300s ⇒ 迁移时写 5。
- 一次性迁移（option 加载时）：若 `external_channel_slow_probe_enabled=true` 且 `auto_test_channel_enabled=false`，则置 `auto_test_channel_enabled=true`、`auto_test_channel_minutes = slow_seconds / 60`，并删掉旧 key；日志打一行说明。

### 4.3 健康态单表：渠道级与模型级同一张表、同一个状态机

不新建模型级表。把现有二开表 `channel_health_states` 的主键从 `channel_id` 改成 `(channel_id, model)`：`model = ''` 的行是渠道级（沿用 api / inference 两个维度），有模型名的行是模型级（只用 inference 维度字段，api 列留 unknown）。两级共用同一套字段、同一个 `applyHealthResult` 流转和同一个事件表。

```
channel_health_states（PostgreSQL only，二开表）
  channel_id int, model varchar(255) default ''      PK(channel_id, model)
  api_health, inference_health, *_fail_count, *_success_count,
  last_*_probe_at, last_*_error, updated_at           （现有列不变）
  failed_since bigint default 0                        （新增：进入 failed 的时间，升级规则用）
channel_health_events 加列 model varchar(255) default ''（渠道级事件留空）
```

迁移：PG `ALTER TABLE ... ADD COLUMN model`、`failed_since`，重建主键（二开表，可直接 `ALTER TABLE ... DROP CONSTRAINT / ADD PRIMARY KEY`，幂等判断已存在）；老数据 `model` 自动为 `''`，即原渠道级行，无需回填。

为什么不用上游 `abilities.enabled` 承载模型级（黑鹰 12-11 问过）：那一列表达的是运营意图，管理员编辑渠道会删表重建、手动启用会一键置 true，健康态随之丢失；它没有计数器列，加列等于改上游表；`enabled=false` 让模型从 `/v1/models` 与模型广场消失，分发器按「没配」返 404，SDK 不重试，一次临时 5xx 变成客户眼里的「模型不存在」。软屏蔽返 503、模型目录不变。

进程内：`channelDispatchPaused map[int]struct{}`（渠道级，现有）与 `channelModelDispatchPaused map[int]map[string]struct{}`（模型级）都由 `SaveChannelHealthState` 按行的 `model` 是否为空同步；`channelInferencePending` 语义扩为「该渠道有任何待 relay 成功清除的状态」（渠道级计数 / failed、api failed、任一模型 failed）。随渠道缓存周期从库重建，多实例收敛窗口与 v1 相同。

### 4.4 升级与降级

```
升级：同渠道 failed 模型数 ≥ min(EscalateFailedModels=3, 渠道模型总数)
      且其中 ≥ 2 个的 failed 进入时间在 EscalateWindowSeconds=600 内
      ⇒ 渠道级 inference failed，source=escalation，detail 列模型
渠道级恢复后不清模型级状态：各模型靶向复探 / relay 成功各自恢复
渠道级证据（401 / 连不上）直接暂停整渠道，不经模型级
```

### 4.5 快探降为触发器

```
快探连败达阈值（默认 3）或 401
  ├─ 不暂停派发；立即入队一次「推理确认」（测试模型），同渠道去重、已 paused 不发
  ├─ 确认失败 ⇒ 渠道级 inference 直接 failed（两个独立证据）⇒ 暂停
  └─ 确认成功 ⇒ api 置 ok；记 probe_conflict「接口探测与推理结果矛盾，检查探测地址 / 协议」
IsDispatchPaused = inference failed || 模型级命中；api 维度退出判定
```

设置区把快探挪到「定时测试」下作子项「接口预检」，文案改为「失败后触发推理确认，不直接暂停派发」。

### 4.6 恢复

| 状态 | 恢复条件 |
|---|---|
| 模型级 failed | 该模型 relay 一次成功立即清；或定向复探成功达 `ModelRecoverThreshold`（默认 1） |
| 渠道级 inference failed | 任意模型 relay 成功 / 活性探针成功 / 手动测试成功一次即 ok（v1 语义） |
| api failed | 推理成功联动置 ok（方案 A 保留）；快探连续成功达阈值 |

### 4.7 与上游自动禁用的分工

```
非外部渠道：上游原样（ShouldDisableChannel 硬禁用、定时测试自动启用）
外部渠道：  ProcessChannelError 跳过 ShouldDisableChannel，只走状态机软屏蔽
            定时测试成功仍可自动启用历史上被硬禁用的外部渠道
```

写进 `docs/tokenfunc/channel-availability.md`（新页，需黑鹰同意新增文档）一句话给维护者：外部 = 软屏蔽状态机，非外部 = 上游自动禁用。

### 4.8 事件与通知

事件 kind 新增 `model_paused` / `model_resumed` / `escalated` / `probe_conflict`。渠道级暂停 / 恢复通知维持现状；模型级只记事件不通知（防刷屏），升级为渠道级时通知并列出模型。

### 4.9 前端

- 渠道列表徽章：`API ↑/↓`（tooltip 改为纯信息）、`Inference ↑/↓`（渠道级）、新增 `N 模型暂停`（tooltip 列模型 / 原因 / 时间）。复用 `StatusBadge` + `Tooltip`，不新造组件。
- 模型列：被屏蔽模型弱化色 + hover 原因。
- `GET /api/channel/:id/health/events` 带 `model`，事件列表加列。
- 渠道表单：外部渠道测试模型必填；留空保存时后端自动选基准价最低模型并在响应里提示。
- 设置区：删「推理探测」段；「定时测试」段增加说明「外部渠道按软屏蔽处置」、模型级子项（开关 / 影子 / 阈值 / 复探上限 / 升级阈值与窗口）、「接口预检」子项。
- 7 语言包。

### 4.10 配置项（`MonitorSetting`，加进 `ExternalProbeOptionKeys` 白名单）

| key | 默认 | 说明 |
|---|---|---|
| `external_channel_model_health_enabled` | false | 模型级总开关，关闭时模型级结果并入渠道级（v1 行为） |
| `external_channel_model_health_shadow` | true | 影子模式：只记事件不屏蔽 |
| `external_channel_model_fail_threshold` | 2 | 模型级连败阈值 |
| `external_channel_model_recover_threshold` | 1 | 模型级复探恢复阈值 |
| `external_channel_model_reprobes_per_round` | 10 | 每渠道每轮定向复探上限 |
| `external_channel_escalate_failed_models` | 3 | 升级阈值（取 min 于渠道模型数） |
| `external_channel_escalate_window_seconds` | 600 | 升级窗口 |
| `external_channel_fast_probe_confirm_enabled` | true | 快探失败触发推理确认（关闭则快探只记事件） |
| 删除 | — | `external_channel_slow_probe_*` 四项 |

## 5. 分发路径

```
内存缓存  GetRandomSatisfiedChannel(group, model)
   候选 → excludeDispatchPausedIDs → excludeModelPausedIDs(候选, model)
   归一化模型名回退路径同样过两道门
DB 路径   GetChannel(group, model)
   abilities → excludeDispatchPausedAbilities 一次查询：
   JOIN channel_health_states ON channel_id AND model IN ('', <请求模型>) AND inference_health='failed'
   （model='' 命中 = 渠道级暂停，model=<请求模型> 命中 = 模型级屏蔽）
无候选时走现有 ClassifyGroupModelAvailability：模型级屏蔽归「暂时不可用 → 503」
```

性能：内存路径多一次 map 查找；DB 路径仍是一次主键 JOIN（v1 已有，只是条件多一个 `model IN`）。

## 6. 实施顺序与估时

```
P0  ✅ 方案 A（12-10）：api 随推理恢复，止血                                        已合 main
P1  调度合并 + 单裁判 + 测试模型必填                                    1.5 天   低风险，先消重叠
    - 删慢探任务与设置，外部渠道并入 channel_test，option 一次性迁移
    - ProcessChannelError 外部渠道跳过 ShouldDisableChannel
    - 外部渠道测试模型校验 + 自动选最便宜
    - 单独发版，观察 2 天
P2  证据分层 + 单表主键迁移 + 模型级状态 + 升级 + 定向复探 + 分发门（影子默认开） 2.5 天
P3  快探降为触发器 + 推理确认                                           1 天
P4  前端（徽章 / 模型列 / 事件列 / 设置区 / 表单 / 语言包）                 2 天   与 P2-P3 并行
灰度  P2-P4 发版后影子 1 周 → 关影子生效 → 2 周后回顾升级阈值与复探成本
```

每个 P 一个分支一个 PR，P1 独立发版；P2-P4 可合成一个发版。

## 7. 验证与灰度

- PG 测试（扩展 `service/channel_health_test.go`，不新开多层文件）：分类器 `(Verdict, Scope)` 表测；单模型 2 次 5xx 只屏蔽该模型且两条分发路径其余模型可派发；该模型 relay 成功即清；升级正反例（含 ≤ 3 模型小渠道）；渠道级 401 直达暂停；快探连败 → 确认失败即停 / 确认成功 `probe_conflict`；定向复探只探 failed 模型且受上限；影子模式不改集合；option 迁移幂等；`channel_health_states` 主键迁移幂等（启动两次无 ALTER）且老行 `model=''` 仍作为渠道级生效。
- `controller` 测试：`selectChannelsForAutomaticTest` 外部渠道全模式入选；`testChannelForHealthCheck` 外部渠道不调 `DisableChannel`。
- 前端 vitest：徽章聚合、模型列弱化、设置表单校验与删除项不再渲染。
- 影子期验收指标：`model_paused` 事件数；若生效会屏蔽的 (渠道, 模型) 数；误伤率 = 被标 failed 后 5 分钟内 relay 成功的比例（目标 < 5%）；`probe_conflict` 出现的渠道（修探测地址）。

## 8. 风险

| 风险 | 处理 |
|---|---|
| 上游整体 5xx 时第一波请求落到坏渠道，直到升级 | 快探 90s 内触发推理确认直达渠道级暂停；升级阈值可调 |
| 请求模型名 `gpt-4o` / `gpt-4o@think` 各算一条 | 分发就是按请求名，接受；归一化回退路径同样过门 |
| 定向复探成本 | 上限可调；复探 `max_tokens=16` 的 `hi`，与现有测试同量级 |
| 外部渠道不再被「自动禁用」，管理员习惯变化 | 徽章 + 事件给足信息；文档页说明分工 |
| 定时测试间隔 float 分钟表达 30s 不直观 | 设置区显示换算秒数 |
| 多实例窄窗口仍可能派发到坏模型 | 与 v1 同窗口；DB 路径实时查表无此问题 |
| 主键从 `channel_id` 改为 `(channel_id, model)` 的迁移 | 二开 PG 表、数据量小（每渠道一行）；迁移脚本先判断约束是否已存在，启动两次验证幂等；`GetChannelHealthState(channelId)` 等渠道级读写统一加 `model = ''` 条件，靠 PG 测试兜底 |

## 9. 参考

- new-api 社区：[#5420 冷却半开恢复提案](https://github.com/QuantumNous/new-api/issues/5420)、[#6078 自动禁用后不切换](https://github.com/QuantumNous/new-api/issues/6078)、[#3298 测试硬编码非流式导致误判](https://github.com/QuantumNous/new-api/issues/3298)
- one-api 社区：[#2222 新的可用性测试机制](https://github.com/songquanpeng/one-api/issues/2222)、[LINUX DO「以模型为单位管理渠道」](https://linux.do/t/topic/261320)
- LiteLLM：[Router reliability（per-deployment cooldown、allowed_fails_policy）](https://docs.litellm.ai/docs/router/learn/reliability)
