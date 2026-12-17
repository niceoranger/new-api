package model

import (
	"context"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/glebarez/sqlite"
	mysqldriver "github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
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

	var deltas []int64
	require.NoError(t, DB.Model(&BillingEvent{}).Where("user_id = ? AND kind = ?", user.Id, "topup_refund").Pluck("delta_quota", &deltas).Error)
	assert.Equal(t, []int64{-1000}, deltas)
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

func TestSettleUserSubscriptionDeltaCapsOverrunAndReportsOverflow(t *testing.T) {
	require.NoError(t, DB.AutoMigrate(&UserSubscription{}))

	now := time.Now().Unix()
	sub := &UserSubscription{
		UserId:              42,
		PlanId:              1,
		AmountTotal:         1000,
		AmountUsed:          850,
		StartTime:           now - 60,
		EndTime:             now + 3600,
		Status:              "active",
		AllowWalletOverflow: true,
	}
	require.NoError(t, DB.Create(sub).Error)

	// Settlement overrun must cap AmountUsed at AmountTotal and return the exact overflow.
	res, err := SettleUserSubscriptionDelta(sub.Id, 250)
	require.NoError(t, err)
	assert.Equal(t, 42, res.UserId)
	assert.Equal(t, int64(150), res.Applied)
	assert.Equal(t, int64(100), res.Overflow)
	assert.True(t, res.AllowWalletOverflow)

	var stored UserSubscription
	require.NoError(t, DB.First(&stored, sub.Id).Error)
	assert.Equal(t, int64(1000), stored.AmountUsed)

	// Negative settlement delta refunds within bounds and never goes below zero.
	refundRes, err := SettleUserSubscriptionDelta(sub.Id, -1200)
	require.NoError(t, err)
	assert.Equal(t, int64(-1000), refundRes.Applied)
	assert.Zero(t, refundRes.Overflow)

	require.NoError(t, DB.First(&stored, sub.Id).Error)
	assert.Zero(t, stored.AmountUsed)
}

func TestCalcSubscriptionBalanceQuotaConvertsCNYUsingExchangeRate(t *testing.T) {
	common.OptionMapRWMutex.Lock()
	origRate := operation_setting.USDExchangeRate
	origQuotaPerUnit := common.QuotaPerUnit
	operation_setting.USDExchangeRate = 7.2
	common.QuotaPerUnit = 500000
	common.OptionMapRWMutex.Unlock()
	t.Cleanup(func() {
		common.OptionMapRWMutex.Lock()
		operation_setting.USDExchangeRate = origRate
		common.QuotaPerUnit = origQuotaPerUnit
		common.OptionMapRWMutex.Unlock()
	})

	usdQuota, err := calcSubscriptionBalanceQuota(10, "USD")
	require.NoError(t, err)
	assert.Equal(t, 5_000_000, usdQuota)

	cnyQuota, err := calcSubscriptionBalanceQuota(72, "CNY")
	require.NoError(t, err)
	assert.Equal(t, 5_000_000, cnyQuota, "72 CNY at 7.2 CNY/USD must deduct 10 USD worth of quota")
}

func TestDeleteOldLogBatchRespectsBatchLimit(t *testing.T) {
	require.NoError(t, LOG_DB.AutoMigrate(&Log{}))

	cutoff := int64(2_000_000)
	marker := "batch-cleanup-" + common.GetRandomString(6)
	for i := range 5 {
		require.NoError(t, LOG_DB.Create(&Log{
			UserId:    1,
			CreatedAt: cutoff - int64(100-i),
			Type:      LogTypeConsume,
			ModelName: marker,
		}).Error)
	}
	require.NoError(t, LOG_DB.Create(&Log{
		UserId:    1,
		CreatedAt: cutoff + 60,
		Type:      LogTypeConsume,
		ModelName: marker,
	}).Error)
	t.Cleanup(func() {
		LOG_DB.Where("model_name = ?", marker).Delete(&Log{})
	})

	deleted, err := DeleteOldLogBatch(context.Background(), cutoff, 2)
	require.NoError(t, err)
	assert.Equal(t, int64(2), deleted)

	var remainingOld int64
	require.NoError(t, LOG_DB.Model(&Log{}).Where("model_name = ? AND created_at < ?", marker, cutoff).Count(&remainingOld).Error)
	assert.Equal(t, int64(3), remainingOld, "only limit rows should be deleted per batch")

	var remainingNew int64
	require.NoError(t, LOG_DB.Model(&Log{}).Where("model_name = ? AND created_at >= ?", marker, cutoff).Count(&remainingNew).Error)
	assert.Equal(t, int64(1), remainingNew)
}

func TestRefundSucceedsAfterUserSelfDeletion(t *testing.T) {
	require.NoError(t, DB.AutoMigrate(&InvoiceRequest{}, &TopUpRefund{}, &DeletedIdentityHash{}, &UserSubscription{}))

	user := &User{
		Username: "deleted_refund_" + common.GetRandomString(8),
		Email:    "deleted_refund_" + common.GetRandomString(6) + "@example.com",
		AffCode:  "delref_" + common.GetRandomString(6),
		Status:   common.UserStatusEnabled,
		Quota:    5_000_000,
	}
	require.NoError(t, DB.Create(user).Error)

	gatewayTradeNo := "del-gw-" + common.GetRandomString(10)
	require.NoError(t, DB.Create(&TopUp{
		UserId:          user.Id,
		Amount:          10,
		Money:           100,
		Currency:        "CNY",
		TradeNo:         gatewayTradeNo,
		PaymentMethod:   PaymentMethodAlipayDirect,
		PaymentProvider: PaymentProviderAlipay,
		CreateTime:      time.Now().Unix(),
		Status:          common.TopUpStatusSuccess,
	}).Error)

	opTradeNo := "del-op-" + common.GetRandomString(10)
	require.NoError(t, DB.Create(&TopUp{
		UserId:          user.Id,
		Amount:          10,
		Money:           100,
		Currency:        "CNY",
		TradeNo:         opTradeNo,
		PaymentMethod:   PaymentMethodAlipayDirect,
		PaymentProvider: PaymentProviderAlipay,
		CreateTime:      time.Now().Unix(),
		Status:          common.TopUpStatusSuccess,
	}).Error)

	require.NoError(t, DB.Delete(user).Error)

	gwRes, err := ApplyGatewayRefund(gatewayTradeNo, PaymentProviderAlipay, "gw-ref-deleted-1", decimal.NewFromInt(100), "after self-delete")
	require.NoError(t, err)
	assert.True(t, gwRes.Applied)
	assert.Zero(t, gwRes.Deducted)
	assert.Equal(t, int(10*common.QuotaPerUnit), gwRes.Shortfall)
	assert.Equal(t, common.TopUpStatusRefunded, GetTopUpByTradeNo(gatewayTradeNo).Status)

	_, deducted, shortfall, err := RefundTopUp(opTradeNo, "operator refund after self-delete", 1, "127.0.0.1")
	require.NoError(t, err)
	assert.Zero(t, deducted)
	assert.Equal(t, int(10*common.QuotaPerUnit), shortfall)
	assert.Equal(t, common.TopUpStatusRefunded, GetTopUpByTradeNo(opTradeNo).Status)
}

func TestSelfDeleteTombstonePreventsReRegisterBonusFarming(t *testing.T) {
	require.NoError(t, DB.AutoMigrate(&DeletedIdentityHash{}, &UserSubscription{}, &TopUp{}, &LotteryRecord{}, &LotteryBudget{}, &Checkin{}))

	oldNewUserQuota := common.QuotaForNewUser
	common.QuotaForNewUser = 10000
	t.Cleanup(func() { common.QuotaForNewUser = oldNewUserQuota })

	email := "farm_" + common.GetRandomString(8) + "@example.com"
	u1 := &User{
		Username: "farm1_" + common.GetRandomString(6),
		Password: "password123",
		Email:    email,
	}
	require.NoError(t, u1.Insert(0))
	assert.Equal(t, 10000, u1.Quota)
	assert.False(t, u1.PromoIneligible)

	require.NoError(t, DB.Create(&UserSubscription{
		UserId:    u1.Id,
		PlanId:    1,
		Status:    "active",
		StartTime: time.Now().Unix(),
		EndTime:   time.Now().Add(24 * time.Hour).Unix(),
	}).Error)

	_, err := u1.delete(nil)
	require.NoError(t, err)

	var activeSubs int64
	require.NoError(t, DB.Model(&UserSubscription{}).Where("user_id = ? AND status = ?", u1.Id, "active").Count(&activeSubs).Error)
	assert.Zero(t, activeSubs)

	u2 := &User{
		Username: "farm2_" + common.GetRandomString(6),
		Password: "password123",
		Email:    email,
	}
	require.NoError(t, u2.Insert(0))
	assert.True(t, u2.PromoIneligible)
	assert.Zero(t, u2.Quota)

	eligible, err := IsUserPromoEligible(u2.Id)
	require.NoError(t, err)
	assert.False(t, eligible)

	require.NoError(t, DB.Create(&TopUp{
		UserId:     u2.Id,
		Amount:     10,
		Money:      10,
		Currency:   "CNY",
		TradeNo:    "paid-unlock-" + common.GetRandomString(8),
		CreateTime: time.Now().Unix(),
		Status:     common.TopUpStatusSuccess,
	}).Error)
	eligible, err = IsUserPromoEligible(u2.Id)
	require.NoError(t, err)
	assert.True(t, eligible)
}

// This matrix deliberately removes columns to simulate a legacy schema.
// Never run migrations on the database named in the caller's DSN.
func commercialMatrixDatabase(t *testing.T, engine common.DatabaseType, dsn string, driver gorm.Dialector) *gorm.DB {
	t.Helper()
	open := func(driver gorm.Dialector) *gorm.DB {
		db, err := gorm.Open(driver, &gorm.Config{})
		require.NoError(t, err)
		conn, err := db.DB()
		require.NoError(t, err)
		t.Cleanup(func() { assert.NoError(t, conn.Close()) })
		return db
	}
	admin := open(driver)
	if engine == common.DatabaseTypeSQLite {
		conn, err := admin.DB()
		require.NoError(t, err)
		conn.SetMaxOpenConns(1)
		return admin
	}
	name := fmt.Sprintf("commercial_test_%d", time.Now().UnixNano())
	table := clause.Table{Name: name}
	require.NoError(t, admin.Exec("CREATE DATABASE ?", table).Error)
	t.Cleanup(func() { assert.NoError(t, admin.Exec("DROP DATABASE ?", table).Error) })
	if engine == common.DatabaseTypeMySQL {
		cfg, err := mysqldriver.ParseDSN(dsn)
		require.NoError(t, err)
		cfg.DBName = name
		driver = mysql.Open(cfg.FormatDSN())
	} else {
		cfg, err := pgx.ParseConfig(dsn)
		require.NoError(t, err)
		cfg.Database = name
		cfg.DefaultQueryExecMode = pgx.QueryExecModeSimpleProtocol
		driver = postgres.New(postgres.Config{Conn: stdlib.OpenDB(*cfg)})
	}
	db := open(driver)
	require.Equal(t, name, db.Migrator().CurrentDatabase())
	return db
}

func TestCommercialHardeningDatabaseMatrix(t *testing.T) {
	dialects := []struct {
		name      common.DatabaseType
		env       string
		dialector func(string) gorm.Dialector
	}{
		{name: common.DatabaseTypeSQLite, dialector: func(string) gorm.Dialector { return sqlite.Open(":memory:") }},
		{name: common.DatabaseTypeMySQL, env: "TEST_MYSQL_DSN", dialector: func(dsn string) gorm.Dialector { return mysql.Open(dsn) }},
		{name: common.DatabaseTypePostgreSQL, env: "TEST_POSTGRES_DSN", dialector: func(dsn string) gorm.Dialector {
			return postgres.New(postgres.Config{DSN: dsn, PreferSimpleProtocol: true})
		}},
	}

	models := []any{
		&User{}, &DeletedIdentityHash{}, &TopUp{}, &TopUpRefund{}, &InvoiceRequest{}, &BillingEvent{}, &LocalBillingHold{}, &DataNodeReservation{},
		&SubscriptionPlan{}, &SubscriptionOrder{}, &UserSubscription{},
		&SupportTicket{}, &SupportTicketMessage{}, &Checkin{}, &Midjourney{},
		&Channel{}, &Ability{}, &TwoFA{}, &CustomOAuthProvider{},
		&UserAccessToken{}, &UserSession{}, &Token{}, &Log{},
	}

	for _, d := range dialects {
		t.Run(string(d.name), func(t *testing.T) {
			dsn := ""
			if d.env != "" {
				dsn = strings.TrimSpace(os.Getenv(d.env))
				if dsn == "" {
					t.Skip(d.env + " is not configured")
				}
			}
			db := commercialMatrixDatabase(t, d.name, dsn, d.dialector(dsn))

			prevDB, prevLogDB := DB, LOG_DB
			prevMain, prevLog := common.MainDatabaseType(), common.LogDatabaseType()
			prevSecret, prevCfg := common.CryptoSecret, common.CryptoSecretConfigured
			DB, LOG_DB = db, db
			common.SetDatabaseTypes(d.name, d.name)
			initCol()
			common.CryptoSecret = "matrix-test-secret-0123456789abcdef"
			common.CryptoSecretConfigured = true
			t.Cleanup(func() {
				DB, LOG_DB = prevDB, prevLogDB
				common.SetDatabaseTypes(prevMain, prevLog)
				initCol()
				common.CryptoSecret = prevSecret
				common.CryptoSecretConfigured = prevCfg
			})

			verQuery := "SELECT version()"
			if d.name == common.DatabaseTypeSQLite {
				verQuery = "SELECT sqlite_version()"
			}
			var version string
			require.NoError(t, db.Raw(verQuery).Scan(&version).Error)
			t.Logf("database=%s version=%s", d.name, version)

			// 1. Fresh AutoMigrate + 2nd idempotent run.
			require.NoError(t, db.AutoMigrate(models...))
			require.NoError(t, db.AutoMigrate(models...))

			// 2. Simulate upgrading from a pre-change schema (existing rows without new columns/table).
			legacyUser := &User{
				Username: "legacy_u_" + common.GetRandomString(6),
				AffCode:  "leg_" + common.GetRandomString(6),
				Email:    "legacy_" + common.GetRandomString(6) + "@example.test",
				Status:   common.UserStatusEnabled,
				Quota:    500000,
			}
			require.NoError(t, db.Create(legacyUser).Error)
			if d.name != common.DatabaseTypeSQLite {
				require.NoError(t, db.Migrator().DropTable(&DeletedIdentityHash{}))
				require.NoError(t, db.Migrator().DropColumn(&User{}, "promo_ineligible"))
				require.NoError(t, db.Migrator().DropColumn(&InvoiceRequest{}, "company_address"))
				require.NoError(t, db.Migrator().DropColumn(&InvoiceRequest{}, "company_phone"))
				require.NoError(t, db.Migrator().DropColumn(&InvoiceRequest{}, "bank_name"))
				require.NoError(t, db.Migrator().DropColumn(&InvoiceRequest{}, "bank_account"))
				require.NoError(t, db.AutoMigrate(models...))
				require.NoError(t, db.AutoMigrate(models...))
				var afterUpgrade User
				require.NoError(t, db.First(&afterUpgrade, legacyUser.Id).Error)
				assert.Equal(t, legacyUser.Username, afterUpgrade.Username)
				assert.Equal(t, 500000, afterUpgrade.Quota)
				assert.False(t, afterUpgrade.PromoIneligible)
			}

			t.Run("zero_reward_and_ticket_cap", func(t *testing.T) {
				checkin := operation_setting.GetCheckinSetting()
				prev := *checkin
				t.Cleanup(func() { *checkin = prev })
				*checkin = operation_setting.CheckinSetting{Enabled: true, MinQuota: 0, MaxQuota: 0}
				record, err := UserCheckin(legacyUser.Id)
				require.NoError(t, err)
				assert.Zero(t, record.QuotaAwarded)
				_, err = UserCheckin(legacyUser.Id)
				require.ErrorContains(t, err, "Already checked in today")
				var u User
				require.NoError(t, db.First(&u, legacyUser.Id).Error)
				assert.Equal(t, legacyUser.Quota, u.Quota)

				submit := func() error { return CreateSupportTicket(&SupportTicket{UserId: u.Id, Title: "Example"}, "question") }
				for range MaxOpenTicketsPerUser - 1 {
					require.NoError(t, submit())
				}
				start := make(chan struct{})
				var results [2]error
				var wg sync.WaitGroup
				for i := range results {
					wg.Go(func() { <-start; results[i] = submit() })
				}
				close(start)
				wg.Wait()
				if results[0] != nil {
					results[0], results[1] = results[1], results[0]
				}
				require.NoError(t, results[0])
				require.ErrorContains(t, results[1], "Too many open support tickets")
				var tickets []SupportTicket
				require.NoError(t, db.Where("user_id = ?", u.Id).Find(&tickets).Error)
				require.Len(t, tickets, MaxOpenTicketsPerUser)
				msgs, _, err := ListSupportTicketMessagePage(tickets[0].Id, 0, nil, 1)
				require.NoError(t, err)
				require.Len(t, msgs, 1)
				require.NoError(t, MarkSupportTicketRead(msgs[0], u.Id, true))
				var ticket SupportTicket
				require.NoError(t, db.First(&ticket, tickets[0].Id).Error)
				assert.Equal(t, msgs[0].CreatedAt, ticket.AdminLastReadAt)
			})

			t.Run("currency_snapshot", func(t *testing.T) {
				require.NoError(t, PurgeSubscriptionPlanCache())
				t.Cleanup(func() { require.NoError(t, PurgeSubscriptionPlanCache()) })
				plan := &SubscriptionPlan{MaxPurchasePerUser: 1, Title: "CNY", Currency: "CNY", PriceAmount: 99, DurationUnit: SubscriptionDurationMonth, DurationValue: 1, TotalAmount: 1000, Enabled: true}
				require.NoError(t, db.Create(plan).Error)
				order := &SubscriptionOrder{UserId: legacyUser.Id, PlanId: plan.Id, Money: 99, Currency: "CNY", TradeNo: "matrix-stripe", PaymentProvider: PaymentProviderStripe, PaymentMethod: PaymentMethodStripe, Status: common.TopUpStatusPending}
				require.NoError(t, order.Insert())
				require.NoError(t, db.Model(plan).Update("currency", "USD").Error)
				require.NoError(t, PurgeSubscriptionPlanCache())
				require.NoError(t, CompleteSubscriptionOrder(order.TradeNo, "", PaymentProviderStripe, ""))
				var mirror TopUp
				require.NoError(t, db.Where("trade_no = ?", order.TradeNo).First(&mirror).Error)
				assert.Equal(t, "CNY", mirror.Currency)
				assert.Equal(t, 99.0, mirror.Money)

				late := *order
				late.Id, late.TradeNo, late.Status = 0, "late-payment", common.TopUpStatusExpired
				require.NoError(t, db.Create(&late).Error)
				require.NoError(t, CompleteSubscriptionOrder(late.TradeNo, "receipt", PaymentProviderStripe, ""))
				require.Equal(t, SubscriptionOrderPaidPendingReview, GetSubscriptionOrderByTradeNo(late.TradeNo).Status)
				for range 2 {
					require.NoError(t, ApprovePaidSubscriptionOrder(late.TradeNo))
				}
				var fulfilled int64
				require.NoError(t, db.Model(&UserSubscription{}).Where("order_trade_no = ?", late.TradeNo).Count(&fulfilled).Error)
				assert.EqualValues(t, 1, fulfilled)
				assert.Equal(t, "receipt", GetSubscriptionOrderByTradeNo(late.TradeNo).ProviderPayload)
			})

			t.Run("legacy_currency", func(t *testing.T) {
				plan := &SubscriptionPlan{Title: "Legacy", Currency: "CNY", PriceAmount: 99}
				require.NoError(t, db.Create(plan).Error)
				orders := []SubscriptionOrder{
					{UserId: legacyUser.Id, PlanId: plan.Id, Money: 99, TradeNo: "legacy-stripe", PaymentProvider: PaymentProviderStripe, Status: common.TopUpStatusPending},
					{UserId: legacyUser.Id, PlanId: plan.Id, Money: 99, TradeNo: "legacy-creem", PaymentProvider: PaymentProviderCreem, Status: common.TopUpStatusExpired},
					{UserId: legacyUser.Id, Money: 99, TradeNo: "missing-plan", PaymentProvider: PaymentProviderStripe, Status: common.TopUpStatusExpired},
					{UserId: legacyUser.Id, PlanId: plan.Id, Money: 99, TradeNo: "snapshot-usd", PaymentProvider: PaymentProviderStripe, Status: common.TopUpStatusPending, Currency: "USD"},
				}
				require.NoError(t, db.Create(&orders).Error)
				for _, tc := range []struct {
					status   string
					page     int
					tradeNo  string
					currency string
				}{
					{common.TopUpStatusPending, 1, "snapshot-usd", "USD"},
					{common.TopUpStatusPending, 2, "legacy-stripe", "CNY"},
					{common.TopUpStatusExpired, 1, "missing-plan", "USD"},
					{common.TopUpStatusExpired, 2, "legacy-creem", "CNY"},
				} {
					list, total, err := ListSubscriptionOrders(&common.PageInfo{Page: tc.page, PageSize: 1}, tc.status, "")
					require.NoError(t, err)
					assert.EqualValues(t, 2, total)
					require.Len(t, list, 1)
					assert.Equal(t, tc.tradeNo, list[0].TradeNo)
					assert.Equal(t, tc.currency, list[0].Currency)
				}
				assert.Empty(t, GetSubscriptionOrderByTradeNo("legacy-stripe").Currency)

				refund, err := ApplyGatewaySubscriptionRefund("legacy-creem", PaymentProviderCreem, "early-refund", decimal.NewFromInt(99), false, "refund")
				require.NoError(t, err)
				assert.Equal(t, "CNY", refund.Currency)

				// A partial refund can be the first record of the payment currency.
				require.NoError(t, db.Create(&SubscriptionOrder{UserId: legacyUser.Id, PlanId: plan.Id, Money: 99, TradeNo: "no-mirror", PaymentProvider: PaymentProviderCreem, Status: common.TopUpStatusSuccess}).Error)
				refund, err = ApplyGatewaySubscriptionRefund("no-mirror", PaymentProviderCreem, "no-mirror-refund", decimal.NewFromInt(9), false, "refund")
				require.NoError(t, err)
				require.True(t, refund.Applied)
				assert.False(t, refund.FullRefund)
				assert.Equal(t, "CNY", refund.Currency)

				// A pre-upgrade payment recorded its currency only in the invoice ledger.
				page := &common.PageInfo{Page: 1, PageSize: 1}
				_, previousPaid, err := ListSubscriptionOrders(page, common.TopUpStatusSuccess, PaymentProviderStripe)
				require.NoError(t, err)
				require.NoError(t, db.Model(&orders[0]).Update("status", common.TopUpStatusSuccess).Error)
				require.NoError(t, db.Create(&TopUp{UserId: legacyUser.Id, TradeNo: "legacy-stripe", Money: 99, Currency: "CNY", PaymentProvider: PaymentProviderStripe, Status: common.TopUpStatusSuccess}).Error)
				require.NoError(t, db.Model(plan).Update("currency", "USD").Error)
				refund, err = ApplyGatewaySubscriptionRefund("no-mirror", PaymentProviderCreem, "no-mirror-refund", decimal.NewFromInt(9), false, "refund")
				require.NoError(t, err)
				assert.True(t, refund.AlreadyRefunded)
				assert.Equal(t, "CNY", refund.Currency)
				list, total, err := ListSubscriptionOrders(page, common.TopUpStatusSuccess, PaymentProviderStripe)
				require.NoError(t, err)
				assert.Equal(t, previousPaid+1, total)
				require.Len(t, list, 1)
				assert.Equal(t, "legacy-stripe", list[0].TradeNo)
				assert.Equal(t, "CNY", list[0].Currency)
				refund, err = ApplyGatewaySubscriptionRefund("legacy-creem", PaymentProviderCreem, "early-refund", decimal.NewFromInt(99), false, "refund")
				require.NoError(t, err)
				assert.True(t, refund.AlreadyRefunded)
				assert.Equal(t, "CNY", refund.Currency)
				for i := range 2 {
					refund, err = ApplyGatewaySubscriptionRefund("legacy-stripe", PaymentProviderStripe, "partial-refund", decimal.NewFromInt(9), false, "refund")
					require.NoError(t, err)
					assert.Equal(t, i == 1, refund.AlreadyRefunded)
					assert.Equal(t, "CNY", refund.Currency)
				}
				assert.Empty(t, GetSubscriptionOrderByTradeNo("legacy-stripe").Currency)
			})

			t.Run("group_expiry", func(t *testing.T) {
				u := &User{Username: "matrix_groups", Group: "svip", AffCode: "group1", Status: common.UserStatusEnabled}
				require.NoError(t, db.Create(u).Error)
				now := GetDBTimestamp()
				subs := []UserSubscription{
					{UserId: u.Id, PlanId: 1, StartTime: now - 7200, EndTime: now + 3600, Status: "active", UpgradeGroup: "vip", PrevUserGroup: "default"},
					{UserId: u.Id, PlanId: 2, StartTime: now - 3600, EndTime: now + 1800, Status: "active", UpgradeGroup: "svip", PrevUserGroup: "vip"},
					{UserId: u.Id, PlanId: 3, StartTime: now - 900, EndTime: now - 10, Status: "active", UpgradeGroup: "pro"},
				}
				require.NoError(t, db.Create(&subs).Error)
				count, err := ExpireDueSubscriptions(100)
				require.NoError(t, err)
				assert.Equal(t, 1, count)
				require.NoError(t, db.First(u, u.Id).Error)
				assert.Equal(t, "svip", u.Group)
				require.NoError(t, db.Model(&UserSubscription{}).Where("user_id = ?", u.Id).Update("end_time", now-1).Error)
				count, err = ExpireDueSubscriptions(100)
				require.NoError(t, err)
				assert.Equal(t, 2, count)
				require.NoError(t, db.First(u, u.Id).Error)
				assert.Equal(t, "default", u.Group)
			})

			t.Run("wallet ledger", func(t *testing.T) {
				user := &User{Username: "ledger_" + common.GetRandomString(8), AffCode: common.GetRandomString(6), Status: common.UserStatusEnabled}
				require.NoError(t, db.Create(user).Error)
				tradeNo := "ledger-" + common.GetRandomString(12)
				quota := 1000
				require.NoError(t, db.Create(&TopUp{
					UserId: user.Id, TradeNo: tradeNo, Amount: 1, Money: 100, Currency: "CNY", ExactQuota: &quota,
					PaymentMethod: PaymentMethodAlipayDirect, PaymentProvider: PaymentProviderAlipay, Status: common.TopUpStatusPending,
				}).Error)
				for _, duplicate := range []bool{false, true} {
					done, err := RechargeDirectPay(tradeNo, PaymentProviderAlipay, "")
					require.NoError(t, err)
					assert.Equal(t, duplicate, done)
					res, err := ApplyGatewayRefund(tradeNo, PaymentProviderAlipay, tradeNo+"-1", decimal.NewFromInt(30), "partial")
					require.NoError(t, err)
					assert.Equal(t, duplicate, res.AlreadyRefunded)
				}
				_, err := ApplyGatewayCumulativeRefund(tradeNo, PaymentProviderAlipay, tradeNo+"-2", decimal.NewFromInt(50), "partial")
				require.NoError(t, err)
				_, _, _, err = RefundTopUp(tradeNo, "remainder", 1, "")
				require.NoError(t, err)
				var events []BillingEvent
				require.NoError(t, db.Where("user_id = ?", user.Id).Order("id").Find(&events).Error)
				want := []struct {
					kind           string
					delta, balance int64
				}{
					{"topup", 1000, 1000},
					{"topup_refund", -300, 700},
					{"topup_refund", -200, 500},
					{"topup_refund", -500, 0},
				}
				require.Len(t, events, len(want))
				for i, expected := range want {
					assert.Equal(t, expected.kind, events[i].Kind)
					assert.Equal(t, expected.delta, events[i].DeltaQuota)
					assert.Equal(t, expected.balance, events[i].UserBalanceAfter)
				}
			})

			// 3. Soft-deleted user gateway refund + tombstone + VAT special invoice + encrypted channel key.
			tradeNo := "M3DB-" + common.GetRandomString(10)
			require.NoError(t, db.Create(&TopUp{
				UserId: legacyUser.Id, Amount: 1, Money: 100, Currency: "CNY",
				TradeNo: tradeNo, PaymentMethod: PaymentMethodAlipayDirect, PaymentProvider: PaymentProviderAlipay,
				CreateTime: time.Now().Unix(), Status: common.TopUpStatusSuccess,
			}).Error)
			require.NoError(t, CreateInvoiceRequest(&InvoiceRequest{
				UserId: legacyUser.Id, Amount: 50, Currency: "CNY", InvoiceType: InvoiceTypeCompanySpecial,
				Title: "Matrix Co", TaxNo: "91310000MA1FL8XQ30", Email: "fin@matrix.test",
				CompanyAddress: "1 Matrix Way", CompanyPhone: "021-88889999", BankName: "Matrix Bank", BankAccount: "622288889999",
			}))
			require.NoError(t, db.Delete(legacyUser).Error)
			res, err := ApplyGatewayRefund(tradeNo, PaymentProviderAlipay, "ref-"+tradeNo, decimal.NewFromInt(100), "chargeback")
			require.NoError(t, err)
			assert.True(t, res.Applied)
			assert.True(t, res.FullRefund)

			ch := Channel{Type: constant.ChannelTypeOpenAI, Name: "m3db-ch-" + common.GetRandomString(4), Key: "sk-matrix-secret", Status: common.ChannelStatusEnabled, Models: "gpt-4o", Group: "default"}
			require.NoError(t, ch.Insert())
			loadedCh, err := GetChannelById(ch.Id, true)
			require.NoError(t, err)
			assert.Equal(t, "sk-matrix-secret", loadedCh.Key)
			_, err = UpdateChannelLocked(ch.Id, func(c *Channel) error {
				c.Key = "sk-matrix-rotated"
				return nil
			})
			require.NoError(t, err)
			loadedCh, err = GetChannelById(ch.Id, true)
			require.NoError(t, err)
			assert.Equal(t, "sk-matrix-rotated", loadedCh.Key)

			// 4. Open billing hold guard, backfill migration, plaintext channel key migration, and soft-deleted user sweeper/invoice.
			t.Run("open_holds_and_migrations", func(t *testing.T) {
				holdUser := &User{
					Username:    "hold_u_" + common.GetRandomString(6),
					AffCode:     "hld_" + common.GetRandomString(6),
					Status:      common.UserStatusEnabled,
					Group:       "default",
					Quota:       1000,
					AuthVersion: 1,
				}
				require.NoError(t, db.Create(holdUser).Error)
				holdNow := time.Now().Unix()
				holdSID := "hld-sid-" + common.GetRandomString(6)
				require.NoError(t, CreateUserSession(&UserSession{
					SID: holdSID, UserID: holdUser.Id, Version: 1, UserAuthVersion: 1,
					Status: UserSessionStatusActive, RefreshHash: "hld-hash-" + holdSID,
					LoginMethod: "password", LastActiveAt: holdNow, ExpiresAt: holdNow + 3600,
				}))
				holdToken := &Token{UserId: holdUser.Id, Key: "hld-tok-" + common.GetRandomString(6), Status: common.TokenStatusEnabled, RemainQuota: 1000, ExpiredTime: -1}
				require.NoError(t, db.Create(holdToken).Error)
				holdTrade := "HOLD-" + common.GetRandomString(8)
				require.NoError(t, db.Create(&TopUp{
					UserId: holdUser.Id, TradeNo: holdTrade, Amount: 1, Money: 10, Currency: "CNY",
					PaymentMethod: PaymentMethodAlipayDirect, PaymentProvider: PaymentProviderAlipay,
					CreateTime: holdNow, Status: common.TopUpStatusSuccess,
				}).Error)

				lb := LocalBilling{ID: "hold-req-" + common.GetRandomString(6), UserID: holdUser.Id, TokenID: holdToken.Id}
				_, err := lb.Reserve(200, true, false, 0)
				require.NoError(t, err)
				_, _, _, err = RefundTopUp(holdTrade, "blocked", 1, "")
				require.ErrorContains(t, err, "Cannot refund while the user has active in-flight requests")
				_, err = DeleteUserForSession(AuthSessionIdentity{
					UserID: holdUser.Id, SessionID: holdSID, UserAuthVersion: 1, SessionVersion: 1,
				})
				require.ErrorIs(t, err, ErrAccountHasPendingFinancialRecords)

				// Simulate upgrading from a schema without local_billing_holds by deleting the row and running the backfill.
				require.NoError(t, db.Where("request_id = ?", lb.ID).Delete(&LocalBillingHold{}).Error)
				require.NoError(t, migrateOpenLocalBillingHolds(false))
				require.NoError(t, migrateOpenLocalBillingHolds(false))
				var backfilled LocalBillingHold
				require.NoError(t, db.Where("request_id = ?", lb.ID).First(&backfilled).Error)
				assert.EqualValues(t, 200, backfilled.HeldQuota)

				// Soft-deleted user's expired hold still releases cleanly via Unscoped.
				require.NoError(t, db.Delete(holdUser).Error)
				var sweeper LocalBillingSweeper
				released, err := sweeper.Sweep(time.Now().Unix()+7200, 3600, 100)
				require.NoError(t, err)
				assert.Equal(t, 1, released)
				var restored User
				require.NoError(t, db.Unscoped().First(&restored, holdUser.Id).Error)
				assert.Equal(t, 1000, restored.Quota)

				// Soft-deleted user's username resolves in populateUsernamesForIds and invoice status update succeeds.
				names := populateUsernamesForIds([]int{holdUser.Id})
				assert.Equal(t, holdUser.Username, names[holdUser.Id])

				// Raw plaintext channel key is encrypted idempotently by migratePlaintextChannelKeys.
				require.NoError(t, db.Table("channels").Create(map[string]any{
					"type": constant.ChannelTypeOpenAI, "name": "raw-plain-" + common.GetRandomString(4),
					"key": "sk-legacy-plaintext", "status": common.ChannelStatusEnabled,
					"models": "gpt-4o", "group": "default", "created_time": time.Now().Unix(),
				}).Error)
				require.NoError(t, migratePlaintextChannelKeys())
				require.NoError(t, migratePlaintextChannelKeys())
				var rawKey string
				require.NoError(t, db.Table("channels").Select(commonKeyCol).Where("name LIKE 'raw-plain-%'").Order("id DESC").Limit(1).Scan(&rawKey).Error)
				assert.True(t, strings.HasPrefix(rawKey, "enc:v1:"), "expected encrypted key, got %q", rawKey)
			})
		})
	}
}
