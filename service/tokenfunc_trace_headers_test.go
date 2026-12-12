package service

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/setting/trace_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newTraceTestContext(t *testing.T, override *trace_setting.TraceOverride) *gin.Context {
	t.Helper()
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
	if override != nil {
		common.SetContextKey(c, constant.ContextKeyChannelTraceOverride, override)
	}
	return c
}

// 全局 trace 设置恢复为出厂值，避免用例之间互相影响
func resetTraceSetting(t *testing.T) *trace_setting.TraceSetting {
	t.Helper()
	setting := trace_setting.SettingForTest()
	original := *setting
	t.Cleanup(func() { *setting = original })
	setting.UpstreamRequestIDHeaders = strings.Join(trace_setting.DefaultUpstreamRequestIDHeaders, "\n")
	setting.RecordHeaders = true
	setting.HeaderDenylist = ""
	setting.SummaryMode = trace_setting.SummaryModeErrors
	return setting
}

func TestExtractUpstreamRequestID(t *testing.T) {
	cases := []struct {
		name     string
		override *trace_setting.TraceOverride
		headers  map[string]string
		want     string
	}{
		{
			name:    "new-api relay id wins over nginx request id",
			headers: map[string]string{"X-Request-Id": "nginx-1", "X-Oneapi-Request-Id": "vendor-1"},
			want:    "vendor-1",
		},
		{
			name:    "falls back to later default header",
			headers: map[string]string{"X-Request-Id": "nginx-1"},
			want:    "nginx-1",
		},
		{
			name:    "own gateway header is not an upstream id by default",
			headers: map[string]string{common.RequestIdKey: "pool-echo"},
			want:    "",
		},
		{
			name:     "channel override replaces global list",
			override: &trace_setting.TraceOverride{UpstreamRequestIDHeaders: []string{"Cf-Ray"}},
			headers:  map[string]string{"X-Oneapi-Request-Id": "vendor-1", "Cf-Ray": "ray-1"},
			want:     "ray-1",
		},
		{
			name:    "truncated to log column width",
			headers: map[string]string{"X-Oneapi-Request-Id": strings.Repeat("a", 200)},
			want:    strings.Repeat("a", trace_setting.MaxUpstreamRequestIDLength),
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resetTraceSetting(t)
			c := newTraceTestContext(t, tc.override)
			header := http.Header{}
			for k, v := range tc.headers {
				header.Set(k, v)
			}
			assert.Equal(t, tc.want, ExtractUpstreamRequestID(c, header))
		})
	}
}

// 新一次上游调用开始时清掉上一次的上游请求 ID：本次连接失败时错误日志不能沿用旧值
func TestBeginUpstreamAttemptResetsUpstreamID(t *testing.T) {
	resetTraceSetting(t)
	c := newTraceTestContext(t, nil)
	c.Set(common.UpstreamRequestIdKey, "vendor-1")
	BeginUpstreamAttempt(c)
	assert.Empty(t, c.GetString(common.UpstreamRequestIdKey))
	assert.Equal(t, 1, c.GetInt(ginKeyUpstreamAttempt))
}

// 头快照：内置凭据规则与追加黑名单只记头名（值 ***），渠道密钥出现在其他头值里也被擦掉
func TestSnapshotTraceHeadersMasksDeniedAndChannelSecret(t *testing.T) {
	setting := resetTraceSetting(t)
	setting.HeaderDenylist = "X-Internal-*\nX-Customer-Phone"
	header := http.Header{}
	header.Set("User-Agent", "claude-cli/2.1.0")
	header.Set("X-Api-Key", "sk-client-secret")
	header.Set("Authorization", "Bearer sk-channel-secret-1234567890")
	header.Set("X-Custom-Secret", "vendor-secret-value")
	header.Set("X-Internal-Route", "pool-a")
	header.Set("X-Customer-Phone", "13800000000")
	header.Set("X-Forward-Note", "via sk-channel-secret-1234567890")
	header.Set("X-Ratelimit-Remaining-Tokens", "99")
	header.Add("Accept", "text/event-stream")
	header.Add("Accept", "application/json")

	got := snapshotTraceHeaders(header, appendChannelSecrets(nil, "sk-channel-secret-1234567890"))
	assert.Equal(t, map[string]string{
		"user-agent":       "claude-cli/2.1.0",
		"x-api-key":        "***",
		"authorization":    "***",
		"x-custom-secret":  "***",
		"x-internal-route": "***",
		"x-customer-phone": "***",
		"x-forward-note":   "via ***",
		// 限流头含 token 字样但不是凭据，保留值
		"x-ratelimit-remaining-tokens": "99",
		"accept":                       "text/event-stream, application/json",
	}, got)
	assert.Nil(t, snapshotTraceHeaders(http.Header{}, nil))
}

// 头快照上限：单值截断、每组限个数；三组总量超限时压短头值，仍超限再依次丢上游响应头、下游请求头
func TestFitTraceHeadersBounds(t *testing.T) {
	resetTraceSetting(t)
	header := http.Header{}
	for i := range traceHeadersPerGroupMax + 10 {
		header.Set("X-H-"+strings.Repeat("a", 3)+string(rune('a'+i%26))+strings.Repeat("b", i), strings.Repeat("v", 2000))
	}
	group := snapshotTraceHeaders(header, nil)
	require.Len(t, group, traceHeadersPerGroupMax)
	for _, value := range group {
		assert.LessOrEqual(t, len(value), traceHeaderValueMax)
	}

	fitted := fitTraceHeaders(map[string]map[string]string{
		"down_req": cloneStringMap(group), "up_req": cloneStringMap(group), "up_resp": cloneStringMap(group), "empty": {},
	}, traceHeadersMax)
	assert.LessOrEqual(t, traceHeadersSize(fitted), traceHeadersMax)
	assert.Contains(t, fitted, "up_resp", "upstream response headers (rate limits, vendor ids) are kept last")
	assert.NotContains(t, fitted, "empty")
	assert.NotContains(t, fitted, "up_req", "upstream request headers are dropped first")

	// 不带摘要时上限更宽，同样的输入能多保留一组（每组 30 个头、值压短后约 3.5KB）
	half := http.Header{}
	for i := range 30 {
		half.Set(fmt.Sprintf("X-Half-%02d-%s", i, strings.Repeat("n", 30)), strings.Repeat("v", 2000))
	}
	halfGroup := snapshotTraceHeaders(half, nil)
	three := func() map[string]map[string]string {
		return map[string]map[string]string{
			"down_req": cloneStringMap(halfGroup), "up_req": cloneStringMap(halfGroup), "up_resp": cloneStringMap(halfGroup),
		}
	}
	narrow := fitTraceHeaders(three(), traceHeadersMax)
	wider := fitTraceHeaders(three(), traceHeadersMaxWithoutSummary)
	assert.LessOrEqual(t, traceHeadersSize(narrow), traceHeadersMax)
	assert.LessOrEqual(t, traceHeadersSize(wider), traceHeadersMaxWithoutSummary)
	assert.Greater(t, len(wider), len(narrow))

	small := fitTraceHeaders(map[string]map[string]string{"down_req": {"user-agent": "ua"}, "up_resp": nil}, traceHeadersMax)
	assert.Equal(t, map[string]map[string]string{"down_req": {"user-agent": "ua"}}, small)
}

// 整行兜底：组合超线时依次丢上游请求头、下游请求头、压缩摘要、丢上游响应头，并标记 line_trimmed
func TestFitUpstreamRequestLine(t *testing.T) {
	big := map[string]string{"x-long": strings.Repeat("v", 5000)}
	fields := map[string]any{
		"request_id":   "rid",
		"upstream_url": "https://vendor.example/" + strings.Repeat("p", 3000),
		"summary":      fitSummary(map[string]any{"resp": map[string]any{"status": 200}}),
		"headers": map[string]map[string]string{
			"down_req": cloneStringMap(big), "up_req": cloneStringMap(big), "up_resp": cloneStringMap(big),
		},
	}
	fitUpstreamRequestLine(fields)
	encoded, err := common.Marshal(fields)
	require.NoError(t, err)
	assert.LessOrEqual(t, len(encoded), upstreamRequestLineMax)
	assert.Equal(t, true, fields["line_trimmed"])
	headers := fields["headers"].(map[string]map[string]string)
	assert.NotContains(t, headers, "up_req")
	assert.Contains(t, headers, "up_resp")
	// summary 是嵌套对象，不是转义后的字符串
	assert.Contains(t, string(encoded), `"summary":{"resp":{"status":200}}`)

	// 只有上下游请求头、没有上游响应头（连接失败）时，删完不留空的 headers:{}
	noResp := map[string]any{
		"request_id":   "rid",
		"upstream_url": "https://vendor.example/" + strings.Repeat("p", 10000),
		"headers": map[string]map[string]string{
			"down_req": cloneStringMap(big), "up_req": cloneStringMap(big),
		},
	}
	fitUpstreamRequestLine(noResp)
	assert.NotContains(t, noResp, "headers")
	assert.Equal(t, true, noResp["line_trimmed"])

	untouched := map[string]any{"request_id": "rid"}
	fitUpstreamRequestLine(untouched)
	assert.NotContains(t, untouched, "line_trimmed")
}

func cloneStringMap(in map[string]string) map[string]string {
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func TestTraceSettingValidation(t *testing.T) {
	valid := map[string]string{
		trace_setting.OptionKeyUpstreamRequestIDHeaders: "X-Oneapi-Request-Id\nX-Request-Id",
		trace_setting.OptionKeyRecordHeaders:            "true",
		trace_setting.OptionKeyHeaderDenylist:           "X-Internal-*, X-Customer-Phone",
		trace_setting.OptionKeySummaryMode:              "errors",
	}
	require.NoError(t, trace_setting.ValidateOptions(valid))

	cases := map[string]map[string]string{
		"wildcard not allowed in id headers": {trace_setting.OptionKeyUpstreamRequestIDHeaders: "X-*"},
		"invalid denylist characters":        {trace_setting.OptionKeyHeaderDenylist: "User Agent"},
		"bare wildcard":                      {trace_setting.OptionKeyHeaderDenylist: "*"},
		"invalid boolean":                    {trace_setting.OptionKeyRecordHeaders: "yes"},
		"invalid summary mode":               {trace_setting.OptionKeySummaryMode: "sometimes"},
	}
	for name, patch := range cases {
		t.Run(name, func(t *testing.T) {
			raw := map[string]string{}
			for k, v := range valid {
				raw[k] = v
			}
			for k, v := range patch {
				raw[k] = v
			}
			assert.Error(t, trace_setting.ValidateOptions(raw))
		})
	}

	override, err := trace_setting.ParseTraceOverride(`{"upstream_request_id_headers":[" Cf-Ray "]}`)
	require.NoError(t, err)
	assert.Equal(t, []string{"Cf-Ray"}, override.UpstreamRequestIDHeaders)
	override, err = trace_setting.ParseTraceOverride("{}")
	require.NoError(t, err)
	assert.Nil(t, override)
	_, err = trace_setting.ParseTraceOverride(`{"upstream_request_id_headers":["bad header"]}`)
	assert.Error(t, err)
	_, err = trace_setting.ParseTraceOverride(`{"summary_mode":"sometimes"}`)
	assert.Error(t, err)

	// 内置凭据判断：精确名单 + 关键词，限流头（含 token 字样）豁免；内置规则不受追加黑名单影响
	for name, want := range map[string]bool{
		"Authorization":                        true,
		"Ocp-Apim-Subscription-Key":            true,
		"X-Auth-Token":                         true,
		"X-Ratelimit-Remaining-Tokens":         false,
		"Anthropic-Ratelimit-Tokens-Remaining": false,
		// 请求 ID 头：网关自己的头名里有 token 字样，不能被打码
		common.RequestIdKey:      false,
		"X-Token-Trace-Id":       false,
		"X-Token-Request-Secret": true,
		"User-Agent":             false,
	} {
		assert.Equal(t, want, trace_setting.IsCredentialHeader(name), name)
	}
}
