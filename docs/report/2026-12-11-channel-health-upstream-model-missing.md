# 上游不提供渠道配置的模型：暂停该模型并提醒改配置

- 日期：2026-12-11
- 类型：修改方案（渠道可用性 v2 的补充）
- 状态：黑鹰 12-11 已确认（选 A：返回 503；通知沿用现有 NotifyRootUser：发给 id 最小的 root，按其个人通知设置的方式送达）
- 起因：本地验证 v2 时，外部渠道 #20 的模型列表含 `gpt-4o`，上游返回 `404 model_not_found`（"Model "gpt-4o" is not available for this group"）；按现规则真实流量 4xx 一律忽略，健康态无变化，每个 `gpt-4o` 请求都先在 #20 失败一次
- 前置：`docs/report/2026-12-11-channel-health-v2-model-scope.md`（v2 已合 main a3cc0f656）

## 0. 结论

上游不提供渠道配置的模型，**根因是我们的渠道配置错**（模型列表写多了），根治是人改配置；但运行时不能让客户为配置错误买单。处置：

```
上游返回「模型不存在」（真实请求或探测，带模型名）
   ├─ 立即（1 次）暂停该模型在该渠道的派发          ← 确定性错误，重试不会变
   ├─ 通知 Root：「渠道 #N 上游不提供 X，请从模型列表移除或检查上游分组」
   ├─ 列表徽标原因写「上游不提供该模型」，与 5xx 故障区分
   ├─ 不计入升级（不因配置错拖停整渠道）
   └─ 恢复：定时测试定向复探成功 / relay 成功 / 手动恢复；不自动改模型列表
```

不自动从模型列表删 / 不置 `abilities.enabled=false`：模型列表是运营意图，上游可能只是临时下架或换分组，自动删了它恢复后也不会自己加回来（与 v2 方案 4.3「不借 abilities.enabled」一致）。

## 1. 识别「模型不存在」

复用上游错误策略内置表已有的口径，抽成一处常量，两边共用（不再各写一份）：

| 条件 | 来源 |
|---|---|
| 错误码 / type 命中 `model_not_found`、`model_not_exist`、`not_found_error` | 内置规则 `builtin:model-not-found-code` |
| 状态码 400 / 404 且消息命中 `model not found`、`does not exist`、`no such model`、`unsupported model`、`model is not available`、`不存在`、`暂不支持` | 内置规则 `builtin:model-not-found-text` |

- 只看上游返回（错误来源 upstream），网关自身的 404（分组没挂该模型）不在此列——那种请求根本没到上游。
- 不依赖错误策略的 `mode`：`mode=off` 时健康态也照样识别。
- 其余 4xx（400 参数错、413、内容审核等）仍然忽略，规则不变。

## 2. 状态机改动

| 项 | 现状 | 改为 |
|---|---|---|
| 判定 | relay 4xx → ignore；探测 4xx → transient（模型级，连败 2 次） | 新增判定 `model_missing`：relay 与探测一致，**模型级、立即 failed** |
| 范围 | — | 恒为模型级；拿不到模型名或模型级总开关关闭时**忽略**（不把配置错算到整渠道头上，与 v1 对 404 的处理一致） |
| 升级 | failed 模型都计入 | `model_missing` 的模型**不计入**升级：多个模型配错不代表渠道故障 |
| 原因落库 | 只有 `last_inference_error` 文本 | `channel_health_states` 加列 `fail_reason varchar(32) default ''`（模型级行用；`model_missing` / 空），升级计数与前端徽标据此区分 |
| 事件 | `model_paused` | 新事件类型 `model_missing`（模型级），detail 为上游原文 |
| 通知 | 模型级暂停不通知 | `model_missing` 进入时通知 Root，限频键按「渠道 + 模型」，同一对每小时最多一条 |
| 恢复 | 复探 / relay 成功 / 手动 | 不变。复探每轮会再测一次该模型（上游 404 很快，成本可忽略），上游加回来后自动恢复 |

加列走 AutoMigrate（`ADD COLUMN ... DEFAULT ''`），老行为空，幂等，无需回填。

## 3. 客户可见行为

| 场景 | 现状 | 改后 |
|---|---|---|
| 同分组还有别的渠道能接该模型 | 每个请求先在配错的渠道失败一次再重试换渠道（多一次延迟，耗重试预算） | 第一次之后直接走别的渠道，客户无感 |
| 只有配错的渠道能接 | 每次 404 `model_not_found`，运营不知情 | **待定（见 5）**：503「暂时不可用」或 404「模型不存在」；运营收到通知去改配置 |

## 4. 前端

- 「N 个模型暂停」tooltip：`fail_reason = model_missing` 的模型标「上游不提供该模型，请从模型列表移除或检查上游分组」，其余仍显示「原因：<错误>」。
- 模型列：`model_missing` 的模型用 danger 色（配置问题），5xx 暂停仍是 warning 色。
- 健康事件弹窗：新事件类型「上游不提供模型」。
- 七语言二开文案。

## 5. 待拍板：只有配错的渠道能接该模型时，返回 503 还是 404

| 选项 | 做法 | 优缺点 |
|---|---|---|
| **A. 503（已选）** | 不改分发层；模型级暂停照现有口径归「暂时不可用 → 503」 | 零额外改动；「暂时」不完全准确，但配置错当天就该修，修好前客户看到 503 可接受；SDK 会按 503 重试几次 |
| B. 404 | `ClassifyGroupModelAvailability` 在候选全被暂停时再查一次：若暂停原因全是 `model_missing` 返回 404 `model_not_found` | 对客户语义最准（确实没有这个模型）；多一次查询与一个分支，约 +30 分钟 |

## 6. 改动清单与估时（约 1–1.5 小时）

| 文件 | 改动 |
|---|---|
| `setting/operation_setting/tokenfunc_upstream_error_setting.go` | 抽出 `UpstreamModelNotFoundCodes` / `UpstreamModelNotFoundKeywords` 常量，内置两条规则改为引用 |
| `service/channel_health_classify.go` | 新增判定 `ChannelHealthVerdictModelMissing` 与识别函数（只认 upstream 来源）；`ClassifyChannelHealthScope` 对它恒返回模型级 |
| `service/channel_model_health.go` | `model_missing` 立即 failed、写 `fail_reason`、记事件、通知 Root；升级计数排除 `model_missing`；开关关闭 / 无模型名时忽略 |
| `model/channel_health_state.go` | 加 `FailReason` 列；恢复时清空 |
| `model/channel_health_event.go` | 新事件类型 `model_missing` |
| `web/src/features/channels/...` | 徽标 tooltip、模型列配色、事件类型文案、types |
| `web/src/i18n/locales/tokenfunc/*.json` | 七语言文案 |

## 7. 验证

- PG 测试（扩展 `service/channel_health_test.go`）：relay 一次 404 `model_not_found` 即暂停该模型、其余模型照常派发；网关自身 404 不触发；其余 4xx 仍忽略；`model_missing` 不计入升级（4 模型渠道 3 个 missing 不升级）；开关关闭时忽略；复探成功恢复并清 `fail_reason`；通知限频；加列迁移幂等。
- 前端 vitest：tooltip 原因文案、模型列配色、事件文案。
- 本地实测：在 #20 上 `gpt-4o` 一次 404 → 模型暂停、收到 Root 通知、徽标显示「上游不提供该模型」、`gpt-5.6-terra` 仍 200；手动恢复后再次请求重新暂停。
