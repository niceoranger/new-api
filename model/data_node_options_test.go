package model

import (
	"maps"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/billing_setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDataNodeOptionsSnapshotAndApply(t *testing.T) {
	common.OptionMapRWMutex.Lock()
	previousOptions := maps.Clone(common.OptionMap)
	common.OptionMapRWMutex.Unlock()
	t.Cleanup(func() {
		common.OptionMapRWMutex.Lock()
		common.OptionMap = previousOptions
		common.OptionMapRWMutex.Unlock()
	})
	InitOptionMap()
	previousModelRatio := ratio_setting.ModelRatio2JSONString()
	previousDiscounts := ratio_setting.ChannelModelRatioJSON()
	t.Cleanup(func() { require.NoError(t, ratio_setting.LoadChannelModelRatios(previousDiscounts)) })
	previousGroupRatio := ratio_setting.GroupRatio2JSONString()
	previousGroupGroupRatio := ratio_setting.GroupGroupRatio2JSONString()
	previousGroupSpecial := common.OptionMap["group_ratio_setting.group_special_usable_group"]
	previousBillingMode := common.OptionMap["billing_setting.billing_mode"]
	previousBillingExpr := common.OptionMap["billing_setting.billing_expr"]
	previousToolPrices := common.OptionMap[operation_setting.ToolPriceOptionKey]
	t.Cleanup(func() {
		common.OptionMapRWMutex.Lock()
		common.OptionMap = make(map[string]string)
		common.OptionMapRWMutex.Unlock()
		require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(previousModelRatio))
		require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(previousGroupRatio))
		require.NoError(t, ratio_setting.UpdateGroupGroupRatioByJSONString(previousGroupGroupRatio))
		require.NoError(t, updateOptionMap("group_ratio_setting.group_special_usable_group", previousGroupSpecial))
		require.NoError(t, updateOptionMap("billing_setting.billing_mode", previousBillingMode))
		require.NoError(t, updateOptionMap("billing_setting.billing_expr", previousBillingExpr))
		require.NoError(t, updateOptionMap(operation_setting.ToolPriceOptionKey, previousToolPrices))
		common.OptionMapRWMutex.Lock()
		common.OptionMap = previousOptions
		common.OptionMapRWMutex.Unlock()
	})

	ratios := map[string]float64{"gpt-4o": 1.25}
	require.NoError(t, common.UnmarshalJsonStr(previousModelRatio, &ratios))
	ratios["data-node-test"] = 3
	encodedRatios, err := common.Marshal(ratios)
	require.NoError(t, err)
	require.NoError(t, updateOptionMap("ModelRatio", string(encodedRatios)))
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default": 1, "data-node": 2}`))
	require.NoError(t, ratio_setting.UpdateGroupGroupRatioByJSONString(`{"vip": {"data-node": 0.75}}`))
	require.NoError(t, updateOptionMap("group_ratio_setting.group_special_usable_group", `{"vip": {"data-node": "special"}}`))
	require.NoError(t, updateOptionMap(operation_setting.ToolPriceOptionKey, `{"data-node-search":12.5,"data-node-audio":4.5}`))
	require.NoError(t, updateOptionMap(ratio_setting.ChannelModelRatioOption, `{"data-node-test":{"5":0.15}}`))
	require.NoError(t, updateOptionMap("billing_setting.billing_mode", `{"data-node-test": "tiered_expr", "u-only": "tiered_expr"}`))
	require.NoError(t, updateOptionMap("billing_setting.billing_expr", `{"data-node-test":"len <= 32 ? tier(\"short\", p * 1 + c * 2 + cr * 0.5 + img * 4 + ai * 3 + ao * 6) : tier(\"long\", p * 2 + c * 8)","u-only":"tier(\"base\", u(\"seconds\") * 1)"}`))
	// Stale raw strings and sensitive settings must not leak into the export.
	common.OptionMapRWMutex.Lock()
	common.OptionMap["GroupRatio"] = `{"legacy": 9}`
	common.OptionMap["group_ratio_setting.group_ratio"] = `{"default": 1}`
	common.OptionMap["group_ratio_setting.group_group_ratio"] = `{"vip": {"old": 100}}`
	common.OptionMap["SMTPServer"] = "external.example"
	common.OptionMap["SMTPToken"] = "smtp-secret"
	common.OptionMap["GitHubClientSecret"] = "must-not-leave"
	common.OptionMap["plugin.custom"] = "must-not-leave"
	common.OptionMap["WebhookUrl"] = "https://external.example/hook"
	common.OptionMap["AutoGroups"] = `["data-node"]`
	common.OptionMapRWMutex.Unlock()

	options := DataNodeOptions()
	require.NotEmpty(t, options)
	var groupRatio map[string]float64
	require.NoError(t, common.UnmarshalJsonStr(options["GroupRatio"], &groupRatio))
	assert.Equal(t, map[string]float64{"default": 1, "data-node": 2}, groupRatio)
	assert.Equal(t, `{"vip":{"data-node":0.75}}`, options["GroupGroupRatio"])
	assert.JSONEq(t, `{"data-node-test":{"5":0.15}}`, options[ratio_setting.ChannelModelRatioOption])
	var modes, expressions map[string]string
	require.NoError(t, common.UnmarshalJsonStr(options["billing_setting.billing_mode"], &modes))
	require.NoError(t, common.UnmarshalJsonStr(options["billing_setting.billing_expr"], &expressions))
	assert.Equal(t, billing_setting.BillingModeTieredExpr, modes["data-node-test"])
	assert.Contains(t, expressions["data-node-test"], "len <= 32")
	assert.NotContains(t, modes, "u-only")
	assert.NotContains(t, expressions, "u-only")
	assert.Contains(t, options["ModelRatio"], "data-node-test")
	assert.Contains(t, options["tool_price_setting.prices"], "data-node-search")
	assert.Contains(t, options["group_ratio_setting.group_special_usable_group"], "special")
	assert.Contains(t, options, "general_setting.ping_interval_enabled")
	assert.Contains(t, options, "general_setting.ping_interval_seconds")
	assert.Contains(t, options, "AutomaticDisableChannelEnabled")
	assert.Contains(t, options, "AutomaticDisableStatusCodes")
	assert.Contains(t, options, "AutoGroups")
	assert.Contains(t, options, "MaxTokenAutoGroups")
	for key, value := range options {
		if key == "GroupRatio" {
			continue
		}
		assert.NotContains(t, key, "SMTP", "sensitive option leaked: %s", key)
		assert.NotContains(t, key, "Secret", "credential leaked: %s", key)
		assert.NotContains(t, value, "must-not-leave", "value leaked: %s", value)
	}

	// Export is detached from the control-plane map.
	options["QuotaPerUnit"] = "1"
	assert.NotEqual(t, "1", common.OptionMap["QuotaPerUnit"])
	before := maps.Clone(common.OptionMap)
	for key, value := range map[string]string{
		"SMTPServer":                          "external.example",
		"QuotaPerUnit":                        "not-a-number",
		"ModelRatio":                          `{"model": -1}`,
		"GroupRatio":                          `{"g": "bad"}`,
		ratio_setting.ChannelModelRatioOption: `{"data-node-test":{"5":0}}`,
		"billing_setting.billing_expr":        `{"model": "tier(\"base\", u(\"seconds\") * 1)"}`,
		"RetryTimes":                          "-1",
	} {
		options = DataNodeOptions()
		options[key] = value
		require.Error(t, ApplyDataNodeOptions(options), "invalid %s must be rejected", key)
		assert.Equal(t, before, common.OptionMap)
	}
	options = DataNodeOptions()
	delete(options, "RetryTimes")
	require.Error(t, ApplyDataNodeOptions(options), "incomplete snapshot must be rejected")
	assert.Equal(t, before, common.OptionMap)

	// A fresh data node has no initialized OptionMap. Removing a model, group,
	// tool and expression override must clear the old value, not merge it.
	options = DataNodeOptions()
	options["ModelRatio"] = `{"gpt-4o":1.25}`
	options["GroupRatio"] = `{"default":1}`
	options["GroupGroupRatio"] = `{}`
	options["group_ratio_setting.group_special_usable_group"] = `{}`
	options["billing_setting.billing_mode"] = `{}`
	options["billing_setting.billing_expr"] = `{}`
	options[ratio_setting.ChannelModelRatioOption] = `{}`
	options["tool_price_setting.prices"] = `{}`
	common.OptionMapRWMutex.Lock()
	common.OptionMap = nil
	common.OptionMapRWMutex.Unlock()
	require.NoError(t, ApplyDataNodeOptions(options))
	assert.Equal(t, options, common.OptionMap)
	_, exists, _ := ratio_setting.GetModelRatio("data-node-test")
	assert.False(t, exists)
	_, found := ratio_setting.GetGroupGroupRatio("vip", "data-node")
	assert.False(t, found)
	assert.Empty(t, ratio_setting.ChannelRatiosForModel("data-node-test"))
	assert.Equal(t, billing_setting.BillingModeRatio, billing_setting.GetBillingMode("data-node-test"))
	assert.Equal(t, float64(0), operation_setting.GetToolPrice("data-node-search"))
}
