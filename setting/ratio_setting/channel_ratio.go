package ratio_setting

import (
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/QuantumNous/new-api/common"
)

// ChannelModelRatioOption discounts the model-level expression only. The
// operator's model price and group ratios remain independently editable.
const ChannelModelRatioOption = "ChannelModelRatio"

type channelModelRatios map[string]map[int]float64

var channelRatios atomic.Pointer[channelModelRatios]

func ParseChannelModelRatios(value string) (channelModelRatios, error) {
	var input map[string]map[string]float64
	if err := common.UnmarshalJsonStr(value, &input); err != nil || input == nil {
		return nil, common.NewMessage("Invalid channel multipliers")
	}
	ratios := make(channelModelRatios, len(input))
	for name, entries := range input {
		if name == "" || name != strings.TrimSpace(name) || len(entries) == 0 {
			return nil, common.NewMessage("Invalid channel multipliers")
		}
		byID := make(map[int]float64, len(entries))
		for key, ratio := range entries {
			id, err := strconv.Atoi(key)
			if err != nil || id <= 0 || strconv.Itoa(id) != key || !(ratio > 0 && ratio <= 1) {
				return nil, common.NewMessage("Invalid channel multipliers")
			}
			byID[id] = ratio
		}
		ratios[name] = byID
	}
	return ratios, nil
}

func LoadChannelModelRatios(value string) error {
	ratios, err := ParseChannelModelRatios(value)
	if err != nil {
		return err
	}
	channelRatios.Store(&ratios)
	return nil
}

func ChannelModelRatioJSON() string {
	ratios := channelRatios.Load()
	if ratios == nil {
		return "{}"
	}
	data, _ := common.Marshal(*ratios)
	return string(data)
}

// ChannelRatiosForModel returns an immutable map. A request keeps this
// generation through retries, even when an operator changes the discount.
func ChannelRatiosForModel(name string) map[int]float64 {
	ratios := channelRatios.Load()
	if ratios == nil {
		return nil
	}
	return (*ratios)[name]
}
