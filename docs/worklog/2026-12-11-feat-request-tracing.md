# 上下游调用追踪与排障：上游请求 ID、请求请求结构摘要、抓包任务

- 日期：2026-12-11
- 分支：worktree-feat-request-tracing
- PR：
- 关键 commit：6394c3fb2（L1）、6d7f3c30a（L2）、86cf7cafe（L3）、a543bdce9（前端）

## 背景

渠道 #34（tokenwoo GLM）的 stop 序列问题排查时，给不出上游请求 ID、还原不了调用示例、无法对照上游原始响应与网关返回内容，只能靠计费 token 数反推「谁截断的」。设计见 `docs/tokenfunc/request-tracing.md`（7 版方案 + tokenfunc 会话 review 13 条）。

## 变更

- L1：上游请求 ID 按 `trace_setting.upstream_request_id_headers` 提取（渠道 `trace_override` 可覆盖），两处提取收敛到 `CaptureUpstreamResponseTrace`。（请求头记录 12-12 改到系统日志，见文末「12-12 改版」）
- L2：每次上游尝试写系统日志 `event:"upstream_request"`，记 down / up / resp 三段形态（参数、消息角色与内容块类型、长度、finish、usage），不含原文、不记 hash；档位 off / errors / all，默认 errors，渠道可覆盖。
- L3：抓包任务存请求策略选项 `trace_setting.debug_captures`（不建表），范围（渠道 / 用户 / 令牌）+ 有效期 ≤ 24h；抓四段原文各头尾 32KB，写 `event:"debug_capture"`（每行 ≤ 15KB）；保存带原值冲突检测（409）、写管理审计；进度、整渠道估算接口。
- 前端：「响应头与响应体」页加上游请求 ID 头名；新页「诊断与追踪」（调用日志记录的请求头与响应头、请求结构摘要档位、抓包任务可视化 / JSON 双模式）；新建抓包任务时令牌按所选用户下拉选择（新增只读接口，不含密钥）；渠道编辑加「调用追踪覆盖」；7 种语言。

## Bug 根因

上游请求 ID 回归：上游 new-api 用同一常量 `RequestIdKey="X-Oneapi-Request-Id"` 既作下游请求 ID 头，又作提取上游 ID 的头。`febd9fbce`（2026-10-10 品牌改名）改成 `X-TokenFunc-Request-Id` 后，new-api 系第三方中转站回的 `X-Oneapi-Request-Id` 不再被提取，此后所有第三方渠道的 `upstream_request_id` 都为空。透传语义不变（是否回给客户端仍由 12-10 的响应头放行规则决定）。

## 验证

- 后端：`make test-db PKG='-count=1 ./model/ ./service/ ./middleware/ ./controller/ ./logger/ ./setting/... ./relay/... ./router/...'` 38 个包全部 ok；追踪相关用例 `go test -race -count=5` 通过（含读关并发、panic 释放名额、无任务零分配、过期任务不影响快照重建）。
- 前端：`bun check -b` 无类型错误；改动文件 oxlint / oxfmt 通过；`src/features/channels`、`request-policies`、`usage-logs`、`lib/trace-setting` 共 1100+ 用例通过。
- 本地端到端（worktree API :3004 + mock 上游）：
  - L1：mock 回 `X-Oneapi-Request-Id`，日志 `upstream_request_id` 有值，下游响应头不含上游 ID 头。
  - L2：errors 档正常请求不记、500 记一条；all 档 stop 案例请求结构摘要读出 `stop_sequences: array[1] → stop: array[1]`、`reasoning:57, text:absent, finish:stop`；日志中无原文与客户标识。
  - L3：四段齐全（流式 / 非流式），④ 为过滤后字节；凭据不泄露；>24h 拒绝、并发冲突 409、新建 / 停止审计正确。
  - 压测（ab 2000 请求、并发 32、mock 上游）：无任务 vs 整渠道抓包，吞吐约 -11%、p50 +4ms；2000 请求写出 8000 行抓包、进度计数 +2000。
  - 浏览器走查（playwright headless）：新建整渠道任务弹估算确认、列表显示「全部用户」、非法 JSON 拦截切换、停止后移除。

## 评审修复（tokenfunc 会话，2 高 3 中 4 低）

- 高：凭据擦除改为头名关键词启发式 + 渠道密钥原文替换（URL / 头值 / 正文头尾）；`expected` 比对挪进写入事务加行锁读库，`debug_captures` 强制带 expected。
- 中：请求结构摘要解析与写出挪到后台协程（请求协程只取请求体）；创建人 / 创建时间服务端打戳；整渠道估算 3 秒超时，失败提示「无法估算」。
- 低：抓包头部个数封顶 40 且超长行去掉 headers；不可重放的上游请求体标注 `body:"unavailable"`；进度刷 Redis 失败时把增量加回、配置里已删除的任务清掉计数器；文档注明 `attempt` 是 HTTP 调用序号。
- 验证：230KB agent 请求 ab 600 次 / 并发 16，请求结构摘要 all 档相对 off 档 p50 39ms → 44-45ms（同机 CPU 争用）；抓包用例新增「自定义头 / 正文里的渠道密钥不出现在任何抓包行」断言；`TestRequestPolicyDatabaseMatrix` 覆盖陈旧 expected 被拒、过期任务不影响重载。

## 复核修复（tokenfunc 会话复核 b23b395d5：可合并，余 1 中 3 低）

- 中：请求结构摘要队列加在途字节预算（64MB），超出时不带请求体、请求结构摘要标 `skipped_over_budget`；下游存储引用也计入预算（关闭后数组仍被队列引用、不在内存统计里）。
- 低：限流头（`x-ratelimit-*-tokens` 等）对凭据关键词规则豁免；头尾无省略时拼接后再擦密钥，有省略时遮掉切点两侧的密钥残片；首次保存先 `INSERT … ON CONFLICT DO NOTHING` 默认行再加锁，避免无行时锁不住。

## 遗留

- L3 未覆盖 Responses WebSocket / Realtime / AWS Bedrock（不抓、不报错）；异步任务路径未专门验证抓包。
- 未在生产实测 CLS 对抓包行的采集；构造上每行 ≤ 15000 字节，上线后先开内部令牌任务确认能在 CLS 按 `request_id` 拼回。
- 抓包客户流量前需完成用户协议「排障例外」条款（黑鹰负责）。
- oncall skill（工作区根仓库 `.claude/skills/oncall/SKILL.md`）待补 `upstream_request` / `debug_capture` 的 CLS 查询语句。
- 复现 curl、后台读取 CLS 展示不在本次范围。

## 12-12 改版（黑鹰走查后）

- 请求头不再写调用日志（删除 `admin_info.trace` 与 `log_info_generate.go` 挂点）：改为每次上游调用写进系统日志 `upstream_request` 行的 `headers`（下游请求头 / 上游请求头 / 上游响应头）；一键开关 `trace_setting.record_headers` 默认开；黑名单 = 内置凭据规则 + `trace_setting.header_denylist`，命中只记头名、值 `***`；删除「记录全部上游响应头名」。
- 「骨架」统一改名「请求结构摘要」：日志字段 `summary`、配置 `trace_setting.summary_mode`、渠道覆盖 `summary_mode`、代码 `tokenfunc_trace_summary.go`；界面加示例与解读，档位文案改为 关闭 / 仅失败 / 全部。
- 修正：请求 ID 类头（`X-TokenFunc-Request-Id` 品牌名含 token）原先被关键词规则打码，改为豁免。
- 验证：追踪单测 `-race` 通过；端到端（mock 上游）确认默认只带 headers、关开关不写行、all 档同一行带 headers + summary、500 带摘要、客户密钥与黑名单值不出现在日志、调用日志无 trace。
- 评审（tokenfunc 会话复核 6d8d2c931：0 高 2 中 4 低）修复：
  - 中：summary 改为嵌套对象写入日志（不再作为字符串二次转义膨胀）；`upstream_request` 行写出前整行兜底（≤ 14700 字节，依次丢 up_req → down_req → 压缩摘要 → up_resp，标 line_trimmed）。
  - 低：请求头超限丢弃顺序改为先丢 up_req、再丢 down_req，保留 up_resp；不带摘要时请求头上限放宽到 13000；令牌下拉接口的访问令牌作用域从 option:read 改为 user:read；文档残留修正。

