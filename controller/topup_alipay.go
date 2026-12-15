package controller

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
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
	alipayDirectNotifyPath  = "/api/user/direct-pay/notify/alipay"
	alipayWapRedirectPath   = "/api/user/direct-pay/alipay-wap"
	directPayReturnPagePath = "/api/user/direct-pay/return"

	// Cache precreate permission refusals briefly per app so desktop checkouts
	// do not waste a failing round-trip on every order when 当面付 is unsigned.
	alipayPrecreateForbiddenTTL = 10 * time.Minute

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

var (
	alipayPrecreateForbiddenMu    sync.Mutex
	alipayPrecreateForbiddenKey   string
	alipayPrecreateForbiddenUntil time.Time
)

func alipayPrecreateCacheKey(ps *operation_setting.PaymentSetting) string {
	return strings.TrimSpace(ps.AlipayAppID) + "\x00" + strconv.FormatBool(ps.AlipaySandbox)
}

func isAlipayPrecreateRecentlyForbidden(ps *operation_setting.PaymentSetting) bool {
	key := alipayPrecreateCacheKey(ps)
	alipayPrecreateForbiddenMu.Lock()
	defer alipayPrecreateForbiddenMu.Unlock()
	return alipayPrecreateForbiddenKey == key && time.Now().Before(alipayPrecreateForbiddenUntil)
}

func markAlipayPrecreateForbidden(ps *operation_setting.PaymentSetting) {
	key := alipayPrecreateCacheKey(ps)
	alipayPrecreateForbiddenMu.Lock()
	alipayPrecreateForbiddenKey = key
	alipayPrecreateForbiddenUntil = time.Now().Add(alipayPrecreateForbiddenTTL)
	alipayPrecreateForbiddenMu.Unlock()
}

func resetAlipayPrecreateForbidden() {
	alipayPrecreateForbiddenMu.Lock()
	alipayPrecreateForbiddenKey = ""
	alipayPrecreateForbiddenUntil = time.Time{}
	alipayPrecreateForbiddenMu.Unlock()
}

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
// application without 当面付 has its desktop orders encoded as a compact signed
// short-link QR code that signs a fresh 手机网站支付 redirect on scan.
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
	if wapAvailable && isAlipayPrecreateRecentlyForbidden(&ps) {
		return alipayDesktopWapFallback(ctx, client, order)
	}

	rsp, err := client.TradePrecreate(ctx, newAlipayDirectOrderBody(order))
	if err != nil {
		bizErr, isBizErr := alipay.IsBizError(err)
		if isBizErr && wapAvailable && slices.Contains(alipayPrecreateForbiddenCodes, bizErr.SubCode) {
			markAlipayPrecreateForbidden(&ps)
			logger.LogWarn(ctx, common.LogText("Alipay precreate is not permitted, falling back to wap pay QR trade_no=%s error=%q", order.TradeNo, err.Error()))
			return alipayDesktopWapFallback(ctx, client, order)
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

func alipayDesktopWapFallback(ctx context.Context, client *alipay.Client, order directPayOrder) (directPayCheckout, error) {
	if shortURL := buildAlipayWapShortURL(order.TradeNo, order.ExpiresAt); shortURL != "" {
		return directPayCheckout{QRCode: shortURL}, nil
	}
	// Fallback when no public callback/site origin is configured (e.g. local tests).
	desktopOrder := order
	if returnPage := directPayMobileReturnURL(); returnPage != "" {
		desktopOrder.ReturnURL = returnPage
	}
	checkout, err := newAlipayDirectWapPay(ctx, client, desktopOrder)
	if err != nil {
		return directPayCheckout{}, err
	}
	return directPayCheckout{QRCode: checkout.PayURL}, nil
}

// newAlipayDirectWapPay signs a 手机网站支付 request. notify_url and return_url
// are set on a shallow client copy instead of biz_content so gopay emits them
// only as top-level public parameters and does not duplicate them inside JSON.
func newAlipayDirectWapPay(ctx context.Context, client *alipay.Client, order directPayOrder) (directPayCheckout, error) {
	wapClient := *client
	wapClient.NotifyUrl = strings.TrimSpace(order.NotifyURL)
	wapClient.ReturnUrl = strings.TrimSpace(order.ReturnURL)

	bm := make(gopay.BodyMap)
	bm.Set("out_trade_no", order.TradeNo).
		Set("total_amount", order.Money.StringFixed(2)).
		Set("subject", order.Subject).
		Set("time_expire", order.ExpiresAt.In(alipayDirectLocation).Format(alipayTimeLayout))
	if wapClient.ReturnUrl != "" {
		bm.Set("quit_url", wapClient.ReturnUrl)
	}
	payURL, err := wapClient.TradeWapPay(ctx, bm)
	if err != nil {
		return directPayCheckout{}, err
	}
	if !strings.HasPrefix(payURL, "https://") {
		return directPayCheckout{}, errors.New("missing pay url")
	}
	return directPayCheckout{PayURL: payURL}, nil
}

func alipayWapTokenMAC(tradeNo string, exp int64) []byte {
	mac := hmac.New(sha256.New, []byte("alipay-wap-short:v1:"+common.CryptoSecret))
	_, _ = fmt.Fprintf(mac, "%s|%d", tradeNo, exp)
	return mac.Sum(nil)[:16]
}

func signAlipayWapToken(tradeNo string, expiresAt time.Time) string {
	exp := expiresAt.Unix()
	sig := base64.RawURLEncoding.EncodeToString(alipayWapTokenMAC(tradeNo, exp))
	return fmt.Sprintf("%s.%d.%s", tradeNo, exp, sig)
}

func verifyAlipayWapToken(token string) (tradeNo string, exp int64, ok bool) {
	parts := strings.Split(strings.TrimSpace(token), ".")
	if len(parts) != 3 || parts[0] == "" {
		return "", 0, false
	}
	expVal, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil || expVal <= 0 {
		return "", 0, false
	}
	provided, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil || len(provided) != 16 {
		return "", 0, false
	}
	expected := alipayWapTokenMAC(parts[0], expVal)
	if !hmac.Equal(provided, expected) {
		return "", 0, false
	}
	return parts[0], expVal, true
}

func directPayPublicBaseURL() string {
	if base := directPayCallbackURL(""); base != "" {
		return base
	}
	if wallet := directPayWalletURL(); wallet != "" {
		if parsed, err := url.Parse(wallet); err == nil && parsed.Scheme != "" && parsed.Host != "" {
			return parsed.Scheme + "://" + parsed.Host
		}
	}
	return ""
}

func directPayMobileReturnURL() string {
	base := directPayPublicBaseURL()
	if base == "" {
		return ""
	}
	return base + directPayReturnPagePath
}

func buildAlipayWapShortURL(tradeNo string, expiresAt time.Time) string {
	base := directPayPublicBaseURL()
	if base == "" || strings.TrimSpace(tradeNo) == "" {
		return ""
	}
	return base + alipayWapRedirectPath + "/" + signAlipayWapToken(tradeNo, expiresAt)
}

func renderDirectPayStatusHTML(c *gin.Context, statusCode int, title, body string) {
	c.Header("Cache-Control", "no-store")
	c.Header("X-Content-Type-Options", "nosniff")
	site := html.EscapeString(strings.TrimSpace(common.SystemName))
	if site == "" {
		site = "Payment"
	}
	page := fmt.Sprintf(`<!DOCTYPE html><html lang="zh-CN"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>%s - %s</title><style>body{font-family:-apple-system,BlinkMacSystemFont,"Segoe UI",Roboto,sans-serif;background:#f8fafc;color:#0f172a;display:flex;align-items:center;justify-content:center;min-height:100vh;margin:0;padding:24px;box-sizing:border-box}.card{max-width:420px;width:100%%;background:#fff;border:1px solid #e2e8f0;border-radius:16px;padding:28px 24px;text-align:center;box-shadow:0 4px 20px rgba(15,23,42,.05)}h1{font-size:18px;margin:0 0 12px}p{font-size:14px;line-height:1.6;color:#475569;margin:0}</style></head><body><div class="card"><h1>%s</h1><p>%s</p></div></body></html>`,
		html.EscapeString(title), site, html.EscapeString(title), html.EscapeString(body))
	c.Data(statusCode, "text/html; charset=utf-8", []byte(page))
}

// AlipayWapRedirect handles a scanned desktop Alipay WAP QR short-link by
// signing a fresh alipay.trade.wap.pay URL with the current timestamp so the
// QR stays compact and never hits Alipay's short timestamp replay window.
func AlipayWapRedirect(c *gin.Context) {
	tradeNo, exp, ok := verifyAlipayWapToken(c.Param("token"))
	if !ok {
		renderDirectPayStatusHTML(c, http.StatusBadRequest, "支付链接无效", "该支付二维码链接无效或已被篡改，请返回原页面重新下单。")
		return
	}
	if time.Now().Unix() > exp {
		renderDirectPayStatusHTML(c, http.StatusGone, "订单已过期", "该支付订单已超过有效期，请返回原页面重新发起充值。")
		return
	}
	ps := operation_setting.SnapshotPaymentSetting()
	if !isAlipayDirectConfigured() || !ps.AlipayWapEnabled {
		renderDirectPayStatusHTML(c, http.StatusServiceUnavailable, "支付通道暂不可用", "当前支付宝手机网站支付未启用，请稍后重试或选择其他支付方式。")
		return
	}
	client := getAlipayDirectClient()
	if client == nil {
		renderDirectPayStatusHTML(c, http.StatusServiceUnavailable, "支付通道暂不可用", "支付宝客户端初始化失败，请稍后重试。")
		return
	}

	var (
		status    string
		money     decimal.Decimal
		subject   string
		expiresAt time.Time
	)
	if strings.HasPrefix(tradeNo, "SUBUSR") {
		order := model.GetSubscriptionOrderByTradeNo(tradeNo)
		if order == nil || order.PaymentProvider != model.PaymentProviderAlipay {
			renderDirectPayStatusHTML(c, http.StatusNotFound, "订单不存在", "未找到对应的订阅支付订单，请返回原页面核对。")
			return
		}
		status = order.Status
		money = decimal.NewFromFloat(order.Money).Round(2)
		planTitle := ""
		if plan, err := model.GetSubscriptionPlanById(order.PlanId); err == nil && plan != nil {
			planTitle = plan.Title
		}
		subject = subscriptionDirectPaySubject(planTitle)
		expiresAt = time.Unix(order.CreateTime, 0).Add(directPayOrderTimeout)
	} else {
		topUp := model.GetTopUpByTradeNo(tradeNo)
		if topUp == nil || topUp.PaymentProvider != model.PaymentProviderAlipay {
			renderDirectPayStatusHTML(c, http.StatusNotFound, "订单不存在", "未找到对应的充值订单，请返回原页面核对。")
			return
		}
		status = topUp.Status
		money = decimal.NewFromFloat(topUp.Money).Round(2)
		subject = directPaySubject(money.StringFixed(2) + "元")
		expiresAt = directPayOrderExpiry(topUp)
	}

	if status == common.TopUpStatusSuccess {
		renderDirectPayStatusHTML(c, http.StatusOK, "订单已完成支付", "该订单已成功入账，请返回电脑端页面查看余额或订阅状态。")
		return
	}
	if status != common.TopUpStatusPending || time.Now().After(expiresAt) {
		renderDirectPayStatusHTML(c, http.StatusGone, "订单已失效", "该订单已关闭或过期，请返回电脑端页面重新发起支付。")
		return
	}

	gw := alipayDirectGateway{}
	returnURL := directPayMobileReturnURL()
	if returnURL == "" {
		returnURL = directPayReturnURLWithTradeNo(gw.returnURL(), tradeNo)
	}
	checkout, err := newAlipayDirectWapPay(c.Request.Context(), client, directPayOrder{
		TradeNo:   tradeNo,
		Subject:   subject,
		Money:     money,
		ExpiresAt: expiresAt,
		NotifyURL: gw.notifyURL(),
		ReturnURL: returnURL,
		Mobile:    true,
	})
	if err != nil {
		logger.LogError(c.Request.Context(), common.LogText("Alipay WAP short-link sign failed trade_no=%s error=%q", tradeNo, err.Error()))
		renderDirectPayStatusHTML(c, http.StatusBadGateway, "拉起支付失败", "支付宝收银台生成失败，请返回电脑端重试。")
		return
	}
	c.Header("Cache-Control", "no-store")
	c.Redirect(http.StatusFound, checkout.PayURL)
}

// DirectPayReturnPage displays a login-free confirmation screen after a user
// finishes paying inside the mobile Alipay WebView from a desktop QR scan.
func DirectPayReturnPage(c *gin.Context) {
	renderDirectPayStatusHTML(c, http.StatusOK, "支付请求已提交", "如果您已完成支付，请关闭此页面并返回电脑端查看入账状态。")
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
	if bizErr, ok := alipay.IsBizError(err); ok {
		switch bizErr.SubCode {
		case alipayBizTradeClosed:
			return nil
		case alipayBizTradeNotExist:
			return errDirectPayOrderNotCreated
		}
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
