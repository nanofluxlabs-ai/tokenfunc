package middleware

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/response_body_setting"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func withResponseBodySetting(t *testing.T, mutate func(*response_body_setting.ResponseBodySetting)) {
	t.Helper()
	current := response_body_setting.SettingForTest()
	saved := *current
	*current = response_body_setting.ResponseBodySetting{
		FilterEnabled:    true,
		StripFields:      response_body_setting.DefaultStripFieldsText(),
		RestoreModelName: true,
	}
	if mutate != nil {
		mutate(current)
	}
	t.Cleanup(func() { *current = saved })
}

func serveFiltered(t *testing.T, handler gin.HandlerFunc) *httptest.ResponseRecorder {
	t.Helper()
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.POST("/v1/test", func(c *gin.Context) {
		c.Set("original_model", "deepseek-flash")
		common.SetContextKey(c, common.RequestIdKey, "req123")
		c.Next()
	}, ResponseBodyFilter(), handler)
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/v1/test", nil))
	return recorder
}

func TestResponseBodyFilterJSON(t *testing.T) {
	upstream := `{"id":"chatcmpl-up","object":"chat.completion","model":"deepseek-v4.1-flash-1017","routing":{"replica":"r7"},` +
		`"choices":[{"message":{"content":"hi","reasoning_content":"think"}}],` +
		`"usage":{"prompt_tokens":5,"cost":0.00046,"latency_checkpoint":{"ttft":1},"billing_usage":{"openai_usage":{"cost":1}},"usage_semantic":"openai"}}`

	tests := []struct {
		name     string
		mutate   func(*response_body_setting.ResponseBodySetting)
		expected string
	}{
		{
			name:     "default strips internal and vendor fields and restores model",
			expected: `{"id":"chatcmpl-up","object":"chat.completion","model":"deepseek-flash","choices":[{"message":{"content":"hi","reasoning_content":"think"}}],"usage":{"prompt_tokens":5}}`,
		},
		{
			name: "replace id when enabled",
			mutate: func(s *response_body_setting.ResponseBodySetting) {
				s.ReplaceResponseID = true
				s.StripFields = "routing\n**.usage"
				s.RestoreModelName = false
			},
			expected: `{"id":"chatcmpl-req123","object":"chat.completion","model":"deepseek-v4.1-flash-1017","choices":[{"message":{"content":"hi","reasoning_content":"think"}}]}`,
		},
		{
			name:     "filter disabled keeps body untouched",
			mutate:   func(s *response_body_setting.ResponseBodySetting) { s.FilterEnabled = false },
			expected: upstream,
		},
		{
			name: "wildcard array segment",
			mutate: func(s *response_body_setting.ResponseBodySetting) {
				s.StripFields = "choices.*.message.reasoning_content"
				s.RestoreModelName = false
			},
			expected: `{"id":"chatcmpl-up","object":"chat.completion","model":"deepseek-v4.1-flash-1017","routing":{"replica":"r7"},"choices":[{"message":{"content":"hi"}}],"usage":{"prompt_tokens":5,"cost":0.00046,"latency_checkpoint":{"ttft":1},"billing_usage":{"openai_usage":{"cost":1}},"usage_semantic":"openai"}}`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			withResponseBodySetting(t, tt.mutate)
			recorder := serveFiltered(t, func(c *gin.Context) {
				c.Header("Content-Type", "application/json")
				c.Header("Content-Length", strconv.Itoa(len(upstream)))
				c.Status(http.StatusOK)
				_, _ = c.Writer.Write([]byte(upstream))
				c.Writer.Flush()
			})
			require.Equal(t, http.StatusOK, recorder.Code)
			assert.JSONEq(t, tt.expected, recorder.Body.String())
			assert.Equal(t, strconv.Itoa(recorder.Body.Len()), recorder.Header().Get("Content-Length"))
		})
	}
}

func TestResponseBodyFilterSSE(t *testing.T) {
	withResponseBodySetting(t, nil)
	recorder := serveFiltered(t, func(c *gin.Context) {
		c.Header("Content-Type", "text/event-stream")
		// 一个事件拆成两次写入，验证按行缓冲
		_, _ = c.Writer.Write([]byte("event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"model\":\"up\",\"usage\":{\"input_tokens\":3"))
		_, _ = c.Writer.Write([]byte("}}}\n\n: PING\n\nevent: message_delta\ndata: {\"type\":\"message_delta\",\"usage\":{\"output_tokens\":9,\"billing_usage\":{\"source\":\"oai_chat\"}}}\n\ndata: [DONE]\n\n"))
	})
	assert.Equal(t, "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"model\":\"deepseek-flash\",\"usage\":{\"input_tokens\":3}}}\n\n"+
		": PING\n\nevent: message_delta\ndata: {\"type\":\"message_delta\",\"usage\":{\"output_tokens\":9}}\n\ndata: [DONE]\n\n", recorder.Body.String())
}

func TestResponseBodyFilterPassesThroughNonJSON(t *testing.T) {
	withResponseBodySetting(t, nil)
	recorder := serveFiltered(t, func(c *gin.Context) {
		c.Data(http.StatusOK, "audio/mpeg", []byte(`{"model":"up"}`))
	})
	assert.Equal(t, `{"model":"up"}`, recorder.Body.String())
}
