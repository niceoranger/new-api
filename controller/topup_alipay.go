package controller

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/operation_setting"

	"github.com/gin-gonic/gin"
	"github.com/go-pay/gopay"
	"github.com/go-pay/gopay/alipay"
	"github.com/shopspring/decimal"
)

const (
	alipayDirectNotifyPath = "/api/user/direct-pay/notify/alipay"

	// Trade states of alipay.trade.query and the asynchronous notification.
	alipayTradeSuccess  = "TRADE_SUCCESS"
	alipayTradeFinished = "TRADE_FINISHED"
	alipayTradeClosed   = "TRADE_CLOSED"

	// Business sub codes that mean the trade no longer accepts payment.
	alipayBizTradeNotExist = "ACQ.TRADE_NOT_EXIST"
	alipayBizTradeClosed   = "ACQ.TRADE_HAS_CLOSED"

	// Alipay formats absolute order times in Beijing time.
	alipayTimeLayout = "2006-01-02 15:04:05"
)

var alipayDirectLocation = time.FixedZone("CST", 8*60*60)

// alipayPrecreateForbiddenCodes lists the alipay.trade.precreate rejections
// that mean the application has no 当面付 to sell: the product was never
// signed, or Alipay has not granted it to the application. Every other
// failure is final.
var alipayPrecreateForbiddenCodes = []string{"ACQ.ACCESS_FORBIDDEN", "isv.insufficient-isv-permissions"}

type alipayDirectGateway struct{}

// getAlipayDirectClient returns the SDK client for the saved credentials.
func getAlipayDirectClient() *alipay.Client {
	if !isAlipayDirectConfigured() {
		return nil
	}
	ps := operation_setting.SnapshotPaymentSetting()
	key := strings.Join([]string{
		ps.AlipayAppID, ps.AlipayPrivateKey, ps.AlipayPublicKey,
		ps.AlipayAppCert, ps.AlipayPublicCert, ps.AlipayRootCert,
		strconv.FormatBool(ps.AlipaySandbox),
	}, "\x00")
	alipayDirectClientMu.Lock()
	defer alipayDirectClientMu.Unlock()
	if alipayDirectClient != nil && alipayDirectClientKey == key {
		return alipayDirectClient
	}
	client, err := newAlipayDirectClient(&ps)
	if err != nil {
		common.SysError(common.LogText("Alipay client initialization failed: %s", err.Error()))
		return nil
	}
	alipayDirectClient, alipayDirectClientKey = client, key
	return client
}

// newAlipayDirectClient builds a client for either key mode. Certificate mode
// makes the SDK verify every synchronous response itself; public-key mode
// relies on verifyAlipayDirectSyncSign. The SDK's parse errors quote the
// submitted key material, so they are replaced by fixed messages.
func newAlipayDirectClient(ps *operation_setting.PaymentSetting) (*alipay.Client, error) {
	client, err := alipay.NewClient(strings.TrimSpace(ps.AlipayAppID), operation_setting.AlipayKeyBody(ps.AlipayPrivateKey), !ps.AlipaySandbox)
	if err != nil {
		return nil, errors.New("application private key is invalid")
	}
	client.SetHttpClient(newDirectPayHTTPClient())
	// Alipay signs timestamps in Beijing time. Without this, a container running
	// in UTC signs requests eight hours off and Alipay rejects them.
	client.SetLocation(alipay.LocationShanghai)
	if !alipayDirectCertMode(ps) {
		return client, nil
	}
	if err := client.SetCertSnByContent([]byte(ps.AlipayAppCert), []byte(ps.AlipayRootCert), []byte(ps.AlipayPublicCert)); err != nil {
		return nil, errors.New("application or Alipay certificate is invalid")
	}
	client.AutoVerifySign([]byte(ps.AlipayPublicCert))
	return client, nil
}

// verifyAlipayDirectSyncSign verifies the signature of a synchronous response
// in public-key mode. Certificate mode is verified inside the SDK.
func verifyAlipayDirectSyncSign(signData, sign string) error {
	ps := operation_setting.SnapshotPaymentSetting()
	if alipayDirectCertMode(&ps) {
		return nil
	}
	ok, err := alipay.VerifySyncSign(operation_setting.AlipayKeyBody(ps.AlipayPublicKey), signData, sign)
	if err != nil || !ok {
		return errors.New("response signature verification failed")
	}
	return nil
}

// verifyAlipayDirectNotify checks a notification signature with the material of
// the configured key mode. In certificate mode Alipay's standard async
// notifications omit app_cert_sn (an outbound request field) and may omit
// alipay_cert_sn; when either serial is present it must match the configured
// certificate, and VerifySignWithCert cryptographically binds the signature to
// the configured Alipay public key certificate.
func verifyAlipayDirectNotify(notify gopay.BodyMap) bool {
	ps := operation_setting.SnapshotPaymentSetting()
	var (
		ok  bool
		err error
	)
	if alipayDirectCertMode(&ps) {
		client := getAlipayDirectClient()
		if client == nil {
			return false
		}
		if appSN := strings.TrimSpace(notify.GetString("app_cert_sn")); appSN != "" && appSN != client.AppCertSN {
			return false
		}
		if alipaySN := strings.TrimSpace(notify.GetString("alipay_cert_sn")); alipaySN != "" && alipaySN != client.AliPayPublicCertSN {
			return false
		}
		ok, err = alipay.VerifySignWithCert([]byte(ps.AlipayPublicCert), notify)
	} else {
		ok, err = alipay.VerifySign(operation_setting.AlipayKeyBody(ps.AlipayPublicKey), notify)
	}
	return err == nil && ok
}

func (alipayDirectGateway) provider() string {
	return model.PaymentProviderAlipay
}

func (alipayDirectGateway) configured() bool {
	return isAlipayDirectConfigured()
}

func (alipayDirectGateway) notifyURL() string {
	return directPayEndpointURL(operation_setting.SnapshotPaymentSetting().AlipayNotifyURL, directPayCallbackURL(alipayDirectNotifyPath))
}

func (alipayDirectGateway) returnURL() string {
	return directPayEndpointURL(operation_setting.SnapshotPaymentSetting().AlipayReturnURL, directPayWalletURL())
}

// newAlipayDirectOrderBody carries the fields every Alipay order needs,
// whichever product creates it.
func newAlipayDirectOrderBody(order directPayOrder) gopay.BodyMap {
	bm := make(gopay.BodyMap)
	bm.Set("out_trade_no", order.TradeNo).
		Set("total_amount", order.Money.StringFixed(2)).
		Set("subject", order.Subject).
		Set("time_expire", order.ExpiresAt.In(alipayDirectLocation).Format(alipayTimeLayout))
	if order.NotifyURL != "" {
		bm.Set("notify_url", order.NotifyURL)
	}
	return bm
}

// createOrder leads the user to Alipay: a desktop order becomes a 当面付 QR
// code, a mobile order a 手机网站支付 page when that product is enabled. An
// application without 当面付 has its desktop orders shown as a QR code of the
// 手机网站支付 page instead, which the Alipay app opens once it is scanned.
func (alipayDirectGateway) createOrder(ctx context.Context, order directPayOrder) (directPayCheckout, error) {
	client := getAlipayDirectClient()
	if client == nil {
		return directPayCheckout{}, errDirectPayGatewayUnavailable
	}
	ps := operation_setting.SnapshotPaymentSetting()
	wapAvailable := ps.AlipayWapEnabled && order.ReturnURL != ""
	if order.Mobile && wapAvailable {
		return newAlipayDirectWapPay(ctx, client, order)
	}

	rsp, err := client.TradePrecreate(ctx, newAlipayDirectOrderBody(order))
	if err != nil {
		bizErr, isBizErr := alipay.IsBizError(err)
		if isBizErr && wapAvailable && slices.Contains(alipayPrecreateForbiddenCodes, bizErr.SubCode) {
			logger.LogWarn(ctx, common.LogText("Alipay precreate is not permitted, falling back to wap pay QR trade_no=%s error=%q", order.TradeNo, err.Error()))
			checkout, wapErr := newAlipayDirectWapPay(ctx, client, order)
			if wapErr != nil {
				return directPayCheckout{}, wapErr
			}
			return directPayCheckout{QRCode: checkout.PayURL}, nil
		}
		return directPayCheckout{}, err
	}
	if err := verifyAlipayDirectSyncSign(rsp.SignData, rsp.Sign); err != nil {
		return directPayCheckout{}, err
	}
	if rsp.Response == nil || strings.TrimSpace(rsp.Response.QrCode) == "" {
		return directPayCheckout{}, errors.New("missing qr_code")
	}
	return directPayCheckout{QRCode: rsp.Response.QrCode}, nil
}

// newAlipayDirectWapPay signs a 手机网站支付 request. The page is a signed
// URL, so nothing reaches Alipay until the user opens it.
func newAlipayDirectWapPay(ctx context.Context, client *alipay.Client, order directPayOrder) (directPayCheckout, error) {
	bm := newAlipayDirectOrderBody(order)
	// return_url lands the user back on the wallet after paying, quit_url
	// does the same when they leave the cashier without paying.
	bm.Set("return_url", order.ReturnURL).Set("quit_url", order.ReturnURL)
	payURL, err := client.TradeWapPay(ctx, bm)
	if err != nil {
		return directPayCheckout{}, err
	}
	if !strings.HasPrefix(payURL, "https://") {
		return directPayCheckout{}, errors.New("missing pay url")
	}
	return directPayCheckout{PayURL: payURL}, nil
}

func (alipayDirectGateway) queryOrder(ctx context.Context, tradeNo string) (directPayRemoteOrder, error) {
	client := getAlipayDirectClient()
	if client == nil {
		return directPayRemoteOrder{}, errDirectPayGatewayUnavailable
	}
	bm := make(gopay.BodyMap)
	bm.Set("out_trade_no", tradeNo)
	rsp, err := client.TradeQuery(ctx, bm)
	if err != nil {
		if bizErr, ok := alipay.IsBizError(err); ok {
			switch bizErr.SubCode {
			case alipayBizTradeNotExist:
				// Before the buyer scans the QR code or opens the cashier, Alipay
				// has not created the trade yet and answers ACQ.TRADE_NOT_EXIST.
				// The order is still payable, so it must stay pending until the
				// local expiry closes it.
				return directPayRemoteOrder{Status: directPayRemotePending}, nil
			case alipayBizTradeClosed:
				return directPayRemoteOrder{Status: directPayRemoteClosed}, nil
			}
		}
		return directPayRemoteOrder{}, err
	}
	if err := verifyAlipayDirectSyncSign(rsp.SignData, rsp.Sign); err != nil {
		return directPayRemoteOrder{}, err
	}
	if rsp.Response == nil {
		return directPayRemoteOrder{}, errors.New("empty response")
	}
	remote := directPayRemoteOrder{Status: directPayRemotePending}
	switch rsp.Response.TradeStatus {
	case alipayTradeSuccess, alipayTradeFinished:
		paidMoney, err := decimal.NewFromString(rsp.Response.TotalAmount)
		if err != nil {
			return directPayRemoteOrder{}, errors.New("invalid total_amount")
		}
		remote.Status = directPayRemotePaid
		remote.PaidMoney = paidMoney
		remote.TransactionID = rsp.Response.TradeNo
		remote.PaidAt = rsp.Response.SendPayDate
	case alipayTradeClosed:
		remote.Status = directPayRemoteClosed
	}
	return remote, nil
}

func (alipayDirectGateway) closeOrder(ctx context.Context, tradeNo string) error {
	client := getAlipayDirectClient()
	if client == nil {
		return errDirectPayGatewayUnavailable
	}
	bm := make(gopay.BodyMap)
	bm.Set("out_trade_no", tradeNo)
	_, err := client.TradeClose(ctx, bm)
	if err == nil {
		return nil
	}
	if bizErr, ok := alipay.IsBizError(err); ok && (bizErr.SubCode == alipayBizTradeClosed || bizErr.SubCode == alipayBizTradeNotExist) {
		return nil
	}
	return err
}

// AlipayDirectNotify settles orders from Alipay's asynchronous notification.
// Alipay only stops retrying once the plain-text "success" is returned.
func AlipayDirectNotify(c *gin.Context) {
	if !handleAlipayDirectNotify(c) {
		c.String(http.StatusOK, "fail")
		return
	}
	c.String(http.StatusOK, "success")
}

// handleAlipayDirectNotify verifies an Alipay notification and settles the order
// it belongs to. It reports false when Alipay must retry the notification.
func handleAlipayDirectNotify(c *gin.Context) bool {
	if !isAlipayDirectWebhookEnabled() {
		logger.LogWarn(c.Request.Context(), common.LogText("Alipay webhook rejected reason=gateway_unavailable client_ip=%s", c.ClientIP()))
		return false
	}
	// Only the POST form is read: merging the query string in would let extra
	// unsigned parameters ride along on a signed notification.
	if err := c.Request.ParseForm(); err != nil || len(c.Request.PostForm) == 0 {
		logger.LogWarn(c.Request.Context(), common.LogText("Alipay webhook rejected reason=invalid_form client_ip=%s", c.ClientIP()))
		return false
	}
	notify, err := alipay.ParseNotifyByURLValues(c.Request.PostForm)
	if err != nil {
		logger.LogWarn(c.Request.Context(), common.LogText("Alipay webhook rejected reason=invalid_form client_ip=%s", c.ClientIP()))
		return false
	}
	// RSA2 is the only accepted signature type, so a weaker hash cannot pass.
	if notify.GetString("sign_type") != alipay.RSA2 || !verifyAlipayDirectNotify(notify) {
		logger.LogWarn(c.Request.Context(), common.LogText("Alipay webhook signature verification failed client_ip=%s", c.ClientIP()))
		return false
	}
	if notify.GetString("app_id") != strings.TrimSpace(operation_setting.SnapshotPaymentSetting().AlipayAppID) {
		logger.LogWarn(c.Request.Context(), common.LogText("Alipay webhook app_id mismatch client_ip=%s", c.ClientIP()))
		return false
	}

	tradeNo := notify.GetString("out_trade_no")
	switch notify.GetString("trade_status") {
	case alipayTradeSuccess, alipayTradeFinished:
	case alipayTradeClosed:
		// The trade timed out or was closed. A closed trade can also mean the
		// buyer was refunded after a successful payment, so apply the reported
		// refund first.
		if hasAlipayNotifyRefund(notify) && !applyAlipayRefundNotify(c.Request.Context(), tradeNo, notify) {
			return false
		}
		if strings.HasPrefix(tradeNo, "SUBUSR") {
			if err := expireDirectPaySubscriptionOrder(tradeNo, model.PaymentProviderAlipay); err != nil && !errors.Is(err, model.ErrSubscriptionOrderNotFound) && !errors.Is(err, model.ErrPaymentMethodMismatch) {
				logger.LogWarn(c.Request.Context(), common.LogText("Alipay webhook subscription expire update skipped trade_no=%s client_ip=%s error=%q", tradeNo, c.ClientIP(), err.Error()))
			}
		} else if err := expireDirectPayOrder(tradeNo, model.PaymentProviderAlipay); err != nil && !errors.Is(err, model.ErrTopUpNotFound) && !errors.Is(err, model.ErrTopUpStatusInvalid) && !errors.Is(err, model.ErrPaymentMethodMismatch) {
			logger.LogWarn(c.Request.Context(), common.LogText("Alipay webhook expire update skipped trade_no=%s client_ip=%s error=%q", tradeNo, c.ClientIP(), err.Error()))
		}
		return true
	default:
		// WAIT_BUYER_PAY and anything unknown: nothing to settle yet.
		return true
	}

	paidMoney, err := decimal.NewFromString(notify.GetString("total_amount"))
	if err != nil || !paidMoney.IsPositive() {
		logger.LogWarn(c.Request.Context(), common.LogText("Alipay webhook rejected reason=invalid_amount trade_no=%s client_ip=%s", tradeNo, c.ClientIP()))
		return false
	}
	if !creditDirectPayOrder(c, model.PaymentProviderAlipay, tradeNo, paidMoney, notify.GetString("trade_no")) {
		return false
	}
	if hasAlipayNotifyRefund(notify) && !applyAlipayRefundNotify(c.Request.Context(), tradeNo, notify) {
		return false
	}
	return true
}

// hasAlipayNotifyRefund reports whether the notification carries a refund.
func hasAlipayNotifyRefund(notify gopay.BodyMap) bool {
	refundFee, err := decimal.NewFromString(notify.GetString("refund_fee"))
	return err == nil && refundFee.IsPositive()
}

// applyAlipayRefundNotify applies the cumulative refund reported by Alipay.
// The transaction computes the increment since the refunds already recorded,
// so concurrent notifications with different totals cannot overlap.
func applyAlipayRefundNotify(ctx context.Context, tradeNo string, notify gopay.BodyMap) bool {
	reported, err := decimal.NewFromString(notify.GetString("refund_fee"))
	if err != nil || !reported.IsPositive() {
		return true
	}
	refundNo := strings.TrimSpace(notify.GetString("out_biz_no"))
	if refundNo == "" {
		refundNo = "alipay:" + tradeNo + ":" + reported.StringFixed(2)
	}
	if strings.HasPrefix(tradeNo, "SUBUSR") {
		return applyGatewaySubscriptionRefundNotification(ctx, model.PaymentProviderAlipay, tradeNo, refundNo, reported, true, "Alipay refund")
	}
	return applyGatewayRefundNotification(ctx, model.PaymentProviderAlipay, tradeNo, refundNo, reported, true, "Alipay refund")
}
