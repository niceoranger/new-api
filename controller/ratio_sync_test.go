package controller

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/setting/billing_setting"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPricingSyncExpressionPriority(t *testing.T) {
	expression := `tier("base", p * 2 + c * 8 + cr * 0)`
	cases := []struct {
		name       string
		local      map[string]any
		source     map[string]any
		wantFields []string
	}{
		{"equal expressions suppress stale ratios", map[string]any{"billing_mode": map[string]string{"m": "tiered_expr"}, "billing_expr": map[string]string{"m": expression}}, map[string]any{"billing_mode": map[string]string{"m": "tiered_expr"}, "billing_expr": map[string]string{"m": expression}, "model_ratio": map[string]float64{"m": 3}, "model_price": map[string]float64{"m": 2}}, nil},
		{"local expression excludes legacy-only source", map[string]any{"billing_mode": map[string]string{"m": "tiered_expr"}, "billing_expr": map[string]string{"m": expression}}, map[string]any{"model_ratio": map[string]float64{"m": 3}, "completion_ratio": map[string]float64{"m": 2}}, nil},
		{"expression imports without legacy conflicts", map[string]any{"model_ratio": map[string]float64{"m": 1}}, map[string]any{"billing_mode": map[string]string{"m": "tiered_expr"}, "billing_expr": map[string]string{"m": expression}, "model_ratio": map[string]float64{"m": 3}, "model_price": map[string]float64{"m": 2}}, []string{"billing_mode", "billing_expr"}},
		{"inactive expression follows explicit ratio mode", map[string]any{"model_ratio": map[string]float64{"m": 1}}, map[string]any{"billing_mode": map[string]string{"m": "ratio"}, "billing_expr": map[string]string{"m": expression}, "model_ratio": map[string]float64{"m": 3}}, []string{"model_ratio"}},
		{"empty active expression never imports a false free price", map[string]any{}, map[string]any{"billing_mode": map[string]string{"m": "tiered_expr"}, "billing_expr": map[string]string{"m": " "}, "model_ratio": map[string]float64{"m": 0}}, nil},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			diff := buildDifferences(tt.local, []struct {
				name string
				data map[string]any
			}{{"source", tt.source}})
			fields := make([]string, 0, len(diff["m"]))
			for field := range diff["m"] {
				fields = append(fields, field)
			}
			assert.ElementsMatch(t, tt.wantFields, fields)
		})
	}
}

func TestRatioConfigExportsEffectiveExpressions(t *testing.T) {
	before := config.GlobalConfig.ExportAllConfigs()
	expose := ratio_setting.IsExposeRatioEnabled()
	t.Cleanup(func() {
		config.UpdateConfigFromMap(config.GlobalConfig.Get("billing_setting"), map[string]string{"billing_mode": before["billing_setting.billing_mode"], "billing_expr": before["billing_setting.billing_expr"]})
		ratio_setting.SetExposeRatioEnabled(expose)
	})
	config.UpdateConfigFromMap(config.GlobalConfig.Get("billing_setting"), map[string]string{"billing_mode": `{"sync-export":"tiered_expr"}`, "billing_expr": `{"sync-export":"tier(\"base\", p * 2)"}`})
	ratio_setting.SetExposeRatioEnabled(true)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/ratio_config", nil)
	GetRatioConfig(c)
	var response struct {
		Success bool
		Data    map[string]any
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	require.True(t, response.Success)
	assert.Equal(t, billing_setting.BillingModeTieredExpr, valueMap(response.Data["billing_mode"])["sync-export"])
	assert.Equal(t, `tier("base", p * 2)`, valueMap(response.Data["billing_expr"])["sync-export"])
}

const deepSeekPricingPage = `<table>
<tr><td colspan="3">模型</td><td>deepseek-flash<sup>(1)</sup></td><td>deepseek-v4-pro</td></tr>
<tr><td>模型版本</td><td>DeepSeek-V4.1-Flash-1214</td><td>DeepSeek-V4-Pro-0813</td></tr>
<tr><td>上下文长度</td><td colspan="2">1M</td></tr>
<tr><td>输出长度</td><td colspan="2">最大 384K</td></tr>
<tr><td>图像理解</td><td>支持</td><td>不支持</td></tr>
<tr><td rowspan="6">价格<sup>(2)</sup></td><td rowspan="2">百万tokens输入<br>（缓存命中）</td><td>空闲时段</td><td>0.02元</td><td>0.15元</td></tr>
<tr><td>高峰时段</td><td>0.04元</td><td>0.30元</td></tr>
<tr><td rowspan="2">百万tokens输入<br>（缓存未命中）</td><td>空闲时段</td><td>1元</td><td>4.5元</td></tr>
<tr><td>高峰时段</td><td>2元</td><td>9.0元</td></tr>
<tr><td rowspan="2">百万tokens输出</td><td>空闲时段</td><td>4元</td><td>13.5元</td></tr>
<tr><td>高峰时段</td><td>8元</td><td>27.0元</td></tr>
</table><p>北京时间周一至周五（不含中国法定节假日）9:00 - 12:00、14:00 - 18:00 为高峰时段</p>`

const openAICatalogPage = `# Models
## Featured models
- [GPT-6.3 Astra](/api/docs/models/gpt-6.3-astra.md): Our flagship model for your hardest projects
## Browse our full catalog of models
- [GPT-6.3 Astra](/api/docs/models/gpt-6.3-astra.md): Our flagship model for your hardest projects
- [GPT-Image-2.5 Flare](/api/docs/models/gpt-image-2.5-flare.md): Fast, high-quality everyday image generation
- [GPT-Image-2.5 Sunburst](/api/docs/models/gpt-image-2.5-sunburst.md): Our most capable model for image generation and editing
- [Unrelated](https://third-party.invalid/api/docs/models/gpt-test.md): Not an official model`

const openAIStandardPage = `# Pricing
<a id="text-tokens"></a>
For models and service tiers with **Long** rates, use **Short** for requests with up to 272,000 input tokens, including cached input. Above 272,000 input tokens, Long rates apply to all input and output tokens in that request.
Prices per 1M tokens.
Standard

### Standard pricing data

| Model | Short context input | Short context output | Short context cached input | Short context 30m write | Short context 12h write | Long context input | Long context output | Long context cached input | Long context 30m write | Long context 12h write |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| gpt-6.3-astra | $8.00 | $40.00 | $0.40 | $10.00 | $20.00 | $16.00 | $60.00 | $0.80 | $20.00 | $40.00 |

| Model | Input | Output | Cached input |
| --- | --- | --- | --- |
| gpt-5.2 | $1.75 | $14.00 | $0.175 |
| gpt-5.2-pro | $21.00 | $168.00 | - |

### Fast pricing data
| Model | Input | Output | Cached input |
| --- | --- | --- | --- |
| gpt-6.3-astra | $16.00 | $80.00 | $0.80 |

<a id="image-tokens"></a>
Prices per 1M tokens unless noted.
<a id="image-generation"></a>
Images
Speed
Standard

### Grouped Pricing Table data

| Model | Modality | Input | Output | Cached input |
| --- | --- | --- | --- | --- |
| gpt-image-2.5-sunburst | Image | $8.00 | $30.00 | $2.00 |
| gpt-image-2.5-sunburst | Text | $5.00 | - | $1.25 |
| gpt-image-2.5-flare | Text | $5.00 | - | $1.25 |
| gpt-image-2.5-flare | Image | $8.00 | $30.00 | $2.00 |

Batch
### Grouped Pricing Table data
| Model | Modality | Input | Output | Cached input |
| --- | --- | --- | --- | --- |
| gpt-image-2.5-sunburst | Image | $4.00 | $15.00 | $1.00 |
| gpt-image-2.5-sunburst | Text | $2.50 | - | $0.625 |`

func TestOfficialDocumentationPrices(t *testing.T) {
	catalog, err := openAIModelCatalog([]byte(openAICatalogPage))
	require.NoError(t, err)
	assert.Len(t, catalog, 3)
	assert.Equal(t, "Our flagship model for your hardest projects", catalog["gpt-6.3-astra"].Metadata.Description)
	assert.NotContains(t, catalog, "gpt-test")
	models, err := openAIPrices([]byte(openAIStandardPage))
	require.NoError(t, err)
	assert.NotContains(t, models, "gpt-image 2.5")
	assert.Equal(t, `len <= 272000 ? tier("standard", p * 8 + c * 40 + cr * 0.4 + cc * 10 + cc12h * 20) : tier("long_context", p * 16 + c * 60 + cr * 0.8 + cc * 20 + cc12h * 40)`, models["gpt-6.3-astra"].Expression)
	assert.Equal(t, `tier("standard", p * 1.75 + c * 14 + cr * 0.175)`, models["gpt-5.2"].Expression)
	assert.Empty(t, models["gpt-5.2-pro"].Expression)
	for _, name := range []string{"gpt-image-2.5-sunburst", "gpt-image-2.5-flare"} {
		assert.Equal(t, `tier("standard", p * 5 + cr * 1.25 + img * 8 + img_cr * 2 + c * 30)`, models[name].Expression)
	}
	for _, bad := range []string{"$0.80", "$60.00", "$10.00"} {
		models, err = openAIPrices([]byte(strings.ReplaceAll(openAIStandardPage, bad, "—")))
		require.NoError(t, err)
		assert.Empty(t, models["gpt-6.3-astra"].Expression, bad)
	}
	for _, bad := range []string{"Above 272,000", "Prices per 1M tokens.", "Short context 12h write", "### Standard pricing data", "Images\nSpeed\nStandard"} {
		_, err = openAIPrices([]byte(strings.ReplaceAll(openAIStandardPage, bad, "unknown")))
		assert.Error(t, err, bad)
	}
	for _, bad := range []string{"0.04元", "高峰时段", "百万tokens输出", "14:00", "9.0元", "模型版本"} {
		_, err = deepSeekDocument([]byte(strings.ReplaceAll(deepSeekPricingPage, bad, "$0")))
		assert.Error(t, err, bad)
	}
}

// Each test starts without a route remembered by an earlier run.
func resetOfficialDocsRoutes(t *testing.T) {
	t.Helper()
	officialDocsRoutes.Lock()
	previous := officialDocsRoutes.byDocument
	officialDocsRoutes.byDocument = make(map[int]string)
	officialDocsRoutes.Unlock()
	t.Cleanup(func() {
		officialDocsRoutes.Lock()
		officialDocsRoutes.byDocument = previous
		officialDocsRoutes.Unlock()
	})
}

func TestOfficialDocumentProxyRoutes(t *testing.T) {
	resetOfficialDocsRoutes(t)

	assert.Equal(t, "direct", officialRouteLabel(""))
	assert.Equal(t, "socks5://127.0.0.1:41100", officialRouteLabel("socks5://user:secret@127.0.0.1:41100"), "credentials never reach a report")
	assert.Equal(t, "proxy", officialRouteLabel("not a url"))

	doc := officialDocument{ID: -201}
	proxies := []string{"socks5://127.0.0.1:41100", "http://127.0.0.1:8080", "http://127.0.0.1:8081", "http://127.0.0.1:8082", "http://127.0.0.1:8083"}
	assert.Equal(t, []string{"", proxies[0], proxies[1], proxies[2], proxies[3]}, doc.routes(proxies), "the direct connection comes first and at most four proxies follow")
	officialDocsRoutes.byDocument[doc.ID] = proxies[1]
	assert.Equal(t, []string{proxies[1], "", proxies[0], proxies[2], proxies[3]}, doc.routes(proxies), "the proxy that last worked is reused first")
	officialDocsRoutes.byDocument[doc.ID] = "http://127.0.0.1:9999"
	assert.Equal(t, []string{"", proxies[0], proxies[1], proxies[2], proxies[3]}, doc.routes(proxies), "a proxy the site no longer uses is dropped")

	client, err := officialDocsProxyClient("socks5://127.0.0.1:41100")
	require.NoError(t, err)
	assert.Equal(t, officialDocsClient.Timeout, client.Timeout)
	assert.ErrorIs(t, client.CheckRedirect(nil, nil), http.ErrUseLastResponse, "a proxy must not lead to another host")
	transport, ok := client.Transport.(*http.Transport)
	require.True(t, ok)
	assert.Nil(t, transport.TLSClientConfig, "the publisher's certificate is still verified through a proxy")
	assert.Nil(t, transport.Proxy)
	assert.NotNil(t, transport.DialContext)
	_, err = officialDocsProxyClient("ftp://127.0.0.1:21")
	assert.Error(t, err)
}

func useOfficialDocsTransport(t *testing.T, respond roundTripperFunc) {
	t.Helper()
	previous := officialDocsClient
	client := *previous
	client.Transport = respond
	officialDocsClient = &client
	t.Cleanup(func() { officialDocsClient = previous })
}

func TestPricingSyncUsesOnlyVendorDocuments(t *testing.T) {
	modelManagementDB(t, "sqlite", "")
	t.Setenv("SYNC_UPSTREAM_BASE", "https://third-party.invalid")
	var sources struct{ Data []dto.SyncableChannel }
	modelManagementRequest(t, GetSyncableChannels, http.MethodGet, "/api/ratio_sync/channels", nil, &sources)
	require.Len(t, sources.Data, 2)
	assert.Equal(t, "https://developers.openai.com/api/docs/pricing.md", sources.Data[0].BaseURL)
	assert.Equal(t, "https://api-docs.deepseek.com/zh-cn/quick_start/pricing/", sources.Data[1].BaseURL)
	useOfficialDocsTransport(t, func(r *http.Request) (*http.Response, error) {
		assert.Empty(t, r.Header.Get("Authorization"))
		switch r.URL.String() {
		case sources.Data[0].BaseURL, "https://developers.openai.com/api/docs/models.md":
			assert.Equal(t, "text/markdown", r.Header.Get("Accept"))
			return &http.Response{StatusCode: 302, Status: "302 Found", Header: http.Header{"Location": {"https://third-party.invalid"}}, Body: http.NoBody}, nil
		case sources.Data[1].BaseURL:
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(deepSeekPricingPage))}, nil
		default:
			t.Errorf("unexpected request: %s", r.URL)
			return nil, http.ErrNotSupported
		}
	})
	for _, body := range []map[string]any{
		{"channel_ids": []int{1}}, {"channel_ids": []int{-100, -101}}, {"channel_ids": []int{-202, -202}}, {"channel_ids": []int{-203}},
		{"channel_ids": []int{-202}, "upstreams": []map[string]any{{"base_url": "https://third-party.invalid"}}},
	} {
		resp := modelManagementRequest(t, FetchUpstreamRatios, http.MethodPost, "/api/ratio_sync/fetch", body, nil)
		require.Equal(t, http.StatusBadRequest, resp.Code)
	}
	var response struct {
		Success bool
		Data    struct {
			Differences map[string]map[string]dto.DifferenceItem
			Prices      map[string]struct{ Upstreams map[string]map[string]any }
			TestResults []dto.TestResult `json:"test_results"`
		}
	}
	body := map[string]any{"channel_ids": []int{-201, -202}, "include_unchanged": true}
	resp := modelManagementRequest(t, FetchUpstreamRatios, http.MethodPost, "/api/ratio_sync/fetch", body, &response)
	require.True(t, response.Success, resp.Body.String())
	require.Len(t, response.Data.TestResults, 2)
	assert.Equal(t, "error", response.Data.TestResults[0].Status)
	require.Equal(t, "success", response.Data.TestResults[1].Status, response.Data.TestResults[1].Error)
	for name, original := range map[string]string{"DeepSeek-V4.1-Flash-1214": "deepseek-flash", "DeepSeek-V4-Pro-0813": "deepseek-v4-pro"} {
		expected, ok := billing_setting.GetBuiltinBillingExpr(original)
		require.True(t, ok)
		assert.Equal(t, map[string]any{"billing_mode": "tiered_expr", "billing_expr": expected}, response.Data.Prices[name].Upstreams["DeepSeek(-202)"])
		assert.Contains(t, response.Data.Differences, name)
		assert.Contains(t, response.Data.Prices, original)
		assert.NotContains(t, response.Data.Differences, original)
	}
	source, items, _, err := fetchMetadataCatalog(t.Context(), "zh")
	require.NoError(t, err)
	assert.NotEmpty(t, source.Documents[0].Error)
	assert.Equal(t, "DeepSeek", items["DeepSeek-V4.1-Flash-1214"].Vendor)
	assert.Equal(t, "图像理解", items["deepseek-flash"].Tags)
	assert.Empty(t, items["deepseek-v4-pro"].Tags)
	assert.Contains(t, items["deepseek-flash"].Description, "1M")
	assert.Equal(t, model.NameRuleExact, items["deepseek-flash"].NameRule)
}
