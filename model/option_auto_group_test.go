package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func useIsolatedOptionMap(t *testing.T) {
	t.Helper()
	originalMap := common.OptionMap
	common.OptionMap = map[string]string{}
	t.Cleanup(func() { common.OptionMap = originalMap })
}

func TestExchangeRateOptionsRejectEveryUpdate(t *testing.T) {
	useIsolatedOptionMap(t)
	for _, key := range []string{"Price", "USDExchangeRate"} {
		for _, value := range []string{"7.15", "1"} {
			require.Error(t, UpdateOption(key, value))
			require.Error(t, UpdateOptionsBulk(map[string]string{key: value}))
		}
	}
}

func TestExchangeRateOptionsIgnoreValuesStoredByOlderVersions(t *testing.T) {
	useIsolatedOptionMap(t)
	for _, key := range []string{"Price", "USDExchangeRate"} {
		require.NoError(t, updateOptionMap(key, "7.15"))
		assert.Equal(t, "1", common.OptionMap[key])
	}
	assert.Equal(t, float64(1), operation_setting.Price)
	assert.Equal(t, float64(1), operation_setting.USDExchangeRate)
}

func TestValidateOptionValueRejectsInvalidMaxTokenAutoGroups(t *testing.T) {
	for _, value := range []string{"", "0", "-1", "1.5", "invalid"} {
		t.Run(value, func(t *testing.T) {
			assert.Error(t, validateOptionValue("MaxTokenAutoGroups", value))
		})
	}
	require.NoError(t, validateOptionValue("MaxTokenAutoGroups", "999999"))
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
