package operation_setting

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGetMonitorSetting_ChannelTestEnabledEnvOverridesEnabledConfig(t *testing.T) {
	orig := monitorSetting
	t.Cleanup(func() { monitorSetting = orig })

	t.Setenv("CHANNEL_TEST_ENABLED", "false")
	t.Setenv("CHANNEL_TEST_FREQUENCY", "5")
	monitorSetting = MonitorSetting{
		AutoTestChannelEnabled: true,
		AutoTestChannelMinutes: 20,
	}

	setting := GetMonitorSetting()

	require.NotNil(t, setting)
	assert.False(t, setting.AutoTestChannelEnabled)
	assert.Equal(t, float64(5), setting.AutoTestChannelMinutes)
}

func TestGetMonitorSetting_ChannelTestEnabledEnvCanEnableDisabledConfig(t *testing.T) {
	orig := monitorSetting
	t.Cleanup(func() { monitorSetting = orig })

	t.Setenv("CHANNEL_TEST_ENABLED", "true")
	monitorSetting = MonitorSetting{
		AutoTestChannelEnabled: false,
		AutoTestChannelMinutes: 12,
	}

	setting := GetMonitorSetting()

	require.NotNil(t, setting)
	assert.True(t, setting.AutoTestChannelEnabled)
	assert.Equal(t, float64(12), setting.AutoTestChannelMinutes)
}

func TestGetMonitorSettingPreservesAutoBanOnlyMode(t *testing.T) {
	orig := monitorSetting
	t.Cleanup(func() { monitorSetting = orig })

	t.Setenv("CHANNEL_TEST_ENABLED", "")
	t.Setenv("CHANNEL_TEST_FREQUENCY", "")
	monitorSetting = MonitorSetting{ChannelTestMode: ChannelTestModeAutoBanOnly}

	setting := GetMonitorSetting()

	require.NotNil(t, setting)
	assert.Equal(t, ChannelTestModeAutoBanOnly, setting.ChannelTestMode)
}

func TestGetMonitorSettingNormalizesChannelTestConcurrency(t *testing.T) {
	orig := monitorSetting
	t.Cleanup(func() { monitorSetting = orig })

	tests := []struct {
		name        string
		concurrency int
		want        int
	}{
		{name: "missing uses safe default", concurrency: 0, want: DefaultChannelTestConcurrency},
		{name: "configured value is preserved", concurrency: 8, want: 8},
		{name: "oversized value is capped", concurrency: MaxChannelTestConcurrency + 1, want: MaxChannelTestConcurrency},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			monitorSetting = MonitorSetting{ChannelTestConcurrency: test.concurrency}

			setting := GetMonitorSetting()

			require.NotNil(t, setting)
			assert.Equal(t, test.want, setting.ChannelTestConcurrency)
		})
	}
}

func TestValidateChannelTestConcurrency(t *testing.T) {
	require.NoError(t, ValidateChannelTestConcurrency("1"))
	require.NoError(t, ValidateChannelTestConcurrency("32"))
	assert.Error(t, ValidateChannelTestConcurrency("0"))
	assert.Error(t, ValidateChannelTestConcurrency("33"))
	assert.Error(t, ValidateChannelTestConcurrency("1.5"))
}

func TestValidateExternalProbeOptionsEnforcesMinimums(t *testing.T) {
	valid := map[string]string{
		"monitor_setting.external_channel_fast_probe_enabled":           "true",
		"monitor_setting.external_channel_fast_probe_seconds":           "5",
		"monitor_setting.external_channel_fast_probe_fail_threshold":    "1",
		"monitor_setting.external_channel_fast_probe_recover_threshold": "1",
		"monitor_setting.external_channel_inference_fail_threshold":     "2",
		"monitor_setting.external_channel_inference_recover_threshold":  "1",
		"monitor_setting.external_channel_model_health_enabled":         "true",
		"monitor_setting.external_channel_model_fail_threshold":         "2",
		"monitor_setting.external_channel_model_reprobes_per_round":     "0",
		"monitor_setting.external_channel_escalate_failed_models":       "3",
		"monitor_setting.external_channel_escalate_window_seconds":      "600",
	}
	require.NoError(t, ValidateExternalProbeOptions(valid))

	for key, bad := range map[string]string{
		"monitor_setting.external_channel_fast_probe_seconds":          "4",
		"monitor_setting.external_channel_fast_probe_fail_threshold":   "0",
		"monitor_setting.external_channel_fast_probe_enabled":          "yes",
		"monitor_setting.external_channel_inference_fail_threshold":    "abc",
		"monitor_setting.external_channel_inference_recover_threshold": "0",
		"monitor_setting.external_channel_model_health_enabled":        "yes",
		"monitor_setting.external_channel_model_reprobes_per_round":    "-1",
		"monitor_setting.external_channel_escalate_window_seconds":     "59",
	} {
		raw := make(map[string]string, len(valid))
		for k, v := range valid {
			raw[k] = v
		}
		raw[key] = bad
		assert.Error(t, ValidateExternalProbeOptions(raw), key)
	}
}

func TestGetMonitorSettingNormalizesExternalProbeValues(t *testing.T) {
	orig := monitorSetting
	t.Cleanup(func() { monitorSetting = orig })
	monitorSetting = MonitorSetting{
		ExternalChannelFastProbeSeconds:       1,
		ExternalChannelFastProbeFailThreshold: 0,
	}

	setting := GetMonitorSetting()

	assert.Equal(t, MinExternalChannelFastProbeSeconds, setting.ExternalChannelFastProbeSeconds)
	assert.Equal(t, 1, setting.ExternalChannelFastProbeFailThreshold)
	assert.Equal(t, 1, setting.ExternalChannelInferenceRecoverThreshold)
}
