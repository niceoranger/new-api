package ratio_setting

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// Chinese vendors' legacy defaults are their CNY list prices: a ratio of 1 is
// ¥0.002 per 1K tokens, or ¥2 per 1M tokens, on this site.
func TestChineseVendorDefaultRatiosAreCNYListPrices(t *testing.T) {
	cnyPerThousandTokens := map[string]float64{
		"ERNIE-4.0-8K":   0.12,
		"qwen-turbo":     0.012,
		"qwen-plus":      0.14,
		"chatglm_turbo":  0.005,
		"glm-4":          0.1,
		"SparkDesk-v3.5": 0.018,
		"hunyuan":        0.1,
	}
	for model, want := range cnyPerThousandTokens {
		assert.InDelta(t, want, defaultModelRatio[model]*0.002, 1e-12, model)
	}
	assert.InDelta(t, 20, defaultModelRatio["yi-large"]*2, 1e-12)
	assert.InDelta(t, 2, defaultModelRatio["deepseek-chat"]*2, 1e-12)
	assert.Zero(t, defaultModelRatio["glm-4-flash"])
	// A USD-priced model keeps the USD scale: ratio × $2 per 1M tokens.
	assert.InDelta(t, 15, defaultModelRatio["claude-3-opus-20240229"]*2, 1e-12)
}
