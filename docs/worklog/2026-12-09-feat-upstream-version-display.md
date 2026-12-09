# 系统维护页展示当前同步的上游 new-api 基线版本

- 日期：2026-12-09
- 分支：main
- PR：
- 关键 commit：

## 背景

tokenfunc 的版本号是 `v2026.x`，与上游 new-api 的 `v1.0.0-rc.N` 不可比。此前运行中的实例无法得知自己同步到了哪个上游 rc：顶栏只显示自家版本，系统维护页的「检查更新」拿 GitHub 上游 release 和 `v2026.x` 对比，结果没有意义；唯一的记录是 worklog 和开发机上的 `make upstream-status`。用户要求在 系统设置 › 运营设置 › 系统维护 直接展示当前同步的上游版本号。

## 变更

- **基线记录文件**：仓库根目录新增 `UPSTREAM_VERSION`（当前 `v1.0.0-rc.51`）。CI 镜像构建是浅克隆、没有上游 remote 和 tag，构建期算不出 merge-base，所以必须落文件；git 仍是真值，文件只是快照。
- **构建注入**：`Dockerfile`、`scripts/tokenfunc/tke-local-image.sh`、`makefile` 的 `api-build` 都通过 ldflags `-X` 把文件内容注入新增的 `common.UpstreamVersion`（放 `common/tokenfunc_constants.go`，与上游常量分离）。上游自带的 `release.yml` / `electron-build.yml` 不是 tokenfunc 的发版路径，未改。
- **接口**：`/api/status` 新增 `upstream_version` 字段（`controller/misc.go` 一行接线）。
- **前端**：`UpdateCheckerSection` 版本卡片从 2 列改 3 列，新增「上游基线版本」卡片；`SystemStatus` 类型加 `upstream_version`；翻译 key `Upstream baseline` 写入 `web/src/i18n/locales/tokenfunc/` 七个语言文件。未注入时显示「未知」。
- **「检查更新」比较基准**（第二轮，黑鹰拍板）：`use-system-update.ts` 的 `currentVersion` 改为优先取 `upstream_version`，未注入时回落到自家版本保持上游行为；更新弹窗里「当前版本」标签改为「上游基线版本」，避免把 rc 号误读成自家版本。上游文件各改一处接线。
- **同步流程护栏**：`make upstream-status` 对比文件与 git describe 算出的基线，不一致打警告；`make upstream-merge` 合并成功后自动写入文件并并入 merge commit，冲突提示里带上手写该文件的命令；`/upstream-sync` skill P3 与 `docs/tokenfunc/development.md` §4.6 同步更新（原「基线不另记文件」一条改写）。

## 验证

- `go build ./...` 通过；`go test ./controller/ -run TestGetStatus -count=1` 通过（新增 `TestGetStatusReturnsUpstreamVersion`：注入值透传、未注入为空串）。
- `bun check -b` 无类型错误；`oxlint` / `oxfmt --check` 对改动的 3 个前端文件无 error、格式正确。
- `vitest run`：新增 `maintenance/__tests__/update-checker.test.tsx`（有基线显示、空白回退「Unknown」）+ `system-update` + `i18n/tokenfunc` 共 4 个文件 62 个用例通过。
- 第二轮：新增 `system-update/__tests__/upstream-baseline.test.tsx`（基线 rc.51 对最新 rc.52 报有更新、基线等于最新无更新、未注入回落自家版本），`system-update` + `maintenance` 共 5 个文件 68 个用例通过；`bun check -b`、oxlint、oxfmt 通过。
- `bun run i18n:sync` 跑后七个 locale 文件只多出各一行，无重排、无 `_extras` 变动。
- `make upstream-status`：文件为 rc.51 时无警告；临时改成 rc.50 时输出「与 merge-base 基线不一致，请改成 v1.0.0-rc.51」警告，随后恢复。
- 端到端：`make api` 用新 ldflags 重编并重启本地 API，`curl localhost:3000/api/status` 返回 `upstream_version=v1.0.0-rc.51`（`version=v0.0.0` 为本地未注入的预期值）。
- 品牌门禁 `git grep` 为空。

## 遗留

- 当前实际落后：上游 rc.52 已于 2026-11-28 发布（+50 commit），可排期 `/upstream-sync`。
