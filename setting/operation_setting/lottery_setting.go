package operation_setting

import "github.com/QuantumNous/new-api/setting/config"

// LotterySetting controls availability of the daily lottery draw.
type LotterySetting struct {
	Enabled bool `json:"enabled"`
}

var lotterySetting = LotterySetting{
	Enabled: true,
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
