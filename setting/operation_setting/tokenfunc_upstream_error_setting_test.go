package operation_setting

import (
	"testing"

	"github.com/MoeForge/moego/regexp"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func upstreamErrorDefaultOptions(t *testing.T) map[string]string {
	fields, err := config.ConfigToMap(GetUpstreamErrorSetting())
	require.NoError(t, err)
	raw := make(map[string]string, len(fields))
	for key, value := range fields {
		raw[upstreamErrorOptionPrefix+key] = value
	}
	return raw
}

func TestParseUpstreamErrorOptionsDefaultsRoundTrip(t *testing.T) {
	setting, err := ParseUpstreamErrorOptions(upstreamErrorDefaultOptions(t))
	require.NoError(t, err)
	assert.Equal(t, UpstreamErrorModeOff, setting.Mode)
	assert.True(t, setting.BuiltinRulesEnabled)
	assert.Empty(t, setting.Rules)
	assert.Equal(t, DefaultUpstreamErrorActions(), setting.Actions)
	assert.Equal(t, []UpstreamErrorCategory{UpstreamErrorProviderFault, UpstreamErrorRateLimit, UpstreamErrorUnknown}, setting.StrictOverrideCategories)
	assert.Equal(t, 3, setting.CooldownThreshold)
	assert.Equal(t, 60, setting.CooldownWindowSeconds)
	assert.Equal(t, 5, setting.CooldownMinutes)
}

func TestParseUpstreamErrorOptionsRejectsInvalidValues(t *testing.T) {
	cases := map[string]map[string]string{
		"unknown mode":           {upstreamErrorOptionPrefix + "mode": "shadow"},
		"bad boolean":            {upstreamErrorOptionPrefix + "cooldown_enabled": "yes"},
		"threshold below 1":      {upstreamErrorOptionPrefix + "cooldown_threshold": "0"},
		"rules not an array":     {upstreamErrorOptionPrefix + "rules": "{"},
		"rule unknown category":  {upstreamErrorOptionPrefix + "rules": `[{"name":"x","category":"unknown","status_codes":["500"]}]`},
		"rule bad status range":  {upstreamErrorOptionPrefix + "rules": `[{"name":"x","category":"client_error","status_codes":["700"]}]`},
		"rule bad regex":         {upstreamErrorOptionPrefix + "rules": `[{"name":"x","category":"client_error","message_regex":["("]}]`},
		"rule without condition": {upstreamErrorOptionPrefix + "rules": `[{"name":"x","category":"client_error"}]`},
		"action unknown key":     {upstreamErrorOptionPrefix + "actions": `{"other":{"retry":true,"response":"fallback"}}`},
		"action bad response":    {upstreamErrorOptionPrefix + "actions": `{"provider_fault":{"retry":true,"response":"hide"}}`},
		"action fallback status": {upstreamErrorOptionPrefix + "actions": `{"provider_fault":{"retry":true,"response":"fallback","fallback_status":200}}`},
		"passthrough with code":  {upstreamErrorOptionPrefix + "actions": `{"client_error":{"retry":false,"response":"passthrough","fallback_status":503}}`},
		"strict bad category":    {upstreamErrorOptionPrefix + "strict_override_categories": `["billing"]`},
	}
	for name, overrides := range cases {
		t.Run(name, func(t *testing.T) {
			raw := upstreamErrorDefaultOptions(t)
			for key, value := range overrides {
				raw[key] = value
			}
			_, err := ParseUpstreamErrorOptions(raw)
			assert.Error(t, err)
		})
	}
}

func TestParseUpstreamErrorOptionsFillsMissingActionsAndDedupesStrict(t *testing.T) {
	raw := upstreamErrorDefaultOptions(t)
	raw[upstreamErrorOptionPrefix+"actions"] = `{"rate_limit":{"retry":false,"response":"passthrough"}}`
	raw[upstreamErrorOptionPrefix+"strict_override_categories"] = `["provider_fault","provider_fault","unknown"]`
	setting, err := ParseUpstreamErrorOptions(raw)
	require.NoError(t, err)
	assert.Equal(t, UpstreamErrorAction{Retry: false, Response: UpstreamErrorResponsePassthrough}, setting.Actions[UpstreamErrorRateLimit])
	assert.Equal(t, DefaultUpstreamErrorActions()[UpstreamErrorProviderFault], setting.Actions[UpstreamErrorProviderFault])
	assert.Len(t, setting.Actions, len(UpstreamErrorCategories))
	assert.Equal(t, []UpstreamErrorCategory{UpstreamErrorProviderFault, UpstreamErrorUnknown}, setting.StrictOverrideCategories)
}

func TestParseUpstreamErrorOverride(t *testing.T) {
	override, err := ParseUpstreamErrorOverride(`{"rules":[{"name":"relay throttled","category":"rate_limit","status_codes":["403"],"keywords":["too many requests"]}],"actions":{"rate_limit":{"retry":true,"response":"fallback","fallback_status":503}}}`)
	require.NoError(t, err)
	require.NotNil(t, override)
	assert.Len(t, override.Rules, 1)
	assert.Equal(t, 503, override.Actions[UpstreamErrorRateLimit].FallbackStatus)

	for _, empty := range []string{"", "  ", "null", "{}", `{"rules":[],"actions":{}}`} {
		override, err := ParseUpstreamErrorOverride(empty)
		assert.NoError(t, err, empty)
		assert.Nil(t, override, empty)
	}
	_, err = ParseUpstreamErrorOverride(`[1]`)
	assert.Error(t, err)
	_, err = ParseUpstreamErrorOverride(`{"rules":[{"category":"provider_fault","message_regex":["["]}]}`)
	assert.Error(t, err)
}

func TestBuiltinUpstreamErrorRulesAreValidAndFollowDisableKeywords(t *testing.T) {
	previous := AutomaticDisableKeywords
	t.Cleanup(func() { AutomaticDisableKeywords = previous })
	AutomaticDisableKeywords = []string{"Custom Provider Shutdown"}

	rules := BuiltinUpstreamErrorRules()
	require.NoError(t, validateUpstreamErrorRules(rules))
	names := make(map[string]struct{}, len(rules))
	var accountRule *UpstreamErrorRule
	for i := range rules {
		_, duplicated := names[rules[i].Name]
		assert.False(t, duplicated, "duplicate builtin rule name %s", rules[i].Name)
		names[rules[i].Name] = struct{}{}
		for _, pattern := range rules[i].MessageRegex {
			_, err := regexp.Compile(pattern)
			assert.NoError(t, err)
		}
		if rules[i].Name == "builtin:provider-account-text" {
			accountRule = &rules[i]
		}
	}
	require.NotNil(t, accountRule)
	assert.Contains(t, accountRule.Keywords, "custom provider shutdown", "the account keyword rule follows AutomaticDisableKeywords")
	assert.Contains(t, accountRule.Keywords, "insufficient balance")
}
