// Package response_header_setting 维护上游响应头默认放行名单（tokenfunc 二开）。
//
// 名单之外的上游响应头默认不透给客户端，渠道的 response_header_override 可以在此基础上放行 / 删除 / 改写。
// 名单作为请求策略选项（系统设置 → 请求处理）由管理员维护，这里只保存文本与解析结果。
package response_header_setting

import (
	"strings"
	"sync/atomic"

	"github.com/QuantumNous/new-api/setting/config"
)

const (
	OptionKeyFilterEnabled    = "response_header_setting.filter_enabled"
	OptionKeyDefaultAllowlist = "response_header_setting.default_allowlist"
)

// OptionKeys 请求策略接口放行的本模块选项
var OptionKeys = []string{OptionKeyFilterEnabled, OptionKeyDefaultAllowlist}

// DefaultAllowlist 出厂名单：只含与内容本身有关的 HTTP 标准头，外加 Codex CLI 依赖的两个流式头。
var DefaultAllowlist = []string{
	"Content-Type",
	"Content-Encoding",
	"Content-Language",
	"Content-Disposition",
	"Content-Range",
	"Accept-Ranges",
	"Cache-Control",
	"Expires",
	"Pragma",
	"ETag",
	"Last-Modified",
	"Retry-After",
	"Vary",
	"X-Reasoning-Included",
	"X-Codex-Turn-State",
}

type ResponseHeaderSetting struct {
	// FilterEnabled 总闸：关闭后不再按名单过滤，上游响应头全部透给客户端（渠道规则仍生效）
	FilterEnabled bool `json:"filter_enabled"`
	// DefaultAllowlist 一行一个头名，也接受逗号分隔；大小写不敏感
	DefaultAllowlist string `json:"default_allowlist"`
}

var setting = ResponseHeaderSetting{FilterEnabled: true, DefaultAllowlist: DefaultAllowlistText()}

// FilterEnabled 名单过滤是否启用。
func FilterEnabled() bool {
	return setting.FilterEnabled
}

type parsedAllowlist struct {
	text string
	set  map[string]struct{}
}

var cached atomic.Pointer[parsedAllowlist]

func init() {
	config.GlobalConfig.Register("response_header_setting", &setting)
}

// SettingForTest 暴露内部设置供测试直接改写（生产代码只读 getter）。
func SettingForTest() *ResponseHeaderSetting {
	return &setting
}

// DefaultAllowlistText 出厂名单的文本形式（一行一个），供请求策略默认值与前端「恢复默认」使用。
func DefaultAllowlistText() string {
	return strings.Join(DefaultAllowlist, "\n")
}

// AllowlistSet 返回当前名单的小写集合；文本未变时复用上次解析结果。
func AllowlistSet() map[string]struct{} {
	text := setting.DefaultAllowlist
	if parsed := cached.Load(); parsed != nil && parsed.text == text {
		return parsed.set
	}
	parsed := &parsedAllowlist{text: text, set: ParseAllowlist(text)}
	cached.Store(parsed)
	return parsed.set
}

// ParseAllowlist 把名单文本解析成小写头名集合：按换行与逗号切分，去空白，忽略空项。
func ParseAllowlist(text string) map[string]struct{} {
	set := make(map[string]struct{})
	for line := range strings.SplitSeq(text, "\n") {
		for item := range strings.SplitSeq(line, ",") {
			name := strings.ToLower(strings.TrimSpace(item))
			if name != "" {
				set[name] = struct{}{}
			}
		}
	}
	return set
}
