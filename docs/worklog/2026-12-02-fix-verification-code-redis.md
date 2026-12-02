# 邮箱验证码 / 密码重置 token 改存 Redis，修复多副本下随机"验证码过期"

- 日期：2026-12-02
- 分支：main
- PR：
- 关键 commit：1901047a3

## 背景

用户用 QQ 邮箱注册，收到验证码后不到 1 分钟填入，提示"验证码错误或已过期"。生产 TKE 上 tokenfunc-api 跑 3 个 slave 副本，Service / Ingress 均无会话保持。

## 变更

- `common/verification.go`：`RedisEnabled` 时验证码写 Redis，key 为 `tokenfunc:verification:<purpose>:<email>`，TTL 等于 `VerificationValidMinutes`；读取命中即常量时间比较，未命中或 Redis 异常回退内存 map；`DeleteKey` 同时删 Redis 与内存。未启用 Redis 时行为与原来一致。直接调 `RDB.Set` 而不走 `RedisSet`，避免 debug 日志打印验证码。
- `controller/user.go`：注册写库成功后立即 `DeleteKey`，验证码一次性消费（OWASP ASVS V2.5 / Forgot Password Cheat Sheet：令牌单次使用）。密码重置流程原本已有删除。
- `common/log_text.zh-CN.json`：补三条回退日志的中文文案。
- 新增 `common/verification_test.go`：miniredis 模拟"发码实例与校验实例不共享内存"，覆盖跨实例校验、大小写 / purpose 隔离、TTL 到期、删除后不可重放、Redis 关闭时的内存回退。

## Bug 根因

验证码存在 Go 进程内存 `verificationMap`，多副本之间不共享。发码请求落到 Pod A、注册请求落到 Pod B 时 B 查不到记录，返回与过期同一句提示。3 副本下失败概率约 2/3。密码重置链接走同一个 map，同样受影响。自 2026-11-18 生产切到 TKE 多副本起存在。

## 验证

- `go build ./...`、`go vet ./common/ ./controller/` 通过。
- `go test ./common/ ./controller/ -count=1`：均 ok（controller 60s）。
- 新增 3 个用例全部 PASS。
- 未在真实多 Pod 环境实测，发版后需用新邮箱注册一次确认。

## 遗留

- 本仓库其他进程内状态（如有）未逐一审计，仅修复验证码这一处。
