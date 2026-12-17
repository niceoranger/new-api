package controller

import (
	"context"
	"errors"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/system_setting"

	"github.com/bytedance/gopkg/util/gopool"
	"github.com/gin-gonic/gin"
	"github.com/go-pay/gopay/alipay"
	"github.com/go-pay/gopay/pkg/xhttp"
	"github.com/go-pay/gopay/wechat/v3"
	"github.com/shopspring/decimal"
)

// The direct channel talks to the Alipay Open Platform and WeChat Pay APIv3
// gateways itself: this site owns the out_trade_no, polls the gateway while
// the user pays, and credits the wallet from the gateway's signed callback or
// a signature-verified query result.
const (
	directPayMinMoney            = 1.0
	directPayMaxMoney            = 100000.0
	directPayOrderTimeout        = 2 * time.Hour
	directPayCloseGracePeriod    = 2 * time.Minute
	directPayPollCooldown        = 2 * time.Second
	directPayHTTPTimeout         = 15 * time.Second
	directPayMaxResponseBodySize = 1 << 20
)

// States a gateway reports for an order, normalized for the shared handlers.
const (
	directPayRemotePending  = "pending"
	directPayRemotePaid     = "paid"
	directPayRemoteClosed   = "closed"
	directPayRemoteRefunded = "refunded"
)

var errDirectPayGatewayUnavailable = errors.New("payment gateway credentials are not configured")
var errDirectPayOrderNotCreated = errors.New("gateway order has not been created")

var (
	directPayHTTPTransport http.RoundTripper
	// Each gateway caches its own SDK client under its own mutex so slow
	// WeChat certificate fetches never stall Alipay checkouts or callbacks.
	alipayDirectClientMu     sync.Mutex
	alipayDirectClientKey    string
	alipayDirectClient       *alipay.Client
	wechatPayDirectClientMu  sync.Mutex
	wechatPayDirectClientKey string
	wechatPayDirectClient    *wechat.ClientV3

	directPayPollMu     sync.Mutex
	directPayLastPolled = map[string]time.Time{}
)

type DirectPayRequest struct {
	Amount        int64      `json:"amount"`
	CnyAmount     *cnyAmount `json:"cny_amount"`
	PaymentMethod string     `json:"payment_method"`
	IsMobile      bool       `json:"is_mobile"`
}

// directPayOrder is the local order handed to a gateway for creation.
type directPayOrder struct {
	TradeNo   string
	Subject   string
	Money     decimal.Decimal
	ExpiresAt time.Time
	NotifyURL string
	ReturnURL string
	ClientIP  string
	Mobile    bool
}

// directPayCheckout leads the user to the payment page or QR code of a created order.
type directPayCheckout struct {
	QRCode string
	PayURL string
}

// directPayRemoteOrder is the gateway-side state of an order.
type directPayRemoteOrder struct {
	Status        string
	PaidMoney     decimal.Decimal
	TransactionID string
	PaidAt        string
}

// directPayGateway is what both official gateways provide to the direct channel.
type directPayGateway interface {
	// provider is the model.PaymentProvider* value its orders are stored under.
	provider() string
	// configured reports whether the saved credentials can sign and verify.
	configured() bool
	// notifyURL and returnURL are the callback addresses sent with each order.
	notifyURL() string
	returnURL() string
	createOrder(ctx context.Context, order directPayOrder) (directPayCheckout, error)
	queryOrder(ctx context.Context, tradeNo string) (directPayRemoteOrder, error)
	// closeOrder releases an unpaid order at the gateway. It also succeeds when
	// the order is already closed, so an expired order converges to "expired".
	closeOrder(ctx context.Context, tradeNo string) error
}

// newDirectPayHTTPClient builds the transport the SDK clients share settings
// from; tests replace directPayHTTPTransport to stub the gateways.
func newDirectPayHTTPClient() *xhttp.Client {
	client := xhttp.NewClient().SetTimeout(directPayHTTPTimeout)
	if directPayHTTPTransport != nil {
		client.SetTransport(directPayHTTPTransport)
	}
	return client
}

// resetDirectPayClients drops the cached gateway clients; tests call it after
// changing credentials or the HTTP transport.
func resetDirectPayClients() {
	alipayDirectClientMu.Lock()
	alipayDirectClientKey, alipayDirectClient = "", nil
	alipayDirectClientMu.Unlock()
	resetAlipayPrecreateForbidden()
	wechatPayDirectClientMu.Lock()
	wechatPayDirectClientKey, wechatPayDirectClient = "", nil
	wechatPayDirectClientMu.Unlock()
}

func resolveDirectPayGateway(paymentMethod string) (directPayGateway, bool) {
	switch strings.TrimSpace(paymentMethod) {
	case model.PaymentMethodAlipayDirect:
		if isAlipayDirectTopUpEnabled() {
			return alipayDirectGateway{}, true
		}
	case model.PaymentMethodWxpayDirect:
		if isWechatPayDirectTopUpEnabled() {
			return wechatDirectGateway{}, true
		}
	}
	return nil, false
}

func directPayGatewayByProvider(provider string) (directPayGateway, bool) {
	switch provider {
	case model.PaymentProviderAlipay:
		return alipayDirectGateway{}, true
	case model.PaymentProviderWechatPay:
		return wechatDirectGateway{}, true
	}
	return nil, false
}

// directPayQuote is the validated charge for a top-up request. billableAmount
// is what the user pays for, storedAmount the units recorded on the order.
// exactQuota is set only for a request priced in CNY, and subject is the order
// title the gateway shows.
type directPayQuote struct {
	billableAmount int64
	storedAmount   int64
	exactQuota     *int
	money          decimal.Decimal
	subject        string
}

// quoteDirectPayTopUp validates the requested amount and prices it. It answers
// the request itself and reports false when the amount is rejected.
func quoteDirectPayTopUp(c *gin.Context, amount int64, cnyAmount *cnyAmount) (directPayQuote, bool) {
	if cnyAmount != nil {
		return quoteCnyDirectPayTopUp(c, decimal.Decimal(*cnyAmount))
	}
	minTopup := getDirectPayMinTopup()
	billableAmount, storedAmount := normalizeDirectPayTopUpAmount(amount)
	if amount < minTopup || storedAmount <= 0 || billableAmount < minTopup {
		paymentError(c, common.NewMessage("Top-up amount cannot be less than {{min}}", map[string]any{"min": minTopup}))
		return directPayQuote{}, false
	}
	if rejectInvalidTopUpQuota(c, c.GetInt("id"), billableAmount) {
		return directPayQuote{}, false
	}
	group, err := model.GetUserGroup(c.GetInt("id"), true)
	if err != nil {
		paymentError(c, common.NewMessage("Failed to get the user group"))
		return directPayQuote{}, false
	}
	payMoney := getPayMoney(billableAmount, group)
	if payMoney < directPayMinMoney {
		paymentError(c, common.NewMessage("Payment amount is too low"))
		return directPayQuote{}, false
	}
	if payMoney > directPayMaxMoney {
		paymentError(c, common.NewMessage("Payment amount cannot exceed {{max}}", map[string]any{"max": int(directPayMaxMoney)}))
		return directPayQuote{}, false
	}
	// The gateway charge is rounded once here, so the quoted amount, the order
	// row and the amount checked on the callback are the same value.
	money := decimal.NewFromFloat(payMoney).Round(2)
	return directPayQuote{
		billableAmount: billableAmount,
		storedAmount:   storedAmount,
		money:          money,
		subject:        directPaySubject(strconv.FormatInt(billableAmount, 10)),
	}, true
}

// quoteCnyDirectPayTopUp validates a request priced in CNY and prices it for an
// official gateway, which only accepts a charge within its own bounds.
func quoteCnyDirectPayTopUp(c *gin.Context, amount decimal.Decimal) (directPayQuote, bool) {
	if !isCnyPriced() {
		paymentError(c, common.NewMessage("Invalid parameters"))
		return directPayQuote{}, false
	}
	minTopup := int64(max(operation_setting.SnapshotPaymentSetting().DirectPayMinTopUp, 1))
	quote, ok := quoteCnyTopUp(c, amount, minTopup)
	if !ok {
		return directPayQuote{}, false
	}
	money := quote.money.Round(2)
	if money.LessThan(decimal.NewFromFloat(directPayMinMoney)) {
		paymentError(c, common.NewMessage("Payment amount is too low"))
		return directPayQuote{}, false
	}
	if money.GreaterThan(decimal.NewFromFloat(directPayMaxMoney)) {
		paymentError(c, common.NewMessage("Payment amount cannot exceed {{max}}", map[string]any{"max": int(directPayMaxMoney)}))
		return directPayQuote{}, false
	}
	exactQuota := quote.exactQuota
	return directPayQuote{
		billableAmount: quote.amount,
		storedAmount:   quote.amount,
		exactQuota:     &exactQuota,
		money:          money,
		subject:        directPaySubject(money.StringFixed(2) + "元"),
	}, true
}

func getDirectPayMinTopup() int64 {
	minTopup := max(operation_setting.SnapshotPaymentSetting().DirectPayMinTopUp, 1)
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

// normalizeDirectPayTopUpAmount aligns a token-denominated amount to whole
// units, because the gateway charges per whole unit. Display modes that price
// in currency units are already whole units.
func normalizeDirectPayTopUpAmount(rawAmount int64) (billableAmount int64, storedAmount int64) {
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

// directPayMoneyMatches compares the amount a gateway reports as paid with the
// amount the local order was created for.
func directPayMoneyMatches(expectedMoney float64, reportedMoney decimal.Decimal) bool {
	if !reportedMoney.IsPositive() {
		return false
	}
	return reportedMoney.Round(2).Equal(decimal.NewFromFloat(expectedMoney).Round(2))
}

func allowDirectPayUpstreamPoll(tradeNo string, now time.Time) bool {
	directPayPollMu.Lock()
	defer directPayPollMu.Unlock()
	if last, ok := directPayLastPolled[tradeNo]; ok && now.Sub(last) < directPayPollCooldown {
		return false
	}
	if len(directPayLastPolled) > 4096 {
		for k, v := range directPayLastPolled {
			if now.Sub(v) >= time.Minute {
				delete(directPayLastPolled, k)
			}
		}
	}
	directPayLastPolled[tradeNo] = now
	return true
}

func resetDirectPayPollThrottle() {
	directPayPollMu.Lock()
	clear(directPayLastPolled)
	directPayPollMu.Unlock()
}

func directPayCallbackURL(path string) string {
	callback := strings.TrimRight(strings.TrimSpace(service.GetCallbackAddress()), "/")
	if callback == "" {
		return ""
	}
	return callback + path
}

// directPayEndpointURL prefers the administrator's override over the address
// derived from the server address.
func directPayEndpointURL(customURL, fallback string) string {
	if custom := strings.TrimSpace(customURL); custom != "" {
		return custom
	}
	return fallback
}

func directPayWalletURL() string {
	if strings.TrimSpace(system_setting.ServerAddress) == "" {
		return ""
	}
	return paymentReturnPath("/wallet")
}

// directPayReturnURLWithTradeNo attaches the order's trade_no to the return URL
// so mobile browsers returning from Alipay WAP or WeChat H5 can resume polling.
func directPayReturnURLWithTradeNo(baseURL, tradeNo string) string {
	baseURL = strings.TrimSpace(baseURL)
	tradeNo = strings.TrimSpace(tradeNo)
	if baseURL == "" || tradeNo == "" {
		return baseURL
	}
	parsed, err := url.Parse(baseURL)
	if err != nil {
		return baseURL
	}
	q := parsed.Query()
	q.Set("direct_pay_trade_no", tradeNo)
	parsed.RawQuery = q.Encode()
	return parsed.String()
}

func directPayOrderExpiry(topUp *model.TopUp) time.Time {
	return time.Unix(topUp.CreateTime, 0).Add(directPayOrderTimeout)
}

// expireDirectPayOrder moves a still-pending order to expired; an order that
// was already fulfilled or expired concurrently keeps its state.
func expireDirectPayOrder(tradeNo, provider string) error {
	LockOrder(tradeNo)
	defer UnlockOrder(tradeNo)
	return model.UpdatePendingTopUpStatus(tradeNo, provider, common.TopUpStatusExpired)
}

func RequestDirectPayAmount(c *gin.Context) {
	if !requirePaymentCompliance(c) {
		return
	}
	if !isDirectPayTopUpEnabled() {
		paymentError(c, common.NewMessage("Payment information has not been configured by administrator"))
		return
	}
	var req AmountRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		paymentError(c, common.NewMessage("Invalid parameters"))
		return
	}
	quote, ok := quoteDirectPayTopUp(c, req.Amount, req.CnyAmount)
	if !ok {
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "success", "data": quote.money.StringFixed(2)})
}

func RequestDirectPayPay(c *gin.Context) {
	if !requirePaymentCompliance(c) {
		return
	}
	if !isDirectPayTopUpEnabled() {
		paymentError(c, common.NewMessage("Payment information has not been configured by administrator"))
		return
	}
	var req DirectPayRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		paymentError(c, common.NewMessage("Invalid parameters"))
		return
	}
	gateway, ok := resolveDirectPayGateway(req.PaymentMethod)
	if !ok {
		paymentError(c, common.NewMessage("Payment method does not exist"))
		return
	}
	notifyURL := gateway.notifyURL()
	if strings.TrimSpace(notifyURL) == "" {
		paymentError(c, common.NewMessage("Payment callback address is not configured. Set the server address or the gateway notify URL first."))
		return
	}
	quote, ok := quoteDirectPayTopUp(c, req.Amount, req.CnyAmount)
	if !ok {
		return
	}

	id := c.GetInt("id")
	now := time.Now()
	expiresAt := now.Add(directPayOrderTimeout)
	tradeNo := fmt.Sprintf("USR%dNO%s%d", id, common.GetRandomString(6), now.Unix())
	money, _ := quote.money.Float64()
	provider := gateway.provider()
	topUp := &model.TopUp{
		UserId:          id,
		Amount:          quote.storedAmount,
		ExactQuota:      quote.exactQuota,
		Money:           money,
		Currency:        "CNY",
		TradeNo:         tradeNo,
		PaymentMethod:   req.PaymentMethod,
		PaymentProvider: provider,
		CreateTime:      now.Unix(),
		Status:          common.TopUpStatusPending,
	}
	// The order row exists before the gateway is called, so a fast callback
	// always finds the order it belongs to.
	if err := topUp.Insert(); err != nil {
		logger.LogError(c.Request.Context(), common.LogText("Direct pay failed to persist top-up order provider=%s user_id=%d trade_no=%s error=%q", provider, id, tradeNo, err.Error()))
		paymentError(c, common.NewMessage("Failed to create order"))
		return
	}

	checkout, err := gateway.createOrder(c.Request.Context(), directPayOrder{
		TradeNo:   tradeNo,
		Subject:   quote.subject,
		Money:     quote.money,
		ExpiresAt: expiresAt,
		NotifyURL: notifyURL,
		ReturnURL: directPayReturnURLWithTradeNo(gateway.returnURL(), tradeNo),
		ClientIP:  c.ClientIP(),
		Mobile:    req.IsMobile,
	})
	if err != nil {
		logger.LogError(c.Request.Context(), common.LogText("Direct pay failed to start payment provider=%s user_id=%d trade_no=%s payment_method=%s amount=%d money=%s error=%q", provider, id, tradeNo, req.PaymentMethod, quote.storedAmount, quote.money.StringFixed(2), err.Error()))
		LockOrder(tradeNo)
		failed := model.UpdatePendingTopUpStatus(tradeNo, provider, common.TopUpStatusFailed)
		UnlockOrder(tradeNo)
		if failed != nil {
			logger.LogWarn(c.Request.Context(), common.LogText("Direct pay failed to mark unpaid order as failed trade_no=%s error=%q", tradeNo, failed.Error()))
		}
		paymentError(c, common.NewMessage("Failed to start payment"))
		return
	}

	logger.LogInfo(c.Request.Context(), common.LogText("Direct pay top-up order created provider=%s user_id=%d trade_no=%s payment_method=%s amount=%d money=%s", provider, id, tradeNo, req.PaymentMethod, quote.storedAmount, quote.money.StringFixed(2)))
	c.JSON(http.StatusOK, gin.H{
		"message": "success",
		"data": gin.H{
			"trade_no":       tradeNo,
			"qr_code":        checkout.QRCode,
			"pay_url":        checkout.PayURL,
			"amount":         quote.billableAmount,
			"money":          money,
			"payment_method": req.PaymentMethod,
			"status":         topUp.Status,
			"expires_at":     expiresAt.Format(time.RFC3339),
		},
	})
}

// directPaySubject is the order title the gateway shows; detail names what the
// order buys.
func directPaySubject(detail string) string {
	siteName := strings.TrimSpace(common.SystemName)
	if siteName == "" {
		siteName = "API"
	}
	subject := fmt.Sprintf("%s 余额充值 (%s)", siteName, detail)
	if subjectRunes := []rune(subject); len(subjectRunes) > 60 {
		subject = string(subjectRunes[:60])
	}
	return subject
}

// GetDirectPayOrderStatus reports an order to its owner. While the order is
// pending it also asks the gateway, so a missed callback still gets credited
// the next time the user looks at the order.
func GetDirectPayOrderStatus(c *gin.Context) {
	if !requirePaymentCompliance(c) {
		return
	}
	tradeNo := strings.TrimSpace(c.Param("trade_no"))
	if tradeNo == "" {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	if strings.HasPrefix(tradeNo, "SUBUSR") {
		GetSubscriptionDirectPayOrderStatus(c)
		return
	}
	topUp := model.GetTopUpByTradeNo(tradeNo)
	if topUp == nil || topUp.UserId != c.GetInt("id") {
		common.ApiErrorT(c, "Order not found")
		return
	}
	gateway, ok := directPayGatewayByProvider(topUp.PaymentProvider)
	if !ok {
		common.ApiErrorT(c, "Order not found")
		return
	}

	status := topUp.Status
	remoteStatus := ""
	if status == common.TopUpStatusPending && gateway.configured() && allowDirectPayUpstreamPoll(tradeNo, time.Now()) {
		remote, err := gateway.queryOrder(c.Request.Context(), tradeNo)
		if err != nil {
			logger.LogWarn(c.Request.Context(), common.LogText("Direct pay order query failed provider=%s trade_no=%s user_id=%d error=%q", gateway.provider(), tradeNo, topUp.UserId, err.Error()))
		} else {
			status = settlePolledDirectPayOrder(c, gateway, topUp, remote)
			remoteStatus = remote.Status
		}
	}

	common.ApiSuccess(c, gin.H{
		"trade_no":       topUp.TradeNo,
		"status":         status,
		"remote_status":  remoteStatus,
		"payment_method": topUp.PaymentMethod,
	})
}

// settlePolledDirectPayOrder applies a gateway query result to its local order
// and returns the local status to report.
func settlePolledDirectPayOrder(c *gin.Context, gateway directPayGateway, topUp *model.TopUp, remote directPayRemoteOrder) string {
	return settleDirectPayTopUp(c.Request.Context(), gateway, topUp, remote, c.ClientIP())
}

func settleDirectPayTopUp(ctx context.Context, gateway directPayGateway, topUp *model.TopUp, remote directPayRemoteOrder, callerIP string) string {
	switch remote.Status {
	case directPayRemotePaid:
		if !directPayMoneyMatches(topUp.Money, remote.PaidMoney) {
			logger.LogError(ctx, common.LogText("Direct pay polling amount mismatch provider=%s trade_no=%s user_id=%d expected=%.2f got=%s", gateway.provider(), topUp.TradeNo, topUp.UserId, topUp.Money, remote.PaidMoney.String()))
			return topUp.Status
		}
		LockOrder(topUp.TradeNo)
		alreadyDone, rechargeErr := model.RechargeDirectPay(topUp.TradeNo, gateway.provider(), callerIP)
		UnlockOrder(topUp.TradeNo)
		if rechargeErr != nil {
			logger.LogError(ctx, common.LogText("Direct pay polling fulfillment failed provider=%s trade_no=%s user_id=%d error=%q", gateway.provider(), topUp.TradeNo, topUp.UserId, rechargeErr.Error()))
			return directPayStoredStatus(topUp)
		}
		if !alreadyDone {
			logger.LogInfo(ctx, common.LogText("Direct pay top-up fulfilled via polling provider=%s trade_no=%s user_id=%d", gateway.provider(), topUp.TradeNo, topUp.UserId))
		}
		return common.TopUpStatusSuccess
	case directPayRemoteClosed:
		if err := expireDirectPayOrder(topUp.TradeNo, gateway.provider()); err != nil {
			return directPayStoredStatus(topUp)
		}
		return common.TopUpStatusExpired
	case directPayRemoteRefunded:
		// Refunded orders are normally settled by the refund webhook. Once the
		// payment window and grace period have elapsed without local credit,
		// expire the never-credited pending order so reconcile does not poll it forever.
		if time.Now().After(directPayOrderExpiry(topUp).Add(directPayCloseGracePeriod)) {
			if err := expireDirectPayOrder(topUp.TradeNo, gateway.provider()); err != nil {
				return directPayStoredStatus(topUp)
			}
			return common.TopUpStatusExpired
		}
		return topUp.Status
	}
	if !time.Now().After(directPayOrderExpiry(topUp).Add(directPayCloseGracePeriod)) {
		return topUp.Status
	}
	// The order can no longer be paid. Release it at the gateway first so an
	// order paid in its last seconds is found by the next poll, not discarded.
	if err := gateway.closeOrder(ctx, topUp.TradeNo); err != nil && !errors.Is(err, errDirectPayOrderNotCreated) {
		logger.LogWarn(ctx, common.LogText("Direct pay failed to close expired order provider=%s trade_no=%s error=%q", gateway.provider(), topUp.TradeNo, err.Error()))
		return topUp.Status
	}
	if err := expireDirectPayOrder(topUp.TradeNo, gateway.provider()); err != nil {
		return directPayStoredStatus(topUp)
	}
	return common.TopUpStatusExpired
}

// settleDirectPaySubscriptionOrder is the subscription counterpart of
// settleDirectPayTopUp. It shares the gateway query contract but settles a
// SubscriptionOrder through CompleteSubscriptionOrder.
func settleDirectPaySubscriptionOrder(ctx context.Context, gateway directPayGateway, order *model.SubscriptionOrder, remote directPayRemoteOrder, callerIP string) string {
	switch remote.Status {
	case directPayRemotePaid:
		if !directPayMoneyMatches(order.Money, remote.PaidMoney) {
			logger.LogError(ctx, common.LogText("Direct pay subscription amount mismatch provider=%s trade_no=%s user_id=%d expected=%.2f got=%s", gateway.provider(), order.TradeNo, order.UserId, order.Money, remote.PaidMoney.String()))
			return order.Status
		}
		payload := common.GetJsonString(map[string]any{
			"provider":       gateway.provider(),
			"paid_money":     remote.PaidMoney.String(),
			"transaction_id": remote.TransactionID,
			"paid_at":        remote.PaidAt,
		})
		LockOrder(order.TradeNo)
		err := model.CompleteSubscriptionOrder(order.TradeNo, payload, gateway.provider(), "")
		UnlockOrder(order.TradeNo)
		if err != nil {
			logger.LogError(ctx, common.LogText("Direct pay subscription fulfillment failed provider=%s trade_no=%s user_id=%d error=%q", gateway.provider(), order.TradeNo, order.UserId, err.Error()))
			return directPayStoredSubscriptionStatus(order)
		}
		return directPayStoredSubscriptionStatus(order)
	case directPayRemoteClosed:
		// A callback may have settled the order while the query was in flight.
		if err := expireDirectPaySubscriptionOrder(order.TradeNo, gateway.provider()); err != nil {
			logger.LogWarn(ctx, common.LogText("Direct pay failed to expire closed subscription trade_no=%s error=%q", order.TradeNo, err.Error()))
		}
		return directPayStoredSubscriptionStatus(order)
	case directPayRemoteRefunded:
		if time.Now().After(time.Unix(order.CreateTime, 0).Add(directPayOrderTimeout + directPayCloseGracePeriod)) {
			if err := expireDirectPaySubscriptionOrder(order.TradeNo, gateway.provider()); err != nil {
				return directPayStoredSubscriptionStatus(order)
			}
			return common.TopUpStatusExpired
		}
		return order.Status
	}
	if !time.Now().After(time.Unix(order.CreateTime, 0).Add(directPayOrderTimeout + directPayCloseGracePeriod)) {
		return order.Status
	}
	if err := gateway.closeOrder(ctx, order.TradeNo); err != nil && !errors.Is(err, errDirectPayOrderNotCreated) {
		logger.LogWarn(ctx, common.LogText("Direct pay failed to close expired subscription provider=%s trade_no=%s error=%q", gateway.provider(), order.TradeNo, err.Error()))
		return order.Status
	}
	if err := expireDirectPaySubscriptionOrder(order.TradeNo, gateway.provider()); err != nil {
		return directPayStoredSubscriptionStatus(order)
	}
	return common.TopUpStatusExpired
}

func expireDirectPaySubscriptionOrder(tradeNo, provider string) error {
	LockOrder(tradeNo)
	defer UnlockOrder(tradeNo)
	return model.ExpireSubscriptionOrder(tradeNo, provider)
}

func directPayStoredSubscriptionStatus(order *model.SubscriptionOrder) string {
	if refreshed := model.GetSubscriptionOrderByTradeNo(order.TradeNo); refreshed != nil {
		return refreshed.Status
	}
	return order.Status
}

// directPayStoredStatus re-reads an order whose settlement lost a race with
// another callback.
func directPayStoredStatus(topUp *model.TopUp) string {
	if refreshed := model.GetTopUpByTradeNo(topUp.TradeNo); refreshed != nil {
		return refreshed.Status
	}
	return topUp.Status
}

// applyGatewayRefundNotification applies a refund reported by any gateway and
// notifies the order owner. cumulative marks a report that carries the total
// refunded amount so far. It reports false when the gateway should retry.
func alertRefundShortfall(source, tradeNo string, userId, deducted, shortfall int) {
	if shortfall <= 0 {
		return
	}
	common.SysError(common.LogText("Refund shortfall source=%s trade_no=%s user_id=%d deducted=%d shortfall=%d", source, tradeNo, userId, deducted, shortfall))
	service.NotifyInvoiceAdmins(func(_ string) (string, string) {
		return "Action required: refund exceeded available wallet balance", fmt.Sprintf(
			"Refund (%s) on order %s for user %d deducted %s with an uncollected shortfall of %s. Review account balance and active holds.",
			html.EscapeString(source), html.EscapeString(tradeNo), userId, logger.FormatQuota(deducted), logger.FormatQuota(shortfall),
		)
	})
}

func applyGatewayRefundNotification(ctx context.Context, provider, tradeNo, refundNo string, refundMoney decimal.Decimal, cumulative bool, reason string) bool {
	if !refundMoney.IsPositive() {
		return true
	}
	LockOrder(tradeNo)
	defer UnlockOrder(tradeNo)
	var (
		result *model.GatewayRefundResult
		err    error
	)
	if cumulative {
		result, err = model.ApplyGatewayCumulativeRefund(tradeNo, provider, refundNo, refundMoney, reason)
	} else {
		result, err = model.ApplyGatewayRefund(tradeNo, provider, refundNo, refundMoney, reason)
	}
	if err != nil {
		switch {
		case errors.Is(err, model.ErrTopUpNotFound), errors.Is(err, model.ErrPaymentMethodMismatch), errors.Is(err, model.ErrTopUpStatusInvalid):
			logger.LogWarn(ctx, common.LogText("Gateway refund notification skipped provider=%s trade_no=%s refund_no=%s error=%q", provider, tradeNo, refundNo, err.Error()))
			return true
		default:
			logger.LogError(ctx, common.LogText("Gateway refund failed provider=%s trade_no=%s refund_no=%s error=%q", provider, tradeNo, refundNo, err.Error()))
			return false
		}
	}
	if result.Applied && result.UserId > 0 {
		notifyTopUpRefunded(ctx, result.UserId, result.Deducted, result.Shortfall, reason)
		alertUncoveredInvoicesAfterRefund(result.UserId, tradeNo, result.Currency)
		alertRefundShortfall(provider, tradeNo, result.UserId, result.Deducted, result.Shortfall)
	} else if result.AlreadyRefunded {
		logger.LogInfo(ctx, common.LogText("Gateway duplicate refund notification ignored provider=%s trade_no=%s refund_no=%s", provider, tradeNo, refundNo))
	}
	return true
}

// applyGatewaySubscriptionRefundNotification applies a gateway refund for a
// SubscriptionOrder, revoking the active subscription on full refund and
// notifying the user asynchronously.
func applyGatewaySubscriptionRefundNotification(ctx context.Context, provider, tradeNo, refundNo string, refundMoney decimal.Decimal, cumulative bool, reason string) bool {
	if !refundMoney.IsPositive() {
		return true
	}
	LockOrder(tradeNo)
	defer UnlockOrder(tradeNo)
	result, err := model.ApplyGatewaySubscriptionRefund(tradeNo, provider, refundNo, refundMoney, cumulative, reason)
	if err != nil {
		switch {
		case errors.Is(err, model.ErrSubscriptionOrderNotFound), errors.Is(err, model.ErrPaymentMethodMismatch), errors.Is(err, model.ErrSubscriptionOrderStatusInvalid):
			logger.LogWarn(ctx, common.LogText("Gateway subscription refund notification skipped provider=%s trade_no=%s refund_no=%s error=%q", provider, tradeNo, refundNo, err.Error()))
			return true
		default:
			logger.LogError(ctx, common.LogText("Gateway subscription refund failed provider=%s trade_no=%s refund_no=%s error=%q", provider, tradeNo, refundNo, err.Error()))
			return false
		}
	}
	if result.Applied && result.UserId > 0 {
		if result.SubscriptionRevoked {
			notifySubscriptionRefunded(result.UserId, tradeNo, reason)
		}
		alertUncoveredInvoicesAfterRefund(result.UserId, tradeNo, result.Currency)
	} else if result.AlreadyRefunded {
		logger.LogInfo(ctx, common.LogText("Gateway duplicate subscription refund notification ignored provider=%s trade_no=%s refund_no=%s", provider, tradeNo, refundNo))
	}
	return true
}

// alertUncoveredInvoicesAfterRefund checks whether a gateway refund caused a
// user's already-issued invoices to exceed their remaining net paid amount and
// immediately alerts finance operators to void/red-flush affected invoices.
func alertUncoveredInvoicesAfterRefund(userId int, tradeNo, currency string) {
	uncovered, totalPaid, issuedAmount, err := model.HasUncoveredIssuedInvoices(userId, currency)
	if err != nil || !uncovered {
		return
	}
	service.NotifyInvoiceAdmins(func(_ string) (string, string) {
		return "Action required: refund undercuts issued invoices", fmt.Sprintf(
			"Refund on order %s for user %d reduced net paid %s total to %.2f, which is below issued invoices (%.2f). Please review and void/red-flush affected invoices.",
			html.EscapeString(tradeNo), userId, html.EscapeString(currency), totalPaid, issuedAmount,
		)
	})
}

// notifyTopUpRefunded tells a user asynchronously that quota was taken back for
// a refund, so slow SMTP or user webhooks never delay payment gateway callbacks.
func notifyTopUpRefunded(_ context.Context, userId, deducted, shortfall int, reason string) {
	user, err := model.GetUserById(userId, false)
	if err != nil || user == nil {
		return
	}
	userSetting, _ := model.GetUserSetting(user.Id, false)
	if strings.TrimSpace(user.Email) == "" && strings.TrimSpace(userSetting.NotificationEmail) == "" && strings.TrimSpace(userSetting.WebhookUrl) == "" && strings.TrimSpace(userSetting.BarkUrl) == "" && strings.TrimSpace(userSetting.GotifyUrl) == "" {
		return
	}
	content := fmt.Sprintf(
		"A top-up order was refunded. Deducted quota: %s, shortfall: %s. Reason: %s",
		logger.FormatQuota(deducted), logger.FormatQuota(shortfall), html.EscapeString(reason),
	)
	uid, email := user.Id, user.Email
	gopool.Go(func() {
		if notifyErr := service.NotifyUser(uid, email, userSetting, dto.NewNotify(dto.NotifyTypeTopUpRefunded, "Top-up refunded", content, nil)); notifyErr != nil {
			common.SysLog(common.LogText("failed to notify user %d about top-up refund: %s", uid, notifyErr.Error()))
		}
	})
}

func notifySubscriptionRefunded(userId int, tradeNo, reason string) {
	user, err := model.GetUserById(userId, false)
	if err != nil || user == nil {
		return
	}
	userSetting, _ := model.GetUserSetting(user.Id, false)
	if strings.TrimSpace(user.Email) == "" && strings.TrimSpace(userSetting.NotificationEmail) == "" && strings.TrimSpace(userSetting.WebhookUrl) == "" && strings.TrimSpace(userSetting.BarkUrl) == "" && strings.TrimSpace(userSetting.GotifyUrl) == "" {
		return
	}
	content := fmt.Sprintf(
		"Subscription order %s was refunded and the associated subscription has been cancelled. Reason: %s",
		html.EscapeString(tradeNo), html.EscapeString(reason),
	)
	uid, email := user.Id, user.Email
	gopool.Go(func() {
		if notifyErr := service.NotifyUser(uid, email, userSetting, dto.NewNotify(dto.NotifyTypeTopUpRefunded, "Subscription refunded", content, nil)); notifyErr != nil {
			common.SysLog(common.LogText("failed to notify user %d about subscription refund: %s", uid, notifyErr.Error()))
		}
	})
}

// creditDirectPayOrder fulfills a signature-verified payment notification. It
// returns false when the notification must be rejected, which leaves the
// attempt visible in the logs and makes the gateway retry.
func creditDirectPayOrder(c *gin.Context, provider, tradeNo string, paidMoney decimal.Decimal, transactionID string) bool {
	if strings.HasPrefix(tradeNo, "SUBUSR") {
		return creditDirectSubscriptionOrder(c, provider, tradeNo, paidMoney, transactionID)
	}

	LockOrder(tradeNo)
	defer UnlockOrder(tradeNo)

	topUp := model.GetTopUpByTradeNo(tradeNo)
	if topUp == nil {
		logger.LogWarn(c.Request.Context(), common.LogText("Direct pay webhook order not found provider=%s trade_no=%s client_ip=%s", provider, tradeNo, c.ClientIP()))
		return false
	}
	if topUp.PaymentProvider != provider {
		logger.LogWarn(c.Request.Context(), common.LogText("Direct pay webhook provider mismatch provider=%s trade_no=%s order_provider=%s client_ip=%s", provider, tradeNo, topUp.PaymentProvider, c.ClientIP()))
		return false
	}
	if topUp.Status == common.TopUpStatusRefunded {
		// A refunded order is terminal. Acknowledge a late payment notification
		// instead of making the gateway retry it forever.
		logger.LogInfo(c.Request.Context(), common.LogText("Direct pay webhook ignored for refunded order provider=%s trade_no=%s client_ip=%s", provider, tradeNo, c.ClientIP()))
		return true
	}
	if topUp.Status != common.TopUpStatusSuccess && !directPayMoneyMatches(topUp.Money, paidMoney) {
		logger.LogError(c.Request.Context(), common.LogText("Direct pay webhook amount mismatch provider=%s trade_no=%s expected=%.2f got=%s client_ip=%s", provider, tradeNo, topUp.Money, paidMoney.String(), c.ClientIP()))
		return false
	}

	alreadyDone, err := model.RechargeDirectPay(tradeNo, provider, c.ClientIP())
	if err != nil {
		logger.LogError(c.Request.Context(), common.LogText("Direct pay webhook fulfillment failed provider=%s trade_no=%s client_ip=%s error=%q", provider, tradeNo, c.ClientIP(), err.Error()))
		return false
	}
	if alreadyDone {
		logger.LogInfo(c.Request.Context(), common.LogText("Direct pay duplicate webhook ignored provider=%s trade_no=%s client_ip=%s", provider, tradeNo, c.ClientIP()))
	} else {
		logger.LogInfo(c.Request.Context(), common.LogText("Direct pay webhook top-up succeeded provider=%s trade_no=%s transaction_id=%s client_ip=%s", provider, tradeNo, transactionID, c.ClientIP()))
	}
	return true
}

// creditDirectSubscriptionOrder settles a subscription order from the same
// signed Alipay/WeChat notification used for wallet top-ups.
func creditDirectSubscriptionOrder(c *gin.Context, provider, tradeNo string, paidMoney decimal.Decimal, transactionID string) bool {
	LockOrder(tradeNo)
	defer UnlockOrder(tradeNo)

	order := model.GetSubscriptionOrderByTradeNo(tradeNo)
	if order == nil {
		logger.LogWarn(c.Request.Context(), common.LogText("Direct pay subscription webhook order not found provider=%s trade_no=%s client_ip=%s", provider, tradeNo, c.ClientIP()))
		return false
	}
	if order.PaymentProvider != provider {
		logger.LogWarn(c.Request.Context(), common.LogText("Direct pay subscription webhook provider mismatch provider=%s trade_no=%s order_provider=%s client_ip=%s", provider, tradeNo, order.PaymentProvider, c.ClientIP()))
		return false
	}
	if order.Status == common.TopUpStatusRefunded {
		logger.LogInfo(c.Request.Context(), common.LogText("Direct pay subscription webhook ignored for refunded order provider=%s trade_no=%s client_ip=%s", provider, tradeNo, c.ClientIP()))
		return true
	}
	if order.Status != common.TopUpStatusSuccess && !directPayMoneyMatches(order.Money, paidMoney) {
		logger.LogError(c.Request.Context(), common.LogText("Direct pay subscription webhook amount mismatch provider=%s trade_no=%s expected=%.2f got=%s client_ip=%s", provider, tradeNo, order.Money, paidMoney.String(), c.ClientIP()))
		return false
	}

	payload := common.GetJsonString(map[string]any{
		"provider":       provider,
		"paid_money":     paidMoney.String(),
		"transaction_id": transactionID,
	})
	if err := model.CompleteSubscriptionOrder(tradeNo, payload, provider, ""); err != nil {
		logger.LogError(c.Request.Context(), common.LogText("Direct pay subscription webhook fulfillment failed provider=%s trade_no=%s client_ip=%s error=%q", provider, tradeNo, c.ClientIP(), err.Error()))
		return false
	}
	logger.LogInfo(c.Request.Context(), common.LogText("Direct pay subscription webhook succeeded provider=%s trade_no=%s transaction_id=%s client_ip=%s", provider, tradeNo, transactionID, c.ClientIP()))
	return true
}
