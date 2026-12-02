# 令牌请求分组内不存在的模型返回 404，渠道暂时不可用才返回 503

- 日期：2026-12-02
- 分支：main
- PR：无（直接提交 main）
- 关键 commit：388946535（worklog 本身在后续 docs 提交回填）

## 背景

黑鹰用 `pool_cn` 分组的令牌请求 `gpt-6.2-sol`（该分组没挂这个模型），网关返回 503 + `model_not_found`。OpenAI / Anthropic 官方 SDK 对 5xx 自动重试（默认 2 次、指数退避），对 404 不重试，"模型不存在"返 503 会让客户端白打三次。OpenAI 官方对不存在的模型返回 `404 model_not_found`。

## 变更

- `model/tokenfunc_ability.go`（新增，二开）：`ClassifyGroupModelAvailability(groups, model)` 在选渠道失败后回头查 `abilities join channels`（原名 + 归一化名，不看 `enabled`），按渠道 `status` 分三类：没配过 / 全部手动禁用 / 有自动禁用或启用的渠道。查不到库或出错按"暂时不可用"保守处理。
- `service/channel_select.go` `SelectChannelForRequest`：仅改候选为空的分支。没配过或手动禁用 → `404` + 新文案 `distributor.model_not_in_group`；其余保持 `503`。`code` 仍为 `model_not_found`，`NoAvailableChannel` 仍为 true（任务插件诊断与文案不变）。`auto` 分组按 `GetRequestAutoGroups` 的候选集判定。
- `middleware/distributor.go` `noAvailableChannelMessage` 加 `fallbackID` 参数，非任务插件场景用选渠道阶段给的文案键。
- `controller/relay.go` `getChannel`：重试期换不到渠道的两处错误从默认 500 改为 503（配置过的模型暂时排不上）。
- i18n：`i18n/keys.go` 新增 `MsgDistributorModelNotInGroup`，en / zh-CN / zh-TW 各加一条。
- 测试 `middleware/distributor_test.go`：新增 `TestDistributeModelNotFoundStatusFollowsChannelConfiguration`（sqlite 内存库 + 渠道缓存：没配过 404、手动禁用 404、自动禁用 503、健康态暂停 503、启用渠道放行）；任务插件用例 `TestDistributeHidesTaskPluginDetailsButLogsDiagnostics` 分组里一个渠道都没有，按新口径期望改为 404，文案与诊断日志断言不变。
- `docs/tokenfunc/channel-groups.md` 2.3 表补一行说明分级规则。

## Bug 根因

分发器选渠道只看内存候选缓存 `group2model2channels`，缓存只装启用渠道，所以"分组里没挂这个模型""渠道手动禁用""渠道自动禁用"三种情况在它眼里一样，`service/channel_select.go` 一律构造 `503 + model_not_found`。`abilities` 表的行不会因禁用删除，只翻 `enabled`，渠道 `status` 记着 2（手动）/ 3（自动），回头查一次就能区分。

口径讨论：黑鹰先提出"渠道禁用 = 模型不可用，应一律 404"（与 `/v1/models`、模型广场只认启用 ability 一致）；最终定为按禁用原因分：管理员手动禁用是主动下架 → 404；上游故障自动禁用是我们的事故、探测通过后自动恢复 → 503，让客户端知道不是自己写错。

影响：上游 new-api 既有行为，自建站起所有令牌请求分组外模型的场景。

## 验证

- `gofmt -l model/ service/ middleware/ controller/ i18n/` 无输出；`GOWORK=off go build ./...`、`go vet` 相关包通过。
- `go test ./middleware -count=1`：ok（含新用例 5 个子用例）。
- 反向验证：`git stash` 去掉 `service/channel_select.go` 改动后，新用例 `not_configured` / `manually_disabled` 两个子用例按预期 FAIL（仍 503），其余子用例不受影响。
- `go test ./i18n -count=1`：ok（三语键对齐）。
- `make test-db PKG='./service -count=1'`：ok。
- `go test ./controller -run 'Relay|Retry' -count=1`：ok。
- 发版后待复测：`pool_cn` 令牌请求 `gpt-6.2-sol` 应 404；用 OpenAI SDK 打一次，Pod 访问日志只有 1 条。

## 遗留

- 503 分支的 `code` 仍是 `model_not_found`（上游契约），客户端应按状态码而非 code 决定重试。
- `controller/relay.go` 重试期换不到渠道时返回的是网关自己的错误，丢掉了上游最后一次真实错误（`relayInfo.LastError`），值得单独改。
