package service

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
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

func TestApplyUpstreamErrorFallback(t *testing.T) {
	original := openAIUpstreamError(403, "", "", "status_code=403, insufficient balance")
	newContext := func(verdict *UpstreamErrorVerdict) (*gin.Context, *httptest.ResponseRecorder) {
		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
		if verdict != nil {
			c.Set(upstreamErrorVerdictContextKey, *verdict)
		}
		return c, recorder
	}
	providerFault := UpstreamErrorVerdict{Category: operation_setting.UpstreamErrorProviderFault, Action: operation_setting.DefaultUpstreamErrorActions()[operation_setting.UpstreamErrorProviderFault], Enforce: true}

	t.Run("openai format gets a 503 with the gateway's own code and request id", func(t *testing.T) {
		c, recorder := newContext(&providerFault)
		result := ApplyUpstreamErrorFallback(c, types.RelayFormatOpenAI, original, "req-1")
		require.NotSame(t, original, result)
		assert.Equal(t, 503, result.StatusCode)
		body := result.ToOpenAIError()
		assert.Equal(t, "server_error", body.Type)
		assert.Equal(t, "upstream_provider_fault", body.Code)
		assert.Contains(t, body.Message, "(request id: req-1)")
		assert.NotContains(t, body.Message, "insufficient balance")
		assert.Equal(t, "2", recorder.Header().Get("Retry-After"))
		assert.True(t, types.IsSkipRetryError(result))
		assert.False(t, types.IsRecordErrorLog(result), "the original error already wrote the error log")
	})
	t.Run("claude format uses the standard api_error type", func(t *testing.T) {
		c, _ := newContext(&providerFault)
		result := ApplyUpstreamErrorFallback(c, types.RelayFormatClaude, original, "req-2")
		body := result.ToClaudeError()
		assert.Equal(t, "api_error", body.Type)
		assert.Contains(t, body.Message, "(request id: req-2)")
		assert.NotContains(t, body.Message, "insufficient balance")
	})
	t.Run("rate limit keeps 429 semantics", func(t *testing.T) {
		verdict := UpstreamErrorVerdict{Category: operation_setting.UpstreamErrorRateLimit, Action: operation_setting.DefaultUpstreamErrorActions()[operation_setting.UpstreamErrorRateLimit], Enforce: true}
		c, recorder := newContext(&verdict)
		result := ApplyUpstreamErrorFallback(c, types.RelayFormatOpenAI, openAIUpstreamError(429, "rate_limit_error", "", "Rate limit reached"), "req-3")
		assert.Equal(t, 429, result.StatusCode)
		assert.Equal(t, "rate_limit_error", result.ToOpenAIError().Type)
		assert.Equal(t, "upstream_rate_limited", result.ToOpenAIError().Code)
		assert.Equal(t, "2", recorder.Header().Get("Retry-After"))
	})
	t.Run("fallback status 0 keeps the upstream status", func(t *testing.T) {
		verdict := UpstreamErrorVerdict{Category: operation_setting.UpstreamErrorContentPolicy, Action: operation_setting.UpstreamErrorAction{Response: operation_setting.UpstreamErrorResponseFallback}, Enforce: true}
		c, recorder := newContext(&verdict)
		result := ApplyUpstreamErrorFallback(c, types.RelayFormatOpenAI, openAIUpstreamError(400, "", "content_filter", "filtered"), "req-4")
		assert.Equal(t, 400, result.StatusCode)
		assert.Equal(t, "upstream_content_policy", result.ToOpenAIError().Code)
		assert.Empty(t, recorder.Header().Get("Retry-After"), "4xx other than 429 gets no Retry-After")
	})
	t.Run("passthrough, observe, missing verdict and local errors are untouched", func(t *testing.T) {
		passthrough := providerFault
		passthrough.Action = operation_setting.UpstreamErrorAction{Response: operation_setting.UpstreamErrorResponsePassthrough}
		c, _ := newContext(&passthrough)
		assert.Same(t, original, ApplyUpstreamErrorFallback(c, types.RelayFormatOpenAI, original, "req"))

		observe := providerFault
		observe.Enforce = false
		c, _ = newContext(&observe)
		assert.Same(t, original, ApplyUpstreamErrorFallback(c, types.RelayFormatOpenAI, original, "req"))

		c, _ = newContext(nil)
		assert.Same(t, original, ApplyUpstreamErrorFallback(c, types.RelayFormatOpenAI, original, "req"))

		local := types.NewErrorWithStatusCode(errors.New("no available channel"), types.ErrorCodeGetChannelFailed, http.StatusServiceUnavailable)
		c, _ = newContext(&providerFault)
		assert.Same(t, local, ApplyUpstreamErrorFallback(c, types.RelayFormatOpenAI, local, "req"), "a final local error keeps its own message")
	})
}

func TestRecordUpstreamErrorCooldownOnlyCountsEnforcedProviderFaults(t *testing.T) {
	setupChannelHealthPostgres(t)
	channel := newHealthTestChannel(t, 22, false)
	previousEnabled, previousClient := common.RedisEnabled, common.RDB
	common.RedisEnabled, common.RDB = false, nil
	model.ResetChannelCooldownForTest()
	t.Cleanup(func() {
		common.RedisEnabled, common.RDB = previousEnabled, previousClient
		model.ResetChannelCooldownForTest()
	})

	setting := enforcedUpstreamErrorSetting()
	setting.CooldownThreshold = 2
	fault := openAIUpstreamError(403, "", "", "insufficient balance")
	providerFault := UpstreamErrorVerdict{Category: operation_setting.UpstreamErrorProviderFault, Cooldown: true, Enforce: true, ChannelID: channel.Id}

	// 不计数的情况：observe、规则关了冷却、client_error、全局冷却开关关
	recordUpstreamErrorCooldown(setting, UpstreamErrorVerdict{Category: operation_setting.UpstreamErrorProviderFault, Cooldown: true, Enforce: false}, channel.Id, fault)
	recordUpstreamErrorCooldown(setting, UpstreamErrorVerdict{Category: operation_setting.UpstreamErrorProviderFault, Cooldown: false, Enforce: true}, channel.Id, fault)
	recordUpstreamErrorCooldown(setting, UpstreamErrorVerdict{Category: operation_setting.UpstreamErrorClientError, Cooldown: true, Enforce: true}, channel.Id, fault)
	disabled := enforcedUpstreamErrorSetting()
	disabled.CooldownEnabled = false
	recordUpstreamErrorCooldown(disabled, providerFault, channel.Id, fault)
	recordUpstreamErrorCooldown(setting, providerFault, channel.Id, fault)
	assert.False(t, model.IsChannelCoolingDown(channel.Id), "only one enforced provider fault counted so far")

	recordUpstreamErrorCooldown(setting, providerFault, channel.Id, fault)
	assert.True(t, model.IsChannelCoolingDown(channel.Id))
	events, err := model.GetChannelHealthEvents(channel.Id, 10)
	require.NoError(t, err)
	require.Len(t, events, 1)
	assert.Equal(t, model.ChannelHealthEventCooldownStarted, events[0].Kind)
	assert.Contains(t, events[0].Detail, "2 provider faults")

	model.RefreshChannelCooldownSnapshot()
	RecordUpstreamErrorCooldownSuccess(channel.Id)
	assert.True(t, model.IsChannelCoolingDown(channel.Id), "a success clears the streak but does not end an active cooldown")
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

func TestStrictAffinitySkipsCoolingDownBindingInsteadOf503(t *testing.T) {
	setupChannelHealthPostgres(t)
	cooling := newHealthTestChannel(t, 30, false)
	healthy := newHealthTestChannel(t, 31, false)
	common.MemoryCacheEnabled = true
	model.InitChannelCache()
	previousEnabled, previousClient := common.RedisEnabled, common.RDB
	common.RedisEnabled, common.RDB = false, nil
	model.ResetChannelCooldownForTest()
	t.Cleanup(func() {
		common.RedisEnabled, common.RDB = previousEnabled, previousClient
		model.ResetChannelCooldownForTest()
		common.MemoryCacheEnabled = false
		model.InitChannelCache()
	})

	affinity := operation_setting.GetChannelAffinitySetting()
	previousAffinity := *affinity
	t.Cleanup(func() { *affinity = previousAffinity })
	rule := operation_setting.ChannelAffinityRule{
		Name: "strict-cooldown", ModelRegex: []string{"^gpt-4o-mini$"},
		KeySources:  []operation_setting.ChannelAffinityKeySource{{Type: "request_header", Key: "X-Session"}},
		SessionMode: "strict", IncludeRuleName: true,
	}
	encoded, err := common.Marshal([]operation_setting.ChannelAffinityRule{rule})
	require.NoError(t, err)
	snapshot, err := model.BuildRequestPolicy(map[string]string{"channel_affinity_setting.enabled": "true", "channel_affinity_setting.rules": string(encoded)})
	require.NoError(t, err)
	*affinity = snapshot.Affinity

	cacheKey := buildChannelAffinityCacheKeySuffix(rule, "gpt-4o-mini", "default", "session-1")
	cache := getChannelAffinityCache()
	require.NoError(t, cache.SetWithTTL(cacheKey, cooling.Id, time.Minute))
	t.Cleanup(func() { _, err := cache.DeleteMany([]string{cacheKey}); assert.NoError(t, err) })

	newRequest := func() *gin.Context {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
		c.Request.Header.Set("X-Session", "session-1")
		return c
	}
	selectFor := func(c *gin.Context) (*model.Channel, *ChannelSelectError) {
		retry := 0
		selected, _, selectErr := SelectChannelForRequest(c, "gpt-4o-mini", &RetryParam{Ctx: c, TokenGroup: "default", ModelName: "gpt-4o-mini", Retry: &retry})
		return selected, selectErr
	}
	selected, selectErr := selectFor(newRequest())
	require.Nil(t, selectErr)
	assert.Equal(t, cooling.Id, selected.Id, "a healthy binding is honoured")

	for range 3 {
		model.RecordChannelCooldownFailure(cooling.Id, 3, time.Minute, time.Minute)
	}
	require.True(t, model.IsChannelCoolingDown(cooling.Id))
	selected, selectErr = selectFor(newRequest())
	require.Nil(t, selectErr, "a strict session bound to a cooling channel is re-routed, not rejected with 503")
	require.NotNil(t, selected)
	assert.Equal(t, healthy.Id, selected.Id)
	_, found, err := cache.Get(cacheKey)
	require.NoError(t, err)
	assert.False(t, found, "the binding to the cooling channel is dropped")
}
