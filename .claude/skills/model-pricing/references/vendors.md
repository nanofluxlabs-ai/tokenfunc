# 厂商官方定价来源与换算规则

口径（2026-12-08 黑鹰定）：**一律取厂商国际站美元价**，国产厂商也一样。限时折扣按原价。
国际站确实没有该模型时，才回退到中国站人民币价 ÷ 生产 `USDExchangeRate`，并在报告里标出「回退」。

URL 会变。抓取失败或页面改版时，先在厂商文档站里搜 pricing，不要凭记忆填价格。

| 厂商 | 模型前缀 | 官方定价页（国际站） | 取哪一行 / 注意 |
|---|---|---|---|
| OpenAI | `gpt-` `o3` `o4` `gpt-image-` | https://developers.openai.com/api/docs/pricing | 取 Standard 档（不取 Batch / Flex / Priority）。有长上下文价时，超过阈值的整笔请求按长档计费 |
| Anthropic | `claude-` | https://platform.claude.com/docs/en/about-claude/pricing | Base Input / 5m Cache Write / 1h Cache Write / Cache Hit / Output 分别对应 `p` / `cc` / `cc1h` / `cr` / `c` |
| Google | `gemini-` | https://ai.google.dev/gemini-api/docs/pricing | 取 Paid tier Standard。音频输入单独计价时用 `ai`。缓存存储费（按小时）不计 |
| 阿里百炼 | `qwen` `qwq` | https://www.alibabacloud.com/help/en/model-studio/model-pricing | 取 **International（Singapore）** 行，不取 China (Beijing) / US / Global 行。阶梯按输入长度划分 |
| DeepSeek | `deepseek-` | https://api-docs.deepseek.com/quick_start/pricing | 有高峰 / 低谷时段价，参照 `setting/billing_setting/builtin_billing.go` 里的 `deepSeekPeak` 写法 |
| 智谱 Z.ai | `glm-` | https://docs.z.ai/guides/overview/pricing | 国际站 Z.ai |
| 月之暗面 | `kimi-` `moonshot-` | https://platform.moonshot.ai/docs/pricing/chat | 国际站 platform.moonshot.ai |
| MiniMax | `MiniMax-` `abab` | https://platform.minimax.io/docs/guides/pricing | 国际站 minimax.io。页面上有缓存写入价时配 `cc` |
| xAI | `grok-` | https://docs.x.ai/docs/models | |
| 字节 BytePlus | `doubao-` `seed-` | https://docs.byteplus.com/en/docs/ModelArk/1544106 | 国际站 BytePlus ModelArk |

## 变量对应

- `p` 输入、`c` 输出（思考 token 算在输出里）。
- `cr` 缓存命中、`cc` 缓存写入：官网列了价格才配；不配时，这部分 token 自动按 `p` 计费。
- `cc1h` 只用于 Claude 1 小时缓存写入，`cc12h` 只用于 OpenAI 12 小时缓存写入。
- `img` / `ai` / `ao`：官网对图片、音频输入输出**单独标价且与文本不同**时才配；同价就不配，让它们留在 `p` / `c` 里。
- 阶梯条件一律用 `len`，不用 `p`，否则缓存命中会让请求被误判到低档。写成 `len <= 阈值 ? tier("小档", …) : tier("大档", …)`，档位名用 `0_256k` / `256k_plus` 这种格式。
- 阈值取官网写明的 token 数。官网只写「K」时：阿里按 1024 进位（256K = 262144），OpenAI / Google / Anthropic 按 1000 进位（200K = 200000、272K = 272000）。不确定就在报告里标出来。

## 阿里百炼的缓存规则

定价页只写「上下文缓存享有折扣」，不列具体价格。按百炼通用规则配：
- `cr` = 输入价 × 20%（隐式缓存命中；显式缓存命中实际只收 10%，但上游用量区分不出隐式和显式，统一按 20%）
- `cc` = 输入价 × 125%（显式缓存创建）

## 不能用 token 表达式计价的模型

以下模型跳过，并在报告里写明原因，不要硬凑：
- TTS（按字符计费）、ASR（按音频秒数计费）、视频（按秒计费）：要走任务插件 `u()` 表达式，不在本技能范围内。
- 按张计费的图片模型：只有走 OpenAI Images 协议的渠道才能用 `tier("image", fixed(单价)) * image_count`。百炼图片模型走 alibaba 任务插件，不在本技能范围内。
- Realtime 语音：可以用 `ai` / `ao` 按 token 计价，但要先确认渠道能转发 realtime。
