# 上游错误策略（Upstream Error Policy）

网关把上游渠道返回的错误按语义归为五类，再按类别决定「要不要换渠道重试」「原样透传还是换成统一文案」「要不要让渠道冷却」。目标是客户不为供应商故障承担后果：渠道自己的余额、鉴权、封号、限流问题不再以原文透传给客户。上游原始报错始终完整保留在错误日志里。

起因：2026-12-10 第三方中转渠道返回 `403 insufficient balance`，网关原样透传，客户以为自己余额不足；strict 会话规则又让这几次失败没有切到同组其他可用渠道。

## 决策摘要

| 项 | 结论 |
|---|---|
| 作用范围 | 只处理来源为 `upstream`（上游非 2xx）和 `transport`（连不上上游）的错误。网关自身错误（用户额度、令牌、无可用渠道）、`channel:*` 错误不受影响 |
| 识别层 | 渠道覆盖规则 → 全局自定义规则 → 内置规则表 → `unknown`，首条命中即止 |
| 动作层 | 全局五行动作表；渠道可按类别覆盖 |
| 模式 | `off`（默认，与上游 new-api 行为一致）/ `observe`（只打标签进日志）/ `enforce`（全部生效） |
| strict 会话 | 遇 provider_fault / rate_limit / unknown 破例换渠道，成功后把会话绑定迁到新渠道 |
| 冷却 | 窗口内 provider_fault 达阈值的渠道冷却 M 分钟，软排除、跨实例一致、到期自动回池 |
| 客户可见 | 兜底错误体带网关自己的 code 与 request id，429 / 5xx 附 `Retry-After` |

## 五类语义与默认动作

| 类别 | 含义 | 换渠道重试 | 返回客户端 |
|---|---|---|---|
| `client_error` | 请求本身不合法：参数错、上下文超长、413 | 否 | 透传原文（客户要据此改请求） |
| `provider_fault` | 渠道自身问题：余额 / 额度 / 封号 / key 失效、该渠道没有这个模型、上游 5xx、连接失败 | 是 | 503 统一文案 |
| `rate_limit` | 上游限流或过载：429、529、overloaded | 是 | 429 统一文案 |
| `content_policy` | 上游内容安全拒绝 | 否 | 透传原文（客户内容触发，原文里有被拦的类别） |
| `unknown` | 没有规则命中 | 是 | 503 统一文案 |

动作字段：`retry`（是否换渠道）、`response`（`passthrough` / `fallback`）、`fallback_status`（0 表示保留上游状态码）。兜底文案按类别固定，见后端 `i18n/locales/*.yaml` 的 `upstream_error.*`。

## 内置识别表

代码在 `setting/operation_setting/tokenfunc_upstream_error_setting.go` 的 `BuiltinUpstreamErrorRules()`，后台「请求策略 → 上游错误 → 内置规则」可只读查看。求值顺序：

1. 连接失败 → provider_fault
2. 上游 error code / type：`insufficient_quota`、`billing_hard_limit_reached`、`invalid_api_key`、`authentication_error` 等 → provider_fault
3. 内容安全 code：`content_policy_violation`、`content_filter`、`prompt_blocked` 等 → content_policy
4. 限流 code：`rate_limit_error`、`overloaded_error` 等 → rate_limit
5. 模型不存在 code：`model_not_found` 等 → provider_fault（**不计冷却**）
6. 内容安全文案（限 400 / 403 / 422）→ content_policy
7. 429 / 529 → rate_limit
8. 账户类文案（内置词 + 自动禁用关键词 `AutomaticDisableKeywords`）→ provider_fault
9. 限流文案 → rate_limit
10. 模型不存在文案（限 400 / 404）→ provider_fault（不计冷却）
11. 401 / 402 / 403 → provider_fault
12. 500-599 → provider_fault
13. 上下文超长 / 413 → client_error
14. 其他 4xx（400 / 404 / 405 / 406 / 409 / 415 / 422）→ client_error

顺序要点：error code 优先于状态码，所以 OpenAI 余额用尽的 `429 insufficient_quota` 归 provider_fault 而不是限流；关键词优先于裸状态码，所以 `403 insufficient balance`、`400 Your credit balance is too low` 都归 provider_fault。

## 配置

全局配置在「请求策略 → 上游错误」，存 option（注册名 `tokenfunc_upstream_error_setting`）：

| option key | 说明 | 默认 |
|---|---|---|
| `.mode` | off / observe / enforce | off |
| `.builtin_rules_enabled` | 是否使用内置表 | true |
| `.rules` | 自定义规则 JSON 数组，先于内置表 | `[]` |
| `.actions` | 类别 → 动作 | 见上表 |
| `.strict_override_categories` | 允许打破 strict 会话的类别 | provider_fault, rate_limit, unknown |
| `.cooldown_enabled` | 冷却总开关 | false |
| `.cooldown_threshold` / `.cooldown_window_seconds` / `.cooldown_minutes` | 窗口内几次故障触发、窗口秒数、冷却分钟 | 3 / 60 / 5 |

规则字段：`name`、`category`（四类，不含 unknown）、`source`（空 / upstream / transport）、`status_codes`（如 `"403"`、`"500-599"`）、`error_codes`、`keywords`（不区分大小写子串）、`message_regex`、`channel_types`（仅全局规则）、`cooldown`（false 表示不计冷却）。非空条件之间 AND，同一列表内 OR。

渠道级覆盖在渠道编辑「请求与响应 → 覆盖规则 → 上游错误策略覆盖」，存渠道列 `upstream_error_override`（非敏感字段）：

```json
{
  "rules": [
    { "name": "relay throttled", "category": "rate_limit", "status_codes": ["403"], "keywords": ["too many requests"] }
  ],
  "actions": {
    "rate_limit": { "retry": true, "response": "fallback", "fallback_status": 503 }
  }
}
```

## 与现有机制的关系

| 机制 | 关系 |
|---|---|
| `status_code_mapping` | 在分类之前生效，分类看到的是映射后的状态码 |
| `AutomaticRetryStatusCodes` | 有分类结果且 mode=enforce 时以类别动作为准；无分类（mode=off / observe、本地错误、channel 错误）才落到状态码段 |
| 504 / 524 写死不重试、admin 钉渠道 | 优先于类别动作，不变 |
| 自动禁用（`ShouldDisableChannel`） | 不变。自动禁用是永久版，冷却是临时版；账户类关键词同源 |
| 外部渠道健康暂停 | 不变，与冷却并存；亲和路径现在也会跳过暂停和冷却中的渠道 |

## 冷却

- 计数：Redis `tokenfunc:channel_cooldown:fail:<id>`，固定窗口；成功一次清零本实例计过的数。
- 进入冷却：`tokenfunc:channel_cooldown:until:<id>`（SET NX + TTL），只有设置成功的实例发通知、写 `cooldown_started` 健康事件。
- 快照：`tokenfunc:channel_cooldown:active` HASH，各实例每 5 秒刷到本地，读路径不访问 Redis；以 until 键的 TTL 为准，手工删除 until 键即可提前解除冷却。
- 软排除：候选渠道全部在冷却中时照常派发，并记 `cooldown_bypassed` 事件（每渠道每分钟最多一条）。
- 无 Redis 时退化为进程内计数，单实例可用。

## 排查

- 错误日志 `other.admin_info.upstream_error`：`category`、`rule`（`channel:` / `global:` / `builtin:` / `fallback:` 前缀）、`action`、`enforce`、`cooldown`。
- 错误日志 `other.admin_info.request_policy[].category`：每次尝试的类别；`decision.source = upstream_error_policy` 表示重试决定来自本策略，`reason` 形如 `upstream_provider_fault`。
- 渠道健康事件 `cooldown_started` / `cooldown_bypassed`。
- 客户拿到的兜底错误 code：`upstream_provider_fault` / `upstream_rate_limited` / `upstream_content_policy` / `upstream_client_error`，message 末尾带 request id，用它查错误日志看原文。

## 灰度

1. 发版后保持 `off`。
2. 切 `observe` 看 1-2 天日志里的类别分布：`unknown` 占比、有没有把供应商文案误判成 `client_error`、429 里 `insufficient_quota` 的占比，需要时加自定义规则。
3. 切 `enforce`。
4. 再打开冷却。
