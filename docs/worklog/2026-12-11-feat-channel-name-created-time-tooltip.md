# 渠道列表 hover 渠道名显示创建时间

- 日期：2026-12-11
- 分支：main
- PR：（直接在 main 开发）
- 关键 commit：见提交记录

## 背景

黑鹰要求：渠道列表里 hover 渠道名时能看到该渠道的创建时间。此前创建时间只藏在备注的气泡里，没有备注的渠道看不到。

## 变更

- `web/src/features/channels/components/channels-columns.tsx` 名称列：`TruncatedText` 换成共享的 `TruncatedCell` 并传 `tooltipContent`，气泡里第一行渠道名（保留截断时看全名的原功能）、第二行「创建时间：YYYY-MM-DD HH:mm:ss」；密钥打码状态下不显示气泡。复用 `formatTimestampToDate` 与上游已有的 `Created:` 文案，不新增 i18n key。
- 顺手修正 `channel-configuration.test.tsx` 三处快捷开关数量断言：上一笔新增「透传上游响应头」开关后，OpenAI / 自定义渠道的快捷开关从 5 变 6、DeepSeek 从 4 变 5（任务插件渠道不显示该开关，仍为 1）。

## 验证

- `bunx vitest run src/features/channels` 全过；`bun check -b` 无类型错误；`oxlint` / `oxfmt --check` 改动文件无报错。
- 本地 dev server 热更新后在渠道列表 hover 渠道名可见创建时间。

## 遗留

无。
