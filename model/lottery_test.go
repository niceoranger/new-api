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
