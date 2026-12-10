# 上游错误策略：按语义类别决定重试、兜底文案与渠道冷却，不再把供应商错误原样透传给客户

- 日期：2026-12-11
- 分支：worktree-feat-upstream-error-policy
- PR：
- 关键 commit：e1b4ac39f（配置）… cb4255895（渠道抽屉）

## 背景

2026-12-10 渠道 #22（第三方 Claude 中转）返回 `403 insufficient balance`，网关原样透传，客户以为自己余额不足；同时 strict 会话规则让这 6 次失败没有切到同组其他 4 个可用渠道。

上游 new-api 对上游错误只做脱敏（遮 key / URL / IP），message / type / code 原样写回客户端，没有改写开关；重试只看状态码区间；亲和路径选渠道不检查健康暂停集合。社区 PR #5444 一刀切 503 被放弃，一个私有 fork 的 `PublicErrorMode` 方向一致但没有渠道级覆盖、strict 破例与冷却。商业网关（OpenRouter、LLM Gateway）普遍是归一 + 原文留日志。

目标：客户不为供应商故障承担后果。三道防线共用一个 provider_fault 判定：换渠道重试、冷却让坏渠道不再被首选、真失败时兜底改写。方案经同行会话评审后吸收了 error code 优先、单模型故障不计冷却、客户端断开不分类、冷却软排除、policy 优先于状态码段、复用自动禁用关键词、自定义规则前置、Retry-After、observe 模式、content_policy 透传等修改。设计文档见 `docs/tokenfunc/upstream-error-policy.md`。

## 变更

后端：

- 配置：新增 `tokenfunc_upstream_error_setting`（模式、内置表开关、自定义规则、动作表、strict 破例类别、冷却参数），接入请求策略白名单与快照；内置识别表在代码里维护，账户关键词合并 `AutomaticDisableKeywords`。默认 `mode=off`，行为与上游一致。
- 渠道列 `upstream_error_override`（text，非敏感字段），选渠道时写上下文，新增 / 编辑接口做语义校验；不支持按 tag 批量编辑。
- 分类器：每次渠道失败后按 渠道 → 全局 → 内置 → unknown 归类，只对 upstream / transport 来源、客户端未断开的请求分类；写入 `PolicyEvent.category` 与错误日志 `admin_info.upstream_error`。
- 重试决策：enforce 时按类别动作 retry / stop（504/524 与 admin 钉渠道仍优先）；strict 会话遇破例类别且有预算时解绑并放开重试，成功后绑定迁到新渠道。
- 兜底改写：只在最终写响应处改一次，OpenAI / Claude 两种协议用标准 type，code 为 `upstream_*`，message 带 request id，429 / 5xx 附 Retry-After（冷却中取剩余秒数）；退款、插件上报、错误日志都基于原始错误。
- 冷却：Redis 计数 + SET NX 进入冷却 + HASH 快照（各实例 5 秒刷新，以 until 键 TTL 为准），无 Redis 退化进程内；软排除，候选全冷却时照常派发；记 `cooldown_started` / `cooldown_bypassed` 健康事件并通知 Root。
- 亲和路径：绑定渠道处于健康暂停或冷却中时清绑定重选，strict 不再返回 503。
- 请求策略接口返回内置识别表供后台只读展示；`GetChannelOps` 返回当前模式。

前端：

- 请求策略页新增「上游错误」分区：模式、动作表、strict 破例类别、冷却参数、自定义规则表 + 编辑弹窗（保留未知扩展字段、可调序）、内置规则只读表；只提交有变化的 option。
- 渠道抽屉新增上游错误策略覆盖字段（JSON + 模板 + 可视化弹窗，复用全局分区组件，动作按类别勾选覆盖并显示继承值）；已配置标记、错误定位、列表标题旁的模式徽章。
- 七语言文案（二开 locale），上游 locale 无改动。

## 验证

环境：PostgreSQL 17.11、Redis 7.4.11、Go 1.26.10（worktree slot 4 独立 schema / Redis db）。

- `make test-db`（全部 Go 包，真实 PG + Redis）：53 个包全部 ok。新增 / 扩展用例：配置解析与校验、请求策略矩阵（含扩展字段保留与非法值拒绝）、内置表各类样本（含 `403 insufficient balance`、`429 insufficient_quota`、Anthropic `400 credit balance too low`、model not found 不计冷却）、来源过滤与客户端断开、渠道覆盖优先级、DecideRelayRetry 各分支（含 strict 破例、observe、钉渠道、504）、strict 破例清绑定并在 switch_on_success=false 时迁绑定、两种协议兜底改写与不改写场景、冷却窗口 / 到期 / 跨实例收敛 / 无 Redis / 软排除、亲和路径冷却渠道重选。
- `go vet`（controller / service / model / middleware / setting / constant / i18n / relay）通过；改动 Go 文件 gofmt 无输出；relaykit `GOWORK=off go build ./...` 通过（未改动）。
- 前端：`bunx vitest run` 全量 399 个文件、3788 个用例通过；`bun run typecheck` 无错误；改动文件 oxlint 无 error、oxfmt 通过；`bun run i18n:sync` 后上游 locale 无 diff。
- 品牌门禁 `git grep` 无命中。
- `go build ./...` 根包因 `web/dist` 未构建报 embed 错误，与本次无关。

未做：本地 `make dev` 端到端（mock 渠道返回 403 余额不足）和生产灰度验证。

## 遗留

- 上线后按设计文档的灰度顺序推进：off → observe（看 1-2 天类别分布）→ enforce → 打开冷却。
- 冷却「连续」语义是窗口内计数 + 本实例成功清零，跨实例的成功不互相清零。
- 健康事件前端列表还不认识 `cooldown_started` / `cooldown_bypassed` 两个新 kind（按原文显示）。
- 探索中发现但未处理的上游问题：OpenAI 格式透传错误不带 request id；Anthropic 错误体在 Claude 格式输出时 type 变成 `<nil>`（上游 PR #8152 在修）。
