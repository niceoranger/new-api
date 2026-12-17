package operation_setting

import (
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"maps"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/Calcium-Ion/go-epay/epay"
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/go-pay/gopay/alipay"
	"github.com/go-pay/gopay/wechat/v3"
)

type PaymentSetting struct {
	AmountOptions  []int           `json:"amount_options"`
	AmountDiscount map[int]float64 `json:"amount_discount"` // 充值金额对应的折扣，例如 100 元 0.9 表示 100 元充值享受 9 折优惠

	ComplianceConfirmed    bool   `json:"compliance_confirmed"`
	ComplianceTermsVersion string `json:"compliance_terms_version"`
	ComplianceConfirmedAt  int64  `json:"compliance_confirmed_at"`
	ComplianceConfirmedBy  int    `json:"compliance_confirmed_by"`
	ComplianceConfirmedIP  string `json:"compliance_confirmed_ip"`

	// 易支付签名方式：MD5 使用 EpayKey；RSA 使用商户私钥签名请求、平台公钥验证回调。
	EpaySignType           string `json:"epay_sign_type"`
	EpayMerchantPrivateKey string `json:"epay_merchant_private_key"`
	EpayPlatformPublicKey  string `json:"epay_platform_public_key"`

	// 直连通道公共配置：支付宝开放平台与微信支付 APIv3 官方接口共用最低充值额。
	DirectPayMinTopUp int `json:"direct_pay_min_topup"`

	// 支付宝开放平台直连。公钥模式填 AlipayPublicKey；证书模式填 AlipayAppCert、
	// AlipayPublicCert、AlipayRootCert 三个证书，两者至少配一组。
	AlipayEnabled    bool   `json:"alipay_enabled"`
	AlipayAppID      string `json:"alipay_app_id"`
	AlipayPrivateKey string `json:"alipay_private_key"`
	AlipayPublicKey  string `json:"alipay_public_key"`
	AlipayAppCert    string `json:"alipay_app_cert"`
	AlipayPublicCert string `json:"alipay_public_cert"`
	AlipayRootCert   string `json:"alipay_root_cert"`
	AlipaySandbox    bool   `json:"alipay_sandbox"`
	AlipayWapEnabled bool   `json:"alipay_wap_enabled"`
	AlipayNotifyURL  string `json:"alipay_notify_url"`
	AlipayReturnURL  string `json:"alipay_return_url"`

	// 微信支付 APIv3 直连。WechatPayPublicKey + WechatPayPublicKeyID 为微信支付公钥模式；
	// 留空则下载并缓存微信平台证书（平台证书模式）。
	WechatPayEnabled     bool   `json:"wechat_pay_enabled"`
	WechatPayAppID       string `json:"wechat_pay_app_id"`
	WechatPayMchID       string `json:"wechat_pay_mch_id"`
	WechatPaySerialNo    string `json:"wechat_pay_serial_no"`
	WechatPayPrivateKey  string `json:"wechat_pay_private_key"`
	WechatPayAPIV3Key    string `json:"wechat_pay_api_v3_key"`
	WechatPayPublicKey   string `json:"wechat_pay_public_key"`
	WechatPayPublicKeyID string `json:"wechat_pay_public_key_id"`
	WechatPayH5Enabled   bool   `json:"wechat_pay_h5_enabled"`
	WechatPayNotifyURL   string `json:"wechat_pay_notify_url"`
}

const CurrentComplianceTermsVersion = "v1"

const (
	EpaySignTypeMD5 = "MD5"
	EpaySignTypeRSA = "RSA"

	EpaySignTypeOptionKey           = "payment_setting.epay_sign_type"
	EpayMerchantPrivateKeyOptionKey = "payment_setting.epay_merchant_private_key"
	EpayPlatformPublicKeyOptionKey  = "payment_setting.epay_platform_public_key"

	DirectPayMinTopUpOptionKey = "payment_setting.direct_pay_min_topup"

	AlipayPrivateKeyOptionKey = "payment_setting.alipay_private_key"
	AlipayPublicKeyOptionKey  = "payment_setting.alipay_public_key"
	AlipayAppCertOptionKey    = "payment_setting.alipay_app_cert"
	AlipayPublicCertOptionKey = "payment_setting.alipay_public_cert"
	AlipayRootCertOptionKey   = "payment_setting.alipay_root_cert"
	AlipayNotifyURLOptionKey  = "payment_setting.alipay_notify_url"
	AlipayReturnURLOptionKey  = "payment_setting.alipay_return_url"

	WechatPayPrivateKeyOptionKey  = "payment_setting.wechat_pay_private_key"
	WechatPayPublicKeyOptionKey   = "payment_setting.wechat_pay_public_key"
	WechatPayPublicKeyIDOptionKey = "payment_setting.wechat_pay_public_key_id"
	WechatPayAPIV3KeyOptionKey    = "payment_setting.wechat_pay_api_v3_key"
	WechatPayNotifyURLOptionKey   = "payment_setting.wechat_pay_notify_url"
)

// 微信支付公钥 ID 的固定前缀；平台证书序列号没有该前缀。
const WechatPayPublicKeyIDPrefix = "PUB_KEY_ID_"

// 默认配置
var paymentSetting = PaymentSetting{
	AmountOptions:  []int{10, 20, 50, 100, 200, 500},
	AmountDiscount: map[int]float64{},
	// 没有保存过签名方式的站点按 MD5 运行，升级后行为不变。
	EpaySignType:       EpaySignTypeMD5,
	DirectPayMinTopUp:  1,
	AlipayWapEnabled:   false,
	WechatPayH5Enabled: false,
}

func init() {
	// 注册到全局配置管理器
	config.GlobalConfig.Register("payment_setting", &paymentSetting)
}

func GetPaymentSetting() *PaymentSetting {
	return &paymentSetting
}

// SnapshotPaymentSetting returns a copy of the payment settings. Configuration
// updates replace the live struct fields under common.OptionMapRWMutex, so
// request handlers read a stable copy instead of racing with a save.
func SnapshotPaymentSetting() PaymentSetting {
	common.OptionMapRWMutex.RLock()
	defer common.OptionMapRWMutex.RUnlock()
	settings := paymentSetting
	settings.AmountOptions = slices.Clone(paymentSetting.AmountOptions)
	settings.AmountDiscount = maps.Clone(paymentSetting.AmountDiscount)
	return settings
}

func IsPaymentComplianceConfirmed() bool {
	common.OptionMapRWMutex.RLock()
	defer common.OptionMapRWMutex.RUnlock()
	return paymentSetting.ComplianceConfirmed &&
		paymentSetting.ComplianceTermsVersion == CurrentComplianceTermsVersion
}

// ValidateEpaySignOption checks a change to the Epay signing settings against
// the saved ones. While RSA is active, both keys must parse; under MD5 only a
// newly entered key is checked.
func ValidateEpaySignOption(key, value string) error {
	if key != EpaySignTypeOptionKey && key != EpayMerchantPrivateKeyOptionKey && key != EpayPlatformPublicKeyOptionKey {
		return nil
	}
	// Saved values are written under OptionMapRWMutex by the option update path.
	common.OptionMapRWMutex.RLock()
	signType := paymentSetting.EpaySignType
	privateKey := paymentSetting.EpayMerchantPrivateKey
	publicKey := paymentSetting.EpayPlatformPublicKey
	common.OptionMapRWMutex.RUnlock()
	switch key {
	case EpaySignTypeOptionKey:
		if value != EpaySignTypeMD5 && value != EpaySignTypeRSA {
			return common.NewMessage("Epay signature type must be MD5 or RSA")
		}
		signType = value
	case EpayMerchantPrivateKeyOptionKey:
		privateKey = value
	case EpayPlatformPublicKeyOptionKey:
		publicKey = value
	}
	rsaActive := signType == EpaySignTypeRSA
	if rsaActive || (key == EpayMerchantPrivateKeyOptionKey && strings.TrimSpace(value) != "") {
		if _, err := epay.ParseRSAPrivateKey(privateKey); err != nil {
			return common.NewMessage("The Epay merchant private key is missing or invalid")
		}
	}
	if rsaActive || (key == EpayPlatformPublicKeyOptionKey && strings.TrimSpace(value) != "") {
		if _, err := epay.ParseRSAPublicKey(publicKey); err != nil {
			return common.NewMessage("The Epay platform public key is missing or invalid")
		}
	}
	return nil
}

// AlipayKeyBody accepts either the bare base64 body that the Alipay key tool
// exports or a PEM block, and returns the bare body. The payment SDK wraps the
// body itself, so PEM input must be unwrapped first.
func AlipayKeyBody(key string) string {
	var body strings.Builder
	for line := range strings.SplitSeq(key, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "-----") {
			continue
		}
		body.WriteString(line)
	}
	return body.String()
}

func validateDirectPayHTTPURL(raw string) error {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}
	parsed, err := url.Parse(trimmed)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return common.NewMessage("URL must be a valid http(s) address")
	}
	return nil
}

// parseDirectPayRSAPublicKey checks PEM public key material the way the
// payment SDK decodes it: a PKIX block holding an RSA key.
func parseDirectPayRSAPublicKey(pemContent string) error {
	block, _ := pem.Decode([]byte(pemContent))
	if block == nil {
		return errors.New("missing PEM block")
	}
	key, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return err
	}
	if _, ok := key.(*rsa.PublicKey); !ok {
		return errors.New("not an RSA key")
	}
	return nil
}

// ValidateDirectPayOption checks a change to the Alipay / WeChat Pay direct
// connection settings, so a malformed key, certificate or URL is rejected when
// it is saved rather than when the first payment fails. The SDK's own errors
// can quote the submitted key material, so they are never returned or logged.
func ValidateDirectPayOption(key, value string) error {
	value = strings.TrimSpace(value)
	switch key {
	case DirectPayMinTopUpOptionKey:
		minTopUp, err := strconv.Atoi(value)
		if err != nil || minTopUp <= 0 {
			return common.NewMessage("Minimum top-up amount must be greater than 0")
		}
	case AlipayPrivateKeyOptionKey:
		if value == "" {
			return nil
		}
		if _, err := alipay.NewClient("key-check", AlipayKeyBody(value), true); err != nil {
			return common.NewMessage("The Alipay application private key is invalid")
		}
	case AlipayPublicKeyOptionKey:
		if value == "" {
			return nil
		}
		if err := parseDirectPayRSAPublicKey("-----BEGIN PUBLIC KEY-----\n" + AlipayKeyBody(value) + "\n-----END PUBLIC KEY-----\n"); err != nil {
			return common.NewMessage("The Alipay public key is invalid")
		}
	case AlipayAppCertOptionKey, AlipayPublicCertOptionKey:
		if value == "" {
			return nil
		}
		if _, err := alipay.GetCertSN([]byte(value)); err != nil {
			return common.NewMessage("The Alipay certificate is invalid")
		}
	case AlipayRootCertOptionKey:
		if value == "" {
			return nil
		}
		if _, err := alipay.GetRootCertSN([]byte(value)); err != nil {
			return common.NewMessage("The Alipay root certificate is invalid")
		}
	case AlipayNotifyURLOptionKey:
		if value != "" && !strings.HasPrefix(strings.ToLower(value), "https://") {
			return common.NewMessage("The Alipay notify URL must use https://")
		}
		return validateDirectPayHTTPURL(value)
	case AlipayReturnURLOptionKey:
		return validateDirectPayHTTPURL(value)
	case WechatPayNotifyURLOptionKey:
		// WeChat Pay APIv3 only delivers notifications over HTTPS.
		if value != "" && !strings.HasPrefix(strings.ToLower(value), "https://") {
			return common.NewMessage("The WeChat Pay notify URL must use https://")
		}
		return validateDirectPayHTTPURL(value)
	case WechatPayPrivateKeyOptionKey:
		if value == "" {
			return nil
		}
		if _, err := wechat.NewClientV3("key-check", "key-check", strings.Repeat("0", 32), value); err != nil {
			return common.NewMessage("The WeChat Pay merchant private key is invalid")
		}
	case WechatPayAPIV3KeyOptionKey:
		if len(value) != 0 && len(value) != 32 {
			return common.NewMessage("The WeChat Pay APIv3 key must be 32 characters")
		}
	case WechatPayPublicKeyOptionKey:
		if value == "" {
			return nil
		}
		if err := parseDirectPayRSAPublicKey(value); err != nil {
			return common.NewMessage("The WeChat Pay public key is invalid")
		}
	case WechatPayPublicKeyIDOptionKey:
		if value != "" && !strings.HasPrefix(value, WechatPayPublicKeyIDPrefix) {
			return common.NewMessage("The WeChat Pay public key ID must start with {{prefix}}", map[string]any{"prefix": WechatPayPublicKeyIDPrefix})
		}
	}
	return nil
}
