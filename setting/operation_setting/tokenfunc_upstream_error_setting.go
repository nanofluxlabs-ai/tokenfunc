package operation_setting

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/MoeForge/moego/regexp"
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/config"
)

// TokenFunc 二开：上游错误策略。
//
// 上游渠道返回的错误先按规则归为五个语义类别，再按类别决定「要不要换渠道重试」和
// 「原样透传还是换成统一兜底文案」。识别规则 = 渠道覆盖 → 全局自定义 → 内置表，首条命中即止；
// 动作表全局统一，渠道可覆盖单个类别。策略只作用于来源为 upstream / transport 的错误，
// 网关自身错误（用户额度、令牌、无可用渠道）不受影响。

type UpstreamErrorCategory string

const (
	// UpstreamErrorClientError 客户请求本身不合法（参数错、上下文超长），透传原文让客户据此改请求
	UpstreamErrorClientError UpstreamErrorCategory = "client_error"
	// UpstreamErrorProviderFault 渠道自身问题（余额、鉴权、封号、该渠道没这个模型、5xx），换渠道，耗尽后兜底
	UpstreamErrorProviderFault UpstreamErrorCategory = "provider_fault"
	// UpstreamErrorRateLimit 上游限流 / 过载，换渠道，耗尽后 429 兜底
	UpstreamErrorRateLimit UpstreamErrorCategory = "rate_limit"
	// UpstreamErrorContentPolicy 内容安全拒绝，是客户内容触发的，不重试、透传
	UpstreamErrorContentPolicy UpstreamErrorCategory = "content_policy"
	// UpstreamErrorUnknown 兜底，按 provider_fault 处理
	UpstreamErrorUnknown UpstreamErrorCategory = "unknown"
)

// UpstreamErrorCategories 全部类别，顺序即前端动作表的行序
var UpstreamErrorCategories = []UpstreamErrorCategory{
	UpstreamErrorClientError,
	UpstreamErrorProviderFault,
	UpstreamErrorRateLimit,
	UpstreamErrorContentPolicy,
	UpstreamErrorUnknown,
}

const (
	UpstreamErrorModeOff     = "off"     // 不分类，行为与上游 new-api 一致
	UpstreamErrorModeObserve = "observe" // 只分类打标签进日志，不改重试 / 响应 / 冷却
	UpstreamErrorModeEnforce = "enforce" // 全部生效

	UpstreamErrorResponsePassthrough = "passthrough"
	UpstreamErrorResponseFallback    = "fallback"

	UpstreamErrorSourceTransport = "transport"
	UpstreamErrorSourceUpstream  = "upstream"
)

// UpstreamErrorRule 一条识别规则。非空条件之间是 AND，同一列表内是 OR。
type UpstreamErrorRule struct {
	Name     string                `json:"name"`
	Category UpstreamErrorCategory `json:"category"`
	// Source 为空不限；"transport" 只匹配网关到上游的传输失败，"upstream" 只匹配上游返回的非 2xx
	Source string `json:"source,omitempty"`
	// StatusCodes 形如 "403" / "500-599"，复用请求策略的状态码段语法
	StatusCodes []string `json:"status_codes,omitempty"`
	// ErrorCodes 匹配上游错误体的 code / type（忽略大小写，精确匹配）
	ErrorCodes []string `json:"error_codes,omitempty"`
	// Keywords 匹配上游错误消息的小写子串
	Keywords []string `json:"keywords,omitempty"`
	// MessageRegex 匹配上游错误消息的正则
	MessageRegex []string `json:"message_regex,omitempty"`
	// ChannelTypes 为空不限；只对全局规则有意义
	ChannelTypes []int `json:"channel_types,omitempty"`
	// Cooldown 为 nil / true 时命中该规则的失败计入渠道冷却；单模型故障（model not found）设为 false
	Cooldown *bool `json:"cooldown,omitempty"`
}

// CooldownEnabled 规则是否计入冷却；未设置视为计入
func (rule UpstreamErrorRule) CooldownEnabled() bool {
	return rule.Cooldown == nil || *rule.Cooldown
}

// UpstreamErrorAction 一个类别的动作
type UpstreamErrorAction struct {
	Retry    bool   `json:"retry"`
	Response string `json:"response"` // passthrough | fallback
	// FallbackStatus 兜底时返回给客户端的状态码；0 表示保留上游状态码
	FallbackStatus int `json:"fallback_status,omitempty"`
}

// UpstreamErrorSetting 全局配置，展开为 tokenfunc_upstream_error_setting.<json_tag> 扁平 option
type UpstreamErrorSetting struct {
	Mode                string                                        `json:"mode"`
	BuiltinRulesEnabled bool                                          `json:"builtin_rules_enabled"`
	Rules               []UpstreamErrorRule                           `json:"rules"`
	Actions             map[UpstreamErrorCategory]UpstreamErrorAction `json:"actions"`
	// StrictOverrideCategories strict 会话规则遇到这些类别时允许破例换渠道；空 = 关闭破例
	StrictOverrideCategories []UpstreamErrorCategory `json:"strict_override_categories"`
	CooldownEnabled          bool                    `json:"cooldown_enabled"`
	CooldownThreshold        int                     `json:"cooldown_threshold"`
	CooldownWindowSeconds    int                     `json:"cooldown_window_seconds"`
	CooldownMinutes          int                     `json:"cooldown_minutes"`
}

// UpstreamErrorOverride 渠道列 upstream_error_override 的 JSON 结构：规则先于全局匹配，动作只覆盖出现的类别
type UpstreamErrorOverride struct {
	Rules   []UpstreamErrorRule                           `json:"rules,omitempty"`
	Actions map[UpstreamErrorCategory]UpstreamErrorAction `json:"actions,omitempty"`
}

const upstreamErrorOptionPrefix = "tokenfunc_upstream_error_setting."

// UpstreamErrorOptionKeys 请求策略白名单与前端共用的 option key
var UpstreamErrorOptionKeys = []string{
	upstreamErrorOptionPrefix + "mode",
	upstreamErrorOptionPrefix + "builtin_rules_enabled",
	upstreamErrorOptionPrefix + "rules",
	upstreamErrorOptionPrefix + "actions",
	upstreamErrorOptionPrefix + "strict_override_categories",
	upstreamErrorOptionPrefix + "cooldown_enabled",
	upstreamErrorOptionPrefix + "cooldown_threshold",
	upstreamErrorOptionPrefix + "cooldown_window_seconds",
	upstreamErrorOptionPrefix + "cooldown_minutes",
}

// DefaultUpstreamErrorActions 默认动作表：client_error / content_policy 透传不重试，其余换渠道后兜底
func DefaultUpstreamErrorActions() map[UpstreamErrorCategory]UpstreamErrorAction {
	return map[UpstreamErrorCategory]UpstreamErrorAction{
		UpstreamErrorClientError:   {Retry: false, Response: UpstreamErrorResponsePassthrough},
		UpstreamErrorProviderFault: {Retry: true, Response: UpstreamErrorResponseFallback, FallbackStatus: 503},
		UpstreamErrorRateLimit:     {Retry: true, Response: UpstreamErrorResponseFallback, FallbackStatus: 429},
		UpstreamErrorContentPolicy: {Retry: false, Response: UpstreamErrorResponsePassthrough},
		UpstreamErrorUnknown:       {Retry: true, Response: UpstreamErrorResponseFallback, FallbackStatus: 503},
	}
}

var upstreamErrorSetting = UpstreamErrorSetting{
	Mode:                UpstreamErrorModeOff,
	BuiltinRulesEnabled: true,
	Rules:               []UpstreamErrorRule{},
	Actions:             DefaultUpstreamErrorActions(),
	StrictOverrideCategories: []UpstreamErrorCategory{
		UpstreamErrorProviderFault, UpstreamErrorRateLimit, UpstreamErrorUnknown,
	},
	CooldownEnabled:       false,
	CooldownThreshold:     3,
	CooldownWindowSeconds: 60,
	CooldownMinutes:       5,
}

func init() {
	config.GlobalConfig.Register("tokenfunc_upstream_error_setting", &upstreamErrorSetting)
}

// GetUpstreamErrorSetting 只给请求策略取默认值用；运行时读 model.CurrentRequestPolicy().UpstreamError 快照
func GetUpstreamErrorSetting() *UpstreamErrorSetting {
	return &upstreamErrorSetting
}

var upstreamErrorNoCooldown = false

// 内置账户类关键词，与 AutomaticDisableKeywords 合并使用（自动禁用 = 冷却的永久版，两者同源）
var builtinProviderAccountKeywords = []string{
	"insufficient balance", "insufficient_balance", "insufficient quota", "insufficient_quota",
	"exceeded your current quota", "credit balance", "insufficient credit", "balance is too low",
	"余额不足", "额度不足", "欠费",
	"account disabled", "account suspended", "account banned", "account has been deactivated",
	"organization has been disabled", "account is not active",
	"invalid api key", "invalid_api_key", "incorrect api key", "invalid x-api-key", "key has been revoked",
	"authentication_error", "permission_error",
}

// BuiltinUpstreamErrorRules 内置识别表，按序求值。顺序要点：上游 error code 优先（OpenAI 余额用尽是 429 +
// insufficient_quota，必须压过 429 裸码）；内容安全在限流前；关键词在裸状态码前（403 + 余额文案、
// 400 + model does not exist 都归 provider_fault）。每次调用重建，以便拿到最新的 AutomaticDisableKeywords。
func BuiltinUpstreamErrorRules() []UpstreamErrorRule {
	accountKeywords := make([]string, 0, len(builtinProviderAccountKeywords)+len(AutomaticDisableKeywords))
	accountKeywords = append(accountKeywords, builtinProviderAccountKeywords...)
	for _, keyword := range AutomaticDisableKeywords {
		accountKeywords = append(accountKeywords, strings.ToLower(keyword))
	}
	return []UpstreamErrorRule{
		{Name: "builtin:transport", Category: UpstreamErrorProviderFault, Source: UpstreamErrorSourceTransport},
		{Name: "builtin:provider-account-code", Category: UpstreamErrorProviderFault, ErrorCodes: []string{
			"insufficient_quota", "billing_hard_limit_reached", "billing_not_active", "account_deactivated",
			"access_terminated", "invalid_api_key", "authentication_error", "permission_error", "insufficient_balance",
		}},
		{Name: "builtin:content-policy-code", Category: UpstreamErrorContentPolicy, ErrorCodes: []string{
			"content_policy_violation", "content_filter", "prompt_blocked", "moderation_blocked", "invalid_prompt",
			"data_inspection_failed", "responsibleaipolicyviolation",
		}},
		{Name: "builtin:rate-limit-code", Category: UpstreamErrorRateLimit, ErrorCodes: []string{
			"rate_limit_error", "rate_limit_exceeded", "overloaded_error", "overloaded", "requests_limit",
			"tokens_limit", "concurrency_limit",
		}},
		{Name: "builtin:model-not-found-code", Category: UpstreamErrorProviderFault, Cooldown: &upstreamErrorNoCooldown, ErrorCodes: []string{
			"model_not_found", "model_not_exist", "not_found_error",
		}},
		{Name: "builtin:content-policy-text", Category: UpstreamErrorContentPolicy, StatusCodes: []string{"400", "403", "422"}, Keywords: []string{
			"content_policy", "content policy", "content filter", "content_filter", "safety system", "flagged",
			"prompt_blocked", "blocked by", "inappropriate content", "内容安全", "敏感",
		}},
		{Name: "builtin:rate-limit-status", Category: UpstreamErrorRateLimit, StatusCodes: []string{"429", "529"}},
		{Name: "builtin:provider-account-text", Category: UpstreamErrorProviderFault, Keywords: accountKeywords},
		{Name: "builtin:rate-limit-text", Category: UpstreamErrorRateLimit, Keywords: []string{
			"rate limit", "too many requests", "请求过于频繁",
		}},
		{Name: "builtin:model-not-found-text", Category: UpstreamErrorProviderFault, Cooldown: &upstreamErrorNoCooldown, StatusCodes: []string{"400", "404"}, Keywords: []string{
			"model not found", "does not exist", "no such model", "unsupported model", "model is not available",
			"不存在", "暂不支持",
		}},
		{Name: "builtin:provider-auth-status", Category: UpstreamErrorProviderFault, StatusCodes: []string{"401", "402", "403"}},
		{Name: "builtin:server-error-status", Category: UpstreamErrorProviderFault, StatusCodes: []string{"500-599"}},
		{Name: "builtin:request-too-large", Category: UpstreamErrorClientError, StatusCodes: []string{"400", "413"}, Keywords: []string{
			"context_length_exceeded", "maximum context length", "too many tokens", "prompt is too long",
			"request too large", "上下文长度",
		}},
		{Name: "builtin:request-too-large-status", Category: UpstreamErrorClientError, StatusCodes: []string{"413"}},
		{Name: "builtin:client-4xx-status", Category: UpstreamErrorClientError, StatusCodes: []string{"400", "404", "405", "406", "409", "415", "422"}},
	}
}

// ParseUpstreamErrorOptions 从请求策略的扁平 option 解析并校验全局配置，返回全新对象
func ParseUpstreamErrorOptions(raw map[string]string) (*UpstreamErrorSetting, error) {
	setting := &UpstreamErrorSetting{}
	setting.Mode = raw[upstreamErrorOptionPrefix+"mode"]
	switch setting.Mode {
	case UpstreamErrorModeOff, UpstreamErrorModeObserve, UpstreamErrorModeEnforce:
	default:
		return nil, fmt.Errorf("invalid upstream error mode: %q", setting.Mode)
	}
	var err error
	for key, target := range map[string]*bool{
		upstreamErrorOptionPrefix + "builtin_rules_enabled": &setting.BuiltinRulesEnabled,
		upstreamErrorOptionPrefix + "cooldown_enabled":      &setting.CooldownEnabled,
	} {
		if *target, err = strconv.ParseBool(raw[key]); err != nil {
			return nil, fmt.Errorf("invalid boolean: %s", key)
		}
	}
	for key, target := range map[string]*int{
		upstreamErrorOptionPrefix + "cooldown_threshold":      &setting.CooldownThreshold,
		upstreamErrorOptionPrefix + "cooldown_window_seconds": &setting.CooldownWindowSeconds,
		upstreamErrorOptionPrefix + "cooldown_minutes":        &setting.CooldownMinutes,
	} {
		if *target, err = strconv.Atoi(raw[key]); err != nil || *target < 1 {
			return nil, fmt.Errorf("%s must be an integer no less than 1", key)
		}
	}
	if setting.Rules, err = parseUpstreamErrorRules(raw[upstreamErrorOptionPrefix+"rules"]); err != nil {
		return nil, err
	}
	if setting.Actions, err = parseUpstreamErrorActions(raw[upstreamErrorOptionPrefix+"actions"]); err != nil {
		return nil, err
	}
	// 全局动作表缺的类别补默认值，运行时不用再判空
	for category, action := range DefaultUpstreamErrorActions() {
		if _, ok := setting.Actions[category]; !ok {
			setting.Actions[category] = action
		}
	}
	rawCategories := strings.TrimSpace(raw[upstreamErrorOptionPrefix+"strict_override_categories"])
	if rawCategories != "" && rawCategories != "null" {
		if err := common.UnmarshalJsonStr(rawCategories, &setting.StrictOverrideCategories); err != nil {
			return nil, fmt.Errorf("strict_override_categories must be a JSON array: %w", err)
		}
	}
	deduped := make([]UpstreamErrorCategory, 0, len(setting.StrictOverrideCategories))
	for _, category := range setting.StrictOverrideCategories {
		if !slices.Contains(UpstreamErrorCategories, category) {
			return nil, fmt.Errorf("invalid strict override category: %q", category)
		}
		if !slices.Contains(deduped, category) {
			deduped = append(deduped, category)
		}
	}
	setting.StrictOverrideCategories = deduped
	return setting, nil
}

// ParseUpstreamErrorOverride 解析并校验渠道级覆盖 JSON；空串返回 nil
func ParseUpstreamErrorOverride(raw string) (*UpstreamErrorOverride, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "null" || raw == "{}" {
		return nil, nil
	}
	var payload struct {
		Rules   []UpstreamErrorRule                           `json:"rules"`
		Actions map[UpstreamErrorCategory]UpstreamErrorAction `json:"actions"`
	}
	if err := common.UnmarshalJsonStr(raw, &payload); err != nil {
		return nil, fmt.Errorf("upstream error override must be a JSON object: %w", err)
	}
	if err := validateUpstreamErrorRules(payload.Rules); err != nil {
		return nil, err
	}
	if err := validateUpstreamErrorActions(payload.Actions); err != nil {
		return nil, err
	}
	if len(payload.Rules) == 0 && len(payload.Actions) == 0 {
		return nil, nil
	}
	return &UpstreamErrorOverride{Rules: payload.Rules, Actions: payload.Actions}, nil
}

func parseUpstreamErrorRules(raw string) ([]UpstreamErrorRule, error) {
	rules := []UpstreamErrorRule{}
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "null" {
		return rules, nil
	}
	if err := common.UnmarshalJsonStr(raw, &rules); err != nil {
		return nil, fmt.Errorf("upstream error rules must be a JSON array: %w", err)
	}
	if err := validateUpstreamErrorRules(rules); err != nil {
		return nil, err
	}
	return rules, nil
}

func parseUpstreamErrorActions(raw string) (map[UpstreamErrorCategory]UpstreamErrorAction, error) {
	actions := map[UpstreamErrorCategory]UpstreamErrorAction{}
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "null" {
		return actions, nil
	}
	if err := common.UnmarshalJsonStr(raw, &actions); err != nil {
		return nil, fmt.Errorf("upstream error actions must be a JSON object: %w", err)
	}
	if err := validateUpstreamErrorActions(actions); err != nil {
		return nil, err
	}
	return actions, nil
}

func validateUpstreamErrorRules(rules []UpstreamErrorRule) error {
	for i, rule := range rules {
		label := rule.Name
		if label == "" {
			label = fmt.Sprintf("#%d", i+1)
		}
		switch rule.Category {
		case UpstreamErrorClientError, UpstreamErrorProviderFault, UpstreamErrorRateLimit, UpstreamErrorContentPolicy:
		default:
			return fmt.Errorf("rule %s: invalid category %q", label, rule.Category)
		}
		switch rule.Source {
		case "", UpstreamErrorSourceTransport, UpstreamErrorSourceUpstream:
		default:
			return fmt.Errorf("rule %s: invalid source %q", label, rule.Source)
		}
		if _, err := ParseHTTPStatusCodeRanges(strings.Join(rule.StatusCodes, ",")); err != nil {
			return fmt.Errorf("rule %s: %w", label, err)
		}
		for _, pattern := range rule.MessageRegex {
			if _, err := regexp.Compile(pattern); err != nil {
				return fmt.Errorf("rule %s: %w", label, err)
			}
		}
		for _, channelType := range rule.ChannelTypes {
			if channelType < 0 {
				return fmt.Errorf("rule %s: invalid channel type %d", label, channelType)
			}
		}
		if len(rule.StatusCodes)+len(rule.ErrorCodes)+len(rule.Keywords)+len(rule.MessageRegex) == 0 && rule.Source == "" {
			return fmt.Errorf("rule %s: at least one match condition is required", label)
		}
	}
	return nil
}

func validateUpstreamErrorActions(actions map[UpstreamErrorCategory]UpstreamErrorAction) error {
	for category, action := range actions {
		if !slices.Contains(UpstreamErrorCategories, category) {
			return fmt.Errorf("invalid action category %q", category)
		}
		switch action.Response {
		case UpstreamErrorResponsePassthrough:
			if action.FallbackStatus != 0 {
				return fmt.Errorf("action %s: fallback_status only applies to fallback", category)
			}
		case UpstreamErrorResponseFallback:
			if action.FallbackStatus != 0 && (action.FallbackStatus < 400 || action.FallbackStatus > 599) {
				return fmt.Errorf("action %s: fallback_status must be 0 or within 400-599", category)
			}
		default:
			return fmt.Errorf("action %s: invalid response %q", category, action.Response)
		}
	}
	return nil
}
