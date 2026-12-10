# 外部渠道健康态：推理成功时联动恢复 api 维度

- 日期：2026-12-10
- 分支：main
- PR：
- 关键 commit：6bd37dc88

## 背景

黑鹰反馈：外部渠道接口探测（快探）失败进入 failed 后渠道暂停派发，之后即便慢探 / 手动测试的推理成功了，api 维度仍停在 failed，要等下一轮快探连续成功达恢复阈值（默认 2 次 × 30s）才恢复。一次真实推理走通已经证明 base_url 可达且 key 有效，这正是快探 GET 要验证的全部，api 维度不跟着恢复是状态机漏洞。

讨论过两条路：A 最小修（推理成功联动恢复 api）；B 把快探降为触发器（api 维度不再单独暂停派发，快探连续失败后立即发推理确认，确认失败才暂停）。黑鹰拍板 A。

## Bug 根因

`service/channel_health.go` 的 `recordChannelHealth` 每次只流转调用方指定的一个维度（`apiDimension` / `inferenceDimension`），两维度的恢复路径完全独立；`IsDispatchPaused` 取两维度 OR，于是推理维度恢复了、api 维度还 failed 时渠道继续暂停。触发条件：快探启用且该渠道快探失败达阈值（默认 3 次）。影响范围：所有启用快探的外部渠道，暂停时长最少多等 60s；快探系统性失败（探测地址错、上游不开放 `GET /v1/models`）的渠道则永久下线。

## 变更

- `service/channel_health.go`：推理维度记录为成功且记录后 `InferenceHealth == ok` 时，api 维度若为 failed 置 ok 并清零计数与错误（`LastApiProbeAt` 不动）；ok 态只清零未达阈值的失败计数；unknown（从未探测）不动，避免没开快探的生产突然冒出「API ↑」徽章。联动恢复记一条 api 维度的 `dispatch_resumed` 事件（source 为本次来源，detail `inference succeeded`），恢复通知的维度写成 `inference, api`。反向不联动：推理失败不碰 api。推理在 failed 态且恢复阈值 > 1 未达阈值时，api 也不动（以推理维度最终判定为准）。
- `model/channel_health_state.go`：relay 成功写库的待清除集合 `channelInferencePending` 纳入 `api_health = failed`，重试或指定渠道落到 api failed 的渠道时 relay 成功也能触发联动；`ReloadChannelHealthStates` 的查询条件原本已含 api failed，无需改。
- `setting/operation_setting/monitor_setting.go`：结构体注释补联动规则。
- 前端不改：徽章 tooltip「探测失败，已暂停派发」语义不变，事件流水前端没有展示。

## 验证

- `service/channel_health_test.go` 新增 `TestChannelHealthInferenceSuccessRestoresApiDimension`：慢探成功恢复 api（计数清零、探测时间不动、api 维度 `dispatch_resumed` 事件 source=slow_probe）；两维度都 failed 时精简渠道 relay 成功同时恢复且待清除集合清空；推理恢复阈值 2 时第一次成功不恢复 api、第二次才恢复；推理失败不碰 api；只做过手动测试的渠道 api 保持 unknown 且无事件。该用例在旧代码上失败（api 仍 failed、`LastApiError` 仍为 HTTP 502），修后通过。
- `make test-db PKG='./service -run TestChannelHealth -count=1 -v'` 8 个用例全过；`go vet ./service/ ./model/ ./setting/...` 通过；`make test-db PKG='./model ./controller ./middleware -run "Health|ChannelCache|Distribut" -count=1'` 三个包全过。
- 品牌门禁 `git grep` 为空。
- 本地 3003 冒烟未做：3003 上本地管理员密钥鉴权返回 invalid access token（同一密钥在 3000 可用，疑似两套进程连的不是同一份 token / Redis 数据），拿不到渠道列表；联动行为只靠 PG 测试覆盖。

## 遗留

- 快探系统性失败而推理正常的渠道（探测地址错、上游不开放 GET 接口、GET 被 WAF 拦）：修前永久下线，修后变成「快探 3 连败（90s）暂停 → 下次慢探（默认 300s）恢复」的周期震荡，每个周期约 210s 不可派发。运维对策是把该渠道的 `fast_probe_url` 改成上游真实可达的 GET 接口。彻底解法是方案 B（快探降为触发器，api 维度不再单独暂停派发），待有生产案例再评估。
