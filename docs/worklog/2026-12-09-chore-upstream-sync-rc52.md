# 同步上游 new-api v1.0.0-rc.52（基线 rc.51）

- 日期：2026-12-09
- 分支：sync/upstream-v1.0.0-rc.52
- PR：#80
- 关键 commit：9b618f1ea（merge commit）

## 背景

距上次同步（rc.51，2026-11-13 合并点）26 天，上游 11-28 发布 rc.52，累积 50 个 commit。含 2 个安全修复（密码重置邮箱精确匹配 + token 原子消费防重放；易支付 RSA 回调校验 partner ID）、rc.51 后一直在等的 2 个 fix（已删除用户的 key 返回 401；请求自身引起的错误不再禁用渠道）、一批协议转换正确性修复（Claude thinking_tokens、Gemini 缓存 token / 文本拼接 / thinking level、Claude input_schema 扁平化、Gemini 音频 usage 缺失时的计费估算）、模型广场推荐 / 用量排序、高级自定义渠道支持 Responses→Claude 转换，以及插件 API v1 拆成独立模块 `pluginkit/`。评估清单 `.tmp/upstream/v1.0.0-rc.52.md`，摘要 `.tmp/upstream/v1.0.0-rc.52-summary.md`：45 接受 / 5 需适配 / 0 回退，未命中停止条件。

## 变更

- **合并**：`make upstream-merge REF=v1.0.0-rc.52`，13 个冲突文件由 AI 解决（代码 5 个 + 文档 8 个），merge commit `merge(upstream): sync new-api v1.0.0-rc.52`。
- **冲突取舍**（文件 · 上游意图 · 我方意图 · 取舍）：
  - `common/verification.go` · 密码重置 token 原子消费 `ConsumeCodeWithKey` + 常量时间比较 · 验证码改存 Redis 修多副本 · 两边都留：`ConsumeCodeWithKey` 加 Redis 分支，用 Lua 原子 GET+DEL（不依赖 Redis 6.2 GETDEL）取出后常量时间比较，未命中回落内存。
  - `service/channel_select.go` / `middleware/distributor.go` · 模型在所有可用分组都没配 → 404，否则 503（`IsModelConfiguredForGroups`，新 key `distributor.model_not_found`）· 我方 12-02 已做更细分级：没配 / 手动禁用 → 404，自动禁用 / 暂停 → 503 · 保留我方 `ClassifyGroupModelAvailability` 分类（黑鹰 12-02 拍板），接上游选渠道重构与 `noAvailableChannelMessage(…, messageID)` 签名；404 文案统一改用上游 `distributor.model_not_found`，删除我方 `distributor.model_not_in_group`（keys.go + 三语 yaml）。
  - `middleware/distributor_test.go` · 新增 `TestDistributeModelAvailability`（三库 × 缓存开关）· 我方 `TestDistributeModelNotFoundStatusFollowsChannelConfiguration` · 两个都留；上游用例中「手动禁用」「归一化模型落在手动禁用渠道」两条按我方语义改为 404，我方用例文案断言改为上游 key 的中文文案。
  - `controller/pricing.go` · 模型广场按访问者可用分组过滤（`filterPricingByUsableGroups`）+ 新增 `model_order` 与 `GetModelSquareUsage` · 模型广场是公开目录（12-02 决策）· `GetPricing` 保留我方，接入 `model_order`；`GetModelSquareUsage` 原样合入。
  - `controller/perf_metrics.go`（自动合并，语义适配）· 性能指标按访问者可用分组过滤 · 公开目录 · `usablePerfMetricGroups` 补齐 `setting.ListChannelGroups()`，与 `GetPricing` 同口径。
  - `AGENTS.md` · Issues / PR 段改为引用 `.agents/github/CHECKS.md`，并重新加回品牌保护段 · 我方已删品牌保护段、加 TokenFunc Worklog 段 · 取上游 Issues / PR 新段，继续不含品牌保护段，保留 Worklog 段。
  - `README.md` × 6、`Dockerfile.dev` · 上游更新 · 我方已重写 README 为 tokenfunc 文档、删除多语言版与 Dockerfile.dev · 保留删除 / 保留我方。
- **门禁后补的适配**（第二个 commit）：
  - `model/tokenfunc_ability.go` `ClassifyGroupModelAvailability` 改为走 GORM 模型的两段查询（abilities 取 channel_id → channels 取 status），不再写裸表名：上游新测试库给表加前缀，裸 `abilities` / `channels` 查不到导致全部回落 503。
  - `middleware/distributor.go` 任务插件认领的模型无论 404 / 503 都保留插件诊断文案（恢复我方 12-02 契约，上游只在 503 时替换）。
  - `pkg/jsplugin/routing_tokenfunc.go` 新增 `TokenFuncReservedKeys()`（`enterprise`），`router/plugin_router_test.go` 的保留键比对改为上游 pluginkit 表 ∪ 二开表。
  - `controller/model_list_test.go`（上游新增）按公开目录契约改断言：游客看到全部分组的模型与性能指标，`vip-only` 参与排序。
- **pluginkit 接线**：`makefile` `test` 目标、`scripts/tokenfunc/tke-local-image.sh` 内嵌 Dockerfile 的 `ADD pluginkit/go.mod`、`/upstream-sync` skill P4 门禁命令各加第四个模块；上游 `Dockerfile` / `ci.yml` 的 pluginkit 改动自动合并。
- **基线文件**：`UPSTREAM_VERSION` 更新为 `v1.0.0-rc.52`（系统维护页展示）。
- **品牌门禁**：`docs/worklog/2026-12-09-fix-channel-list-color-noise.md` 里的另一项目名改为中性说法。

## 验证

- `go build ./...`、`go vet ./...` 通过；`relaykit` / `tokenkit` / `pluginkit` 各自 `GOWORK=off go build ./...` 通过。
- `make test`：首轮 6 个失败（见上文「门禁后补的适配」），修后重跑 67 个包全部通过。
- `make test-db`（真实 PG，test schema）：修后重跑 53 个包全部通过。
- 前端：`bun check -b` 无类型错误；`bun run test` 394 个文件 3750 个用例全部通过（首轮与 Go 测试并行时出现 54 个超时失败，单独重跑全过）；`bun run i18n:sync` 后上游 locale 无 diff，`locales/tokenfunc/_extras/` 为空。
- 迁移幂等：`make api TF_API_PORT=3003` 连 dev schema 启动两次，第二次 `DEBUG=true`，`grep -c 'ALTER TABLE' .tmp/logs/api.out` = 0，SQL 行数 1537；`DEFAULT_LANGUAGE=zh-CN` 启动日志为中文。
- 冒烟（3003，管理员密钥）：`/api/status` `theme=tokenfunc`、`upstream_version=v1.0.0-rc.52`；企业列表 4 条、`enterprises/9/credit-periods`、`usage/summary`、`bills`、`quotes/config`、财务 `overview` / `usage/summary` / `usage/export`（文件）/ `orders` 全部 200；匿名 `/api/pricing` 8 个模型、5 个分组、`model_order` 三组键；`/api/models/square_usage`、`/api/data/perf-metrics/summary` 管理员 200、匿名 401；营销页标题正常。
- 品牌门禁 `git grep` 为空。

## 遗留

- 上游 1c63cc8c9 把「参数覆盖规则类型不匹配」从可重试渠道错误改为 400，只在管理员配了类型敏感覆盖规则时触发；生产若有此类规则需知悉。
- 在飞分支 `worktree-feat-mobile-responsive`（85 个前端文件）rebase 到本次之后时，要留意上游对 pricing / usage-logs / channels 前端的改动。
