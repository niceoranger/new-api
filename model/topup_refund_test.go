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
