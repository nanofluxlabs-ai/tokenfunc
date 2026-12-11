# 响应体字段剥离 + 模型名还原（可配置）

- 日期：2026-12-11
- 分支：main
- PR：（直接在 main 开发）
- 关键 commit：见提交记录（后端 / 前端各一条）

## 背景

黑鹰发现 #39（aspirinz deepseek）经 `/v1/messages` 的响应里带 `usage.billing_usage.openai_usage.cost`，等于把进货成本给了客户。生产抽测 13 条渠道，11 条有泄漏，根因有三：

1. 客户端格式与上游相同时（OpenAI→OpenAI / Claude→Claude），`relay-openai.go` 等直接把上游 body 原样写回，上游 id / model / 私有字段（apismile 的 `routing.serving_pipereplica`、`usage.latency_checkpoint`，aspirinz 的 `usage.cost`）全部透出。
2. 跨格式转换时，new-api rc.52 起 `ClaudeUsage` / `Usage` 结构体上的 `billing_usage`、`usage_semantic`、`usage_source`（网关内部结算快照）带 json tag，被序列化给客户端。
3. model_mapping 后从不把 `model` 改回客户请求名，tokenwoo 的 `-sl` / `-an` 后缀、`deepseek-v4.1-flash-1017` 等上游名外泄。

黑鹰要求剥离项做成配置（接新渠道发现泄漏不改代码），并放在请求处理现有的「响应头」分区，不新开页面。

## 设计取舍

- 响应体默认放行 + 黑名单，与响应头默认收口相反：厂商扩展里大量是功能字段（DeepSeek `reasoning_content`、`prompt_cache_hit_tokens`，Anthropic `iterations`），白名单会悄悄弄坏客户功能，比漏一个字段更难发现。黑鹰确认。
- 剥离按全局配置，不做渠道级：泄漏的字段对哪个渠道都不该外露，没有需要按渠道豁免的场景。
- id 替换做开关、出厂关（黑鹰确认）；只换 Chat Completions 与 Claude Messages 的 id，Responses API 的 id 会作为 `previous_response_id` 回传上游，替换会破坏多轮。
- 计费不受影响：用量在各 handler 里从上游数据取得后才写出，过滤只作用于写给客户端的字节。

## 变更

后端：

- 新包 `setting/response_body_setting`：`filter_enabled`（出厂 true）、`strip_fields`（出厂 `**.billing_usage` / `**.usage_semantic` / `**.usage_source` / `**.usage.cost` / `routing` / `**.usage.latency_checkpoint`）、`restore_model_name`（出厂 true）、`replace_response_id`（出厂 false）；注册为请求策略选项（`model/request_policy.go` 默认值 + `IsRequestPolicyOption`）。
- `service/response_body_filter.go`：路径规则（点分段，`*` 一段含数组下标，`**` 任意层，`#` 注释），gjson 遍历 + sjson 删除，按字段名字节预筛，非 JSON 原样返回；model 还原覆盖 `model` / `message.model` / `response.model` / `modelVersion`。
- `middleware/response_body_filter.go`：包一层 gin writer 作为 relay 响应的唯一出口——JSON 整体缓冲后处理并重算 Content-Length，SSE 按行改写 `data:` 事件（跨写入拼行），其余类型与带 Content-Encoding 的响应透传；挂在 `/v1` HTTP relay、`/v1/responses`、`/v1beta` Gemini、`/pg` 上，WebSocket 路由不挂。

- WebSocket 补齐（黑鹰要求与 responses / chat / anthropic 同一套逻辑）：Responses WS 与 Realtime 原本把上游帧原样转给客户端，会漏上游私有字段与映射后的模型名（`billing_usage` 等网关字段只在重新序列化 DTO 时出现，WS 不会带）。过滤器构造收敛为 `service.NewResponseBodyFilter`，HTTP 中间件、Responses WS（`writeClient` 与终止帧统一走 `clientFrame`，每次 create 按其模型重建过滤器）、Realtime（`writeClient` 闭包）三处共用；模型名路径补 `session.model`（Realtime 会话事件）。

前端：

- 请求处理「响应头」分区改名「响应头与响应体」，同一表单、同一次保存：新增响应体过滤开关、剥离名单文本框（恢复默认、路径校验）、还原模型名与替换 id 两个开关，总闸关闭时置灰并红字提示；只提交变化的 key。
- 7 个 TokenFunc 语言包新增 13 个 key，`bun run i18n:sync` 归位。

## 验证

- `GOWORK=off go build ./...`、`gofmt -l` 无输出；`go test ./middleware ./router ./service ./relay/helper` 与 `./model -run RequestPolicy` 过。新增 `middleware/response_body_filter_test.go`：默认剥离 + 模型还原 + Content-Length 重算、id 替换、总闸关闭原样、`*` 数组通配、SSE 跨写入拼行与 PING / `[DONE]` 透传、非 JSON 透传。
- WebSocket：`relay/responses_websocket_test.go` 新增用例，经真实 websocket 对写出 `response.completed` 帧，断言 `usage.cost` / `billing_usage` 被剥、`response.model` 还原、Responses id 不替换；`go test ./relay/... ./router ./middleware ./service` 全过。本地 mock 上游不支持 WS，未做 WS 端到端。
- 前端：`bunx vitest run src/features/system-settings/request-policies` 4 文件 72 用例过（新增剥离名单只提交变化 key、总闸置灰用例），`bun check -b` 无类型错误，改动文件 oxlint / oxfmt 通过。
- 本地 `make api` + bun mock 上游（返回 `usage.cost`、`latency_checkpoint`、`routing`、`reasoning_content`、上游 model 名）经渠道 15：默认下 chat 非流式 / 流式 / messages 均只剩协议字段与 `reasoning_content`、model 为请求名、Content-Length 与实际字节一致；`PATCH /api/option/request_policy` 依次切换 id 替换、自定义名单、总闸关闭，均即时生效；日志 quota 不变。渠道 15 模型列表与磁盘阈值已恢复。

## 遗留

- 生产要等本版发布后生效；发版后用抽测脚本（会话 scratchpad `leak/probe.sh` 的做法）对 #13 / #16 / #34-#39 复测。
- #16 aspirinz claude：客户发 `hi` 却计 9121 cache_read（上游注入的 Claude Code 系统提示），客户替供应商隐藏提示买单，待黑鹰决策。
- #29 apipros ds 走 `/v1/messages` 上游返回 HTML，渠道配置待查。
- WebSocket 只有单测、没有端到端；发版后用 Codex CLI 走生产 codex 渠道复测一次。
