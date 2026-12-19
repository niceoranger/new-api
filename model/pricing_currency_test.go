package model

import (
	"testing"

	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/stretchr/testify/assert"
)

func TestModelPricingCurrencyClassifiesChineseVendorsOnly(t *testing.T) {
	for model, want := range map[string]string{
		"deepseek-flash":         PricingCurrencyCNY,
		"Qwen3-235B-A22B":        PricingCurrencyCNY,
		"glm-4.5":                PricingCurrencyCNY,
		"ERNIE-4.0-8K":           PricingCurrencyCNY,
		"SparkDesk-v3.5":         PricingCurrencyCNY,
		"yi-large":               PricingCurrencyCNY,
		"Embedding-V1":           PricingCurrencyCNY,
		"doubao-seed-1-6-250615": PricingCurrencyCNY,
		"kling-v2-master":        PricingCurrencyCNY,
		// Vendor-path names are listed in USD whatever the vendor.
		"deepseek-ai/DeepSeek-V3.1": PricingCurrencyUSD,
		"Qwen/Qwen3-Coder-480B":     PricingCurrencyUSD,
		// A foreign name must not match a Chinese vendor by substring.
		"voyage-3-large":  PricingCurrencyUSD,
		"gpt-6.3-astra":   PricingCurrencyUSD,
		"claude-opus-4-8": PricingCurrencyUSD,
	} {
		assert.Equal(t, want, ModelPricingCurrency(model), model)
	}
}

func TestPricingRowsCarryTheirPriceCurrency(t *testing.T) {
	resetPricingEndpointTestTables(t)
	insertPricingEndpointChannel(t, 201, constant.ChannelTypeOpenAI, dto.ChannelOtherSettings{})
	for _, model := range []string{"gpt-6.3-astra", "deepseek-flash", "deepseek-ai/DeepSeek-V3.1"} {
		insertPricingEndpointAbility(t, 201, model)
	}

	currencies := make(map[string]string)
	for _, pricing := range GetPricing() {
		currencies[pricing.ModelName] = pricing.PriceCurrency
	}
	assert.Equal(t, map[string]string{
		"gpt-6.3-astra":             PricingCurrencyUSD,
		"deepseek-flash":            PricingCurrencyCNY,
		"deepseek-ai/DeepSeek-V3.1": PricingCurrencyUSD,
	}, currencies)
}
