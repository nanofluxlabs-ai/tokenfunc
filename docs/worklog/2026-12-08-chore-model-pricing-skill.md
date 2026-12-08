# 新增 /model-pricing 技能：一键核实并配置模型基准定价

- 日期：2026-12-08
- 分支：main
- PR：
- 关键 commit：f70e07f85

## 背景

接入百炼 Token Plan（渠道 #33）时，6 个 qwen 模型在系统里没有价格，模型定价页的「同步价格」也查不到。只能手工去官网查价、换算、写表达式，再逐个粘贴到后台。以后每加一个渠道、每核实一次价格都要重复这一套，所以把流程固化成技能。

同时定下价格口径：基准价一律取厂商国际站美元价，国产厂商也一样；限时折扣按原价；计费一律用表达式。

## 变更

新增 `.claude/skills/model-pricing/`，只放工具，不动业务代码：
- `SKILL.md`：完整流程。读取当前定价 → 按模型族并行抓官网价 → 生成表达式 → 校验并反算单价 → 输出差异表 → AskUserQuestion 确认后才写入 → 回读、冒烟、对账。
- `references/vendors.md`：各厂商国际站定价页、取哪个地域和哪一档、计费变量对应、阈值进位规则、百炼缓存规则、不能用 token 表达式计价的模型类型。
- `scripts/pricing.py`：调用生产管理接口。子命令有 `channel`、`models`、`apply`（带 `expected_version` 的 PATCH，写完回读逐字比对）、`smoke`、`log`。凭据从 `.claude/settings.local.json` 读取，不打印。
- `scripts/exprcheck/main.go`：调用 `billing_setting.SmokeTestExpr` 做保存前校验，并按上下文长度和变量反算每档单价（含 `fixed` 按次价）。目录以 `.` 开头，不会被 `go build ./...` 编进去。

## 验证

- `python3 .claude/skills/model-pricing/scripts/pricing.py channel 33`：环境变量里去掉管理员凭据后，仍能从 settings.local.json 读到。正确列出 6 个模型及其表达式。
- `pricing.py models MiniMax-M2 gpt-4o claude-sonnet-4-6`：能分别识别表达式模式和旧模式（gpt-4o 显示为 `CacheRatio`/`ModelRatio`）。
- `pricing.py log qwen3.8-flash --n 1`：返回渠道、分组、token、额度和档位 `standard`。
- `go run ./.claude/skills/model-pricing/scripts/exprcheck <测试方案>`：负价表达式被 smoke 拦截，退出码 1。Claude 缓存价、qwen 256K 阶梯、`fixed(0.01)` 按次价都按档位反算正确。
- `gofmt -l`、`go vet` 均无输出。
- `apply` 子命令用的是同一个接口，同样的请求体在当天给 6 个 qwen 模型写入定价时已经跑通（回读一致，冒烟扣费 15 额度，和手算一致）。脚本本身还没有在生产上执行过写入。

- 首次正式使用 `/model-pricing 33`：发现 `exprcheck` 的 `--len` 写在文件名后面时不生效（Go flag 包遇到第一个非 flag 参数就停止解析），已修复。随后按国际站口径修正了 6 个 qwen 模型，`apply` 回读 6/6 一致。qwen3.8-flash 冒烟扣 8 额度，与手算 16.65 ÷ 1,000,000 × 500,000 ≈ 8.3 一致。

- 第二次使用（核实全部 26 个渠道）：Kimi 国际站价格表靠前端渲染，web-fetch 抓到的是空表。改为用 curl 拉页面，从内嵌的 MDX `DocTable rows` 中提取价格。已把这个方法写进 `references/vendors.md`「抓取难点」一节，并实测提取出 K3 / K2 两张表。同一节还补充了 MiniMax 退役模型、Google 页面跳转、DeepSeek UTC 时段的处理说明。

## 遗留

- 官网对 qwen3.8-max、qwen4-max、qwen3.8-flash 只写了缓存价「见百炼控制台」，没有给数值。暂按通用比例配置（命中 20%、创建 125%），查到控制台价格后要更正。
- vendors.md 里的定价页 URL 会随厂商改版失效，失效时更新这个文件。
