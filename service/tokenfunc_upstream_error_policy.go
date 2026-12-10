package service

import (
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
)

// TokenFunc 二开：上游错误策略的分类器。
//
// 每次渠道尝试失败后调用一次，把上游错误归为五个语义类别并解析出动作，结果存在 gin context 里，
// 供重试决策、兜底改写、冷却计数读取。只对来源为 upstream / transport 的错误分类；
// 网关自身错误（用户额度、令牌、无可用渠道）和 channel:* 错误不受影响。

const upstreamErrorVerdictContextKey = "tokenfunc_upstream_error_verdict"

// UpstreamErrorVerdict 一次失败的分类结果
type UpstreamErrorVerdict struct {
	Category operation_setting.UpstreamErrorCategory
	// Rule 命中的规则名，带来源前缀：channel: / global: / builtin: / fallback:
	Rule   string
	Action operation_setting.UpstreamErrorAction
	// Cooldown 该失败是否计入渠道冷却（model not found 这类单模型故障不计）
	Cooldown bool
	// StrictOverride strict 会话遇到该类别是否允许破例换渠道
	StrictOverride bool
	Source         string
	ChannelID      int
	Status         int
	// Enforce 为 false 时（mode=observe）只记日志，不改重试 / 响应 / 冷却
	Enforce bool
}

// ClassifyUpstreamError 对一次渠道失败分类并存入上下文。返回 ok=false 表示本次不归策略管：
// 策略关闭、客户端已断开、错误不是来自上游（本地 / channel:* 错误）。
func ClassifyUpstreamError(c *gin.Context, channel *model.Channel, err *types.NewAPIError) (UpstreamErrorVerdict, bool) {
	if c == nil || err == nil {
		return UpstreamErrorVerdict{}, false
	}
	setting := model.CurrentUpstreamErrorPolicy()
	var override *operation_setting.UpstreamErrorOverride
	if value, ok := c.Get(string(constant.ContextKeyChannelUpstreamErrorOverride)); ok {
		override, _ = value.(*operation_setting.UpstreamErrorOverride)
	}
	channelID, channelType := 0, 0
	if channel != nil {
		channelID, channelType = channel.Id, channel.Type
	}
	// 客户端已经走了：上游 round-trip 以 context canceled 结束不是供应商故障，也没必要为它换渠道
	clientGone := c.Request != nil && c.Request.Context().Err() != nil
	verdict, ok := classifyUpstreamError(setting, override, channelID, channelType, clientGone, err)
	if !ok {
		c.Set(upstreamErrorVerdictContextKey, nil)
		return UpstreamErrorVerdict{}, false
	}
	c.Set(upstreamErrorVerdictContextKey, verdict)
	return verdict, true
}

// UpstreamErrorVerdictOf 读取最后一次尝试的分类结果
func UpstreamErrorVerdictOf(c *gin.Context) (UpstreamErrorVerdict, bool) {
	if c == nil {
		return UpstreamErrorVerdict{}, false
	}
	value, ok := c.Get(upstreamErrorVerdictContextKey)
	if !ok || value == nil {
		return UpstreamErrorVerdict{}, false
	}
	verdict, ok := value.(UpstreamErrorVerdict)
	return verdict, ok
}

// AppendUpstreamErrorAdminInfo 把分类结果写进错误日志的 admin_info.upstream_error
func AppendUpstreamErrorAdminInfo(c *gin.Context, other *model.LogOther) {
	verdict, ok := UpstreamErrorVerdictOf(c)
	if !ok || other == nil {
		return
	}
	other.SetAdmin("upstream_error", map[string]any{
		"category": verdict.Category,
		"rule":     verdict.Rule,
		"source":   verdict.Source,
		"status":   verdict.Status,
		"enforce":  verdict.Enforce,
		"cooldown": verdict.Cooldown,
		"action": map[string]any{
			"retry":           verdict.Action.Retry,
			"response":        verdict.Action.Response,
			"fallback_status": verdict.Action.FallbackStatus,
		},
	})
}

func classifyUpstreamError(setting *operation_setting.UpstreamErrorSetting, override *operation_setting.UpstreamErrorOverride, channelID, channelType int, clientGone bool, err *types.NewAPIError) (UpstreamErrorVerdict, bool) {
	if setting == nil || setting.Mode == operation_setting.UpstreamErrorModeOff || clientGone {
		return UpstreamErrorVerdict{}, false
	}
	source := RelayErrorSource(err)
	if source != operation_setting.UpstreamErrorSourceUpstream && source != operation_setting.UpstreamErrorSourceTransport {
		return UpstreamErrorVerdict{}, false
	}
	status := err.StatusCode
	codes := upstreamErrorCodeCandidates(err)
	message := strings.ToLower(err.Error())

	verdict := UpstreamErrorVerdict{
		Category:  operation_setting.UpstreamErrorUnknown,
		Rule:      "fallback:unknown",
		Cooldown:  true,
		Source:    source,
		ChannelID: channelID,
		Status:    status,
		Enforce:   setting.Mode == operation_setting.UpstreamErrorModeEnforce,
	}
	matched := false
	if override != nil {
		matched = matchUpstreamErrorRules(override.Rules, "channel:", channelType, source, status, codes, message, &verdict)
	}
	if !matched {
		matched = matchUpstreamErrorRules(setting.Rules, "global:", channelType, source, status, codes, message, &verdict)
	}
	if !matched && setting.BuiltinRulesEnabled {
		matchUpstreamErrorRules(operation_setting.BuiltinUpstreamErrorRules(), "", channelType, source, status, codes, message, &verdict)
	}

	action, ok := setting.Actions[verdict.Category]
	if !ok {
		action = operation_setting.DefaultUpstreamErrorActions()[verdict.Category]
	}
	if override != nil {
		if channelAction, ok := override.Actions[verdict.Category]; ok {
			action = channelAction
		}
	}
	verdict.Action = action
	verdict.StrictOverride = slices.Contains(setting.StrictOverrideCategories, verdict.Category)
	return verdict, true
}

// matchUpstreamErrorRules 按序找首条命中的规则，写进 verdict 并返回 true
func matchUpstreamErrorRules(rules []operation_setting.UpstreamErrorRule, prefix string, channelType int, source string, status int, codes []string, message string, verdict *UpstreamErrorVerdict) bool {
	for _, rule := range rules {
		if !matchUpstreamErrorRule(rule, channelType, source, status, codes, message) {
			continue
		}
		verdict.Category = rule.Category
		verdict.Rule = prefix + rule.Name
		verdict.Cooldown = rule.CooldownEnabled()
		return true
	}
	return false
}

func matchUpstreamErrorRule(rule operation_setting.UpstreamErrorRule, channelType int, source string, status int, codes []string, message string) bool {
	if rule.Source != "" && rule.Source != source {
		return false
	}
	if len(rule.ChannelTypes) > 0 && !slices.Contains(rule.ChannelTypes, channelType) {
		return false
	}
	if len(rule.StatusCodes) > 0 && !matchUpstreamErrorStatus(rule.StatusCodes, status) {
		return false
	}
	if len(rule.ErrorCodes) > 0 && !slices.ContainsFunc(rule.ErrorCodes, func(code string) bool {
		return slices.Contains(codes, strings.ToLower(strings.TrimSpace(code)))
	}) {
		return false
	}
	if len(rule.Keywords) > 0 {
		keywords := make([]string, 0, len(rule.Keywords))
		for _, keyword := range rule.Keywords {
			if keyword = strings.ToLower(strings.TrimSpace(keyword)); keyword != "" {
				keywords = append(keywords, keyword)
			}
		}
		if hit, _ := AcSearch(message, keywords, true); !hit {
			return false
		}
	}
	if len(rule.MessageRegex) > 0 && !matchAnyRegexCached(rule.MessageRegex, message) {
		return false
	}
	return true
}

var upstreamErrorStatusRangeCache sync.Map // 状态码段文本 → []operation_setting.StatusCodeRange

func matchUpstreamErrorStatus(tokens []string, status int) bool {
	key := strings.Join(tokens, ",")
	ranges, ok := upstreamErrorStatusRangeCache.Load(key)
	if !ok {
		parsed, err := operation_setting.ParseHTTPStatusCodeRanges(key)
		if err != nil {
			return false
		}
		ranges, _ = upstreamErrorStatusRangeCache.LoadOrStore(key, parsed)
	}
	for _, r := range ranges.([]operation_setting.StatusCodeRange) {
		if status >= r.Start && status <= r.End {
			return true
		}
	}
	return false
}

// upstreamErrorCodeCandidates 收集可用于匹配的 code / type：网关 ErrorCode、上游 OpenAI 错误体的 type 与 code、Claude 错误体的 type
func upstreamErrorCodeCandidates(err *types.NewAPIError) []string {
	candidates := make([]string, 0, 4)
	add := func(value string) {
		value = strings.ToLower(strings.TrimSpace(value))
		if value == "" || value == "<nil>" || slices.Contains(candidates, value) {
			return
		}
		candidates = append(candidates, value)
	}
	add(string(err.GetErrorCode()))
	switch relayError := err.RelayError.(type) {
	case types.OpenAIError:
		add(relayError.Type)
		switch code := relayError.Code.(type) {
		case nil:
		case string:
			add(code)
		case float64:
			add(strconv.FormatFloat(code, 'f', -1, 64))
		default:
			add(fmt.Sprintf("%v", code))
		}
	case types.ClaudeError:
		add(relayError.Type)
	}
	return candidates
}

// upstreamErrorRetryAfterSeconds 兜底 429 / 5xx 时给客户端的保守重试间隔
const upstreamErrorRetryAfterSeconds = 2

// ApplyUpstreamErrorFallback 在写响应前把动作为 fallback 的上游错误换成统一错误体（含 request id）。
// 只在最终出口调用一次：退款、插件上报、错误日志都已基于原始错误完成。
// 不改写的情况：无分类 / observe 模式 / 动作是 passthrough / 最终错误已被本地错误替换（如无可用渠道）。
func ApplyUpstreamErrorFallback(c *gin.Context, format types.RelayFormat, err *types.NewAPIError, requestID string) *types.NewAPIError {
	verdict, ok := UpstreamErrorVerdictOf(c)
	if !ok || err == nil || !verdict.Enforce || verdict.Action.Response != operation_setting.UpstreamErrorResponseFallback {
		return err
	}
	if source := RelayErrorSource(err); source != operation_setting.UpstreamErrorSourceUpstream && source != operation_setting.UpstreamErrorSourceTransport {
		return err
	}
	status := verdict.Action.FallbackStatus
	if status == 0 {
		status = err.StatusCode
	}
	message := common.MessageWithRequestId(i18n.T(c, upstreamErrorFallbackMessageKey(verdict.Category)), requestID)
	if (status == http.StatusTooManyRequests || status >= 500) && c.Writer != nil && !c.Writer.Written() {
		retryAfter := upstreamErrorRetryAfterSeconds
		// 渠道在冷却中时按剩余冷却时间给，客户端不必在冷却期内反复撞
		if remaining := model.ChannelCooldownRemaining(verdict.ChannelID); remaining > 0 {
			retryAfter = max(retryAfter, int((remaining+time.Second-1)/time.Second))
		}
		c.Header("Retry-After", strconv.Itoa(retryAfter))
	}
	options := []types.NewAPIErrorOptions{types.ErrOptionWithSkipRetry(), types.ErrOptionWithNoRecordErrorLog()}
	openaiType, claudeType, code := upstreamErrorFallbackTypes(verdict.Category)
	if format == types.RelayFormatClaude {
		return types.WithClaudeError(types.ClaudeError{Type: claudeType, Message: message}, status, options...)
	}
	return types.WithOpenAIError(types.OpenAIError{Message: message, Type: openaiType, Code: code}, status, options...)
}

func upstreamErrorFallbackMessageKey(category operation_setting.UpstreamErrorCategory) string {
	switch category {
	case operation_setting.UpstreamErrorRateLimit:
		return i18n.MsgUpstreamErrorRateLimited
	case operation_setting.UpstreamErrorContentPolicy:
		return i18n.MsgUpstreamErrorContentPolicy
	case operation_setting.UpstreamErrorClientError:
		return i18n.MsgUpstreamErrorClientError
	default:
		return i18n.MsgUpstreamErrorProviderFault
	}
}

// upstreamErrorFallbackTypes 返回兜底错误体的 OpenAI type、Claude type 与网关自己的 code（SDK 按标准 type 处理）
func upstreamErrorFallbackTypes(category operation_setting.UpstreamErrorCategory) (openaiType, claudeType, code string) {
	switch category {
	case operation_setting.UpstreamErrorRateLimit:
		return "rate_limit_error", "rate_limit_error", "upstream_rate_limited"
	case operation_setting.UpstreamErrorContentPolicy:
		return "invalid_request_error", "invalid_request_error", "upstream_content_policy"
	case operation_setting.UpstreamErrorClientError:
		return "invalid_request_error", "invalid_request_error", "upstream_client_error"
	default:
		return "server_error", "api_error", "upstream_provider_fault"
	}
}

// RecordUpstreamErrorCooldown 把一次 provider_fault / unknown 失败计入渠道冷却；达阈值时记健康事件并通知 Root
func RecordUpstreamErrorCooldown(c *gin.Context, channelID int, err *types.NewAPIError) {
	verdict, ok := UpstreamErrorVerdictOf(c)
	if !ok {
		return
	}
	recordUpstreamErrorCooldown(model.CurrentUpstreamErrorPolicy(), verdict, channelID, err)
}

func recordUpstreamErrorCooldown(setting *operation_setting.UpstreamErrorSetting, verdict UpstreamErrorVerdict, channelID int, err *types.NewAPIError) {
	if setting == nil || !setting.CooldownEnabled || !verdict.Enforce || !verdict.Cooldown || channelID <= 0 || err == nil {
		return
	}
	if verdict.Category != operation_setting.UpstreamErrorProviderFault && verdict.Category != operation_setting.UpstreamErrorUnknown {
		return
	}
	window := time.Duration(setting.CooldownWindowSeconds) * time.Second
	cooldown := time.Duration(setting.CooldownMinutes) * time.Minute
	count, entered, until := model.RecordChannelCooldownFailure(channelID, setting.CooldownThreshold, window, cooldown)
	if !entered {
		return
	}
	detail := fmt.Sprintf("%d provider faults within %ds, cooling down until %s; last: HTTP %d %s",
		count, setting.CooldownWindowSeconds, until.Format(time.RFC3339), err.StatusCode, common.LocalLogPreview(err.MaskSensitiveError()))
	common.SysLog(common.LogText("channel #%d: %d provider faults within %d seconds, cooling down for %d minutes", channelID, count, setting.CooldownWindowSeconds, setting.CooldownMinutes))
	recordHealthEvent(channelID, model.ChannelHealthDimensionInference, model.ChannelHealthEventCooldownStarted, model.ChannelHealthSourceRelay, detail)
	name := strconv.Itoa(channelID)
	if channel, cacheErr := model.CacheGetChannel(channelID); cacheErr == nil && channel != nil {
		name = channel.Name
	}
	NotifyRootUser(fmt.Sprintf("channel_cooldown_%d", channelID),
		fmt.Sprintf("渠道「%s」（#%d）已进入冷却", name, channelID),
		fmt.Sprintf("%d 秒内 %d 次供应商故障，冷却 %d 分钟后自动回池。最后一次：HTTP %d %s", setting.CooldownWindowSeconds, count, setting.CooldownMinutes, err.StatusCode, common.LocalLogPreview(err.MaskSensitiveError())))
}

// RecordUpstreamErrorCooldownSuccess relay 成功后清零该渠道在本实例的失败计数
func RecordUpstreamErrorCooldownSuccess(channelID int) {
	model.ClearChannelCooldownFailures(channelID)
}

// recordUpstreamErrorCooldownBypass 候选全在冷却中被软排除回退时记一条事件（限频在 model 层）
func recordUpstreamErrorCooldownBypass(channelIDs []int) {
	for _, channelID := range channelIDs {
		recordHealthEvent(channelID, model.ChannelHealthDimensionInference, model.ChannelHealthEventCooldownBypassed, model.ChannelHealthSourceRelay,
			fmt.Sprintf("all candidates cooling down, dispatched anyway: %v", channelIDs))
	}
}

func init() {
	model.ChannelCooldownBypassHook = recordUpstreamErrorCooldownBypass
}

// upstreamErrorCategoryOf 给 PolicyEvent 用：无分类时返回空串（omitempty）
func upstreamErrorCategoryOf(c *gin.Context) string {
	verdict, ok := UpstreamErrorVerdictOf(c)
	if !ok {
		return ""
	}
	return string(verdict.Category)
}
