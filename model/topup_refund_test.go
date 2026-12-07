package model

import (
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRefundTopUpClawsBackQuotaAndIsIdempotent(t *testing.T) {
	require.NoError(t, DB.AutoMigrate(&InvoiceRequest{}, &TopUpRefund{}))

	user := &User{
		Username: "refund_user_" + common.GetRandomString(8),
		Status:   common.UserStatusEnabled,
		Quota:    1000,
	}
	require.NoError(t, DB.Create(user).Error)

	tradeNo := "refund-" + common.GetRandomString(12)
	topUp := &TopUp{
		UserId:          user.Id,
		Amount:          10,
		Money:           73,
		Currency:        "CNY",
		TradeNo:         tradeNo,
		PaymentMethod:   "alipay",
		PaymentProvider: PaymentProviderEpay,
		CreateTime:      time.Now().Unix(),
		Status:          common.TopUpStatusSuccess,
	}
	require.NoError(t, DB.Create(topUp).Error)

	credited := int(10 * common.QuotaPerUnit)
	userId, deducted, shortfall, err := RefundTopUp(tradeNo, "customer requested", 7, "127.0.0.1")
	require.NoError(t, err)
	assert.Equal(t, user.Id, userId)
	assert.Equal(t, 1000, deducted, "the wallet balance caps the clawback")
	assert.Equal(t, credited-1000, shortfall)

	var refreshed User
	require.NoError(t, DB.First(&refreshed, user.Id).Error)
	assert.Zero(t, refreshed.Quota)

	var stored TopUp
	require.NoError(t, DB.Where("trade_no = ?", tradeNo).First(&stored).Error)
	assert.Equal(t, common.TopUpStatusRefunded, stored.Status)
	assert.Equal(t, "customer requested", stored.RefundReason)
	assert.Equal(t, 7, stored.RefundOperator)
	assert.NotZero(t, stored.RefundTime)

	summaries, err := GetUserInvoiceSummaries(user.Id)
	require.NoError(t, err)
	assert.Empty(t, summaries, "refunded orders must not remain invoiceable")

	_, deducted, shortfall, err = RefundTopUp(tradeNo, "customer requested", 7, "127.0.0.1")
	require.NoError(t, err)
	assert.Zero(t, deducted)
	assert.Zero(t, shortfall)
}

func TestApplyGatewayCumulativeRefundIsProportionalAndIdempotent(t *testing.T) {
	require.NoError(t, DB.AutoMigrate(&TopUpRefund{}))

	user := &User{
		Username: "gateway_refund_" + common.GetRandomString(8),
		AffCode:  "gateway_" + common.GetRandomString(6),
		Status:   common.UserStatusEnabled,
		Quota:    10_000_000,
	}
	require.NoError(t, DB.Create(user).Error)

	tradeNo := "gateway-" + common.GetRandomString(12)
	topUp := &TopUp{
		UserId:          user.Id,
		Amount:          10,
		Money:           100,
		Currency:        "CNY",
		TradeNo:         tradeNo,
		PaymentMethod:   "alipay_direct",
		PaymentProvider: PaymentProviderAlipay,
		CreateTime:      time.Now().Unix(),
		Status:          common.TopUpStatusSuccess,
	}
	require.NoError(t, DB.Create(topUp).Error)

	credited := int(10 * common.QuotaPerUnit)

	result, err := ApplyGatewayCumulativeRefund(tradeNo, PaymentProviderAlipay, "refund-1", decimal.NewFromInt(30), "partial")
	require.NoError(t, err)
	require.True(t, result.Applied)
	assert.Equal(t, credited*30/100, result.Deducted)
	assert.Equal(t, common.TopUpStatusSuccess, GetTopUpByTradeNo(tradeNo).Status)

	// A repeated notification with the same number applies nothing.
	result, err = ApplyGatewayRefund(tradeNo, PaymentProviderAlipay, "refund-1", decimal.NewFromInt(30), "partial")
	require.NoError(t, err)
	assert.True(t, result.AlreadyRefunded)
	assert.Zero(t, result.Deducted)

	// A newer cumulative total only claws back the increment, even if the
	// earlier notification had not been processed first.
	result, err = ApplyGatewayCumulativeRefund(tradeNo, PaymentProviderAlipay, "refund-2", decimal.NewFromInt(50), "partial")
	require.NoError(t, err)
	require.True(t, result.Applied)
	assert.Equal(t, credited*20/100, result.Deducted)

	var refunded float64
	require.NoError(t, DB.Model(&TopUpRefund{}).Where("trade_no = ?", tradeNo).
		Select("COALESCE(SUM(money), 0)").Scan(&refunded).Error)
	assert.Equal(t, 50.0, refunded)

	result, err = ApplyGatewayCumulativeRefund(tradeNo, PaymentProviderAlipay, "refund-3", decimal.NewFromInt(100), "full")
	require.NoError(t, err)
	require.True(t, result.Applied)
	assert.True(t, result.FullRefund)
	assert.Equal(t, common.TopUpStatusRefunded, GetTopUpByTradeNo(tradeNo).Status)
}

// TestInvoiceSummariesExcludeStripeWalletTopUps locks the rule that only money
// the customer really paid can be invoiced. A Stripe wallet top-up records the
// credited quota in units (100 units for a $800 charge), which is not a paid
// amount; a plan order through Stripe records its real price.
func TestInvoiceSummariesExcludeStripeWalletTopUps(t *testing.T) {
	require.NoError(t, DB.AutoMigrate(&InvoiceRequest{}, &TopUpRefund{}))
	// This file's tests do not share truncateTables, so the user and its rows
	// are unique and removed here.
	user := &User{
		Username: "invoice_summary_" + common.GetRandomString(8),
		AffCode:  "invoice_" + common.GetRandomString(6),
		Status:   common.UserStatusEnabled,
		Quota:    1_000_000,
	}
	require.NoError(t, DB.Create(user).Error)
	t.Cleanup(func() {
		DB.Exec("DELETE FROM invoice_requests WHERE user_id = ?", user.Id)
		DB.Exec("DELETE FROM top_up_refunds WHERE trade_no LIKE ?", "inv-%")
		DB.Exec("DELETE FROM top_ups WHERE user_id = ?", user.Id)
		DB.Exec("DELETE FROM users WHERE id = ?", user.Id)
	})
	wallet := &TopUp{
		UserId: user.Id, Amount: 100, Money: 100, Currency: "USD", TradeNo: "inv-stripe-wallet-" + common.GetRandomString(6),
		PaymentMethod: PaymentMethodStripe, PaymentProvider: PaymentProviderStripe,
		CreateTime: time.Now().Unix(), Status: common.TopUpStatusSuccess,
	}
	plan := &TopUp{
		UserId: user.Id, Amount: 0, Money: 15, Currency: "USD", TradeNo: "inv-stripe-plan-" + common.GetRandomString(6),
		PaymentMethod: PaymentMethodStripe, PaymentProvider: PaymentProviderStripe,
		CreateTime: time.Now().Unix(), Status: common.TopUpStatusSuccess,
	}
	epay := &TopUp{
		UserId: user.Id, Amount: 10, Money: 73, Currency: "CNY", TradeNo: "inv-epay-" + common.GetRandomString(6),
		PaymentMethod: "alipay", PaymentProvider: PaymentProviderEpay,
		CreateTime: time.Now().Unix(), Status: common.TopUpStatusSuccess,
	}
	require.NoError(t, DB.Create(&[]TopUp{*wallet, *plan, *epay}).Error)

	summaries, err := GetUserInvoiceSummaries(user.Id)
	require.NoError(t, err)
	require.Len(t, summaries, 2)
	assert.Equal(t, "CNY", summaries[0].Currency)
	assert.Equal(t, 73.0, summaries[0].AvailableAmount)
	assert.Equal(t, "USD", summaries[1].Currency)
	assert.Equal(t, 15.0, summaries[1].TotalPaid, "the wallet top-up's 100 units are not dollars paid")
	assert.Equal(t, 15.0, summaries[1].AvailableAmount)

	// A request is bounded by the paid amount, not by the credited units.
	issue := &InvoiceRequest{UserId: user.Id, Currency: "usd", InvoiceType: InvoiceTypePersonal, Title: "Buyer", Amount: 15.01}
	err = CreateInvoiceRequest(issue)
	require.ErrorIs(t, err, ErrInvoiceInsufficientAmount)
	issue.Amount = 15
	require.NoError(t, CreateInvoiceRequest(issue))
	issued, err := SetInvoiceRequestStatus(issue.Id, InvoiceStatusIssued, "INV-1", "", "", 1)
	require.NoError(t, err)
	assert.Equal(t, InvoiceStatusIssued, issued.Status)

	// Refunding the wallet top-up cannot invalidate that invoice, because its
	// money was never part of the invoiceable total.
	_, _, _, err = RefundTopUp(wallet.TradeNo, "customer requested", 7, "127.0.0.1")
	require.NoError(t, err)
	assert.Equal(t, common.TopUpStatusRefunded, GetTopUpByTradeNo(wallet.TradeNo).Status)
}

func TestPartialRefundReducesInvoiceableAndAvoidsDoubleClawbackAndVoidUnblocksRefund(t *testing.T) {
	require.NoError(t, DB.AutoMigrate(&InvoiceRequest{}, &TopUpRefund{}))

	user := &User{
		Username: "partial_inv_" + common.GetRandomString(8),
		AffCode:  "pinv_" + common.GetRandomString(6),
		Status:   common.UserStatusEnabled,
		Quota:    20_000_000,
	}
	require.NoError(t, DB.Create(user).Error)

	tradeNo := "partial-inv-" + common.GetRandomString(10)
	topUp := &TopUp{
		UserId:          user.Id,
		Amount:          10, // 5,000,000 quota
		Money:           100,
		Currency:        "CNY",
		TradeNo:         tradeNo,
		PaymentMethod:   PaymentMethodWxpayDirect,
		PaymentProvider: PaymentProviderWechatPay,
		CreateTime:      time.Now().Unix(),
		Status:          common.TopUpStatusSuccess,
	}
	require.NoError(t, DB.Create(topUp).Error)
	credited := int(10 * common.QuotaPerUnit)

	// 1) Partial gateway refund of 30 CNY reduces invoiceable balance to 70 CNY.
	res, err := ApplyGatewayRefund(tradeNo, PaymentProviderWechatPay, "wx-part-1-"+common.GetRandomString(6), decimal.NewFromInt(30), "partial 1")
	require.NoError(t, err)
	require.True(t, res.Applied)
	assert.Equal(t, credited*30/100, res.Deducted)

	summaries, err := GetUserInvoiceSummaries(user.Id)
	require.NoError(t, err)
	require.Len(t, summaries, 1)
	assert.Equal(t, 70.0, summaries[0].TotalPaid)
	assert.Equal(t, 70.0, summaries[0].AvailableAmount)

	// Over-claiming 80 CNY fails; claiming 70 CNY succeeds as pending.
	err = CreateInvoiceRequest(&InvoiceRequest{UserId: user.Id, Currency: "CNY", InvoiceType: InvoiceTypePersonal, Title: "Alice", Amount: 80})
	require.ErrorIs(t, err, ErrInvoiceInsufficientAmount)

	req70 := &InvoiceRequest{UserId: user.Id, Currency: "CNY", InvoiceType: InvoiceTypePersonal, Title: "Alice", Amount: 70}
	require.NoError(t, CreateInvoiceRequest(req70))

	// 2) Another 20 CNY partial refund drops net paid to 50 CNY; approving the
	// pending 70 CNY invoice must now be rejected.
	res, err = ApplyGatewayRefund(tradeNo, PaymentProviderWechatPay, "wx-part-2-"+common.GetRandomString(6), decimal.NewFromInt(20), "partial 2")
	require.NoError(t, err)
	require.True(t, res.Applied)
	_, err = SetInvoiceRequestStatus(req70.Id, InvoiceStatusIssued, "INV-70", "", "", 1)
	require.ErrorIs(t, err, ErrInvoiceInsufficientAmount)

	// Cancel pending 70, create and issue a 50 CNY invoice.
	require.NoError(t, CancelUserInvoiceRequest(req70.Id, user.Id))
	req50 := &InvoiceRequest{UserId: user.Id, Currency: "CNY", InvoiceType: InvoiceTypePersonal, Title: "Alice", Amount: 50}
	require.NoError(t, CreateInvoiceRequest(req50))
	issued, err := SetInvoiceRequestStatus(req50.Id, InvoiceStatusIssued, "INV-50", "", "", 1)
	require.NoError(t, err)
	assert.Equal(t, InvoiceStatusIssued, issued.Status)

	// 3) Operator refund is blocked until the issued invoice is voided (red-flushed).
	_, _, _, err = RefundTopUp(tradeNo, "remaining offline refund", 7, "127.0.0.1")
	require.Error(t, err)

	voided, err := SetInvoiceRequestStatus(req50.Id, InvoiceStatusVoided, "", "", "red-flushed", 1)
	require.NoError(t, err)
	assert.Equal(t, InvoiceStatusVoided, voided.Status)

	// 4) Operator refund now succeeds and claws back ONLY the remaining 50% quota.
	_, deducted, shortfall, err := RefundTopUp(tradeNo, "remaining offline refund", 7, "127.0.0.1")
	require.NoError(t, err)
	assert.Equal(t, credited*50/100, deducted)
	assert.Zero(t, shortfall)

	var refreshed User
	require.NoError(t, DB.First(&refreshed, user.Id).Error)
	assert.Equal(t, 20_000_000-credited, refreshed.Quota, "total clawed back across gateway + operator must equal 100% of credited quota")
}

func TestPartialRefundsDoNotDriftUnderFloatSum(t *testing.T) {
	require.NoError(t, DB.AutoMigrate(&TopUpRefund{}))

	user := &User{
		Username: "float_refund_" + common.GetRandomString(8),
		AffCode:  "flr_" + common.GetRandomString(6),
		Status:   common.UserStatusEnabled,
		Quota:    10_000_000,
	}
	require.NoError(t, DB.Create(user).Error)

	tradeNo := "float-refund-" + common.GetRandomString(10)
	require.NoError(t, DB.Create(&TopUp{
		UserId:          user.Id,
		Amount:          1,
		Money:           1.00,
		Currency:        "CNY",
		TradeNo:         tradeNo,
		PaymentMethod:   PaymentMethodWxpayDirect,
		PaymentProvider: PaymentProviderWechatPay,
		CreateTime:      time.Now().Unix(),
		Status:          common.TopUpStatusSuccess,
	}).Error)

	for i, part := range []string{"0.10", "0.70", "0.20"} {
		amt, err := decimal.NewFromString(part)
		require.NoError(t, err)
		res, err := ApplyGatewayRefund(tradeNo, PaymentProviderWechatPay, "fl-"+tradeNo+"-"+part, amt, "part")
		require.NoError(t, err)
		require.True(t, res.Applied)
		if i == 2 {
			assert.True(t, res.FullRefund)
		}
	}
	assert.Equal(t, common.TopUpStatusRefunded, GetTopUpByTradeNo(tradeNo).Status)
}

func TestSubscriptionRenewalPrevGroupAndRefundRevocation(t *testing.T) {
	require.NoError(t, DB.AutoMigrate(&SubscriptionPlan{}, &SubscriptionOrder{}, &UserSubscription{}, &TopUpRefund{}, &InvoiceRequest{}))

	user := &User{
		Username: "sub_ref_" + common.GetRandomString(8),
		AffCode:  "subr_" + common.GetRandomString(6),
		Status:   common.UserStatusEnabled,
		Group:    "default",
		Quota:    1_000_000,
	}
	require.NoError(t, DB.Create(user).Error)

	plan := &SubscriptionPlan{
		Title:         "VIP Monthly",
		PriceAmount:   10,
		Currency:      "USD",
		DurationUnit:  SubscriptionDurationMonth,
		DurationValue: 1,
		TotalAmount:   1000,
		UpgradeGroup:  "vip",
		Enabled:       true,
	}
	plan.NormalizeDefaults()
	require.NoError(t, DB.Create(plan).Error)

	order1 := &SubscriptionOrder{
		UserId: user.Id, PlanId: plan.Id, Money: 71.50,
		TradeNo: "SUBUSR-1-" + common.GetRandomString(8), PaymentMethod: PaymentMethodAlipayDirect,
		PaymentProvider: PaymentProviderAlipay, Status: common.TopUpStatusPending, CreateTime: time.Now().Unix(),
	}
	require.NoError(t, order1.Insert())
	require.NoError(t, CompleteSubscriptionOrder(order1.TradeNo, "", PaymentProviderAlipay, ""))

	// Renew while already in "vip"; sub #2 must inherit PrevUserGroup = "default".
	order2 := &SubscriptionOrder{
		UserId: user.Id, PlanId: plan.Id, Money: 71.50,
		TradeNo: "SUBUSR-2-" + common.GetRandomString(8), PaymentMethod: PaymentMethodAlipayDirect,
		PaymentProvider: PaymentProviderAlipay, Status: common.TopUpStatusPending, CreateTime: time.Now().Unix(),
	}
	require.NoError(t, order2.Insert())
	require.NoError(t, CompleteSubscriptionOrder(order2.TradeNo, "", PaymentProviderAlipay, ""))

	var sub2 UserSubscription
	require.NoError(t, DB.Where("order_trade_no = ?", order2.TradeNo).First(&sub2).Error)
	assert.Equal(t, "default", sub2.PrevUserGroup)

	// Gateway refund on order2 cancels sub2, keeps user in "vip" because sub1 is still active.
	res, err := ApplyGatewaySubscriptionRefund(order2.TradeNo, PaymentProviderAlipay, "sub-rf-2-"+common.GetRandomString(6), decimal.NewFromFloat(71.50), true, "Alipay refund")
	require.NoError(t, err)
	require.True(t, res.Applied)
	assert.True(t, res.FullRefund)
	assert.True(t, res.SubscriptionRevoked)

	var refreshed User
	require.NoError(t, DB.First(&refreshed, user.Id).Error)
	assert.Equal(t, "vip", refreshed.Group)
	assert.Equal(t, common.TopUpStatusRefunded, GetTopUpByTradeNo(order2.TradeNo).Status)

	// Operator refund on order1 cancels sub1 and reverts user back to "default".
	_, _, _, err = RefundTopUp(order1.TradeNo, "operator refund", 1, "127.0.0.1")
	require.NoError(t, err)
	require.NoError(t, DB.First(&refreshed, user.Id).Error)
	assert.Equal(t, "default", refreshed.Group)
	assert.Equal(t, common.TopUpStatusRefunded, GetSubscriptionOrderByTradeNo(order1.TradeNo).Status)
	assert.Equal(t, common.TopUpStatusRefunded, GetTopUpByTradeNo(order1.TradeNo).Status)

	summaries, err := GetUserInvoiceSummaries(user.Id)
	require.NoError(t, err)
	assert.Empty(t, summaries)
}
