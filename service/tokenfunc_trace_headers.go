package service

import (
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/setting/trace_setting"

	"github.com/gin-gonic/gin"
)

// 调用追踪 L1（TokenFunc 二开）：上游请求 ID 提取与头部元信息，写入日志 other.admin_info.trace（仅管理员可见）。

const (
	ginKeyUpstreamTrace        = "tokenfunc_upstream_trace"
	ginKeyUpstreamAttemptStart = "tokenfunc_upstream_attempt_start"
)

const (
	// traceHeaderValueMax 单个头值记录上限，超出截断
	traceHeaderValueMax = 200
	// traceHeaderNamesMax 上游响应头名最多记录个数
	traceHeaderNamesMax = 40
	// traceAdminInfoMax admin_info.trace 序列化后上限，超出依次丢弃上游头名、上游头值
	traceAdminInfoMax = 1024
	// traceCredentialPresent 凭据类头只记「存在」
	traceCredentialPresent = "present"
)

// upstreamTrace 当前尝试从上游响应头里收集到的元信息
type upstreamTrace struct {
	headerNames []string
	headers     map[string]string
}

// BeginUpstreamAttempt 每次发往上游前调用：尝试序号 +1、记录开始时间，并清掉上一次尝试遗留的
// 上游请求 ID 与响应头信息，避免本次尝试没拿到响应（连接失败）时错误日志沿用上一次的值。
func BeginUpstreamAttempt(c *gin.Context) {
	if c == nil {
		return
	}
	c.Set(ginKeyUpstreamAttempt, c.GetInt(ginKeyUpstreamAttempt)+1)
	c.Set(ginKeyUpstreamAttemptStart, time.Now())
	c.Set(common.UpstreamRequestIdKey, "")
	c.Set(ginKeyUpstreamTrace, nil)
}

// CaptureUpstreamResponseTrace 收到上游响应时调用：按头名列表提取上游请求 ID（渠道覆盖优先于全局），
// 按配置记录上游响应头名与白名单内的头值，并按骨架档位挂上统计响应形态的 tee。
func CaptureUpstreamResponseTrace(c *gin.Context, info *relaycommon.RelayInfo, req *http.Request, resp *http.Response) {
	if c == nil || resp == nil {
		return
	}
	captureUpstreamHeaders(c, resp.Header)
	attachSkeleton(c, info, req, resp)
	captureAttempt(c, info, req, resp)
}

func captureUpstreamHeaders(c *gin.Context, header http.Header) {
	if header == nil {
		return
	}
	if id := ExtractUpstreamRequestID(c, header); id != "" {
		c.Set(common.UpstreamRequestIdKey, id)
	}
	setting := trace_setting.Current()
	matcher := trace_setting.UpstreamResponseHeaderMatcher()
	if !setting.RecordUpstreamHeaderNames && matcher.Empty() {
		return
	}
	trace := &upstreamTrace{}
	for name, values := range header {
		lower := strings.ToLower(name)
		if setting.RecordUpstreamHeaderNames {
			trace.headerNames = append(trace.headerNames, lower)
		}
		if len(values) == 0 || !matcher.Match(name) {
			continue
		}
		if trace.headers == nil {
			trace.headers = make(map[string]string)
		}
		trace.headers[lower] = traceHeaderValue(name, values[0])
	}
	slices.Sort(trace.headerNames)
	if len(trace.headerNames) > traceHeaderNamesMax {
		trace.headerNames = trace.headerNames[:traceHeaderNamesMax]
	}
	c.Set(ginKeyUpstreamTrace, trace)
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

// AppendTraceAdminInfo 把下游请求头（白名单 + 凭据存在性）与当前尝试的上游响应头信息写进 admin_info.trace。
func AppendTraceAdminInfo(c *gin.Context, other *model.LogOther) {
	if c == nil || other == nil {
		return
	}
	trace := map[string]any{}
	if c.Request != nil {
		matcher := trace_setting.RequestHeaderMatcher()
		requestHeaders := map[string]string{}
		for name, values := range c.Request.Header {
			if len(values) == 0 {
				continue
			}
			lower := strings.ToLower(name)
			switch {
			case trace_setting.IsCredentialHeader(name):
				requestHeaders[lower] = traceCredentialPresent
			case matcher.Match(name):
				requestHeaders[lower] = truncateUTF8(values[0], traceHeaderValueMax)
			}
		}
		if len(requestHeaders) > 0 {
			trace["req_headers"] = requestHeaders
		}
	}
	if value, ok := c.Get(ginKeyUpstreamTrace); ok {
		if upstream, _ := value.(*upstreamTrace); upstream != nil {
			if len(upstream.headerNames) > 0 {
				trace["up_header_names"] = upstream.headerNames
			}
			if len(upstream.headers) > 0 {
				trace["up_headers"] = upstream.headers
			}
		}
	}
	// 超出上限时按排查价值从低到高丢弃：上游头名（可再观测）→ 上游头值
	for _, key := range []string{"up_header_names", "up_headers"} {
		if encoded, err := common.Marshal(trace); err == nil && len(encoded) <= traceAdminInfoMax {
			break
		}
		delete(trace, key)
	}
	if len(trace) > 0 {
		other.SetAdmin("trace", trace)
	}
}

// traceHeaderValue 凭据类头只记「存在」，其余截断
func traceHeaderValue(name, value string) string {
	if trace_setting.IsCredentialHeader(name) {
		return traceCredentialPresent
	}
	return truncateUTF8(value, traceHeaderValueMax)
}

// truncateUTF8 按字节截断且不切断多字节字符
func truncateUTF8(value string, limit int) string {
	if len(value) <= limit {
		return value
	}
	return strings.ToValidUTF8(value[:limit], "")
}
