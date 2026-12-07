package operation_setting

import (
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/config"
)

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

// SnapshotLotterySetting returns a consistent copy of the lottery settings
// under OptionMapRWMutex so concurrent option reloads cannot race with draws.
func SnapshotLotterySetting() LotterySetting {
	common.OptionMapRWMutex.RLock()
	defer common.OptionMapRWMutex.RUnlock()
	snapshot := lotterySetting
	snapshot.Prizes = slices.Clone(lotterySetting.Prizes)
	return snapshot
}

func IsLotteryEnabled() bool {
	return SnapshotLotterySetting().Enabled
}

const (
	LotteryPrizesOptionKey      = "lottery_setting.prizes"
	LotteryTimezoneOptionKey    = "lottery_setting.timezone"
	LotteryDailyBudgetOptionKey = "lottery_setting.daily_budget_quota"
)

// ValidateLotteryOption rejects a lottery setting that would let the draw pay
// out an unusable quota or split days in an unknown timezone. An empty prize
// list is valid and restores the built-in table.
func ValidateLotteryOption(key, value string) error {
	value = strings.TrimSpace(value)
	switch key {
	case LotteryPrizesOptionKey:
		if value == "" {
			return nil
		}
		var prizes []LotteryPrizeSetting
		if err := common.UnmarshalJsonStr(value, &prizes); err != nil {
			return common.NewMessage("Prizes must be a valid JSON array")
		}
		totalWeight := 0
		seenLabels := make(map[string]struct{}, len(prizes))
		for _, prize := range prizes {
			label := strings.TrimSpace(prize.Label)
			if label == "" {
				return common.NewMessage("Every prize needs a label")
			}
			if utf8.RuneCountInString(label) > 64 {
				return common.NewMessage("Prize label is too long")
			}
			if _, exists := seenLabels[label]; exists {
				return common.NewMessage("Duplicate prize label")
			}
			seenLabels[label] = struct{}{}
			if prize.Quota < 0 || prize.Quota > common.MaxWalletQuota {
				return common.NewMessage("Prize quota is out of range")
			}
			if prize.Weight <= 0 || prize.Weight > 1_000_000 {
				return common.NewMessage("Prize weight must be between 1 and 1000000")
			}
			totalWeight += prize.Weight
		}
		if len(prizes) > 0 && totalWeight <= 0 {
			return common.NewMessage("The total prize weight must be greater than 0")
		}
	case LotteryTimezoneOptionKey:
		if value == "" {
			return nil
		}
		if _, err := time.LoadLocation(value); err != nil {
			return common.NewMessage("Timezone is not a valid IANA timezone")
		}
	case LotteryDailyBudgetOptionKey:
		budget, err := strconv.Atoi(value)
		if err != nil || budget < 0 || budget > common.MaxWalletQuota {
			return common.NewMessage("Daily budget is out of range")
		}
	}
	return nil
}
