package model

// TokenFunc 二开：分发器选不到渠道时回头看配置，决定返回 404 还是 503。
// 候选缓存只装启用渠道，「没配过」「手动禁用」「自动禁用」在它眼里一样；
// abilities 表的行不会因禁用而删除，只翻 enabled，渠道 status 记着是手动停（2）还是自动停（3），靠它们区分。

import (
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"gorm.io/gorm/clause"
)

type GroupModelAvailability int

const (
	// GroupModelNotConfigured 分组里没有任何渠道挂过这个模型
	GroupModelNotConfigured GroupModelAvailability = iota
	// GroupModelManuallyDisabled 挂过，但全部渠道被管理员手动禁用，视为下架
	GroupModelManuallyDisabled
	// GroupModelTemporarilyUnavailable 有仍启用或因上游故障自动禁用的渠道，属暂时不可用
	GroupModelTemporarilyUnavailable
)

// ClassifyGroupModelAvailability 只在选渠道失败的路径调用；查不到库或查询出错时按暂时不可用处理，宁可多一次重试也不误报不存在。
func ClassifyGroupModelAvailability(groups []string, modelName string) GroupModelAvailability {
	if DB == nil || len(groups) == 0 || modelName == "" {
		return GroupModelTemporarilyUnavailable
	}
	names := []any{modelName}
	if normalized := ratio_setting.RoutingMatchModelName(modelName); normalized != "" && normalized != modelName {
		names = append(names, normalized)
	}
	groupValues := make([]any, 0, len(groups))
	for _, group := range groups {
		groupValues = append(groupValues, group)
	}
	var statuses []int
	err := DB.Table("abilities").
		Joins("JOIN channels ON channels.id = abilities.channel_id").
		Clauses(
			clause.Where{Exprs: []clause.Expression{
				clause.IN{Column: clause.Column{Table: "abilities", Name: "group"}, Values: groupValues},
				clause.IN{Column: clause.Column{Table: "abilities", Name: "model"}, Values: names},
			}},
		).
		Pluck("channels.status", &statuses).Error
	if err != nil {
		return GroupModelTemporarilyUnavailable
	}
	if len(statuses) == 0 {
		return GroupModelNotConfigured
	}
	for _, status := range statuses {
		if status != common.ChannelStatusManuallyDisabled {
			return GroupModelTemporarilyUnavailable
		}
	}
	return GroupModelManuallyDisabled
}
