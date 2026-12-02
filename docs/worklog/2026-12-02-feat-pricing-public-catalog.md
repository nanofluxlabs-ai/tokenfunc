# 模型广场改为公开目录：展示全部模型与渠道分组基准价

- 日期：2026-12-02
- 分支：main
- PR：无（直接提交 main）
- 关键 commit：5781f233d

## 背景

v2026.12.02.1 修复了游客看不到模型广场的问题，但只是让游客按 default 用户分组看。黑鹰重新定位：模型广场是"我们支持哪些模型"的公开目录，不该被"你能用哪个分组"卡住；渠道分组的基准倍率（`GroupRatio`）就是对外标价（目前除特价池外都是 1.0），企业折扣只存在于 `GroupGroupRatio[用户分组][渠道分组]`，所以展示全部渠道分组的基准价不泄露任何谈判价。

## 变更

- 后端 `controller/pricing.go` `GetPricing`：删掉 `filterPricingByUsableGroups`，`data` 返回全部启用渠道的模型；`group_ratio` 保留全部渠道分组，按当前用户分组（游客 = `default`）的 `GroupGroupRatio` 覆盖，没有覆盖就是基准价；`usable_group` 以 `GetUserUsableGroups` 为底（保留 `auto` 与同名分组规则）再用 `setting.ListChannelGroups()` 补齐全部渠道分组及名称；`group_descriptions` 同样全量。
- 令牌分组下拉、`/v1/models`、令牌保存校验等权益入口不改，仍按可见分组控制。
- 前端 `web/src/features/pricing` 不改：响应形状不变，只是数据变多，分组筛选与分组定价表自动覆盖全部分组。
- `controller/tokenfunc_pricing_test.go`：改为 `TestGetPricingIsPublicCatalogWithViewerGroupRatio`，断言游客与企业用户都看到两条模型与全部分组，游客 `group_ratio` 为 default 的覆盖价 + 基准价，企业用户没有覆盖时显示基准价、不沿用 default 的折扣。
- `docs/tokenfunc/channel-groups.md`：D3 与 2.3 表把模型广场从"不可见分组不出现"的入口里拿掉，注明模型广场是公开目录、勾可见只控制能否下单。

## 验证

- `gofmt -l controller/`、`go vet ./controller/` 无输出。
- `make test-db PKG='./controller -run TestGetPricingIsPublicCatalog -count=1 -v'`：PASS。
- `make test-db PKG='./service -run "TestListUserSelectableChannelGroups|TestResolve|TestGetUserUsableGroups|TestMigrateExplicitGroupVisibility" -count=1'`：ok，令牌分组权益链路未受影响。
- `cd web && bun run typecheck`：2011 文件无类型错误；`bun run test -- src/features/pricing`：11 个文件 293 用例全过。
- 发版后待复测：`curl -s https://tokenfunc.com/api/pricing | jq '{models:(.data|length), groups:(.usable_group|keys)}'`，分组数应等于分组定价页渠道分组总数；企业账号登录后专属池显示覆盖价、其它池显示基准价。

## 遗留

- 登录用户在模型广场会看到自己令牌里选不到的分组（例如企业用户看到 `default` 混合池的基准价），这是公开目录的预期行为；如需提示"当前分组不可选"，另起前端改动。
