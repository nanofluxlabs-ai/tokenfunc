# 挂牌汇率收敛 + 模型广场 USD / CNY 切换 + 接口显式货币

- 日期：2026-12-10
- 分支：worktree-feat-pegged-exchange-rate
- PR：#81
- 关键 commit：85d80d265 / 7feaac4a1 / c0282c54e / 601dae946

## 背景

国产模型与同行渠道按人民币结算，站内 USD 记账，国内客户要看人民币价。排查发现生产同时存在充值售价 7.3、展示折算 6.68、报价单默认汇率 6.85 三个汇率，充值与消耗之间天然有汇率差。方案讨论与决策见 `docs/report/2026-12-10-pegged-exchange-rate-dual-currency.md`。

## 变更

- 后端：删 `operation_setting.Price`，充值、Moonshot 余额、报价单默认汇率全部读 `USDExchangeRate`；option 旧键 `Price` 只读不发布且拒绝写入；`USDExchangeRate` 校验有限正数；新增 Root 接口 `GET /api/tokenfunc/exchange-rate/reference`（欧央行参考汇率，建议值 = 市场价 × 1.02）；日志、key 用量、日志统计、定价接口附带 `quota_per_unit` / `usd_exchange_rate` / `display_currency`。
- 前端：系统设置删充值价字段，挂牌汇率字段始终显示并带「获取参考汇率」；钱包预估与广场读挂牌汇率，去掉 Standard / Recharge 切换；`system-config` store 增加 `viewerDisplayType`，`lib/currency` 以它覆盖站点展示类型；广场工具栏新增 USD / CNY 切换；日志汇总人民币模式提示折算口径；报价单默认汇率读站点 R。
- 文档：企业集成文档（中英）补额度换算口径与 `/api/key-usage/logs`；OpenAPI 新增 `QuotaUnitInfo`。
- 7 种语言 locale 新增文案，删除 `Default exchange rate (1 USD = N CNY)`。
- 第二轮（黑鹰验收反馈）：充值价字段不删，改为只读引用挂牌汇率；广场切换选中态高亮、汇率换算改为悬停提示；展示货币改为账号偏好（`UserSetting.quota_display_currency`），广场切换经 `PUT /api/user/self` 保存，游客仍只在本机生效。
- 第三轮：按黑鹰要求把「展示货币」放进个人资料「偏好设置」块、与「接受未定价模型」同级，随表单 `PUT /api/user/setting` 一起保存（后端字段为指针，旧客户端不带时保持原值），选中项高亮；独立卡片删除。

## 验证

- `GOWORK=off go build ./...` 通过。
- `make test-db PKG='-count=1 ./model/ ./service/ ./controller/ ./setting/... ./router/'` 全部 `ok`（router 首次因新路由未登记访问令牌规则失败，补 `middleware/access_token_routes.go` 后通过）。
- `go test ./service/ -run TestGenerateQuoteMarkdownGolden -update-golden` 重生成 golden，仅汇率说明一行变化。
- `cd web && bun check -b` 无类型错误；`oxlint` 对改动文件无 error；`bunx vitest run src/lib src/features/pricing src/features/quotes src/features/wallet src/features/system-settings src/features/usage-logs src/features/docs` 全部通过。
- worktree slot 3 本地实例（API 3003 / 前端 5176）手工验证：
  - `PUT /api/option/` 写 `USDExchangeRate=0` 被拒，写 `Price` 被拒，写 `6.68` 成功且审计记录 `before 7.3 / after 6.68`；
  - `/api/user/amount` 10 美元预估 66.80；`/api/status` 的 `price` 与 `usd_exchange_rate` 同为 6.68；`/api/pricing` 含三个新字段；
  - 参考汇率接口返回市场价 6.6744（2026-12-09）、建议值 6.81；
  - Chrome：货币与展示页只剩挂牌汇率一个字段，按钮取到建议值并可回填；支付网关页「充值价格」只读显示 6.68；广场工具栏 USD / CNY 选中高亮、悬停显示「1 USD = 6.68 CNY（平台挂牌汇率）」，切 CNY 后钱包 ¥1,336 且 `/api/user/self` 的 setting 里出现 `quota_display_currency: CNY`；个人资料「偏好设置 → 展示货币」选 CNY 保存后钱包 ¥1,336、账号 setting 为 CNY，选回跟随站点保存后全站回 $；报价单生成页默认汇率 6.68。

## 遗留

- 服务端格式化的金额字串（额度不足报错、充值日志 content、余额通知）仍按站点模式。
- 广场 `rechargePrice` URL 参数与 `showRechargePrice` 管线已无作用，待清理。
- 定价口径切换（国产模型按国内站人民币价 ÷ R）待发版后用 `/model-pricing` 执行；`.cn` 入口待域名与备案信息。
