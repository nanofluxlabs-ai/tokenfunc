# 人民币口径表达式在日志详情 / 模型广场显示为价格表

- 日期：2026-12-12
- 分支：main
- 关键 commit：03a61bfc5

## 背景

黑鹰反馈：Claude 的调用日志「动态计费」显示分档价格表，DeepSeek 只显示原始表达式，看不懂。

## 根因

- 国产模型按定价口径写成 `p * 2 / 6.8`（人民币单价 ÷ 挂牌汇率 R）。
- 前端档位解析 `display.ts` 的 `tokenTier` 只认 `变量 * 单价`，遇到 `/ 6.8` 整个表达式解析失败，`DynamicPricingBreakdown` 退回「原始表达式」。
- 与是否分时段无关：分时段表达式本来就能解析，去掉 `/ 6.8` 即可显示峰 / 谷两行。

## 变更

- `web/src/features/pricing/lib/billing-expression/display.ts`（上游文件）：`tier()` 里每一项允许再除以一个正数常量，除数折算进单价。
  - 价格表以美元单价显示（2 / 6.8 = $0.2941），切到人民币展示即为 ¥2，与国内官网一致。
  - 除数为 0 或变量时仍判定无法解析，保持原样显示表达式。
- 新增 `web/src/features/pricing/lib/__tests__/rmb-divisor-tiers.test.ts`：普通档位、峰谷分时、非法除数三个用例。

## 影响面

`parseTiersFromExpr` 的调用方全部是展示用途：日志详情的分档价格表与计费过程、模型广场 / 模型详情价格、上游同步预览、定价转换预览。这些地方的人民币口径模型都会从「特殊计费表达式」变为价格表。

后台定价编辑器的可视化模式用的是 `visual.ts`，没有改。人民币口径表达式仍然只能在原始表达式模式下编辑，保存时不会把 `/ 6.8` 改写成小数，调整 R 时按 `/ <旧R>` 搜索替换的约定不受影响。

## 验证

- `vitest src/features/pricing src/features/usage-logs src/features/model-pricing src/features/system-settings/models`：64 个文件、1057 个用例通过。
- `bun run typecheck` 通过，改动文件 oxfmt / oxlint 通过。
- 本地库没有人民币口径的消费日志，未在浏览器实测；展示组件未改动。

## 遗留

上游同步时 `display.ts` 的 `tokenTier` 可能冲突，保留 tokenfunc 的除数分支即可。
