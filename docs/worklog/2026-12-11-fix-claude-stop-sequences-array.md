# Claude → OpenAI 转换时 stop_sequences 始终以数组下发

- 日期：2026-12-11
- 分支：main
- PR：
- 关键 commit：见本文件所在提交

## 背景

用户用 Claude Code（auto mode）经 `/v1/messages` 调 glm-5.3，命中渠道 #34（glm tokenwoo.com，OpenAI 兼容），上游返回 400 `stop must be an array of strings`，原样回给客户端。CLS 7 天内该报错全部来自 #34：12-09 38 次、12-10 7 次（样例 request_id `202612100354028076627548268d9d6HFRN5Qum`）。同供应商的 #35（kimi）、#36（deepseek）7 天内没有这个报错。

## 变更

- `relaykit/relayconvert/internal/claude_messages/to_oai_chat_req.go`：`stop_sequences` 非空时原样以数组写入 OpenAI `stop`，删除「单元素降成字符串」分支。这是上游 new-api 文件，同步上游时留意冲突。
- 新增单测 `tokenfunc_to_oai_chat_stop_test.go`，覆盖 0 / 1 / 2 个 stop 序列。

## Bug 根因

上游 new-api 在 2025-03（`78fc3a191 feat: claude relay`）引入：Claude 请求只有 1 个 stop_sequence 时，转成 OpenAI 的字符串形式 `stop:"x"`。OpenAI 规范两种形式都允许，但部分兼容上游只接受数组。触发条件：Claude 协议请求带单元素 `stop_sequences`，且转发到这类 OpenAI 兼容渠道。auto mode 请求带单元素 stop 是推断，网关不存请求体，未直接证实。

兼容性：网关内部读取 `Stop` 的适配器（zhipu_4v、ollama、aws、gemini、OpenAI→Claude 反向转换）都同时接受字符串和数组，改成数组不影响它们。

## 验证

- `cd relaykit && go test ./relayconvert/...` 全部通过。
- 还原旧代码后新单测的单元素用例失败，恢复修复后通过。
- 主模块 `go build ./...` 通过。

## 遗留

发版后在 CLS 查 `msg:"stop must be an array"`，确认归零。
