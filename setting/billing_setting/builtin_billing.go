package billing_setting

import "github.com/QuantumNous/new-api/constant"

// DeepSeekPeak is DeepSeek's peak window: Monday to Friday, 09:00-12:00 and
// 14:00-18:00 Beijing time. The Chinese public holidays DeepSeek bills
// off-peak are not known in advance and bill at peak here.
const DeepSeekPeak = `weekday("Asia/Shanghai") >= 1 && weekday("Asia/Shanghai") <= 5 && ((hour("Asia/Shanghai") >= 9 && hour("Asia/Shanghai") < 12) || (hour("Asia/Shanghai") >= 14 && hour("Asia/Shanghai") < 18))`

const deepSeekFlashExpr = DeepSeekPeak + ` ? tier("peak", p * 2 + cr * 0.04 + c * 8) : tier("off_peak", p * 1 + cr * 0.02 + c * 4)`

// Built-in token prices are the vendor's list price per million tokens in the
// currency the vendor publishes it in: USD, or CNY for Chinese vendors (see
// model.ModelPricingCurrency). The site bills ¥1 the same as $1, so a CNY
// price charges as many units as the same number of dollars would. Keep new
// model defaults here instead of splitting them across the legacy ratio tables.
var builtinBillingExpr = map[string]string{
	// https://developers.openai.com/api/docs/pricing (Standard, 2026-09-09).
	// The Images API reports image output in output_tokens, normalized to c.
	"gpt-image-2":            `tier("standard", p * 5 + cr * 1.25 + img * 8 + img_cr * 2 + c * 30)`,
	"gpt-image-2.5-sunburst": `tier("standard", p * 5 + cr * 1.25 + img * 8 + img_cr * 2 + c * 30)`,
	"gpt-image-2.5-flare":    `tier("standard", p * 5 + cr * 1.25 + img * 8 + img_cr * 2 + c * 30)`,
	// https://developers.openai.com/api/docs/pricing (Standard, 2026-12-18).
	// Cached input counts toward 272K; the long rate covers the entire request.
	// Only the 30m cache write is listed: the unchanged 12h write is twice its
	// price and the engine bills it at that fixed multiple without a separate term.
	"gpt-6.3-astra": `len <= 272000 ? tier("standard", p * 8 + c * 40 + cr * 0.4 + cc * 10) : tier("long_context", p * 16 + c * 60 + cr * 0.8 + cc * 20)`,
	// https://developers.openai.com/api/docs/models/gpt-6-astra
	// https://developers.openai.com/api/docs/pricing (Standard, 2026-10-22):
	// cc is the 30m cache write. The long-context rates apply to the whole
	// request.
	// Do not infer service-tier discounts from incoming request parameters:
	// channels filter service_tier by default, so it may not reach the upstream.
	"gpt-6-astra": `len <= 272000 ? tier("standard", p * 10 + c * 50 + cr * 1 + cc * 12.5) : tier("long_context", p * 20 + c * 75 + cr * 2 + cc * 25)`,
	// https://api-docs.deepseek.com/zh-cn/quick_start/pricing (2026-12-18), in
	// CNY: peak ¥2 cache miss, ¥0.04 cache hit, ¥8 output; off-peak is half.
	// deepseek-v4-flash and deepseek-v4-flash-vision-exp run on V4.1 Flash and
	// bill at the Flash price. Images bill as input tokens, and there is no
	// cache-write price.
	"deepseek-flash":               deepSeekFlashExpr,
	"deepseek-v4-flash":            deepSeekFlashExpr,
	"deepseek-v4-flash-vision-exp": deepSeekFlashExpr,
	// Peak ¥9 cache miss, ¥0.30 cache hit, ¥27 output; off-peak is half.
	"deepseek-v4-pro": DeepSeekPeak + ` ? tier("peak", p * 9 + cr * 0.3 + c * 27) : tier("off_peak", p * 4.5 + cr * 0.15 + c * 13.5)`,
	// The Search and Fetch API routing names: ¥5 per 1,000 successful requests
	// each, the same pricing page. The calls carry no tokens.
	constant.DeepSeekSearchModel: `tier("request", fixed(0.005))`,
	constant.DeepSeekFetchModel:  `tier("request", fixed(0.005))`,
}
