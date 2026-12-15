package controller

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/Calcium-Ion/go-epay/epay"
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/waffo-com/waffo-go/core"
)

func confirmPaymentComplianceForTest(t *testing.T) {
	t.Helper()
	paymentSetting := operation_setting.GetPaymentSetting()
	originalConfirmed := paymentSetting.ComplianceConfirmed
	originalTermsVersion := paymentSetting.ComplianceTermsVersion
	t.Cleanup(func() {
		paymentSetting.ComplianceConfirmed = originalConfirmed
		paymentSetting.ComplianceTermsVersion = originalTermsVersion
	})
	paymentSetting.ComplianceConfirmed = true
	paymentSetting.ComplianceTermsVersion = operation_setting.CurrentComplianceTermsVersion
}

func TestStripeWebhookEnabledRequiresTopUpAndWebhookConfig(t *testing.T) {
	confirmPaymentComplianceForTest(t)
	originalAPISecret := setting.StripeApiSecret
	originalWebhookSecret := setting.StripeWebhookSecret
	originalPriceID := setting.StripePriceId
	t.Cleanup(func() {
		setting.StripeApiSecret = originalAPISecret
		setting.StripeWebhookSecret = originalWebhookSecret
		setting.StripePriceId = originalPriceID
	})

	setting.StripeWebhookSecret = ""
	setting.StripeApiSecret = "sk_test_123"
	setting.StripePriceId = "price_123"
	require.False(t, isStripeWebhookEnabled())

	setting.StripeWebhookSecret = "whsec_test"
	require.True(t, isStripeWebhookEnabled())

	setting.StripePriceId = ""
	require.True(t, isStripeWebhookEnabled(), "in-flight webhooks must survive a disabled top-up channel")
}

func TestCreemWebhookEnabledRequiresTopUpAndWebhookConfig(t *testing.T) {
	confirmPaymentComplianceForTest(t)
	originalAPIKey := setting.CreemApiKey
	originalProducts := setting.CreemProducts
	originalWebhookSecret := setting.CreemWebhookSecret
	t.Cleanup(func() {
		setting.CreemApiKey = originalAPIKey
		setting.CreemProducts = originalProducts
		setting.CreemWebhookSecret = originalWebhookSecret
	})

	setting.CreemWebhookSecret = ""
	setting.CreemApiKey = "creem_api_key"
	setting.CreemProducts = `[{"productId":"prod_123"}]`
	require.False(t, isCreemWebhookEnabled())

	setting.CreemWebhookSecret = "creem_secret"
	require.True(t, isCreemWebhookEnabled())

	setting.CreemProducts = "[]"
	require.True(t, isCreemWebhookEnabled(), "in-flight webhooks must survive an emptied product list")
}

func TestWaffoWebhookEnabledRequiresTopUpAndWebhookConfig(t *testing.T) {
	confirmPaymentComplianceForTest(t)
	originalEnabled := setting.WaffoEnabled
	originalSandbox := setting.WaffoSandbox
	originalAPIKey := setting.WaffoApiKey
	originalPrivateKey := setting.WaffoPrivateKey
	originalPublicCert := setting.WaffoPublicCert
	originalSandboxAPIKey := setting.WaffoSandboxApiKey
	originalSandboxPrivateKey := setting.WaffoSandboxPrivateKey
	originalSandboxPublicCert := setting.WaffoSandboxPublicCert
	t.Cleanup(func() {
		setting.WaffoEnabled = originalEnabled
		setting.WaffoSandbox = originalSandbox
		setting.WaffoApiKey = originalAPIKey
		setting.WaffoPrivateKey = originalPrivateKey
		setting.WaffoPublicCert = originalPublicCert
		setting.WaffoSandboxApiKey = originalSandboxAPIKey
		setting.WaffoSandboxPrivateKey = originalSandboxPrivateKey
		setting.WaffoSandboxPublicCert = originalSandboxPublicCert
	})

	setting.WaffoEnabled = true
	setting.WaffoSandbox = false
	setting.WaffoApiKey = ""
	setting.WaffoPrivateKey = "private"
	setting.WaffoPublicCert = "public"
	require.False(t, isWaffoWebhookEnabled())

	setting.WaffoApiKey = "api"
	require.True(t, isWaffoWebhookEnabled())

	setting.WaffoEnabled = false
	require.True(t, isWaffoWebhookEnabled(), "in-flight webhooks must survive a disabled top-up channel")

	setting.WaffoEnabled = true
	setting.WaffoSandbox = true
	setting.WaffoSandboxApiKey = ""
	setting.WaffoSandboxPrivateKey = "sandbox_private"
	setting.WaffoSandboxPublicCert = "sandbox_public"
	require.False(t, isWaffoWebhookEnabled())

	setting.WaffoSandboxApiKey = "sandbox_api"
	require.True(t, isWaffoWebhookEnabled())
}

func TestWaffoPancakeWebhookEnabledRequiresTopUpAndWebhookConfig(t *testing.T) {
	confirmPaymentComplianceForTest(t)
	originalMerchantID := setting.WaffoPancakeMerchantID
	originalPrivateKey := setting.WaffoPancakePrivateKey
	originalProductID := setting.WaffoPancakeProductID
	t.Cleanup(func() {
		setting.WaffoPancakeMerchantID = originalMerchantID
		setting.WaffoPancakePrivateKey = originalPrivateKey
		setting.WaffoPancakeProductID = originalProductID
	})

	// Presence of all three credentials enables the gateway. Webhook public
	// keys are bundled in the SDK and there is no separate Enabled toggle —
	// clear any of the three fields to disable.
	setting.WaffoPancakeMerchantID = ""
	setting.WaffoPancakePrivateKey = "private"
	setting.WaffoPancakeProductID = "product"
	require.False(t, isWaffoPancakeWebhookEnabled())

	setting.WaffoPancakeMerchantID = "merchant"
	require.True(t, isWaffoPancakeWebhookEnabled())

	setting.WaffoPancakeProductID = ""
	require.False(t, isWaffoPancakeWebhookEnabled())

	setting.WaffoPancakeProductID = "product"
	setting.WaffoPancakePrivateKey = ""
	require.False(t, isWaffoPancakeWebhookEnabled())
}

func TestEpayWebhookEnabledRequiresTopUpAndWebhookConfig(t *testing.T) {
	confirmPaymentComplianceForTest(t)
	originalPayAddress := operation_setting.PayAddress
	originalEpayID := operation_setting.EpayId
	originalEpayKey := operation_setting.EpayKey
	paymentSetting := operation_setting.GetPaymentSetting()
	originalSignType := paymentSetting.EpaySignType
	originalMerchantPrivateKey := paymentSetting.EpayMerchantPrivateKey
	originalPlatformPublicKey := paymentSetting.EpayPlatformPublicKey
	originalPayMethods := operation_setting.PayMethods
	t.Cleanup(func() {
		operation_setting.PayAddress = originalPayAddress
		operation_setting.EpayId = originalEpayID
		operation_setting.EpayKey = originalEpayKey
		paymentSetting.EpaySignType = originalSignType
		paymentSetting.EpayMerchantPrivateKey = originalMerchantPrivateKey
		paymentSetting.EpayPlatformPublicKey = originalPlatformPublicKey
		operation_setting.PayMethods = originalPayMethods
	})

	operation_setting.PayAddress = "https://pay.example.com"
	operation_setting.EpayId = "epay_id"
	operation_setting.EpayKey = ""
	paymentSetting.EpaySignType = operation_setting.EpaySignTypeMD5
	operation_setting.PayMethods = []map[string]string{{"type": "alipay"}}
	require.False(t, isEpayWebhookEnabled())

	operation_setting.EpayKey = "epay_key"
	require.True(t, isEpayWebhookEnabled())

	operation_setting.PayMethods = nil
	require.True(t, isEpayWebhookEnabled(), "in-flight webhooks must survive an emptied payment method list")

	// RSA needs both keys, and the MD5 key no longer counts.
	operation_setting.PayMethods = []map[string]string{{"type": "alipay"}}
	paymentSetting.EpaySignType = operation_setting.EpaySignTypeRSA
	paymentSetting.EpayMerchantPrivateKey = "merchant_private_key"
	paymentSetting.EpayPlatformPublicKey = ""
	require.False(t, isEpayWebhookEnabled())

	paymentSetting.EpayPlatformPublicKey = "platform_public_key"
	operation_setting.EpayKey = ""
	require.True(t, isEpayWebhookEnabled())
}

// epayCallbackCase is one callback sent to every Epay callback endpoint.
type epayCallbackCase struct {
	name         string
	params       map[string]string
	validPending bool
}

// setupEpayCallbackTest configures an Epay gateway and leaves model.DB nil:
// rejected callbacks and valid non-success events must never reach settlement,
// so an accidental attempt to settle fails the test.
func setupEpayCallbackTest(t *testing.T) {
	t.Helper()
	confirmPaymentComplianceForTest(t)
	originalPayAddress := operation_setting.PayAddress
	originalEpayID := operation_setting.EpayId
	originalEpayKey := operation_setting.EpayKey
	paymentSetting := operation_setting.GetPaymentSetting()
	originalSignType := paymentSetting.EpaySignType
	originalMerchantPrivateKey := paymentSetting.EpayMerchantPrivateKey
	originalPlatformPublicKey := paymentSetting.EpayPlatformPublicKey
	originalPayMethods := operation_setting.PayMethods
	originalServerAddress := system_setting.ServerAddress
	originalDB := model.DB
	t.Cleanup(func() {
		operation_setting.PayAddress = originalPayAddress
		operation_setting.EpayId = originalEpayID
		operation_setting.EpayKey = originalEpayKey
		paymentSetting.EpaySignType = originalSignType
		paymentSetting.EpayMerchantPrivateKey = originalMerchantPrivateKey
		paymentSetting.EpayPlatformPublicKey = originalPlatformPublicKey
		operation_setting.PayMethods = originalPayMethods
		system_setting.ServerAddress = originalServerAddress
		model.DB = originalDB
	})
	operation_setting.PayAddress = "https://pay.example.com"
	operation_setting.EpayId = "epay_id"
	operation_setting.PayMethods = []map[string]string{{"type": "alipay"}}
	system_setting.ServerAddress = "https://dashboard.example.com"
	model.DB = nil
}

// assertEpayCallbacksVerifyBeforeSettlement sends each callback to the top-up
// and subscription endpoints by GET and POST. Only a valid pending callback is
// accepted; every other callback is rejected.
func assertEpayCallbacksVerifyBeforeSettlement(t *testing.T, cases []epayCallbackCase) {
	t.Helper()
	endpoints := []struct {
		name             string
		path             string
		handler          gin.HandlerFunc
		status           int
		rejectedBody     string
		pendingBody      string
		rejectedLocation string
		pendingLocation  string
	}{
		{
			name: "topup notify", path: "/api/user/epay/notify", handler: EpayNotify,
			status: http.StatusOK, rejectedBody: "fail", pendingBody: "success",
		},
		{
			name: "subscription notify", path: "/api/subscription/epay/notify", handler: SubscriptionEpayNotify,
			status: http.StatusOK, rejectedBody: "fail", pendingBody: "fail",
		},
		{
			name: "subscription return", path: "/api/subscription/epay/return", handler: SubscriptionEpayReturn,
			status:           http.StatusFound,
			rejectedLocation: "https://dashboard.example.com/wallet?pay=fail",
			pendingLocation:  "https://dashboard.example.com/wallet?pay=pending",
		},
	}
	router := gin.New()
	for _, endpoint := range endpoints {
		router.Any(endpoint.path, endpoint.handler)
	}
	for _, endpoint := range endpoints {
		for _, method := range []string{http.MethodGet, http.MethodPost} {
			for _, tc := range cases {
				t.Run(endpoint.name+"/"+method+"/"+tc.name, func(t *testing.T) {
					params := url.Values{}
					for key, value := range tc.params {
						params.Set(key, value)
					}
					request := httptest.NewRequest(method, endpoint.path+"?"+params.Encode(), nil)
					if method == http.MethodPost {
						request = httptest.NewRequest(method, endpoint.path, strings.NewReader(params.Encode()))
						request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
					}
					recorder := httptest.NewRecorder()
					require.NotPanics(t, func() { router.ServeHTTP(recorder, request) })
					assert.Equal(t, endpoint.status, recorder.Code)
					wantBody, wantLocation := endpoint.rejectedBody, endpoint.rejectedLocation
					if tc.validPending {
						wantBody, wantLocation = endpoint.pendingBody, endpoint.pendingLocation
					}
					if wantBody != "" {
						assert.Equal(t, wantBody, recorder.Body.String())
					}
					assert.Equal(t, wantLocation, recorder.Header().Get("Location"))
				})
			}
		}
	}
}

// newEpayRSAKeyPairForTest returns a throwaway key pair as single-line Base64
// text, the format Epay merchant consoles show.
func newEpayRSAKeyPairForTest(t *testing.T) (string, string) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	privateDER, err := x509.MarshalPKCS8PrivateKey(key)
	require.NoError(t, err)
	publicDER, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	require.NoError(t, err)
	return base64.StdEncoding.EncodeToString(privateDER), base64.StdEncoding.EncodeToString(publicDER)
}

func TestEpayCallbacksVerifyBeforeSettlement(t *testing.T) {
	setupEpayCallbackTest(t)
	paymentSetting := operation_setting.GetPaymentSetting()
	paymentSetting.EpaySignType = operation_setting.EpaySignTypeMD5
	operation_setting.EpayKey = "test-key"
	require.True(t, isEpayWebhookEnabled())

	// Both ambiguous maps below had this same valid signing string in v0.0.4.
	// This must fail because of parameter ambiguity, not a mismatched signature.
	ambiguousSign := epay.MD5String("money=1.00&name=item&out_trade_no=other&out_trade_no=order&pid=epay_id&trade_status=TRADE_SUCCESS&type=alipay", "test-key")
	pendingSign := epay.MD5String("money=1.00&name=item%26other&out_trade_no=order&pid=epay_id&trade_status=WAIT_BUYER_PAY&type=alipay", "test-key")
	rows := []struct {
		name         string
		productName  string
		tradeNo      string
		status       string
		sign         string
		validPending bool
	}{
		{"separator in product name", "item&out_trade_no=other", "order", epay.StatusTradeSuccess, ambiguousSign, false},
		{"separator in order number", "item", "other&out_trade_no=order", epay.StatusTradeSuccess, ambiguousSign, false},
		{"invalid signature", "item", "order", epay.StatusTradeSuccess, "invalid", false},
		{"missing signature", "item", "order", epay.StatusTradeSuccess, "", false},
		{"valid pending with literal percent escape", "item%26other", "order", "WAIT_BUYER_PAY", pendingSign, true},
	}
	cases := make([]epayCallbackCase, 0, len(rows))
	for _, row := range rows {
		params := map[string]string{
			"pid": "epay_id", "type": "alipay", "money": "1.00",
			"name": row.productName, "out_trade_no": row.tradeNo,
			"trade_status": row.status, "sign_type": "MD5",
		}
		if row.sign != "" {
			params["sign"] = row.sign
		}
		cases = append(cases, epayCallbackCase{name: row.name, params: params, validPending: row.validPending})
	}
	assertEpayCallbacksVerifyBeforeSettlement(t, cases)
}

func TestEpayRSAModeSignsOrdersAndVerifiesCallbacks(t *testing.T) {
	setupEpayCallbackTest(t)
	paymentSetting := operation_setting.GetPaymentSetting()
	merchantPrivateKey, merchantPublicKey := newEpayRSAKeyPairForTest(t)
	platformPrivateKey, platformPublicKey := newEpayRSAKeyPairForTest(t)
	paymentSetting.EpaySignType = operation_setting.EpaySignTypeRSA
	// A leftover MD5 key must not be accepted once RSA is selected.
	operation_setting.EpayKey = "test-key"
	paymentSetting.EpayMerchantPrivateKey = merchantPrivateKey
	paymentSetting.EpayPlatformPublicKey = platformPublicKey
	require.True(t, isEpayWebhookEnabled())

	client := GetEpayClient()
	require.NotNil(t, client)
	notifyURL, err := url.Parse("https://dashboard.example.com/api/user/epay/notify")
	require.NoError(t, err)
	returnURL, err := url.Parse("https://dashboard.example.com/usage-logs")
	require.NoError(t, err)
	paymentURL, order, err := client.Purchase(&epay.PurchaseArgs{
		Type: "alipay", ServiceTradeNo: "order", Name: "TUC1", Money: "1.00",
		Device: epay.PC, NotifyUrl: notifyURL, ReturnUrl: returnURL,
	})
	require.NoError(t, err)
	assert.Equal(t, "https://pay.example.com/api/pay/submit", paymentURL)
	assert.Equal(t, epay.SignTypeRSA, order["sign_type"])

	// The platform side holds the merchant public key and signs callbacks with its own private key.
	platform, err := epay.NewClient(&epay.Config{
		PartnerID: "epay_id", SignType: epay.SignTypeRSA,
		MerchantPrivateKey: platformPrivateKey, PlatformPublicKey: merchantPublicKey,
	}, "https://pay.example.com")
	require.NoError(t, err)
	verifiedOrder, err := platform.Verify(order)
	require.NoError(t, err)
	assert.True(t, verifiedOrder.VerifyStatus)

	pending, err := platform.SignParams(map[string]string{
		"type": "alipay", "money": "1.00", "name": "item", "out_trade_no": "order", "trade_status": "WAIT_BUYER_PAY",
	})
	require.NoError(t, err)
	paidFields := map[string]string{
		"type": "alipay", "money": "1.00", "name": "item", "out_trade_no": "order", "trade_status": epay.StatusTradeSuccess,
	}
	paid, err := platform.SignParams(paidFields)
	require.NoError(t, err)
	tampered := maps.Clone(paid)
	tampered["money"] = "100.00"
	merchantSigned, err := client.SignParams(paidFields)
	require.NoError(t, err)
	md5Client, err := epay.NewClient(&epay.Config{PartnerID: "epay_id", Key: "test-key"}, "https://pay.example.com")
	require.NoError(t, err)
	md5Signed, err := md5Client.SignParams(paidFields)
	require.NoError(t, err)
	unsigned := maps.Clone(paid)
	delete(unsigned, "sign")

	assertEpayCallbacksVerifyBeforeSettlement(t, []epayCallbackCase{
		{name: "valid pending signed by platform", params: pending, validPending: true},
		{name: "tampered amount", params: tampered},
		{name: "signed with merchant key", params: merchantSigned},
		{name: "MD5 signature in RSA mode", params: md5Signed},
		{name: "missing signature", params: unsigned},
	})
}

func TestUpdateOptionValidatesEpaySignSettings(t *testing.T) {
	db := setupModelListControllerTestDB(t)
	require.NoError(t, db.AutoMigrate(&model.Option{}))
	originalOptionMap := common.OptionMap
	paymentSetting := operation_setting.GetPaymentSetting()
	originalSignType := paymentSetting.EpaySignType
	originalMerchantPrivateKey := paymentSetting.EpayMerchantPrivateKey
	originalPlatformPublicKey := paymentSetting.EpayPlatformPublicKey
	t.Cleanup(func() {
		common.OptionMap = originalOptionMap
		paymentSetting.EpaySignType = originalSignType
		paymentSetting.EpayMerchantPrivateKey = originalMerchantPrivateKey
		paymentSetting.EpayPlatformPublicKey = originalPlatformPublicKey
	})
	// A site upgraded from an MD5-only release has no saved RSA settings.
	common.OptionMap = map[string]string{
		operation_setting.EpaySignTypeOptionKey:           operation_setting.EpaySignTypeMD5,
		operation_setting.EpayMerchantPrivateKeyOptionKey: "",
		operation_setting.EpayPlatformPublicKeyOptionKey:  "",
	}
	paymentSetting.EpaySignType = operation_setting.EpaySignTypeMD5
	paymentSetting.EpayMerchantPrivateKey = ""
	paymentSetting.EpayPlatformPublicKey = ""
	signTypeKey := operation_setting.EpaySignTypeOptionKey
	privateKeyKey := operation_setting.EpayMerchantPrivateKeyOptionKey
	publicKeyKey := operation_setting.EpayPlatformPublicKeyOptionKey
	merchantPrivateKey, _ := newEpayRSAKeyPairForTest(t)
	_, platformPublicKey := newEpayRSAKeyPairForTest(t)
	const privateKeyError = "The Epay merchant private key is missing or invalid"
	const publicKeyError = "The Epay platform public key is missing or invalid"

	steps := []struct {
		name      string
		key       string
		value     string
		wantError string
	}{
		{"unknown signature type", signTypeKey, "SHA1", "Epay signature type must be MD5 or RSA"},
		{"RSA before keys are saved", signTypeKey, "RSA", privateKeyError},
		{"malformed private key", privateKeyKey, "not a key", privateKeyError},
		{"public key in the private key field", privateKeyKey, platformPublicKey, privateKeyError},
		{"save private key", privateKeyKey, merchantPrivateKey, ""},
		{"RSA before the public key is saved", signTypeKey, "RSA", publicKeyError},
		{"private key in the public key field", publicKeyKey, merchantPrivateKey, publicKeyError},
		{"save public key", publicKeyKey, platformPublicKey, ""},
		{"switch to RSA", signTypeKey, "RSA", ""},
		{"clear private key while RSA is active", privateKeyKey, "", privateKeyError},
		{"switch back to MD5", signTypeKey, "MD5", ""},
	}
	for _, step := range steps {
		err := model.UpdateOption(step.key, step.value)
		if step.wantError == "" {
			require.NoError(t, err, step.name)
			continue
		}
		require.Error(t, err, step.name)
		assert.Equal(t, step.wantError, err.Error(), step.name)
	}
	assert.Equal(t, operation_setting.EpaySignTypeMD5, paymentSetting.EpaySignType)
	assert.Equal(t, merchantPrivateKey, paymentSetting.EpayMerchantPrivateKey)
	assert.Equal(t, platformPublicKey, paymentSetting.EpayPlatformPublicKey)

	// The private key is never sent back to the settings page; the public key may be.
	recorder := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(recorder)
	context.Request = httptest.NewRequest(http.MethodGet, "/api/option/", nil)
	GetOptions(context)
	var response struct {
		Success bool           `json:"success"`
		Data    []model.Option `json:"data"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	require.True(t, response.Success)
	returned := make(map[string]string, len(response.Data))
	for _, option := range response.Data {
		returned[option.Key] = option.Value
	}
	assert.Equal(t, operation_setting.EpaySignTypeMD5, returned[signTypeKey])
	assert.Equal(t, platformPublicKey, returned[publicKeyKey])
	assert.NotContains(t, returned, privateKeyKey)
}

// apiErrorMessage decodes the success flag and message of a payment endpoint.
// Payment endpoints answer with {"message":"error","data":text}.
func apiErrorMessage(t *testing.T, body []byte) (bool, string) {
	t.Helper()
	var response struct {
		Success bool   `json:"success"`
		Message string `json:"message"`
		Data    string `json:"data"`
	}
	require.NoError(t, common.Unmarshal(body, &response))
	if response.Message == "" || response.Message == "error" {
		return response.Success, response.Data
	}
	return response.Success, response.Message
}

// TestPaymentChannelsRejectRequestsWithoutCompliance protects the gate that
// used to guard only some channels: with compliance withdrawn, no channel may
// create an order a later callback would refuse to settle.
func TestPaymentChannelsRejectRequestsWithoutCompliance(t *testing.T) {
	paymentSetting := operation_setting.GetPaymentSetting()
	originalCompliance := *paymentSetting
	originalPayAddress := operation_setting.PayAddress
	originalEpayID := operation_setting.EpayId
	originalEpayKey := operation_setting.EpayKey
	originalApiKey := setting.StripeApiSecret
	originalWebhookSecret := setting.StripeWebhookSecret
	originalPriceID := setting.StripePriceId
	originalCreemApiKey := setting.CreemApiKey
	originalCreemProducts := setting.CreemProducts
	originalCreemWebhookSecret := setting.CreemWebhookSecret
	originalWaffoEnabled := setting.WaffoEnabled
	originalWaffoApiKey := setting.WaffoApiKey
	originalWaffoPrivateKey := setting.WaffoPrivateKey
	originalWaffoPublicCert := setting.WaffoPublicCert
	originalPancakeMerchantID := setting.WaffoPancakeMerchantID
	originalPancakePrivateKey := setting.WaffoPancakePrivateKey
	originalPancakeProductID := setting.WaffoPancakeProductID
	t.Cleanup(func() {
		*paymentSetting = originalCompliance
		operation_setting.PayAddress = originalPayAddress
		operation_setting.EpayId = originalEpayID
		operation_setting.EpayKey = originalEpayKey
		setting.StripeApiSecret = originalApiKey
		setting.StripeWebhookSecret = originalWebhookSecret
		setting.StripePriceId = originalPriceID
		setting.CreemApiKey = originalCreemApiKey
		setting.CreemProducts = originalCreemProducts
		setting.CreemWebhookSecret = originalCreemWebhookSecret
		setting.WaffoEnabled = originalWaffoEnabled
		setting.WaffoApiKey = originalWaffoApiKey
		setting.WaffoPrivateKey = originalWaffoPrivateKey
		setting.WaffoPublicCert = originalWaffoPublicCert
		setting.WaffoPancakeMerchantID = originalPancakeMerchantID
		setting.WaffoPancakePrivateKey = originalPancakePrivateKey
		setting.WaffoPancakeProductID = originalPancakeProductID
	})

	// Every channel looks fully configured; only the compliance flag is off.
	operation_setting.PayAddress = "https://pay.example.com"
	operation_setting.EpayId = "epay_id"
	operation_setting.EpayKey = "epay_key"
	paymentSetting.EpaySignType = operation_setting.EpaySignTypeMD5
	operation_setting.PayMethods = []map[string]string{{"type": "alipay"}}
	setting.StripeApiSecret = "sk_test_123"
	setting.StripeWebhookSecret = "whsec_test"
	setting.StripePriceId = "price_123"
	setting.CreemApiKey = "creem_api_key"
	setting.CreemProducts = `[{"productId":"prod_123","price":10,"quota":500000}]`
	setting.CreemWebhookSecret = "creem_secret"
	setting.WaffoEnabled = true
	setting.WaffoApiKey = "waffo_api_key"
	setting.WaffoPrivateKey = "waffo_private_key"
	setting.WaffoPublicCert = "waffo_public_cert"
	setting.WaffoPancakeMerchantID = "pancake_merchant"
	setting.WaffoPancakePrivateKey = "pancake_private_key"
	setting.WaffoPancakeProductID = "pancake_product"

	paymentSetting.ComplianceConfirmed = false
	paymentSetting.ComplianceTermsVersion = ""

	cases := []struct {
		name string
		body string
		call func(*gin.Context)
	}{
		{name: "epay", body: `{"amount":10,"payment_method":"alipay"}`, call: RequestEpay},
		{name: "epay amount", body: `{"amount":10}`, call: RequestAmount},
		{name: "stripe", body: `{"amount":10,"payment_method":"stripe"}`, call: RequestStripePay},
		{name: "stripe amount", body: `{"amount":10,"payment_method":"stripe"}`, call: RequestStripeAmount},
		{name: "creem", body: `{"product_id":"prod_123","payment_method":"creem"}`, call: RequestCreemPay},
		{name: "waffo", body: `{"amount":10}`, call: RequestWaffoPay},
		{name: "waffo amount", body: `{"amount":10}`, call: RequestWaffoAmount},
		{name: "waffo pancake", body: `{"amount":10}`, call: RequestWaffoPancakePay},
		{name: "waffo pancake amount", body: `{"amount":10}`, call: RequestWaffoPancakeAmount},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			context, _ := gin.CreateTestContext(recorder)
			context.Request = httptest.NewRequest(http.MethodPost, "/api/user/pay", strings.NewReader(tc.body))
			context.Request.Header.Set("Content-Type", "application/json")
			context.Set("id", 1)
			require.NotPanics(t, func() { tc.call(context) })
			success, message := apiErrorMessage(t, recorder.Body.Bytes())
			assert.False(t, success, "the channel must not create an order without compliance: %s", recorder.Body.String())
			assert.Contains(t, message, "compliance")
		})
	}
}

func TestCreemSignatureNeverSkipsVerification(t *testing.T) {
	originalTestMode := setting.CreemTestMode
	t.Cleanup(func() { setting.CreemTestMode = originalTestMode })

	const payload = `{"eventType":"checkout.completed"}`
	const secret = "creem_secret"
	valid := generateCreemSignature(payload, secret)

	setting.CreemTestMode = true
	assert.False(t, verifyCreemSignature(payload, valid, ""), "test mode must not accept an unconfigured secret")
	assert.False(t, verifyCreemSignature(payload, "", secret), "an empty signature never passes")
	assert.False(t, verifyCreemSignature(payload, "forged", secret))
	assert.True(t, verifyCreemSignature(payload, valid, secret))
}

// TestPaymentPaidAmountMismatchIsRejected covers the comparison each channel now
// makes between what the gateway reports and what the order was created for.
func TestPaymentPaidAmountMismatchIsRejected(t *testing.T) {
	assert.True(t, epayPaidAmountMatches(73, "73.00"))
	assert.False(t, epayPaidAmountMatches(73, "0.01"))
	assert.False(t, epayPaidAmountMatches(73, "not-a-number"))

	assert.True(t, creemPaidAmountMatches(9.99, "USD", 999, 1099))
	assert.True(t, creemPaidAmountMatches(9.99, "USD", 1098, 999))
	assert.False(t, creemPaidAmountMatches(9.99, "USD", 998, 1098))
	// A currency without a fractional part is charged in whole units.
	assert.True(t, creemPaidAmountMatches(1000, "JPY", 1000, 1000))
	assert.False(t, creemPaidAmountMatches(1000, "JPY", 100000, 100000))

	waffoTopUp := &model.TopUp{Money: 12.5, Currency: "USD"}
	assert.True(t, waffoPaidAmountMatches(waffoTopUp, &core.PaymentNotificationResult{OrderAmount: "12.50", OrderCurrency: "USD"}))
	assert.False(t, waffoPaidAmountMatches(waffoTopUp, &core.PaymentNotificationResult{OrderAmount: "12.49", OrderCurrency: "USD"}))
	assert.False(t, waffoPaidAmountMatches(waffoTopUp, &core.PaymentNotificationResult{OrderAmount: "12.50", OrderCurrency: "EUR"}))

	pancakeEvent := func(amount, currency string) *service.WaffoPancakeWebhookEvent {
		return &service.WaffoPancakeWebhookEvent{Data: service.WaffoPancakeWebhookData{Amount: amount, Currency: currency}}
	}
	assert.True(t, waffoPancakePaidAmountMatches(12.5, pancakeEvent("12.50", "USD")))
	assert.False(t, waffoPancakePaidAmountMatches(12.5, pancakeEvent("12.50", "CNY")))
	assert.False(t, waffoPancakePaidAmountMatches(12.5, pancakeEvent("1.00", "USD")))

	// A plan session carries an inline price equal to the plan amount; tax may
	// raise only the charged total.
	assert.True(t, stripeSubscriptionPaidAmountMatches(9.99, "USD", "999", "999", "USD"))
	assert.True(t, stripeSubscriptionPaidAmountMatches(9.99, "USD", "999", "1089", "USD"))
	assert.False(t, stripeSubscriptionPaidAmountMatches(9.99, "USD", "899", "899", "USD"))
	assert.False(t, stripeSubscriptionPaidAmountMatches(9.99, "USD", "999", "999", "EUR"))
}

// TestCreemCheckoutRejectsRecurringProducts protects both the pre-checkout
// product lookup and the checkout response check, because a recurring product
// keeps billing after the one period this site delivers.
func TestCreemCheckoutRejectsRecurringProducts(t *testing.T) {
	originalApiKey := setting.CreemApiKey
	originalTestMode := setting.CreemTestMode
	originalTransport := creemHTTPTransport
	t.Cleanup(func() {
		setting.CreemApiKey = originalApiKey
		setting.CreemTestMode = originalTestMode
		creemHTTPTransport = originalTransport
	})
	setting.CreemApiKey = "creem_api_key"
	setting.CreemTestMode = true
	confirmPaymentComplianceForTest(t)
	originalProducts := setting.CreemProducts
	originalWebhookSecret := setting.CreemWebhookSecret
	t.Cleanup(func() {
		setting.CreemProducts = originalProducts
		setting.CreemWebhookSecret = originalWebhookSecret
	})
	setting.CreemProducts = `[{"productId":"prod_recurring","price":10,"quota":500000},{"productId":"prod_onetime","price":10,"quota":500000}]`
	setting.CreemWebhookSecret = "creem_secret"

	replies := map[string]string{
		"/v1/products/prod_recurring": `{"id":"prod_recurring","billing_type":"recurring","price":1000,"currency":"USD","status":"active"}`,
		"/v1/products/prod_onetime":   `{"id":"prod_onetime","billing_type":"onetime","price":1000,"currency":"USD","status":"active"}`,
		"/v1/checkouts":               `{"id":"ch_1","checkout_url":"https://checkout.creem.io/ch_1","subscription":{"id":"sub_1"},"order":{"type":"recurring"}}`,
	}
	creemHTTPTransport = roundTripperFunc(func(request *http.Request) (*http.Response, error) {
		body, ok := replies[request.URL.Path]
		if !ok {
			return &http.Response{StatusCode: http.StatusNotFound, Body: io.NopCloser(strings.NewReader(`{}`)), Header: make(http.Header)}, nil
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}, nil
	})

	pay := func(productID string) (bool, string) {
		recorder := httptest.NewRecorder()
		context, _ := gin.CreateTestContext(recorder)
		context.Request = httptest.NewRequest(http.MethodPost, "/api/user/creem/pay", strings.NewReader(`{"product_id":"`+productID+`","payment_method":"creem"}`))
		context.Request.Header.Set("Content-Type", "application/json")
		RequestCreemPay(context)
		return apiErrorMessage(t, recorder.Body.Bytes())
	}

	success, message := pay("prod_recurring")
	assert.False(t, success)
	assert.Contains(t, message, "one-time")

	// Creem can also answer a checkout with a subscription rather than an
	// order. That answer is refused before the customer sees the URL.
	_, err := genCreemLink(context.Background(), "creem-recurring", &CreemProduct{ProductId: "prod_onetime", Name: "Plan", Price: 10}, "buyer@example.com", "buyer")
	require.ErrorIs(t, err, errCreemRecurringProduct)

	product, err := lookupCreemProduct(context.Background(), "prod_recurring")
	require.NoError(t, err)
	assert.Equal(t, "recurring", product.BillingType)
	product, err = lookupCreemProduct(context.Background(), "prod_onetime")
	require.NoError(t, err)
	assert.Equal(t, "onetime", product.BillingType)
}

type roundTripperFunc func(*http.Request) (*http.Response, error)

func (f roundTripperFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return f(request)
}

func TestSubscriptionCheckoutRejectsMismatchedProducts(t *testing.T) {
	user := setupCnyEpayTopUpTest(t)
	require.NoError(t, model.DB.AutoMigrate(&model.SubscriptionPlan{}, &model.SubscriptionOrder{}))
	plan := model.SubscriptionPlan{Id: 38961, Title: "CNY", Enabled: true, Currency: "CNY", PriceAmount: 99, CreemProductId: "prod_plan"}
	require.NoError(t, model.DB.Create(&plan).Error)
	t.Cleanup(func() { require.NoError(t, model.PurgeSubscriptionPlanCache()) })
	prevKey, prevSecret, prevTransport := setting.CreemApiKey, setting.CreemWebhookSecret, creemHTTPTransport
	t.Cleanup(func() {
		setting.CreemApiKey, setting.CreemWebhookSecret, creemHTTPTransport = prevKey, prevSecret, prevTransport
	})
	setting.CreemApiKey, setting.CreemWebhookSecret = "test", "test"
	for _, product := range []string{
		`{"billing_type":"onetime","price":9900,"currency":"USD"}`,
		`{"billing_type":"onetime","price":10000,"currency":"CNY"}`,
	} {
		calls := 0
		creemHTTPTransport = roundTripperFunc(func(request *http.Request) (*http.Response, error) {
			calls++
			assert.Equal(t, "/v1/products/prod_plan", request.URL.Path)
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(product)), Header: make(http.Header)}, nil
		})
		w := doJSONRequest(t, SubscriptionRequestCreemPay, http.MethodPost, "/", user, nil, map[string]any{"plan_id": plan.Id})
		success, message := apiErrorMessage(t, w.Body.Bytes())
		assert.False(t, success)
		assert.Equal(t, "Failed to verify the Creem product", message)
		assert.Equal(t, 1, calls)
	}
	var count int64
	require.NoError(t, model.DB.Model(&model.SubscriptionOrder{}).Count(&count).Error)
	assert.Zero(t, count)
	w := doJSONRequest(t, CreateWaffoPancakeSubscriptionProduct, http.MethodPost, "/", user, nil, map[string]any{"currency": "CNY", "amount": "99.00", "name": "CNY"})
	success, message := apiErrorMessage(t, w.Body.Bytes())
	assert.False(t, success)
	assert.Equal(t, "Unsupported subscription currency", message)
}
