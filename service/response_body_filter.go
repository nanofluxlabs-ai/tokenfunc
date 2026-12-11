package service

import (
	"bytes"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/setting/response_body_setting"

	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

// ResponseBodyFilter 描述一次请求的响应体过滤参数（tokenfunc 二开）。
// 规则来自 response_body_setting，OriginModel / RequestID 来自请求上下文。
type ResponseBodyFilter struct {
	StripRules   [][]string
	OriginModel  string
	RequestID    string
	RestoreModel bool
	ReplaceID    bool
}

// responseModelPaths 各协议响应里承载模型名的位置：OpenAI / Claude 顶层、Claude 流 message_start、
// Responses 流事件、Realtime 会话事件、Gemini。
var responseModelPaths = []string{"model", "message.model", "response.model", "session.model", "modelVersion"}

// maxResponseBodyFilterDepth 遍历深度上限，防止病态嵌套拖慢写出
const maxResponseBodyFilterDepth = 32

// NewResponseBodyFilter 按当前请求策略构造过滤器；总闸关闭或没有任何规则时返回 nil。
// HTTP（JSON / SSE）与 WebSocket 共用这一套规则。
func NewResponseBodyFilter(originModel, requestID string) *ResponseBodyFilter {
	current := response_body_setting.Current()
	if !current.FilterEnabled {
		return nil
	}
	filter := &ResponseBodyFilter{
		StripRules:   response_body_setting.StripRules(),
		OriginModel:  originModel,
		RequestID:    requestID,
		RestoreModel: current.RestoreModelName,
		ReplaceID:    current.ReplaceResponseID,
	}
	if !filter.Active() {
		return nil
	}
	return filter
}

// Active 是否有任何需要处理的规则。
func (f *ResponseBodyFilter) Active() bool {
	return len(f.StripRules) > 0 || (f.RestoreModel && f.OriginModel != "") || (f.ReplaceID && f.RequestID != "")
}

// Apply 对一个 JSON 文档执行剥离 / 改写；过滤器为 nil、不是合法 JSON 或没有命中时原样返回。
func (f *ResponseBodyFilter) Apply(body []byte) []byte {
	if f == nil {
		return body
	}
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 || (trimmed[0] != '{' && trimmed[0] != '[') || !gjson.ValidBytes(trimmed) {
		return body
	}
	out := trimmed
	changed := false

	if rules := f.candidateRules(out); len(rules) > 0 {
		var paths []string
		collectResponseBodyStripPaths(gjson.ParseBytes(out), nil, rules, &paths)
		// 倒序删除：同一数组里靠后的元素先删，前面的下标不会错位
		for i := len(paths) - 1; i >= 0; i-- {
			if next, err := sjson.DeleteBytes(out, paths[i]); err == nil {
				out = next
				changed = true
			}
		}
	}

	if f.RestoreModel && f.OriginModel != "" && bytes.Contains(out, []byte(`"model`)) {
		for _, path := range responseModelPaths {
			value := gjson.GetBytes(out, path)
			if value.Type != gjson.String || value.Str == f.OriginModel {
				continue
			}
			if next, err := sjson.SetBytes(out, path, f.OriginModel); err == nil {
				out = next
				changed = true
			}
		}
	}

	if f.ReplaceID && f.RequestID != "" {
		if next, ok := f.replaceResponseID(out); ok {
			out = next
			changed = true
		}
	}

	if !changed {
		return body
	}
	return out
}

// candidateRules 用每条规则最后一个具体字段名做字节预筛，文档里不出现该字段名的规则直接跳过。
func (f *ResponseBodyFilter) candidateRules(body []byte) [][]string {
	var rules [][]string
	for _, rule := range f.StripRules {
		needle := ""
		for i := len(rule) - 1; i >= 0; i-- {
			if rule[i] != "*" && rule[i] != "**" {
				needle = rule[i]
				break
			}
		}
		if needle == "" || bytes.Contains(body, []byte(strconv.Quote(needle))) {
			rules = append(rules, rule)
		}
	}
	return rules
}

// replaceResponseID 只替换 chat completions 与 Claude messages 的 id；Responses API 的 id 会被
// previous_response_id 回传给上游，替换会破坏多轮，故不处理。
func (f *ResponseBodyFilter) replaceResponseID(body []byte) ([]byte, bool) {
	object := gjson.GetBytes(body, "object").String()
	eventType := gjson.GetBytes(body, "type").String()
	var path, id string
	switch {
	case strings.HasPrefix(object, "chat.completion") || object == "text_completion":
		path, id = "id", "chatcmpl-"+f.RequestID
	case eventType == "message":
		path, id = "id", "msg_"+f.RequestID
	case eventType == "message_start":
		path, id = "message.id", "msg_"+f.RequestID
	default:
		return body, false
	}
	value := gjson.GetBytes(body, path)
	if value.Type != gjson.String || value.Str == id {
		return body, false
	}
	next, err := sjson.SetBytes(body, path, id)
	if err != nil {
		return body, false
	}
	return next, true
}

// collectResponseBodyStripPaths 深度优先收集命中规则的 sjson 路径；命中的节点不再向下遍历。
func collectResponseBodyStripPaths(node gjson.Result, keys []string, rules [][]string, paths *[]string) {
	if len(keys) >= maxResponseBodyFilterDepth || (!node.IsObject() && !node.IsArray()) {
		return
	}
	isArray := node.IsArray()
	position := 0
	node.ForEach(func(key, value gjson.Result) bool {
		name := key.String()
		if isArray {
			// gjson 遍历数组时 key 为空，按位置补下标
			name = strconv.Itoa(position)
			position++
		}
		childKeys := append(keys[:len(keys):len(keys)], name)
		for _, rule := range rules {
			if matchResponseBodyPath(rule, childKeys) {
				*paths = append(*paths, sjsonPath(childKeys))
				return true
			}
		}
		collectResponseBodyStripPaths(value, childKeys, rules, paths)
		return true
	})
}

// matchResponseBodyPath 路径段匹配：* 匹配一段，** 匹配零到多段，其余大小写敏感精确匹配。
func matchResponseBodyPath(rule []string, keys []string) bool {
	if len(rule) == 0 {
		return len(keys) == 0
	}
	if rule[0] == "**" {
		for skip := 0; skip <= len(keys); skip++ {
			if matchResponseBodyPath(rule[1:], keys[skip:]) {
				return true
			}
		}
		return false
	}
	if len(keys) == 0 {
		return false
	}
	if rule[0] != "*" && rule[0] != keys[0] {
		return false
	}
	return matchResponseBodyPath(rule[1:], keys[1:])
}

// sjsonPath 把字段段拼成 sjson 路径，转义路径语法里的特殊字符。
func sjsonPath(keys []string) string {
	var builder strings.Builder
	for i, key := range keys {
		if i > 0 {
			builder.WriteByte('.')
		}
		for _, r := range key {
			switch r {
			case '.', '*', '?', '|', '#', '@', '\\', '!', '=', '<', '>', '%', ':':
				builder.WriteByte('\\')
			}
			builder.WriteRune(r)
		}
	}
	return builder.String()
}
