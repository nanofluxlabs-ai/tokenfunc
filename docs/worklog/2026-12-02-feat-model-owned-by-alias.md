# /v1/models 的 owned_by 支持按渠道类型配置对外别名

- 日期：2026-12-02
- 分支：main
- PR：
- 关键 commit：8bb28cdea（后端）、84040c059（前端）

## 背景

对外接口 `GET /v1/models` 与 `GET /v1/models/:model` 返回的 `owned_by`，上游取的是「模型优先命中的渠道类型」对应 adaptor 的内部名，与后台供应商表无关。sub2api 类型渠道命中时输出 `"sub2api"`，把后端使用号池中转服务暴露给了调用方；newapi、advanced_custom、provider_plugin 同理。

黑鹰拍板：按渠道类型配置一张「渠道类型 → 对外名」映射，root 可改；未配置的类型保持上游行为；兜底仍是 `custom`。不走「改成输出模型厂商」的方案。

## 变更

**后端**
- 新增 `setting/model_setting/owned_by_alias.go`：option `tokenfunc_model_setting.owned_by_aliases`（`*types.RWMap[int,string]`，JSON `{"59":"custom"}`），`GetOwnedByAlias` 读取，`ValidateOwnedByAliasesJSON` 校验（键是合法渠道类型、值 1-64 字符且不含空白 / 控制字符）。
- `model/option.go`：`validateOptionValue` 挂上述校验；保存仍走 `/api/option`（RootAuth），多副本靠 `SYNC_FREQUENCY` 周期重载生效。
- `controller/model.go`：`channelOwnerName` 先查别名；`RetrieveModel` 改为复用 `listUserModelNames`，只认令牌可用模型，`owned_by` 按优先命中渠道计算。**口径变化**：上游只查启动时的静态表，令牌用不到的模型也能查到且 `owned_by` 永远是静态值；现在不可用的模型返回 `model_not_found`，与列表接口一致（黑鹰确认）。

**前端**
- 系统设置 → 模型 → 全局模型配置 卡片新增「模型归属别名」字段（`global-settings-card.tsx`），作为同一表单的一个键保存，不新开分区。
- 新增 `models/owned-by-aliases-editor.tsx`（可增删行：渠道类型 Combobox + 对外名 Input + 删除）与 `models/lib/owned-by-aliases.ts`（JSON ↔ 行、行级校验，规则与后端一致）。行级错误（未选类型 / 空别名 / 重复 / 含空白）通过 `onValidityChange` 上报，无效时禁用保存；重复只标在后出现的行上。
- 组件复用评估：同卡片现用的 `JsonCodeEditor` 要求配置者记渠道类型数字，不可读；`ModelMappingEditor` 是模型名→模型名语义；`AmountDiscountVisualEditor` 每行弹 Dialog 过重；`ChannelGroupsEditor` 字段耦合分组业务。因此新增 feature 组件，内部仍用项目基础组件（Combobox / Input / Button / EmptyState / Label）。
- i18n：16 条新文案写入 `web/src/i18n/locales/tokenfunc/` 七个语言包，含后端三句校验英文。

## 验证

后端
- `gofmt -l` 无输出；`go build ./...` 通过。
- `go test ./controller -run 'TestChannelOwnerName|TestBuildOpenAIModel|TestValidateOwnedByAliasesJSON|TestRetrieveModel|TestListModels' -count=1 -v`：新增 `TestChannelOwnerNameUsesConfiguredAlias`、`TestValidateOwnedByAliasesJSON`、`TestRetrieveModelFollowsPreferredChannelOwnerAndTokenScope` 全部 PASS。
- `go test ./setting/... ./model/... -count=1` 全部 ok。
- 未跑 `make test-db`：本次无 SQL / schema 变更，只读现有 `GetPreferredModelOwnerChannelTypes`；且同一时间另一会话正在共享的 test schema 上跑测试，避免互相干扰。

前端（`web/`）
- `bun run i18n:sync`：只改动 7 个 tokenfunc 语言包，`_extras` / `_reports` 无新增。
- `bun check -b`：No type errors。
- `bun run lint`：本次涉及文件无 error / warning（输出里的 error 均为仓库既有文件）。
- `bun run test -- src/features/system-settings/models`：14 个文件 172 用例全通过，含新增 `owned-by-aliases-serialization.test.ts`、`owned-by-aliases-editor.test.tsx`（渲染行、新增并保存只 PUT 一个键、重复类型禁用保存、空行禁用保存、删光保存 `{}`、无改动不请求）。

手工（本地 `make api` 重启后，脚本 `.tmp` 外的会话 scratchpad 中执行，令牌不回显）
- 建临时 type=59 渠道挂 `gpt-5`、priority 10 使其成为首选：未配别名 `/v1/models` 里 gpt-5 `owned_by=sub2api`，gpt-5-mini（type 1）`openai`。
- root `PUT /api/option/` 配 `{"59":"custom"}`：列表 gpt-5 → `custom`，gpt-5-mini 不变；`/v1/models/gpt-5` → `custom`；`/v1/models/not-exists` 与 `/v1/models/gpt-4o`（静态表有、渠道禁用）→ `model_not_found`。
- 非法值 `{"59":""}`、`[]`、`{"abc":"x"}`、`{"59":"a b"}` 均 `success:false` 且返回对应英文校验句；令牌调 `PUT /api/option/` → 401。
- 清理：别名重置 `{}`、删临时渠道后 gpt-5 恢复 `openai`。

## 遗留

- 映射按渠道类型整体生效：号池类渠道同时转发多家厂商模型时，统一映射成某家厂商名会标错其他模型。前端说明文案已提示用中性值（如 `custom`），精度由配置者负责，代码不按模型名推断。
- 别名只影响 OpenAI 格式的 `/v1/models` 与 `/v1/models/:model`；Anthropic / Gemini 格式的模型列表不含 owner 字段。
- 未配计费的模型本来就不进 `/v1/models`（上游 `HasModelBillingConfig` 过滤），与本次无关，验证时踩到一次。
- 待发版；生产配置需 root 在 系统设置 → 模型 → 全局模型配置 里把 Sub2API 配成 `custom`。
