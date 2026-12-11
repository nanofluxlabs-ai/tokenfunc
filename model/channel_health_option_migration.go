package model

import (
	"fmt"
	"strconv"

	"github.com/QuantumNous/new-api/common"

	"gorm.io/gorm"
)

// TokenFunc 二开：外部渠道推理探测（慢探）并入上游定时测试后的一次性 option 迁移。
//
//	external_channel_slow_probe_fail/recover_threshold → external_channel_inference_fail/recover_threshold（新 key 已存在则不覆盖）
//	慢探开着而定时测试关着 → 打开定时测试，间隔取慢探秒数，模式置 passive_recovery
//	  （外部渠道在任何模式下都入选；非外部渠道只测已被自动禁用的，尽量贴近迁移前「非外部渠道不测」）
//	删除四个慢探旧 key，清掉遗留的未完成慢探任务行
//
// 旧 key 全部不存在时什么都不做，重复启动幂等。
const (
	retiredSlowProbeEnabledKey          = "monitor_setting.external_channel_slow_probe_enabled"
	retiredSlowProbeSecondsKey          = "monitor_setting.external_channel_slow_probe_seconds"
	retiredSlowProbeFailThresholdKey    = "monitor_setting.external_channel_slow_probe_fail_threshold"
	retiredSlowProbeRecoverThresholdKey = "monitor_setting.external_channel_slow_probe_recover_threshold"
	retiredExternalSlowProbeTaskType    = "external_slow_probe"
	defaultRetiredSlowProbeSeconds      = 300
)

// retiredChannelCooldownOptionKeys 上游错误策略里已删除的渠道冷却配置（冷却并入健康状态机后不再需要）
var retiredChannelCooldownOptionKeys = []string{
	"tokenfunc_upstream_error_setting.cooldown_enabled",
	"tokenfunc_upstream_error_setting.cooldown_threshold",
	"tokenfunc_upstream_error_setting.cooldown_window_seconds",
	"tokenfunc_upstream_error_setting.cooldown_minutes",
}

// MigrateChannelHealthOptions 渠道健康相关的一次性 option 迁移，在 InitOptionMap 之前由主节点执行
func MigrateChannelHealthOptions() error {
	if DB == nil {
		return fmt.Errorf("database is not initialized")
	}
	if err := DB.Where(commonKeyCol+" IN ?", retiredChannelCooldownOptionKeys).Delete(&Option{}).Error; err != nil {
		return err
	}
	return migrateExternalSlowProbeOptions()
}

// migrateExternalSlowProbeOptions 把慢探配置迁到定时测试与推理阈值
func migrateExternalSlowProbeOptions() error {
	retiredKeys := []string{retiredSlowProbeEnabledKey, retiredSlowProbeSecondsKey, retiredSlowProbeFailThresholdKey, retiredSlowProbeRecoverThresholdKey}
	return DB.Transaction(func(tx *gorm.DB) error {
		var rows []Option
		if err := tx.Where(commonKeyCol+" IN ?", retiredKeys).Find(&rows).Error; err != nil {
			return err
		}
		if len(rows) == 0 {
			return nil
		}
		retired := make(map[string]string, len(rows))
		for _, row := range rows {
			retired[row.Key] = row.Value
		}
		thresholds := map[string]string{
			retiredSlowProbeFailThresholdKey:    "monitor_setting.external_channel_inference_fail_threshold",
			retiredSlowProbeRecoverThresholdKey: "monitor_setting.external_channel_inference_recover_threshold",
		}
		for oldKey, newKey := range thresholds {
			value, ok := retired[oldKey]
			if !ok {
				continue
			}
			if err := saveOptionIfAbsent(tx, newKey, value); err != nil {
				return err
			}
		}
		if enabled, _ := strconv.ParseBool(retired[retiredSlowProbeEnabledKey]); enabled {
			if err := enableScheduledTestForRetiredSlowProbe(tx, retired[retiredSlowProbeSecondsKey]); err != nil {
				return err
			}
		}
		if err := tx.Where(commonKeyCol+" IN ?", retiredKeys).Delete(&Option{}).Error; err != nil {
			return err
		}
		return tx.Where("type = ? AND status IN ?", retiredExternalSlowProbeTaskType, []SystemTaskStatus{SystemTaskStatusPending, SystemTaskStatusRunning}).
			Delete(&SystemTask{}).Error
	})
}

func saveOptionIfAbsent(tx *gorm.DB, key, value string) error {
	var count int64
	if err := tx.Model(&Option{}).Where(commonKeyCol+" = ?", key).Count(&count).Error; err != nil {
		return err
	}
	if count > 0 {
		return nil
	}
	return tx.Create(&Option{Key: key, Value: value}).Error
}

// enableScheduledTestForRetiredSlowProbe 慢探开着时接上定时测试；定时测试本来就开着则保持管理员原配置不动
func enableScheduledTestForRetiredSlowProbe(tx *gorm.DB, slowSeconds string) error {
	var current Option
	err := tx.Where(commonKeyCol+" = ?", "monitor_setting.auto_test_channel_enabled").Limit(1).Find(&current).Error
	if err != nil {
		return err
	}
	if enabled, _ := strconv.ParseBool(current.Value); enabled {
		return nil
	}
	seconds, parseErr := strconv.Atoi(slowSeconds)
	if parseErr != nil || seconds <= 0 {
		seconds = defaultRetiredSlowProbeSeconds
	}
	minutes := max(float64(seconds)/60, 0.5)
	updates := map[string]string{
		"monitor_setting.auto_test_channel_enabled": "true",
		"monitor_setting.auto_test_channel_minutes": strconv.FormatFloat(minutes, 'f', -1, 64),
		"monitor_setting.channel_test_mode":         "passive_recovery",
	}
	for key, value := range updates {
		if err := tx.Save(&Option{Key: key, Value: value}).Error; err != nil {
			return err
		}
	}
	common.SysLog(fmt.Sprintf("external slow probe merged into scheduled channel test: interval=%s minutes, mode=passive_recovery", updates["monitor_setting.auto_test_channel_minutes"]))
	return nil
}
