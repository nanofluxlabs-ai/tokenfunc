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

// 老表主键是 channel_id：AutoMigrate 补 model / failed_since 列，主键迁移改成 (channel_id, model)；
// 老行 model 自动为 ”，继续作为渠道级行生效；重复执行幂等
func TestMigrateChannelHealthStatePrimaryKeyFromLegacyTable(t *testing.T) {
	setupSlowProbeMigrationPostgres(t)
	t.Cleanup(func() { require.NoError(t, DB.Migrator().DropTable(&ChannelHealthState{})) })
	require.NoError(t, DB.Migrator().DropTable(&ChannelHealthState{}))
	require.NoError(t, DB.Exec(`CREATE TABLE channel_health_states (
		channel_id bigint PRIMARY KEY,
		api_health varchar(16) NOT NULL DEFAULT 'unknown',
		inference_health varchar(16) NOT NULL DEFAULT 'unknown',
		api_fail_count bigint NOT NULL DEFAULT 0,
		api_success_count bigint NOT NULL DEFAULT 0,
		inference_fail_count bigint NOT NULL DEFAULT 0,
		inference_success_count bigint NOT NULL DEFAULT 0,
		last_api_probe_at bigint NOT NULL DEFAULT 0,
		last_inference_probe_at bigint NOT NULL DEFAULT 0,
		last_api_error varchar(512) NOT NULL DEFAULT '',
		last_inference_error varchar(512) NOT NULL DEFAULT '',
		updated_at bigint NOT NULL DEFAULT 0)`).Error)
	require.NoError(t, DB.Exec(`INSERT INTO channel_health_states (channel_id, inference_health, inference_fail_count) VALUES (7, 'failed', 2)`).Error)

	primaryKey := func() []string {
		var columns []string
		require.NoError(t, DB.Raw(`SELECT a.attname FROM pg_index i
			JOIN pg_attribute a ON a.attrelid = i.indrelid AND a.attnum = ANY(i.indkey)
			WHERE i.indrelid = 'channel_health_states'::regclass AND i.indisprimary ORDER BY a.attname`).Scan(&columns).Error)
		return columns
	}
	for range 2 {
		require.NoError(t, DB.AutoMigrate(&ChannelHealthState{}))
		require.NoError(t, migrateChannelHealthStatePrimaryKey())
		assert.Equal(t, []string{"channel_id", "model"}, primaryKey())
	}

	legacy, err := GetChannelHealthState(7)
	require.NoError(t, err)
	assert.Equal(t, "", legacy.Model)
	assert.True(t, legacy.DispatchPaused, "老行作为渠道级行继续生效")

	// 同一渠道可以再写模型级行，渠道级读不到它
	require.NoError(t, SaveChannelHealthState(&ChannelHealthState{ChannelId: 7, Model: "gpt-4o", InferenceHealth: ChannelHealthFailed, InferenceFailCount: 2}))
	models, err := GetChannelModelHealthStates([]int{7})
	require.NoError(t, err)
	require.Len(t, models[7], 1)
	assert.Equal(t, "gpt-4o", models[7][0].Model)
	channelLevel, err := GetChannelHealthStates([]int{7})
	require.NoError(t, err)
	assert.Equal(t, "", channelLevel[7].Model)
}
