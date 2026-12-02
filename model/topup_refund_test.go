package model

import (
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRefundTopUpClawsBackQuotaAndIsIdempotent(t *testing.T) {
	require.NoError(t, DB.AutoMigrate(&InvoiceRequest{}))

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
