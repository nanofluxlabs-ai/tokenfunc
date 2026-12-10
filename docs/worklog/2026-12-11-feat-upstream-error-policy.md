# 上游错误策略：按语义类别决定重试、兜底文案与渠道冷却，不再把供应商错误原样透传给客户

- 日期：2026-12-11
- 分支：worktree-feat-upstream-error-policy
- PR：
- 关键 commit：

## 背景

2026-12-10 渠道 #22（第三方 Claude 中转）返回 `403 insufficient balance`，网关原样透传，客户误以为自己余额不足；同时 strict 会话规则让这 6 次失败没有切到同组其他 4 个可用渠道。

上游 new-api 对上游错误只做脱敏（遮 key / URL / IP），message / type / code 原样写回客户端，没有任何改写开关；重试决策只看状态码区间；亲和路径选渠道不检查健康暂停集合。社区 PR #5444 一刀切 503 被放弃，私有 fork 的 `PublicErrorMode` 与本方案方向一致但无渠道级覆盖 / strict 破例 / 冷却。

目标：客户不为供应商故障承担后果。三道防线共用一个「provider_fault」判定：① 换渠道重试；② 冷却让坏渠道不再被首选；③ 真失败时兜底改写（原文完整留在错误日志）。

## 变更

### 步 1 全局配置承载（后端）

- 新建 `setting/operation_setting/tokenfunc_upstream_error_setting.go`：五类语义（client_error / provider_fault / rate_limit / content_policy / unknown）、规则与动作结构、内置识别表 `BuiltinUpstreamErrorRules()`（上游 error code 优先 → 内容安全 → 429/529 → 账户关键词（合并 `AutomaticDisableKeywords`）→ model not found（不计冷却）→ 裸状态码）、默认动作表（client_error / content_policy 透传不重试，其余换渠道后 503 / 429 兜底）、`mode: off|observe|enforce`、strict 破例类别、冷却三参数；`ParseUpstreamErrorOptions` / `ParseUpstreamErrorOverride` 做整体校验。注册名 `tokenfunc_upstream_error_setting`，默认 `mode=off`。
- `model/request_policy.go` 三处一行接线：默认值、白名单、`BuildRequestPolicy` 校验 + 快照字段 `UpstreamError`。运行时读 `model.CurrentUpstreamErrorPolicy()`（新文件），不裸读注册结构体。

## 验证

- `go build ./...`（root 包因 web/dist 未构建报 embed 错误，与本次无关）、`go vet ./setting/... ./model/`、`gofmt -l` 无输出。
- `go test ./setting/operation_setting/ -run UpstreamError`、`go test ./model/ -run TestRequestPolicyDatabaseMatrix`（sqlite）通过。
- `make test-db PKG='./model/ ./setting/operation_setting/'`（worktree 独立 PG schema）：见下方记录。

## 遗留

- 后续步骤：渠道列与上下文、分类器、重试决策与 strict 破例、兜底改写、冷却、亲和路径修补、前端、设计文档。
