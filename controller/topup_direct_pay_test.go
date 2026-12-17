package controller

import (
	"crypto"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/system_setting"

	"github.com/gin-gonic/gin"
	"github.com/go-pay/gopay/alipay"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/stripe/stripe-go/v81"
	"github.com/waffo-com/waffo-go/config"
	"github.com/waffo-com/waffo-go/core"
)

const (
	directPayTestAlipayAppID       = "2021000000000001"
	directPayTestWechatAppID       = "wx0000000000000001"
	directPayTestWechatMchID       = "1900000109"
	directPayTestWechatSerialNo    = "MERCHANT_CERT_SERIAL_001"
	directPayTestWechatAPIV3Key    = "0123456789abcdef0123456789abcdef"
	directPayTestWechatPublicKeyID = "PUB_KEY_ID_0000000000000000"
	directPayTestNotifyPath        = "/api/user/direct-pay/notify/"
	directPayTestQRCode            = "https://qr.alipay.com/bax0fakeqrcode"
	directPayTestCodeURL           = "weixin://wxpay/bizpayurl?pr=fake123"
)

// directPayTestKeys is one throwaway RSA key pair in every shape the two
// gateways accept.
type directPayTestKeys struct {
	privateKey       *rsa.PrivateKey
	alipayPrivateKey string // bare PKCS1 body, as exported by the Alipay key tool
	alipayPublicKey  string // bare PKIX body, as shown in the Alipay console
	wechatPrivateKey string // PKCS8 PEM, the merchant API certificate key format
	wechatPublicKey  string // PKIX PEM, the WeChat Pay public key file format
}

func newDirectPayTestKeys(t *testing.T) directPayTestKeys {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	pkcs8, err := x509.MarshalPKCS8PrivateKey(key)
	require.NoError(t, err)
	pkixDER, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	require.NoError(t, err)
	return directPayTestKeys{
		privateKey:       key,
		alipayPrivateKey: base64.StdEncoding.EncodeToString(x509.MarshalPKCS1PrivateKey(key)),
		alipayPublicKey:  base64.StdEncoding.EncodeToString(pkixDER),
		wechatPrivateKey: string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: pkcs8})),
		wechatPublicKey:  string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pkixDER})),
	}
}

// selfSignedCertificate wraps the key in the X.509 shape Alipay issues.
func (k directPayTestKeys) selfSignedCertificate(t *testing.T, commonName string) string {
	t.Helper()
	template := &x509.Certificate{
		SerialNumber: big.NewInt(time.Now().UnixNano()),
		Subject:      pkix.Name{CommonName: commonName},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &k.privateKey.PublicKey, k.privateKey)
	require.NoError(t, err)
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
}

func directPayTestDigest(hash crypto.Hash, data string) []byte {
	switch hash {
	case crypto.SHA1:
		sum := sha1.Sum([]byte(data))
		return sum[:]
	default:
		sum := sha256.Sum256([]byte(data))
		return sum[:]
	}
}

func signDirectPayTest(t *testing.T, key *rsa.PrivateKey, hash crypto.Hash, data string) string {
	t.Helper()
	signature, err := rsa.SignPKCS1v15(rand.Reader, key, hash, directPayTestDigest(hash, data))
	require.NoError(t, err)
	return base64.StdEncoding.EncodeToString(signature)
}

func verifyDirectPayTestSignature(t *testing.T, publicKey *rsa.PublicKey, hash crypto.Hash, data, signature string) {
	t.Helper()
	signatureBytes, err := base64.StdEncoding.DecodeString(signature)
	require.NoError(t, err)
	require.NoError(t, rsa.VerifyPKCS1v15(publicKey, hash, directPayTestDigest(hash, data), signatureBytes))
}

// directPayTestAlipaySignData builds the sorted "k=v&k=v" string Alipay signs.
func directPayTestAlipaySignData(values url.Values, excluded ...string) string {
	keys := make([]string, 0, len(values))
	for key, entries := range values {
		if len(entries) != 1 || entries[0] == "" || slices.Contains(excluded, key) {
			continue
		}
		keys = append(keys, key)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, key := range keys {
		parts = append(parts, key+"="+values.Get(key))
	}
	return strings.Join(parts, "&")
}

func directPayTestWechatSignData(timestamp, nonce, body string) string {
	return timestamp + "\n" + nonce + "\n" + body + "\n"
}

var directPayTestWechatAuthorization = regexp.MustCompile(`mchid="([^"]*)",nonce_str="([^"]*)",timestamp="([^"]*)",serial_no="([^"]*)",signature="([^"]*)"`)

// directPayFakeGateways stands in for the Alipay and WeChat Pay servers. Every
// request is verified with the merchant's public key, which proves outgoing
// requests are signed, and its own answers are signed like the real gateways.
type directPayFakeGateways struct {
	t            *testing.T
	alipayAppKey directPayTestKeys // owns the application private key
	alipaySigner directPayTestKeys // "Alipay": signs responses and notifications
	wechatSigner directPayTestKeys // "WeChat Pay": signs responses and notifications

	// alipay returns the payload of the method's response envelope; wechat
	// returns the status and body. Nil selects the default behavior below.
	alipay func(form url.Values) string
	wechat func(method, uri string, body []byte) (int, string)
	// apiV3Key encrypts notifications; a test changes it to break decryption.
	apiV3Key string

	// alipayCertSN is reported in responses once the Alipay side runs in
	// certificate mode.
	alipayCertSN string

	alipayPrecreates    []map[string]string
	alipayPrecreateForm url.Values
	alipayQueries       int
	alipayCloses        int
	alipayTradeState    string // "" means the trade does not exist
	alipayTotal         string
	alipayCloseCode     string // sub_code of a rejected close; "" succeeds

	wechatOrders     []map[string]any
	wechatQueries    int
	wechatCloses     int
	wechatTradeState string // "" means the order does not exist
	wechatTotalCents int
	wechatCloseCode  string // error code of a rejected close; "" succeeds
}

func newDirectPayFakeGateways(t *testing.T) *directPayFakeGateways {
	fake := &directPayFakeGateways{
		t:            t,
		alipayAppKey: newDirectPayTestKeys(t),
		alipaySigner: newDirectPayTestKeys(t),
		wechatSigner: newDirectPayTestKeys(t),
		apiV3Key:     directPayTestWechatAPIV3Key,
	}
	originalTransport := directPayHTTPTransport
	directPayHTTPTransport = fake
	resetDirectPayClients()
	t.Cleanup(func() {
		directPayHTTPTransport = originalTransport
		resetDirectPayClients()
	})
	return fake
}

func (f *directPayFakeGateways) RoundTrip(req *http.Request) (*http.Response, error) {
	recorder := httptest.NewRecorder()
	if strings.Contains(req.URL.Host, "alipay") {
		require.NoError(f.t, req.ParseForm())
		verifyDirectPayTestSignature(f.t, &f.alipayAppKey.privateKey.PublicKey, crypto.SHA256,
			directPayTestAlipaySignData(req.PostForm, "sign"), req.PostForm.Get("sign"))
		method := req.PostForm.Get("method")
		payload := f.alipayDefault(method, req.PostForm)
		if f.alipay != nil {
			payload = f.alipay(req.PostForm)
		}
		signed := `{"` + strings.ReplaceAll(method, ".", "_") + `_response":` + payload
		if f.alipayCertSN != "" {
			signed += `,"alipay_cert_sn":"` + f.alipayCertSN + `"`
		}
		signed += `,"sign":"` + f.alipaySign(payload) + `"}`
		recorder.Header().Set("Content-Type", "application/json")
		_, _ = recorder.Write([]byte(signed))
		return recorder.Result(), nil
	}

	body := []byte{}
	if req.Body != nil {
		var err error
		body, err = io.ReadAll(req.Body)
		require.NoError(f.t, err)
	}
	f.verifyWechatRequest(req.Method, req.URL.RequestURI(), string(body), req.Header.Get("Authorization"))
	wechat := f.wechat
	if wechat == nil {
		wechat = f.wechatDefault
	}
	status, payload := wechat(req.Method, req.URL.RequestURI(), body)
	if status != http.StatusNoContent {
		for key, values := range f.wechatHeaders(payload) {
			recorder.Header()[key] = values
		}
	}
	recorder.WriteHeader(status)
	_, _ = recorder.Write([]byte(payload))
	return recorder.Result(), nil
}

func (f *directPayFakeGateways) alipaySign(signData string) string {
	return signDirectPayTest(f.t, f.alipaySigner.privateKey, crypto.SHA256, signData)
}

func (f *directPayFakeGateways) wechatHeaders(body string) http.Header {
	timestamp := strconv.FormatInt(time.Now().Unix(), 10)
	nonce := "nonce-" + common.GetRandomString(20)
	signature := signDirectPayTest(f.t, f.wechatSigner.privateKey, crypto.SHA256, directPayTestWechatSignData(timestamp, nonce, body))
	header := http.Header{}
	header.Set("Wechatpay-Timestamp", timestamp)
	header.Set("Wechatpay-Nonce", nonce)
	header.Set("Wechatpay-Serial", directPayTestWechatPublicKeyID)
	header.Set("Wechatpay-Signature", signature)
	return header
}

// verifyWechatRequest checks the APIv3 Authorization header against the
// merchant's public key: the signed string is the request line, timestamp,
// nonce and raw body.
func (f *directPayFakeGateways) verifyWechatRequest(method, uri, body, authorization string) {
	parts := directPayTestWechatAuthorization.FindStringSubmatch(authorization)
	require.NotEmpty(f.t, parts, "authorization header: %q", authorization)
	assert.Equal(f.t, directPayTestWechatMchID, parts[1])
	assert.Equal(f.t, directPayTestWechatSerialNo, parts[4])
	verifyDirectPayTestSignature(f.t, &f.alipayAppKey.privateKey.PublicKey, crypto.SHA256,
		method+"\n"+uri+"\n"+parts[3]+"\n"+parts[2]+"\n"+body+"\n", parts[5])
}

func (f *directPayFakeGateways) alipayDefault(method string, form url.Values) string {
	switch method {
	case "alipay.trade.precreate":
		order := map[string]string{}
		require.NoError(f.t, common.UnmarshalJsonStr(form.Get("biz_content"), &order))
		f.alipayPrecreates = append(f.alipayPrecreates, order)
		f.alipayPrecreateForm = form
		return `{"code":"10000","msg":"Success","out_trade_no":"` + order["out_trade_no"] + `","qr_code":"` + directPayTestQRCode + `"}`
	case "alipay.trade.query":
		f.alipayQueries++
		if f.alipayTradeState == "" {
			return `{"code":"40004","msg":"Business Failed","sub_code":"ACQ.TRADE_NOT_EXIST","sub_msg":"交易不存在"}`
		}
		order := map[string]string{}
		require.NoError(f.t, common.UnmarshalJsonStr(form.Get("biz_content"), &order))
		return `{"code":"10000","msg":"Success","trade_no":"2026120222001400000000000001","out_trade_no":"` + order["out_trade_no"] +
			`","trade_status":"` + f.alipayTradeState + `","total_amount":"` + f.alipayTotal + `","send_pay_date":"2026-12-02 20:00:00"}`
	case "alipay.trade.close":
		f.alipayCloses++
		if f.alipayCloseCode != "" {
			return `{"code":"40004","msg":"Business Failed","sub_code":"` + f.alipayCloseCode + `","sub_msg":"rejected"}`
		}
		return `{"code":"10000","msg":"Success"}`
	}
	return `{"code":"40004","msg":"Business Failed","sub_code":"aop.unknown-method","sub_msg":"unknown"}`
}

func (f *directPayFakeGateways) wechatDefault(method, uri string, body []byte) (int, string) {
	switch {
	case method == http.MethodPost && uri == "/v3/pay/transactions/native":
		return http.StatusOK, f.recordWechatOrder(body) + `,"code_url":"` + directPayTestCodeURL + `"}`
	case method == http.MethodPost && uri == "/v3/pay/transactions/h5":
		return http.StatusOK, f.recordWechatOrder(body) + `,"h5_url":"https://wx.tenpay.com/cgi-bin/mmpayweb-bin/checkmweb?prepay_id=wx1"}`
	case method == http.MethodGet && strings.HasPrefix(uri, "/v3/pay/transactions/out-trade-no/"):
		f.wechatQueries++
		if f.wechatTradeState == "" {
			return http.StatusNotFound, `{"code":"ORDER_NOT_EXIST","message":"订单不存在"}`
		}
		tradeNo := strings.TrimSuffix(strings.TrimPrefix(uri, "/v3/pay/transactions/out-trade-no/"), "?mchid="+directPayTestWechatMchID)
		return http.StatusOK, `{"mchid":"` + directPayTestWechatMchID + `","appid":"` + directPayTestWechatAppID + `","out_trade_no":"` + tradeNo +
			`","transaction_id":"4200000000000000-20261202200000001","trade_type":"NATIVE","trade_state":"` + f.wechatTradeState +
			`","success_time":"2026-12-02T20:00:00+08:00","amount":{"total":` + strconv.Itoa(f.wechatTotalCents) + `,"currency":"CNY"}}`
	case method == http.MethodPost && strings.HasSuffix(uri, "/close"):
		f.wechatCloses++
		if f.wechatCloseCode != "" {
			return http.StatusBadRequest, `{"code":"` + f.wechatCloseCode + `","message":"rejected"}`
		}
		return http.StatusNoContent, ""
	}
	return http.StatusNotFound, `{"code":"404","message":"unknown"}`
}

// recordWechatOrder stores the order body and returns the start of a successful
// response carrying its order id.
func (f *directPayFakeGateways) recordWechatOrder(body []byte) string {
	order := map[string]any{}
	require.NoError(f.t, common.Unmarshal(body, &order))
	f.wechatOrders = append(f.wechatOrders, order)
	return `{"id":"wx0000000000000000000000000001"`
}

// alipayNotification signs notification fields the way Alipay does.
func (f *directPayFakeGateways) alipayNotification(fields map[string]string) url.Values {
	form := url.Values{}
	for key, value := range fields {
		form.Set(key, value)
	}
	// A notification signs everything except sign and sign_type.
	form.Set("sign_type", "RSA2")
	form.Set("sign", f.alipaySign(directPayTestAlipaySignData(form, "sign_type")))
	return form
}

func (f *directPayFakeGateways) alipayPaidFields(tradeNo, tradeStatus, totalAmount string) map[string]string {
	return map[string]string{
		"app_id": directPayTestAlipayAppID, "trade_no": "2026120222001400000000000001",
		"out_trade_no": tradeNo, "trade_status": tradeStatus, "total_amount": totalAmount,
		"seller_id": "2088000000000001", "buyer_pay_amount": totalAmount, "receipt_amount": "0.00",
		"gmt_payment": "2026-12-02 20:00:00", "charset": "utf-8", "notify_type": "trade_status_sync",
		"notify_time": "2026-12-02 20:00:01", "notify_id": "notify-1", "version": "1.0",
	}
}

func postDirectPayNotification(t *testing.T, handler gin.HandlerFunc, request *http.Request) *httptest.ResponseRecorder {
	t.Helper()
	recorder := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(recorder)
	context.Request = request
	handler(context)
	return recorder
}

// wechatNotification builds the encrypted, signed payment notification request.
// wechatNotification builds the encrypted notification request, signed by the
// given WeChat Pay side.
func (f *directPayFakeGateways) wechatNotification(plaintext, eventType string, timestamp time.Time, signer directPayTestKeys) *http.Request {
	nonce := "123456789012"
	block, err := aes.NewCipher([]byte(f.apiV3Key))
	require.NoError(f.t, err)
	gcm, err := cipher.NewGCM(block)
	require.NoError(f.t, err)
	sealed := gcm.Seal(nil, []byte(nonce), []byte(plaintext), []byte("transaction"))
	resource, err := common.Marshal(map[string]string{
		"original_type": "transaction", "algorithm": "AEAD_AES_256_GCM",
		"ciphertext": base64.StdEncoding.EncodeToString(sealed), "associated_data": "transaction", "nonce": nonce,
	})
	require.NoError(f.t, err)
	body, err := common.Marshal(map[string]any{
		"id": "evt-1", "create_time": "2026-12-02T20:00:01+08:00", "resource_type": "encrypt-resource",
		"event_type": eventType, "summary": "支付成功", "resource": json.RawMessage(resource),
	})
	require.NoError(f.t, err)

	request := httptest.NewRequest(http.MethodPost, directPayTestNotifyPath+"wechat", strings.NewReader(string(body)))
	request.Header.Set("Content-Type", "application/json")
	nonceHeader := "notify-nonce-01"
	request.Header.Set("Wechatpay-Timestamp", strconv.FormatInt(timestamp.Unix(), 10))
	request.Header.Set("Wechatpay-Nonce", nonceHeader)
	request.Header.Set("Wechatpay-Serial", directPayTestWechatPublicKeyID)
	request.Header.Set("Wechatpay-Signature", signDirectPayTest(f.t, signer.privateKey, crypto.SHA256,
		directPayTestWechatSignData(strconv.FormatInt(timestamp.Unix(), 10), nonceHeader, string(body))))
	return request
}

func (f *directPayFakeGateways) wechatPaidResult(tradeNo, tradeState string, totalCents int) string {
	result, err := common.Marshal(map[string]any{
		"mchid": directPayTestWechatMchID, "appid": directPayTestWechatAppID, "out_trade_no": tradeNo,
		"transaction_id": "4200000000000000-20261202200000001", "trade_type": "NATIVE", "trade_state": tradeState,
		"trade_state_desc": "支付成功", "bank_type": "OTHERS", "success_time": "2026-12-02T20:00:00+08:00",
		"amount": map[string]any{"total": totalCents, "payer_total": totalCents, "currency": "CNY", "payer_currency": "CNY"},
	})
	require.NoError(f.t, err)
	return string(result)
}

type directPayTestEnv struct {
	user *model.User
	fake *directPayFakeGateways
	app  directPayTestKeys
}

// setupDirectPayTest configures both gateways in public-key mode with a funded
// price of 7.15 per unit, and an empty wallet for one user.
func setupDirectPayTest(t *testing.T) *directPayTestEnv {
	t.Helper()
	gin.SetMode(gin.TestMode)

	require.NoError(t, model.PurgeSubscriptionPlanCache())
	t.Cleanup(func() { require.NoError(t, model.PurgeSubscriptionPlanCache()) })
	originalDB, originalLogDB := model.DB, model.LOG_DB
	originalSQLitePath, originalRedisEnabled := common.SQLitePath, common.RedisEnabled
	originalQuotaPerUnit, originalPrice := common.QuotaPerUnit, operation_setting.Price
	originalGeneral := *operation_setting.GetGeneralSetting()
	paymentSetting := operation_setting.GetPaymentSetting()
	originalPayment := *paymentSetting
	originalServerAddress := system_setting.ServerAddress

	resetDirectPayPollThrottle()
	common.RedisEnabled = false
	common.SQLitePath = filepath.Join(t.TempDir(), "direct-pay-test.db")
	require.NoError(t, model.InitDB())
	db := model.DB
	model.LOG_DB = db
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.TopUp{}, &model.BillingEvent{}, &model.LocalBillingHold{}, &model.Log{}))
	common.QuotaPerUnit = 500000
	operation_setting.Price = 7.15
	operation_setting.GetGeneralSetting().QuotaDisplayType = operation_setting.QuotaDisplayTypeUSD
	system_setting.ServerAddress = "https://dashboard.example.com"

	env := &directPayTestEnv{fake: newDirectPayFakeGateways(t)}
	env.app = env.fake.alipayAppKey
	paymentSetting.ComplianceConfirmed = true
	paymentSetting.ComplianceTermsVersion = operation_setting.CurrentComplianceTermsVersion
	paymentSetting.DirectPayMinTopUp = 1
	paymentSetting.AlipayEnabled = true
	paymentSetting.AlipayAppID = directPayTestAlipayAppID
	paymentSetting.AlipayPrivateKey = env.app.alipayPrivateKey
	paymentSetting.AlipayPublicKey = env.fake.alipaySigner.alipayPublicKey
	paymentSetting.AlipayWapEnabled = false
	paymentSetting.WechatPayEnabled = true
	paymentSetting.WechatPayAppID = directPayTestWechatAppID
	paymentSetting.WechatPayMchID = directPayTestWechatMchID
	paymentSetting.WechatPaySerialNo = directPayTestWechatSerialNo
	paymentSetting.WechatPayPrivateKey = env.app.wechatPrivateKey
	paymentSetting.WechatPayAPIV3Key = directPayTestWechatAPIV3Key
	paymentSetting.WechatPayPublicKey = env.fake.wechatSigner.wechatPublicKey
	paymentSetting.WechatPayPublicKeyID = directPayTestWechatPublicKeyID

	env.user = &model.User{
		Username: "directpaytester",
		Password: "hashedpassword",
		Role:     common.RoleCommonUser,
		Status:   common.UserStatusEnabled,
		Group:    "default",
		Quota:    0,
	}
	require.NoError(t, db.Create(env.user).Error)

	t.Cleanup(func() {
		resetDirectPayPollThrottle()
		model.DB, model.LOG_DB = originalDB, originalLogDB
		common.SQLitePath, common.RedisEnabled = originalSQLitePath, originalRedisEnabled
		common.QuotaPerUnit, operation_setting.Price = originalQuotaPerUnit, originalPrice
		*operation_setting.GetGeneralSetting() = originalGeneral
		*paymentSetting = originalPayment
		system_setting.ServerAddress = originalServerAddress
	})
	return env
}

type directPayTestOrder struct {
	TradeNo   string  `json:"trade_no"`
	QRCode    string  `json:"qr_code"`
	PayURL    string  `json:"pay_url"`
	Money     float64 `json:"money"`
	ExpiresAt string  `json:"expires_at"`
}

type directPayTestPayResponse struct {
	Message    string          `json:"message"`
	MessageKey string          `json:"message_key"`
	Data       json.RawMessage `json:"data"`
	// Order is decoded from Data on success.
	Order directPayTestOrder
}

func (e *directPayTestEnv) requestDirectPay(t *testing.T, body string) directPayTestPayResponse {
	t.Helper()
	recorder := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(recorder)
	context.Request = httptest.NewRequest(http.MethodPost, "/api/user/direct-pay/pay", strings.NewReader(body))
	context.Request.Header.Set("Content-Type", "application/json")
	context.Set("id", e.user.Id)
	RequestDirectPayPay(context)
	response := directPayTestPayResponse{}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response), recorder.Body.String())
	if response.Message == "success" {
		require.NoError(t, common.Unmarshal(response.Data, &response.Order), recorder.Body.String())
	}
	return response
}

func (e *directPayTestEnv) requestDirectPayAmount(t *testing.T, amount int64) map[string]any {
	t.Helper()
	return e.requestDirectPayQuote(t, `{"amount":`+strconv.FormatInt(amount, 10)+`}`)
}

// requestDirectPayQuote posts a raw body to the amount endpoint.
func (e *directPayTestEnv) requestDirectPayQuote(t *testing.T, body string) map[string]any {
	t.Helper()
	recorder := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(recorder)
	context.Request = httptest.NewRequest(http.MethodPost, "/api/user/direct-pay/amount", strings.NewReader(body))
	context.Request.Header.Set("Content-Type", "application/json")
	context.Set("id", e.user.Id)
	RequestDirectPayAmount(context)
	response := map[string]any{}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response), recorder.Body.String())
	return response
}

func pollDirectPayTestOrder(t *testing.T, userId int, tradeNo string) (status, remoteStatus string) {
	t.Helper()
	recorder := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(recorder)
	context.Request = httptest.NewRequest(http.MethodGet, "/api/user/direct-pay/order/"+tradeNo, nil)
	context.Params = gin.Params{{Key: "trade_no", Value: tradeNo}}
	context.Set("id", userId)
	GetDirectPayOrderStatus(context)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	response := struct {
		Success bool `json:"success"`
		Data    struct {
			Status       string `json:"status"`
			RemoteStatus string `json:"remote_status"`
		} `json:"data"`
	}{}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	require.True(t, response.Success, recorder.Body.String())
	return response.Data.Status, response.Data.RemoteStatus
}

func (e *directPayTestEnv) userQuota(t *testing.T) int {
	t.Helper()
	var user model.User
	require.NoError(t, model.DB.Select("quota").First(&user, e.user.Id).Error)
	return user.Quota
}

func (e *directPayTestEnv) storedOrder(t *testing.T, tradeNo string) *model.TopUp {
	t.Helper()
	order := model.GetTopUpByTradeNo(tradeNo)
	require.NotNil(t, order)
	return order
}

// insertPendingDirectPayOrder stores an unpaid order the way checkout does.
func (e *directPayTestEnv) insertPendingDirectPayOrder(t *testing.T, provider, method string) *model.TopUp {
	t.Helper()
	order := &model.TopUp{
		UserId: e.user.Id, Amount: 10, Money: 71.5, TradeNo: "USR" + common.GetRandomString(8) + "NOtest",
		PaymentMethod: method, PaymentProvider: provider, CreateTime: time.Now().Unix(), Status: common.TopUpStatusPending,
	}
	require.NoError(t, order.Insert())
	return order
}

// emptyDirectPayTestWallet starts a case from a zero balance, because an
// earlier case of the same test may have credited the user.
func (e *directPayTestEnv) emptyDirectPayTestWallet(t *testing.T) {
	t.Helper()
	require.NoError(t, model.DB.Model(&model.User{}).Where("id = ?", e.user.Id).Update("quota", 0).Error)
}

// ageDirectPayTestOrder moves an order past the point where it can be paid.
func ageDirectPayTestOrder(t *testing.T, tradeNo string) {
	t.Helper()
	require.NoError(t, model.DB.Model(&model.TopUp{}).Where("trade_no = ?", tradeNo).
		Update("create_time", time.Now().Add(-2*directPayOrderTimeout).Unix()).Error)
}

func alipayDirectTestRequest(form url.Values) *http.Request {
	request := httptest.NewRequest(http.MethodPost, directPayTestNotifyPath+"alipay", strings.NewReader(form.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return request
}

func TestDirectPayAlipayOrderPollingAndWebhookIdempotency(t *testing.T) {
	env := setupDirectPayTest(t)

	response := env.requestDirectPay(t, `{"amount":10,"payment_method":"alipay_direct","is_mobile":false}`)
	assert.Equal(t, "success", response.Message)
	order := response.Order
	assert.Regexp(t, `^USR\d+NO[A-Za-z0-9]{6}\d{10}$`, order.TradeNo)
	assert.Equal(t, directPayTestQRCode, order.QRCode)
	assert.Empty(t, order.PayURL)
	assert.InDelta(t, 71.5, order.Money, 0.001)
	expiresAt, err := time.Parse(time.RFC3339, order.ExpiresAt)
	require.NoError(t, err)
	assert.WithinDuration(t, time.Now().Add(directPayOrderTimeout), expiresAt, time.Minute)

	stored := env.storedOrder(t, order.TradeNo)
	assert.Equal(t, model.PaymentProviderAlipay, stored.PaymentProvider)
	assert.Equal(t, model.PaymentMethodAlipayDirect, stored.PaymentMethod)
	assert.Equal(t, common.TopUpStatusPending, stored.Status)

	// The order sent to Alipay carries this site's order number, the quoted
	// amount and this site's callback address.
	require.Len(t, env.fake.alipayPrecreates, 1)
	sent := env.fake.alipayPrecreates[0]
	assert.Equal(t, order.TradeNo, sent["out_trade_no"])
	assert.Equal(t, "71.50", sent["total_amount"])
	assert.Equal(t, "https://dashboard.example.com"+directPayTestNotifyPath+"alipay", sent["notify_url"])
	assert.Equal(t, expiresAt.In(alipayDirectLocation).Format(alipayTimeLayout), sent["time_expire"])

	// Polling an unpaid order credits nothing, and a second poll within the
	// cooldown is answered without asking Alipay again.
	env.fake.alipayTradeState = "WAIT_BUYER_PAY"
	resetDirectPayPollThrottle()
	status, remoteStatus := pollDirectPayTestOrder(t, env.user.Id, order.TradeNo)
	assert.Equal(t, common.TopUpStatusPending, status)
	assert.Equal(t, directPayRemotePending, remoteStatus)
	_, _ = pollDirectPayTestOrder(t, env.user.Id, order.TradeNo)
	assert.Equal(t, 1, env.fake.alipayQueries)
	assert.Zero(t, env.userQuota(t))

	// Alipay reports the payment on the next query: polling credits the wallet.
	env.fake.alipayTradeState = "TRADE_SUCCESS"
	env.fake.alipayTotal = "71.50"
	resetDirectPayPollThrottle()
	status, remoteStatus = pollDirectPayTestOrder(t, env.user.Id, order.TradeNo)
	assert.Equal(t, common.TopUpStatusSuccess, status)
	assert.Equal(t, directPayRemotePaid, remoteStatus)
	assert.Equal(t, 10*500000, env.userQuota(t))
	assert.Equal(t, common.TopUpStatusSuccess, env.storedOrder(t, order.TradeNo).Status)

	// The asynchronous notification of the same payment credits nothing more.
	recorder := postDirectPayNotification(t, AlipayDirectNotify,
		alipayDirectTestRequest(env.fake.alipayNotification(env.fake.alipayPaidFields(order.TradeNo, "TRADE_SUCCESS", "71.50"))))
	assert.Equal(t, http.StatusOK, recorder.Code)
	assert.Equal(t, "success", recorder.Body.String())
	assert.Equal(t, 10*500000, env.userQuota(t))
}

func TestDirectPayWechatOrderWebhookAndPollingIdempotency(t *testing.T) {
	env := setupDirectPayTest(t)

	response := env.requestDirectPay(t, `{"amount":10,"payment_method":"wxpay_direct"}`)
	assert.Equal(t, "success", response.Message)
	order := response.Order
	assert.Equal(t, directPayTestCodeURL, order.QRCode)
	assert.Empty(t, order.PayURL)
	assert.Equal(t, model.PaymentProviderWechatPay, env.storedOrder(t, order.TradeNo).PaymentProvider)

	// The order sent to WeChat Pay is priced in cents and calls back to this site.
	require.Len(t, env.fake.wechatOrders, 1)
	sent := env.fake.wechatOrders[0]
	assert.Equal(t, directPayTestWechatAppID, sent["appid"])
	assert.Equal(t, directPayTestWechatMchID, sent["mchid"])
	assert.Equal(t, order.TradeNo, sent["out_trade_no"])
	assert.Equal(t, "https://dashboard.example.com"+directPayTestNotifyPath+"wechat", sent["notify_url"])
	amount, ok := sent["amount"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, float64(7150), amount["total"])
	assert.Equal(t, "CNY", amount["currency"])

	// The signed notification credits the wallet...
	recorder := postDirectPayNotification(t, WechatPayDirectNotify,
		env.fake.wechatNotification(env.fake.wechatPaidResult(order.TradeNo, "SUCCESS", 7150), "TRANSACTION.SUCCESS", time.Now(), env.fake.wechatSigner))
	assert.Equal(t, http.StatusOK, recorder.Code)
	assert.JSONEq(t, `{"code":"SUCCESS","message":"成功"}`, recorder.Body.String())
	assert.Equal(t, 10*500000, env.userQuota(t))

	// ...and neither a repeated notification nor a later poll credits it again.
	recorder = postDirectPayNotification(t, WechatPayDirectNotify,
		env.fake.wechatNotification(env.fake.wechatPaidResult(order.TradeNo, "SUCCESS", 7150), "TRANSACTION.SUCCESS", time.Now(), env.fake.wechatSigner))
	assert.Equal(t, http.StatusOK, recorder.Code)
	env.fake.wechatTradeState = "SUCCESS"
	env.fake.wechatTotalCents = 7150
	resetDirectPayPollThrottle()
	status, _ := pollDirectPayTestOrder(t, env.user.Id, order.TradeNo)
	assert.Equal(t, common.TopUpStatusSuccess, status)
	assert.Equal(t, 10*500000, env.userQuota(t))

	// The order of another user is not found.
	resetDirectPayPollThrottle()
	recorder = httptest.NewRecorder()
	context, _ := gin.CreateTestContext(recorder)
	context.Request = httptest.NewRequest(http.MethodGet, "/api/user/direct-pay/order/"+order.TradeNo, nil)
	context.Params = gin.Params{{Key: "trade_no", Value: order.TradeNo}}
	context.Set("id", env.user.Id+1)
	GetDirectPayOrderStatus(context)
	assert.Contains(t, recorder.Body.String(), `"success":false`)
}

func TestAlipayDirectNotifyRejectsUntrustedCallbacks(t *testing.T) {
	env := setupDirectPayTest(t)
	paidFields := env.fake.alipayPaidFields
	cases := []struct {
		name         string
		build        func(tradeNo string) *http.Request
		wantBody     string
		wantStatus   string
		unknownOrder bool
	}{
		{name: "valid payment", wantBody: "success", wantStatus: common.TopUpStatusSuccess,
			build: func(tradeNo string) *http.Request {
				return alipayDirectTestRequest(env.fake.alipayNotification(paidFields(tradeNo, "TRADE_SUCCESS", "71.50")))
			}},
		{name: "amount below the order", wantBody: "fail", wantStatus: common.TopUpStatusPending,
			build: func(tradeNo string) *http.Request {
				return alipayDirectTestRequest(env.fake.alipayNotification(paidFields(tradeNo, "TRADE_SUCCESS", "1.00")))
			}},
		{name: "amount changed after signing", wantBody: "fail", wantStatus: common.TopUpStatusPending,
			build: func(tradeNo string) *http.Request {
				form := env.fake.alipayNotification(paidFields(tradeNo, "TRADE_SUCCESS", "71.50"))
				form.Set("total_amount", "1.00")
				return alipayDirectTestRequest(form)
			}},
		{name: "notification for another app", wantBody: "fail", wantStatus: common.TopUpStatusPending,
			build: func(tradeNo string) *http.Request {
				fields := paidFields(tradeNo, "TRADE_SUCCESS", "71.50")
				fields["app_id"] = "2021000000000002"
				return alipayDirectTestRequest(env.fake.alipayNotification(fields))
			}},
		{name: "signed with the application key", wantBody: "fail", wantStatus: common.TopUpStatusPending,
			build: func(tradeNo string) *http.Request {
				return alipayDirectTestRequest(signDirectPayTestAlipayNotification(t, env.app.privateKey, crypto.SHA256, paidFields(tradeNo, "TRADE_SUCCESS", "71.50")))
			}},
		{name: "RSA signature type", wantBody: "fail", wantStatus: common.TopUpStatusPending,
			build: func(tradeNo string) *http.Request {
				return alipayDirectTestRequest(signDirectPayTestAlipayNotification(t, env.fake.alipaySigner.privateKey, crypto.SHA1, paidFields(tradeNo, "TRADE_SUCCESS", "71.50")))
			}},
		{name: "unsigned", wantBody: "fail", wantStatus: common.TopUpStatusPending,
			build: func(tradeNo string) *http.Request {
				form := env.fake.alipayNotification(paidFields(tradeNo, "TRADE_SUCCESS", "71.50"))
				form.Del("sign")
				return alipayDirectTestRequest(form)
			}},
		{name: "parameters only in the query string", wantBody: "fail", wantStatus: common.TopUpStatusPending,
			build: func(tradeNo string) *http.Request {
				form := env.fake.alipayNotification(paidFields(tradeNo, "TRADE_SUCCESS", "71.50"))
				request := httptest.NewRequest(http.MethodPost, directPayTestNotifyPath+"alipay?"+form.Encode(), nil)
				request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
				return request
			}},
		{name: "unknown order", wantBody: "fail", unknownOrder: true,
			build: func(tradeNo string) *http.Request {
				return alipayDirectTestRequest(env.fake.alipayNotification(paidFields(tradeNo, "TRADE_SUCCESS", "71.50")))
			}},
		{name: "trade waiting for payment", wantBody: "success", wantStatus: common.TopUpStatusPending,
			build: func(tradeNo string) *http.Request {
				return alipayDirectTestRequest(env.fake.alipayNotification(paidFields(tradeNo, "WAIT_BUYER_PAY", "71.50")))
			}},
		{name: "trade closed", wantBody: "success", wantStatus: common.TopUpStatusExpired,
			build: func(tradeNo string) *http.Request {
				return alipayDirectTestRequest(env.fake.alipayNotification(paidFields(tradeNo, "TRADE_CLOSED", "71.50")))
			}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env.emptyDirectPayTestWallet(t)
			tradeNo := "USR1NOunknown" + common.GetRandomString(6)
			if !tc.unknownOrder {
				tradeNo = env.insertPendingDirectPayOrder(t, model.PaymentProviderAlipay, model.PaymentMethodAlipayDirect).TradeNo
			}
			recorder := postDirectPayNotification(t, AlipayDirectNotify, tc.build(tradeNo))
			assert.Equal(t, http.StatusOK, recorder.Code)
			assert.Equal(t, tc.wantBody, recorder.Body.String())
			if tc.unknownOrder {
				return
			}
			assert.Equal(t, tc.wantStatus, env.storedOrder(t, tradeNo).Status)
			if tc.wantStatus == common.TopUpStatusSuccess {
				assert.Equal(t, 10*500000, env.userQuota(t))
			} else {
				assert.Zero(t, env.userQuota(t))
			}
		})
	}
}

// signDirectPayTestAlipayNotification signs notification fields with an
// arbitrary key and hash, for notifications the gateway would never send.
func signDirectPayTestAlipayNotification(t *testing.T, key *rsa.PrivateKey, hash crypto.Hash, fields map[string]string) url.Values {
	t.Helper()
	form := url.Values{}
	for field, value := range fields {
		form.Set(field, value)
	}
	form.Set("sign_type", alipay.RSA2)
	if hash == crypto.SHA1 {
		form.Set("sign_type", alipay.RSA)
	}
	form.Set("sign", signDirectPayTest(t, key, hash, directPayTestAlipaySignData(form, "sign_type")))
	return form
}

func TestWechatDirectNotifyRejectsUntrustedCallbacks(t *testing.T) {
	env := setupDirectPayTest(t)
	paid := func(tradeNo string) string { return env.fake.wechatPaidResult(tradeNo, "SUCCESS", 7150) }
	cases := []struct {
		name         string
		build        func(tradeNo string) *http.Request
		wantStatus   int
		wantOrder    string
		unknownOrder bool
	}{
		{name: "valid payment", wantStatus: http.StatusOK, wantOrder: common.TopUpStatusSuccess,
			build: func(tradeNo string) *http.Request {
				return env.fake.wechatNotification(paid(tradeNo), "TRANSACTION.SUCCESS", time.Now(), env.fake.wechatSigner)
			}},
		{name: "amount below the order", wantStatus: http.StatusInternalServerError, wantOrder: common.TopUpStatusPending,
			build: func(tradeNo string) *http.Request {
				return env.fake.wechatNotification(env.fake.wechatPaidResult(tradeNo, "SUCCESS", 100), "TRANSACTION.SUCCESS", time.Now(), env.fake.wechatSigner)
			}},
		{name: "notification for another merchant", wantStatus: http.StatusInternalServerError, wantOrder: common.TopUpStatusPending,
			build: func(tradeNo string) *http.Request {
				result := strings.Replace(paid(tradeNo), directPayTestWechatMchID, "1900000000002", 1)
				return env.fake.wechatNotification(result, "TRANSACTION.SUCCESS", time.Now(), env.fake.wechatSigner)
			}},
		{name: "stale timestamp", wantStatus: http.StatusUnauthorized, wantOrder: common.TopUpStatusPending,
			build: func(tradeNo string) *http.Request {
				return env.fake.wechatNotification(paid(tradeNo), "TRANSACTION.SUCCESS", time.Now().Add(-10*time.Minute), env.fake.wechatSigner)
			}},
		{name: "timestamp from the future", wantStatus: http.StatusUnauthorized, wantOrder: common.TopUpStatusPending,
			build: func(tradeNo string) *http.Request {
				return env.fake.wechatNotification(paid(tradeNo), "TRANSACTION.SUCCESS", time.Now().Add(10*time.Minute), env.fake.wechatSigner)
			}},
		{name: "signed with the merchant key", wantStatus: http.StatusUnauthorized, wantOrder: common.TopUpStatusPending,
			build: func(tradeNo string) *http.Request {
				return env.fake.wechatNotification(paid(tradeNo), "TRANSACTION.SUCCESS", time.Now(), env.app)
			}},
		{name: "unknown serial", wantStatus: http.StatusUnauthorized, wantOrder: common.TopUpStatusPending,
			build: func(tradeNo string) *http.Request {
				request := env.fake.wechatNotification(paid(tradeNo), "TRANSACTION.SUCCESS", time.Now(), env.fake.wechatSigner)
				request.Header.Set("Wechatpay-Serial", "PUB_KEY_ID_other")
				return request
			}},
		{name: "encrypted with another APIv3 key", wantStatus: http.StatusInternalServerError, wantOrder: common.TopUpStatusPending,
			build: func(tradeNo string) *http.Request {
				// Restore the key right after sealing: the cases share one fake
				// gateway, and a Cleanup on the outer t would run too late.
				env.fake.apiV3Key = "fedcba9876543210fedcba9876543210"
				request := env.fake.wechatNotification(paid(tradeNo), "TRANSACTION.SUCCESS", time.Now(), env.fake.wechatSigner)
				env.fake.apiV3Key = directPayTestWechatAPIV3Key
				return request
			}},
		{name: "refund event", wantStatus: http.StatusOK, wantOrder: common.TopUpStatusPending,
			build: func(tradeNo string) *http.Request {
				return env.fake.wechatNotification(paid(tradeNo), "REFUND.SUCCESS", time.Now(), env.fake.wechatSigner)
			}},
		{name: "unknown order", wantStatus: http.StatusInternalServerError, unknownOrder: true,
			build: func(tradeNo string) *http.Request {
				return env.fake.wechatNotification(paid(tradeNo), "TRANSACTION.SUCCESS", time.Now(), env.fake.wechatSigner)
			}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env.emptyDirectPayTestWallet(t)
			tradeNo := "USR1NOunknown" + common.GetRandomString(6)
			if !tc.unknownOrder {
				tradeNo = env.insertPendingDirectPayOrder(t, model.PaymentProviderWechatPay, model.PaymentMethodWxpayDirect).TradeNo
			}
			recorder := postDirectPayNotification(t, WechatPayDirectNotify, tc.build(tradeNo))
			assert.Equal(t, tc.wantStatus, recorder.Code, recorder.Body.String())
			if tc.unknownOrder {
				return
			}
			assert.Equal(t, tc.wantOrder, env.storedOrder(t, tradeNo).Status)
			if tc.wantOrder == common.TopUpStatusSuccess {
				assert.Equal(t, 10*500000, env.userQuota(t))
			} else {
				assert.Zero(t, env.userQuota(t))
			}
		})
	}
}

// wechatRefundResult builds the plaintext of a REFUND.SUCCESS notification.
// WeChat reports the amount of this refund, not a cumulative total.
func wechatRefundResult(tradeNo, refundNo string, totalCents, refundCents int) string {
	result, err := common.Marshal(map[string]any{
		"mchid": directPayTestWechatMchID, "out_trade_no": tradeNo, "transaction_id": "4200000000000000-20261202200000001",
		"out_refund_no": refundNo, "refund_id": "5000000000000000-20261203000000001",
		"refund_status": "SUCCESS", "success_time": "2026-12-03T09:00:00+08:00",
		"amount": map[string]any{"total": totalCents, "refund": refundCents, "currency": "CNY"},
	})
	if err != nil {
		panic(err)
	}
	return string(result)
}

// TestWechatDirectNotifyAppliesRefund locks the regression where every
// REFUND.SUCCESS notification was acknowledged before the refund branch ran, so
// the credited quota was never clawed back.
func TestWechatDirectNotifyAppliesRefund(t *testing.T) {
	env := setupDirectPayTest(t)
	require.NoError(t, model.DB.AutoMigrate(&model.TopUpRefund{}))
	tradeNo := env.insertPendingDirectPayOrder(t, model.PaymentProviderWechatPay, model.PaymentMethodWxpayDirect).TradeNo
	paid := postDirectPayNotification(t, WechatPayDirectNotify,
		env.fake.wechatNotification(env.fake.wechatPaidResult(tradeNo, "SUCCESS", 7150), "TRANSACTION.SUCCESS", time.Now(), env.fake.wechatSigner))
	require.Equal(t, http.StatusOK, paid.Code, paid.Body.String())
	require.Equal(t, common.TopUpStatusSuccess, env.storedOrder(t, tradeNo).Status)
	require.Equal(t, 10*500000, env.userQuota(t))

	refund := func(refundNo string, refundCents int) *httptest.ResponseRecorder {
		request := env.fake.wechatNotification(wechatRefundResult(tradeNo, refundNo, 7150, refundCents), "REFUND.SUCCESS", time.Now(), env.fake.wechatSigner)
		return postDirectPayNotification(t, WechatPayDirectNotify, request)
	}

	// A partial refund takes back its share of the credited quota: the order
	// credited 5,000,000 for 7150 cents, and 2150 of them come back.
	partial := refund("refund-partial", 2150)
	assert.Equal(t, http.StatusOK, partial.Code, partial.Body.String())
	assert.Equal(t, 3496503, env.userQuota(t))
	assert.Equal(t, common.TopUpStatusSuccess, env.storedOrder(t, tradeNo).Status, "a partial refund keeps the order active")

	// The same refund number is a duplicate and must not deduct again.
	duplicate := refund("refund-partial", 2150)
	assert.Equal(t, http.StatusOK, duplicate.Code, duplicate.Body.String())
	assert.Equal(t, 3496503, env.userQuota(t))

	// The rest of the order is refunded and the order becomes terminal.
	rest := refund("refund-rest", 5000)
	assert.Equal(t, http.StatusOK, rest.Code, rest.Body.String())
	assert.Equal(t, common.TopUpStatusRefunded, env.storedOrder(t, tradeNo).Status)
	assert.Zero(t, env.userQuota(t))
}

func TestWaffoRefundNotification(t *testing.T) {
	env := setupDirectPayTest(t)
	require.NoError(t, model.DB.AutoMigrate(&model.TopUpRefund{}, &model.InvoiceRequest{}))
	key, err := x509.MarshalPKCS8PrivateKey(env.app.privateKey)
	require.NoError(t, err)
	wh := core.NewWebhookHandler(&config.WaffoConfig{PrivateKey: base64.StdEncoding.EncodeToString(key)})
	order := &model.TopUp{
		UserId: env.user.Id, TradeNo: "waffo-refund", Money: 50, Currency: "USD",
		ExactQuota: common.GetPointer(500), PaymentProvider: model.PaymentProviderWaffo, Status: common.TopUpStatusSuccess,
	}
	require.NoError(t, model.DB.Create(order).Error)
	require.NoError(t, model.DB.Model(env.user).Update("quota", 500).Error)

	refund := &core.RefundNotificationResult{
		OrigPaymentRequestID: order.TradeNo, RefundRequestID: "first", RefundStatus: core.RefundStatusPartiallyRefunded,
		RefundAmount: "20", RemainingRefundAmount: "30",
	}
	for _, expectedQuota := range []int{300, 0} {
		for range 2 {
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodPost, "/", nil)
			handleWaffoRefund(c, wh, refund)
			assert.Equal(t, http.StatusOK, rec.Code)
			assert.JSONEq(t, `{"message":"success"}`, rec.Body.String())
			assert.NotEmpty(t, rec.Header().Get("X-SIGNATURE"))
			assert.Equal(t, expectedQuota, env.userQuota(t))
		}
		refund.RefundRequestID, refund.RefundStatus = "last", core.RefundStatusFullyRefunded
		refund.RefundAmount, refund.RemainingRefundAmount = "50", "0"
	}
	assert.Equal(t, common.TopUpStatusRefunded, env.storedOrder(t, order.TradeNo).Status)
}

func TestDirectPayPollingSettlesClosedAndExpiredOrders(t *testing.T) {
	const wechatOrder = `{"amount":10,"payment_method":"wxpay_direct"}`
	const alipayOrder = `{"amount":10,"payment_method":"alipay_direct"}`

	t.Run("WeChat Pay order already closed at the gateway", func(t *testing.T) {
		env := setupDirectPayTest(t)
		order := env.requestDirectPay(t, wechatOrder).Order
		env.fake.wechatTradeState = "CLOSED"
		resetDirectPayPollThrottle()
		status, _ := pollDirectPayTestOrder(t, env.user.Id, order.TradeNo)
		assert.Equal(t, common.TopUpStatusExpired, status)
		assert.Zero(t, env.fake.wechatCloses)
		assert.Zero(t, env.userQuota(t))
	})

	t.Run("WeChat Pay closes an expired unpaid order", func(t *testing.T) {
		env := setupDirectPayTest(t)
		order := env.requestDirectPay(t, wechatOrder).Order
		ageDirectPayTestOrder(t, order.TradeNo)
		env.fake.wechatTradeState = "NOTPAY"
		resetDirectPayPollThrottle()
		status, _ := pollDirectPayTestOrder(t, env.user.Id, order.TradeNo)
		assert.Equal(t, common.TopUpStatusExpired, status)
		assert.Equal(t, 1, env.fake.wechatCloses)
		assert.Equal(t, common.TopUpStatusExpired, env.storedOrder(t, order.TradeNo).Status)
		assert.Zero(t, env.userQuota(t))
	})

	t.Run("WeChat Pay refuses to close an order that was paid", func(t *testing.T) {
		env := setupDirectPayTest(t)
		order := env.requestDirectPay(t, wechatOrder).Order
		ageDirectPayTestOrder(t, order.TradeNo)
		env.fake.wechatTradeState = "NOTPAY"
		env.fake.wechatCloseCode = "ORDER_PAID"
		resetDirectPayPollThrottle()
		status, _ := pollDirectPayTestOrder(t, env.user.Id, order.TradeNo)
		assert.Equal(t, common.TopUpStatusPending, status)

		// The payment shows up on the next query and is credited.
		env.fake.wechatTradeState = "SUCCESS"
		env.fake.wechatTotalCents = 7150
		resetDirectPayPollThrottle()
		status, _ = pollDirectPayTestOrder(t, env.user.Id, order.TradeNo)
		assert.Equal(t, common.TopUpStatusSuccess, status)
		assert.Equal(t, 10*500000, env.userQuota(t))
	})

	t.Run("Alipay trade not created yet keeps the order pending", func(t *testing.T) {
		env := setupDirectPayTest(t)
		order := env.requestDirectPay(t, alipayOrder).Order
		// ACQ.TRADE_NOT_EXIST is what Alipay answers before the buyer opens the
		// cashier or scans the code; the order is still payable.
		resetDirectPayPollThrottle()
		status, _ := pollDirectPayTestOrder(t, env.user.Id, order.TradeNo)
		assert.Equal(t, common.TopUpStatusPending, status)
		assert.Equal(t, common.TopUpStatusPending, env.storedOrder(t, order.TradeNo).Status)
		assert.Zero(t, env.userQuota(t))
	})

	t.Run("Alipay trade closed", func(t *testing.T) {
		env := setupDirectPayTest(t)
		order := env.requestDirectPay(t, alipayOrder).Order
		env.fake.alipayTradeState = "TRADE_CLOSED"
		resetDirectPayPollThrottle()
		status, _ := pollDirectPayTestOrder(t, env.user.Id, order.TradeNo)
		assert.Equal(t, common.TopUpStatusExpired, status)
		assert.Zero(t, env.userQuota(t))
	})

	t.Run("Alipay trade paid with another amount", func(t *testing.T) {
		env := setupDirectPayTest(t)
		order := env.requestDirectPay(t, alipayOrder).Order
		env.fake.alipayTradeState = "TRADE_SUCCESS"
		env.fake.alipayTotal = "1.00"
		resetDirectPayPollThrottle()
		status, _ := pollDirectPayTestOrder(t, env.user.Id, order.TradeNo)
		assert.Equal(t, common.TopUpStatusPending, status)
		assert.Equal(t, common.TopUpStatusPending, env.storedOrder(t, order.TradeNo).Status)
		assert.Zero(t, env.userQuota(t))
	})

	t.Run("Alipay closes an expired unpaid trade", func(t *testing.T) {
		env := setupDirectPayTest(t)
		order := env.requestDirectPay(t, alipayOrder).Order
		ageDirectPayTestOrder(t, order.TradeNo)
		env.fake.alipayTradeState = "WAIT_BUYER_PAY"
		resetDirectPayPollThrottle()
		status, _ := pollDirectPayTestOrder(t, env.user.Id, order.TradeNo)
		assert.Equal(t, common.TopUpStatusExpired, status)
		assert.Equal(t, 1, env.fake.alipayCloses)
	})

	t.Run("Alipay refuses to close a trade that was paid", func(t *testing.T) {
		env := setupDirectPayTest(t)
		order := env.requestDirectPay(t, alipayOrder).Order
		ageDirectPayTestOrder(t, order.TradeNo)
		env.fake.alipayTradeState = "WAIT_BUYER_PAY"
		env.fake.alipayCloseCode = "ACQ.TRADE_STATUS_ERROR"
		resetDirectPayPollThrottle()
		status, _ := pollDirectPayTestOrder(t, env.user.Id, order.TradeNo)
		assert.Equal(t, common.TopUpStatusPending, status)
	})
}

func TestDirectPayCheckoutFollowsDeviceAndGatewayAvailability(t *testing.T) {
	t.Run("Alipay mobile order opens the wap payment page", func(t *testing.T) {
		env := setupDirectPayTest(t)
		operation_setting.GetPaymentSetting().AlipayWapEnabled = true
		response := env.requestDirectPay(t, `{"amount":10,"payment_method":"alipay_direct","is_mobile":true}`)
		assert.Equal(t, "success", response.Message)
		assert.Empty(t, response.Order.QRCode)

		payURL, err := url.Parse(response.Order.PayURL)
		require.NoError(t, err)
		assert.Equal(t, "https://openapi.alipay.com/gateway.do", payURL.Scheme+"://"+payURL.Host+payURL.Path)
		query := payURL.Query()
		assert.Equal(t, "alipay.trade.wap.pay", query.Get("method"))
		assert.Equal(t, "RSA2", query.Get("sign_type"))
		// The page is a signed request, so its parameters cannot be altered.
		verifyDirectPayTestSignature(t, &env.app.privateKey.PublicKey, crypto.SHA256, directPayTestAlipaySignData(query, "sign"), query.Get("sign"))
		bizContent := map[string]string{}
		require.NoError(t, common.UnmarshalJsonStr(query.Get("biz_content"), &bizContent))
		assert.Equal(t, "QUICK_WAP_WAY", bizContent["product_code"])
		assert.Equal(t, "71.50", bizContent["total_amount"])
		wantReturnURL := "https://dashboard.example.com/wallet?direct_pay_trade_no=" + response.Order.TradeNo
		assert.Equal(t, wantReturnURL, bizContent["quit_url"])
		assert.Equal(t, wantReturnURL, query.Get("return_url"))
		assert.Empty(t, bizContent["return_url"], "return_url must not be duplicated inside biz_content")
		assert.Equal(t, "https://dashboard.example.com"+directPayTestNotifyPath+"alipay", query.Get("notify_url"))
		assert.Empty(t, bizContent["notify_url"], "notify_url must not be duplicated inside biz_content")
		assert.Empty(t, env.fake.alipayPrecreates)
	})

	t.Run("Alipay desktop order keeps the QR code", func(t *testing.T) {
		env := setupDirectPayTest(t)
		operation_setting.GetPaymentSetting().AlipayWapEnabled = true
		response := env.requestDirectPay(t, `{"amount":10,"payment_method":"alipay_direct","is_mobile":false}`)
		assert.Equal(t, directPayTestQRCode, response.Order.QRCode)
		assert.Empty(t, response.Order.PayURL)
	})

	// 当面付 is asked for first; its refusal for an application without the
	// product turns the desktop order into a QR code of the 手机网站支付 page.
	for _, subCode := range alipayPrecreateForbiddenCodes {
		t.Run("Alipay desktop order shows the wap page as a QR code when precreate answers "+subCode, func(t *testing.T) {
			env := setupDirectPayTest(t)
			operation_setting.GetPaymentSetting().AlipayWapEnabled = true
			// The stub records the request before it consults this hook.
			env.fake.alipay = func(form url.Values) string {
				if form.Get("method") == "alipay.trade.precreate" {
					return `{"code":"40004","msg":"Business Failed","sub_code":"` + subCode + `","sub_msg":"no permission"}`
				}
				return env.fake.alipayDefault(form.Get("method"), form)
			}
			response := env.requestDirectPay(t, `{"amount":10,"payment_method":"alipay_direct","is_mobile":false}`)
			assert.Equal(t, "success", response.Message)
			assert.Empty(t, response.Order.PayURL)
			require.Len(t, env.fake.alipayPrecreates, 1)

			qrURL, err := url.Parse(response.Order.QRCode)
			require.NoError(t, err)
			assert.Less(t, len(response.Order.QRCode), 200, "desktop WAP fallback QR must use a compact short-link URL")
			assert.Equal(t, "https://dashboard.example.com", qrURL.Scheme+"://"+qrURL.Host)
			require.True(t, strings.HasPrefix(qrURL.Path, alipayWapRedirectPath+"/"))
			shortToken := strings.TrimPrefix(qrURL.Path, alipayWapRedirectPath+"/")

			// Scanning the short-link signs a fresh alipay.trade.wap.pay redirect on demand.
			rec := httptest.NewRecorder()
			ctx, _ := gin.CreateTestContext(rec)
			ctx.Request = httptest.NewRequest(http.MethodGet, qrURL.Path, nil)
			ctx.Params = gin.Params{{Key: "token", Value: shortToken}}
			AlipayWapRedirect(ctx)
			require.Equal(t, http.StatusFound, rec.Code)

			payURL, err := url.Parse(rec.Header().Get("Location"))
			require.NoError(t, err)
			assert.Equal(t, "https://openapi.alipay.com/gateway.do", payURL.Scheme+"://"+payURL.Host+payURL.Path)
			query := payURL.Query()
			assert.Equal(t, "alipay.trade.wap.pay", query.Get("method"))
			verifyDirectPayTestSignature(t, &env.app.privateKey.PublicKey, crypto.SHA256, directPayTestAlipaySignData(query, "sign"), query.Get("sign"))
			assert.Equal(t, "https://dashboard.example.com"+directPayTestNotifyPath+"alipay", query.Get("notify_url"))
			assert.Equal(t, "https://dashboard.example.com"+directPayReturnPagePath, query.Get("return_url"))
			bizContent := map[string]string{}
			require.NoError(t, common.UnmarshalJsonStr(query.Get("biz_content"), &bizContent))
			assert.Equal(t, response.Order.TradeNo, bizContent["out_trade_no"])
			assert.Equal(t, "71.50", bizContent["total_amount"])
			assert.Empty(t, bizContent["notify_url"])
			assert.Empty(t, bizContent["return_url"])

			// Tampered tokens are rejected cleanly.
			badRec := httptest.NewRecorder()
			badCtx, _ := gin.CreateTestContext(badRec)
			badCtx.Request = httptest.NewRequest(http.MethodGet, alipayWapRedirectPath+"/tampered", nil)
			badCtx.Params = gin.Params{{Key: "token", Value: shortToken + "x"}}
			AlipayWapRedirect(badCtx)
			assert.Equal(t, http.StatusBadRequest, badRec.Code)

			// Second desktop order within the refusal cache skips TradePrecreate.
			second := env.requestDirectPay(t, `{"amount":10,"payment_method":"alipay_direct","is_mobile":false}`)
			assert.Equal(t, "success", second.Message)
			assert.Len(t, env.fake.alipayPrecreates, 1)
		})
	}

	t.Run("Alipay desktop order fails on any other precreate refusal", func(t *testing.T) {
		env := setupDirectPayTest(t)
		operation_setting.GetPaymentSetting().AlipayWapEnabled = true
		env.fake.alipay = func(form url.Values) string {
			if form.Get("method") == "alipay.trade.precreate" {
				return `{"code":"40004","msg":"Business Failed","sub_code":"ACQ.INVALID_PARAMETER","sub_msg":"invalid"}`
			}
			return env.fake.alipayDefault(form.Get("method"), form)
		}
		response := env.requestDirectPay(t, `{"amount":10,"payment_method":"alipay_direct","is_mobile":false}`)
		assert.Equal(t, "error", response.Message)
		assert.Empty(t, response.Order.TradeNo)
	})

	t.Run("WeChat Pay mobile order opens the H5 cashier", func(t *testing.T) {
		env := setupDirectPayTest(t)
		operation_setting.GetPaymentSetting().WechatPayH5Enabled = true
		response := env.requestDirectPay(t, `{"amount":10,"payment_method":"wxpay_direct","is_mobile":true}`)
		assert.Equal(t, "success", response.Message)
		wantReturnURL := "https://dashboard.example.com/wallet?direct_pay_trade_no=" + response.Order.TradeNo
		assert.Equal(t, "https://wx.tenpay.com/cgi-bin/mmpayweb-bin/checkmweb?prepay_id=wx1&redirect_url="+url.QueryEscape(wantReturnURL), response.Order.PayURL)
		assert.Empty(t, response.Order.QRCode)
		require.Len(t, env.fake.wechatOrders, 1)
		scene, ok := env.fake.wechatOrders[0]["scene_info"].(map[string]any)
		require.True(t, ok)
		// The payer address is the one the checkout request came from.
		assert.Equal(t, "192.0.2.1", scene["payer_client_ip"])
		h5Info, ok := scene["h5_info"].(map[string]any)
		require.True(t, ok, "WeChat H5 requires a nested h5_info object")
		assert.Equal(t, "Wap", h5Info["type"])
		assert.Equal(t, wantReturnURL, h5Info["wap_url"])
		assert.NotEmpty(t, h5Info["wap_name"])
	})

	t.Run("WeChat Pay mobile order uses the QR code while H5 is off", func(t *testing.T) {
		env := setupDirectPayTest(t)
		response := env.requestDirectPay(t, `{"amount":10,"payment_method":"wxpay_direct","is_mobile":true}`)
		assert.Equal(t, directPayTestCodeURL, response.Order.QRCode)
		assert.Empty(t, response.Order.PayURL)
		_, hasScene := env.fake.wechatOrders[0]["scene_info"]
		assert.False(t, hasScene)
	})

	t.Run("WeChat Pay falls back to the QR code when H5 is rejected", func(t *testing.T) {
		env := setupDirectPayTest(t)
		operation_setting.GetPaymentSetting().WechatPayH5Enabled = true
		h5Requests := 0
		env.fake.wechat = func(method, uri string, body []byte) (int, string) {
			if uri == "/v3/pay/transactions/h5" {
				h5Requests++
				return http.StatusForbidden, `{"code":"NO_AUTH","message":"商户未开通H5支付"}`
			}
			return env.fake.wechatDefault(method, uri, body)
		}
		response := env.requestDirectPay(t, `{"amount":10,"payment_method":"wxpay_direct","is_mobile":true}`)
		assert.Equal(t, "success", response.Message)
		assert.Equal(t, directPayTestCodeURL, response.Order.QRCode)
		assert.Equal(t, 1, h5Requests)
		assert.Len(t, env.fake.wechatOrders, 1)
	})
}

func TestDirectPayAlipayCertificateModeChecksCertificateSerialNumbers(t *testing.T) {
	env := setupDirectPayTest(t)
	paymentSetting := operation_setting.GetPaymentSetting()
	paymentSetting.AlipayPublicKey = ""
	paymentSetting.AlipayAppCert = env.app.selfSignedCertificate(t, "app")
	paymentSetting.AlipayPublicCert = env.fake.alipaySigner.selfSignedCertificate(t, "alipay")
	paymentSetting.AlipayRootCert = env.fake.alipaySigner.selfSignedCertificate(t, "root")
	alipayCertSN, err := alipay.GetCertSN([]byte(paymentSetting.AlipayPublicCert))
	require.NoError(t, err)
	appCertSN, err := alipay.GetCertSN([]byte(paymentSetting.AlipayAppCert))
	require.NoError(t, err)
	env.fake.alipayCertSN = alipayCertSN
	resetDirectPayClients()

	// Requests name the application certificate; the SDK verified the signed
	// response carrying the matching Alipay certificate number.
	order := env.requestDirectPay(t, `{"amount":10,"payment_method":"alipay_direct"}`)
	assert.Equal(t, "success", order.Message)
	assert.Equal(t, directPayTestQRCode, order.Order.QRCode)
	assert.Equal(t, appCertSN, env.fake.alipayPrecreateForm.Get("app_cert_sn"))
	assert.NotEmpty(t, env.fake.alipayPrecreateForm.Get("alipay_root_cert_sn"))

	// A notification naming the configured certificates settles the order.
	fields := env.fake.alipayPaidFields(order.Order.TradeNo, "TRADE_SUCCESS", "71.50")
	fields["app_cert_sn"] = appCertSN
	fields["alipay_cert_sn"] = alipayCertSN
	recorder := postDirectPayNotification(t, AlipayDirectNotify, alipayDirectTestRequest(env.fake.alipayNotification(fields)))
	assert.Equal(t, "success", recorder.Body.String())
	assert.Equal(t, 10*500000, env.userQuota(t))

	// Real Alipay async notifications omit app_cert_sn and alipay_cert_sn in
	// certificate mode; VerifySignWithCert cryptographically binds the configured
	// Alipay public key certificate.
	omitSNOrder := env.insertPendingDirectPayOrder(t, model.PaymentProviderAlipay, model.PaymentMethodAlipayDirect)
	fields = env.fake.alipayPaidFields(omitSNOrder.TradeNo, "TRADE_SUCCESS", "71.50")
	recorder = postDirectPayNotification(t, AlipayDirectNotify, alipayDirectTestRequest(env.fake.alipayNotification(fields)))
	assert.Equal(t, "success", recorder.Body.String())
	assert.Equal(t, common.TopUpStatusSuccess, env.storedOrder(t, omitSNOrder.TradeNo).Status)
	assert.Equal(t, 20*500000, env.userQuota(t))

	// A correctly signed notification naming a different Alipay certificate is still rejected.
	pending := env.insertPendingDirectPayOrder(t, model.PaymentProviderAlipay, model.PaymentMethodAlipayDirect)
	fields = env.fake.alipayPaidFields(pending.TradeNo, "TRADE_SUCCESS", "71.50")
	fields["app_cert_sn"] = appCertSN
	fields["alipay_cert_sn"] = "00000000000000000000000000000000"
	recorder = postDirectPayNotification(t, AlipayDirectNotify, alipayDirectTestRequest(env.fake.alipayNotification(fields)))
	assert.Equal(t, "fail", recorder.Body.String())
	assert.Equal(t, common.TopUpStatusPending, env.storedOrder(t, pending.TradeNo).Status)
	assert.Equal(t, 20*500000, env.userQuota(t))
}

func TestDirectPayAmountQuote(t *testing.T) {
	env := setupDirectPayTest(t)

	quote := env.requestDirectPayAmount(t, 10)
	assert.Equal(t, "success", quote["message"])
	assert.Equal(t, "71.50", quote["data"])

	quote = env.requestDirectPayAmount(t, 20000)
	assert.Equal(t, "error", quote["message"])
	assert.Equal(t, "Payment amount cannot exceed {{max}}", quote["message_key"])

	operation_setting.GetPaymentSetting().DirectPayMinTopUp = 5
	quote = env.requestDirectPayAmount(t, 1)
	assert.Equal(t, "Top-up amount cannot be less than {{min}}", quote["message_key"])
	operation_setting.GetPaymentSetting().DirectPayMinTopUp = 1

	// Token-denominated amounts are charged per whole unit.
	operation_setting.GetGeneralSetting().QuotaDisplayType = operation_setting.QuotaDisplayTypeTokens
	quote = env.requestDirectPayAmount(t, 750000)
	assert.Equal(t, "success", quote["message"])
	assert.Equal(t, "7.15", quote["data"])
}

func TestDirectPayCreateOrderFailures(t *testing.T) {
	t.Run("gateway rejects the order", func(t *testing.T) {
		env := setupDirectPayTest(t)
		env.fake.alipay = func(url.Values) string {
			return `{"code":"40004","msg":"Business Failed","sub_code":"ACQ.ACCESS_FORBIDDEN","sub_msg":"无权限"}`
		}
		response := env.requestDirectPay(t, `{"amount":10,"payment_method":"alipay_direct"}`)
		assert.Equal(t, "error", response.Message)
		var reason string
		require.NoError(t, common.Unmarshal(response.Data, &reason))
		assert.Equal(t, "Failed to start payment", reason)
		// No gateway order exists, so the local order must not stay payable.
		var failed int64
		require.NoError(t, model.DB.Model(&model.TopUp{}).Where("user_id = ? AND status = ?", env.user.Id, common.TopUpStatusFailed).Count(&failed).Error)
		assert.Equal(t, int64(1), failed)
	})

	t.Run("disabled gateway", func(t *testing.T) {
		env := setupDirectPayTest(t)
		operation_setting.GetPaymentSetting().WechatPayEnabled = false
		response := env.requestDirectPay(t, `{"amount":10,"payment_method":"wxpay_direct"}`)
		assert.Equal(t, "Payment method does not exist", response.MessageKey)
	})

	t.Run("unknown payment method", func(t *testing.T) {
		env := setupDirectPayTest(t)
		response := env.requestDirectPay(t, `{"amount":10,"payment_method":"sub2api_alipay"}`)
		assert.Equal(t, "Payment method does not exist", response.MessageKey)
	})
}

func TestGetTopUpInfoListsEnabledDirectPayMethods(t *testing.T) {
	setupDirectPayTest(t)
	topUpInfo := func(t *testing.T) map[string]any {
		t.Helper()
		recorder := httptest.NewRecorder()
		context, _ := gin.CreateTestContext(recorder)
		context.Request = httptest.NewRequest(http.MethodGet, "/api/user/topup/info", nil)
		GetTopUpInfo(context)
		info := map[string]any{}
		require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &info))
		return info["data"].(map[string]any)
	}

	info := topUpInfo(t)
	assert.Equal(t, true, info["enable_direct_pay_topup"])
	assert.Equal(t, float64(1), info["direct_pay_min_topup"])
	methods := info["pay_methods"].([]any)
	require.Len(t, methods, 2)
	alipayMethod := methods[0].(map[string]any)
	assert.Equal(t, model.PaymentMethodAlipayDirect, alipayMethod["type"])
	assert.Equal(t, "1", alipayMethod["min_topup"])
	assert.Equal(t, model.PaymentMethodWxpayDirect, methods[1].(map[string]any)["type"])

	operation_setting.GetPaymentSetting().WechatPayEnabled = false
	methods = topUpInfo(t)["pay_methods"].([]any)
	require.Len(t, methods, 1)
	assert.Equal(t, model.PaymentMethodAlipayDirect, methods[0].(map[string]any)["type"])

	operation_setting.GetPaymentSetting().AlipayEnabled = false
	info = topUpInfo(t)
	assert.Equal(t, false, info["enable_direct_pay_topup"])
	assert.Empty(t, info["pay_methods"])
}

func TestUpdateOptionValidatesDirectPaySettings(t *testing.T) {
	db := setupModelListControllerTestDB(t)
	require.NoError(t, db.AutoMigrate(&model.Option{}))
	originalOptionMap := common.OptionMap
	paymentSetting := operation_setting.GetPaymentSetting()
	originalPayment := *paymentSetting
	t.Cleanup(func() {
		common.OptionMap = originalOptionMap
		*paymentSetting = originalPayment
	})
	common.OptionMap = map[string]string{}
	keys := newDirectPayTestKeys(t)

	steps := []struct {
		name      string
		key       string
		value     string
		wantError string
	}{
		{"zero minimum top-up", operation_setting.DirectPayMinTopUpOptionKey, "0", "Minimum top-up amount must be greater than 0"},
		{"Alipay private key is not a key", operation_setting.AlipayPrivateKeyOptionKey, "not a key", "The Alipay application private key is invalid"},
		{"Alipay public key in the private key field", operation_setting.AlipayPrivateKeyOptionKey, keys.alipayPublicKey, "The Alipay application private key is invalid"},
		{"Alipay private key as PEM", operation_setting.AlipayPrivateKeyOptionKey, keys.wechatPrivateKey, ""},
		{"Alipay private key as the key tool exports it", operation_setting.AlipayPrivateKeyOptionKey, keys.alipayPrivateKey, ""},
		{"Alipay public key is not a key", operation_setting.AlipayPublicKeyOptionKey, "not a key", "The Alipay public key is invalid"},
		{"Alipay private key in the public key field", operation_setting.AlipayPublicKeyOptionKey, keys.alipayPrivateKey, "The Alipay public key is invalid"},
		{"Alipay public key", operation_setting.AlipayPublicKeyOptionKey, keys.alipayPublicKey, ""},
		{"Alipay certificate is not a certificate", operation_setting.AlipayAppCertOptionKey, "not a certificate", "The Alipay certificate is invalid"},
		{"Alipay root certificate is not a certificate", operation_setting.AlipayRootCertOptionKey, "not a certificate", "The Alipay root certificate is invalid"},
		{"Alipay notify URL with another scheme", operation_setting.AlipayNotifyURLOptionKey, "ftp://example.com/notify", "The Alipay notify URL must use https://"},
		{"Alipay notify URL with plaintext http", operation_setting.AlipayNotifyURLOptionKey, "http://example.com/notify", "The Alipay notify URL must use https://"},
		{"Alipay notify URL", operation_setting.AlipayNotifyURLOptionKey, "https://example.com/notify", ""},
		{"WeChat Pay private key is not a key", operation_setting.WechatPayPrivateKeyOptionKey, "not a key", "The WeChat Pay merchant private key is invalid"},
		{"WeChat Pay private key", operation_setting.WechatPayPrivateKeyOptionKey, keys.wechatPrivateKey, ""},
		{"APIv3 key with another length", operation_setting.WechatPayAPIV3KeyOptionKey, "short", "The WeChat Pay APIv3 key must be 32 characters"},
		{"APIv3 key", operation_setting.WechatPayAPIV3KeyOptionKey, directPayTestWechatAPIV3Key, ""},
		{"WeChat Pay public key is not a key", operation_setting.WechatPayPublicKeyOptionKey, "not a key", "The WeChat Pay public key is invalid"},
		{"WeChat Pay public key", operation_setting.WechatPayPublicKeyOptionKey, keys.wechatPublicKey, ""},
		{"public key ID without its prefix", operation_setting.WechatPayPublicKeyIDOptionKey, "0000000000000000", "The WeChat Pay public key ID must start with " + operation_setting.WechatPayPublicKeyIDPrefix},
		{"public key ID", operation_setting.WechatPayPublicKeyIDOptionKey, directPayTestWechatPublicKeyID, ""},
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
	assert.Equal(t, keys.alipayPrivateKey, paymentSetting.AlipayPrivateKey)
	assert.Equal(t, directPayTestWechatAPIV3Key, paymentSetting.WechatPayAPIV3Key)

	// Secrets are never echoed back; the console only learns that they are set.
	recorder := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(recorder)
	context.Request = httptest.NewRequest(http.MethodGet, "/api/option/", nil)
	GetOptions(context)
	response := struct {
		Success bool           `json:"success"`
		Data    []model.Option `json:"data"`
	}{}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	require.True(t, response.Success)
	returned := map[string]string{}
	for _, option := range response.Data {
		returned[option.Key] = option.Value
	}
	assert.Equal(t, keys.alipayPublicKey, returned[operation_setting.AlipayPublicKeyOptionKey])
	assert.Equal(t, keys.wechatPublicKey, returned[operation_setting.WechatPayPublicKeyOptionKey])
	assert.NotContains(t, returned, operation_setting.AlipayPrivateKeyOptionKey)
	assert.NotContains(t, returned, operation_setting.WechatPayPrivateKeyOptionKey)
	assert.NotContains(t, returned, operation_setting.WechatPayAPIV3KeyOptionKey)
	assert.Equal(t, "true", returned["payment_setting.alipay_private_key_configured"])
	assert.Equal(t, "true", returned["payment_setting.wechat_pay_private_key_configured"])
	assert.Equal(t, "true", returned["payment_setting.wechat_pay_api_v3_key_configured"])

	// The flags are computed, so they cannot be written.
	recorder = httptest.NewRecorder()
	context, _ = gin.CreateTestContext(recorder)
	context.Request = httptest.NewRequest(http.MethodPut, "/api/option/", strings.NewReader(`{"key":"payment_setting.alipay_private_key_configured","value":"false"}`))
	UpdateOption(context)
	assert.Contains(t, recorder.Body.String(), `"success":false`)
}

func TestWaffoPancakeRejectsCnySubscription(t *testing.T) {
	env := setupDirectPayTest(t)
	require.NoError(t, model.DB.AutoMigrate(&model.SubscriptionPlan{}, &model.SubscriptionOrder{}))
	plan := &model.SubscriptionPlan{Id: 351, Title: "CNY", PriceAmount: 99, Currency: "CNY", Enabled: true, WaffoPancakeProductId: "product"}
	require.NoError(t, model.DB.Create(plan).Error)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"plan_id":351}`))
	c.Set("id", env.user.Id)
	SubscriptionRequestWaffoPancakePay(c)
	assert.Contains(t, rec.Body.String(), "Unsupported subscription currency")
	var count int64
	require.NoError(t, model.DB.Model(&model.SubscriptionOrder{}).Count(&count).Error)
	assert.Zero(t, count)
}

func TestStripeSubscriptionUsesCheckoutCurrencyAfterPlanEdit(t *testing.T) {
	env := setupDirectPayTest(t)
	require.NoError(t, model.DB.AutoMigrate(&model.SubscriptionPlan{}, &model.SubscriptionOrder{}, &model.UserSubscription{}, &model.TopUpRefund{}, &model.InvoiceRequest{}))
	plan := &model.SubscriptionPlan{Id: 352, Title: "CNY", PriceAmount: 99, Currency: "CNY", Enabled: true}
	require.NoError(t, model.DB.Create(plan).Error)
	order := &model.SubscriptionOrder{
		UserId: env.user.Id, PlanId: plan.Id, Money: plan.PriceAmount, Currency: plan.Currency, TradeNo: "stripe-cny",
		PaymentProvider: model.PaymentProviderStripe, PaymentMethod: model.PaymentMethodStripe, Status: common.TopUpStatusPending,
	}
	require.NoError(t, order.Insert())
	require.NoError(t, model.DB.Model(plan).Update("currency", "USD").Error)
	require.NoError(t, model.PurgeSubscriptionPlanCache())
	event := stripe.Event{Data: &stripe.EventData{Object: map[string]any{"currency": "usd", "amount_total": 9900}}}
	assert.False(t, fulfillOrder(t.Context(), event, order.TradeNo, "", "127.0.0.1"))
	assert.Equal(t, common.TopUpStatusPending, model.GetSubscriptionOrderByTradeNo(order.TradeNo).Status)
	event.Data.Object["currency"] = "cny"
	require.True(t, fulfillOrder(t.Context(), event, order.TradeNo, "", "127.0.0.1"))
	require.Equal(t, "CNY", env.storedOrder(t, order.TradeNo).Currency)
	result, err := model.ApplyGatewaySubscriptionRefund(order.TradeNo, model.PaymentProviderStripe, "stripe-partial", decimal.NewFromInt(9), false, "refund")
	require.NoError(t, err)
	assert.Equal(t, "CNY", result.Currency)
	summaries, err := model.GetUserInvoiceSummaries(env.user.Id)
	require.NoError(t, err)
	require.Len(t, summaries, 1)
	assert.Equal(t, "CNY", summaries[0].Currency)
	assert.Equal(t, 90.0, summaries[0].AvailableAmount)
}

func TestSubscriptionDirectPayCancellationAndLatePayment(t *testing.T) {
	env := setupDirectPayTest(t)
	require.NoError(t, model.DB.AutoMigrate(&model.SubscriptionPlan{}, &model.SubscriptionOrder{}, &model.UserSubscription{}, &model.TopUpRefund{}, &model.InvoiceRequest{}))
	plan := &model.SubscriptionPlan{Id: 353, Title: "Limited", PriceAmount: 99, Currency: "CNY", Enabled: true, MaxPurchasePerUser: 1}
	require.NoError(t, model.DB.Create(plan).Error)
	order := &model.SubscriptionOrder{
		UserId: env.user.Id, PlanId: plan.Id, Money: 99, TradeNo: "SUBUSR-one",
		PaymentProvider: model.PaymentProviderAlipay, PaymentMethod: model.PaymentMethodAlipayDirect, Status: common.TopUpStatusPending,
	}
	require.NoError(t, order.Insert())
	cancel := func(userId int, tradeNo string, expectedStatus string) {
		t.Helper()
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/", nil)
		c.Params = gin.Params{{Key: "trade_no", Value: tradeNo}}
		c.Set("id", userId)
		CancelSubscriptionDirectPayOrder(c)
		var response struct {
			Success bool `json:"success"`
			Data    struct {
				Status string `json:"status"`
			} `json:"data"`
		}
		require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &response))
		assert.Equal(t, expectedStatus != common.TopUpStatusPending, response.Success, rec.Body.String())
		if response.Success {
			assert.Equal(t, expectedStatus, response.Data.Status)
		}
		assert.Equal(t, expectedStatus, model.GetSubscriptionOrderByTradeNo(tradeNo).Status)
	}
	cancel(env.user.Id+1, order.TradeNo, common.TopUpStatusPending)
	assert.Zero(t, env.fake.alipayQueries)
	env.fake.alipayCloseCode = "ACQ.TRADE_NOT_EXIST"
	cancel(env.user.Id, order.TradeNo, common.TopUpStatusPending)
	second := &model.SubscriptionOrder{
		UserId: env.user.Id, PlanId: plan.Id, Money: 99, TradeNo: "SUBUSR-two",
		PaymentProvider: model.PaymentProviderWechatPay, PaymentMethod: model.PaymentMethodWxpayDirect, Status: common.TopUpStatusPending,
	}
	require.ErrorIs(t, second.Insert(), model.ErrSubscriptionPurchaseLimit)
	env.fake.alipayTradeState, env.fake.alipayCloseCode = "WAIT_BUYER_PAY", ""
	cancel(env.user.Id, order.TradeNo, common.TopUpStatusExpired)
	assert.Equal(t, 2, env.fake.alipayCloses)
	require.NoError(t, second.Insert())
	require.ErrorIs(t, model.ApprovePaidSubscriptionOrder(second.TradeNo), model.ErrSubscriptionOrderStatusInvalid)
	env.fake.wechatTradeState, env.fake.wechatTotalCents = "SUCCESS", 9900
	cancel(env.user.Id, second.TradeNo, common.TopUpStatusSuccess)
	assert.Zero(t, env.fake.wechatCloses)

	// A delayed payment on the expired order remains available for a refund
	// or explicit approval. Retries can never trigger the approval themselves.
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/", nil)
	for range 2 {
		require.True(t, creditDirectPayOrder(c, order.PaymentProvider, order.TradeNo, decimal.NewFromInt(99), "late"))
	}
	review := model.GetSubscriptionOrderByTradeNo(order.TradeNo)
	require.Equal(t, model.SubscriptionOrderPaidPendingReview, review.Status)
	assert.Contains(t, review.ProviderPayload, "late")
	// A stale confirmation for a pending order cannot override the limit.
	c.Params = gin.Params{{Key: "trade_no", Value: order.TradeNo}}
	AdminCompleteSubscriptionOrder(c)
	require.Equal(t, model.SubscriptionOrderPaidPendingReview, model.GetSubscriptionOrderByTradeNo(order.TradeNo).Status)
	subs, err := model.GetAllActiveUserSubscriptions(env.user.Id)
	require.NoError(t, err)
	require.Len(t, subs, 1)
	_, _, _, err = model.RefundTopUp(order.TradeNo, "duplicate purchase", 1, "127.0.0.1")
	require.NoError(t, err)
	require.ErrorIs(t, model.ApprovePaidSubscriptionOrder(order.TradeNo), model.ErrSubscriptionOrderStatusInvalid)
	subs, err = model.GetAllActiveUserSubscriptions(env.user.Id)
	require.NoError(t, err)
	require.Len(t, subs, 1)
	assert.Equal(t, second.TradeNo, subs[0].Subscription.OrderTradeNo)
}

func TestDirectPaySubscriptionOrderWebhookIsIdempotent(t *testing.T) {
	env := setupDirectPayTest(t)
	require.NoError(t, model.DB.AutoMigrate(
		&model.SubscriptionPlan{},
		&model.SubscriptionOrder{},
		&model.UserSubscription{},
		&model.TopUpRefund{},
	))

	plan := &model.SubscriptionPlan{
		Title:         "Direct Pay Plan",
		PriceAmount:   10,
		Currency:      "USD",
		DurationUnit:  model.SubscriptionDurationMonth,
		DurationValue: 1,
		TotalAmount:   1000,
		Enabled:       true,
	}
	plan.NormalizeDefaults()
	require.NoError(t, model.DB.Create(plan).Error)

	recorder := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(recorder)
	context.Request = httptest.NewRequest(http.MethodPost, "/api/subscription/direct-pay/pay",
		strings.NewReader(`{"plan_id":`+strconv.Itoa(plan.Id)+`,"payment_method":"alipay_direct"}`))
	context.Request.Header.Set("Content-Type", "application/json")
	context.Set("id", env.user.Id)
	SubscriptionRequestDirectPay(context)

	require.Equal(t, http.StatusOK, recorder.Code)
	var response struct {
		Message string             `json:"message"`
		Data    directPayTestOrder `json:"data"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	require.Equal(t, "success", response.Message)
	require.NotEmpty(t, response.Data.TradeNo)

	order := model.GetSubscriptionOrderByTradeNo(response.Data.TradeNo)
	require.NotNil(t, order)
	require.Equal(t, model.PaymentProviderAlipay, order.PaymentProvider)
	require.Equal(t, "CNY", order.Currency)
	require.Equal(t, common.TopUpStatusPending, order.Status)

	notifyContext, _ := gin.CreateTestContext(httptest.NewRecorder())
	notifyContext.Request = httptest.NewRequest(http.MethodPost, "/api/user/direct-pay/notify/alipay", nil)
	paid := decimal.NewFromFloat(order.Money)
	require.True(t, creditDirectPayOrder(notifyContext, model.PaymentProviderAlipay, order.TradeNo, paid, "txn-sub-1"))

	completed := model.GetSubscriptionOrderByTradeNo(order.TradeNo)
	require.NotNil(t, completed)
	require.Equal(t, common.TopUpStatusSuccess, completed.Status)
	subscriptions, err := model.GetAllActiveUserSubscriptions(env.user.Id)
	require.NoError(t, err)
	require.NotEmpty(t, subscriptions)

	// A repeated callback must not create a second subscription.
	require.True(t, creditDirectPayOrder(notifyContext, model.PaymentProviderAlipay, order.TradeNo, paid, "txn-sub-1"))
	repeated, err := model.GetAllActiveUserSubscriptions(env.user.Id)
	require.NoError(t, err)
	require.Len(t, repeated, len(subscriptions))

	// A gateway refund notification revokes the subscription and marks both the
	// subscription order and its mirrored top-up order refunded.
	refundFields := env.fake.alipayPaidFields(order.TradeNo, "TRADE_CLOSED", paid.StringFixed(2))
	refundFields["refund_fee"] = paid.StringFixed(2)
	refundFields["out_biz_no"] = "alipay-sub-refund-1"
	refundRec := postDirectPayNotification(t, AlipayDirectNotify, alipayDirectTestRequest(env.fake.alipayNotification(refundFields)))
	assert.Equal(t, "success", refundRec.Body.String())
	assert.Equal(t, common.TopUpStatusRefunded, model.GetSubscriptionOrderByTradeNo(order.TradeNo).Status)
	assert.Equal(t, common.TopUpStatusRefunded, model.GetTopUpByTradeNo(order.TradeNo).Status)
	afterRefund, err := model.GetAllActiveUserSubscriptions(env.user.Id)
	require.NoError(t, err)
	assert.Empty(t, afterRefund)
}

func TestDirectPayCnyAmountIsQuotedPaidAndCreditedExactly(t *testing.T) {
	env := setupDirectPayTest(t)
	operation_setting.GetGeneralSetting().QuotaDisplayType = operation_setting.QuotaDisplayTypeCNY
	require.NoError(t, model.DB.AutoMigrate(&model.InvoiceRequest{}, &model.TopUpRefund{}))

	quote := env.requestDirectPayQuote(t, `{"cny_amount":10}`)
	assert.Equal(t, "success", quote["message"])
	assert.Equal(t, "10.00", quote["data"])

	response := env.requestDirectPay(t, `{"cny_amount":10,"payment_method":"alipay_direct"}`)
	require.Equal(t, "success", response.Message)
	assert.InDelta(t, 10, response.Order.Money, 0.001)

	// Alipay is asked for the CNY amount, under a title that names it
	require.Len(t, env.fake.alipayPrecreates, 1)
	sent := env.fake.alipayPrecreates[0]
	assert.Equal(t, "10.00", sent["total_amount"])
	assert.Contains(t, sent["subject"], "(10.00元)")

	// 10 CNY buys 10 / 7.15 units, and the order keeps the exact quota of that
	stored := env.storedOrder(t, response.Order.TradeNo)
	assert.Equal(t, int64(1), stored.Amount)
	require.NotNil(t, stored.ExactQuota)
	assert.Equal(t, 699300, *stored.ExactQuota)
	assert.Equal(t, 699300, stored.CreditedQuota)

	// Alipay reports the payment: polling credits exactly that quota
	env.fake.alipayTradeState = "TRADE_SUCCESS"
	env.fake.alipayTotal = "10.00"
	resetDirectPayPollThrottle()
	status, _ := pollDirectPayTestOrder(t, env.user.Id, response.Order.TradeNo)
	assert.Equal(t, common.TopUpStatusSuccess, status)
	assert.Equal(t, 699300, env.userQuota(t))

	// The asynchronous notification of the same payment credits nothing more
	recorder := postDirectPayNotification(t, AlipayDirectNotify,
		alipayDirectTestRequest(env.fake.alipayNotification(env.fake.alipayPaidFields(response.Order.TradeNo, "TRADE_SUCCESS", "10.00"))))
	assert.Equal(t, http.StatusOK, recorder.Code)
	assert.Equal(t, 699300, env.userQuota(t))

	// A refund takes back exactly the quota the order credited
	_, deducted, shortfall, err := model.RefundTopUp(response.Order.TradeNo, "customer requested", 1, "127.0.0.1")
	require.NoError(t, err)
	assert.Equal(t, 699300, deducted)
	assert.Equal(t, 0, shortfall)
	assert.Equal(t, 0, env.userQuota(t))
}

func TestDirectPayCnyAmountChargesWechatPayInCentsOfTheCnyAmount(t *testing.T) {
	env := setupDirectPayTest(t)
	operation_setting.GetGeneralSetting().QuotaDisplayType = operation_setting.QuotaDisplayTypeCNY

	response := env.requestDirectPay(t, `{"cny_amount":12.34,"payment_method":"wxpay_direct"}`)
	require.Equal(t, "success", response.Message)

	require.Len(t, env.fake.wechatOrders, 1)
	sent := env.fake.wechatOrders[0]
	amount, ok := sent["amount"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, float64(1234), amount["total"])
	assert.Contains(t, sent["description"], "(12.34元)")

	// The paid notification credits floor(12.34 × 500000 / 7.15)
	recorder := postDirectPayNotification(t, WechatPayDirectNotify,
		env.fake.wechatNotification(env.fake.wechatPaidResult(response.Order.TradeNo, "SUCCESS", 1234), "TRANSACTION.SUCCESS", time.Now(), env.fake.wechatSigner))
	assert.Equal(t, http.StatusOK, recorder.Code)
	assert.Equal(t, 862937, env.userQuota(t))
}

func TestDirectPayCnyAmountCostsWhatWholeUnitsCost(t *testing.T) {
	env := setupDirectPayTest(t)
	operation_setting.GetGeneralSetting().QuotaDisplayType = operation_setting.QuotaDisplayTypeCNY

	// 71.50 CNY is ten units at 7.15 per unit: the same charge and credit as a
	// ten-unit top-up
	assert.Equal(t, "71.50", env.requestDirectPayQuote(t, `{"cny_amount":71.5}`)["data"])
	response := env.requestDirectPay(t, `{"cny_amount":71.5,"payment_method":"alipay_direct"}`)
	require.Equal(t, "success", response.Message)
	stored := env.storedOrder(t, response.Order.TradeNo)
	assert.Equal(t, int64(10), stored.Amount)
	require.NotNil(t, stored.ExactQuota)
	assert.Equal(t, 10*500000, *stored.ExactQuota)

	// A whole-unit request keeps its price on a CNY console
	assert.Equal(t, "715.00", env.requestDirectPayQuote(t, `{"amount":100}`)["data"])
}

func TestDirectPayCnyAmountAppliesThePresetDiscountAndTheGroupRatio(t *testing.T) {
	env := setupDirectPayTest(t)
	operation_setting.GetGeneralSetting().QuotaDisplayType = operation_setting.QuotaDisplayTypeCNY
	operation_setting.GetPaymentSetting().AmountDiscount = map[int]float64{100: 0.9}
	oldTopupGroupRatio := common.TopupGroupRatio2JSONString()
	originalDiscounts := operation_setting.GetPaymentSetting().AmountDiscount
	require.NoError(t, common.UpdateTopupGroupRatioByJSONString(`{"default":2}`))
	t.Cleanup(func() {
		require.NoError(t, common.UpdateTopupGroupRatioByJSONString(oldTopupGroupRatio))
		operation_setting.GetPaymentSetting().AmountDiscount = originalDiscounts
	})

	// The charge is the CNY amount times the preset discount and the group ratio
	assert.Equal(t, "180.00", env.requestDirectPayQuote(t, `{"cny_amount":100}`)["data"])
	// Only a whole amount matches a preset
	assert.Equal(t, "201.00", env.requestDirectPayQuote(t, `{"cny_amount":100.5}`)["data"])

	response := env.requestDirectPay(t, `{"cny_amount":100,"payment_method":"alipay_direct"}`)
	require.Equal(t, "success", response.Message)
	assert.InDelta(t, 180, response.Order.Money, 0.001)
	// A discount or a ratio changes the price, never what the amount buys
	stored := env.storedOrder(t, response.Order.TradeNo)
	require.NotNil(t, stored.ExactQuota)
	assert.Equal(t, 6993006, *stored.ExactQuota)
}

func TestDirectPayCnyAmountRejectsUnpayableRequests(t *testing.T) {
	env := setupDirectPayTest(t)
	operation_setting.GetGeneralSetting().QuotaDisplayType = operation_setting.QuotaDisplayTypeCNY

	// The minimum top-up is a CNY amount
	for _, body := range []string{`{"cny_amount":0.99}`, `{"cny_amount":0}`} {
		quote := env.requestDirectPayQuote(t, body)
		assert.Equal(t, "Top-up amount cannot be less than {{min}}", quote["message_key"], body)
	}
	operation_setting.GetPaymentSetting().DirectPayMinTopUp = 5
	quote := env.requestDirectPayQuote(t, `{"cny_amount":4.99}`)
	assert.Equal(t, "Top-up amount cannot be less than {{min}}", quote["message_key"])

	// The gateway's own charge limit applies to the CNY amount
	operation_setting.GetPaymentSetting().DirectPayMinTopUp = 1
	quote = env.requestDirectPayQuote(t, `{"cny_amount":100000.01}`)
	assert.Equal(t, "Payment amount cannot exceed {{max}}", quote["message_key"])

	// An amount is an unsigned number with at most two decimals
	for _, amount := range []string{`10.005`, `-10`, `"10"`, `1e2`, `99999999999999`} {
		quote := env.requestDirectPayQuote(t, `{"cny_amount":`+amount+`}`)
		assert.Equal(t, "Invalid parameters", quote["data"], amount)
		response := env.requestDirectPay(t, `{"cny_amount":`+amount+`,"payment_method":"alipay_direct"}`)
		assert.Equal(t, "Invalid parameters", response.MessageKey, amount)
	}
	var orders int64
	require.NoError(t, model.DB.Model(&model.TopUp{}).Count(&orders).Error)
	assert.Zero(t, orders, "a refused request leaves no order behind")

	// Without a configured price a CNY amount cannot be priced at either
	originalPrice := operation_setting.Price
	operation_setting.Price = 0
	quote = env.requestDirectPayQuote(t, `{"cny_amount":10}`)
	assert.Equal(t, "Payment information has not been configured by administrator", quote["message_key"])
	operation_setting.Price = originalPrice
}

func TestCnyAmountIsRefusedOutsideCnyDisplay(t *testing.T) {
	env := setupDirectPayTest(t)

	assert.Equal(t, "Invalid parameters", env.requestDirectPayQuote(t, `{"cny_amount":10}`)["data"])
	response := env.requestDirectPay(t, `{"cny_amount":10,"payment_method":"alipay_direct"}`)
	assert.Equal(t, "Invalid parameters", response.MessageKey)
}

func TestGetTopUpInfoReportsTheUnitOfTopUpAmounts(t *testing.T) {
	setupDirectPayTest(t)
	amountUnit := func(t *testing.T) string {
		t.Helper()
		recorder := httptest.NewRecorder()
		context, _ := gin.CreateTestContext(recorder)
		context.Request = httptest.NewRequest(http.MethodGet, "/api/user/topup/info", nil)
		GetTopUpInfo(context)
		info := map[string]any{}
		require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &info))
		return info["data"].(map[string]any)["amount_unit"].(string)
	}

	assert.Equal(t, "USD", amountUnit(t))
	operation_setting.GetGeneralSetting().QuotaDisplayType = operation_setting.QuotaDisplayTypeCNY
	assert.Equal(t, "CNY", amountUnit(t))
	operation_setting.GetGeneralSetting().QuotaDisplayType = operation_setting.QuotaDisplayTypeTokens
	assert.Equal(t, "TOKENS", amountUnit(t))
}

func TestDirectPayWechatOrderNotExistStaysPendingAndLateWebhookRecoversExpired(t *testing.T) {
	t.Run("WeChat ORDER_NOT_EXIST keeps unscanned order pending", func(t *testing.T) {
		env := setupDirectPayTest(t)
		order := env.requestDirectPay(t, `{"amount":10,"payment_method":"wxpay_direct"}`).Order
		// Default fake has wechatTradeState == "" which answers HTTP 404 ORDER_NOT_EXIST.
		resetDirectPayPollThrottle()
		status, remoteStatus := pollDirectPayTestOrder(t, env.user.Id, order.TradeNo)
		assert.Equal(t, common.TopUpStatusPending, status)
		assert.Equal(t, directPayRemotePending, remoteStatus)
		assert.Equal(t, common.TopUpStatusPending, env.storedOrder(t, order.TradeNo).Status)
		assert.Zero(t, env.userQuota(t))
	})

	t.Run("Late verified payment webhook credits a locally expired top-up", func(t *testing.T) {
		env := setupDirectPayTest(t)
		order := env.requestDirectPay(t, `{"amount":10,"payment_method":"wxpay_direct"}`).Order
		require.NoError(t, model.UpdatePendingTopUpStatus(order.TradeNo, model.PaymentProviderWechatPay, common.TopUpStatusExpired))
		assert.Equal(t, common.TopUpStatusExpired, env.storedOrder(t, order.TradeNo).Status)

		rec := postDirectPayNotification(t, WechatPayDirectNotify,
			env.fake.wechatNotification(env.fake.wechatPaidResult(order.TradeNo, "SUCCESS", 7150), "TRANSACTION.SUCCESS", time.Now(), env.fake.wechatSigner))
		assert.Equal(t, http.StatusOK, rec.Code)
		assert.Equal(t, common.TopUpStatusSuccess, env.storedOrder(t, order.TradeNo).Status)
		assert.Equal(t, 10*500000, env.userQuota(t))
	})

	t.Run("CNY mode legacy amount does not apply CNY-keyed preset discounts", func(t *testing.T) {
		env := setupDirectPayTest(t)
		operation_setting.GetGeneralSetting().QuotaDisplayType = operation_setting.QuotaDisplayTypeCNY
		originalDiscounts := operation_setting.GetPaymentSetting().AmountDiscount
		operation_setting.GetPaymentSetting().AmountDiscount = map[int]float64{10: 0.5}
		t.Cleanup(func() {
			operation_setting.GetPaymentSetting().AmountDiscount = originalDiscounts
		})

		assert.Equal(t, "5.00", env.requestDirectPayQuote(t, `{"cny_amount":10}`)["data"])
		// Legacy unit-priced amount=10 buys 10 USD (71.50 CNY) without 0.5 CNY discount amplification.
		assert.Equal(t, "71.50", env.requestDirectPayQuote(t, `{"amount":10}`)["data"])
	})
}
