// Package response_body_setting 维护写回客户端的响应体过滤规则（tokenfunc 二开）。
//
// 响应体默认放行，只剥离名单里的字段：厂商扩展里有大量功能字段（思考内容、缓存计数等），
// 默认收口会悄悄弄坏客户功能；名单用来去掉网关内部状态、进货成本与上游基础设施信息。
// 设置作为请求策略选项（系统设置 → 请求处理 → 响应头与响应体）由管理员维护。
package response_body_setting

import (
	"strings"
	"sync/atomic"

	"github.com/QuantumNous/new-api/setting/config"
)

const (
	OptionKeyFilterEnabled     = "response_body_setting.filter_enabled"
	OptionKeyStripFields       = "response_body_setting.strip_fields"
	OptionKeyRestoreModelName  = "response_body_setting.restore_model_name"
	OptionKeyReplaceResponseID = "response_body_setting.replace_response_id"
)

// OptionKeys 请求策略接口放行的本模块选项
var OptionKeys = []string{OptionKeyFilterEnabled, OptionKeyStripFields, OptionKeyRestoreModelName, OptionKeyReplaceResponseID}

// DefaultStripFields 出厂剥离名单：前三项是 new-api 结算用的内部字段，其余是上游私有扩展。
var DefaultStripFields = []string{
	"**.billing_usage",
	"**.usage_semantic",
	"**.usage_source",
	"**.usage.cost",
	"routing",
	"**.usage.latency_checkpoint",
}

type ResponseBodySetting struct {
	// FilterEnabled 总闸：关闭后响应体原样写回
	FilterEnabled bool `json:"filter_enabled"`
	// StripFields 一行一条 JSON 路径：段间用点分隔，* 匹配一段，** 匹配任意层
	StripFields string `json:"strip_fields"`
	// RestoreModelName 把响应里的 model 改回客户请求的模型名，避免模型映射后的上游名外泄
	RestoreModelName bool `json:"restore_model_name"`
	// ReplaceResponseID 把 chat / messages 响应的 id 换成网关生成的（基于网关 request id）
	ReplaceResponseID bool `json:"replace_response_id"`
}

var setting = ResponseBodySetting{
	FilterEnabled:     true,
	StripFields:       DefaultStripFieldsText(),
	RestoreModelName:  true,
	ReplaceResponseID: false,
}

func init() {
	config.GlobalConfig.Register("response_body_setting", &setting)
}

// Current 返回当前设置的副本。
func Current() ResponseBodySetting {
	return setting
}

// SettingForTest 暴露内部设置供测试直接改写（生产代码只读 Current）。
func SettingForTest() *ResponseBodySetting {
	return &setting
}

// DefaultStripFieldsText 出厂名单的文本形式（一行一条），供请求策略默认值与前端「恢复默认」使用。
func DefaultStripFieldsText() string {
	return strings.Join(DefaultStripFields, "\n")
}

type parsedStripFields struct {
	text  string
	rules [][]string
}

var cached atomic.Pointer[parsedStripFields]

// StripRules 返回当前名单解析出的路径段；文本未变时复用上次解析结果。
func StripRules() [][]string {
	text := setting.StripFields
	if parsed := cached.Load(); parsed != nil && parsed.text == text {
		return parsed.rules
	}
	parsed := &parsedStripFields{text: text, rules: ParseStripFields(text)}
	cached.Store(parsed)
	return parsed.rules
}

// ParseStripFields 按换行切分名单，每条按点切成路径段；忽略空行、# 开头的注释与含空段的路径。
func ParseStripFields(text string) [][]string {
	var rules [][]string
	for line := range strings.SplitSeq(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		segments := strings.Split(line, ".")
		valid := true
		for i, segment := range segments {
			segments[i] = strings.TrimSpace(segment)
			if segments[i] == "" {
				valid = false
				break
			}
		}
		if valid {
			rules = append(rules, segments)
		}
	}
	return rules
}
