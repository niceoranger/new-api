package controller

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/operation_setting"

	"github.com/gin-gonic/gin"
	"github.com/go-pay/gopay"
	"github.com/go-pay/gopay/wechat/v3"
	"github.com/shopspring/decimal"
)

const (
	wechatDirectNotifyPath = "/api/user/direct-pay/notify/wechat"
	wechatPayDirectAPIBase = "https://api.mch.weixin.qq.com"

	// The only notification events this handler acts on. WeChat reports a
	// payment with TRANSACTION.SUCCESS and a completed refund with REFUND.SUCCESS.
	wechatDirectNotifyEvent       = "TRANSACTION.SUCCESS"
	wechatDirectRefundNotifyEvent = "REFUND.SUCCESS"
	wechatDirectRefundSucceeded   = "SUCCESS"

	// WeChat Pay rejects a callback whose timestamp is more than five minutes
	// away, which also blocks replayed notifications.
	wechatDirectNotifyMaxSkew = 5 * time.Minute

	// Gateway error codes that mean the order no longer accepts payment.
	wechatBizOrderClosed   = "ORDER_CLOSED"
	wechatBizOrderNotExist = "ORDER_NOT_EXIST"
)

// WeChat Pay prices orders in cents.
var wechatPayCentsPerYuan = decimal.NewFromInt(100)

var wechatPayNotifySuccess = wechat.V3NotifyRsp{Code: "SUCCESS", Message: "成功"}

type wechatDirectGateway struct{}

// getWechatPayDirectClient returns the SDK client for the saved credentials.
// Platform-certificate mode downloads certificates over HTTPS, so client
// construction happens outside the mutex to avoid blocking concurrent requests.
func getWechatPayDirectClient() *wechat.ClientV3 {
	if !isWechatPayDirectConfigured() {
		return nil
	}
	ps := operation_setting.SnapshotPaymentSetting()
	key := strings.Join([]string{
		ps.WechatPayMchID, ps.WechatPaySerialNo, ps.WechatPayAPIV3Key, ps.WechatPayPrivateKey,
		ps.WechatPayPublicKey, ps.WechatPayPublicKeyID,
	}, "\x00")
	wechatPayDirectClientMu.Lock()
	if wechatPayDirectClient != nil && wechatPayDirectClientKey == key {
		client := wechatPayDirectClient
		wechatPayDirectClientMu.Unlock()
		return client
	}
	wechatPayDirectClientMu.Unlock()

	client, err := newWechatPayDirectClient(&ps)
	if err != nil {
		common.SysError(common.LogText("WeChat Pay client initialization failed: %s", err.Error()))
		return nil
	}
	wechatPayDirectClientMu.Lock()
	defer wechatPayDirectClientMu.Unlock()
	if wechatPayDirectClient != nil && wechatPayDirectClientKey == key {
		return wechatPayDirectClient
	}
	wechatPayDirectClient, wechatPayDirectClientKey = client, key
	return client
}

// newWechatPayDirectClient builds a client for either verification mode: the
// WeChat Pay public key, or the platform certificates that are downloaded and
// kept refreshed. The SDK's parse errors quote the submitted key material, so
// they are replaced by fixed messages.
func newWechatPayDirectClient(ps *operation_setting.PaymentSetting) (*wechat.ClientV3, error) {
	client, err := wechat.NewClientV3(
		strings.TrimSpace(ps.WechatPayMchID),
		strings.TrimSpace(ps.WechatPaySerialNo),
		strings.TrimSpace(ps.WechatPayAPIV3Key),
		strings.TrimSpace(ps.WechatPayPrivateKey),
	)
	if err != nil {
		return nil, errors.New("merchant private key is invalid")
	}
	client.SetHttpClient(newDirectPayHTTPClient())
	if publicKey := strings.TrimSpace(ps.WechatPayPublicKey); publicKey != "" {
		if err := client.AutoVerifySignByPublicKey([]byte(publicKey), strings.TrimSpace(ps.WechatPayPublicKeyID)); err != nil {
			return nil, errors.New("WeChat Pay public key is invalid")
		}
		return client, nil
	}
	if err := client.AutoVerifySign(); err != nil {
		return nil, errors.New("failed to download WeChat Pay platform certificates")
	}
	return client, nil
}

// verifyWechatPayDirectNotify checks the Wechatpay-* signature headers of a
// notification. The key is selected by the Wechatpay-Serial header, so a
// notification signed with any other certificate or key is rejected.
func verifyWechatPayDirectNotify(c *gin.Context, notifyReq *wechat.V3NotifyReq) bool {
	signInfo := notifyReq.SignInfo
	if signInfo == nil {
		return false
	}
	timestamp, err := strconv.ParseInt(signInfo.HeaderTimestamp, 10, 64)
	if err != nil {
		return false
	}
	skew := time.Since(time.Unix(timestamp, 0))
	if skew < 0 {
		skew = -skew
	}
	if skew > wechatDirectNotifyMaxSkew {
		logger.LogWarn(c.Request.Context(), common.LogText("WeChat Pay webhook rejected reason=stale_timestamp client_ip=%s", c.ClientIP()))
		return false
	}
	client := getWechatPayDirectClient()
	if client == nil {
		return false
	}
	return notifyReq.VerifySignByPKMap(client.WxPublicKeyMap()) == nil
}

func (wechatDirectGateway) provider() string {
	return model.PaymentProviderWechatPay
}

func (wechatDirectGateway) configured() bool {
	return isWechatPayDirectConfigured()
}

func (wechatDirectGateway) notifyURL() string {
	return directPayEndpointURL(operation_setting.SnapshotPaymentSetting().WechatPayNotifyURL, directPayCallbackURL(wechatDirectNotifyPath))
}

func (wechatDirectGateway) returnURL() string {
	return directPayWalletURL()
}

// wechatPayError describes a rejected request with the gateway's own code.
func wechatPayError(status int, code, message string) error {
	return fmt.Errorf("wechat pay status=%d code=%q message=%q", status, code, message)
}

// newWechatPayOrderBody carries the fields every WeChat Pay order needs,
// whichever product creates it.
func newWechatPayOrderBody(ps *operation_setting.PaymentSetting, order directPayOrder) gopay.BodyMap {
	bm := make(gopay.BodyMap)
	bm.Set("appid", strings.TrimSpace(ps.WechatPayAppID)).
		Set("description", order.Subject).
		Set("out_trade_no", order.TradeNo).
		// WeChat expects an RFC3339 time with the Beijing offset, independent of
		// the process timezone of the host.
		Set("time_expire", order.ExpiresAt.In(alipayDirectLocation).Format(time.RFC3339)).
		Set("notify_url", order.NotifyURL)
	bm.SetBodyMap("amount", func(b gopay.BodyMap) {
		b.Set("total", order.Money.Mul(wechatPayCentsPerYuan).IntPart()).Set("currency", "CNY")
	})
	return bm
}

// wechatPayH5URL reads the flat h5_url field of the signed H5 response.
func wechatPayH5URL(rsp *wechat.H5Rsp) string {
	if rsp == nil || rsp.Response == nil {
		return ""
	}
	return strings.TrimSpace(rsp.Response.H5Url)
}

// directPayH5Name is the application name WeChat shows on the H5 cashier. The
// gateway caps it at 32 characters.
func directPayH5Name() string {
	name := strings.TrimSpace(common.SystemName)
	if name == "" {
		name = "API"
	}
	if runes := []rune(name); len(runes) > 32 {
		name = string(runes[:32])
	}
	return name
}

// createOrder leads the user to WeChat Pay: a desktop order becomes a Native
// QR code, a mobile order an H5 cashier when that product is enabled and the
// client IP is known, and a QR code again otherwise.
func (wechatDirectGateway) createOrder(ctx context.Context, order directPayOrder) (directPayCheckout, error) {
	client := getWechatPayDirectClient()
	if client == nil {
		return directPayCheckout{}, errDirectPayGatewayUnavailable
	}
	ps := operation_setting.SnapshotPaymentSetting()
	// The H5 cashier needs the payer's IP and a page on the registered H5 domain.
	if order.Mobile && ps.WechatPayH5Enabled && order.ReturnURL != "" && net.ParseIP(order.ClientIP) != nil {
		bm := newWechatPayOrderBody(&ps, order)
		bm.SetBodyMap("scene_info", func(b gopay.BodyMap) {
			b.Set("payer_client_ip", order.ClientIP)
			b.SetBodyMap("h5_info", func(h gopay.BodyMap) {
				h.Set("type", "Wap").
					Set("wap_url", order.ReturnURL).
					Set("wap_name", directPayH5Name())
			})
		})
		rsp, err := client.V3TransactionH5(ctx, bm)
		switch {
		case err != nil:
		case rsp.Code != wechat.Success:
			err = wechatPayError(rsp.Code, rsp.ErrResponse.Code, rsp.ErrResponse.Message)
		default:
			if payURL := wechatPayH5URL(rsp); payURL != "" {
				return directPayCheckout{PayURL: appendWechatH5RedirectURL(payURL, order.ReturnURL)}, nil
			}
			err = errors.New("missing h5_url")
		}
		logger.LogWarn(ctx, common.LogText("WeChat Pay H5 order unavailable, falling back to Native QR trade_no=%s error=%q", order.TradeNo, err.Error()))
	}

	rsp, err := client.V3TransactionNative(ctx, newWechatPayOrderBody(&ps, order))
	if err != nil {
		return directPayCheckout{}, err
	}
	if rsp.Code != wechat.Success {
		return directPayCheckout{}, wechatPayError(rsp.Code, rsp.ErrResponse.Code, rsp.ErrResponse.Message)
	}
	if rsp.Response == nil || strings.TrimSpace(rsp.Response.CodeUrl) == "" {
		return directPayCheckout{}, errors.New("missing code_url")
	}
	return directPayCheckout{QRCode: rsp.Response.CodeUrl}, nil
}

// appendWechatH5RedirectURL attaches WeChat Pay's optional redirect_url query
// parameter so mobile users return to the wallet with order polling intact.
func appendWechatH5RedirectURL(h5URL, returnURL string) string {
	returnURL = strings.TrimSpace(returnURL)
	if returnURL == "" || strings.Contains(h5URL, "redirect_url=") {
		return h5URL
	}
	sep := "?"
	if strings.Contains(h5URL, "?") {
		sep = "&"
	}
	return h5URL + sep + "redirect_url=" + url.QueryEscape(returnURL)
}

func (wechatDirectGateway) queryOrder(ctx context.Context, tradeNo string) (directPayRemoteOrder, error) {
	client := getWechatPayDirectClient()
	if client == nil {
		return directPayRemoteOrder{}, errDirectPayGatewayUnavailable
	}
	// Code is wechat.Success for an accepted request and the HTTP status otherwise.
	rsp, err := client.V3TransactionQueryOrder(ctx, wechat.OutTradeNo, tradeNo)
	if err != nil {
		return directPayRemoteOrder{}, err
	}
	if rsp.Code != wechat.Success {
		if rsp.ErrResponse.Code == wechatBizOrderNotExist {
			// Before the buyer scans the Native QR code or opens the H5 cashier,
			// WeChat Pay has not materialized the queryable order yet and answers
			// ORDER_NOT_EXIST. Keep the local order pending until the expiry window
			// elapses so polling at second 3 never kills a live checkout.
			return directPayRemoteOrder{Status: directPayRemotePending}, nil
		}
		return directPayRemoteOrder{}, wechatPayError(rsp.Code, rsp.ErrResponse.Code, rsp.ErrResponse.Message)
	}
	remote := directPayRemoteOrder{Status: directPayRemotePending}
	if rsp.Response == nil {
		return remote, nil
	}
	switch rsp.Response.TradeState {
	case wechat.TradeStateSuccess:
		if rsp.Response.Amount != nil {
			remote.PaidMoney = decimal.NewFromInt(int64(rsp.Response.Amount.Total)).Div(wechatPayCentsPerYuan)
		}
		remote.Status = directPayRemotePaid
		remote.TransactionID = rsp.Response.TransactionId
		remote.PaidAt = rsp.Response.SuccessTime
	case wechat.TradeStateRefund:
		// The order was paid and then refunded. The query response carries no
		// refunded amount, so the refund notification settles it; reporting
		// refunded keeps polling from crediting it again or looping closeOrder.
		remote.Status = directPayRemoteRefunded
	case wechat.TradeStateClosed, wechat.TradeStateRevoked, wechat.TradeStatePayError:
		remote.Status = directPayRemoteClosed
	}
	return remote, nil
}

func (wechatDirectGateway) closeOrder(ctx context.Context, tradeNo string) error {
	if !isWechatPayDirectConfigured() {
		return errDirectPayGatewayUnavailable
	}
	ps := operation_setting.SnapshotPaymentSetting()
	return closeWechatPayDirectOrder(ctx, &ps, tradeNo)
}

// parseWechatPayDirectPrivateKey reads the merchant API certificate key, which
// the merchant platform ships as PKCS8 PEM.
func parseWechatPayDirectPrivateKey(pemContent string) (*rsa.PrivateKey, error) {
	block, _ := pem.Decode([]byte(pemContent))
	if block == nil {
		return nil, errors.New("missing PEM block")
	}
	if key, err := x509.ParsePKCS8PrivateKey(block.Bytes); err == nil {
		if rsaKey, ok := key.(*rsa.PrivateKey); ok {
			return rsaKey, nil
		}
	}
	return x509.ParsePKCS1PrivateKey(block.Bytes)
}

// closeWechatPayDirectOrder sends the close-order request itself. WeChat Pay
// answers it with an unsigned 204, which the SDK's automatic signature check
// treats as an unverifiable body and answers with an error.
func closeWechatPayDirectOrder(ctx context.Context, ps *operation_setting.PaymentSetting, tradeNo string) error {
	privateKey, err := parseWechatPayDirectPrivateKey(ps.WechatPayPrivateKey)
	if err != nil {
		return errDirectPayGatewayUnavailable
	}
	mchID := strings.TrimSpace(ps.WechatPayMchID)
	body, err := common.Marshal(map[string]string{"mchid": mchID})
	if err != nil {
		return err
	}
	path := "/v3/pay/transactions/out-trade-no/" + tradeNo + "/close"
	timestamp := strconv.FormatInt(time.Now().Unix(), 10)
	nonce := common.GetRandomString(32)
	// APIv3 signs the request line, not the full URL, followed by the
	// timestamp, nonce and raw body, each terminated by a newline.
	signData := "POST\n" + path + "\n" + timestamp + "\n" + nonce + "\n" + string(body) + "\n"
	sum := sha256.Sum256([]byte(signData))
	signature, err := rsa.SignPKCS1v15(rand.Reader, privateKey, crypto.SHA256, sum[:])
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, wechatPayDirectAPIBase+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", fmt.Sprintf(
		`WECHATPAY2-SHA256-RSA2048 mchid="%s",nonce_str="%s",timestamp="%s",serial_no="%s",signature="%s"`,
		mchID, nonce, timestamp, strings.TrimSpace(ps.WechatPaySerialNo), base64.StdEncoding.EncodeToString(signature),
	))
	resp, err := (&http.Client{Timeout: directPayHTTPTimeout, Transport: directPayHTTPTransport}).Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusNoContent {
		return nil
	}
	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, directPayMaxResponseBodySize))
	var errRsp struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	}
	_ = common.Unmarshal(respBody, &errRsp)
	if errRsp.Code == wechatBizOrderClosed {
		return nil
	}
	if errRsp.Code == wechatBizOrderNotExist {
		return errDirectPayOrderNotCreated
	}
	return wechatPayError(resp.StatusCode, errRsp.Code, errRsp.Message)
}

// WechatPayDirectNotify settles orders from WeChat Pay's payment notification.
// WeChat retries any answer other than HTTP 200 with code SUCCESS.
func WechatPayDirectNotify(c *gin.Context) {
	if !isWechatPayDirectWebhookEnabled() {
		logger.LogWarn(c.Request.Context(), common.LogText("WeChat Pay webhook rejected reason=gateway_unavailable client_ip=%s", c.ClientIP()))
		c.JSON(http.StatusInternalServerError, wechat.V3NotifyRsp{Code: "FAIL", Message: "gateway unavailable"})
		return
	}
	notifyReq, err := wechat.V3ParseNotify(c.Request)
	if err != nil {
		logger.LogWarn(c.Request.Context(), common.LogText("WeChat Pay webhook rejected reason=invalid_payload client_ip=%s", c.ClientIP()))
		c.JSON(http.StatusBadRequest, wechat.V3NotifyRsp{Code: "FAIL", Message: "invalid payload"})
		return
	}
	if !verifyWechatPayDirectNotify(c, notifyReq) {
		logger.LogWarn(c.Request.Context(), common.LogText("WeChat Pay webhook signature verification failed client_ip=%s", c.ClientIP()))
		c.JSON(http.StatusUnauthorized, wechat.V3NotifyRsp{Code: "FAIL", Message: "invalid signature"})
		return
	}
	// The refund must be handled before the catch-all acknowledgement below;
	// answering REFUND.SUCCESS with 200 makes WeChat stop retrying it.
	if notifyReq.EventType == wechatDirectRefundNotifyEvent {
		ps := operation_setting.SnapshotPaymentSetting()
		if !handleWechatPayDirectRefund(c, &ps, notifyReq) {
			c.JSON(http.StatusInternalServerError, wechat.V3NotifyRsp{Code: "FAIL", Message: "fulfillment failed"})
			return
		}
		c.JSON(http.StatusOK, wechatPayNotifySuccess)
		return
	}
	if notifyReq.EventType != wechatDirectNotifyEvent {
		c.JSON(http.StatusOK, wechatPayNotifySuccess)
		return
	}

	ps := operation_setting.SnapshotPaymentSetting()

	result, err := notifyReq.DecryptPayCipherText(ps.WechatPayAPIV3Key)
	if err != nil {
		logger.LogWarn(c.Request.Context(), common.LogText("WeChat Pay webhook rejected reason=decrypt_failed client_ip=%s", c.ClientIP()))
		c.JSON(http.StatusInternalServerError, wechat.V3NotifyRsp{Code: "FAIL", Message: "decrypt failed"})
		return
	}
	if result.Mchid != strings.TrimSpace(ps.WechatPayMchID) || result.Appid != strings.TrimSpace(ps.WechatPayAppID) {
		logger.LogWarn(c.Request.Context(), common.LogText("WeChat Pay webhook merchant identity mismatch client_ip=%s", c.ClientIP()))
		c.JSON(http.StatusInternalServerError, wechat.V3NotifyRsp{Code: "FAIL", Message: "merchant mismatch"})
		return
	}
	if result.TradeState != wechat.TradeStateSuccess || result.Amount == nil {
		c.JSON(http.StatusOK, wechatPayNotifySuccess)
		return
	}

	paidMoney := decimal.NewFromInt(int64(result.Amount.Total)).Div(wechatPayCentsPerYuan)
	if !creditDirectPayOrder(c, model.PaymentProviderWechatPay, result.OutTradeNo, paidMoney, result.TransactionId) {
		c.JSON(http.StatusInternalServerError, wechat.V3NotifyRsp{Code: "FAIL", Message: "fulfillment failed"})
		return
	}
	c.JSON(http.StatusOK, wechatPayNotifySuccess)
}

// handleWechatPayDirectRefund applies a refund notification. WeChat reports the
// amount of this refund, not a cumulative total, so the refund order number is
// the idempotency key.
func handleWechatPayDirectRefund(c *gin.Context, ps *operation_setting.PaymentSetting, notifyReq *wechat.V3NotifyReq) bool {
	result, err := notifyReq.DecryptRefundCipherText(ps.WechatPayAPIV3Key)
	if err != nil {
		logger.LogWarn(c.Request.Context(), common.LogText("WeChat Pay refund webhook rejected reason=decrypt_failed client_ip=%s", c.ClientIP()))
		return false
	}
	if result.Mchid != strings.TrimSpace(ps.WechatPayMchID) {
		logger.LogWarn(c.Request.Context(), common.LogText("WeChat Pay refund webhook mchid mismatch client_ip=%s", c.ClientIP()))
		return false
	}
	if result.RefundStatus != wechatDirectRefundSucceeded || result.Amount == nil || result.Amount.Refund <= 0 {
		return true
	}
	refundMoney := decimal.NewFromInt(int64(result.Amount.Refund)).Div(wechatPayCentsPerYuan)
	if strings.HasPrefix(result.OutTradeNo, "SUBUSR") {
		return applyGatewaySubscriptionRefundNotification(c.Request.Context(), model.PaymentProviderWechatPay, result.OutTradeNo, result.OutRefundNo, refundMoney, false, "WeChat Pay refund")
	}
	return applyGatewayRefundNotification(c.Request.Context(), model.PaymentProviderWechatPay, result.OutTradeNo, result.OutRefundNo, refundMoney, false, "WeChat Pay refund")
}
