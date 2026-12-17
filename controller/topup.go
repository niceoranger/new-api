package controller

import (
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"

	"github.com/Calcium-Ion/go-epay/epay"
	"github.com/gin-gonic/gin"
	"github.com/samber/lo"
	"github.com/shopspring/decimal"
)

func GetTopUpInfo(c *gin.Context) {
	complianceConfirmed := operation_setting.IsPaymentComplianceConfirmed()
	ps := operation_setting.SnapshotPaymentSetting()

	// 获取支付方式（仅当易支付已启用时才纳入 Epay 支付方式，避免与官方直连的支付宝/微信支付重复展示）
	payMethods := make([]map[string]string, 0, len(operation_setting.PayMethods)+4)
	if isEpayTopUpEnabled() {
		payMethods = append(payMethods, operation_setting.PayMethods...)
	}

	// 如果启用了官方直连通道，按配置添加支付宝/微信支付方式
	enableDirectPay := isDirectPayTopUpEnabled()
	if enableDirectPay {
		directPayMin := strconv.Itoa(max(ps.DirectPayMinTopUp, 1))
		if isAlipayDirectTopUpEnabled() {
			payMethods = append(payMethods, map[string]string{
				"name":      "支付宝",
				"icon":      "SiAlipay",
				"type":      model.PaymentMethodAlipayDirect,
				"min_topup": directPayMin,
			})
		}
		if isWechatPayDirectTopUpEnabled() {
			payMethods = append(payMethods, map[string]string{
				"name":      "微信支付",
				"icon":      "SiWechat",
				"type":      model.PaymentMethodWxpayDirect,
				"min_topup": directPayMin,
			})
		}
	}

	// 如果启用了 Stripe 支付，添加到支付方法列表
	if isStripeTopUpEnabled() {
		// 检查是否已经包含 Stripe
		hasStripe := false
		for _, method := range payMethods {
			if method["type"] == "stripe" {
				hasStripe = true
				break
			}
		}

		if !hasStripe {
			stripeMethod := map[string]string{
				"name":      "Stripe",
				"type":      "stripe",
				"color":     "#635BFF",
				"min_topup": strconv.Itoa(setting.StripeMinTopUp),
			}
			payMethods = append(payMethods, stripeMethod)
		}
	}

	// Waffo Pancake is displayed above the standard Waffo gateway.
	enableWaffoPancake := isWaffoPancakeTopUpEnabled()
	if enableWaffoPancake {
		hasWaffoPancake := false
		for _, method := range payMethods {
			if method["type"] == model.PaymentMethodWaffoPancake {
				hasWaffoPancake = true
				break
			}
		}

		if !hasWaffoPancake {
			payMethods = append(payMethods, map[string]string{
				"name":      "Waffo Pancake",
				"type":      model.PaymentMethodWaffoPancake,
				"color":     "#F97316",
				"min_topup": strconv.Itoa(setting.WaffoPancakeMinTopUp),
			})
		}
	}

	// 如果启用了 Waffo 支付，添加到支付方法列表
	enableWaffo := isWaffoTopUpEnabled()
	if enableWaffo {
		hasWaffo := false
		for _, method := range payMethods {
			if method["type"] == model.PaymentMethodWaffo {
				hasWaffo = true
				break
			}
		}

		if !hasWaffo {
			waffoMethod := map[string]string{
				"name":      "Waffo (Global Payment)",
				"type":      model.PaymentMethodWaffo,
				"color":     "#3B82F6",
				"min_topup": strconv.Itoa(setting.WaffoMinTopUp),
			}
			payMethods = append(payMethods, waffoMethod)
		}
	}

	data := gin.H{
		"enable_online_topup":              isEpayTopUpEnabled(),
		"enable_direct_pay_topup":          enableDirectPay,
		"enable_stripe_topup":              isStripeTopUpEnabled(),
		"enable_creem_topup":               isCreemTopUpEnabled(),
		"enable_waffo_topup":               enableWaffo,
		"enable_waffo_pancake_topup":       enableWaffoPancake,
		"enable_redemption":                complianceConfirmed,
		"payment_compliance_confirmed":     complianceConfirmed,
		"payment_compliance_terms_version": operation_setting.CurrentComplianceTermsVersion,
		"waffo_pay_methods": func() any {
			if enableWaffo {
				return setting.GetWaffoPayMethods()
			}
			return nil
		}(),
		"creem_products":          setting.CreemProducts,
		"pay_methods":             payMethods,
		"min_topup":               operation_setting.MinTopUp,
		"direct_pay_min_topup":    max(ps.DirectPayMinTopUp, 1),
		"stripe_min_topup":        setting.StripeMinTopUp,
		"waffo_min_topup":         setting.WaffoMinTopUp,
		"waffo_pancake_min_topup": setting.WaffoPancakeMinTopUp,
		"amount_options":          ps.AmountOptions,
		"discount":                ps.AmountDiscount,
		// The unit of top-up amounts for the CNY gateways: CNY on a console
		// that shows money in CNY, the display unit otherwise (whole units, or
		// tokens in token mode).
		"amount_unit": operation_setting.GetQuotaDisplayType(),
		"topup_link":  common.TopUpLink,
	}
	common.ApiSuccess(c, data)
}

// EpayRequest creates an Epay order. A console that shows money in CNY sends
// cny_amount instead of amount.
type EpayRequest struct {
	Amount        int64      `json:"amount"`
	CnyAmount     *cnyAmount `json:"cny_amount"`
	PaymentMethod string     `json:"payment_method"`
}

// AmountRequest is the quote request of the top-up gateways.
type AmountRequest struct {
	Amount    int64      `json:"amount"`
	CnyAmount *cnyAmount `json:"cny_amount"`
}

// cnyAmountPattern is the JSON number a CNY-priced top-up may send: unsigned,
// at most 13 integer digits and at most two decimals.
var cnyAmountPattern = regexp.MustCompile(`^[0-9]{1,13}(\.[0-9]{1,2})?$`)

// cnyAmount is the CNY a top-up adds to the wallet before the top-up group
// ratio and the preset discount apply.
type cnyAmount decimal.Decimal

func (amount *cnyAmount) UnmarshalJSON(data []byte) error {
	if !cnyAmountPattern.Match(data) {
		return errors.New("cny_amount must be a number with at most two decimals")
	}
	value, err := decimal.NewFromString(string(data))
	if err != nil {
		return err
	}
	*amount = cnyAmount(value)
	return nil
}

// isCnyPriced reports whether top-up amounts are the CNY to add to the wallet
// instead of whole units, which is the case on a console that shows money in CNY.
func isCnyPriced() bool {
	return operation_setting.GetQuotaDisplayType() == operation_setting.QuotaDisplayTypeCNY
}

// cnyTopUpQuote is a validated top-up request priced in CNY.
type cnyTopUpQuote struct {
	// amount is what the order row records as its unit amount: the units the
	// request buys, rounded to a whole number and never below one
	amount int64
	// exactQuota is the quota the order credits
	exactQuota int
	// money is the CNY the gateway collects, before rounding
	money decimal.Decimal
}

// quoteCnyTopUp validates a request priced in CNY and prices it for a CNY
// gateway. It answers the request itself and reports false when rejected.
//
// The request buys amount / Price units at the unchanged price of a unit, so a
// yuan buys exactly what it buys with whole-unit top-ups; the part of a unit
// that is not credited is the remainder of that division. The gateway collects
// amount × top-up group ratio × preset discount.
func quoteCnyTopUp(c *gin.Context, amount decimal.Decimal, minAmount int64) (cnyTopUpQuote, bool) {
	price := decimal.NewFromFloat(operation_setting.Price)
	if !price.IsPositive() {
		paymentError(c, common.NewMessage("Payment information has not been configured by administrator"))
		return cnyTopUpQuote{}, false
	}
	if amount.LessThan(decimal.NewFromInt(minAmount)) {
		paymentError(c, common.NewMessage("Top-up amount cannot be less than {{min}}", map[string]any{"min": minAmount}))
		return cnyTopUpQuote{}, false
	}
	// QuoRem with no decimals is an exact floor division for a positive amount.
	quota, _ := amount.Mul(decimal.NewFromFloat(common.QuotaPerUnit)).QuoRem(price, 0)
	if rejectInvalidCreditedQuota(c, c.GetInt("id"), quota) {
		return cnyTopUpQuote{}, false
	}
	group, err := model.GetUserGroup(c.GetInt("id"), true)
	if err != nil {
		paymentError(c, common.NewMessage("Failed to get the user group"))
		return cnyTopUpQuote{}, false
	}
	units := amount.Div(price)
	return cnyTopUpQuote{
		amount:     max(units.Round(0).IntPart(), 1),
		exactQuota: int(quota.IntPart()),
		money:      amount.Mul(topUpChargeMultiplier(group, amount)),
	}, true
}

// topUpChargeMultiplier is what a gateway charges on top of the unit price: the
// top-up group ratio, 1 for a group without one, times the preset discount of
// the requested amount. Only a whole amount matches a preset.
func topUpChargeMultiplier(group string, amount decimal.Decimal) decimal.Decimal {
	topupGroupRatio := common.GetTopupGroupRatio(group)
	if topupGroupRatio == 0 {
		topupGroupRatio = 1
	}
	multiplier := decimal.NewFromFloat(topupGroupRatio)
	if amount.IsInteger() {
		if discount, ok := operation_setting.SnapshotPaymentSetting().AmountDiscount[int(amount.IntPart())]; ok && discount > 0 {
			multiplier = multiplier.Mul(decimal.NewFromFloat(discount))
		}
	}
	return multiplier
}

func GetEpayClient() *epay.Client {
	if operation_setting.PayAddress == "" || operation_setting.EpayId == "" {
		return nil
	}
	config := &epay.Config{
		PartnerID: operation_setting.EpayId,
		Key:       operation_setting.EpayKey,
	}
	if paymentSetting := operation_setting.SnapshotPaymentSetting(); paymentSetting.EpaySignType == operation_setting.EpaySignTypeRSA {
		config.SignType = epay.SignTypeRSA
		config.MerchantPrivateKey = paymentSetting.EpayMerchantPrivateKey
		config.PlatformPublicKey = paymentSetting.EpayPlatformPublicKey
	} else if operation_setting.EpayKey == "" {
		return nil
	}
	withUrl, err := epay.NewClient(config, operation_setting.PayAddress)
	if err != nil {
		return nil
	}
	return withUrl
}

func epayCallbackPartnerMatches(client *epay.Client, params map[string]string) bool {
	if client == nil || client.Config == nil {
		return false
	}
	if !strings.EqualFold(client.Config.SignType, epay.SignTypeRSA) {
		return true
	}
	expectedPID := client.Config.PartnerID
	if strings.TrimSpace(expectedPID) == "" {
		return false
	}
	return params["pid"] == expectedPID
}

// epayPaidAmountMatches compares the money a callback reports with the amount
// the order was created for. Epay echoes the money it was asked to collect.
func epayPaidAmountMatches(expectedMoney float64, money string) bool {
	reported, err := decimal.NewFromString(strings.TrimSpace(money))
	if err != nil || !reported.IsPositive() {
		return false
	}
	return reported.Round(2).Equal(decimal.NewFromFloat(expectedMoney).Round(2))
}

func getPayMoney(amount int64, group string) float64 {
	dAmount := decimal.NewFromInt(amount)
	// 充值金额以“展示类型”为准：
	// - USD/CNY: amount 为单位额度；TOKENS: 前端传 tokens，需要换成 USD 金额
	// 按人民币计价的请求（isCnyPriced）不走这里，见 quoteCnyTopUp。
	if operation_setting.GetQuotaDisplayType() == operation_setting.QuotaDisplayTypeTokens {
		dQuotaPerUnit := decimal.NewFromFloat(common.QuotaPerUnit)
		dAmount = dAmount.Div(dQuotaPerUnit)
	}

	dPrice := decimal.NewFromFloat(operation_setting.Price)
	// In CNY display mode, AmountDiscount keys are denominated in CNY yuan
	// (applied in quoteCnyTopUp). Do not apply those yuan-keyed discounts to a
	// legacy unit-denominated `amount`, or discounts would be amplified by Price.
	multiplier := decimal.NewFromFloat(1)
	if topupGroupRatio := common.GetTopupGroupRatio(group); topupGroupRatio != 0 {
		multiplier = decimal.NewFromFloat(topupGroupRatio)
	}
	if !isCnyPriced() {
		multiplier = topUpChargeMultiplier(group, decimal.NewFromInt(amount))
	}
	payMoney := dAmount.Mul(dPrice).Mul(multiplier)

	return payMoney.InexactFloat64()
}

func getMinTopup() int64 {
	minTopup := operation_setting.MinTopUp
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

func getTopUpQuota(amount int64) (int, error) {
	quota := decimal.NewFromInt(amount)
	if operation_setting.GetQuotaDisplayType() == operation_setting.QuotaDisplayTypeTokens {
		quotaPerUnit := decimal.NewFromFloat(common.QuotaPerUnit)
		quota = decimal.NewFromInt(quota.Div(quotaPerUnit).IntPart()).Mul(quotaPerUnit)
	} else {
		quota = quota.Mul(decimal.NewFromFloat(common.QuotaPerUnit))
	}
	return common.WalletQuotaFromDecimalStrict(quota)
}

func getMaxTopUpAmount() int64 {
	if common.QuotaPerUnit <= 0 {
		return 0
	}
	quotaPerUnit := decimal.NewFromFloat(common.QuotaPerUnit)
	maxStoredAmount := decimal.NewFromInt(common.MaxWalletQuota).
		Div(quotaPerUnit).
		Floor()
	if operation_setting.GetQuotaDisplayType() == operation_setting.QuotaDisplayTypeTokens {
		return maxStoredAmount.Add(decimal.NewFromInt(1)).
			Mul(quotaPerUnit).
			Ceil().
			Sub(decimal.NewFromInt(1)).
			IntPart()
	}
	return maxStoredAmount.IntPart()
}

func validateCreditedQuota(quota decimal.Decimal) (int, error) {
	value, err := common.WalletQuotaFromDecimalStrict(quota)
	if err != nil {
		return 0, common.NewMessage("Top-up quota exceeds the range the system can represent")
	}
	if value <= 0 {
		return 0, common.NewMessage("Top-up quota must be greater than 0")
	}
	return value, nil
}

func validateTopUpQuota(amount int64) (int, error) {
	quota, err := getTopUpQuota(amount)
	if err == nil && quota > 0 {
		return quota, nil
	}
	maxAmount := getMaxTopUpAmount()
	if maxAmount > 0 && amount > maxAmount {
		return 0, common.NewMessage("Top-up amount cannot exceed {{max}}", map[string]any{"max": maxAmount})
	}
	return 0, common.NewMessage("Invalid top-up amount")
}

// paymentError answers payment endpoints in their {"message": "error",
// "data": text} shape. When err is or wraps a *common.Message, the response
// also carries message_key and message_params for the web console.
func paymentError(c *gin.Context, err error) {
	body := gin.H{"message": "error", "data": err.Error()}
	var message *common.Message
	if errors.As(err, &message) {
		maps.Copy(body, message.Fields())
	}
	c.JSON(http.StatusOK, body)
}

func rejectInvalidCreditedQuota(c *gin.Context, userId int, quota decimal.Decimal) bool {
	creditedQuota, err := validateCreditedQuota(quota)
	if err == nil {
		err = model.ValidateTopUpQuotaCapacity(userId, creditedQuota)
	}
	if err != nil {
		paymentError(c, err)
		return true
	}
	return false
}

func rejectInvalidTopUpQuota(c *gin.Context, userId int, amount int64) bool {
	creditedQuota, err := validateTopUpQuota(amount)
	if err == nil {
		err = model.ValidateTopUpQuotaCapacity(userId, creditedQuota)
	}
	if err != nil {
		paymentError(c, err)
		return true
	}
	return false
}

func RequestEpay(c *gin.Context) {
	if !requirePaymentCompliance(c) {
		return
	}
	// The webhook only settles orders while Epay is configured, so an order
	// created now must already be one that a later callback can fulfil.
	if !isEpayTopUpEnabled() {
		paymentError(c, common.NewMessage("Payment information has not been configured by administrator"))
		return
	}
	var req EpayRequest
	err := c.ShouldBindJSON(&req)
	if err != nil {
		paymentError(c, common.NewMessage("Invalid parameters"))
		return
	}
	id := c.GetInt("id")

	// orderAmount is what the order row records as its unit amount and
	// exactQuota is set only for a request priced in CNY.
	var orderAmount int64
	var exactQuota *int
	var payMoney decimal.Decimal
	orderName := fmt.Sprintf("TUC%d", req.Amount)
	if req.CnyAmount != nil {
		if !isCnyPriced() {
			paymentError(c, common.NewMessage("Invalid parameters"))
			return
		}
		amount := decimal.Decimal(*req.CnyAmount)
		quote, ok := quoteCnyTopUp(c, amount, int64(operation_setting.MinTopUp))
		if !ok {
			return
		}
		orderAmount, exactQuota, payMoney = quote.amount, &quote.exactQuota, quote.money
		orderName = fmt.Sprintf("TUC%s", amount.StringFixed(2))
	} else {
		if req.Amount < getMinTopup() {
			paymentError(c, common.NewMessage("Top-up amount cannot be less than {{min}}", map[string]any{"min": getMinTopup()}))
			return
		}
		if rejectInvalidTopUpQuota(c, id, req.Amount) {
			return
		}

		group, err := model.GetUserGroup(id, true)
		if err != nil {
			paymentError(c, common.NewMessage("Failed to get the user group"))
			return
		}
		orderAmount, payMoney = req.Amount, decimal.NewFromFloat(getPayMoney(req.Amount, group))
	}
	roundedMoney := payMoney.Round(2)
	if roundedMoney.LessThan(decimal.NewFromFloat(0.01)) {
		paymentError(c, common.NewMessage("Payment amount is too low"))
		return
	}
	payMoneyFloat, _ := roundedMoney.Float64()

	if !operation_setting.ContainsPayMethod(req.PaymentMethod) {
		paymentError(c, common.NewMessage("Payment method does not exist"))
		return
	}

	callBackAddress := service.GetCallbackAddress()
	returnUrl, _ := url.Parse(paymentReturnPath("/usage-logs"))
	notifyUrl, _ := url.Parse(callBackAddress + "/api/user/epay/notify")
	tradeNo := fmt.Sprintf("%s%d", common.GetRandomString(6), time.Now().Unix())
	tradeNo = fmt.Sprintf("USR%dNO%s", id, tradeNo)
	client := GetEpayClient()
	if client == nil {
		paymentError(c, common.NewMessage("Payment information has not been configured by administrator"))
		return
	}
	uri, params, err := client.Purchase(&epay.PurchaseArgs{
		Type:           req.PaymentMethod,
		ServiceTradeNo: tradeNo,
		Name:           orderName,
		Money:          roundedMoney.StringFixed(2),
		Device:         epay.PC,
		NotifyUrl:      notifyUrl,
		ReturnUrl:      returnUrl,
	})
	if err != nil {
		logger.LogError(c.Request.Context(), common.LogText("Epay failed to start payment user_id=%d trade_no=%s payment_method=%s amount=%d error=%q", id, tradeNo, req.PaymentMethod, orderAmount, err.Error()))
		paymentError(c, common.NewMessage("Failed to start payment"))
		return
	}
	amount := orderAmount
	if operation_setting.GetQuotaDisplayType() == operation_setting.QuotaDisplayTypeTokens {
		dAmount := decimal.NewFromInt(int64(amount))
		dQuotaPerUnit := decimal.NewFromFloat(common.QuotaPerUnit)
		amount = dAmount.Div(dQuotaPerUnit).IntPart()
	}
	topUp := &model.TopUp{
		UserId:          id,
		Amount:          amount,
		ExactQuota:      exactQuota,
		Money:           payMoneyFloat,
		Currency:        "CNY",
		TradeNo:         tradeNo,
		PaymentMethod:   req.PaymentMethod,
		PaymentProvider: model.PaymentProviderEpay,
		CreateTime:      time.Now().Unix(),
		Status:          common.TopUpStatusPending,
	}
	err = topUp.Insert()
	if err != nil {
		logger.LogError(c.Request.Context(), common.LogText("Epay failed to create top-up order user_id=%d trade_no=%s payment_method=%s amount=%d error=%q", id, tradeNo, req.PaymentMethod, orderAmount, err.Error()))
		paymentError(c, common.NewMessage("Failed to create order"))
		return
	}
	logger.LogInfo(c.Request.Context(), common.LogText("Epay top-up order created user_id=%d trade_no=%s payment_method=%s amount=%d money=%s", id, tradeNo, req.PaymentMethod, orderAmount, roundedMoney.StringFixed(2)))
	c.JSON(http.StatusOK, gin.H{"message": "success", "data": params, "url": uri})
}

// tradeNo lock
var orderLocks sync.Map
var createLock sync.Mutex

// refCountedMutex 带引用计数的互斥锁，确保最后一个使用者才从 map 中删除
type refCountedMutex struct {
	mu       sync.Mutex
	refCount int
}

// LockOrder 尝试对给定订单号加锁
func LockOrder(tradeNo string) {
	createLock.Lock()
	var rcm *refCountedMutex
	if v, ok := orderLocks.Load(tradeNo); ok {
		rcm = v.(*refCountedMutex)
	} else {
		rcm = &refCountedMutex{}
		orderLocks.Store(tradeNo, rcm)
	}
	rcm.refCount++
	createLock.Unlock()
	rcm.mu.Lock()
}

// UnlockOrder 释放给定订单号的锁
func UnlockOrder(tradeNo string) {
	v, ok := orderLocks.Load(tradeNo)
	if !ok {
		return
	}
	rcm := v.(*refCountedMutex)
	rcm.mu.Unlock()

	createLock.Lock()
	rcm.refCount--
	if rcm.refCount == 0 {
		orderLocks.Delete(tradeNo)
	}
	createLock.Unlock()
}

func EpayNotify(c *gin.Context) {
	if !isEpayWebhookEnabled() {
		logger.LogWarn(c.Request.Context(), common.LogText("Epay webhook rejected reason=webhook_disabled path=%q client_ip=%s", c.Request.RequestURI, c.ClientIP()))
		_, _ = c.Writer.Write([]byte("fail"))
		return
	}

	var params map[string]string

	if c.Request.Method == "POST" {
		// POST 请求：从 POST body 解析参数
		if err := c.Request.ParseForm(); err != nil {
			logger.LogError(c.Request.Context(), common.LogText("Epay webhook failed to parse POST form path=%q client_ip=%s error=%q", c.Request.RequestURI, c.ClientIP(), err.Error()))
			_, _ = c.Writer.Write([]byte("fail"))
			return
		}
		params = lo.Reduce(lo.Keys(c.Request.PostForm), func(r map[string]string, t string, i int) map[string]string {
			r[t] = c.Request.PostForm.Get(t)
			return r
		}, map[string]string{})
	} else {
		// GET 请求：从 URL Query 解析参数
		params = lo.Reduce(lo.Keys(c.Request.URL.Query()), func(r map[string]string, t string, i int) map[string]string {
			r[t] = c.Request.URL.Query().Get(t)
			return r
		}, map[string]string{})
	}
	logger.LogInfo(c.Request.Context(), common.LogText("Epay webhook received request path=%q client_ip=%s method=%s params=%d", c.Request.RequestURI, c.ClientIP(), c.Request.Method, len(params)))

	if len(params) == 0 {
		logger.LogWarn(c.Request.Context(), common.LogText("Epay webhook params are empty path=%q client_ip=%s", c.Request.RequestURI, c.ClientIP()))
		_, _ = c.Writer.Write([]byte("fail"))
		return
	}
	client := GetEpayClient()
	if client == nil {
		logger.LogError(c.Request.Context(), common.LogText("Epay client is not initialized path=%q client_ip=%s", c.Request.RequestURI, c.ClientIP()))
		_, err := c.Writer.Write([]byte("fail"))
		if err != nil {
			logger.LogError(c.Request.Context(), common.LogText("Epay webhook failed to write response path=%q client_ip=%s error=%q", c.Request.RequestURI, c.ClientIP(), err.Error()))
		}
		return
	}
	verifyInfo, err := client.Verify(params)
	if err != nil || !verifyInfo.VerifyStatus {
		if _, writeErr := c.Writer.Write([]byte("fail")); writeErr != nil {
			logger.LogError(c.Request.Context(), common.LogText("Epay webhook failed to write response path=%q client_ip=%s error=%q", c.Request.RequestURI, c.ClientIP(), writeErr.Error()))
		}
		if err != nil {
			logger.LogWarn(c.Request.Context(), common.LogText("Epay webhook signature verification failed path=%q client_ip=%s verify_error=%q", c.Request.RequestURI, c.ClientIP(), err.Error()))
		} else {
			logger.LogWarn(c.Request.Context(), common.LogText("Epay webhook signature verification failed path=%q client_ip=%s verify_status=false", c.Request.RequestURI, c.ClientIP()))
		}
		return
	}
	if !epayCallbackPartnerMatches(client, params) {
		if _, writeErr := c.Writer.Write([]byte("fail")); writeErr != nil {
			logger.LogError(c.Request.Context(), common.LogText("Epay webhook failed to write response path=%q client_ip=%s error=%q", c.Request.RequestURI, c.ClientIP(), writeErr.Error()))
		}
		logger.LogWarn(c.Request.Context(), common.LogText("Epay webhook partner id mismatch path=%q client_ip=%s callback_pid=%q", c.Request.RequestURI, c.ClientIP(), params["pid"]))
		return
	}
	logger.LogInfo(c.Request.Context(), common.LogText("Epay webhook signature verified trade_no=%s callback_type=%s trade_status=%s money=%s client_ip=%s", verifyInfo.ServiceTradeNo, verifyInfo.Type, verifyInfo.TradeStatus, verifyInfo.Money, c.ClientIP()))

	if verifyInfo.TradeStatus == epay.StatusTradeSuccess {
		// 进程内锁只是优化；重复/并发回调的正确性由 RechargeEpay 的
		// 数据库行锁 + 事务内状态校验保证（多实例部署下同样安全）。
		LockOrder(verifyInfo.ServiceTradeNo)
		defer UnlockOrder(verifyInfo.ServiceTradeNo)
		// The order was created for the money the gateway was asked to collect.
		if topUp := model.GetTopUpByTradeNo(verifyInfo.ServiceTradeNo); topUp != nil &&
			topUp.PaymentProvider == model.PaymentProviderEpay &&
			topUp.Status != common.TopUpStatusSuccess &&
			!epayPaidAmountMatches(topUp.Money, verifyInfo.Money) {
			logger.LogError(c.Request.Context(), common.LogText("Epay top-up order amount mismatch trade_no=%s expected=%.2f got=%s client_ip=%s", verifyInfo.ServiceTradeNo, topUp.Money, verifyInfo.Money, c.ClientIP()))
			_, _ = c.Writer.Write([]byte("fail"))
			return
		}
		alreadyDone, err := model.RechargeEpay(verifyInfo.ServiceTradeNo, verifyInfo.Type, c.ClientIP())
		if err != nil {
			switch {
			case errors.Is(err, model.ErrTopUpNotFound):
				logger.LogWarn(c.Request.Context(), common.LogText("Epay callback order not found trade_no=%s callback_type=%s client_ip=%s", verifyInfo.ServiceTradeNo, verifyInfo.Type, c.ClientIP()))
			case errors.Is(err, model.ErrPaymentMethodMismatch):
				logger.LogWarn(c.Request.Context(), common.LogText("Epay order payment gateway mismatch trade_no=%s callback_type=%s client_ip=%s", verifyInfo.ServiceTradeNo, verifyInfo.Type, c.ClientIP()))
			case errors.Is(err, model.ErrTopUpStatusInvalid):
				logger.LogWarn(c.Request.Context(), common.LogText("Epay order status invalid trade_no=%s callback_type=%s client_ip=%s", verifyInfo.ServiceTradeNo, verifyInfo.Type, c.ClientIP()))
			default:
				logger.LogError(c.Request.Context(), common.LogText("Epay top-up processing failed trade_no=%s client_ip=%s error=%q", verifyInfo.ServiceTradeNo, c.ClientIP(), err.Error()))
			}
			if _, writeErr := c.Writer.Write([]byte("fail")); writeErr != nil {
				logger.LogError(c.Request.Context(), common.LogText("Epay webhook failed to write response trade_no=%s client_ip=%s error=%q", verifyInfo.ServiceTradeNo, c.ClientIP(), writeErr.Error()))
			}
			return
		}
		if alreadyDone {
			logger.LogInfo(c.Request.Context(), common.LogText("Epay duplicate callback ignored trade_no=%s callback_type=%s client_ip=%s", verifyInfo.ServiceTradeNo, verifyInfo.Type, c.ClientIP()))
		} else {
			logger.LogInfo(c.Request.Context(), common.LogText("Epay top-up succeeded trade_no=%s callback_type=%s client_ip=%s", verifyInfo.ServiceTradeNo, verifyInfo.Type, c.ClientIP()))
		}
	} else {
		logger.LogInfo(c.Request.Context(), common.LogText("Epay webhook ignored event trade_no=%s callback_type=%s trade_status=%s client_ip=%s", verifyInfo.ServiceTradeNo, verifyInfo.Type, verifyInfo.TradeStatus, c.ClientIP()))
	}
	if _, writeErr := c.Writer.Write([]byte("success")); writeErr != nil {
		logger.LogError(c.Request.Context(), common.LogText("Epay webhook failed to write response trade_no=%s client_ip=%s error=%q", verifyInfo.ServiceTradeNo, c.ClientIP(), writeErr.Error()))
	}
}

func RequestAmount(c *gin.Context) {
	if !requirePaymentCompliance(c) {
		return
	}
	if !isEpayTopUpEnabled() {
		paymentError(c, common.NewMessage("Payment information has not been configured by administrator"))
		return
	}
	var req AmountRequest
	err := c.ShouldBindJSON(&req)
	if err != nil {
		paymentError(c, common.NewMessage("Invalid parameters"))
		return
	}
	if req.CnyAmount != nil {
		if !isCnyPriced() {
			paymentError(c, common.NewMessage("Invalid parameters"))
			return
		}
		quote, ok := quoteCnyTopUp(c, decimal.Decimal(*req.CnyAmount), int64(operation_setting.MinTopUp))
		if !ok {
			return
		}
		roundedMoney := quote.money.Round(2)
		if roundedMoney.LessThan(decimal.NewFromFloat(0.01)) {
			paymentError(c, common.NewMessage("Payment amount is too low"))
			return
		}
		c.JSON(http.StatusOK, gin.H{"message": "success", "data": roundedMoney.StringFixed(2)})
		return
	}

	if req.Amount < getMinTopup() {
		paymentError(c, common.NewMessage("Top-up amount cannot be less than {{min}}", map[string]any{"min": getMinTopup()}))
		return
	}
	id := c.GetInt("id")
	if rejectInvalidTopUpQuota(c, id, req.Amount) {
		return
	}
	group, err := model.GetUserGroup(id, true)
	if err != nil {
		paymentError(c, common.NewMessage("Failed to get the user group"))
		return
	}
	payMoney := getPayMoney(req.Amount, group)
	if payMoney <= 0.01 {
		paymentError(c, common.NewMessage("Payment amount is too low"))
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "success", "data": strconv.FormatFloat(payMoney, 'f', 2, 64)})
}

func GetUserTopUps(c *gin.Context) {
	userId := c.GetInt("id")
	pageInfo := common.GetPageQuery(c)
	keyword := c.Query("keyword")

	var (
		topups []*model.TopUp
		total  int64
		err    error
	)
	if keyword != "" {
		topups, total, err = model.SearchUserTopUps(userId, keyword, pageInfo)
	} else {
		topups, total, err = model.GetUserTopUps(userId, pageInfo)
	}
	if err != nil {
		common.ApiError(c, err)
		return
	}

	pageInfo.SetTotal(int(total))
	pageInfo.SetItems(topups)
	common.ApiSuccess(c, pageInfo)
}

// GetAllTopUps 管理员获取全平台充值记录
func GetAllTopUps(c *gin.Context) {
	pageInfo := common.GetPageQuery(c)
	keyword := c.Query("keyword")

	var (
		topups []*model.TopUp
		total  int64
		err    error
	)
	if keyword != "" {
		topups, total, err = model.SearchAllTopUps(keyword, pageInfo)
	} else {
		topups, total, err = model.GetAllTopUps(pageInfo)
	}
	if err != nil {
		common.ApiError(c, err)
		return
	}

	pageInfo.SetTotal(int(total))
	pageInfo.SetItems(topups)
	common.ApiSuccess(c, pageInfo)
}

type AdminCompleteTopupRequest struct {
	TradeNo string `json:"trade_no"`
}

// AdminCompleteTopUp 管理员补单接口
func AdminCompleteTopUp(c *gin.Context) {
	if c.GetBool("use_access_token") {
		c.JSON(http.StatusForbidden, gin.H{
			"success": false,
			"message": "This operation requires dashboard session authentication. API access token is not allowed.",
		})
		return
	}
	var req AdminCompleteTopupRequest
	if err := c.ShouldBindJSON(&req); err != nil || req.TradeNo == "" {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}

	// 订单级互斥，防止并发补单
	LockOrder(req.TradeNo)
	defer UnlockOrder(req.TradeNo)

	if err := model.ManualCompleteTopUp(req.TradeNo, c.ClientIP()); err != nil {
		common.ApiError(c, err)
		return
	}
	if topUp := model.GetTopUpByTradeNo(req.TradeNo); topUp != nil {
		recordManageAuditFor(c, topUp.UserId, "user.topup_complete", map[string]any{
			"trade_no": req.TradeNo,
			"amount":   topUp.Amount,
			"money":    topUp.Money,
		})
	}
	common.ApiSuccess(c, nil)
}

type AdminRefundTopUpRequest struct {
	TradeNo string `json:"trade_no"`
	Reason  string `json:"reason"`
}

// AdminRefundTopUp records an offline refund and claws back the credited quota.
// The actual refund is issued from the merchant dashboard; this endpoint keeps
// the local wallet, invoice eligibility and audit trail in sync.
func AdminRefundTopUp(c *gin.Context) {
	if c.GetBool("use_access_token") {
		c.JSON(http.StatusForbidden, gin.H{
			"success": false,
			"message": "This operation requires dashboard session authentication. API access token is not allowed.",
		})
		return
	}
	var req AdminRefundTopUpRequest
	if err := c.ShouldBindJSON(&req); err != nil || strings.TrimSpace(req.TradeNo) == "" || strings.TrimSpace(req.Reason) == "" {
		common.ApiErrorT(c, "Order number and refund reason are required")
		return
	}

	LockOrder(req.TradeNo)
	defer UnlockOrder(req.TradeNo)

	userId, deducted, shortfall, err := model.RefundTopUp(req.TradeNo, strings.TrimSpace(req.Reason), c.GetInt("id"), c.ClientIP())
	if err != nil {
		common.ApiError(c, err)
		return
	}

	if user, err := model.GetUserById(userId, false); err == nil && user != nil {
		notifyTopUpRefunded(c.Request.Context(), user.Id, deducted, shortfall, req.Reason)
	}
	alertRefundShortfall("admin", req.TradeNo, userId, deducted, shortfall)

	common.ApiSuccess(c, gin.H{
		"deducted_quota":  deducted,
		"shortfall_quota": shortfall,
	})
	recordManageAuditFor(c, userId, "user.topup_refund", map[string]any{
		"trade_no":  req.TradeNo,
		"deducted":  deducted,
		"shortfall": shortfall,
	})
}
