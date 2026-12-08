---
name: model-pricing
description: >-
  核实并配置 tokenfunc 生产环境的模型基准定价：读取渠道或模型的当前定价 → 抓厂商官网国际站美元价 →
  生成表达式 → 用计费引擎校验并反算单价 → 输出差异表 → 用户确认后写入生产 → 回读、冒烟、对账。
  当用户说“核实 / 对齐 / 配置某渠道或某些模型的定价、官网价、基准价”“新渠道的模型没有价格”
  “检查模型价格对不对”时使用。参数是渠道 ID 或模型名，可以给多个。
argument-hint: "[渠道ID... | 模型名...]"
---

# /model-pricing — 模型基准定价核实与配置

**生产环境的价格写错会直接造成多扣或少扣费。写入前必须拿到用户确认，不允许跳过。**

## 固定口径（不用再问用户）

- 一律取**厂商国际站美元价**，国产厂商也一样。国际站没有的模型，才回退到中国站人民币价 ÷ 生产 `USDExchangeRate`，并在报告里标「回退」。
- 限时折扣按原价。
- 一律用表达式计费（`tiered_expr`）。旧的倍率模式和按次模式已弃用，核实时遇到要标出来。
- 这里只配基准价。分组倍率、分组定价是另一套配置，不要动。
- 价格只能来自本次抓到的官网页面原文，不能凭记忆或推测。官网上找不到的模型不配，在报告里写「未找到」。

各厂商的定价页地址、变量对应规则、阈值写法、不能计价的模型类型，都在 `references/vendors.md`，开工前先读。

## 流程

### 0. 前置阅读

这项任务属于计费范畴，按 AGENTS.md 的要求，先用 Read 读完以下文件，再按其中的规则执行：
仓库根目录的 `AGENTS.md`、`.agents/rules/billing.md`、`pkg/billingexpr/expr.md`，以及本技能的 `references/vendors.md`。

### 1. 读取当前状态（只读）

```bash
python3 .claude/skills/model-pricing/scripts/pricing.py channel <id>...   # 传渠道 ID
python3 .claude/skills/model-pricing/scripts/pricing.py models <model>...  # 传模型名
```

脚本自动从 `.claude/settings.local.json` 读取凭据，不要打印凭据，也不要另外导出。
默认连生产 `https://tokenfunc.com`。要连本地 `make dev`，先设 `TOKENFUNC_BASE_URL=http://localhost:3000`，并换成本地管理员凭据。

注意：
- **定价是挂在对外模型名上的**。渠道配了模型映射时，用映射后的上游模型的官方价，配到对外模型名上。
- 同一个模型名可能被多个渠道共用，定价只有一份。改之前确认不会影响其他渠道的同名模型。

### 2. 抓取官网价格

按**模型族**判断属于哪个厂商（不按渠道类型判断，转售渠道里可能混着多个厂商的模型）。每个厂商开一个 `web-fetch` 子代理，多个厂商并行抓取。提示词要包含：
- 定价页 URL，以及要取哪个地域、哪一档（照抄 vendors.md 里对应那一行）；
- 完整的模型清单；
- 每个模型需要的字段：输入 / 输出 / 缓存命中 / 缓存写入单价（USD/百万 token）、输入长度阶梯及阈值、思考与非思考模式价格是否不同、图片 / 音频是否单独计价、是否有限时折扣（有的话给原价）；
- 要求附上页面价格原文片段，找不到就写「未找到」，不许补全或推测。

拿到结果后，核对原文片段与表格是否一致。抓取被截断、缺了某些小节时，换个页面锚点或分段重新抓。

### 3. 生成方案并校验

把拟写入的表达式写成 `.tmp/model-pricing/<YYYY-MM-DD>-plan.json`，格式为 `{"模型名": "表达式"}`，只放要新增或修改的模型。然后跑校验：

```bash
go run ./.claude/skills/model-pricing/scripts/exprcheck .tmp/model-pricing/<date>-plan.json
# 阶梯阈值特殊时，用 --len 指定探测点，例如 --len 1000,128001,262145
```

这个程序走的是后台保存时用的同一套 smoke 校验，然后按每个档位、每个变量反算 USD/百万 token 单价。逐项和官网原文核对：反算结果必须和官网价完全一致（换算出来的价格允许小数第 4 位有舍入误差）。
含时段函数（如 `hour()`）的表达式只会按当前时刻求值，另一个时段的档位要人工核对。

### 4. 差异表与确认

用一张表把每个模型列出来：

| 模型 | 当前配置 | 官网原价（USD/百万 token） | 拟写入表达式 | 结论 |
|---|---|---|---|---|

结论只能是以下几种之一：`一致`（不写入）/ `未配置 → 新增` / `价格不一致 → 修正` / `旧模式 → 转表达式` / `跳过：<原因>` / `未找到`。

另外单独列出所有按惯例做的假设，例如缓存折扣比例、阈值按 1000 还是 1024 进位、回退到中国站价等。

然后用 AskUserQuestion 确认：全部写入 / 只写一部分（让用户勾选）/ 不写入。**没有确认就不写入。**

### 5. 写入、回读、对账

```bash
python3 .claude/skills/model-pricing/scripts/pricing.py apply .tmp/model-pricing/<date>-plan.json
```

脚本会先读取每个模型最新的 `version`，再 PATCH 写入，写完回读并逐字比对表达式。返回 409 说明有人同时在改：重新执行第 1 步，不要强行覆盖。

写入后，每个渠道挑一个最便宜的已配置模型冒烟，并查看消费日志：

```bash
python3 .claude/skills/model-pricing/scripts/pricing.py smoke <model>
python3 .claude/skills/model-pricing/scripts/pricing.py log <model> --n 3
```

按 `额度 = 表达式求值(USD) × QuotaPerUnit(500000) × 分组倍率` 手算一次，要和日志里的 quota 一致（允许取整误差 ±1），日志中的 `billing_mode` 应为 `tiered_expr`，`tier` 应为预期的档位。
冒烟令牌所在的分组如果路由不到目标渠道，就说明没法冒烟，只做回读。

### 6. 汇报

用中文简短汇报：写入了哪些模型、跳过了哪些及原因、所做的假设、回读和冒烟结果。
这里只改了生产配置，没有改代码，所以不需要写 worklog。`.tmp/model-pricing/` 下的方案文件保留，方便追溯。
