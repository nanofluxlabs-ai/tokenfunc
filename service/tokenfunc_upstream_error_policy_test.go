package service

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func enforcedUpstreamErrorSetting() *operation_setting.UpstreamErrorSetting {
	return &operation_setting.UpstreamErrorSetting{
		Mode:                     operation_setting.UpstreamErrorModeEnforce,
		BuiltinRulesEnabled:      true,
		Actions:                  operation_setting.DefaultUpstreamErrorActions(),
		StrictOverrideCategories: []operation_setting.UpstreamErrorCategory{operation_setting.UpstreamErrorProviderFault, operation_setting.UpstreamErrorRateLimit, operation_setting.UpstreamErrorUnknown},
		CooldownEnabled:          true,
		CooldownThreshold:        3,
		CooldownWindowSeconds:    60,
		CooldownMinutes:          5,
	}
}

func openAIUpstreamError(status int, errType, code, message string) *types.NewAPIError {
	var codeValue any
	if code != "" {
		codeValue = code
	}
	return types.WithOpenAIError(types.OpenAIError{Message: message, Type: errType, Code: codeValue}, status)
}

func TestClassifyUpstreamErrorBuiltinTable(t *testing.T) {
	for _, tc := range []struct {
		name     string
		err      *types.NewAPIError
		category operation_setting.UpstreamErrorCategory
		rule     string
		cooldown bool
	}{
		{name: "relay 403 insufficient balance", err: openAIUpstreamError(403, "", "", "status_code=403, insufficient balance"), category: operation_setting.UpstreamErrorProviderFault, rule: "builtin:provider-account-text", cooldown: true},
		{name: "openai 429 insufficient_quota is an account fault, not a rate limit", err: openAIUpstreamError(429, "insufficient_quota", "insufficient_quota", "You exceeded your current quota, please check your plan and billing details."), category: operation_setting.UpstreamErrorProviderFault, rule: "builtin:provider-account-code", cooldown: true},
		{name: "anthropic 400 credit balance too low", err: types.WithClaudeError(types.ClaudeError{Type: "invalid_request_error", Message: "Your credit balance is too low to access the Anthropic API."}, 400), category: operation_setting.UpstreamErrorProviderFault, rule: "builtin:provider-account-text", cooldown: true},
		{name: "plain 429", err: openAIUpstreamError(429, "rate_limit_error", "", "Rate limit reached"), category: operation_setting.UpstreamErrorRateLimit, rule: "builtin:rate-limit-code", cooldown: true},
		{name: "anthropic 529 overloaded via SSE error", err: types.WithClaudeError(types.ClaudeError{Type: "overloaded_error", Message: "Overloaded"}, 500), category: operation_setting.UpstreamErrorRateLimit, rule: "builtin:rate-limit-code", cooldown: true},
		{name: "model does not exist skips cooldown", err: openAIUpstreamError(400, "invalid_request_error", "", "The model `claude-opus-9` does not exist"), category: operation_setting.UpstreamErrorProviderFault, rule: "builtin:model-not-found-text", cooldown: false},
		{name: "model_not_found code skips cooldown", err: openAIUpstreamError(404, "invalid_request_error", "model_not_found", "The model gpt-9 does not exist or you do not have access to it."), category: operation_setting.UpstreamErrorProviderFault, rule: "builtin:model-not-found-code", cooldown: false},
		{name: "plain parameter error passes through", err: openAIUpstreamError(400, "invalid_request_error", "", "Invalid value for 'temperature'"), category: operation_setting.UpstreamErrorClientError, rule: "builtin:client-4xx-status", cooldown: true},
		{name: "context length exceeded", err: openAIUpstreamError(400, "invalid_request_error", "context_length_exceeded", "This model's maximum context length is 128000 tokens"), category: operation_setting.UpstreamErrorClientError, rule: "builtin:request-too-large", cooldown: true},
		{name: "413 request too large", err: openAIUpstreamError(413, "", "", "request entity too large"), category: operation_setting.UpstreamErrorClientError, rule: "builtin:request-too-large-status", cooldown: true},
		{name: "403 content policy beats 403 auth", err: openAIUpstreamError(403, "", "", "Your request was blocked by our content policy"), category: operation_setting.UpstreamErrorContentPolicy, rule: "builtin:content-policy-text", cooldown: true},
		{name: "azure content filter code", err: openAIUpstreamError(400, "", "content_filter", "The response was filtered due to the prompt triggering Azure OpenAI's content management policy."), category: operation_setting.UpstreamErrorContentPolicy, rule: "builtin:content-policy-code", cooldown: true},
		{name: "401 invalid key", err: openAIUpstreamError(401, "invalid_request_error", "invalid_api_key", "Incorrect API key provided"), category: operation_setting.UpstreamErrorProviderFault, rule: "builtin:provider-account-code", cooldown: true},
		{name: "bare 403", err: openAIUpstreamError(403, "", "", "forbidden"), category: operation_setting.UpstreamErrorProviderFault, rule: "builtin:provider-auth-status", cooldown: true},
		{name: "502 bad gateway", err: types.NewOpenAIError(errors.New("bad response status code 502"), types.ErrorCodeBadResponseStatusCode, 502), category: operation_setting.UpstreamErrorProviderFault, rule: "builtin:server-error-status", cooldown: true},
		{name: "transport failure", err: types.NewError(errors.New("dial tcp: connection refused"), types.ErrorCodeDoRequestFailed, types.ErrOptionWithStatusCode(500)), category: operation_setting.UpstreamErrorProviderFault, rule: "builtin:transport", cooldown: true},
		{name: "unknown status falls back", err: openAIUpstreamError(418, "", "", "I'm a teapot"), category: operation_setting.UpstreamErrorUnknown, rule: "fallback:unknown", cooldown: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			verdict, ok := classifyUpstreamError(enforcedUpstreamErrorSetting(), nil, 22, 14, false, tc.err)
			require.True(t, ok)
			assert.Equal(t, tc.category, verdict.Category)
			assert.Equal(t, tc.rule, verdict.Rule)
			assert.Equal(t, tc.cooldown, verdict.Cooldown)
			assert.True(t, verdict.Enforce)
			assert.Equal(t, operation_setting.DefaultUpstreamErrorActions()[tc.category], verdict.Action)
		})
	}
}

func TestClassifyUpstreamErrorSkipsNonUpstreamAndClientGone(t *testing.T) {
	setting := enforcedUpstreamErrorSetting()
	upstream := openAIUpstreamError(403, "", "", "insufficient balance")

	_, ok := classifyUpstreamError(setting, nil, 1, 1, false, types.NewErrorWithStatusCode(errors.New("用户额度不足"), types.ErrorCodeInsufficientUserQuota, 403))
	assert.False(t, ok, "the gateway's own quota error is local")
	_, ok = classifyUpstreamError(setting, nil, 1, 1, false, types.NewError(errors.New("no key"), types.ErrorCodeChannelNoAvailableKey))
	assert.False(t, ok, "channel errors keep the upstream retry branch")
	_, ok = classifyUpstreamError(setting, nil, 1, 1, true, upstream)
	assert.False(t, ok, "a request the client already abandoned is not a provider fault")
	off := enforcedUpstreamErrorSetting()
	off.Mode = operation_setting.UpstreamErrorModeOff
	_, ok = classifyUpstreamError(off, nil, 1, 1, false, upstream)
	assert.False(t, ok)

	observe := enforcedUpstreamErrorSetting()
	observe.Mode = operation_setting.UpstreamErrorModeObserve
	verdict, ok := classifyUpstreamError(observe, nil, 1, 1, false, upstream)
	require.True(t, ok)
	assert.False(t, verdict.Enforce, "observe only labels")
	assert.Equal(t, operation_setting.UpstreamErrorProviderFault, verdict.Category)
}

func TestClassifyUpstreamErrorChannelOverridePrecedence(t *testing.T) {
	setting := enforcedUpstreamErrorSetting()
	setting.Rules = []operation_setting.UpstreamErrorRule{{Name: "global 403 is auth", Category: operation_setting.UpstreamErrorProviderFault, StatusCodes: []string{"403"}}}
	override := &operation_setting.UpstreamErrorOverride{
		Rules: []operation_setting.UpstreamErrorRule{{Name: "relay throttled", Category: operation_setting.UpstreamErrorRateLimit, StatusCodes: []string{"403"}, Keywords: []string{"Too Many Requests"}}},
		Actions: map[operation_setting.UpstreamErrorCategory]operation_setting.UpstreamErrorAction{
			operation_setting.UpstreamErrorRateLimit: {Retry: true, Response: operation_setting.UpstreamErrorResponseFallback, FallbackStatus: 503},
		},
	}
	throttled := openAIUpstreamError(403, "", "", "status_code=403, too many requests")
	verdict, ok := classifyUpstreamError(setting, override, 22, 14, false, throttled)
	require.True(t, ok)
	assert.Equal(t, operation_setting.UpstreamErrorRateLimit, verdict.Category)
	assert.Equal(t, "channel:relay throttled", verdict.Rule)
	assert.Equal(t, 503, verdict.Action.FallbackStatus, "the channel action overrides the global one")

	other := openAIUpstreamError(403, "", "", "forbidden")
	verdict, ok = classifyUpstreamError(setting, override, 22, 14, false, other)
	require.True(t, ok)
	assert.Equal(t, "global:global 403 is auth", verdict.Rule, "custom global rules run before the builtin table")
	assert.Equal(t, operation_setting.DefaultUpstreamErrorActions()[operation_setting.UpstreamErrorProviderFault], verdict.Action, "categories without a channel action keep the global action")

	setting.BuiltinRulesEnabled = false
	verdict, ok = classifyUpstreamError(setting, nil, 22, 14, false, openAIUpstreamError(500, "", "", "boom"))
	require.True(t, ok)
	assert.Equal(t, operation_setting.UpstreamErrorUnknown, verdict.Category, "with the builtin table off only custom rules match")

	typed := enforcedUpstreamErrorSetting()
	typed.Rules = []operation_setting.UpstreamErrorRule{{Name: "only type 1", Category: operation_setting.UpstreamErrorClientError, StatusCodes: []string{"500"}, ChannelTypes: []int{1}}}
	verdict, _ = classifyUpstreamError(typed, nil, 22, 14, false, openAIUpstreamError(500, "", "", "boom"))
	assert.Equal(t, "builtin:server-error-status", verdict.Rule, "channel_types limits a global rule to matching channel types")
	verdict, _ = classifyUpstreamError(typed, nil, 22, 1, false, openAIUpstreamError(500, "", "", "boom"))
	assert.Equal(t, "global:only type 1", verdict.Rule)
}

func TestClassifyUpstreamErrorStoresVerdictInContext(t *testing.T) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
	_, ok := UpstreamErrorVerdictOf(c)
	assert.False(t, ok)
	assert.Empty(t, upstreamErrorCategoryOf(c))

	c.Set(upstreamErrorVerdictContextKey, UpstreamErrorVerdict{Category: operation_setting.UpstreamErrorRateLimit})
	assert.Equal(t, string(operation_setting.UpstreamErrorRateLimit), upstreamErrorCategoryOf(c))

	c.Set(upstreamErrorVerdictContextKey, nil)
	_, ok = UpstreamErrorVerdictOf(c)
	assert.False(t, ok, "a later attempt without a verdict clears the previous one")
}

func TestStrictSessionBreakoutClearsBindingAndRebindsOnSuccess(t *testing.T) {
	setting := operation_setting.GetChannelAffinitySetting()
	previousSwitch := setting.SwitchOnSuccess
	setting.SwitchOnSuccess = false
	t.Cleanup(func() { setting.SwitchOnSuccess = previousSwitch })

	cacheKey := channelAffinityCacheNamespace + ":strict-breakout-test"
	cache := getChannelAffinityCache()
	require.NoError(t, cache.SetWithTTL(cacheKey, 1, time.Minute))
	t.Cleanup(func() { _, err := cache.DeleteMany([]string{cacheKey}); assert.NoError(t, err) })

	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
	setChannelAffinityContext(c, channelAffinityMeta{CacheKey: cacheKey, TTLSeconds: 60, RuleName: "claude cli trace", SkipRetry: true})
	RequestPolicy(c).SessionMode = "strict"
	c.Set(upstreamErrorVerdictContextKey, UpstreamErrorVerdict{Category: operation_setting.UpstreamErrorProviderFault, Action: operation_setting.UpstreamErrorAction{Retry: true}, StrictOverride: true, Enforce: true})
	require.True(t, ShouldSkipRetryAfterChannelAffinityFailure(c))

	decision := DecideRelayRetry(c, openAIUpstreamError(403, "", "", "insufficient balance"), 1)
	assert.Equal(t, PolicyDecision{Action: "retry", Reason: "upstream_provider_fault", Source: "upstream_error_policy"}, decision)
	assert.False(t, ShouldSkipRetryAfterChannelAffinityFailure(c), "the breakout lifts the strict hold for this request")
	_, found, err := cache.Get(cacheKey)
	require.NoError(t, err)
	assert.False(t, found, "the binding to the failed channel is dropped")

	// 换到渠道 9 成功：即使全局 switch_on_success=false，绑定也迁到新渠道而不是写回失败的渠道 1
	c.Set("channel_id", 9)
	RecordChannelAffinity(c, 1)
	cached, found, err := cache.Get(cacheKey)
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, 9, cached)
}
