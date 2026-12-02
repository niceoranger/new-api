/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
package model

import (
	"errors"
	"math/rand"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
)

// LotteryPrize is one possible outcome of the daily draw. Quota is expressed in
// the project's quota units (common.QuotaPerUnit = 1 USD).
type LotteryPrize struct {
	Label  string `json:"label"`
	Quota  int    `json:"quota"`
	Weight int    `json:"-"`
}

// DefaultLotteryPrizes is the fixed prize table; a zero-quota prize means "no
// win today" and still consumes the daily attempt.
var DefaultLotteryPrizes = []LotteryPrize{
	{Label: "lottery.prize.thanks", Quota: 0, Weight: 45},
	{Label: "lottery.prize.small", Quota: 1000, Weight: 30},
	{Label: "lottery.prize.medium", Quota: 5000, Weight: 15},
	{Label: "lottery.prize.large", Quota: 20000, Weight: 7},
	{Label: "lottery.prize.rare", Quota: 100000, Weight: 250},
	{Label: "lottery.prize.jackpot", Quota: 500000, Weight: 50},
}

// LotteryRecord stores one draw per user per day.
type LotteryRecord struct {
	Id         int    `json:"id" gorm:"primaryKey"`
	UserId     int    `json:"user_id" gorm:"index:idx_lottery_user_date,unique"`
	DrawDate   string `json:"draw_date" gorm:"type:varchar(10);index:idx_lottery_user_date,unique"`
	PrizeLabel string `json:"prize_label" gorm:"type:varchar(64)"`
	PrizeQuota int    `json:"prize_quota"`
	CreatedAt  int64  `json:"created_at" gorm:"bigint"`
}

// DrawLottery performs today's draw for the user, if unused.
func DrawLottery(userId int) (*LotteryRecord, error) {
	today := time.Now().Format("2006-01-02")
	var existing int64
	if err := DB.Model(&LotteryRecord{}).
		Where("user_id = ? AND draw_date = ?", userId, today).
		Count(&existing).Error; err != nil {
		return nil, err
	}
	if existing > 0 {
		return nil, errors.New("already drawn today")
	}

	prize := pickLotteryPrize()
	record := &LotteryRecord{
		UserId:     userId,
		DrawDate:   today,
		PrizeLabel: prize.Label,
		PrizeQuota: prize.Quota,
		CreatedAt:  time.Now().Unix(),
	}
	if err := DB.Create(record).Error; err != nil {
		return nil, err
	}
	if prize.Quota > 0 {
		if err := IncreaseUserQuota(userId, prize.Quota, false); err != nil {
			return nil, err
		}
		RecordLog(userId, LogTypeSystem, common.NewMessage("Daily draw prize {{quota}}", map[string]any{
			"quota": logger.FormatQuota(prize.Quota),
		}))
	}
	return record, nil
}

func pickLotteryPrize() LotteryPrize {
	total := 0
	for _, prize := range DefaultLotteryPrizes {
		total += prize.Weight
	}
	roll := rand.Intn(total)
	for _, prize := range DefaultLotteryPrizes {
		if roll < prize.Weight {
			return prize
		}
		roll -= prize.Weight
	}
	return DefaultLotteryPrizes[0]
}

// GetTodayLotteryRecord returns today's record for the user, if any.
func GetTodayLotteryRecord(userId int) (*LotteryRecord, error) {
	today := time.Now().Format("2006-01-02")
	var record LotteryRecord
	err := DB.Where("user_id = ? AND draw_date = ?", userId, today).First(&record).Error
	if err != nil {
		return nil, nil
	}
	return &record, nil
}

// ListLotteryRecords returns the user's most recent draws.
func ListLotteryRecords(userId, limit int) ([]*LotteryRecord, error) {
	var records []*LotteryRecord
	err := DB.Where("user_id = ?", userId).
		Order("id desc").Limit(limit).Find(&records).Error
	return records, err
}
