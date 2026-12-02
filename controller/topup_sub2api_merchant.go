package controller

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/system_setting"

	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"
)

const (
	sub2ApiMerchantMinMoney          = 1.0
	sub2ApiMerchantMaxMoney          = 3999.0
	sub2ApiMerchantMaxSkewSeconds    = 300
	sub2ApiMerchantMaxNotifyBodySize = 1 << 20
	sub2ApiMerchantPollCooldown      = 2 * time.Second
)

var (
	sub2ApiMerchantHTTPClient = &http.Client{
		Timeout: 15 * time.Second,
	}
	sub2ApiMerchantPollMu      sync.Mutex
	sub2ApiMerchantLastPolled  = map[string]time.Time{}
	sub2ApiMerchantMoneyTolDec = decimal.NewFromFloat(0.01)
)

type Sub2ApiMerchantPayRequest struct {
	Amount        int64  `json:"amount"`
	PaymentMethod string `json:"payment_method"`
	IsMobile      bool   `json:"is_mobile"`
}

type sub2ApiMerchantCreateOrderPayload struct {
	Amount     float64 `json:"amount"`
	Subject    string  `json:"subject"`
	OutOrderID string  `json:"out_order_id"`
	NotifyURL  string  `json:"notify_url,omitempty"`
	ReturnURL  string  `json:"return_url,omitempty"`
	IsMobile   bool    `json:"is_mobile"`
	PayMethod  string  `json:"pay_method"`
}

type sub2ApiMerchantEnvelope[T any] struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    *T     `json:"data"`
}

type sub2ApiMerchantOrderData struct {
	OutTradeNo string  `json:"out_trade_no"`
	QRCode     string  `json:"qr_code"`
	PayURL     string  `json:"pay_url"`
	Amount     float64 `json:"amount"`
	Status     string  `json:"status"`
	ExpiresAt  string  `json:"expires_at"`
}

type sub2ApiMerchantOrderStatusData struct {
	OutTradeNo  string  `json:"out_trade_no"`
	OutOrderID  string  `json:"out_order_id"`
	Status      string  `json:"status"`
	Amount      float64 `json:"amount"`
	PayAmount   float64 `json:"pay_amount"`
	PaidAt      *string `json:"paid_at"`
	CompletedAt *string `json:"completed_at"`
}

type sub2ApiMerchantNotifyPayload struct {
	Event       string  `json:"event"`
	MerchantID  string  `json:"merchant_id"`
	OutOrderID  string  `json:"out_order_id"`
	OutTradeNo  string  `json:"out_trade_no"`
	Status      string  `json:"status"`
	Amount      float64 `json:"amount"`
	PaidAt      *string `json:"paid_at"`
	CompletedAt *string `json:"completed_at"`
	TS          int64   `json:"ts"`
}

// SignSub2ApiMerchantPayload computes hex(HMAC-SHA256(secret, timestamp + "." + rawBody)).
func SignSub2ApiMerchantPayload(secret, timestamp string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(timestamp))
	mac.Write([]byte{'.'})
	mac.Write(body)
	return hex.EncodeToString(mac.Sum(nil))
}

// VerifySub2ApiMerchantSignature validates X-Timestamp freshness (<= 300s) and
// constant-time HMAC-SHA256 signature over timestamp + "." + rawBody.
func VerifySub2ApiMerchantSignature(secret, timestamp, signature string, body []byte, now time.Time) error {
	trimmedTS := strings.TrimSpace(timestamp)
	ts, err := strconv.ParseInt(trimmedTS, 10, 64)
	if err != nil {
		return errors.New("invalid timestamp")
	}
	diff := now.Unix() - ts
	if diff < 0 {
		diff = -diff
	}
	if diff > sub2ApiMerchantMaxSkewSeconds {
		return errors.New("stale timestamp")
	}
	expected := SignSub2ApiMerchantPayload(secret, trimmedTS, body)
	provided := strings.ToLower(strings.TrimSpace(signature))
	if subtle.ConstantTimeCompare([]byte(provided), []byte(expected)) != 1 {
		return errors.New("invalid signature")
	}
	return nil
}

func validateSub2ApiMerchantHTTPURL(raw string, allowEmpty bool) (string, error) {
	trimmed := strings.TrimRight(strings.TrimSpace(raw), "/")
	if trimmed == "" {
		if allowEmpty {
			return "", nil
		}
		return "", common.NewMessage("Gateway base URL is required")
	}
	parsed, err := url.Parse(trimmed)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return "", common.NewMessage("URL must be a valid http(s) address")
	}
	host := strings.ToLower(strings.TrimSpace(parsed.Hostname()))
	if host == "" || host == "localhost" || strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".local") {
		return "", common.NewMessage("Private or loopback URLs are not allowed")
	}
	if ip := net.ParseIP(host); ip != nil {
		if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() {
			return "", common.NewMessage("Private or loopback URLs are not allowed")
		}
	}
	return trimmed, nil
}

func normalizeSub2ApiMerchantTopUpAmount(rawAmount int64) (billableAmount int64, storedAmount int64) {
	if operation_setting.GetQuotaDisplayType() != operation_setting.QuotaDisplayTypeTokens {
		return rawAmount, rawAmount
	}
	quotaPerUnit := decimal.NewFromFloat(common.QuotaPerUnit)
	if !quotaPerUnit.IsPositive() {
		return rawAmount, rawAmount
	}
	units := decimal.NewFromInt(rawAmount).Div(quotaPerUnit).IntPart()
	billable := decimal.NewFromInt(units).Mul(quotaPerUnit).IntPart()
	return billable, units
}

func sub2ApiMerchantAmountMatches(expectedMoney, reportedAmount float64) bool {
	if math.IsNaN(reportedAmount) || math.IsInf(reportedAmount, 0) || reportedAmount <= 0 {
		return false
	}
	expected := decimal.NewFromFloat(expectedMoney).Round(2)
	reported := decimal.NewFromFloat(reportedAmount).Round(2)
	return expected.Sub(reported).Abs().LessThanOrEqual(sub2ApiMerchantMoneyTolDec)
}

func allowSub2ApiMerchantUpstreamPoll(tradeNo string, now time.Time) bool {
	sub2ApiMerchantPollMu.Lock()
	defer sub2ApiMerchantPollMu.Unlock()
	if last, ok := sub2ApiMerchantLastPolled[tradeNo]; ok && now.Sub(last) < sub2ApiMerchantPollCooldown {
		return false
	}
	if len(sub2ApiMerchantLastPolled) > 4096 {
		for k, v := range sub2ApiMerchantLastPolled {
			if now.Sub(v) >= time.Minute {
				delete(sub2ApiMerchantLastPolled, k)
			}
		}
	}
	sub2ApiMerchantLastPolled[tradeNo] = now
	return true
}

func resetSub2ApiMerchantPollThrottle() {
	sub2ApiMerchantPollMu.Lock()
	clear(sub2ApiMerchantLastPolled)
	sub2ApiMerchantPollMu.Unlock()
}

func getSub2ApiMerchantMinTopup() int64 {
	minTopup := max(operation_setting.GetPaymentSetting().Sub2ApiMerchantMinTopUp, 1)
	if operation_setting.GetQuotaDisplayType() == operation_setting.QuotaDisplayTypeTokens {
		dMinTopup := decimal.NewFromInt(int64(minTopup))
		dQuotaPerUnit := decimal.NewFromFloat(common.QuotaPerUnit)
		quota, err := common.WalletQuotaFromDecimalStrict(dMinTopup.Mul(dQuotaPerUnit))
		if err != nil {
			return common.MaxWalletQuota
		}
		minTopup = quota
	}
	return int64(minTopup)
}

func resolveSub2ApiMerchantPayMethod(paymentMethod string) (string, bool) {
	ps := operation_setting.GetPaymentSetting()
	switch strings.TrimSpace(paymentMethod) {
	case model.PaymentMethodSub2ApiAlipay:
		return "alipay", ps.Sub2ApiMerchantAlipay
	case model.PaymentMethodSub2ApiWxpay:
		return "wxpay", ps.Sub2ApiMerchantWxpay
	default:
		return "", false
	}
}

func resolveSub2ApiMerchantBaseURL() (string, error) {
	return validateSub2ApiMerchantHTTPURL(operation_setting.GetPaymentSetting().Sub2ApiMerchantBaseURL, false)
}

func resolveSub2ApiMerchantNotifyURL() string {
	ps := operation_setting.GetPaymentSetting()
	if custom := strings.TrimSpace(ps.Sub2ApiMerchantNotifyURL); custom != "" {
		return custom
	}
	callback := strings.TrimRight(strings.TrimSpace(service.GetCallbackAddress()), "/")
	if callback == "" {
		return ""
	}
	return callback + "/api/user/sub2api-merchant/notify"
}

func resolveSub2ApiMerchantReturnURL() string {
	ps := operation_setting.GetPaymentSetting()
	if custom := strings.TrimSpace(ps.Sub2ApiMerchantReturnURL); custom != "" {
		return custom
	}
	if strings.TrimSpace(system_setting.ServerAddress) == "" {
		return ""
	}
	return paymentReturnPath("/wallet")
}

func doSub2ApiMerchantRequest[T any](ctx context.Context, method, path string, reqBody []byte) (*T, error) {
	baseURL, err := resolveSub2ApiMerchantBaseURL()
	if err != nil {
		return nil, err
	}
	ps := operation_setting.GetPaymentSetting()
	merchantID := strings.TrimSpace(ps.Sub2ApiMerchantID)
	secret := strings.TrimSpace(ps.Sub2ApiMerchantSecret)
	if merchantID == "" || secret == "" {
		return nil, errors.New("merchant credentials are not configured")
	}

	var bodyReader io.Reader
	if len(reqBody) > 0 {
		bodyReader = bytes.NewReader(reqBody)
	}
	httpReq, err := http.NewRequestWithContext(ctx, method, baseURL+path, bodyReader)
	if err != nil {
		return nil, err
	}
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	if len(reqBody) > 0 {
		httpReq.Header.Set("Content-Type", "application/json")
	}
	httpReq.Header.Set("X-Merchant-Id", merchantID)
	httpReq.Header.Set("X-Timestamp", ts)
	httpReq.Header.Set("X-Signature", SignSub2ApiMerchantPayload(secret, ts, reqBody))

	resp, err := sub2ApiMerchantHTTPClient.Do(httpReq)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, sub2ApiMerchantMaxNotifyBodySize))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var errEnv sub2ApiMerchantEnvelope[json.RawMessage]
		if common.Unmarshal(respBytes, &errEnv) == nil && strings.TrimSpace(errEnv.Message) != "" {
			return nil, fmt.Errorf("upstream status %d: %s", resp.StatusCode, errEnv.Message)
		}
		return nil, fmt.Errorf("upstream status %d: %s", resp.StatusCode, strings.TrimSpace(string(respBytes)))
	}

	var env sub2ApiMerchantEnvelope[T]
	if err := common.Unmarshal(respBytes, &env); err != nil {
		return nil, fmt.Errorf("decode upstream response: %w", err)
	}
	if env.Code != 0 {
		return nil, fmt.Errorf("upstream error code %d: %s", env.Code, env.Message)
	}
	if env.Data == nil {
		return nil, errors.New("upstream response missing data")
	}
	return env.Data, nil
}

func RequestSub2ApiMerchantAmount(c *gin.Context) {
	if !requirePaymentCompliance(c) {
		return
	}
	if !isSub2ApiMerchantTopUpEnabled() {
		paymentError(c, common.NewMessage("Payment information has not been configured by administrator"))
		return
	}
	var req AmountRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		paymentError(c, common.NewMessage("Invalid parameters"))
		return
	}
	minTopup := getSub2ApiMerchantMinTopup()
	if req.Amount < minTopup {
		paymentError(c, common.NewMessage("Top-up amount cannot be less than {{min}}", map[string]any{"min": minTopup}))
		return
	}
	billableAmount, storedAmount := normalizeSub2ApiMerchantTopUpAmount(req.Amount)
	if storedAmount <= 0 || billableAmount < minTopup {
		paymentError(c, common.NewMessage("Top-up amount cannot be less than {{min}}", map[string]any{"min": minTopup}))
		return
	}
	id := c.GetInt("id")
	if rejectInvalidTopUpQuota(c, id, billableAmount) {
		return
	}
	group, err := model.GetUserGroup(id, true)
	if err != nil {
		paymentError(c, common.NewMessage("Failed to get the user group"))
		return
	}
	payMoney := getPayMoney(billableAmount, group)
	if payMoney < sub2ApiMerchantMinMoney {
		paymentError(c, common.NewMessage("Payment amount is too low"))
		return
	}
	if payMoney > sub2ApiMerchantMaxMoney {
		paymentError(c, common.NewMessage("Payment amount cannot exceed {{max}}", map[string]any{"max": int(sub2ApiMerchantMaxMoney)}))
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "success", "data": strconv.FormatFloat(payMoney, 'f', 2, 64)})
}

func RequestSub2ApiMerchantPay(c *gin.Context) {
	if !requirePaymentCompliance(c) {
		return
	}
	if !isSub2ApiMerchantTopUpEnabled() {
		paymentError(c, common.NewMessage("Payment information has not been configured by administrator"))
		return
	}
	var req Sub2ApiMerchantPayRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		paymentError(c, common.NewMessage("Invalid parameters"))
		return
	}
	remotePayMethod, methodEnabled := resolveSub2ApiMerchantPayMethod(req.PaymentMethod)
	if !methodEnabled {
		paymentError(c, common.NewMessage("Payment method does not exist"))
		return
	}
	minTopup := getSub2ApiMerchantMinTopup()
	if req.Amount < minTopup {
		paymentError(c, common.NewMessage("Top-up amount cannot be less than {{min}}", map[string]any{"min": minTopup}))
		return
	}
	billableAmount, amount := normalizeSub2ApiMerchantTopUpAmount(req.Amount)
	if amount <= 0 || billableAmount < minTopup {
		paymentError(c, common.NewMessage("Top-up amount cannot be less than {{min}}", map[string]any{"min": minTopup}))
		return
	}
	id := c.GetInt("id")
	if rejectInvalidTopUpQuota(c, id, billableAmount) {
		return
	}
	group, err := model.GetUserGroup(id, true)
	if err != nil {
		paymentError(c, common.NewMessage("Failed to get the user group"))
		return
	}
	payMoney := getPayMoney(billableAmount, group)
	if payMoney < sub2ApiMerchantMinMoney {
		paymentError(c, common.NewMessage("Payment amount is too low"))
		return
	}
	if payMoney > sub2ApiMerchantMaxMoney {
		paymentError(c, common.NewMessage("Payment amount cannot exceed {{max}}", map[string]any{"max": int(sub2ApiMerchantMaxMoney)}))
		return
	}
	roundedMoney, _ := decimal.NewFromFloat(payMoney).Round(2).Float64()

	outOrderID := fmt.Sprintf("USR%dNO%s%d", id, common.GetRandomString(6), time.Now().Unix())
	siteName := strings.TrimSpace(common.SystemName)
	if siteName == "" {
		siteName = "API"
	}
	subject := fmt.Sprintf("%s 余额充值 (%d)", siteName, billableAmount)
	if subjectRunes := []rune(subject); len(subjectRunes) > 100 {
		subject = string(subjectRunes[:100])
	}

	payloadBytes, err := common.Marshal(sub2ApiMerchantCreateOrderPayload{
		Amount:     roundedMoney,
		Subject:    subject,
		OutOrderID: outOrderID,
		NotifyURL:  resolveSub2ApiMerchantNotifyURL(),
		ReturnURL:  resolveSub2ApiMerchantReturnURL(),
		IsMobile:   req.IsMobile,
		PayMethod:  remotePayMethod,
	})
	if err != nil {
		paymentError(c, common.NewMessage("Failed to start payment"))
		return
	}

	remoteOrder, err := doSub2ApiMerchantRequest[sub2ApiMerchantOrderData](
		c.Request.Context(),
		http.MethodPost,
		"/api/v1/merchant/payment/orders",
		payloadBytes,
	)
	if err != nil || strings.TrimSpace(remoteOrder.OutTradeNo) == "" {
		errMsg := "missing out_trade_no"
		if err != nil {
			errMsg = err.Error()
		}
		logger.LogError(c.Request.Context(), common.LogText("Sub2API Merchant failed to create order user_id=%d out_order_id=%s pay_method=%s amount=%d money=%.2f error=%q", id, outOrderID, remotePayMethod, billableAmount, roundedMoney, errMsg))
		paymentError(c, common.NewMessage("Failed to start payment"))
		return
	}

	topUp := &model.TopUp{
		UserId:          id,
		Amount:          amount,
		Money:           roundedMoney,
		TradeNo:         strings.TrimSpace(remoteOrder.OutTradeNo),
		PaymentMethod:   req.PaymentMethod,
		PaymentProvider: model.PaymentProviderSub2ApiMerchant,
		CreateTime:      time.Now().Unix(),
		Status:          common.TopUpStatusPending,
	}
	if err := topUp.Insert(); err != nil {
		logger.LogError(c.Request.Context(), common.LogText("Sub2API Merchant failed to persist top-up order user_id=%d trade_no=%s error=%q", id, topUp.TradeNo, err.Error()))
		paymentError(c, common.NewMessage("Failed to create order"))
		return
	}

	logger.LogInfo(c.Request.Context(), common.LogText("Sub2API Merchant top-up order created user_id=%d trade_no=%s out_order_id=%s payment_method=%s amount=%d money=%.2f", id, topUp.TradeNo, outOrderID, req.PaymentMethod, amount, roundedMoney))
	c.JSON(http.StatusOK, gin.H{
		"message": "success",
		"data": gin.H{
			"trade_no":       topUp.TradeNo,
			"out_order_id":   outOrderID,
			"qr_code":        remoteOrder.QRCode,
			"pay_url":        remoteOrder.PayURL,
			"amount":         billableAmount,
			"money":          roundedMoney,
			"payment_method": req.PaymentMethod,
			"status":         topUp.Status,
			"expires_at":     remoteOrder.ExpiresAt,
		},
	})
}

func GetSub2ApiMerchantOrderStatus(c *gin.Context) {
	if !requirePaymentCompliance(c) {
		return
	}
	tradeNo := strings.TrimSpace(c.Param("trade_no"))
	if tradeNo == "" {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	userId := c.GetInt("id")
	topUp := model.GetTopUpByTradeNo(tradeNo)
	if topUp == nil || topUp.UserId != userId || topUp.PaymentProvider != model.PaymentProviderSub2ApiMerchant {
		common.ApiErrorT(c, "Order not found")
		return
	}

	if topUp.Status != common.TopUpStatusPending {
		common.ApiSuccess(c, gin.H{
			"trade_no": topUp.TradeNo,
			"status":   topUp.Status,
		})
		return
	}

	if !isSub2ApiMerchantConfigured() || !allowSub2ApiMerchantUpstreamPoll(tradeNo, time.Now()) {
		common.ApiSuccess(c, gin.H{
			"trade_no": topUp.TradeNo,
			"status":   topUp.Status,
		})
		return
	}

	remote, err := doSub2ApiMerchantRequest[sub2ApiMerchantOrderStatusData](
		c.Request.Context(),
		http.MethodGet,
		"/api/v1/merchant/payment/orders/"+url.PathEscape(tradeNo),
		nil,
	)
	if err != nil {
		logger.LogWarn(c.Request.Context(), common.LogText("Sub2API Merchant order query failed trade_no=%s user_id=%d error=%q", tradeNo, userId, err.Error()))
		common.ApiSuccess(c, gin.H{
			"trade_no": topUp.TradeNo,
			"status":   topUp.Status,
		})
		return
	}

	localStatus := topUp.Status
	switch strings.ToUpper(strings.TrimSpace(remote.Status)) {
	case "COMPLETED":
		paidAmount := remote.PayAmount
		if paidAmount <= 0 {
			paidAmount = remote.Amount
		}
		if !sub2ApiMerchantAmountMatches(topUp.Money, paidAmount) {
			logger.LogError(c.Request.Context(), common.LogText("Sub2API Merchant polling amount mismatch trade_no=%s user_id=%d expected=%.2f got=%.2f", tradeNo, userId, topUp.Money, paidAmount))
		} else {
			LockOrder(tradeNo)
			alreadyDone, rechargeErr := model.RechargeSub2ApiMerchant(tradeNo, c.ClientIP())
			UnlockOrder(tradeNo)
			if rechargeErr != nil {
				logger.LogError(c.Request.Context(), common.LogText("Sub2API Merchant polling fulfillment failed trade_no=%s user_id=%d error=%q", tradeNo, userId, rechargeErr.Error()))
			} else {
				localStatus = common.TopUpStatusSuccess
				if !alreadyDone {
					logger.LogInfo(c.Request.Context(), common.LogText("Sub2API Merchant top-up fulfilled via polling trade_no=%s user_id=%d", tradeNo, userId))
				}
			}
		}
	case "EXPIRED", "FAILED", "CANCELLED":
		LockOrder(tradeNo)
		updateErr := model.UpdatePendingTopUpStatus(tradeNo, model.PaymentProviderSub2ApiMerchant, common.TopUpStatusExpired)
		UnlockOrder(tradeNo)
		if updateErr == nil {
			localStatus = common.TopUpStatusExpired
		} else if refreshed := model.GetTopUpByTradeNo(tradeNo); refreshed != nil {
			localStatus = refreshed.Status
		}
	}

	common.ApiSuccess(c, gin.H{
		"trade_no":      topUp.TradeNo,
		"status":        localStatus,
		"remote_status": remote.Status,
		"paid_at":       remote.PaidAt,
		"completed_at":  remote.CompletedAt,
	})
}

func Sub2ApiMerchantNotify(c *gin.Context) {
	if !isSub2ApiMerchantWebhookEnabled() {
		logger.LogWarn(c.Request.Context(), common.LogText("Sub2API Merchant webhook rejected reason=webhook_disabled client_ip=%s", c.ClientIP()))
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "webhook disabled"})
		return
	}

	rawBody, err := io.ReadAll(io.LimitReader(c.Request.Body, sub2ApiMerchantMaxNotifyBodySize))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "failed to read body"})
		return
	}

	ps := operation_setting.GetPaymentSetting()
	expectedMerchantID := strings.TrimSpace(ps.Sub2ApiMerchantID)
	headerMerchantID := strings.TrimSpace(c.GetHeader("X-Merchant-Id"))
	if headerMerchantID == "" || headerMerchantID != expectedMerchantID {
		logger.LogWarn(c.Request.Context(), common.LogText("Sub2API Merchant webhook merchant_id mismatch got=%q client_ip=%s", headerMerchantID, c.ClientIP()))
		c.JSON(http.StatusUnauthorized, gin.H{"success": false, "message": "merchant id mismatch"})
		return
	}

	if err := VerifySub2ApiMerchantSignature(
		strings.TrimSpace(ps.Sub2ApiMerchantSecret),
		c.GetHeader("X-Timestamp"),
		c.GetHeader("X-Signature"),
		rawBody,
		time.Now(),
	); err != nil {
		logger.LogWarn(c.Request.Context(), common.LogText("Sub2API Merchant webhook signature verification failed client_ip=%s error=%q", c.ClientIP(), err.Error()))
		c.JSON(http.StatusUnauthorized, gin.H{"success": false, "message": "invalid signature"})
		return
	}

	var payload sub2ApiMerchantNotifyPayload
	if err := common.Unmarshal(rawBody, &payload); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid json payload"})
		return
	}
	if payload.MerchantID != "" && payload.MerchantID != expectedMerchantID {
		c.JSON(http.StatusUnauthorized, gin.H{"success": false, "message": "payload merchant id mismatch"})
		return
	}

	tradeNo := strings.TrimSpace(payload.OutTradeNo)
	statusUpper := strings.ToUpper(strings.TrimSpace(payload.Status))

	if statusUpper == "EXPIRED" || statusUpper == "FAILED" || statusUpper == "CANCELLED" {
		if tradeNo == "" {
			c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "missing out_trade_no"})
			return
		}
		LockOrder(tradeNo)
		updateErr := model.UpdatePendingTopUpStatus(tradeNo, model.PaymentProviderSub2ApiMerchant, common.TopUpStatusExpired)
		UnlockOrder(tradeNo)
		if updateErr != nil && !errors.Is(updateErr, model.ErrTopUpStatusInvalid) && !errors.Is(updateErr, model.ErrTopUpNotFound) {
			logger.LogWarn(c.Request.Context(), common.LogText("Sub2API Merchant webhook expire update skipped trade_no=%s client_ip=%s error=%q", tradeNo, c.ClientIP(), updateErr.Error()))
		}
		c.JSON(http.StatusOK, gin.H{"success": true})
		return
	}

	if payload.Event != "payment.succeeded" || statusUpper != "COMPLETED" {
		c.JSON(http.StatusOK, gin.H{"success": true, "ignored": true})
		return
	}

	if tradeNo == "" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "missing out_trade_no"})
		return
	}

	LockOrder(tradeNo)
	defer UnlockOrder(tradeNo)

	topUp := model.GetTopUpByTradeNo(tradeNo)
	if topUp == nil {
		logger.LogWarn(c.Request.Context(), common.LogText("Sub2API Merchant webhook order not found trade_no=%s client_ip=%s", tradeNo, c.ClientIP()))
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "order not found"})
		return
	}
	if topUp.PaymentProvider != model.PaymentProviderSub2ApiMerchant {
		logger.LogWarn(c.Request.Context(), common.LogText("Sub2API Merchant webhook provider mismatch trade_no=%s client_ip=%s", tradeNo, c.ClientIP()))
		c.JSON(http.StatusConflict, gin.H{"success": false, "message": model.ErrPaymentMethodMismatch.Error()})
		return
	}
	if topUp.Status != common.TopUpStatusSuccess && !sub2ApiMerchantAmountMatches(topUp.Money, payload.Amount) {
		logger.LogError(c.Request.Context(), common.LogText("Sub2API Merchant webhook amount mismatch trade_no=%s expected=%.2f got=%.2f client_ip=%s", tradeNo, topUp.Money, payload.Amount, c.ClientIP()))
		c.JSON(http.StatusConflict, gin.H{"success": false, "message": "amount mismatch"})
		return
	}

	alreadyDone, err := model.RechargeSub2ApiMerchant(tradeNo, c.ClientIP())
	if err != nil {
		switch {
		case errors.Is(err, model.ErrTopUpNotFound):
			logger.LogWarn(c.Request.Context(), common.LogText("Sub2API Merchant webhook order not found trade_no=%s client_ip=%s", tradeNo, c.ClientIP()))
			c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "order not found"})
		case errors.Is(err, model.ErrPaymentMethodMismatch), errors.Is(err, model.ErrTopUpStatusInvalid):
			logger.LogWarn(c.Request.Context(), common.LogText("Sub2API Merchant webhook order state rejected trade_no=%s client_ip=%s error=%q", tradeNo, c.ClientIP(), err.Error()))
			c.JSON(http.StatusConflict, gin.H{"success": false, "message": err.Error()})
		default:
			logger.LogError(c.Request.Context(), common.LogText("Sub2API Merchant webhook fulfillment failed trade_no=%s client_ip=%s error=%q", tradeNo, c.ClientIP(), err.Error()))
			c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "fulfillment failed"})
		}
		return
	}

	if alreadyDone {
		logger.LogInfo(c.Request.Context(), common.LogText("Sub2API Merchant duplicate webhook ignored trade_no=%s client_ip=%s", tradeNo, c.ClientIP()))
	} else {
		logger.LogInfo(c.Request.Context(), common.LogText("Sub2API Merchant webhook top-up succeeded trade_no=%s client_ip=%s", tradeNo, c.ClientIP()))
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}
