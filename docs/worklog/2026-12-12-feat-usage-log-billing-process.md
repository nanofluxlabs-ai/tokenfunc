# 调用日志详情新增「计费过程」

- 日期：2026-12-12
- 分支：worktree-feat-usage-log-billing-process
- PR：
- 关键 commit：d73a9bcac（后端）

## 背景

黑鹰要求日志详情参照同类产品展示计费过程，逐项列出「token 数 / 1M × 单价」，再乘专属倍率得出合计，并注明「仅供参考，以实际扣费为准」。客户对账时能直接看到每一分钱怎么来的。

## 变更

- **后端**（上游文件，单行改动）：`pkg/billingexpr/settle.go` 去掉 `img_cr` 判断，按 token 结算时一律把归一化后的计费 token 记入日志 `other.billing_tokens`。
  - 上游原本只在表达式引用 `img_cr` 时才记录，普通模型的日志里没有这些数。
  - 前端如果用 prompt / completion / cache 列反推，遇到 Claude 缓存折进输入、1h 缓存合并等情况会算错，所以选择在后端记录。
  - `types.go` 注释和 `expr.md` 已同步注明这是 tokenfunc 的取舍。
- **前端**：
  - 新增 `usage-logs/components/dialogs/billing-process.tsx`。
    - 单价从日志里 `expr_b64` 命中的档位取，token 数取 `billing_tokens`，倍率按以下顺序相乘：先乘命中的 `request_rules` 倍率，再乘专属倍率或分组倍率。
    - 金额跟随用户的展示货币。
    - 算式结果和实扣相差超过 1 quota 时，追加一行「实际扣费」。表达式含 tier 之外的结构（如 `max()`）时会出现这种差额。
    - 显示条件：只对 `tiered_expr` 且按 token 计费、并带 `billing_tokens` 的消费日志显示；按次计费和旧日志不显示。
  - `details-dialog.tsx` 改了两处：
    - 在「计费详情」后接入新组件。
    - 「可计费 token 明细」与「图片缓存」行不再显示 0 值。否则所有日志都会多出一整块全 0 的行。
  - i18n：`Request rule`、`For reference only; the actual charge prevails` 两个 key，写入 tokenfunc 覆盖层的七种语言。`Actual charge` 沿用已有译文。

## 验证

- 后端：
  - `make test-db PKG='-count=1 ./service/ ./pkg/billingexpr/'` 通过，其中 `text_quota_test` 的断言改为：token 单位必须带 `billing_tokens`，request 单位不带。
  - `./relay/... ./controller/` 通过，`go vet` 通过。
- 前端：
  - `bun run typecheck` 通过。
  - `vitest src/features/usage-logs` 共 32 个文件、497 个用例通过，其中新增 `billing-process.test.tsx` 3 个用例：输入 + 补全 × 专属倍率 0.55 = $0.04675、缓存项 + 请求规则倍率 + 实扣行、不渲染条件。
  - 本次改动的文件通过 oxfmt / oxlint 检查。
- 本地冒烟：
  - worktree API 3005 连 dev schema，自动渠道测试 #20 gpt-5.6-terra 产生的新日志带 `billing_tokens`（p=16, c=41）。
  - 16×$2 + 41×$12 = $0.000524，对应 quota 262，与日志一致。
  - 浏览器打开日志详情，显示 `(Input 16 tokens / 1M × $2 + Output 39 tokens / 1M × $12) × Group Ratio 1 = $0.0005`，零值行已隐藏。

## 遗留

- 旧日志没有 `billing_tokens`，不显示计费过程。
- 上游同步时 `settle.go` 那一行可能冲突，保留 tokenfunc 的写法即可。
- CNY 展示没有在浏览器里实测。用的格式化函数和「计费详情」里的单价相同，人民币口径的模型会显示国内官网价。
