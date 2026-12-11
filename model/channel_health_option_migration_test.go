package model

import (
	"os"
	"testing"

	"github.com/QuantumNous/new-api/common"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func setupSlowProbeMigrationPostgres(t *testing.T) {
	t.Helper()
	dsn := os.Getenv("TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("TEST_POSTGRES_DSN is not configured")
	}
	db, err := gorm.Open(postgres.New(postgres.Config{DSN: dsn, PreferSimpleProtocol: true}), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	tables := []any{&Option{}, &SystemTask{}}
	previousDB := DB
	previousMain, previousLog := common.MainDatabaseType(), common.LogDatabaseType()
	DB = db
	common.SetDatabaseTypes(common.DatabaseTypePostgreSQL, common.DatabaseTypePostgreSQL)
	initCol()
	t.Cleanup(func() {
		require.NoError(t, db.Migrator().DropTable(tables...))
		require.NoError(t, sqlDB.Close())
		DB = previousDB
		common.SetDatabaseTypes(previousMain, previousLog)
		initCol()
	})
	require.NoError(t, db.Migrator().DropTable(tables...))
	require.NoError(t, db.AutoMigrate(tables...))
}

func optionValues(t *testing.T) map[string]string {
	t.Helper()
	options, err := AllOption()
	require.NoError(t, err)
	values := make(map[string]string, len(options))
	for _, option := range options {
		values[option.Key] = option.Value
	}
	return values
}

func TestMigrateChannelHealthOptions(t *testing.T) {
	setupSlowProbeMigrationPostgres(t)

	t.Run("慢探开着、定时测试关着：接上定时测试并迁移阈值", func(t *testing.T) {
		require.NoError(t, DB.Where("1 = 1").Delete(&Option{}).Error)
		require.NoError(t, DB.Create([]Option{
			{Key: retiredSlowProbeEnabledKey, Value: "true"},
			{Key: retiredSlowProbeSecondsKey, Value: "300"},
			{Key: retiredSlowProbeFailThresholdKey, Value: "3"},
			{Key: retiredSlowProbeRecoverThresholdKey, Value: "2"},
			{Key: "monitor_setting.auto_test_channel_enabled", Value: "false"},
			{Key: "monitor_setting.channel_test_mode", Value: "scheduled_all"},
			{Key: "tokenfunc_upstream_error_setting.cooldown_enabled", Value: "true"},
			{Key: "tokenfunc_upstream_error_setting.cooldown_minutes", Value: "5"},
			{Key: "tokenfunc_upstream_error_setting.mode", Value: "enforce"},
		}).Error)
		pending := "external_slow_probe"
		require.NoError(t, DB.Create(&SystemTask{TaskID: "slow-pending", Type: retiredExternalSlowProbeTaskType, Status: SystemTaskStatusPending, ActiveKey: &pending}).Error)
		require.NoError(t, DB.Create(&SystemTask{TaskID: "slow-done", Type: retiredExternalSlowProbeTaskType, Status: SystemTaskStatusSucceeded}).Error)

		require.NoError(t, MigrateChannelHealthOptions())
		values := optionValues(t)
		assert.Equal(t, "true", values["monitor_setting.auto_test_channel_enabled"])
		assert.Equal(t, "5", values["monitor_setting.auto_test_channel_minutes"])
		assert.Equal(t, "passive_recovery", values["monitor_setting.channel_test_mode"])
		assert.Equal(t, "3", values["monitor_setting.external_channel_inference_fail_threshold"])
		assert.Equal(t, "2", values["monitor_setting.external_channel_inference_recover_threshold"])
		assert.Equal(t, "enforce", values["tokenfunc_upstream_error_setting.mode"], "错误策略的其余配置不动")
		for _, key := range append([]string{retiredSlowProbeEnabledKey, retiredSlowProbeSecondsKey, retiredSlowProbeFailThresholdKey, retiredSlowProbeRecoverThresholdKey}, retiredChannelCooldownOptionKeys...) {
			assert.NotContains(t, values, key)
		}
		var taskIDs []string
		require.NoError(t, DB.Model(&SystemTask{}).Where("type = ?", retiredExternalSlowProbeTaskType).Pluck("task_id", &taskIDs).Error)
		assert.Equal(t, []string{"slow-done"}, taskIDs, "只清未完成的任务行，历史记录留给每日清理")

		// 幂等：旧 key 已删，再跑不改任何值
		require.NoError(t, MigrateChannelHealthOptions())
		assert.Equal(t, values, optionValues(t))
	})

	t.Run("定时测试本来开着：不动管理员的间隔与模式，已有的新阈值不被覆盖", func(t *testing.T) {
		require.NoError(t, DB.Where("1 = 1").Delete(&Option{}).Error)
		require.NoError(t, DB.Create([]Option{
			{Key: retiredSlowProbeEnabledKey, Value: "true"},
			{Key: retiredSlowProbeSecondsKey, Value: "60"},
			{Key: retiredSlowProbeFailThresholdKey, Value: "3"},
			{Key: "monitor_setting.external_channel_inference_fail_threshold", Value: "4"},
			{Key: "monitor_setting.auto_test_channel_enabled", Value: "true"},
			{Key: "monitor_setting.auto_test_channel_minutes", Value: "10"},
			{Key: "monitor_setting.channel_test_mode", Value: "auto_ban_only"},
		}).Error)

		require.NoError(t, MigrateChannelHealthOptions())
		values := optionValues(t)
		assert.Equal(t, "10", values["monitor_setting.auto_test_channel_minutes"])
		assert.Equal(t, "auto_ban_only", values["monitor_setting.channel_test_mode"])
		assert.Equal(t, "4", values["monitor_setting.external_channel_inference_fail_threshold"])
		assert.NotContains(t, values, retiredSlowProbeFailThresholdKey)
	})

	t.Run("慢探关着：只迁阈值，不打开定时测试", func(t *testing.T) {
		require.NoError(t, DB.Where("1 = 1").Delete(&Option{}).Error)
		require.NoError(t, DB.Create([]Option{
			{Key: retiredSlowProbeEnabledKey, Value: "false"},
			{Key: retiredSlowProbeRecoverThresholdKey, Value: "2"},
		}).Error)

		require.NoError(t, MigrateChannelHealthOptions())
		values := optionValues(t)
		assert.NotContains(t, values, "monitor_setting.auto_test_channel_enabled")
		assert.Equal(t, "2", values["monitor_setting.external_channel_inference_recover_threshold"])
	})
}
