package controller

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting"

	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"
	"github.com/thanhpk/randstr"
)

const CreemSignatureHeader = "creem-signature"

// creemBillingTypeOnetime is Creem's value for a product charged once.
const creemBillingTypeOnetime = "onetime"

var creemAdaptor = &CreemAdaptor{}

// errCreemRecurringProduct reports a checkout Creem created for a product that
// bills every period.
var errCreemRecurringProduct = errors.New("creem product bills recurring")

// creemHTTPTransport lets tests stub the Creem API without a network.
var creemHTTPTransport http.RoundTripper

// 生成HMAC-SHA256签名
func generateCreemSignature(payload string, secret string) string {
	h := hmac.New(sha256.New, []byte(secret))
	h.Write([]byte(payload))
	return hex.EncodeToString(h.Sum(nil))
}

// verifyCreemSignature compares the webhook signature with the shared secret.
// A missing secret or signature never passes: test mode is not a reason to
// accept unsigned requests on a public endpoint.
func verifyCreemSignature(payload string, signature string, secret string) bool {
	if secret == "" || signature == "" {
		return false
	}
	expectedSignature := generateCreemSignature(payload, secret)
	return hmac.Equal([]byte(signature), []byte(expectedSignature))
}

type CreemPayRequest struct {
	ProductId     string `json:"product_id"`
	PaymentMethod string `json:"payment_method"`
}

type CreemProduct struct {
	ProductId string  `json:"productId"`
	Name      string  `json:"name"`
	Price     float64 `json:"price"`
	Currency  string  `json:"currency"`
	Quota     int64   `json:"quota"`
}

type CreemAdaptor struct {
}

// requireOneTimeCreemProduct answers the request itself and returns nil when
// the product is not a one-time product or Creem cannot tell. A recurring
// product keeps charging the customer every period while nothing here renews
// the purchase, so it must be refused before the customer reaches checkout.
func requireOneTimeCreemProduct(c *gin.Context, productID string) *creemProduct {
	product, err := lookupCreemProduct(c.Request.Context(), productID)
	if err != nil {
		logger.LogError(c.Request.Context(), common.LogText("Creem product lookup failed product_id=%s error=%q", productID, err.Error()))
		paymentError(c, common.NewMessage("Failed to verify the Creem product"))
		return nil
	}
	if !strings.EqualFold(strings.TrimSpace(product.BillingType), creemBillingTypeOnetime) {
		logger.LogError(c.Request.Context(), common.LogText("Creem recurring product rejected product_id=%s billing_type=%q", productID, product.BillingType))
		paymentError(c, common.NewMessage("The Creem product must be a one-time payment product"))
		return nil
	}
	return product
}

func (*CreemAdaptor) RequestPay(c *gin.Context, req *CreemPayRequest) {
	if req.PaymentMethod != model.PaymentMethodCreem {
		paymentError(c, common.NewMessage("Unsupported payment channel"))
		return
	}
	if !requirePaymentCompliance(c) {
		return
	}
	// The webhook rejects every event without its signing secret, so no order
	// may be created before the gateway is able to settle one.
	if !isCreemTopUpEnabled() {
		paymentError(c, common.NewMessage("Payment information has not been configured by administrator"))
		return
	}

	if req.ProductId == "" {
		paymentError(c, common.NewMessage("Please select a product"))
		return
	}

	// 解析产品列表
	var products []CreemProduct
	if err := common.Unmarshal([]byte(setting.CreemProducts), &products); err != nil {
		logger.LogError(c.Request.Context(), common.LogText("Creem failed to parse product config user_id=%d error=%q", c.GetInt("id"), err.Error()))
		paymentError(c, common.NewMessage("Product configuration error"))
		return
	}

	// 查找对应的产品
	var selectedProduct *CreemProduct
	for _, product := range products {
		if product.ProductId == req.ProductId {
			selectedProduct = &product
			break
		}
	}

	if selectedProduct == nil {
		paymentError(c, common.NewMessage("Product does not exist"))
		return
	}
	if requireOneTimeCreemProduct(c, selectedProduct.ProductId) == nil {
		return
	}

	id := c.GetInt("id")
	if rejectInvalidCreditedQuota(c, id, decimal.NewFromInt(selectedProduct.Quota)) {
		return
	}

	user, err := model.GetUserById(id, false)
	if err != nil || user == nil {
		paymentError(c, common.NewMessage("User does not exist"))
		return
	}

	// 生成唯一的订单引用ID
	reference := fmt.Sprintf("creem-api-ref-%d-%d-%s", user.Id, time.Now().UnixMilli(), randstr.String(4))
	referenceId := "ref_" + common.Sha1([]byte(reference))

	// 先创建订单记录，使用产品配置的金额和充值额度
	topUp := &model.TopUp{
		UserId:          id,
		Amount:          selectedProduct.Quota, // 充值额度
		Money:           selectedProduct.Price, // 支付金额
		Currency:        creemOrderCurrency(selectedProduct.Currency),
		TradeNo:         referenceId,
		PaymentMethod:   model.PaymentMethodCreem,
		PaymentProvider: model.PaymentProviderCreem,
		CreateTime:      time.Now().Unix(),
		Status:          common.TopUpStatusPending,
	}
	err = topUp.Insert()
	if err != nil {
		logger.LogError(c.Request.Context(), common.LogText("Creem failed to create top-up order user_id=%d trade_no=%s product_id=%s error=%q", id, referenceId, selectedProduct.ProductId, err.Error()))
		paymentError(c, common.NewMessage("Failed to create order"))
		return
	}

	// 创建支付链接，传入用户邮箱
	checkout, err := genCreemLink(c.Request.Context(), referenceId, selectedProduct, user.Email, user.Username)
	if err != nil {
		// Without a checkout the order can never be paid, so it must not stay pending.
		if failed := model.UpdatePendingTopUpStatus(referenceId, model.PaymentProviderCreem, common.TopUpStatusFailed); failed != nil {
			logger.LogWarn(c.Request.Context(), common.LogText("Creem failed to mark unpaid order as failed trade_no=%s error=%q", referenceId, failed.Error()))
		}
		paymentError(c, creemCheckoutError(err))
		return
	}

	logger.LogInfo(c.Request.Context(), common.LogText("Creem top-up order created user_id=%d trade_no=%s product_id=%s quota=%d money=%.2f", id, referenceId, selectedProduct.ProductId, selectedProduct.Quota, selectedProduct.Price))

	c.JSON(http.StatusOK, gin.H{
		"message": "success",
		"data": gin.H{
			"checkout_url": checkout.CheckoutUrl,
			"order_id":     referenceId,
		},
	})
}

// creemCheckoutError picks the message for a checkout that was not created.
func creemCheckoutError(err error) *common.Message {
	if errors.Is(err, errCreemRecurringProduct) {
		return common.NewMessage("The Creem product must be a one-time payment product")
	}
	return common.NewMessage("Failed to start payment")
}

// creemOrderCurrency is the currency stored on an order. Creem reports it in
// uppercase; products configured without one are the historical USD.
func creemOrderCurrency(productCurrency string) string {
	currency := strings.ToUpper(strings.TrimSpace(productCurrency))
	if currency == "" {
		return "USD"
	}
	return currency
}

func RequestCreemPay(c *gin.Context) {
	var req CreemPayRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		paymentError(c, common.NewMessage("Invalid parameters"))
		return
	}
	creemAdaptor.RequestPay(c, &req)
}

// 新的Creem Webhook结构体，匹配实际的webhook数据格式
type CreemWebhookEvent struct {
	Id        string `json:"id"`
	EventType string `json:"eventType"`
	CreatedAt int64  `json:"created_at"`
	Object    struct {
		Id        string `json:"id"`
		Object    string `json:"object"`
		RequestId string `json:"request_id"`
		Order     struct {
			Object      string `json:"object"`
			Id          string `json:"id"`
			Customer    string `json:"customer"`
			Product     string `json:"product"`
			Amount      int    `json:"amount"`
			Currency    string `json:"currency"`
			SubTotal    int    `json:"sub_total"`
			TaxAmount   int    `json:"tax_amount"`
			AmountDue   int    `json:"amount_due"`
			AmountPaid  int    `json:"amount_paid"`
			Status      string `json:"status"`
			Type        string `json:"type"`
			Transaction string `json:"transaction"`
			CreatedAt   string `json:"created_at"`
			UpdatedAt   string `json:"updated_at"`
			Mode        string `json:"mode"`
		} `json:"order"`
		Product struct {
			Id                string  `json:"id"`
			Object            string  `json:"object"`
			Name              string  `json:"name"`
			Description       string  `json:"description"`
			Price             int     `json:"price"`
			Currency          string  `json:"currency"`
			BillingType       string  `json:"billing_type"`
			BillingPeriod     string  `json:"billing_period"`
			Status            string  `json:"status"`
			TaxMode           string  `json:"tax_mode"`
			TaxCategory       string  `json:"tax_category"`
			DefaultSuccessUrl *string `json:"default_success_url"`
			CreatedAt         string  `json:"created_at"`
			UpdatedAt         string  `json:"updated_at"`
			Mode              string  `json:"mode"`
		} `json:"product"`
		Units    int `json:"units"`
		Customer struct {
			Id        string `json:"id"`
			Object    string `json:"object"`
			Email     string `json:"email"`
			Name      string `json:"name"`
			Country   string `json:"country"`
			CreatedAt string `json:"created_at"`
			UpdatedAt string `json:"updated_at"`
			Mode      string `json:"mode"`
		} `json:"customer"`
		Status   string            `json:"status"`
		Metadata map[string]string `json:"metadata"`
		Mode     string            `json:"mode"`
	} `json:"object"`
}

// creemPaidAmountMatches compares the signed order with the local one. Creem
// reports cents before tax in amount and sub_total; tax is added on top, so
// the paid amount itself is not what the order was created for. Currencies
// without a fractional part are compared as whole units.
func creemPaidAmountMatches(expectedMoney float64, currency string, amount, subTotal int) bool {
	exponent := 100.0
	if zeroDecimalCurrencies[strings.ToUpper(strings.TrimSpace(currency))] {
		exponent = 1
	}
	expected := int(math.Round(expectedMoney * exponent))
	return amount == expected || subTotal == expected
}

func CreemWebhook(c *gin.Context) {
	if !isCreemWebhookEnabled() {
		logger.LogWarn(c.Request.Context(), common.LogText("Creem webhook rejected reason=webhook_disabled path=%q client_ip=%s", c.Request.RequestURI, c.ClientIP()))
		c.AbortWithStatus(http.StatusForbidden)
		return
	}

	bodyBytes, err := io.ReadAll(c.Request.Body)
	if err != nil {
		logger.LogError(c.Request.Context(), common.LogText("Creem webhook failed to read request body path=%q client_ip=%s error=%q", c.Request.RequestURI, c.ClientIP(), err.Error()))
		c.AbortWithStatus(http.StatusBadRequest)
		return
	}

	// The body and signature stay out of the log: the payload carries the
	// customer's name and email.
	logger.LogInfo(c.Request.Context(), common.LogText("Creem webhook received request path=%q client_ip=%s body_bytes=%d", c.Request.RequestURI, c.ClientIP(), len(bodyBytes)))
	if !verifyCreemSignature(string(bodyBytes), c.GetHeader(CreemSignatureHeader), setting.CreemWebhookSecret) {
		logger.LogWarn(c.Request.Context(), common.LogText("Creem webhook signature verification failed path=%q client_ip=%s", c.Request.RequestURI, c.ClientIP()))
		c.AbortWithStatus(http.StatusUnauthorized)
		return
	}

	logger.LogInfo(c.Request.Context(), common.LogText("Creem webhook signature verified path=%q client_ip=%s", c.Request.RequestURI, c.ClientIP()))

	var webhookEvent CreemWebhookEvent
	if err := common.Unmarshal(bodyBytes, &webhookEvent); err != nil {
		logger.LogError(c.Request.Context(), common.LogText("Creem webhook failed to parse path=%q client_ip=%s error=%q", c.Request.RequestURI, c.ClientIP(), err.Error()))
		c.AbortWithStatus(http.StatusBadRequest)
		return
	}

	logger.LogInfo(c.Request.Context(), common.LogText("Creem webhook parsed event_type=%s event_id=%s request_id=%s order_id=%s order_status=%s", webhookEvent.EventType, webhookEvent.Id, webhookEvent.Object.RequestId, webhookEvent.Object.Order.Id, webhookEvent.Object.Order.Status))

	// 根据事件类型处理不同的webhook
	switch webhookEvent.EventType {
	case "checkout.completed":
		handleCheckoutCompleted(c, &webhookEvent)
	default:
		logger.LogInfo(c.Request.Context(), common.LogText("Creem webhook ignored event event_type=%s event_id=%s", webhookEvent.EventType, webhookEvent.Id))
		c.Status(http.StatusOK)
	}
}

// handleCheckoutCompleted 处理支付完成事件
func handleCheckoutCompleted(c *gin.Context, event *CreemWebhookEvent) {
	// 验证订单状态
	if event.Object.Order.Status != "paid" {
		logger.LogInfo(c.Request.Context(), common.LogText("Creem order not paid, ignored request_id=%s order_id=%s order_status=%s", event.Object.RequestId, event.Object.Order.Id, event.Object.Order.Status))
		c.Status(http.StatusOK)
		return
	}

	// 获取引用ID（这是我们创建订单时传递的request_id）
	referenceId := event.Object.RequestId
	if referenceId == "" {
		logger.LogWarn(c.Request.Context(), common.LogText("Creem webhook missing request_id event_id=%s order_id=%s", event.Id, event.Object.Order.Id))
		c.AbortWithStatus(http.StatusBadRequest)
		return
	}

	LockOrder(referenceId)
	defer UnlockOrder(referenceId)

	order := event.Object.Order
	oneTime := strings.EqualFold(strings.TrimSpace(order.Type), "onetime")

	// Try complete subscription order first
	subscriptionOrder := model.GetSubscriptionOrderByTradeNo(referenceId)
	if subscriptionOrder != nil && subscriptionOrder.PaymentProvider == model.PaymentProviderCreem {
		if subscriptionOrder.Status != common.TopUpStatusSuccess {
			var legacyPlan *model.SubscriptionPlan
			if subscriptionOrder.Currency == "" {
				legacyPlan, _ = model.GetSubscriptionPlanById(subscriptionOrder.PlanId)
			}
			if !strings.EqualFold(strings.TrimSpace(order.Currency), subscriptionOrder.PaymentCurrency(legacyPlan)) {
				logger.LogWarn(c.Request.Context(), common.LogText("Creem subscription order currency differs from the plan trade_no=%s creem_order_id=%s order_currency=%s", referenceId, order.Id, order.Currency))
				c.AbortWithStatus(http.StatusInternalServerError)
				return
			}
			if !creemPaidAmountMatches(subscriptionOrder.Money, order.Currency, order.Amount, order.SubTotal) {
				logger.LogError(c.Request.Context(), common.LogText("Creem subscription order amount mismatch trade_no=%s creem_order_id=%s expected=%.2f amount=%d sub_total=%d order_currency=%s client_ip=%s", referenceId, order.Id, subscriptionOrder.Money, order.Amount, order.SubTotal, order.Currency, c.ClientIP()))
				c.AbortWithStatus(http.StatusInternalServerError)
				return
			}
		}
		if !oneTime {
			// The customer paid for this period, so it is delivered. Nothing
			// renews the next one: the purchase path now refuses such products.
			logger.LogError(c.Request.Context(), common.LogText("Creem recurring product used for a plan, later periods need manual review trade_no=%s creem_order_id=%s billing_type=%q", referenceId, order.Id, event.Object.Product.BillingType))
		}
		if err := model.CompleteSubscriptionOrder(referenceId, common.GetJsonString(event), model.PaymentProviderCreem, ""); err != nil {
			logger.LogError(c.Request.Context(), common.LogText("Creem subscription order processing failed trade_no=%s creem_order_id=%s error=%q", referenceId, order.Id, err.Error()))
			c.AbortWithStatus(http.StatusInternalServerError)
			return
		}
		logger.LogInfo(c.Request.Context(), common.LogText("Creem subscription order processed trade_no=%s creem_order_id=%s", referenceId, order.Id))
		c.Status(http.StatusOK)
		return
	}

	// 验证订单类型，目前只处理一次性付款（充值）
	if !oneTime {
		logger.LogInfo(c.Request.Context(), common.LogText("Creem order type not supported, ignored request_id=%s creem_order_id=%s order_type=%s", referenceId, order.Id, order.Type))
		c.Status(http.StatusOK)
		return
	}

	// 查询本地订单确认存在
	topUp := model.GetTopUpByTradeNo(referenceId)
	if topUp == nil {
		logger.LogWarn(c.Request.Context(), common.LogText("Creem top-up order not found trade_no=%s creem_order_id=%s", referenceId, order.Id))
		c.AbortWithStatus(http.StatusBadRequest)
		return
	}

	if topUp.Status != common.TopUpStatusPending {
		logger.LogInfo(c.Request.Context(), common.LogText("Creem top-up order not pending, ignored trade_no=%s status=%s creem_order_id=%s", referenceId, topUp.Status, order.Id))
		c.Status(http.StatusOK) // 已处理过的订单，返回成功避免重复处理
		return
	}

	// The order was created for its configured price; a different amount means
	// the product changed at Creem or in the local product list.
	if !strings.EqualFold(strings.TrimSpace(order.Currency), strings.TrimSpace(topUp.Currency)) {
		logger.LogWarn(c.Request.Context(), common.LogText("Creem top-up order currency differs from the product configuration trade_no=%s creem_order_id=%s order_currency=%s order_currency_on_file=%s", referenceId, order.Id, order.Currency, topUp.Currency))
	}
	if !creemPaidAmountMatches(topUp.Money, topUp.Currency, order.Amount, order.SubTotal) {
		logger.LogError(c.Request.Context(), common.LogText("Creem top-up order amount mismatch trade_no=%s creem_order_id=%s expected=%.2f amount=%d sub_total=%d order_currency=%s client_ip=%s", referenceId, order.Id, topUp.Money, order.Amount, order.SubTotal, order.Currency, c.ClientIP()))
		c.AbortWithStatus(http.StatusInternalServerError)
		return
	}

	logger.LogInfo(c.Request.Context(), common.LogText("Creem payment completed callback trade_no=%s creem_order_id=%s amount=%d currency=%s", referenceId, order.Id, order.Amount, order.Currency))

	// 处理充值，传入客户邮箱和姓名信息
	err := model.RechargeCreem(referenceId, event.Object.Customer.Email, event.Object.Customer.Name, c.ClientIP())
	if err != nil {
		logger.LogError(c.Request.Context(), common.LogText("Creem top-up processing failed trade_no=%s creem_order_id=%s client_ip=%s error=%q", referenceId, order.Id, c.ClientIP(), err.Error()))
		c.AbortWithStatus(http.StatusInternalServerError)
		return
	}

	logger.LogInfo(c.Request.Context(), common.LogText("Creem top-up succeeded trade_no=%s creem_order_id=%s quota=%d money=%.2f client_ip=%s", referenceId, order.Id, topUp.Amount, topUp.Money, c.ClientIP()))
	c.Status(http.StatusOK)
}

type CreemCheckoutRequest struct {
	ProductId string `json:"product_id"`
	RequestId string `json:"request_id"`
	Customer  struct {
		Email string `json:"email"`
	} `json:"customer"`
	Metadata map[string]string `json:"metadata,omitempty"`
}

type CreemCheckoutResponse struct {
	CheckoutUrl string `json:"checkout_url"`
	Id          string `json:"id"`
	// Creem creates a subscription, not an order, for a product that bills
	// every period.
	Order *struct {
		Type string `json:"type"`
	} `json:"order"`
	Subscription json.RawMessage `json:"subscription"`
}

// reportsRecurringProduct tells a checkout made for a product that bills every
// period, from the order type or the subscription Creem attached to it.
func (r *CreemCheckoutResponse) reportsRecurringProduct() bool {
	if len(r.Subscription) > 0 && string(r.Subscription) != "null" {
		return true
	}
	return r.Order != nil && r.Order.Type != "" && !strings.EqualFold(r.Order.Type, creemBillingTypeOnetime)
}

// creemProduct is the part of a Creem product the checkout paths rely on.
type creemProduct struct {
	Id          string `json:"id"`
	BillingType string `json:"billing_type"`
	Price       int    `json:"price"`
	Currency    string `json:"currency"`
	Status      string `json:"status"`
}

func newCreemHTTPClient() *http.Client {
	client := &http.Client{Timeout: 30 * time.Second}
	if creemHTTPTransport != nil {
		client.Transport = creemHTTPTransport
	}
	return client
}

// creemAPIBase is the API host of the configured mode.
func creemAPIBase() string {
	if setting.CreemTestMode {
		return "https://test-api.creem.io"
	}
	return "https://api.creem.io"
}

// lookupCreemProduct reads a product from Creem.
func lookupCreemProduct(ctx context.Context, productID string) (*creemProduct, error) {
	if strings.TrimSpace(setting.CreemApiKey) == "" {
		return nil, errors.New("Creem API key is not configured")
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, creemAPIBase()+"/v1/products/"+url.PathEscape(productID), nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("x-api-key", setting.CreemApiKey)

	resp, err := newCreemHTTPClient().Do(request)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, directPayMaxResponseBodySize))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode/100 != 2 {
		return nil, fmt.Errorf("Creem API http status %d", resp.StatusCode)
	}
	var product creemProduct
	if err := common.Unmarshal(body, &product); err != nil {
		return nil, err
	}
	if strings.TrimSpace(product.BillingType) == "" {
		return nil, errors.New("Creem product has no billing type")
	}
	return &product, nil
}

// genCreemLink creates a Creem checkout and returns Creem's description of it.
// It fails with errCreemRecurringProduct when the product turned out to bill
// every period; that checkout is never handed to the customer.
func genCreemLink(ctx context.Context, referenceId string, product *CreemProduct, email string, username string) (*CreemCheckoutResponse, error) {
	if strings.TrimSpace(setting.CreemApiKey) == "" {
		return nil, errors.New("Creem API key is not configured")
	}

	// 构建请求数据，确保包含用户邮箱
	requestData := CreemCheckoutRequest{
		ProductId: product.ProductId,
		RequestId: referenceId, // 这个作为订单ID传递给Creem
		Customer: struct {
			Email string `json:"email"`
		}{
			Email: email, // 用户邮箱会在支付页面预填充
		},
		Metadata: map[string]string{
			"username":     username,
			"reference_id": referenceId,
			"product_name": product.Name,
			"quota":        fmt.Sprintf("%d", product.Quota),
		},
	}

	jsonData, err := common.Marshal(requestData)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal request data: %v", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, creemAPIBase()+"/v1/checkouts", bytes.NewReader(jsonData))
	if err != nil {
		return nil, fmt.Errorf("failed to create HTTP request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-api-key", setting.CreemApiKey)

	// 发送请求；响应可能带回客户资料，所以只有状态码进日志。
	resp, err := newCreemHTTPClient().Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to send HTTP request: %v", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, directPayMaxResponseBodySize))
	if err != nil {
		return nil, fmt.Errorf("failed to read response: %v", err)
	}
	if resp.StatusCode/100 != 2 {
		return nil, fmt.Errorf("Creem API http status %d", resp.StatusCode)
	}

	var checkoutResp CreemCheckoutResponse
	if err := common.Unmarshal(body, &checkoutResp); err != nil {
		return nil, fmt.Errorf("failed to parse response: %v", err)
	}
	if checkoutResp.CheckoutUrl == "" {
		return nil, fmt.Errorf("Creem API resp no checkout url")
	}
	if checkoutResp.reportsRecurringProduct() {
		return nil, errCreemRecurringProduct
	}
	logger.LogInfo(ctx, common.LogText("Creem payment link created trade_no=%s checkout_id=%s", referenceId, checkoutResp.Id))
	return &checkoutResp, nil
}
