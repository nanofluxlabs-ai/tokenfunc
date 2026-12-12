# 上下游调用追踪与排障（诊断与追踪）设计方案

> 状态：已实现（分支 worktree-feat-request-tracing，2026-12-12）。方案经 7 版迭代与 tokenfunc 会话 review；实现与方案的差异见下节。

## 0. 实现说明（与方案的差异）

| 项 | 方案 | 实现 | 原因 |
|---|---|---|---|
| 头名列表的存储格式 | JSON 字符串数组 | 一行一个的文本（也接受逗号），与 `response_header_setting.default_allowlist` 一致；渠道覆盖 `trace_override.upstream_request_id_headers` 仍是 JSON 数组 | 与现有响应头名单的编辑体验一致 |
| L2 写出方式 | 有界队列异步写 | 请求协程只取请求体（上游经 `GetBody` 复制一份、下游取只读引用），形态解析 / 序列化 / 写日志交给 2 个后台协程（队列 256，满则丢弃计数；队列中请求体在途总量 ≤ 64MB，超出不带请求体并标 `skipped_over_budget`）；errors 档只为状态码 ≥ 400 的响应挂 tee | 评审指出同步解析 ≤ 4MB 请求体会推迟非流式响应；本地 230KB agent 请求压测 all 档相对 off 档 p50 约 +5ms（主要是同机 CPU 争用） |
| L2 请求体获取 | 挂点同步读 storage | 收尾时经 `req.GetBody` 重读上游请求体（字节类与可重放请求体都有），下游用 `BodyStorage.Bytes()`；不预先复制 | 只在需要写请求结构摘要时才读 |
| L3 覆盖 | WS / Realtime 帧级抓取 | **本期未实现**：抓包中间件挂在 `/v1` HTTP、`/v1beta`、`/pg`、task-plugin-protocol-router；WS / Realtime / AWS Bedrock 不抓、不报错 | 控制范围，后续按需补帧过滤点挂点 |
| 抓包任务的保存 | 页面统一保存 | 可视化的新建 / 停止 / 删除立即保存（带原值做冲突检测）；JSON 模式单独「保存抓包任务」；请求头开关、黑名单与摘要档位走页面保存按钮 | 抓包任务是有时效的动作，立即生效更符合操作直觉 |
| 进度计数 | 写出协程逐条 HINCRBY | 内存原子计数，写出协程每 2 秒刷进 Redis（无 Redis 时单实例内存） | 压测发现队列满时进度会跟着丢，改成计数永不丢 |
| P0 CLS 大行实测 | 生产实测 64KB 单行 | 未在生产实测；实现上每行序列化后 ≤ 15000 字节（8KB 原文分片，转义膨胀时继续对半拆），低于 containerd 16KB 切分阈值 | 生产写操作需单独授权；构造上已规避 |
| 凭据擦除 | 固定 7 个凭据头只记 present | 头名含 auth / token / key / secret / sign / session / cookie / password / credential / ticket 即只记头名、值 `***`（12-12 前为 present；限流头与请求 ID 头豁免）；抓包各段与请求结构摘要的 URL、头值、正文头尾中出现的当前渠道密钥（及按分隔符拆出的片段）一律替换为 `***` | 评审指出 header_override 常把进货密钥放在自定义头里 |
| 并发保存 | 比对内存快照 | `debug_captures` 必须带 expected；比对在 `UpdateRequestPolicyOptionsExpect` 的写入事务里加行锁读库完成（不一致返回 409） | 多实例快照有同步延迟，进程内锁挡不住其他实例 |
| 创建人 / 创建时间 | 客户端提交 | 服务端打戳：新任务记当前管理员与当前时间，已有任务沿用原值 | 防伪造 |
| 令牌选择 | 令牌下拉 | 选定用户后调只读接口 `GET /api/option/request_policy/debug_captures/tokens?user_id=` 拉该用户令牌（只回 id / 名称 / 状态，不含密钥，最多 500 个）；未选用户时令牌不可选，首项「任意令牌」用于清空 | 手填令牌 ID 易填错或误填成密钥 |
| 整渠道估算 | 直接统计 | 查询 3 秒超时，失败返回 -1，界面提示「无法估算」仍可确认 | logs 只有 channel_id 单列索引，热门渠道可能很慢 |
| `attempt` 含义 | 第几次尝试 | 本请求内第几次上游 HTTP 调用（每次 `doRequest` 加一）；adaptor 在一次重试里额外发起辅助请求时会多计一次 | 挂点在 doRequest |
| 请求头记录（12-12 改版） | L1 白名单头写 logs `other.admin_info.trace` | **不再写调用日志**：每次上游调用把下游请求头 / 上游请求头 / 上游响应头写进系统日志 `upstream_request` 行的 `headers` 字段；一键开关 `trace_setting.record_headers`（默认开）；黑名单 = 内置凭据规则（不可删）+ `trace_setting.header_denylist` 追加，命中只记头名、值 `***`；删除「记录全部上游响应头名」 | 调用日志只放元信息与计费，logs 表不随头信息膨胀；上游响应头手动 curl 即可看到 |
| 骨架改名（12-12 改版） | 骨架 / `skeleton` | 界面、日志字段、配置键统一叫「请求结构摘要」/ `summary`：字段 `summary`、配置 `trace_setting.summary_mode`、渠道覆盖 `summary_mode`；档位文案 关闭 / 仅失败 / 全部 | 「骨架」看不懂；界面名与 CLS 查询字段保持一致 |
| 抓包写出参数 | — | 环境变量 `TOKENFUNC_CAPTURE_MAX_CONCURRENT`（64）、`TOKENFUNC_CAPTURE_QUEUE_SIZE`（256）、`TOKENFUNC_CAPTURE_MAX_BYTES_PER_SEC`（1MB/s） | §6.4 |


## 1. 背景

渠道 #34（tokenwoo GLM）的 stop 序列问题暴露了排障短板：

| 场景 | 现在缺什么 |
|---|---|
| 找上游供应商 | 给不出**他们的请求 ID**（第三方上游的 `upstream_request_id` 恒为空），也给不出**调用示例**（不存请求体，无法还原当时发了什么） |
| 找下游客户 | 客户只有我们返回的 `X-TokenFunc-Request-Id`，我们能查到计费和渠道，但不知道**客户当时发了什么参数**；与客户联调时没有真实流量可复现 |
| 判断「谁截断的」 | 老曾反馈的 thinking 截断，只能靠计费 token 数反推，拿不到上游原始响应与我们返回内容的对照 |

## 1.1 本次范围

| 做 | 不做（后续再定） |
|---|---|
| L1 上游请求 ID 提取（含回归修复）与展示：前端日志详情已有 `upstream_request_id` 展示与搜索（`usage-logs/components/dialogs/details-dialog.tsx:769`、`usage-logs/lib/utils.ts:200`），提取修好即可见，无需前端改动 | 复现 curl 脚本 / 后台一键复制 |
| L2 请求头记录（12-12 起写系统日志，一键开关 + 黑名单） | 后台读取 CLS 展示请求结构摘要 / 抓包 |
| L2 请求结构摘要（写系统日志）与配置 | AWS Bedrock 覆盖 |
| L3 抓包任务与配置界面 | |

排查问题时，请求结构摘要与抓包结合 logs 表、CLS 其他日志与上下游上下文一起分析，不追求单一工具闭环。

## 2. 设计原则

1. **默认不碰内容**：常开层只记元信息和参数**形态**（类型、长度、是否存在），不记任何客户内容，也不记内容 hash（短内容可被字典反推）。
2. **内容抓取是受控例外**：只有显式创建的抓包任务才抓原文，必须限定范围、限时（≤24h），留审计；协议补「排障例外」条款（黑鹰负责），条款上线前不对客户流量开放。
3. **下游只认我们的 ID**：返回给下游的请求 ID 只有 `X-TokenFunc-Request-Id`；上游 ID 头是否透传完全由 12-10 的响应头放行规则决定（默认不透传；总闸关闭 = 全透、渠道 `{"*":true}` = 显式全透，语义不变）。
4. **按层分存储**：logs 表只放元信息与计费信息（L1，单条 ≤1KB），避免表体积随请求数据膨胀；L2 请求结构摘要与 L3 抓包都写系统日志，经 CLS 采集，按 `request_id` + `attempt` 关联查询（7 天自然过期，不进数据库）。
5. **全局 + 渠道覆盖**：沿用上游错误策略的模式。
6. **复用优先**：已有的响应头过滤、请求策略快照、`upstream_request_id` 字段与索引、配置变更审计都直接复用。
7. **上游文件只加一行挂点**：`api_request.go`、`doRequest` 等上游文件只加单行调用，逻辑全部放二开文件。
8. **凭据不落盘**：API key 等凭据在 logs 表与系统日志中都不记值：系统日志只记头名、值写 `***`（12-12 前写 present）。令牌身份已由 `token_id` 标识，key 原文无排查价值，落盘只会增加泄露面（CLS 读权限范围大于后台；部分渠道允许客户透传自己的上游 key）。

## 3. 总览

```
下游 ──请求──► 网关 ────────────── 转换 / 参数覆盖 ──────────────► 上游
               │                                                  │
               │ L3 抓包①：下游原始请求体（GetBodyStorage）         │
               │ L2 请求结构摘要 / L3 抓包②：最终发往上游的请求体（每次尝试） │
               │                                                  │
下游 ◄─────────┤◄──────────────────────────── 响应头 + 响应体 ─────┘
  只回           │ L1：按头名列表取上游 ID → upstream_request_id
  X-TokenFunc-   │ L3 抓包③：上游原始响应体　④：客户实际收到的响应体（过滤器之后）
  Request-Id     ▼
          ┌──────────────┐        ┌─────────────────────────────┐
          │ logs 表（L1） │        │ CLS（L2 请求头与摘要、L3 抓包） │
          │ 后台日志可查  │        │ CLS 按 request_id 查询         │
          └──────────────┘        └─────────────────────────────┘
```

| 层 | 记什么 | 存哪 | 默认 | 开关 |
|---|---|---|---|---|
| L1 上游请求 ID | 上游请求 ID | logs 表 `upstream_request_id` | 开 | 头名列表可配，渠道可覆盖 |
| L2 请求头 | 下游请求头、上游请求头、上游响应头（黑名单头值 `***`） | CLS `event:"upstream_request"` 的 `headers` | **开** | 一键开关 + 黑名单 |
| L2 请求结构摘要 | 下游请求、上游请求、上游响应三段的结构（参数、消息结构、finish、usage），不含内容 | 同一行的 `summary` | **仅失败** | 关闭 / 仅失败 / 全部，渠道可覆盖 |
| L3 抓包 | 四段原文（头 32KB + 尾 32KB） | CLS `event:"debug_capture"`（≤12KB 分片） | 关 | 抓包任务（范围 + TTL ≤24h） |

## 4. L1 元信息

### 4.1 上游请求 ID 提取（含回归修复）

**回归**：上游 new-api 用同一个常量 `RequestIdKey="X-Oneapi-Request-Id"` 既作为下游请求 ID 头，又作为提取上游 ID 的头。`febd9fbce`（2026-10-10 品牌改名）改成 `X-TokenFunc-Request-Id` 后，基于 new-api 的第三方中转站回的 `X-Oneapi-Request-Id` 不再被提取，`upstream_request_id` 恒为空。

**已有能力（12-10，`125226fe5` / `a9bec77f5` / `fec0dc257`，不重复开发）**：上游响应头默认 fail-closed，只放行默认名单里的标准头，上游 ID 头默认不透传。

**本方案只做**：

1. **提取头名可配**：新增 `trace_setting.upstream_request_id_headers`，按顺序取第一个非空值写入 `upstream_request_id`。
   - 全局默认：`["X-Oneapi-Request-Id","X-Request-Id","Request-Id","X-Trace-Id"]`
   - 渠道覆盖：配置了就整体替换全局列表（自家号池将来回传 ID 时，在号池渠道上配 `X-TokenFunc-Request-Id`）
   - `X-Request-Id` 可能来自供应商前面的 nginx / ingress，未必是供应商能查的 ID；`Cf-Ray` 是 CF 边缘 ID，不进默认列表。推荐做法：先看系统日志 `headers.up_resp` 里上游回了哪些头（或手动 curl 一次），再按渠道配置。
   - 值截断到 128 字符（`logs.upstream_request_id` 是 `varchar(128)`）。
2. **两处提取收敛成一个函数**：现在 `relay/channel/api_request.go:612` 与 `service/response_header.go:76` 各自按 `RequestIdKey` 提取，改为同一个 `ExtractUpstreamRequestID(c, header)`，避免不一致。
   - **不改透传语义**（黑鹰拍板）：`response_header.go` 对 `X-TokenFunc-Request-Id` 的「只捕获不透出」特判保持原样，不推广到列表中的其他头名。

**配置位置**：现有「响应头与响应体」页面，与默认放行名单相邻。

### 4.2 请求头记录（12-12 改版：改写系统日志）

调用日志只放元信息与计费，**请求头不再写 `other.admin_info.trace`**，只保留 `upstream_request_id` 列。头信息写进 L2 的同一行系统日志，到 CLS 按 `request_id` 查。

| 配置项 | 默认 | 说明 |
|---|---|---|
| `trace_setting.record_headers` | `true` | 一键开关：每次上游调用记录三组头 `headers.down_req`（客户端发来的）/ `up_req`（实际发给上游的，含渠道头覆盖结果）/ `up_resp`（上游回的） |
| `trace_setting.header_denylist` | 空 | 在内置凭据规则之外追加的黑名单，一行一个，支持 `X-Foo-*` 前缀 |

- **黑名单头只记头名，值写 `***`**：内置规则不可删除，精确名单 `Authorization`、`Proxy-Authorization`、`X-Api-Key`、`Api-Key`、`X-Goog-Api-Key`、`Cookie`、`Set-Cookie`，加关键词 auth / token / key / secret / sign / session / cookie / password / credential / ticket；限流头（含 ratelimit）与请求 ID 头（以 request-id / trace-id 结尾，如 `X-TokenFunc-Request-Id`）豁免。L3 抓包的头同样按此处理。
- 头值里出现当前渠道密钥原文（header_override 可能用自定义头名带密钥）一律擦成 `***`。
- 体积：单值 ≤ 512 字节，每组 ≤ 60 个（按头名排序），三组合计序列化 ≤ 9000 字节（不带摘要时 ≤ 13000）；超出先把每个值压到 64 字节，仍超出依次丢 `up_req`（多半能由渠道配置复原）、`down_req`，最后保留 `up_resp`（限流头与上游 ID）。
- 整行兜底：写出前对整行序列化，业务字段超过 14700 字节（加 logger 信封后仍低于 15000，离 containerd 16384 切行线留余量）时依次丢 `up_req`、`down_req`、把摘要压成 `{"trimmed":true}`、丢 `up_resp`，并标 `line_trimmed:true`，与 L3 抓包行同一口径。
- 没有调到上游就失败的请求（鉴权失败、无可用渠道）没有这一行，看 access 日志。
- 删除了「记录全部上游响应头名」：要看上游回了哪些头，看 `headers.up_resp` 或手动 curl。

示例（`headers` 字段）：

```json
{"down_req":{"user-agent":"claude-cli/2.1.0","anthropic-version":"2023-06-01","x-api-key":"***"},
 "up_req":{"authorization":"***","content-type":"application/json","x-tokenfunc-request-id":"20261212…"},
 "up_resp":{"x-oneapi-request-id":"vendor-1","x-ratelimit-remaining":"99"}}
```

## 5. L2 请求结构摘要

### 5.1 目的与边界

请求结构摘要负责**定位**：问题出在哪一跳、是不是转换造成的、上游返回了什么形态的结果。需要原文才能复现的问题交给 L3。只记对定位有用的信息，不为记而记。

| 问题类型 | 实际案例 | 请求结构摘要能否定位 |
|---|---|---|
| 协议转换出错（字段类型、字段丢失、参数被改） | stop 被降成字符串；max_tokens 被参数覆盖改掉 | ✅ 对比 `down` / `up` |
| 消息结构问题（角色顺序、tool_use / tool_result 配对、thinking 块） | #6871 带工具调用时 assistant 文本丢失；tool_result 图片提取 | ✅ 内容块类型序列 |
| 参数不被上游支持（上游 4xx） | 余额不足、参数不支持 | ✅ 参数 + 上游错误原文（报错原文已有日志） |
| 上游行为异常（截断、空回复、finish 异常） | thinking 被 stop 截断 | ✅ 定性（`resp`）；⚠️ 发给供应商复现需 L3 原文 |
| 内容相关问题（提示词触发拒答、输出质量、特定输入报错） | 「为什么这个问题答得不对」 | ❌ 需 L3 |

### 5.2 三段形态

| 段 | 何时记 | 内容 |
|---|---|---|
| `down` 下游请求 | 发生协议转换或参数覆盖时；原样透传时省略（与 `up` 相同） | 客户发来的请求形态 |
| `up` 上游请求 | 每次尝试 | 最终发往上游的请求形态（转换 + 参数覆盖之后） |
| `resp` 上游响应 | 每次尝试 | 状态码、finish_reason / stop_reason、输出内容块类型与长度、usage |

**写入时机与存储**：

```
请求进来 ── 尝试1 发请求 ──────► 上游返回（错误或流结束）── 尝试2 …
            │ 生成 down、up（各 ≤4KB，     │ 补上 resp → 写一条系统日志事件
            │ 暂存在请求上下文）            │   （request_id + attempt 关联）
```

- 每次尝试结束时写**一条**系统日志（`event:"upstream_request"`），经 CLS 采集；不写 logs 表（logs 表只放元信息与计费，避免体积膨胀）。
- 查询：CLS 按 `request_id:"<rid>"` 取全部尝试，按 `attempt` 排序；oncall skill 补充对应查询语句。
- 代价：后台日志详情看不到请求结构摘要；后台展示依赖后端接 CLS 查询 API，后续再定。

### 5.3 形态规则

| 字段 | 记法 | 示例 |
|---|---|---|
| 数值 / 布尔 / 枚举参数：model、max_tokens、temperature、top_p、stream、reasoning_effort、thinking.type / budget_tokens、tool_choice.type、response_format.type、n、seed | 原样 | `"max_tokens":2048` |
| `stop` / `stop_sequences` | 类型与个数 | `"array[1]"`、`"string"` |
| 消息序列 | `条数: 角色[内容块类型]` 序列；不记逐条长度；> 40 条只留首 20 + 尾 20，中间写省略条数 | `"143: system[text], user[text], assistant[thinking,text,tool_use×2], user[tool_result×2], … (中间 103 条已省略) …, user[text]"` |
| 消息总长度 | 所有文本内容的总字符数 | `"chars":52` |
| 媒体 | 计入内容块类型，另记数量与总字节 | `user[text,image]`、`"media":"2 image, 96KB"` |
| tools | 数量与类型，不留名称 | `"tools":"5 function, 1 web_search"` |
| `response_format.json_schema`、tools 参数 schema | 只记是否存在 | `"json_schema":"present"` |
| `metadata.user_id`、`user`、`safety_identifier`、`prompt_cache_key` 等终端用户 / 会话标识 | 只记是否存在 | `"metadata.user_id":"present"` |
| 未识别字段 | 字符串只记 `string`，对象只记 `object`，fail-closed | — |
| `resp` 输出 | finish、内容块类型（长度）、正文是否存在、usage | `"finish_reason":"stop","blocks":"reasoning(58)","text":"absent","usage":{"prompt":20,"completion":13}` |

- **不记 hash**（短内容可被字典反推），不记任何原文字符串。
- 单条请求结构摘要上限 4KB；请求体 > 4MB 时只记顶层数值参数。
- `resp` 流式响应在流结束时取 finish 与 usage（复用现有 usage 解析结果），不额外缓存响应体。

### 5.4 示例（老曾 stop 案例）

客户请求：

```json
{"model":"glm-5.3","max_tokens":2048,"stop_sequences":["DONE"],
 "messages":[{"role":"user","content":"Output exactly the single word DONE. No explanation."}]}
```

请求结构摘要：

```json
{
  "down": {"protocol":"claude_messages","model":"glm-5.3","max_tokens":2048,"stream":false,
           "stop_sequences":"array[1]","messages":"1: user[text]","chars":52},
  "up":   {"protocol":"openai_chat","model":"glm-5.3","max_tokens":2048,"stream":false,
           "stop":"string","messages":"1: user[text]","chars":52},
  "resp": {"status":200,"finish_reason":"stop","blocks":"reasoning(58)","text":"absent",
           "usage":{"prompt":20,"completion":13}}
}
```

- 400 问题：`down.stop_sequences: array[1]` → `up.stop: string`，直接定位为网关转换降级（修复前上游返回 400）。
- 截断问题：`resp` 只有 58 字符的 reasoning、没有正文、finish=stop、completion 13 → 上游在 thinking 中命中 stop 停止生成，网关未截断。

### 5.5 获取方式（避免内存峰值）

- `down`：取 `common.GetBodyStorage`；`up`：`DoApiRequest` 的 `requestBody`（直通模式下是 `common.NewReplayableBodyReader(storage)`，可能已落盘）。
- 有内存 `[]byte` 时在挂点同步生成（gjson 遍历，开销很小）；否则在挂点读一次 `storage.Bytes()`。
- 生成后进有界队列异步写日志，队列满就丢弃并计数（`summaryDropped`），不阻塞请求。

### 5.6 事件字段（复用未启用的 `logger.EventUpstreamRequest`）

```
event: upstream_request
request_id, attempt（第几次尝试）, channel_id, channel_type
upstream_url（scheme+host+path，query 只保留参数名）, method
status, is_stream, transport_failed（连接失败时）
upstream_request_id, latency_ms（整次调用耗时，响应体关闭时写出）
headers（record_headers 开启时：down_req / up_req / up_resp）
summary（档位命中时，嵌套对象：down / up / resp，可按 summary.resp.status 查询；≤ 4096 字节）
两者都没有就不写这一行
line_trimmed（整行兜底触发时为 true）
```

### 5.7 开关

- `trace_setting.summary_mode`：`off`（关闭）/ `errors`（仅失败：上游 ≥ 400 或连接失败）/ `all`（全部），**默认 `errors`**（黑鹰拍板）；渠道可覆盖。每次上游调用记一行，重试会记多行。
- 只记头、不记摘要时不重读请求体、不解析响应，开销只有三组头的复制。
- 「200 但内容不对」（如 thinking 截断）要在相关渠道上显式开 `all` 才抓得到。
- 成本：日均 5k–7.4k 请求，单条 ≤4KB，即使全量开启也约 20MB/天。

## 6. L3 抓包任务

### 6.1 配置（系统配置，不建表）

配置项 `trace_setting.debug_captures`，值为 JSON 数组：

```json
[{"id":"cap_8f3a","channel_id":34,"user_id":22,"token_id":0,
  "reason":"老曾 stop 截断排查","created_by":1,"created_at":1797037200,
  "expires_at":1797051600}]
```

**校验分两层（review 高 1）**：

| 层 | 位置 | 规则 |
|---|---|---|
| 结构校验 | `BuildRequestPolicy`（每 60s 同步都会重跑） | JSON 合法；字段类型；channel/user/token 至少一个非 0；reason 非空 ≤200 字；id 唯一；条数 ≤ 50（含已过期） |
| 时间相关校验 | **仅保存接口**（`UpdateRequestPolicyOptions` 之前） | `expires_at` ≤ 保存时刻 + 24h；生效中任务 ≤ 20；剔除已过期任务 |

- 时间相关校验**不能**放进 `BuildRequestPolicy`：否则任务一过期，快照每次 build 都失败，所有请求策略（亲和、响应头、响应体名单）停在旧值并每 60s 报错。
- 运行时按 `expires_at` 判断并跳过过期任务；任务过期不影响快照刷新。

**并发保存（review 中 10）**：整组任务存在一个 option 里，两个管理员同时编辑时后保存的会覆盖先保存的。保存接口带上编辑时读到的原值（或版本号），与库中当前值不一致就拒绝并提示刷新。审计复用 12-10 的配置变更前后值审计，不另写。

**运行时**：

- 各实例从请求策略快照读任务列表；配置同步最多 60s（`SYNC_FREQUENCY` 默认值），过期由各实例按 `expires_at` 自判，到点立即停。
- **不设条数上限**：控制靠「范围 + TTL」。
- **整渠道抓取需确认**：只填渠道、未填用户/令牌时，创建前调用估算接口（logs 表按 `channel_id` + `created_at` 统计近 24 小时请求数与用户数），弹窗确认后才能保存；估算量随配置变更审计一起记录。
- **热路径**：无生效任务时零开销；有任务时只做内存匹配。

**匹配时机（review 中 8）**：重试可能切换渠道。

| 段 | 匹配时机 |
|---|---|
| ② 上游请求、③ 上游响应 | 每次尝试按**当前渠道**匹配 |
| ① 下游请求、④ 下游响应 | 请求结束时按「**任一尝试命中**」决定是否落盘（`GetBodyStorage` 到结束时仍可读） |
| 计数 | 同一请求任一尝试命中计 1 次 |

**进度（仅展示，不参与停止判断）**：Redis hash `tokenfunc:debug_capture:<id>`，TTL 与任务一致：

```
count            37                                         HINCRBY
skipped          0     （并发上限跳过，§6.4 第 8 条）         HINCRBY
dropped          0     （队列满 / 超速率丢弃，§6.4 第 1、10 条）HINCRBY
last_request_id  202612110551076247729778268d9d6vhm8C3dE    HSET
last_at          1797040267                                 HSET
```

### 6.2 抓什么

| 段 | 来源 | 保留 |
|---|---|---|
| ① 下游原始请求 | `common.GetBodyStorage` + 下游请求头（敏感头脱敏） | 头 32KB + 尾 32KB |
| ② 上游请求（每次尝试） | 挂点读到的请求体 + 实际发出的请求头（脱敏） | 头 32KB + 尾 32KB |
| ③ 上游原始响应 | 包装 `resp.Body` 的 tee：前 32KB 直接留 + 尾部 32KB 环形缓冲 | 头 32KB + 尾 32KB |
| ④ 客户实际收到的响应 | 包装 gin writer 的 tee（同上缓冲方式） | 头 32KB + 尾 32KB |

- **头 + 尾（review 高 3）**：截断点、`finish_reason`、usage 都在流的尾部，只留前 64KB 判断不了「谁截断的」。每段标注 `truncated` 与总字节数。
- **编码（review 低 12，§6.4 第 4 条修正）**：③ 在**解压后的数据流**上截取；只能拿到压缩字节时，只存头部并标注 `encoding` 与「尾部不可用」（压缩流的尾部片段无法单独解压）。
- **④ 的挂载位置（review 中 5）**：
  - tee 必须注册在 `middleware/response_body_filter.go`（12-10 上线）**之前**、包在外层，拿到的才是客户实际收到的字节。
  - tee 完整委托 `Written / Status / Size / Flush / WriteHeaderNow / Unwrap / Hijack`，不自行实现 `Written`（过滤器缓冲模式靠它阻止错误处理二次写入）。
  - 挂在过滤器所在的同一批路由：`/v1` HTTP、`/v1/responses`（task-plugin-protocol-router）、`/v1beta`、`/pg`。
- **写入 CLS（review 高 4）**：日志经 stdout（`logger.go:58` `MultiWriter(os.Stdout, rotatingLogger)`），containerd 会把超过 16KB 的行切成 partial 行。每段拆成 **≤12KB 的分片**，每片一个事件：`capture_id, request_id, attempt, part(down_req/up_req/up_resp/down_resp), seq, total_seq, truncated, size, encoding, content`。P3 开工前先在 TKE 实测分片完整入 CLS（见 §11 P0）。整渠道抓取时同时估算 `rotatingLogger` 写本地盘的量。
- ③④ 对照即可判定「截断是上游做的还是网关做的」。只写 CLS，不写数据库。

### 6.3 覆盖范围（review 中 6）

| 路径 | L1 | L2 | L3 | 说明 |
|---|---|---|---|---|
| HTTP relay（`DoApiRequest`） | ✅ | ✅ | ✅ | 主路径 |
| Responses WS / Realtime | ⚠️ 握手头 | ❌ | ✅ 帧级 | 抓包挂在已有帧过滤点：`relay/responses_websocket.go` 的 `clientFrame`、`relay_realtime.go` 的 `writeClient` 闭包 |
| 异步任务（`DoTaskApiRequest`） | ✅ | ✅ | ❌ | 单独加挂点；任务抓包暂不支持 |
| AWS Bedrock（`bedrockruntime` SDK） | ❌ | ❌ | ❌ | 不经过 `DoApiRequest`，本期明确不支持 |

不支持的路径必须**不报错、不影响请求**，端到端验证覆盖。

### 6.4 性能与内存约束（开启抓包时的审查结论）

三条总原则：**请求协程里只做有上限的复制；异步部分不碰请求对象；所有资源都有上限并计数**。

**高（必须在 P3 设计中落实，并作为验收项）**

| # | 风险 | 依据 | 约束 |
|---|---|---|---|
| 1 | 大块日志同步写拖慢所有请求：`LogEvent` 在请求协程里同步写 stdout + 本地文件，同一文件的写入串行加锁，整渠道抓包时全站打日志的请求都要排队；stdout 背压会扩散到每个请求 | `logger/logger.go:240-243` | 抓包数据走**独立有界队列 + 单个后台写出协程**，队列满即丢弃并计数；请求协程只入队 |
| 2 | 异步协程引用 `*gin.Context`：gin 的 Context 来自对象池会被复用，请求结束后再读会读到下一个请求的数据（数据竞争） | gin Context 池 | 入队前复制所需值（request_id、渠道、头尾字节等）为普通变量，**异步部分不出现 `c`** |
| 3 | 请求体在异步读取前已被清理：`BodyStorageCleanup` 在请求结束时清理存储 | `middleware/body_cleanup.go:15` | 在请求结束挂点**同步**截取头 32KB + 尾 32KB 复制后再入队 |
| 4 | gzip / br 响应的尾部片段无法单独解压 | 压缩流需要前文上下文 | ③ 在解压后的数据流上截取；只有压缩字节时只存头部并标注 |

**中**

| # | 风险 | 约束 |
|---|---|---|
| 5 | 尾部缓冲用 slice 追加再裁剪：每次写都搬移数据，且裁剪后的小 slice 仍引用整块底层数组，内存无法回收 | 固定 `[32KB]byte` 环形数组 + 写指针，零扩容 |
| 6 | 「任一尝试命中」的跨尝试状态若放在以 request_id 为键的全局 map，客户端断开 / panic / 超时路径漏删会只增不减 | 状态只挂在**当前请求上下文**，由包装 writer 的中间件 defer 统一收尾，不用全局 map |
| 7 | ② 为截取先 `ReadAll` 上游请求体：带图片请求可达几十 MB，内存翻倍并破坏流式上传 | tee 包装 reader，传输过程中截取头尾，不预读 |
| 8 | 长连接内存无上限：单个被抓请求最多 4 段 × 64KB = 256KB；流式请求持续数分钟，WS / Realtime 持续数小时，整渠道 200 并发约 50MB | 全局并发上限（默认同时最多抓 64 个请求，约 16MB 封顶），超出本次不抓，计入任务进度的 `skipped` |
| 9 | Redis 进度计数同步执行，每个被抓请求多一次往返 | 进度更新并入写出队列异步执行，失败只影响进度显示 |

**低**

| # | 风险 | 约束 |
|---|---|---|
| 10 | 整渠道抓包日志量（1,000 请求/小时 × 256KB ≈ 256MB/小时）：本地文件 64MB × 32 个备份轮转、kubelet 容器日志轮转，轮转快于 CLS 采集会丢数据 | 全局写出速率上限（默认 1MB/s），超出丢弃并计数；整渠道确认弹窗同时展示预估写入量 |
| 11 | 非 UTF-8 字节（图片、音频）写进 JSON 会被替换字符损坏 | 非文本段 base64 并标注 `encoding` |
| 12 | 无任务时的热路径开销 | benchmark 验证无任务时零分配、延迟不变 |

**已确认不是问题**：请求体落盘生产默认关闭（`common/disk_cache_config.go` `Enabled:false`），请求体本就在内存中，抓包只多复制 64KB；生效任务 ≤20，逐请求匹配成本可忽略。

**新增配置（不暴露到界面，环境变量可调）**：`TOKENFUNC_CAPTURE_MAX_CONCURRENT`（默认 64）、`TOKENFUNC_CAPTURE_QUEUE_SIZE`（默认 256 条分片）、`TOKENFUNC_CAPTURE_MAX_BYTES_PER_SEC`（默认 1MB/s）。进度 hash 增加 `skipped`、`dropped` 两个计数，界面展示。

## 7. 前端

### 7.1 请求策略 → 新页面「诊断与追踪」（section-registry 新增一节）

1. **请求头与响应头**（12-12 改版）：一键开关「记录请求头与响应头」+ 请求头黑名单（内置凭据规则不可删）
2. **请求结构摘要**：档位单选（关 / 仅报错 / 全量），默认仅报错；说明文案列出 down / up / resp 记录的形态与「不含任何原文」
3. **抓包任务**：`[ 可视化 | JSON ]` 双模式

（上游请求 ID 头名列表放在现有「响应头与响应体」页面，见 4.1。）

```
┌──────────────────────────────────────────────────────────────────────────────┐
│ 范围                       原因           剩余    已抓  最近一条                 │
│ #34 glm tokenwoo · 用户22  stop 截断排查  3h12m   37    13:51 2026121105…[复制]  [停止]│
│ #38 glm aspirinz（整渠道） 对照测试       已过期  412   12:58 2026121104…[复制]  [删除]│
│                                                              [+ 新建抓包任务]    │
└──────────────────────────────────────────────────────────────────────────────┘
新建弹窗：渠道（下拉）/ 用户（搜索）/ 令牌（先选用户，再从其令牌下拉选）—— 至少一项
          原因（必填）/ 有效期 [1h][4h][12h][24h]
          只选渠道时：保存前弹窗「近 24 小时约 N 个请求、M 个用户，将抓取全部原文」→ 确认
```

- 两种模式编辑同一份数组状态，保存时序列化为 JSON 数组。
- 可视化用「有效期」，保存时换算为 `expires_at`；JSON 模式直接编辑 `expires_at`。
- JSON → 可视化切换前 zod 校验（结构 + 时间两层规则都校验），失败时逐项提示，**禁止切换与保存**。
- 保存带原值做冲突检测，冲突时提示「配置已被他人修改，请刷新」。
- 「已抓 / 最近一条」来自 Redis hash（新增只读接口），只在可视化显示，不进 JSON。
- 停止 = 把 `expires_at` 设为当前时间。
- 参考实现：`channels/components/dialogs/advanced-custom-editor-dialog.tsx` 的可视化 + JSON Tab 模式。

### 7.2 渠道编辑

新增「诊断与追踪覆盖」：上游请求 ID 头名（留空继承全局）、请求结构摘要档位（继承 / 关 / 仅报错 / 全量）。存渠道新列 `trace_override`（text，JSON），与 `upstream_error_override` 同模式，列入 channel_authz 非敏感字段。

### 7.3 日志详情

管理员视角展示 `upstream_request_id`（已有）。请求头 12-12 起不再写调用日志，到 CLS 查。

## 8. 排查用法（不新增工具）

- 上游问题：后台日志详情取 `upstream_request_id` → CLS 按 `request_id` 查 `upstream_request` 请求结构摘要（down / up / resp）→ 需要原文时开 L3 抓包任务复现 → 把上游请求 ID、时间、参数形态（或抓包原文）发给供应商。
- 下游问题：客户提供 `X-TokenFunc-Request-Id` → 同上查请求结构摘要定位到哪一跳 → 需要原文时按用户 / 令牌开抓包任务与客户联调。
- oncall skill（`.claude/skills/oncall/SKILL.md`）补充 `upstream_request` 与 `debug_capture`（按 seq 拼分片）的 CLS 查询语句。
- 复现 curl 不在本次范围。

## 9. 配置项清单

| Key | 类型 | 默认 | 渠道覆盖 |
|---|---|---|---|
| `trace_setting.upstream_request_id_headers` | JSON 字符串数组 | 见 4.1（配置在「响应头与响应体」页） | ✅ |
| `trace_setting.record_headers` | bool | `true` | ❌ |
| `trace_setting.header_denylist` | 一行一个头名 | 空 | ❌ |
| `trace_setting.summary_mode` | `off`/`errors`/`all` | `errors` | ✅ |
| `trace_setting.debug_captures` | JSON 数组 | `[]` | — |

全部纳入请求策略快照（`model/request_policy.go` 白名单合并 `trace_setting.OptionKeys`）。

## 10. 改动清单（二开内容放独立文件，上游文件只加一行挂点）

| 层 | 新增 | 修改（只加挂点） |
|---|---|---|
| 配置 | `setting/trace_setting/config.go`（类型、默认值、结构校验、OptionKeys） | `model/request_policy.go`；保存接口加时间校验与冲突检测 |
| L1 | `service/tokenfunc_trace_headers.go`（`ExtractUpstreamRequestID`、头部元信息） | `relay/channel/api_request.go:612`、`service/response_header.go:76`（改调统一函数）、`model/log.go`（admin_info 挂点） |
| L2 | `service/tokenfunc_trace_summary.go`（脱敏、有界队列、事件） | `DoApiRequest`、`DoTaskApiRequest` 挂点 |
| L3 | `service/tokenfunc_debug_capture.go`（匹配、进度、头尾缓冲、分片）、`middleware/tokenfunc_capture_writer.go` | `api_request.go` / `doRequest`（resp.Body tee）、路由（writer tee 注册在响应体过滤器之前）、WS / Realtime 帧过滤点 |
| 渠道 | `model/tokenfunc_channel_trace.go` | `model/channel.go`（`TraceOverride` 列）、`controller/channel_authz.go`、`controller/channel.go` |
| 接口 | `controller/tokenfunc_debug_capture.go`（进度只读、整渠道估算、按用户列令牌） | 路由 |
| 前端 | `request-policies/trace/*`、`channels/.../trace-override-*` | section-registry、api.ts、渠道表单、7 个 locale |
| oncall | — | `.claude/skills/oncall/SKILL.md`（补 CLS 查询语句） |
| 文档 | `docs/tokenfunc/request-tracing.md`、worklog | — |

## 11. 实施分期（每期验证通过即提交）

| 期 | 内容 | 验证 |
|---|---|---|
| P1 | L1：上游 ID 头名可配（含回归修复）+ 两处提取收敛 + 头部元信息；**独立先发** | 单测；本地 mock 上游回 `X-Oneapi-Request-Id`，日志 `upstream_request_id` 有值；默认配置下下游响应头里没有该头（透传语义不变） |
| P2 | L2：down / up / resp 三段请求结构摘要（默认 errors，写系统日志）+ 渠道覆盖 + oncall 查询语句 | 形态规则表驱动单测（含 stop、json_schema、metadata.user_id、未知字段 fail-closed、消息序列压缩、断言输出中不含任何原文）；本地 mock 端到端：stop 案例的请求结构摘要能读出 `array[1] → string` 与 `reasoning(58)/text absent` |
| P0（P3 前置） | 在 TKE 实测：12KB 分片与 64KB 单行日志能否完整进 CLS | 实测结论写入文档；不通过则改 CLS SDK 直传方案再评审 |
| P3 | L3：抓包任务（两层校验、并发冲突检测、匹配时机、进度 hash、头尾环形缓冲、分片、压缩处理、writer tee、WS/Realtime 挂点、整渠道估算、§6.4 全部约束） | 单测；本地对 mock 上游开任务四段齐全；**任务过期后快照仍正常刷新**；**tee + 响应体过滤器叠加下 SSE 首字节延迟不变**；AWS / 异步任务 / WS 不报错；**§6.4 验收**：`go test -race` 覆盖抓包路径（第 2 条）；请求结束后异步写出读到的数据与请求一致（第 3 条）；注入客户端断开 / panic / 超时后无残留状态（第 6 条）；压测整渠道抓包下非抓包请求 p99 延迟不变、写出队列满时丢弃计数正确（第 1、8、10 条）；benchmark 无任务时零分配（第 12 条） |
| P4 | 前端：诊断与追踪页（含双模式抓包任务、冲突提示）+ 渠道覆盖 + 响应头页加头名列表 | vitest；浏览器走一遍新建 → JSON 改 → 切回 → 保存 → 冲突 → 停止 |

上线后用 #34 的 stop 截断做第一次实战（渠道开请求结构摘要 all + 内部令牌抓包，把上游请求 ID 与抓包原文发 tokenwoo）。

## 12. 风险与待定

| 项 | 说明 |
|---|---|
| 协议条款 | L3 抓客户流量前，用户协议补「排障例外」（黑鹰负责）；条款上线前 L3 只用于内部测试令牌 |
| CLS 大行 | P0 实测决定分片方案或 SDK 直传 |
| 请求结构摘要性能 | 有界队列 + 4MB 上限，满则丢弃计数 |
| 抓包 ④ | writer 委托完整性、与响应体过滤器的顺序、SSE flush 路径，P3 验证 |
| 抓包性能与内存 | 见 §6.4，12 条约束与 P3 验收项 |
| 配置同步延迟 | 开启最多 60s 生效；停止靠 `expires_at` 本地判定即时生效 |
| 不支持路径 | AWS Bedrock、异步任务 L3 本期不支持，文档与界面注明 |
| 后台读 CLS、复现 curl | 不在本次范围，后续再定 |

## 附：review 意见处理表（tokenfunc 会话，2026-12-11）

| # | 级别 | 意见 | 处理 |
|---|---|---|---|
| 1 | 高 | 时间相关校验不能进 `BuildRequestPolicy` | 采纳，§6.1 两层校验 |
| 2 | 高 | 请求结构摘要 sha 可反推、多个参数含客户内容、默认 all 冲突 | 采纳：只留形态、不记 hash；默认 errors（黑鹰拍板）；第 4 版进一步改为 down / up / resp 三段并去掉逐条长度，§5 |
| 3 | 高 | 只留前 64KB 判断不了截断 | 采纳，头 32KB + 尾 32KB，§6.2 |
| 4 | 高 | stdout 超 16KB 行被切分 | 采纳，≤12KB 分片 + P0 实测，§6.2 / §11 |
| 5 | 中 | writer tee 与响应体过滤器的顺序和委托 | 采纳，§6.2 |
| 6 | 中 | AWS / WS / Realtime / 异步任务覆盖缺口 | 采纳，§6.3 覆盖表 |
| 7 | 中 | requestBody 获取与内存峰值 | 采纳，§5.2 |
| 8 | 中 | 渠道匹配时机 | 采纳，§6.1 |
| 9 | 中 | 透传兜底改变 12-10 语义；两处提取要收敛 | 不做兜底（黑鹰拍板）；提取收敛采纳，§4.1 |
| 10 | 中 | 整组 JSON 并发覆盖；审计复用 | 采纳，§6.1 |
| 11 | 低 | `X-Request-Id` / `Cf-Ray` 未必是供应商 ID | 采纳，`Cf-Ray` 移出默认，§4.1 |
| 12 | 低 | gzip 响应 | 采纳，§6.2 |
| 13 | 低 | 上游文件合并冲突 | 采纳，原则 7 |
