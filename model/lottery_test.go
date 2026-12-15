package model

import (
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLotteryBudgetAndConfiguredTimezone(t *testing.T) {
	require.NoError(t, DB.AutoMigrate(&LotteryRecord{}, &LotteryBudget{}))
	DB.Where("draw_date = ?", time.Now().In(time.UTC).Format("2006-01-02")).Delete(&LotteryBudget{})

	setting := operation_setting.GetLotterySetting()
	original := *setting
	t.Cleanup(func() {
		*setting = original
	})
	setting.Enabled = true
	setting.Timezone = "UTC"
	setting.DailyBudgetQuota = 100
	setting.Prizes = []operation_setting.LotteryPrizeSetting{
		{Label: "test.prize", Quota: 100, Weight: 1},
	}

	first := &User{Username: "lottery_first_" + common.GetRandomString(8), AffCode: "lottery_a_" + common.GetRandomString(6), Status: common.UserStatusEnabled}
	second := &User{Username: "lottery_second_" + common.GetRandomString(8), AffCode: "lottery_b_" + common.GetRandomString(6), Status: common.UserStatusEnabled}
	require.NoError(t, DB.Create(first).Error)
	require.NoError(t, DB.Create(second).Error)
	t.Cleanup(func() {
		DB.Where("user_id IN ?", []int{first.Id, second.Id}).Delete(&LotteryRecord{})
		DB.Where("draw_date = ?", time.Now().In(time.UTC).Format("2006-01-02")).Delete(&LotteryBudget{})
		DB.Delete(first)
		DB.Delete(second)
	})

	record, err := DrawLottery(first.Id)
	require.NoError(t, err)
	assert.Equal(t, 100, record.PrizeQuota)
	assert.Equal(t, time.Now().In(time.UTC).Format("2006-01-02"), record.DrawDate)

	_, err = DrawLottery(second.Id)
	assert.ErrorIs(t, err, ErrLotteryBudgetExceeded)
}

func TestLotteryProbabilityInvoicesAndSupportTicketLimits(t *testing.T) {
	require.NoError(t, DB.AutoMigrate(&InvoiceRequest{}, &SupportTicket{}, &SupportTicketMessage{}, &TopUpRefund{}))

	// 1. Lottery prizes expose computed ProbabilityPercent.
	setting := operation_setting.GetLotterySetting()
	original := *setting
	t.Cleanup(func() { *setting = original })
	setting.Prizes = []operation_setting.LotteryPrizeSetting{
		{Label: "small", Quota: 100, Weight: 3},
		{Label: "big", Quota: 500, Weight: 1},
	}
	prizes := GetLotteryPrizes()
	require.Len(t, prizes, 2)
	assert.Equal(t, 75.0, prizes[0].ProbabilityPercent)
	assert.Equal(t, 25.0, prizes[1].ProbabilityPercent)
	setting.Prizes[0].Weight = 99999
	assert.InDelta(t, 0.001, GetLotteryPrizes()[1].ProbabilityPercent, 1e-9)

	// 2. Invoice VAT special validation + pending cap + HasUncoveredIssuedInvoices.
	user := &User{Username: "inv_tkt_" + common.GetRandomString(8), AffCode: "it_" + common.GetRandomString(6), Status: common.UserStatusEnabled}
	require.NoError(t, DB.Create(user).Error)
	require.NoError(t, DB.Create(&TopUp{UserId: user.Id, Money: 500, Amount: 500, Currency: "CNY", TradeNo: "INVPAID_" + common.GetRandomString(6), Status: common.TopUpStatusSuccess}).Error)
	t.Cleanup(func() {
		DB.Where("user_id = ?", user.Id).Delete(&InvoiceRequest{})
		DB.Where("user_id = ?", user.Id).Delete(&TopUp{})
		DB.Where("user_id = ?", user.Id).Delete(&SupportTicket{})
		DB.Delete(user)
	})

	// Bad tax ID rejected.
	err := CreateInvoiceRequest(&InvoiceRequest{
		UserId: user.Id, Amount: 50, Currency: "CNY", InvoiceType: InvoiceTypeCompanyNormal,
		Title: "Acme Co", TaxNo: "123", Email: "finance@acme.test",
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "Invalid tax number format")

	// VAT special missing bank/address rejected.
	err = CreateInvoiceRequest(&InvoiceRequest{
		UserId: user.Id, Amount: 50, Currency: "CNY", InvoiceType: InvoiceTypeCompanySpecial,
		Title: "Acme Co", TaxNo: "91310000MA1FL8XQ30", Email: "finance@acme.test",
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "Company address")

	// Valid VAT special invoices hit pending cap at 3.
	for range maxPendingInvoicesPerUser {
		err = CreateInvoiceRequest(&InvoiceRequest{
			UserId: user.Id, Amount: 50, Currency: "CNY", InvoiceType: InvoiceTypeCompanySpecial,
			Title: "Acme Co", TaxNo: "91310000MA1FL8XQ30", Email: "finance@acme.test",
			CompanyAddress: "1 Test Rd", CompanyPhone: "021-12345678", BankName: "Test Bank", BankAccount: "6222000011112222",
		})
		require.NoError(t, err)
	}
	err = CreateInvoiceRequest(&InvoiceRequest{
		UserId: user.Id, Amount: 50, Currency: "CNY", InvoiceType: InvoiceTypePersonal,
		Title: "Alice", Email: "alice@acme.test",
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "Too many pending invoice requests")

	// Issued invoice exceeding paid total flags uncovered alert.
	require.NoError(t, DB.Create(&InvoiceRequest{
		UserId: user.Id, Amount: 600, Currency: "CNY", InvoiceType: InvoiceTypePersonal,
		Title: "Alice", Email: "alice@acme.test", Status: InvoiceStatusIssued,
	}).Error)
	uncovered, netPaid, issuedTotal, err := HasUncoveredIssuedInvoices(user.Id, "CNY")
	require.NoError(t, err)
	assert.True(t, uncovered)
	assert.Equal(t, 500.0, netPaid)
	assert.GreaterOrEqual(t, issuedTotal, 600.0)

	// 3. Support tickets enforce category allowlist and open-ticket cap.
	err = CreateSupportTicket(&SupportTicket{UserId: user.Id, Title: "Bad cat", Category: "invalid_category"}, "body")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "Invalid ticket category")
	for range MaxOpenTicketsPerUser {
		err = CreateSupportTicket(&SupportTicket{UserId: user.Id, Title: "Help", Category: "billing"}, "body")
		require.NoError(t, err)
	}
	err = CreateSupportTicket(&SupportTicket{UserId: user.Id, Title: "Too many", Category: "billing"}, "body")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "Too many open support tickets")
}
