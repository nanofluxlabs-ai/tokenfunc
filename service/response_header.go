package service

import (
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"sync"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"

	"github.com/gin-gonic/gin"
)

// 上游响应头回写客户端的统一入口。
//
// 默认 fail-closed：只放行与内容本身有关的标准头，供应商自带的
// X-Vendor-Request-Id / x-envoy-* 一类一律丢弃，避免暴露上游。
// 渠道的 response_header_override 可以在此基础上放行、删除或改写：
//
//	{"X-Request-Id": true}                  放行上游该头
//	{"re:^anthropic-ratelimit-.*$": true}   正则放行（不区分大小写）
//	{"*": true}                             全部放行
//	{"Cache-Control": false}                删除（默认名单内的头也可删）
//	{"X-Request-Id": "{request_id}"}        改写 / 新增，占位符见 expandResponseHeaderValue
//
// 精确头名优先于正则，正则优先于 *。Content-Length 单独管理，
// X-TokenFunc-Request-Id 只捕获进上下文不透出，两者不受规则影响。
var upstreamResponseHeaderAllowlist = map[string]struct{}{
	"content-type":        {},
	"content-encoding":    {},
	"content-language":    {},
	"content-disposition": {},
	"content-range":       {},
	"accept-ranges":       {},
	"cache-control":       {},
	"expires":             {},
	"pragma":              {},
	"etag":                {},
	"last-modified":       {},
	"retry-after":         {},
	"vary":                {},
	// Codex CLI 依赖的两个流式响应头
	"x-reasoning-included": {},
	"x-codex-turn-state":   {},
}

const (
	responseHeaderRuleAllKey        = "*"
	responseHeaderRuleRegexPrefix   = "re:"
	responseHeaderRuleRegexPrefixV2 = "regex:"
	responseHeaderPlaceholderValue  = "{upstream}"
	responseHeaderPlaceholderReqID  = "{request_id}"
)

var responseHeaderRegexCache sync.Map

type responseHeaderAction struct {
	allow   bool
	rewrite *string
}

type responseHeaderRegexRule struct {
	pattern *regexp.Regexp
	action  responseHeaderAction
}

type responseHeaderRules struct {
	exact    map[string]responseHeaderAction
	regex    []responseHeaderRegexRule
	wildcard *responseHeaderAction
}

// CopyUpstreamResponseHeaders 把上游响应头按默认名单与当前渠道的
// response_header_override 规则写进客户端响应。
func CopyUpstreamResponseHeaders(c *gin.Context, src http.Header) {
	if c == nil || c.Writer == nil || src == nil {
		return
	}
	rules := parseResponseHeaderRules(common.GetContextKeyStringMap(c, constant.ContextKeyChannelResponseHeaderOverride))
	dst := c.Writer.Header()
	requestID := c.GetString(common.RequestIdKey)

	for name, values := range src {
		lower := strings.ToLower(name)
		if lower == "content-length" {
			continue
		}
		if strings.EqualFold(name, common.RequestIdKey) {
			if len(values) > 0 {
				c.Set(common.UpstreamRequestIdKey, values[0])
			}
			continue
		}
		action, matched := rules.lookup(name, lower)
		if !matched {
			_, action.allow = upstreamResponseHeaderAllowlist[lower]
		}
		if !action.allow {
			continue
		}
		if action.rewrite != nil {
			upstreamValue := ""
			if len(values) > 0 {
				upstreamValue = values[0]
			}
			dst.Set(name, expandResponseHeaderValue(*action.rewrite, upstreamValue, requestID))
			continue
		}
		dst.Del(name)
		for _, value := range values {
			dst.Add(name, value)
		}
	}

	// 改写规则命中的头上游没给时，按新增处理
	for lower, action := range rules.exact {
		if action.rewrite == nil || src.Get(lower) != "" {
			continue
		}
		dst.Set(http.CanonicalHeaderKey(lower), expandResponseHeaderValue(*action.rewrite, "", requestID))
	}
}

func (r responseHeaderRules) lookup(name, lower string) (responseHeaderAction, bool) {
	if action, ok := r.exact[lower]; ok {
		return action, true
	}
	for _, rule := range r.regex {
		if rule.pattern.MatchString(name) {
			return rule.action, true
		}
	}
	if r.wildcard != nil {
		return *r.wildcard, true
	}
	return responseHeaderAction{}, false
}

func parseResponseHeaderRules(source map[string]any) responseHeaderRules {
	rules := responseHeaderRules{exact: map[string]responseHeaderAction{}}
	for rawKey, rawValue := range source {
		trimmedKey := strings.TrimSpace(rawKey)
		key := strings.ToLower(trimmedKey)
		if key == "" {
			continue
		}
		action := responseHeaderActionFromValue(rawValue)
		if key == responseHeaderRuleAllKey {
			action.rewrite = nil
			rules.wildcard = &action
			continue
		}
		// 前缀是 ASCII，小写判断后按同样长度从原始 key 截出正则，保留正则本身的大小写
		prefixLen := 0
		if strings.HasPrefix(key, responseHeaderRuleRegexPrefix) {
			prefixLen = len(responseHeaderRuleRegexPrefix)
		} else if strings.HasPrefix(key, responseHeaderRuleRegexPrefixV2) {
			prefixLen = len(responseHeaderRuleRegexPrefixV2)
		}
		if prefixLen == 0 {
			rules.exact[key] = action
			continue
		}
		compiled, err := responseHeaderRegex(strings.TrimSpace(trimmedKey[prefixLen:]))
		if err != nil {
			common.SysLog(common.LogText("invalid response header override pattern %q: %v", rawKey, err))
			continue
		}
		action.rewrite = nil
		rules.regex = append(rules.regex, responseHeaderRegexRule{pattern: compiled, action: action})
	}
	return rules
}

// 规则值：true 放行、false / null / 空串删除、字符串改写（非空）。
func responseHeaderActionFromValue(value any) responseHeaderAction {
	switch v := value.(type) {
	case nil:
		return responseHeaderAction{}
	case bool:
		return responseHeaderAction{allow: v}
	case string:
		trimmed := strings.TrimSpace(v)
		if trimmed == "" {
			return responseHeaderAction{}
		}
		return responseHeaderAction{allow: true, rewrite: &trimmed}
	default:
		text := fmt.Sprintf("%v", v)
		return responseHeaderAction{allow: true, rewrite: &text}
	}
}

func responseHeaderRegex(pattern string) (*regexp.Regexp, error) {
	if pattern == "" {
		return nil, fmt.Errorf("pattern is empty")
	}
	if cached, ok := responseHeaderRegexCache.Load(pattern); ok {
		return cached.(*regexp.Regexp), nil
	}
	compiled, err := regexp.Compile("(?i)" + pattern)
	if err != nil {
		return nil, err
	}
	actual, _ := responseHeaderRegexCache.LoadOrStore(pattern, compiled)
	return actual.(*regexp.Regexp), nil
}

func expandResponseHeaderValue(template, upstreamValue, requestID string) string {
	replacer := strings.NewReplacer(
		responseHeaderPlaceholderValue, upstreamValue,
		responseHeaderPlaceholderReqID, requestID,
	)
	return replacer.Replace(template)
}
