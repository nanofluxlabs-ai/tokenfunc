# 上游响应头默认收口 + 渠道级响应头规则

- 日期：2026-12-10
- 分支：main
- PR：（直接在 main 开发）
- 关键 commit：见提交记录（后端 / 前端各一条）

## 背景

测试 tokenwoo 新渠道（#34 / #35）时发现客户端响应里带 `X-Tokenwoo-Request-Id`，暴露了上游供应商。用冒烟令牌实测生产 qwen4-max 更严重：`x-dashscope-*`、`x-envoy-upstream-service-time`、`x-request-id`、`req-arrive-time` 等上游头全部原样透给客户端。

根因在上游 new-api 的 `service.ShouldCopyUpstreamHeader`：非流式响应把上游全部响应头抄回客户端，只剔 Content-Length 与网关自己的 request id；流式只抄 2 个 Codex 头，不漏。渠道配置「请求与响应」页签里的 `header_override` / `param_override` header 操作只作用于发往上游的请求头，响应方向没有任何配置点。

黑鹰拍板：不改 Ingress 止血，走代码方案；规则必须是渠道级配置（换渠道不改代码），入口和请求头规则放一起；响应体覆写另立任务。

## 变更

后端：

- 新增 `service/response_header.go`：`CopyUpstreamResponseHeaders(c, src)` 成为上游响应头回写客户端的唯一入口。默认 fail-closed，只放行标准内容 / 缓存头（Content-Type、Content-Encoding、Cache-Control、ETag、Retry-After、Vary 等）加 Codex 依赖的 `X-Reasoning-Included` / `X-Codex-Turn-State`；渠道的 `response_header_override` 规则在此基础上放行 / 删除 / 改写。规则语法与 `header_override` 同构：key 为头名 / `re:正则`（不区分大小写）/ `*`，值 `true` 放行、`false` / `null` / 空串删除、字符串改写（占位符 `{upstream}` 上游原值、`{request_id}` 网关 request id，上游没给时按新增）。精确头名 > 正则 > `*`。Content-Length 与 `X-TokenFunc-Request-Id` 不受规则影响。
- 删除 `ShouldCopyUpstreamHeader`，4 个写出点（`IOCopyBytesGracefully`、流式 `StreamScannerHandler`、OpenAI TTS、MiniMax TTS）统一改调新函数；流式因此也能吃到渠道规则。
- 渠道新增列 `response_header_override`（text）：`model.Channel` 字段与 `GetResponseHeaderOverride()`；distributor 写入 `ContextKeyChannelResponseHeaderOverride`；按 tag 批量编辑支持该字段（JSON 校验 + 敏感写权限）；`channel_authz` 登记为敏感字段并参与前后值比较。

前端：

- 渠道编辑抽屉「请求与响应 → 覆盖规则」在「请求头覆盖」下新增「响应头覆盖」JSON 编辑块（填模板 / 清空），说明默认收口与规则语法；表单 schema、默认值、回填、create / update payload、已配置状态、错误定位、敏感字段列表全部与 `header_override` 同构补齐。
- 7 个 TokenFunc 语言包新增 7 个 key，`bun run i18n:sync` 归位，上游 locale 无 diff。
- 黑鹰看过页面后要求和参数覆盖一样有可视化编辑：新增 `ResponseHeaderOverrideEditorDialog`（「Visual edit」按钮打开），每行「匹配方式（头名 / 正则 / 全部）+ 头名或正则 + 动作（放行 / 删除 / 改写）+ 改写值」，正则与全部不提供改写；保存前校验头名必填、正则可编译、改写值必填；JSON ↔ 规则行互转抽在 `lib/response-header-rules.ts`。再补 9 个 key。

### 发版后追加（v2026.12.10.2 之后，黑鹰反馈默认名单写死没法维护）

- 默认放行名单从 `service` 包常量改为请求策略选项 `response_header_setting.default_allowlist`（新包 `setting/response_header_setting`，出厂值即原名单），`model.IsRequestPolicyOption` 放行该 key，`CopyUpstreamResponseHeaders` 每次按当前选项文本解析（文本不变时复用缓存集合）。
- 前端「系统设置 → 请求处理」新增「响应头」分区：一行一个头名的文本框 + 恢复默认，保存走 `PATCH /api/option/request_policy`；渠道编辑快捷选项新增「透传上游响应头」开关（写入 `response_header_override` 的 `"*": true`，复用请求头透传的同一组工具函数）；响应头覆盖块说明补一句名单在请求处理页维护。
- 定位：默认关是双方确认过的方案，这次只是把名单从代码挪到配置，行为不变。
- 再加全局总闸 `response_header_setting.filter_enabled`（出厂 true）：关闭 = 不按名单过滤、上游响应头全部透给客户端，渠道规则里的删除 / 改写仍生效；「响应头」分区顶部一个开关，关闭时名单与「恢复默认」置灰并红字提示。三层控制：全局开关 → 全局名单 → 渠道开关 / 覆盖规则。

## 验证

- `GOWORK=off go build ./...`、`gofmt -l` 无输出；`go test ./service -run CopyUpstreamResponseHeaders` 过（默认名单、放行 / 删除 / 改写 / 新增、正则大小写与优先级、通配、坏正则忽略、多值保留、nil 安全）；`go test ./relay/helper ./relay/channel/openai ./relay/channel/minimax ./middleware` 过；`make test-db PKG='./model/ ./controller/ ./middleware/'` 在真实 PG 上过（新列 AutoMigrate）。
- 前端：`bunx vitest run src/features/channels` 51 文件 496 用例过（含追加的响应头规则随保存断言）；可视化编辑补上后 `response-header-rules.test.ts`（解析 / 序列化往返、空值、坏 JSON、校验）与渠道配置测试共 114 用例过，`bun check -b` 无类型错误；`bun check -b` 无类型错误；改动文件 `oxfmt --check` 通过。`bun run lint` 在改动前的 main 上就因 `scripts/sync-i18n.mjs` 与渠道目录两个上游文件报错，与本次无关。
- 本地 `make api` + bun mock 上游（返回 `X-Vendor-Id` / `X-Tokenwoo-Request-Id` / `Anthropic-Ratelimit-Requests` / `Cache-Control`）端到端：无规则时非流式与流式都只剩 Content-Type、Cache-Control 与 `x-tokenfunc-*`；`{"X-Vendor-Id":true,"re:^anthropic-ratelimit-.*$":true}` 两头放行；`{"X-Vendor-Id":"tf-{upstream}","X-Request-Id":"{request_id}","cache-control":false}` 非流式与流式都改写成功且 Cache-Control 被删（流式的 Cache-Control: no-cache 由 SSE 固定头随后写入，预期）；`{"*":true}` 全放行，叠加 `"X-Tokenwoo-Request-Id":false` 后该头单独删除。冒烟渠道与令牌已删除。

- 名单配置化后：`go test ./setting/response_header_setting ./service ./model -run 'Allowlist|CopyUpstreamResponseHeaders|RequestPolicy'` 过；vitest 渠道快捷开关（新增响应头开关用例）/ 响应头规则 / 请求处理页 5 文件 85 用例过；`bun check -b` 无错。本地 `make api` + mock 上游：出厂名单 → 名单只留 Content-Type 后 Cache-Control 消失 → 名单加入 X-Vendor-Id 后无需渠道规则即透出 → 恢复出厂名单，均即时生效；渠道 15 / 名单 / 磁盘阈值已恢复。
- 总闸：Go 新增「开关关闭时未列头放行、渠道 false 仍删、改写仍生效」用例；vitest 设置页新增「关开关后名单置灰、只提交开关 key」用例，4 文件 63 用例过。本地端到端：开关开 → 只见标准头；关 → `X-Vendor-Id` / `Anthropic-Ratelimit-Requests` 出现而渠道 15 规则删的 `X-Tokenwoo-Request-Id` 仍不出现；开回去恢复。

## 遗留

- 生产 tokenwoo / dashscope 等渠道泄漏要等本版发布后消失；发版后用冒烟令牌复测响应头。
- `controller/video_proxy.go` 的任务媒体代理有自己的 7 头白名单，不走本入口，保持原样。
- 响应体覆写（非流式 operations / 流式逐 event）未做，另立任务。
- 前端 `bun run lint` 上游文件的既有报错未处理。
