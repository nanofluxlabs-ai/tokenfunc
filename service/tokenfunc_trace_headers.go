package service

import (
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/setting/trace_setting"

	"github.com/gin-gonic/gin"
)

// 调用追踪 L1（TokenFunc 二开）：上游请求 ID 提取（写 logs.upstream_request_id），以及写系统日志用的请求头快照。
// 请求头不写调用日志：调用日志只放元信息与计费，头信息到 CLS 按 request_id 查。

const ginKeyUpstreamAttemptStart = "tokenfunc_upstream_attempt_start"

const (
	// traceHeaderValueMax 单个头值记录上限，超出截断
	traceHeaderValueMax = 512
	// traceHeadersPerGroupMax 每组头（下游请求 / 上游请求 / 上游响应）最多记录个数，按头名排序取前面的
	traceHeadersPerGroupMax = 60
	// traceHeadersMax 带摘要时三组头序列化后的总上限：加上摘要（≤ 4KB）与元信息，整行不超过 15000 字节
	traceHeadersMax = 9000
	// traceHeadersMaxWithoutSummary 不带摘要时把摘要的份额让给请求头
	traceHeadersMaxWithoutSummary = 13000
	// traceHeaderTrimmedValueMax 超出总上限时把每个头值压到这么长
	traceHeaderTrimmedValueMax = 64
	// traceMaskedValue 黑名单头（凭据等）只记头名，值固定写成这个
	traceMaskedValue = "***"
)

// BeginUpstreamAttempt 每次发往上游前调用：调用序号 +1、记录开始时间，并清掉上一次调用遗留的上游请求 ID，
// 避免本次调用没拿到响应（连接失败）时错误日志沿用上一次的值。
func BeginUpstreamAttempt(c *gin.Context) {
	if c == nil {
		return
	}
	c.Set(ginKeyUpstreamAttempt, c.GetInt(ginKeyUpstreamAttempt)+1)
	c.Set(ginKeyUpstreamAttemptStart, time.Now())
	c.Set(common.UpstreamRequestIdKey, "")
}

// CaptureUpstreamResponseTrace 收到上游响应时调用：按头名列表提取上游请求 ID（渠道覆盖优先于全局），
// 按开关挂上写系统日志的 tee（请求头 / 请求结构摘要），命中抓包任务时开始抓取。
func CaptureUpstreamResponseTrace(c *gin.Context, info *relaycommon.RelayInfo, req *http.Request, resp *http.Response) {
	if c == nil || resp == nil {
		return
	}
	if id := ExtractUpstreamRequestID(c, resp.Header); id != "" {
		c.Set(common.UpstreamRequestIdKey, id)
	}
	attachSummary(c, info, req, resp)
	captureAttempt(c, info, req, resp)
}

// ExtractUpstreamRequestID 按头名列表取第一个非空的上游请求 ID，截断到 logs.upstream_request_id 的列宽。
// 渠道 trace_override 配置了头名时整体替换全局列表。
func ExtractUpstreamRequestID(c *gin.Context, header http.Header) string {
	names := trace_setting.UpstreamRequestIDHeaders()
	if c != nil {
		if value, ok := c.Get(string(constant.ContextKeyChannelTraceOverride)); ok {
			if override, _ := value.(*trace_setting.TraceOverride); override != nil && len(override.UpstreamRequestIDHeaders) > 0 {
				names = override.UpstreamRequestIDHeaders
			}
		}
	}
	for _, name := range names {
		if id := strings.TrimSpace(header.Get(name)); id != "" {
			return truncateUTF8(id, trace_setting.MaxUpstreamRequestIDLength)
		}
	}
	return ""
}

// snapshotTraceHeaders 复制一组头写日志用：头名小写、多值用 ", " 拼接；黑名单头只记名（值 ***），
// 其余截断并擦掉渠道密钥原文（header_override 可能用自定义头名带密钥）。按头名排序，最多 traceHeadersPerGroupMax 个。
func snapshotTraceHeaders(header http.Header, secrets []string) map[string]string {
	names := make([]string, 0, len(header))
	for name, values := range header {
		if len(values) > 0 {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return nil
	}
	slices.Sort(names)
	if len(names) > traceHeadersPerGroupMax {
		names = names[:traceHeadersPerGroupMax]
	}
	out := make(map[string]string, len(names))
	for _, name := range names {
		value := traceHeaderValue(name, strings.Join(header[name], ", "))
		if len(secrets) > 0 && value != traceMaskedValue {
			value = scrubSecrets(value, secrets)
		}
		out[strings.ToLower(name)] = value
	}
	return out
}

// traceHeaderValue 黑名单头（内置凭据规则 + 管理员追加）只记 ***，其余截断
func traceHeaderValue(name, value string) string {
	if trace_setting.IsDeniedHeader(name) {
		return traceMaskedValue
	}
	return truncateUTF8(value, traceHeaderValueMax)
}

// fitTraceHeaders 去掉空组并保证序列化后不超过 limit：先把每个头值压短，仍超出时依次丢掉
// 上游请求头（多半能由渠道配置复原）、下游请求头（找客户时有用），最后保留上游响应头（限流头与上游 ID，找供应商时最有用）。
func fitTraceHeaders(groups map[string]map[string]string, limit int) map[string]map[string]string {
	out := make(map[string]map[string]string, len(groups))
	for key, group := range groups {
		if len(group) > 0 {
			out[key] = group
		}
	}
	if len(out) == 0 || traceHeadersSize(out) <= limit {
		return out
	}
	for _, group := range out {
		for name, value := range group {
			if len(value) > traceHeaderTrimmedValueMax {
				group[name] = truncateUTF8(value, traceHeaderTrimmedValueMax) + "…"
			}
		}
	}
	for _, key := range []string{"up_req", "down_req"} {
		if traceHeadersSize(out) <= limit {
			break
		}
		delete(out, key)
	}
	return out
}

func traceHeadersSize(groups map[string]map[string]string) int {
	encoded, _ := common.Marshal(groups)
	return len(encoded)
}

// truncateUTF8 按字节截断且不切断多字节字符
func truncateUTF8(value string, limit int) string {
	if len(value) <= limit {
		return value
	}
	return strings.ToValidUTF8(value[:limit], "")
}
