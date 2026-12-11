package service

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/setting/response_header_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func copyUpstreamHeadersWithRules(t *testing.T, rules map[string]any, upstream http.Header) (*gin.Context, http.Header) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	c.Set(common.RequestIdKey, "gw-req-1")
	if rules != nil {
		common.SetContextKey(c, constant.ContextKeyChannelResponseHeaderOverride, rules)
	}
	CopyUpstreamResponseHeaders(c, upstream)
	return c, c.Writer.Header()
}

func TestCopyUpstreamResponseHeadersDefaultsToStandardHeadersOnly(t *testing.T) {
	upstream := http.Header{}
	upstream.Set("Content-Type", "application/json")
	upstream.Set("Cache-Control", "no-store")
	upstream.Set("Content-Length", "42")
	upstream.Set("X-Tokenwoo-Request-Id", "vendor-1")
	upstream.Set("x-envoy-upstream-service-time", "969")
	upstream.Set("X-Codex-Turn-State", "abc")
	upstream.Set(common.RequestIdKey, "upstream-gw-9")

	c, got := copyUpstreamHeadersWithRules(t, nil, upstream)

	assert.Equal(t, "application/json", got.Get("Content-Type"))
	assert.Equal(t, "no-store", got.Get("Cache-Control"))
	assert.Equal(t, "abc", got.Get("X-Codex-Turn-State"))
	assert.Empty(t, got.Values("Content-Length"))
	assert.Empty(t, got.Values("X-Tokenwoo-Request-Id"))
	assert.Empty(t, got.Values("X-Envoy-Upstream-Service-Time"))
	assert.Empty(t, got.Values(common.RequestIdKey), "upstream gateway request id must not leak back")
	// 上游请求 ID 的提取统一在 CaptureUpstreamResponseTrace，这里只负责不透出
	assert.Empty(t, c.GetString(common.UpstreamRequestIdKey))
}

func TestCopyUpstreamResponseHeadersAppliesChannelRules(t *testing.T) {
	cases := []struct {
		name     string
		rules    map[string]any
		upstream map[string]string
		want     map[string]string
		absent   []string
	}{
		{
			name:     "true allows a vendor header",
			rules:    map[string]any{"X-Tokenwoo-Request-Id": true},
			upstream: map[string]string{"X-Tokenwoo-Request-Id": "v-1", "X-Other": "o"},
			want:     map[string]string{"X-Tokenwoo-Request-Id": "v-1"},
			absent:   []string{"X-Other"},
		},
		{
			name:     "false removes a default allowed header",
			rules:    map[string]any{"cache-control": false},
			upstream: map[string]string{"Cache-Control": "no-store", "Content-Type": "text/plain"},
			want:     map[string]string{"Content-Type": "text/plain"},
			absent:   []string{"Cache-Control"},
		},
		{
			name:     "string rewrites with upstream and request id placeholders",
			rules:    map[string]any{"X-Request-Id": "{request_id}", "X-Vendor-Trace": "tf-{upstream}"},
			upstream: map[string]string{"X-Request-Id": "vendor-req", "X-Vendor-Trace": "trace-7"},
			want:     map[string]string{"X-Request-Id": "gw-req-1", "X-Vendor-Trace": "tf-trace-7"},
		},
		{
			name:     "string adds a header the upstream did not send",
			rules:    map[string]any{"X-Gateway": "tokenfunc"},
			upstream: map[string]string{"Content-Type": "application/json"},
			want:     map[string]string{"X-Gateway": "tokenfunc", "Content-Type": "application/json"},
		},
		{
			name:     "regex allows case-insensitively and exact rule wins over regex",
			rules:    map[string]any{"re:^anthropic-ratelimit-.*$": true, "anthropic-ratelimit-tokens": false},
			upstream: map[string]string{"Anthropic-Ratelimit-Requests": "10", "Anthropic-Ratelimit-Tokens": "20", "Anthropic-Beta": "x"},
			want:     map[string]string{"Anthropic-Ratelimit-Requests": "10"},
			absent:   []string{"Anthropic-Ratelimit-Tokens", "Anthropic-Beta"},
		},
		{
			name:     "wildcard allows everything except explicit denies",
			rules:    map[string]any{"*": true, "X-Secret": false},
			upstream: map[string]string{"X-Vendor": "v", "X-Secret": "s"},
			want:     map[string]string{"X-Vendor": "v"},
			absent:   []string{"X-Secret"},
		},
		{
			name:     "invalid regex is ignored and does not break defaults",
			rules:    map[string]any{"re:^(x-": true},
			upstream: map[string]string{"Content-Type": "application/json", "X-Vendor": "v"},
			want:     map[string]string{"Content-Type": "application/json"},
			absent:   []string{"X-Vendor"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			upstream := http.Header{}
			for k, v := range tc.upstream {
				upstream.Set(k, v)
			}
			_, got := copyUpstreamHeadersWithRules(t, tc.rules, upstream)
			for k, v := range tc.want {
				assert.Equal(t, v, got.Get(k), k)
			}
			for _, k := range tc.absent {
				assert.Empty(t, got.Values(k), k)
			}
		})
	}
}

func TestCopyUpstreamResponseHeadersForwardsEverythingWhenFilterDisabled(t *testing.T) {
	setting := response_header_setting.SettingForTest()
	original := setting.FilterEnabled
	setting.FilterEnabled = false
	t.Cleanup(func() { setting.FilterEnabled = original })

	upstream := http.Header{}
	upstream.Set("X-Tokenwoo-Request-Id", "tw-1")
	upstream.Set("X-Vendor-Id", "v-1")
	upstream.Set("X-Request-Id", "vendor-req")
	upstream.Set("Content-Length", "9")
	upstream.Set(common.RequestIdKey, "upstream-gw")

	_, got := copyUpstreamHeadersWithRules(t, map[string]any{
		"X-Tokenwoo-Request-Id": false,
		"X-Request-Id":          "{request_id}",
	}, upstream)

	assert.Equal(t, "v-1", got.Get("X-Vendor-Id"), "unlisted headers pass when the filter is off")
	assert.Empty(t, got.Values("X-Tokenwoo-Request-Id"), "channel remove rule still applies")
	assert.Equal(t, "gw-req-1", got.Get("X-Request-Id"), "channel rewrite rule still applies")
	assert.Empty(t, got.Values("Content-Length"))
	assert.Empty(t, got.Values(common.RequestIdKey))
}

func TestCopyUpstreamResponseHeadersKeepsAllValuesAndNilSafe(t *testing.T) {
	upstream := http.Header{}
	upstream.Add("Vary", "Accept-Encoding")
	upstream.Add("Vary", "Origin")
	_, got := copyUpstreamHeadersWithRules(t, nil, upstream)
	require.Equal(t, []string{"Accept-Encoding", "Origin"}, got.Values("Vary"))

	assert.NotPanics(t, func() {
		CopyUpstreamResponseHeaders(nil, upstream)
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		CopyUpstreamResponseHeaders(c, nil)
	})
}
