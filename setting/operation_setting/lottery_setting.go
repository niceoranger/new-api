package operation_setting

import "github.com/QuantumNous/new-api/setting/config"

// LotteryPrizeSetting is one configurable draw outcome. Quota is expressed in
// the project's quota units; Weight is relative to the other prizes.
type LotteryPrizeSetting struct {
	Label  string `json:"label"`
	Quota  int    `json:"quota"`
	Weight int    `json:"weight"`
}

// LotterySetting controls availability and economics of the daily lottery.
// DailyBudgetQuota caps the total quota paid out per draw date; zero disables
// the cap. An empty Prizes list keeps the built-in prize table.
type LotterySetting struct {
	Enabled          bool                  `json:"enabled"`
	Timezone         string                `json:"timezone"`
	DailyBudgetQuota int                   `json:"daily_budget_quota"`
	Prizes           []LotteryPrizeSetting `json:"prizes"`
}

var lotterySetting = LotterySetting{
	Enabled:          false,
	Timezone:         "Asia/Shanghai",
	DailyBudgetQuota: 0,
	Prizes:           []LotteryPrizeSetting{},
}

func init() {
	config.GlobalConfig.Register("lottery_setting", &lotterySetting)
}

func GetLotterySetting() *LotterySetting {
	return &lotterySetting
}

func IsLotteryEnabled() bool {
	return lotterySetting.Enabled
}
