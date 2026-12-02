# 模型广场未登录看不到模型：游客按 default 用户分组展示

- 日期：2026-12-02
- 分支：fix/pricing-anonymous-default-group
- PR：#79
- 关键 commit：10e9f6b22

## 背景

黑鹰反馈：未登录访问模型广场一个模型都没有，但模型广场本意就是给未注册用户看的。生产实测未带 cookie 请求 `GET /api/pricing`，`success=true` 但 `data=[]`、`group_ratio={}`、`usable_group={"auto":"自动分组"}`。

## 变更

- 后端 `controller/pricing.go` `GetPricing`：解析用户分组时以 `setting.DefaultGroupKey`（`default`）为初值，登录且读到用户缓存才覆盖为用户自己的分组；`GroupGroupRatio` 的倍率覆盖循环移出登录分支，对游客同样按 `default` 用户分组计算。游客看到的模型、分组、倍率与新注册用户（`User.Group` 默认 `default`）登录后完全一致。
- 回归测试 `controller/tokenfunc_pricing_test.go`：在真实 PG 上种 `default` / `ent_pool` 两条 ability，基线只留 `auto`，断言游客只看到 default 的模型与倍率、企业用户仍只看到自己勾选的池。
- 不改前端：`web/src/features/pricing` 已按 `usable_group` 渲染，数据对了就显示。不改 `service.GetUserUsableGroups` 空分组返回基线的语义，`middleware/distributor.go`、`controller/user.go` 等上游调用依赖它。

## Bug 根因

PR #76（分组定价）把渠道分组可见性改成按用户分组显式勾选，`service.MigrateExplicitGroupVisibility` 启动时把全局基线 `UserUsableGroups` 清空只剩 `auto`。上游 `GetPricing` 对未登录用户 `group=""`，`GetUserUsableGroups("")` 只返回基线，于是游客的可见分组只剩 `auto`；没有模型的 `EnableGroup` 含 `auto`，`filterPricingByUsableGroups` 把全部模型过滤掉。上游原本靠基线里的 `default` 让游客看见模型，迁移后这条路断了。

影响：自 2026-11-06 v2026.11.06.1 起所有未登录访客的模型广场与模型详情页为空；登录用户不受影响。

## 验证

- `go build ./controller/ && go vet ./controller/`、`gofmt -l controller/` 无输出。
- `make test-db PKG='./controller -run TestGetPricingAnonymousUsesDefaultUserGroup -count=1 -v'` 通过（PostgreSQL 共享实例 test schema）。
- 用 `git stash` 暂时去掉 `controller/pricing.go` 的修复再跑同一测试：三条断言按预期失败（`usable_group` 只有 `auto`、`data` 为空、`group_ratio` 为空），确认测试复现了线上问题。
- 本机 :3000 上正在跑的旧版 API 未登录返回仍为空，与生产现象一致；修复后的行为由 PG 测试覆盖。

## 遗留

无。
