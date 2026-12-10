package model

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestValidateOptionValueRejectsInvalidMaxTokenAutoGroups(t *testing.T) {
	for _, value := range []string{"", "0", "-1", "1.5", "invalid"} {
		t.Run(value, func(t *testing.T) {
			assert.Error(t, validateOptionValue("MaxTokenAutoGroups", value))
		})
	}
	require.NoError(t, validateOptionValue("MaxTokenAutoGroups", "999999"))
}

func TestValidateOptionValueRequiresPositiveUSDExchangeRate(t *testing.T) {
	for _, value := range []string{"", "0", "-6.68", "NaN", "Inf", "abc"} {
		t.Run(value, func(t *testing.T) {
			assert.Error(t, validateOptionValue("USDExchangeRate", value))
		})
	}
	require.NoError(t, validateOptionValue("USDExchangeRate", "6.68"))
}

func TestValidateOptionValueRejectsRetiredTopUpPrice(t *testing.T) {
	assert.Error(t, validateOptionValue(retiredTopUpPriceOptionKey, "7.3"), "充值价已并入挂牌汇率，不再接受写入")
}

func TestValidateOptionValueRejectsSystemTaskRetentionBelowOneDay(t *testing.T) {
	for _, value := range []string{"", "0", "-1", "1.5", "invalid"} {
		t.Run(value, func(t *testing.T) {
			assert.Error(t, validateOptionValue("system_task_setting.retention_days", value))
		})
	}
	require.NoError(t, validateOptionValue("system_task_setting.retention_days", "1"))
	require.NoError(t, validateOptionValue("system_task_setting.retention_days", "30"))
}
