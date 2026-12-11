package service

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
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
	setting.RequestHeaderAllowlist = strings.Join(trace_setting.DefaultRequestHeaderAllowlist, "\n")
	setting.UpstreamResponseHeaderAllowlist = ""
	setting.RecordUpstreamHeaderNames = true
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

func TestTraceAdminInfoRecordsHeaderMetadata(t *testing.T) {
	setting := resetTraceSetting(t)
	setting.UpstreamResponseHeaderAllowlist = "X-Ratelimit-*\nSet-Cookie"
	c := newTraceTestContext(t, nil)
	c.Request.Header.Set("User-Agent", "claude-cli/2.1.0")
	c.Request.Header.Set("Anthropic-Beta", "claude-code-20250219")
	c.Request.Header.Set("X-Stainless-Os", "MacOS")
	c.Request.Header.Set("X-Api-Key", "sk-secret")
	c.Request.Header.Set("X-Custom-Secret", "vendor-secret-value")
	c.Request.Header.Set("X-Custom-Note", "not-allowlisted")

	// 第一次尝试拿到上游 ID 后，第二次尝试连接失败：不能沿用上一次的值
	upstream := http.Header{}
	upstream.Set("X-Oneapi-Request-Id", "vendor-1")
	captureUpstreamHeaders(c, upstream)
	require.Equal(t, "vendor-1", c.GetString(common.UpstreamRequestIdKey))
	BeginUpstreamAttempt(c)
	assert.Empty(t, c.GetString(common.UpstreamRequestIdKey))

	upstream = http.Header{}
	upstream.Set("Content-Type", "text/event-stream")
	upstream.Set("X-Oneapi-Request-Id", "vendor-2")
	upstream.Set("X-Ratelimit-Remaining", "99")
	upstream.Set("Set-Cookie", "session=abc")
	captureUpstreamHeaders(c, upstream)

	other := model.NewLogOther()
	AppendTraceAdminInfo(c, other)
	adminInfo, ok := other.Snapshot()["admin_info"].(map[string]any)
	require.True(t, ok)
	trace, ok := adminInfo["trace"].(map[string]any)
	require.True(t, ok)

	assert.Equal(t, map[string]string{
		"user-agent":     "claude-cli/2.1.0",
		"anthropic-beta": "claude-code-20250219",
		"x-stainless-os": "MacOS",
		"x-api-key":      "present",
		// 头名含 secret / token / key 等关键词即按凭据处理，只记存在；不在白名单的普通头不记
		"x-custom-secret": "present",
	}, trace["req_headers"])
	assert.Equal(t, []string{"content-type", "set-cookie", "x-oneapi-request-id", "x-ratelimit-remaining"}, trace["up_header_names"])
	assert.Equal(t, map[string]string{"x-ratelimit-remaining": "99", "set-cookie": "present"}, trace["up_headers"])
	assert.Equal(t, "vendor-2", c.GetString(common.UpstreamRequestIdKey))
}

func TestTraceSettingValidation(t *testing.T) {
	valid := map[string]string{
		trace_setting.OptionKeyUpstreamRequestIDHeaders:        "X-Oneapi-Request-Id\nX-Request-Id",
		trace_setting.OptionKeyRequestHeaderAllowlist:          "User-Agent, X-Stainless-*",
		trace_setting.OptionKeyUpstreamResponseHeaderAllowlist: "",
		trace_setting.OptionKeyRecordUpstreamHeaderNames:       "true",
		trace_setting.OptionKeySkeletonMode:                    "errors",
	}
	require.NoError(t, trace_setting.ValidateOptions(valid))

	cases := map[string]map[string]string{
		"wildcard not allowed in id headers": {trace_setting.OptionKeyUpstreamRequestIDHeaders: "X-*"},
		"invalid header characters":          {trace_setting.OptionKeyRequestHeaderAllowlist: "User Agent"},
		"bare wildcard":                      {trace_setting.OptionKeyUpstreamResponseHeaderAllowlist: "*"},
		"invalid boolean":                    {trace_setting.OptionKeyRecordUpstreamHeaderNames: "yes"},
		"invalid skeleton mode":              {trace_setting.OptionKeySkeletonMode: "sometimes"},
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
	_, err = trace_setting.ParseTraceOverride(`{"skeleton_mode":"sometimes"}`)
	assert.Error(t, err)

	// 凭据判断：精确名单 + 关键词，限流头（含 token 字样）豁免
	for name, want := range map[string]bool{
		"Authorization":                        true,
		"Ocp-Apim-Subscription-Key":            true,
		"X-Auth-Token":                         true,
		"X-Ratelimit-Remaining-Tokens":         false,
		"Anthropic-Ratelimit-Tokens-Remaining": false,
		"User-Agent":                           false,
	} {
		assert.Equal(t, want, trace_setting.IsCredentialHeader(name), name)
	}
}
