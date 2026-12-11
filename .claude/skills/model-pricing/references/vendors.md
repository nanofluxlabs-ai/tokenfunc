# 厂商官方定价来源与换算规则

口径按渠道成本货币分两套（2026-12-10 黑鹰定，详见 SKILL.md「固定口径」）：美元成本渠道取下表「国际站」；
国产官方渠道与同行人民币渠道取下文「国内站」人民币价 ÷ 生产挂牌汇率 R（`/api/status` 的 `usd_exchange_rate`），表达式写字面除法。限时折扣按原价。

URL 会变。抓取失败或页面改版时，先在厂商文档站里搜 pricing，不要凭记忆填价格。

| 厂商 | 模型前缀 | 官方定价页（国际站） | 取哪一行 / 注意 |
|---|---|---|---|
| OpenAI | `gpt-` `o3` `o4` `gpt-image-` | https://developers.openai.com/api/docs/pricing | 取 Standard 档（不取 Batch / Flex / Priority）。有长上下文价时，超过阈值的整笔请求按长档计费 |
| Anthropic | `claude-` | https://platform.claude.com/docs/en/about-claude/pricing | Base Input / 5m Cache Write / 1h Cache Write / Cache Hit / Output 分别对应 `p` / `cc` / `cc1h` / `cr` / `c` |
| Google | `gemini-` | https://aistudio.google.com/docs/pricing | 取 Paid tier Standard。音频输入单独计价时用 `ai`。缓存存储费（按小时）不计 |
| 阿里百炼 | `qwen` `qwq` | https://www.alibabacloud.com/help/en/model-studio/model-pricing | 取 **International（Singapore）** 行，不取 China (Beijing) / US / Global 行。阶梯按输入长度划分 |
| DeepSeek | `deepseek-` | https://api-docs.deepseek.com/quick_start/pricing | 有高峰 / 低谷时段价，参照 `setting/billing_setting/builtin_billing.go` 里的 `deepSeekPeak` 写法 |
| 智谱 Z.ai | `glm-` | https://docs.z.ai/guides/overview/pricing | 国际站 Z.ai |
| 月之暗面 | `kimi-` `moonshot-` | https://platform.kimi.ai/docs/pricing/chat | 国际站。表格靠前端渲染，web-fetch 抓到的是空表，按下文「抓取难点」的方法提取 |
| MiniMax | `MiniMax-` `abab` | https://platform.minimax.io/docs/guides/pricing | 国际站 minimax.io。页面上有缓存写入价时配 `cc` |
| xAI | `grok-` | https://docs.x.ai/docs/models | |
| 字节 BytePlus | `doubao-` `seed-` | https://docs.byteplus.com/en/docs/ModelArk/1544106 | 国际站 BytePlus ModelArk |

### 国内站（人民币成本渠道用）

2026-12-11 已确认以下地址可访问（HTTP 200）；页面是否前端渲染、价格表在哪个锚点，首次使用时按「抓取难点」的方法确认后补到下文。

| 厂商 | 模型前缀 | 官方定价页（国内站，元/百万 token） | 注意 |
|---|---|---|---|
| 阿里百炼 | `qwen` `qwq` | https://help.aliyun.com/zh/model-studio/model-pricing | 取「中国内地（北京）」行。阶梯按输入长度划分 |
| DeepSeek | `deepseek-` | https://api-docs.deepseek.com/zh-cn/quick_start/pricing | 时段价同国际站写法（`deepSeekPeak`） |
| 智谱 | `glm-` | https://bigmodel.cn/pricing | |
| 月之暗面 | `kimi-` `moonshot-` | https://platform.moonshot.cn/docs/pricing/chat | 大概率与国际站一样是前端渲染，按 Kimi 的方法提取 |
| MiniMax | `MiniMax-` `abab` | https://platform.minimaxi.com/docs/guides/pricing | |
| 字节火山方舟 | `doubao-` `seed-` | https://www.volcengine.com/docs/82379/1544106 | |

## 抓取难点

### Kimi：价格表是前端渲染的

`platform.moonshot.ai` 会 301 跳转到 `https://platform.kimi.ai/docs/pricing/chat`。用 web-fetch 抓这个页面（包括 `.md` 版本）拿到的价格表是空的（`<tbody />`），子代理会报「未找到」。
但页面 HTML 里嵌着 MDX 源码，价格行就在 `DocTable` 组件的 `rows:[...]` 里。直接用 curl 拉页面，再用脚本提取：

```bash
mkdir -p .tmp/model-pricing/kimi
curl -sL -m 30 -A "Mozilla/5.0" https://platform.kimi.ai/docs/pricing/chat -o .tmp/model-pricing/kimi/chat.html
python3 - .tmp/model-pricing/kimi/chat.html <<'EOF'
import re, sys
s = open(sys.argv[1], encoding="utf-8").read().encode().decode("unicode_escape", errors="ignore")
# 每张表：先打印列名，再打印每一行
for m in re.finditer(r"columns:\[(.*?)\],rows:\[(.*?)\]\]\}\)", s, re.S):
    cols = re.findall(r"(?:title:`([^`]+)`|children:`([^`]+)`)", m.group(1))
    print("列:", [a or b for a, b in cols])
    for row in re.findall(r"\[(.*?)\](?=,\[|$)", m.group(2) + "]"):
        print("  ", re.findall(r"`([^`]+)`", row))
EOF
```

- 2026-12 时有两张表。K3 系列：Input / Output / Cached Input / 5m writes / 1h writes，分别对应 `p` / `c` / `cr` / `cc` / `cc1h`。K2 系列：Input / Output / Cached Input，不配缓存写入。
- K3 表的模型名带链接，所以每行第一个值是 `/guide/...` 链接路径，跳过它，从模型名开始与列名一一对应。
- 每一列的含义以脚本打印出的列名为准，不要按列的顺序去猜。页面改版后正则匹配不到时，搜 `rows:[` 和模型名附近的原文，直接人工读。
- 报告里要附上提取到的原始行，作为价格原文片段。

### MiniMax：退役模型没有价格

国际站和中国站的定价页只列出在售模型。官方退役的模型（例如 2026-11-18 退役的 M2.5、M2.7 系列）没有价格，结论写「跳过：官方已退役」，并建议把这些模型从渠道里下架。

### Google：页面会跳转

`ai.google.dev/gemini-api/docs/pricing` 会 301 跳转到 `aistudio.google.com/docs/pricing`。页面超过 10 万字，抓取时要分段读。注意页面上「through <日期>」这类写明截止日期的低价，属于限时价。

### DeepSeek：时段用 UTC

官网写的高峰时段是 UTC 01:00–04:00、06:00–10:00（周一到周五），换成北京时间是 09:00–12:00、14:00–18:00。表达式统一用 `setting/billing_setting/builtin_billing.go` 里的 `deepSeekPeak` 写法（Asia/Shanghai 时区，左闭右开区间）。不要把 UTC 时间直接填进 `hour("Asia/Shanghai")`，2026-12-08 生产上就因为这么写出过错位的 bug。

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
