# 方案：对外随机 public_id 替代自增用户 ID

- 日期：2026-12-10
- 状态：2026-12-10 黑鹰决定不做。理由：面向企业客户，自助注册用户与真实企业用户混在一起，账号总数被推算无实际损失；只保留个人资料页隐藏 ID（已上线 commit 5a7a6a576）
- 前置：个人资料页 ID 徽章已删（commit 5a7a6a576）

## 结论

要做就必须全链路，只换 `/api/user/self` 一处等于没做：用户自助接口返回的每条日志、令牌、充值、审计记录都带 `user_id`，值就是自己的自增 ID。

方案 = **users 表加 `public_id` 列** + **用户自助路由组统一剔除 `user_id` / `inviter_id`**。内部关系、session、计费、审计全部仍用 int id，不动。

工作量约 1 人日。上游合并冲突点 4 处，均为单行级别。

## 外露面清单（普通用户可达）

| 外露点 | 字段 | 处理 |
|---|---|---|
| `GET /api/user/self`、`POST /api/user/login`、`POST /api/user/auth/refresh` | `id`、`inviter_id` | 删 `id` 与 `inviter_id`，新增 `public_id` |
| `/api/log/self*`、`/api/token/*`、`/api/user/topup/self`、`/api/user/audit/self`、订阅 / 签到 / 企业 / 推广中心 self 接口 | 记录里的 `user_id` | 响应过滤中间件统一剔除 |
| `GET /api/log/self/export` | 导出列 | 单独确认导出格式后去掉 user_id 列 |

管理员接口不处理，管理员本来就该看到内部 ID。

## 设计

### public_id 格式

`u_` + 10 位 Crockford base32，随机 50 bit。例：`u_7K3MQ9X2BD`。

- 短，客服可口述、可打字；不含易混字符 I / L / O / U。
- 不用 Hashids 之类可逆编码，可逆等于没藏。
- 不用 UUID，36 位对客沟通不友好。
- 唯一索引兜底，冲突时重试一次。

### 存储

`users` 表加一列：

```go
PublicId string `json:"public_id" gorm:"type:varchar(16);uniqueIndex;column:public_id"`
```

- 直接加在上游 `model/user.go` 的 `User` 结构体里，一行，合并冲突面最小。不做独立表，join 不值得。
- 新用户：在 `User.Insert` 生成。
- 历史用户：启动时跑一次回填迁移，PG only，按 id 批量 UPDATE，幂等（只处理 `public_id IS NULL OR = ''`）。沿用 `model/enterprise_*_migration.go` 的写法。

### self DTO

`controller/user.go` 的 `buildSelfUserData`：

- 删 `"id"`、`"inviter_id"`
- 加 `"public_id"`

### 响应过滤中间件

新增 `middleware/tokenfunc_user_id_redact.go`，挂在用户自助路由组：

- 只处理 `Content-Type: application/json` 且 2xx 的响应，缓冲后递归删除 `user_id` 键，再写回。
- 跳过流式、文件导出、非 JSON。
- 性能：日志分页 100 条，解析 + 重编码毫秒级，可接受。
- 为什么不逐个 controller 改 DTO：上游 controller 大多直接 `c.JSON` 吐 GORM 模型，逐个改侵入大、每次同步上游都要重做。

### 管理员侧

- 用户列表加 `public_id` 列，客户报码时能对上。
- `SearchUsers` 的 keyword 支持匹配 `public_id`。

### 前端

- `auth-store` 用户类型：`id: number` → `public_id: string`。
- 10 处 `auth.user?.id` 用途全是 React Query 缓存 key / localStorage key / 自身相等比较，没有一处把 id 发给后端。改名即可，无逻辑变化。
- 管理员用户列表沿用 `id`，加 `public_id` 列。
- 测试 mock 中的 `user.id` 同步改。

## 不改的部分

- session cookie、Casbin、企业成员 `user_id` 外键、日志表、计费、审计存储：内部一律 int id。
- `aff_code` 本来就是随机码，推广链接不受影响。

## 成本与风险

| 项 | 估计 |
|---|---|
| 后端 | `model/user.go`、`controller/user.go`、新增中间件、`router/api-router.go` 挂载、回填迁移、测试，约 6 文件 |
| 前端 | `auth-store` + 10 处改名 + 用户列表列 + 测试 mock，约 15 文件 |
| 上游冲突点 | `User` 结构体一行、`buildSelfUserData`、router 两行挂载 |
| 工作量 | 约 1 人日，含 PG 回填验证与前端回归 |
| 残余泄露 | 控制台 API 无；`inviter_id` 对被邀请人彻底隐藏 |

## 验证要点

- 回填迁移在 dev schema 跑两次，第二次 0 行更新。
- 新注册用户 `public_id` 非空且唯一索引生效。
- `/api/user/self`、登录、刷新三接口响应无 `id` / `inviter_id`。
- `/api/log/self`、`/api/token/`、`/api/user/topup/self` 响应无 `user_id`，管理员同名接口仍有。
- 前端 `bun check -b`、lint、现有测试通过；游乐场本地存储 key 迁移后旧数据会丢，需确认是否接受。
