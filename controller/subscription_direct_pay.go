package controller

import (
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/operation_setting"

	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"
)

type SubscriptionDirectPayRequest struct {
	PlanId        int    `json:"plan_id"`
	PaymentMethod string `json:"payment_method"`
	IsMobile      bool   `json:"is_mobile"`
}

// SubscriptionRequestDirectPay starts an Alipay/WeChat direct-pay checkout for a
// subscription plan. The order row is inserted before the gateway call so a
// fast callback always finds it.
func SubscriptionRequestDirectPay(c *gin.Context) {
	if !requirePaymentCompliance(c) {
		return
	}
	if !isDirectPayTopUpEnabled() {
		common.ApiErrorT(c, "Payment information has not been configured by administrator")
		return
	}

	var req SubscriptionDirectPayRequest
	if err := c.ShouldBindJSON(&req); err != nil || req.PlanId <= 0 {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}

	plan, err := model.GetSubscriptionPlanById(req.PlanId)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if !plan.Enabled {
		common.ApiErrorT(c, "Subscription plan is not enabled")
		return
	}
	if plan.PriceAmount < 0.01 {
		common.ApiErrorT(c, "Plan amount is too low")
		return
	}

	userId := c.GetInt("id")
	gateway, ok := resolveDirectPayGateway(req.PaymentMethod)
	if !ok {
		common.ApiErrorT(c, "Payment method does not exist")
		return
	}
	notifyURL := gateway.notifyURL()
	if strings.TrimSpace(notifyURL) == "" {
		common.ApiErrorT(c, "Payment callback address is not configured. Set the server address or the gateway notify URL first.")
		return
	}

	now := time.Now()
	tradeNo := fmt.Sprintf("SUBUSR%dNO%s%d", userId, common.GetRandomString(6), now.Unix())
	// Alipay and WeChat Pay always charge CNY, even for a USD plan.
	money, err := subscriptionCnyMoney(plan)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	moneyFloat, _ := money.Float64()
	provider := gateway.provider()

	order := &model.SubscriptionOrder{
		UserId:          userId,
		PlanId:          plan.Id,
		Money:           moneyFloat,
		Currency:        "CNY",
		TradeNo:         tradeNo,
		PaymentMethod:   req.PaymentMethod,
		PaymentProvider: provider,
		CreateTime:      now.Unix(),
		Status:          common.TopUpStatusPending,
	}
	if err := order.Insert(); err != nil {
		if err == model.ErrSubscriptionPurchaseLimit {
			common.ApiError(c, err)
			return
		}
		logger.LogError(c.Request.Context(), common.LogText("Subscription direct pay failed to persist order provider=%s user_id=%d trade_no=%s error=%q", provider, userId, tradeNo, err.Error()))
		common.ApiErrorT(c, "Failed to create order")
		return
	}

	checkout, err := gateway.createOrder(c.Request.Context(), directPayOrder{
		TradeNo:   tradeNo,
		Subject:   subscriptionDirectPaySubject(plan.Title),
		Money:     money,
		ExpiresAt: now.Add(directPayOrderTimeout),
		NotifyURL: notifyURL,
		ReturnURL: directPayReturnURLWithTradeNo(gateway.returnURL(), tradeNo),
		ClientIP:  c.ClientIP(),
		Mobile:    req.IsMobile,
	})
	if err != nil {
		logger.LogError(c.Request.Context(), common.LogText("Subscription direct pay failed to start payment provider=%s user_id=%d trade_no=%s plan_id=%d error=%q", provider, userId, tradeNo, plan.Id, err.Error()))
		if failed := model.ExpireSubscriptionOrder(tradeNo, provider); failed != nil {
			logger.LogWarn(c.Request.Context(), common.LogText("Subscription direct pay failed to expire unpaid order trade_no=%s error=%q", tradeNo, failed.Error()))
		}
		common.ApiErrorT(c, "Failed to start payment")
		return
	}

	logger.LogInfo(c.Request.Context(), common.LogText("Subscription direct pay order created provider=%s user_id=%d trade_no=%s plan_id=%d money=%s", provider, userId, tradeNo, plan.Id, money.StringFixed(2)))
	c.JSON(http.StatusOK, gin.H{
		"message": "success",
		"data": gin.H{
			"trade_no":       tradeNo,
			"qr_code":        checkout.QRCode,
			"pay_url":        checkout.PayURL,
			"money":          moneyFloat,
			"payment_method": req.PaymentMethod,
			"status":         order.Status,
			"expires_at":     now.Add(directPayOrderTimeout).Format(time.RFC3339),
		},
	})
}

// subscriptionCnyMoney converts a plan's USD price to the CNY amount the
// official Alipay/WeChat gateways charge, and checks it against the direct-pay
// limits. A plan priced in CNY is already in the gateway currency.
func subscriptionCnyMoney(plan *model.SubscriptionPlan) (decimal.Decimal, error) {
	price := decimal.NewFromFloat(plan.PriceAmount)
	if !strings.EqualFold(strings.TrimSpace(plan.Currency), "CNY") {
		rate := decimal.NewFromFloat(operation_setting.USDExchangeRate)
		if !rate.IsPositive() {
			return decimal.Zero, common.NewMessage("The USD exchange rate is not configured")
		}
		price = price.Mul(rate)
	}
	money := price.Round(2)
	if money.LessThan(decimal.NewFromFloat(directPayMinMoney)) {
		return decimal.Zero, common.NewMessage("Plan amount is too low")
	}
	if money.GreaterThan(decimal.NewFromFloat(directPayMaxMoney)) {
		return decimal.Zero, common.NewMessage("Payment amount cannot exceed {{max}}", map[string]any{"max": int(directPayMaxMoney)})
	}
	return money, nil
}

func subscriptionDirectPaySubject(title string) string {
	subject := fmt.Sprintf("SUB:%s", strings.TrimSpace(title))
	if runes := []rune(subject); len(runes) > 100 {
		subject = string(runes[:100])
	}
	return subject
}

// GetSubscriptionDirectPayOrderStatus reports a subscription order to its
// owner. While pending it asks the gateway, so a lost callback is still settled
// the next time the user opens the order.
func GetSubscriptionDirectPayOrderStatus(c *gin.Context) {
	if !requirePaymentCompliance(c) {
		return
	}
	tradeNo := strings.TrimSpace(c.Param("trade_no"))
	if tradeNo == "" {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	order := model.GetSubscriptionOrderByTradeNo(tradeNo)
	if order == nil || order.UserId != c.GetInt("id") {
		common.ApiErrorT(c, "Order not found")
		return
	}
	gateway, ok := directPayGatewayByProvider(order.PaymentProvider)
	if !ok {
		common.ApiErrorT(c, "Order not found")
		return
	}

	status := order.Status
	remoteStatus := ""
	if status == common.TopUpStatusPending && gateway.configured() && allowDirectPayUpstreamPoll(tradeNo, time.Now()) {
		remote, err := gateway.queryOrder(c.Request.Context(), tradeNo)
		if err != nil {
			logger.LogWarn(c.Request.Context(), common.LogText("Subscription direct pay order query failed provider=%s trade_no=%s user_id=%d error=%q", gateway.provider(), tradeNo, order.UserId, err.Error()))
		} else {
			status = settleDirectPaySubscriptionOrder(c.Request.Context(), gateway, order, remote, c.ClientIP())
			remoteStatus = remote.Status
		}
	}

	common.ApiSuccess(c, gin.H{
		"trade_no":       order.TradeNo,
		"status":         status,
		"remote_status":  remoteStatus,
		"payment_method": order.PaymentMethod,
	})
}

// CancelSubscriptionDirectPayOrder lets a user cancel their own unpaid pending
// subscription checkout so they can immediately retry or switch gateways.
func CancelSubscriptionDirectPayOrder(c *gin.Context) {
	if !requirePaymentCompliance(c) {
		return
	}
	tradeNo := strings.TrimSpace(c.Param("trade_no"))
	if tradeNo == "" {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	order := model.GetSubscriptionOrderByTradeNo(tradeNo)
	if order == nil || order.UserId != c.GetInt("id") {
		common.ApiErrorT(c, "Order not found")
		return
	}
	gateway, ok := directPayGatewayByProvider(order.PaymentProvider)
	if !ok {
		common.ApiErrorT(c, "Order not found")
		return
	}
	status := order.Status
	if status == common.TopUpStatusPending && gateway.configured() {
		ctx := c.Request.Context()
		remote, err := gateway.queryOrder(ctx, tradeNo)
		if err == nil && remote.Status == directPayRemotePending {
			if closeErr := gateway.closeOrder(ctx, tradeNo); closeErr == nil {
				remote.Status = directPayRemoteClosed
			} else {
				// The buyer may have paid between the query and the close.
				// A not-yet-created trade can still be paid before expiry.
				remote, err = gateway.queryOrder(ctx, tradeNo)
			}
		}
		if err == nil && (remote.Status == directPayRemotePaid || remote.Status == directPayRemoteClosed) {
			status = settleDirectPaySubscriptionOrder(ctx, gateway, order, remote, c.ClientIP())
		} else {
			status = directPayStoredSubscriptionStatus(order)
		}
	}
	if status == common.TopUpStatusPending {
		common.ApiErrorT(c, "Unable to confirm cancellation with the payment provider. Check the order status and try again.")
		return
	}
	common.ApiSuccess(c, gin.H{"trade_no": tradeNo, "status": status})
}

// AdminListSubscriptionOrders lists subscription payment orders (including
// pending and expired orders that have not yet been mirrored to top_ups).
func AdminListSubscriptionOrders(c *gin.Context) {
	pageInfo := common.GetPageQuery(c)
	orders, total, err := model.ListSubscriptionOrders(pageInfo, c.Query("status"), c.Query("payment_provider"))
	if err != nil {
		common.ApiError(c, err)
		return
	}
	pageInfo.SetTotal(int(total))
	pageInfo.SetItems(orders)
	common.ApiSuccess(c, pageInfo)
}

// AdminCompleteSubscriptionOrder lets an operator manually complete a paid
// subscription order whose webhook failed or arrived late. PATs are disallowed.
func AdminCompleteSubscriptionOrder(c *gin.Context) {
	if c.GetBool("use_access_token") {
		c.JSON(http.StatusForbidden, gin.H{
			"success": false,
			"message": "This operation requires dashboard session authentication. API access token is not allowed.",
		})
		return
	}
	tradeNo := strings.TrimSpace(c.Param("trade_no"))
	if tradeNo == "" {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	order := model.GetSubscriptionOrderByTradeNo(tradeNo)
	if order == nil {
		common.ApiError(c, model.ErrSubscriptionOrderNotFound)
		return
	}
	approveReview := c.Query("approve_review") == "true"
	if order.Status != common.TopUpStatusSuccess && (order.Status == model.SubscriptionOrderPaidPendingReview) != approveReview {
		common.ApiError(c, model.ErrSubscriptionPurchaseLimit)
		return
	}
	LockOrder(tradeNo)
	var err error
	if approveReview {
		err = model.ApprovePaidSubscriptionOrder(tradeNo)
	} else {
		err = model.CompleteSubscriptionOrder(tradeNo, common.GetJsonString(map[string]any{
			"manual_operator_id": c.GetInt("id"),
			"manual_complete":    true,
		}), order.PaymentProvider, order.PaymentMethod)
	}
	UnlockOrder(tradeNo)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	updated := model.GetSubscriptionOrderByTradeNo(tradeNo)
	if updated == nil || updated.Status != common.TopUpStatusSuccess {
		common.ApiError(c, model.ErrSubscriptionPurchaseLimit)
		return
	}
	recordManageAuditFor(c, order.UserId, "subscription.order_complete", map[string]any{
		"trade_no":        tradeNo,
		"plan_id":         order.PlanId,
		"money":           order.Money,
		"currency":        updated.Currency,
		"previous_status": order.Status,
	})
	common.ApiSuccess(c, updated)
}
