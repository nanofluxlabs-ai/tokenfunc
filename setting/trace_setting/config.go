// Package trace_setting 维护上下游调用追踪与排障的配置（tokenfunc 二开）。
//
// 三层能力：L1 元信息（上游请求 ID、头部元信息，写 logs 表 admin_info）、L2 骨架（请求与响应形态，写系统日志）、
// L3 抓包任务（受控抓取原文，写系统日志）。设置作为请求策略选项由管理员维护，设计见 docs/tokenfunc/request-tracing.md。
package trace_setting

import (
	"fmt"
	"strings"
	"sync/atomic"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/config"
)

const (
	OptionKeyUpstreamRequestIDHeaders        = "trace_setting.upstream_request_id_headers"
	OptionKeyRequestHeaderAllowlist          = "trace_setting.request_header_allowlist"
	OptionKeyUpstreamResponseHeaderAllowlist = "trace_setting.upstream_response_header_allowlist"
	OptionKeyRecordUpstreamHeaderNames       = "trace_setting.record_upstream_header_names"
	OptionKeySkeletonMode                    = "trace_setting.skeleton_mode"
)

// 骨架档位：关 / 仅报错尝试 / 全部尝试
const (
	SkeletonModeOff    = "off"
	SkeletonModeErrors = "errors"
	SkeletonModeAll    = "all"
)

// OptionKeys 请求策略接口放行的本模块选项
var OptionKeys = []string{
	OptionKeyUpstreamRequestIDHeaders,
	OptionKeyRequestHeaderAllowlist,
	OptionKeyUpstreamResponseHeaderAllowlist,
	OptionKeyRecordUpstreamHeaderNames,
	OptionKeySkeletonMode,
	OptionKeyDebugCaptures,
}

// DefaultUpstreamRequestIDHeaders 出厂的上游请求 ID 头名，按顺序取第一个非空值。
// X-Oneapi-Request-Id 是 new-api / one-api 系中转站的请求 ID 头；X-Request-Id 可能来自供应商前置的 nginx，
// 未必是供应商能查的 ID，所以排在后面。Cf-Ray 是 CF 边缘节点 ID，不放进默认列表。
var DefaultUpstreamRequestIDHeaders = []string{"X-Oneapi-Request-Id", "X-Request-Id", "Request-Id", "X-Trace-Id"}

// DefaultRequestHeaderAllowlist 出厂记录值的下游请求头：客户端身份与协议版本，排查兼容问题最常用。
var DefaultRequestHeaderAllowlist = []string{"User-Agent", "Anthropic-Beta", "Anthropic-Version", "OpenAI-Beta", "X-Stainless-*"}

// credentialHeaders 已知的凭据类头（精确名）
var credentialHeaders = map[string]struct{}{
	"authorization":       {},
	"proxy-authorization": {},
	"x-api-key":           {},
	"api-key":             {},
	"x-goog-api-key":      {},
	"cookie":              {},
	"set-cookie":          {},
}

// credentialHeaderKeywords 头名包含这些片段即视为凭据：渠道 header_override 常把供应商密钥放在
// 自定义头里（Ocp-Apim-Subscription-Key、X-Auth-Token、x-access-token 等），宁可多遮也不能漏
var credentialHeaderKeywords = []string{"auth", "token", "key", "secret", "sign", "session", "cookie", "password", "credential", "ticket"}

// MaxUpstreamRequestIDLength logs.upstream_request_id 是 varchar(128)，超长会导致整条日志写入失败
const MaxUpstreamRequestIDLength = 128

type TraceSetting struct {
	// UpstreamRequestIDHeaders 提取上游请求 ID 的头名，一行一个（也接受逗号），按顺序取第一个非空值
	UpstreamRequestIDHeaders string `json:"upstream_request_id_headers"`
	// RequestHeaderAllowlist 记录值的下游请求头，支持 X-Foo-* 后缀通配
	RequestHeaderAllowlist string `json:"request_header_allowlist"`
	// UpstreamResponseHeaderAllowlist 记录值的上游响应头，支持后缀通配
	UpstreamResponseHeaderAllowlist string `json:"upstream_response_header_allowlist"`
	// RecordUpstreamHeaderNames 记录上游响应头的名字（不含值），用来发现上游的请求 ID 头名
	RecordUpstreamHeaderNames bool `json:"record_upstream_header_names"`
	// SkeletonMode L2 骨架档位：off / errors / all。骨架只记请求与响应的形态（参数、结构、长度），不含任何原文
	SkeletonMode string `json:"skeleton_mode"`
	// DebugCaptures L3 抓包任务（JSON 数组，见 DebugCapture）
	DebugCaptures string `json:"debug_captures"`
}

var setting = TraceSetting{
	UpstreamRequestIDHeaders:        strings.Join(DefaultUpstreamRequestIDHeaders, "\n"),
	RequestHeaderAllowlist:          strings.Join(DefaultRequestHeaderAllowlist, "\n"),
	UpstreamResponseHeaderAllowlist: "",
	RecordUpstreamHeaderNames:       true,
	SkeletonMode:                    SkeletonModeErrors,
	DebugCaptures:                   "[]",
}

func init() {
	config.GlobalConfig.Register("trace_setting", &setting)
}

// Current 返回当前设置的副本。
func Current() TraceSetting {
	return setting
}

// SettingForTest 暴露内部设置供测试直接改写（生产代码只读 Current）。
func SettingForTest() *TraceSetting {
	return &setting
}

// IsCredentialHeader 判断头名（不区分大小写）是否属于只记「存在」的凭据类头：精确名单 + 关键词启发式。
// 令牌身份已由 token_id 标识，凭据原文没有排查价值，落盘只会扩大泄露面。
func IsCredentialHeader(name string) bool {
	lower := strings.ToLower(name)
	if _, ok := credentialHeaders[lower]; ok {
		return true
	}
	// 限流头（x-ratelimit-remaining-tokens、anthropic-ratelimit-tokens-remaining 等）含 token 字样但不是凭据，
	// 是排障最常用的值，关键词规则对它们豁免（精确凭据名单仍然生效）
	if strings.Contains(lower, "ratelimit") || strings.Contains(lower, "rate-limit") {
		return false
	}
	for _, keyword := range credentialHeaderKeywords {
		if strings.Contains(lower, keyword) {
			return true
		}
	}
	return false
}

// HeaderMatcher 头名匹配器：精确名与 X-Foo-* 形式的前缀，均为小写。
type HeaderMatcher struct {
	exact    map[string]struct{}
	prefixes []string
}

// Match 判断头名（不区分大小写）是否命中。
func (m HeaderMatcher) Match(name string) bool {
	lower := strings.ToLower(name)
	if _, ok := m.exact[lower]; ok {
		return true
	}
	for _, prefix := range m.prefixes {
		if strings.HasPrefix(lower, prefix) {
			return true
		}
	}
	return false
}

// Empty 名单为空时为 true。
func (m HeaderMatcher) Empty() bool {
	return len(m.exact) == 0 && len(m.prefixes) == 0
}

// ParseHeaderList 按换行与逗号切分头名并校验字符；保留顺序、忽略空项与 # 注释，重复项只保留第一个。
// allowWildcard 为 true 时允许末尾一个 * 表示前缀匹配。
func ParseHeaderList(text string, allowWildcard bool) ([]string, error) {
	var names []string
	seen := make(map[string]struct{})
	for line := range strings.SplitSeq(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		for item := range strings.SplitSeq(line, ",") {
			name := strings.TrimSpace(item)
			if name == "" {
				continue
			}
			check := name
			if allowWildcard {
				check = strings.TrimSuffix(name, "*")
			}
			if check == "" || !isHeaderName(check) {
				return nil, fmt.Errorf("invalid header name: %q", name)
			}
			lower := strings.ToLower(name)
			if _, ok := seen[lower]; ok {
				continue
			}
			seen[lower] = struct{}{}
			names = append(names, name)
		}
	}
	return names, nil
}

// isHeaderName 头名只允许字母、数字与 - _ .（比 RFC token 更严，排除 * 等会与通配混淆的字符）
func isHeaderName(name string) bool {
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
		default:
			return false
		}
	}
	return name != ""
}

func newHeaderMatcher(names []string) HeaderMatcher {
	matcher := HeaderMatcher{exact: make(map[string]struct{})}
	for _, name := range names {
		lower := strings.ToLower(name)
		if prefix, ok := strings.CutSuffix(lower, "*"); ok {
			matcher.prefixes = append(matcher.prefixes, prefix)
			continue
		}
		matcher.exact[lower] = struct{}{}
	}
	return matcher
}

type parsedLists struct {
	idText, reqText, respText string
	idHeaders                 []string
	request, response         HeaderMatcher
}

var cached atomic.Pointer[parsedLists]

func lists() *parsedLists {
	current := setting
	if parsed := cached.Load(); parsed != nil && parsed.idText == current.UpstreamRequestIDHeaders &&
		parsed.reqText == current.RequestHeaderAllowlist && parsed.respText == current.UpstreamResponseHeaderAllowlist {
		return parsed
	}
	// 配置写入前已通过 ValidateOptions，这里解析失败只可能来自测试直接改写，按空名单处理
	idHeaders, _ := ParseHeaderList(current.UpstreamRequestIDHeaders, false)
	reqNames, _ := ParseHeaderList(current.RequestHeaderAllowlist, true)
	respNames, _ := ParseHeaderList(current.UpstreamResponseHeaderAllowlist, true)
	parsed := &parsedLists{
		idText:    current.UpstreamRequestIDHeaders,
		reqText:   current.RequestHeaderAllowlist,
		respText:  current.UpstreamResponseHeaderAllowlist,
		idHeaders: idHeaders,
		request:   newHeaderMatcher(reqNames),
		response:  newHeaderMatcher(respNames),
	}
	cached.Store(parsed)
	return parsed
}

// UpstreamRequestIDHeaders 当前全局的上游请求 ID 头名列表（按优先级）。
func UpstreamRequestIDHeaders() []string {
	return lists().idHeaders
}

// RequestHeaderMatcher 记录值的下游请求头匹配器。
func RequestHeaderMatcher() HeaderMatcher {
	return lists().request
}

// UpstreamResponseHeaderMatcher 记录值的上游响应头匹配器。
func UpstreamResponseHeaderMatcher() HeaderMatcher {
	return lists().response
}

// ValidateOptions 校验请求策略里本模块的选项。只做结构校验、不依赖当前时间：
// 每个实例每次同步配置都会重建快照并调用它，依赖时间的规则一旦失效会让整个快照停在旧值。
func ValidateOptions(raw map[string]string) error {
	if _, err := ParseHeaderList(raw[OptionKeyUpstreamRequestIDHeaders], false); err != nil {
		return fmt.Errorf("%s: %w", OptionKeyUpstreamRequestIDHeaders, err)
	}
	if _, err := ParseHeaderList(raw[OptionKeyRequestHeaderAllowlist], true); err != nil {
		return fmt.Errorf("%s: %w", OptionKeyRequestHeaderAllowlist, err)
	}
	if _, err := ParseHeaderList(raw[OptionKeyUpstreamResponseHeaderAllowlist], true); err != nil {
		return fmt.Errorf("%s: %w", OptionKeyUpstreamResponseHeaderAllowlist, err)
	}
	switch raw[OptionKeyRecordUpstreamHeaderNames] {
	case "true", "false":
	default:
		return fmt.Errorf("invalid boolean: %s", OptionKeyRecordUpstreamHeaderNames)
	}
	if !IsSkeletonMode(raw[OptionKeySkeletonMode]) {
		return fmt.Errorf("invalid skeleton mode: %q", raw[OptionKeySkeletonMode])
	}
	if _, err := ParseDebugCaptures(raw[OptionKeyDebugCaptures]); err != nil {
		return err
	}
	return nil
}

// IsSkeletonMode 判断是否为合法的骨架档位
func IsSkeletonMode(mode string) bool {
	switch mode {
	case SkeletonModeOff, SkeletonModeErrors, SkeletonModeAll:
		return true
	}
	return false
}

// TraceOverride 渠道列 trace_override 的 JSON 结构：出现的字段覆盖全局，缺省继承
type TraceOverride struct {
	// UpstreamRequestIDHeaders 非空时整体替换全局的上游请求 ID 头名列表
	UpstreamRequestIDHeaders []string `json:"upstream_request_id_headers,omitempty"`
	// SkeletonMode 非空时覆盖全局骨架档位
	SkeletonMode string `json:"skeleton_mode,omitempty"`
}

// ParseTraceOverride 解析并校验渠道级覆盖 JSON；空串、null、{} 返回 nil。
func ParseTraceOverride(raw string) (*TraceOverride, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "null" || raw == "{}" {
		return nil, nil
	}
	var override TraceOverride
	if err := common.UnmarshalJsonStr(raw, &override); err != nil {
		return nil, fmt.Errorf("trace override must be a JSON object: %w", err)
	}
	for i, name := range override.UpstreamRequestIDHeaders {
		name = strings.TrimSpace(name)
		if !isHeaderName(name) {
			return nil, fmt.Errorf("invalid header name: %q", override.UpstreamRequestIDHeaders[i])
		}
		override.UpstreamRequestIDHeaders[i] = name
	}
	if override.SkeletonMode != "" && !IsSkeletonMode(override.SkeletonMode) {
		return nil, fmt.Errorf("invalid skeleton mode: %q", override.SkeletonMode)
	}
	return &override, nil
}
