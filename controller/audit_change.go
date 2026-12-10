package controller

// TokenFunc 二开：系统设置 / 分组定价 / 模型定价保存时，把变更前后值写进审计 params。
// 口径：
//   - 敏感 key（密钥、口令）只记「是否设置」，值一律打码；
//   - 两边都是 JSON 对象时只记逐键差异（ModelRatio、分组注册表这类大 JSON 不整份落库）；
//   - 其余记原值，超过上限只记长度与哈希。

import (
	"crypto/sha256"
	"fmt"
	"slices"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
)

const (
	auditValueMaxBytes  = 4096
	auditDiffMaxEntries = 50
	auditRedactedValue  = "[redacted]"
)

// isAuditSensitiveOptionKey 审计里不落值的 option：与 GetOptions 对前端隐藏的后缀一致，再补上小写 token / password
func isAuditSensitiveOptionKey(key string) bool {
	lower := strings.ToLower(key)
	return strings.HasSuffix(key, "Token") ||
		strings.HasSuffix(key, "Secret") ||
		strings.HasSuffix(key, "Key") ||
		strings.HasSuffix(lower, "secret") ||
		strings.HasSuffix(lower, "api_key") ||
		strings.HasSuffix(lower, "private_key") ||
		strings.HasSuffix(lower, "_token") ||
		strings.HasSuffix(lower, "password")
}

// auditOptionChange 一个 option 的变更记录：{key, before, after} 或 {key, diff[, diff_truncated]}
func auditOptionChange(key, before, after string) map[string]any {
	change := map[string]any{"key": key}
	if isAuditSensitiveOptionKey(key) {
		change["before"] = auditRedactedOptionValue(before)
		change["after"] = auditRedactedOptionValue(after)
		return change
	}
	beforeObject, beforeOK := auditJSONObject(before)
	afterObject, afterOK := auditJSONObject(after)
	// 只有一边是对象（如从空串首次写入）也按对象差异记，空串当空对象
	if (beforeOK || before == "") && (afterOK || after == "") && (beforeOK || afterOK) {
		diff, omitted := auditValuesDiff(beforeObject, afterObject)
		change["diff"] = diff
		if omitted > 0 {
			change["diff_truncated"] = omitted
		}
		return change
	}
	change["before"] = auditValueSummary(before)
	change["after"] = auditValueSummary(after)
	return change
}

func auditRedactedOptionValue(value string) string {
	if value == "" {
		return ""
	}
	return auditRedactedValue
}

func auditJSONObject(value string) (map[string]any, bool) {
	trimmed := strings.TrimSpace(value)
	if !strings.HasPrefix(trimmed, "{") {
		return nil, false
	}
	var object map[string]any
	if err := common.UnmarshalJsonStr(trimmed, &object); err != nil || object == nil {
		return nil, false
	}
	return object, true
}

// auditValuesDiff 两个键值表的逐键差异：{key: {from, to}}，按 key 排序取前 auditDiffMaxEntries 个，返回被省略的条数。
// 一侧缺失的键对应值为 nil；值按 JSON 编码比较，避免 float / map 的类型差异误报。
func auditValuesDiff(before, after map[string]any) (map[string]any, int) {
	keys := make(map[string]struct{}, len(before)+len(after))
	for key := range before {
		keys[key] = struct{}{}
	}
	for key := range after {
		keys[key] = struct{}{}
	}
	changed := make([]string, 0, len(keys))
	for key := range keys {
		if auditEncodedValue(before[key]) != auditEncodedValue(after[key]) {
			changed = append(changed, key)
		}
	}
	slices.Sort(changed)
	omitted := 0
	if len(changed) > auditDiffMaxEntries {
		omitted = len(changed) - auditDiffMaxEntries
		changed = changed[:auditDiffMaxEntries]
	}
	diff := make(map[string]any, len(changed))
	for _, key := range changed {
		diff[key] = map[string]any{"from": before[key], "to": after[key]}
	}
	return diff, omitted
}

func auditEncodedValue(value any) string {
	if value == nil {
		return ""
	}
	encoded, err := common.Marshal(value)
	if err != nil {
		return fmt.Sprintf("%v", value)
	}
	return string(encoded)
}

// auditValueSummary 原值；超过 auditValueMaxBytes 只记长度与哈希前缀
func auditValueSummary(value string) string {
	if len(value) <= auditValueMaxBytes {
		return value
	}
	digest := sha256.Sum256([]byte(value))
	return fmt.Sprintf("[%d bytes, sha256 %x]", len(value), digest[:6])
}

// auditOptionChanges 一批 option 的变更记录，before 取保存前的内存快照，after 取保存后的内存值；按 key 排序
func auditOptionChanges(before map[string]string) []map[string]any {
	keys := make([]string, 0, len(before))
	for key := range before {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	changes := make([]map[string]any, 0, len(keys))
	for _, key := range keys {
		changes = append(changes, auditOptionChange(key, before[key], currentOptionValue(key)))
	}
	return changes
}

// snapshotOptionValues 保存前抓一份这些 key 的内存值，作为审计里的 before
func snapshotOptionValues(keys []string) map[string]string {
	common.OptionMapRWMutex.RLock()
	defer common.OptionMapRWMutex.RUnlock()
	snapshot := make(map[string]string, len(keys))
	for _, key := range keys {
		snapshot[key] = common.OptionMap[key]
	}
	return snapshot
}

func currentOptionValue(key string) string {
	common.OptionMapRWMutex.RLock()
	defer common.OptionMapRWMutex.RUnlock()
	return common.OptionMap[key]
}

// auditModelPricingChanges 每个模型已配置定价的逐键差异：[{model, diff}]，没变化的模型也保留一条空 diff，便于对照提交列表
func auditModelPricingChanges(before, after *model.ModelPricingSnapshot) []map[string]any {
	previous := make(map[string]model.PricingValues)
	if before != nil {
		for _, entry := range before.Entries {
			previous[entry.ModelName] = entry.Configured
		}
	}
	if after == nil {
		return nil
	}
	changes := make([]map[string]any, 0, len(after.Entries))
	for _, entry := range after.Entries {
		diff, omitted := auditValuesDiff(previous[entry.ModelName], entry.Configured)
		change := map[string]any{"model": entry.ModelName, "diff": diff}
		if omitted > 0 {
			change["diff_truncated"] = omitted
		}
		changes = append(changes, change)
	}
	return changes
}
