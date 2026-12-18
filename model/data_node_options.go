package model

import (
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/MoeForge/moego/regexp"
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/billing_setting"
	"github.com/QuantumNous/new-api/setting/model_setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
)

// This is the entire wire contract for synchronous fixed-group HTTP relays.
// In particular, neither a registered config namespace nor the model pricing
// editor's list is safe to export wholesale (plugin overrides, headers and
// arbitrary request-affinity templates).
var dataNodeOptionKeys = []string{
	"ModelRatio", "ModelPrice", "CompletionRatio", "CacheRatio", "CreateCacheRatio",
	"ImageRatio", "AudioRatio", "AudioCompletionRatio",
	"billing_setting.billing_mode", "billing_setting.billing_expr", operation_setting.ToolPriceOptionKey,
	ratio_setting.ChannelModelRatioOption,
	"QuotaPerUnit", "SelfUseModeEnabled", "quota_setting.enable_free_model_pre_consume", "quota_setting.pre_consume_multiplier",
	"GroupRatio", "GroupGroupRatio", "UserUsableGroups", "group_ratio_setting.group_special_usable_group",
	"AutoGroups", "MaxTokenAutoGroups",
	"ModelRequestRateLimitEnabled", "ModelRequestRateLimitDurationMinutes", "ModelRequestRateLimitCount",
	"ModelRequestRateLimitSuccessCount", "ModelRequestRateLimitGroup",
	"RetryTimes", "AutomaticRetryStatusCodes",
	"AutomaticDisableChannelEnabled", "AutomaticDisableStatusCodes",
	"general_setting.ping_interval_enabled", "general_setting.ping_interval_seconds",
	// Model suffix resolution determines both the channel match and the billing name.
	"global.thinking_model_blacklist", "global.effort_tail_model_ids", "claude.thinking_adapter_enabled", "gemini.thinking_adapter_enabled",
	"global.pass_through_request_enabled", "global.chat_completions_to_responses_policy",
}

// DataNodeOptions exports a detached snapshot after control-plane InitOptionMap.
// That map already contains the defaults for options with no persisted override.
func DataNodeOptions() map[string]string {
	// Pricing saves, policy saves and database reloads publish several related
	// keys in separate critical sections. Do not copy a half-published set.
	modelPricingMutationMu.Lock()
	defer modelPricingMutationMu.Unlock()
	requestPolicyOptionMutex.Lock()
	defer requestPolicyOptionMutex.Unlock()
	common.OptionMapRWMutex.RLock()
	defer common.OptionMapRWMutex.RUnlock()

	options := make(map[string]string, len(dataNodeOptionKeys))
	for _, key := range dataNodeOptionKeys {
		if value, ok := common.OptionMap[key]; ok {
			options[key] = value
		}
	}
	options[ratio_setting.ChannelModelRatioOption] = ratio_setting.ChannelModelRatioJSON()
	// Legacy and namespaced group options write to the same runtime maps.
	// Their original strings can disagree, so send just the effective values.
	options["GroupRatio"] = ratio_setting.GroupRatio2JSONString()
	options["GroupGroupRatio"] = ratio_setting.GroupGroupRatio2JSONString()
	options["group_ratio_setting.group_special_usable_group"] = ratio_setting.GetGroupRatioSetting().GroupSpecialUsableGroup.MarshalJSONString()
	options["UserUsableGroups"] = setting.UserUsableGroups2JSONString()
	options["AutoGroups"] = setting.AutoGroups2JsonString()
	options["MaxTokenAutoGroups"] = strconv.Itoa(setting.GetMaxTokenAutoGroups())
	options["ModelRequestRateLimitGroup"] = setting.ModelRequestRateLimitGroup2JSONString()
	options["AutomaticDisableChannelEnabled"] = strconv.FormatBool(common.AutomaticDisableChannelEnabled)
	options["AutomaticDisableStatusCodes"] = operation_setting.AutomaticDisableStatusCodesToString()
	general := operation_setting.GetGeneralSetting()
	options["general_setting.ping_interval_enabled"] = strconv.FormatBool(general.PingIntervalEnabled)
	options["general_setting.ping_interval_seconds"] = strconv.Itoa(general.PingIntervalSeconds)
	modes := billing_setting.GetBillingModeCopy()
	expressions := billing_setting.GetBillingExprCopy()
	for model, expression := range expressions {
		// Task usage facts are unavailable on a synchronous HTTP node.
		if billingexpr.UsedVars(expression)["u"] {
			delete(expressions, model)
			if modes[model] == billing_setting.BillingModeTieredExpr {
				delete(modes, model)
			}
		}
	}
	for key, value := range map[string]any{
		"billing_setting.billing_mode":                modes,
		"billing_setting.billing_expr":                expressions,
		"global.chat_completions_to_responses_policy": model_setting.GetGlobalSettings().ChatCompletionsToResponsesPolicy,
	} {
		encoded, err := common.Marshal(value)
		if err != nil {
			return nil
		}
		options[key] = string(encoded)
	}
	return options
}

// ApplyDataNodeOptions replaces all relay options in memory. The caller excludes
// requests during reload and keeps the node closed on any error. Missing keys
// indicate an incomplete snapshot. A removed override travels as its default
// value or as a complete map without that entry, including an explicit {}.
func ApplyDataNodeOptions(options map[string]string) error {
	for key := range options {
		if !slices.Contains(dataNodeOptionKeys, key) {
			return fmt.Errorf("unsupported data node option %q", key)
		}
	}
	for _, key := range dataNodeOptionKeys {
		if _, ok := options[key]; !ok {
			return fmt.Errorf("missing data node option %q", key)
		}
	}
	policy, err := BuildRequestPolicy(map[string]string{
		"RetryTimes": options["RetryTimes"], "AutomaticRetryStatusCodes": options["AutomaticRetryStatusCodes"],
	})
	if err != nil {
		return fmt.Errorf("invalid data node retry policy: %w", err)
	}
	// The standalone loader tolerates legacy parse errors. Check the entire
	// snapshot first, before any replacement setter clears a live map.
	for key, value := range options {
		if err := validateDataNodeOption(key, value); err != nil {
			return fmt.Errorf("invalid data node option %s: %w", key, err)
		}
	}
	var modes, expressions map[string]string
	if err := common.UnmarshalJsonStr(options["billing_setting.billing_mode"], &modes); err != nil || modes == nil {
		return fmt.Errorf("invalid billing mode map")
	}
	if err := common.UnmarshalJsonStr(options["billing_setting.billing_expr"], &expressions); err != nil || expressions == nil {
		return fmt.Errorf("invalid billing expression map")
	}
	for model, mode := range modes {
		if strings.TrimSpace(model) == "" || (mode != billing_setting.BillingModeRatio && mode != billing_setting.BillingModeTieredExpr) {
			return fmt.Errorf("invalid billing mode for model %q", model)
		}
		if mode == billing_setting.BillingModeTieredExpr && expressions[model] == "" {
			return fmt.Errorf("missing billing expression for model %q", model)
		}
	}
	for model, expression := range expressions {
		if strings.TrimSpace(model) == "" || strings.TrimSpace(expression) == "" || billingexpr.UsedVars(expression)["u"] {
			return fmt.Errorf("invalid HTTP billing expression for model %q", model)
		}
		if err := billing_setting.SmokeTestExpr(expression); err != nil {
			return fmt.Errorf("invalid billing expression for model %q: %w", model, err)
		}
	}

	common.OptionMapRWMutex.Lock()
	defer common.OptionMapRWMutex.Unlock()
	// A data node starts without InitOptionMap, so OptionMap can be nil. Replace
	// it before running setters: removed keys must be gone and every allowed key
	// remains visible even if a later setter reports an unexpected failure.
	common.OptionMap = maps.Clone(options)
	// Config structs are normally decoded onto the previous value. Clear the
	// optional channel and model lists omitted by a new routing policy.
	model_setting.GetGlobalSettings().ChatCompletionsToResponsesPolicy = model_setting.ChatCompletionsToResponsesPolicy{}
	// The group setters also enforce a clean map on a malformed legacy JSON
	// string. UnmarshalJsonStr above rejects those before any live value changes.
	if err := applyOptionValue("GroupRatio", options["GroupRatio"]); err != nil {
		return fmt.Errorf("apply data node option GroupRatio: %w", err)
	}
	for _, key := range dataNodeOptionKeys {
		if err := applyOptionValue(key, options[key]); err != nil {
			return fmt.Errorf("apply data node option %s: %w", key, err)
		}
	}
	requestPolicySnapshot.Store(policy)
	return nil
}

func validateDataNodeOption(key, value string) error {
	switch key {
	case "RetryTimes", "AutomaticRetryStatusCodes", "billing_setting.billing_mode", "billing_setting.billing_expr":
		return nil // validated as pairs in ApplyDataNodeOptions
	case "QuotaPerUnit":
		n, err := strconv.ParseFloat(value, 64)
		if err != nil || n <= 0 || math.IsNaN(n) || math.IsInf(n, 0) {
			return fmt.Errorf("expected a finite positive number")
		}
	case "quota_setting.pre_consume_multiplier":
		return operation_setting.ValidateQuotaOption(key, value)
	case ratio_setting.ChannelModelRatioOption:
		_, err := ratio_setting.ParseChannelModelRatios(value)
		return err
	case operation_setting.ToolPriceOptionKey:
		return operation_setting.ValidateToolPricesJSON(value)
	case "SelfUseModeEnabled", "ModelRequestRateLimitEnabled", "quota_setting.enable_free_model_pre_consume",
		"claude.thinking_adapter_enabled", "gemini.thinking_adapter_enabled", "global.pass_through_request_enabled",
		"AutomaticDisableChannelEnabled", "general_setting.ping_interval_enabled":
		if value != "true" && value != "false" {
			return fmt.Errorf("expected true or false")
		}
	case "general_setting.ping_interval_seconds":
		n, err := strconv.Atoi(value)
		if err != nil || n < 1 || n > 3600 {
			return fmt.Errorf("expected ping interval seconds between 1 and 3600")
		}
	case "AutomaticDisableStatusCodes":
		if _, err := operation_setting.ParseHTTPStatusCodeRanges(value); err != nil {
			return err
		}
	case "MaxTokenAutoGroups":
		return setting.ValidateMaxTokenAutoGroups(value)
	case "AutoGroups":
		var groups []*string
		if err := common.UnmarshalJsonStr(value, &groups); err != nil || groups == nil {
			return fmt.Errorf("expected group names")
		}
		for _, name := range groups {
			if name == nil || strings.TrimSpace(*name) == "" {
				return fmt.Errorf("empty group name")
			}
		}
	case "ModelRequestRateLimitCount", "ModelRequestRateLimitSuccessCount", "ModelRequestRateLimitDurationMinutes":
		n, err := strconv.Atoi(value)
		if err != nil || n < 0 || (key != "ModelRequestRateLimitCount" && n == 0) {
			return fmt.Errorf("invalid rate limit")
		}
		if key == "ModelRequestRateLimitDurationMinutes" {
			if int64(n) > math.MaxInt64/int64(time.Minute) {
				return fmt.Errorf("rate limit window overflows duration")
			}
		} else if int64(n) > math.MaxInt64/(24*60*60) {
			return fmt.Errorf("rate limit count exceeds capacity")
		}
	case "ModelRequestRateLimitGroup":
		var groups map[string][]*int
		if err := common.UnmarshalJsonStr(value, &groups); err != nil || groups == nil {
			return fmt.Errorf("expected a group limit map")
		}
		for group, pair := range groups {
			if strings.TrimSpace(group) == "" || len(pair) != 2 || pair[0] == nil || pair[1] == nil {
				return fmt.Errorf("expected two counts per group")
			}
		}
		return setting.CheckModelRequestRateLimitGroup(value)
	case "global.effort_tail_model_ids", "global.thinking_model_blacklist":
		var models []*string
		if err := common.UnmarshalJsonStr(value, &models); err != nil || models == nil {
			return fmt.Errorf("expected model names")
		}
		for _, name := range models {
			if name == nil || strings.TrimSpace(*name) == "" {
				return fmt.Errorf("empty model name")
			}
			if pattern, ok := strings.CutPrefix(strings.TrimSpace(*name), "re:"); ok && key == "global.thinking_model_blacklist" {
				if _, err := regexp.Compile(pattern); err != nil || pattern == "" {
					return fmt.Errorf("invalid model pattern")
				}
			}
		}
	case "global.chat_completions_to_responses_policy":
		var fields map[string]any
		if err := common.UnmarshalJsonStr(value, &fields); err != nil || fields == nil {
			return fmt.Errorf("expected a routing policy object")
		}
		for field, v := range fields {
			switch field {
			case "enabled", "all_channels":
				if _, ok := v.(bool); !ok {
					return fmt.Errorf("expected boolean for %s", field)
				}
			case "channel_ids", "channel_types", "model_patterns":
				items, ok := v.([]any)
				if !ok || slices.Contains(items, nil) {
					return fmt.Errorf("invalid routing list %s", field)
				}
			default:
				return fmt.Errorf("unsupported routing field %q", field)
			}
		}
		var policy model_setting.ChatCompletionsToResponsesPolicy
		if err := common.UnmarshalJsonStr(value, &policy); err != nil {
			return err
		}
		for _, pattern := range policy.ModelPatterns {
			if _, err := regexp.Compile(pattern); err != nil {
				return err
			}
		}
	default:
		var entries map[string]any
		if err := common.UnmarshalJsonStr(value, &entries); err != nil || entries == nil {
			return fmt.Errorf("expected a JSON object")
		}
		return validateDataNodeRatios(key, entries)
	}
	return nil
}

func validateDataNodeRatios(key string, entries map[string]any) error {
	for name, entry := range entries {
		if strings.TrimSpace(name) == "" {
			return fmt.Errorf("empty model or group name")
		}
		switch key {
		case "GroupGroupRatio", "group_ratio_setting.group_special_usable_group":
			group, ok := entry.(map[string]any)
			if !ok {
				return fmt.Errorf("expected a nested group map")
			}
			nestedKey := "GroupRatio"
			if key == "group_ratio_setting.group_special_usable_group" {
				nestedKey = "UserUsableGroups"
			}
			if err := validateDataNodeRatios(nestedKey, group); err != nil {
				return err
			}
		case "UserUsableGroups":
			if _, ok := entry.(string); !ok {
				return fmt.Errorf("expected a group description")
			}
		default:
			ratio, ok := entry.(float64)
			if !ok || ratio < 0 || math.IsNaN(ratio) || math.IsInf(ratio, 0) {
				return fmt.Errorf("expected a finite non-negative price or ratio")
			}
		}
	}
	return nil
}
