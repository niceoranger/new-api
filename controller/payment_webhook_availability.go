package controller

import (
	"strings"

	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"
)

func isPaymentComplianceConfirmed() bool {
	return operation_setting.IsPaymentComplianceConfirmed()
}

func isStripeTopUpEnabled() bool {
	if !isPaymentComplianceConfirmed() {
		return false
	}
	return strings.TrimSpace(setting.StripeApiSecret) != "" &&
		strings.TrimSpace(setting.StripeWebhookSecret) != "" &&
		strings.TrimSpace(setting.StripePriceId) != ""
}

func isStripeWebhookConfigured() bool {
	return strings.TrimSpace(setting.StripeWebhookSecret) != ""
}

func isStripeWebhookEnabled() bool {
	// Webhooks must stay open for orders created before the channel was
	// switched off; only the signature secret is required to settle them.
	return isPaymentComplianceConfirmed() && isStripeWebhookConfigured()
}

func isCreemTopUpEnabled() bool {
	if !isPaymentComplianceConfirmed() {
		return false
	}
	products := strings.TrimSpace(setting.CreemProducts)
	// The webhook refuses every event without its signing secret, so an order
	// created before it exists could be paid but never credited.
	return strings.TrimSpace(setting.CreemApiKey) != "" &&
		isCreemWebhookConfigured() &&
		products != "" &&
		products != "[]"
}

func isCreemWebhookConfigured() bool {
	return strings.TrimSpace(setting.CreemWebhookSecret) != ""
}

func isCreemWebhookEnabled() bool {
	return isPaymentComplianceConfirmed() && isCreemWebhookConfigured()
}

func isWaffoTopUpEnabled() bool {
	if !isPaymentComplianceConfirmed() {
		return false
	}
	if !setting.WaffoEnabled {
		return false
	}

	return isWaffoWebhookConfigured()
}

func isWaffoWebhookConfigured() bool {
	if setting.WaffoSandbox {
		return strings.TrimSpace(setting.WaffoSandboxApiKey) != "" &&
			strings.TrimSpace(setting.WaffoSandboxPrivateKey) != "" &&
			strings.TrimSpace(setting.WaffoSandboxPublicCert) != ""
	}

	return strings.TrimSpace(setting.WaffoApiKey) != "" &&
		strings.TrimSpace(setting.WaffoPrivateKey) != "" &&
		strings.TrimSpace(setting.WaffoPublicCert) != ""
}

func isWaffoWebhookEnabled() bool {
	return isPaymentComplianceConfirmed() && isWaffoWebhookConfigured()
}

func isWaffoPancakeTopUpEnabled() bool {
	if !isPaymentComplianceConfirmed() {
		return false
	}
	// Presence-of-credentials = enabled. Webhook public keys ship inside
	// the SDK; mode (test/prod) is read from each event.
	return strings.TrimSpace(setting.WaffoPancakeMerchantID) != "" &&
		strings.TrimSpace(setting.WaffoPancakePrivateKey) != "" &&
		strings.TrimSpace(setting.WaffoPancakeProductID) != ""
}

func isWaffoPancakeWebhookConfigured() bool {
	return strings.TrimSpace(setting.WaffoPancakeMerchantID) != "" &&
		strings.TrimSpace(setting.WaffoPancakePrivateKey) != "" &&
		strings.TrimSpace(setting.WaffoPancakeProductID) != ""
}

func isWaffoPancakeWebhookEnabled() bool {
	return isPaymentComplianceConfirmed() && isWaffoPancakeWebhookConfigured()
}

func isEpayTopUpEnabled() bool {
	if !isPaymentComplianceConfirmed() {
		return false
	}
	return isEpayWebhookConfigured() && len(operation_setting.PayMethods) > 0
}

func isEpayWebhookConfigured() bool {
	if strings.TrimSpace(operation_setting.PayAddress) == "" || strings.TrimSpace(operation_setting.EpayId) == "" {
		return false
	}
	paymentSetting := operation_setting.SnapshotPaymentSetting()
	if paymentSetting.EpaySignType == operation_setting.EpaySignTypeRSA {
		return strings.TrimSpace(paymentSetting.EpayMerchantPrivateKey) != "" &&
			strings.TrimSpace(paymentSetting.EpayPlatformPublicKey) != ""
	}
	return strings.TrimSpace(operation_setting.EpayKey) != ""
}

func isEpayWebhookEnabled() bool {
	// PayMethods only controls which methods are offered for new orders; an
	// in-flight order must still be credited after the list is emptied.
	return isPaymentComplianceConfirmed() && isEpayWebhookConfigured()
}

// alipayDirectCertMode reports whether all three certificates of the Alipay
// public-certificate mode are present. Without them the public-key mode is used.
func alipayDirectCertMode(ps *operation_setting.PaymentSetting) bool {
	return strings.TrimSpace(ps.AlipayAppCert) != "" &&
		strings.TrimSpace(ps.AlipayPublicCert) != "" &&
		strings.TrimSpace(ps.AlipayRootCert) != ""
}

func isAlipayDirectConfigured() bool {
	ps := operation_setting.SnapshotPaymentSetting()
	if strings.TrimSpace(ps.AlipayAppID) == "" || strings.TrimSpace(ps.AlipayPrivateKey) == "" {
		return false
	}
	return strings.TrimSpace(ps.AlipayPublicKey) != "" || alipayDirectCertMode(&ps)
}

func isAlipayDirectTopUpEnabled() bool {
	if !isPaymentComplianceConfirmed() {
		return false
	}
	ps := operation_setting.SnapshotPaymentSetting()
	return ps.AlipayEnabled && isAlipayDirectConfigured()
}

// The official gateways stay open to callbacks and order queries as long as
// their credentials verify signatures: orders created before the channel was
// switched off must still be credited once the user has paid.
func isAlipayDirectWebhookEnabled() bool {
	return isPaymentComplianceConfirmed() && isAlipayDirectConfigured()
}

func isWechatPayDirectConfigured() bool {
	ps := operation_setting.SnapshotPaymentSetting()
	publicKey := strings.TrimSpace(ps.WechatPayPublicKey)
	return strings.TrimSpace(ps.WechatPayAppID) != "" &&
		strings.TrimSpace(ps.WechatPayMchID) != "" &&
		strings.TrimSpace(ps.WechatPaySerialNo) != "" &&
		strings.TrimSpace(ps.WechatPayPrivateKey) != "" &&
		strings.TrimSpace(ps.WechatPayAPIV3Key) != "" &&
		// Public-key mode identifies its key by ID; without one the platform
		// certificates are used instead.
		(publicKey == "" || strings.TrimSpace(ps.WechatPayPublicKeyID) != "")
}

func isWechatPayDirectTopUpEnabled() bool {
	if !isPaymentComplianceConfirmed() {
		return false
	}
	ps := operation_setting.SnapshotPaymentSetting()
	return ps.WechatPayEnabled && isWechatPayDirectConfigured()
}

func isWechatPayDirectWebhookEnabled() bool {
	return isPaymentComplianceConfirmed() && isWechatPayDirectConfigured()
}

func isDirectPayTopUpEnabled() bool {
	return isAlipayDirectTopUpEnabled() || isWechatPayDirectTopUpEnabled()
}
