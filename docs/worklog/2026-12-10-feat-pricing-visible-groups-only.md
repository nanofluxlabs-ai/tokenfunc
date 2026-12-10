# 模型广场只展示用户可见的分组与模型，游客看牌价

- 日期：2026-12-10
- 分支：main
- PR：无（直接提交 main）
- 关键 commit：06970892f

## 背景

12-02 把模型广场改成公开目录（全部模型 + 全部渠道分组基准价）后，生产游客视角 `/api/pricing` 返回 57 个模型、28 + auto 个分组，其中 9 个分组一个模型都没有（`awsb_claude` ×3、`codex_not_limit`、`idc_minimax`、`idc_qwen`、`official_gemini`、`official_minimax`、`vertex_gemini`），违背 `channel-groups.md` D3「避免空分组误导客户」；游客价按 `default` 用户分组取覆盖价，将来给 default 配折扣时游客价与牌价会不一致；登录的企业用户看到一堆自己令牌选不到的分组，分不清合同价与牌价。

黑鹰 12-10 拍板：模型广场直接展示用户能看到的分组和模型，不做「我的 / 全部」切换，逻辑越简单越好；游客价 = 牌价。等价于回到上游 rc.52 的 `filterPricingByUsableGroups` 语义，叠加两条我方修正：游客按 `default` 用户分组视角（PR #79 的修法，因为 PR #76 后全局基线只剩 `auto`，上游语义下游客会看到空白）、剔除没有模型的分组。推翻 12-02 的公开目录决定。

## 变更

- `controller/pricing.go` `GetPricing`：恢复上游 `filterPricingByUsableGroups`；访问者分组取上下文 `user_group`（`TryUserAuth` 写入），为空时用 `setting.DefaultGroupKey`；`usable_group` = `service.GetUserUsableGroups(访问者分组)`，与令牌分组下拉同源，再剔除没有任何模型 `enable_groups` 命中的分组（`auto` 保留给自动分组链）；`group_descriptions` / `group_ratio` 只给可见且有模型的分组；`group_ratio` 游客不取 `GroupGroupRatio` 覆盖（牌价），登录用户按自己分组覆盖。
- `controller/perf_metrics.go` `usablePerfMetricGroups`：去掉「补齐全部渠道分组」，游客分组同样回落 `default`，与模型广场同口径。
- `controller/model_list_test.go`（上游测试）：恢复 rc.52 原始断言；只有「基线清空后游客看到空白」一段按我方语义改为「游客仍看到 default 分组的模型与指标」。
- `controller/tokenfunc_pricing_test.go`：改为 `TestGetPricingShowsOnlyViewerVisibleGroups`，覆盖游客（只看 default、牌价）、default 用户（覆盖价）、企业用户 `ent_std`（只看勾选的 `ent_pool`、同名 `ent_std` 与没模型的 `empty_pool` 不出现、覆盖价）。
- `docs/tokenfunc/channel-groups.md` D3、2.3 表与上架流程：模型广场重新纳入「不可见分组不出现」的入口，写明游客口径。
- 前端 `web/src/features/pricing` 不改：响应形状不变，数据变少即可。

## 验证

- `go vet ./controller/`、`gofmt -l controller/` 无输出。
- `make test-db PKG='./controller -run "TestGetPricingShowsOnlyViewerVisibleGroups|TestModelSquare|TestPerfMetric" -count=1 -v'`：3 个测试（含 sqlite / mysql(skip) / postgres 三库子用例）全部 PASS。
- `go test ./controller/ ./service/ ./middleware/ -count=1`：全部 ok。
- `make api TF_API_PORT=3003` 连 dev schema：匿名 `GET /api/pricing` → 8 个模型、`usable_group` 只剩 `auto` / `default`、`group_ratio={"default":1}`、`auto_groups=["default"]`；本地管理员密钥（default 用户分组）登录态同一结果；匿名 `GET /api/perf-metrics/summary` 200。dev 库所有用户都在 default 分组，企业视角由 PG 测试覆盖。

## 遗留

- 生产发版后 `curl -s https://tokenfunc.com/api/pricing | jq '.usable_group|keys'` 应等于 default 用户分组在 系统设置 › 分组定价 勾选的分组减去空分组；只挂在 default 不可见分组上的模型（如 `ccmax_*` / `official_*` 独有的）游客将看不到，是本次决策的预期结果。
