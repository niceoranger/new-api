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
	"crypto/rand"
	"errors"
	"math/big"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// LotteryPrize is one possible outcome of the daily draw. Quota is expressed in
// the project's quota units (common.QuotaPerUnit = 1 USD).
type LotteryPrize struct {
	Label              string  `json:"label"`
	Quota              int     `json:"quota"`
	Weight             int     `json:"-"`
	ProbabilityPercent float64 `json:"probability_percent,omitempty"`
}

// DefaultLotteryPrizes is the fixed prize table (total weight = 10000:
// 45%, 30%, 15%, 7%, 2.5%, 0.5%). A zero-quota prize means "no win today"
// and still consumes the daily attempt.
var DefaultLotteryPrizes = []LotteryPrize{
	{Label: "lottery.prize.thanks", Quota: 0, Weight: 4500},
	{Label: "lottery.prize.small", Quota: 1000, Weight: 3000},
	{Label: "lottery.prize.medium", Quota: 5000, Weight: 1500},
	{Label: "lottery.prize.large", Quota: 20000, Weight: 700},
	{Label: "lottery.prize.rare", Quota: 100000, Weight: 250},
	{Label: "lottery.prize.jackpot", Quota: 500000, Weight: 50},
}

var (
	ErrLotteryDisabled       error = common.NewMessage("Daily lottery is currently disabled")
	ErrLotteryAlreadyDrawn   error = common.NewMessage("Already drawn today")
	ErrLotteryBudgetExceeded error = common.NewMessage("Today's lottery budget has been reached")
)

// GetLotteryPrizes returns the configured prize table, or the built-in table
// when the administrator has not configured one, with normalized display
// probabilities computed from the weights.
func GetLotteryPrizes() []LotteryPrize {
	configured := operation_setting.SnapshotLotterySetting().Prizes
	var prizes []LotteryPrize
	if len(configured) == 0 {
		prizes = make([]LotteryPrize, len(DefaultLotteryPrizes))
		copy(prizes, DefaultLotteryPrizes)
	} else {
		prizes = make([]LotteryPrize, 0, len(configured))
		for _, prize := range configured {
			prizes = append(prizes, LotteryPrize{
				Label:  strings.TrimSpace(prize.Label),
				Quota:  prize.Quota,
				Weight: prize.Weight,
			})
		}
	}
	totalWeight := 0
	for _, p := range prizes {
		if p.Weight > 0 {
			totalWeight += p.Weight
		}
	}
	if totalWeight > 0 {
		for i := range prizes {
			if prizes[i].Weight > 0 {
				prizes[i].ProbabilityPercent = float64(int(float64(prizes[i].Weight)*10000/float64(totalWeight)+0.5)) / 100
			}
		}
	}
	return prizes
}

func lotteryLocation() *time.Location {
	name := strings.TrimSpace(operation_setting.SnapshotLotterySetting().Timezone)
	if name == "" {
		name = "Asia/Shanghai"
	}
	loc, err := time.LoadLocation(name)
	if err != nil {
		common.SysError(common.LogText("invalid lottery timezone %q, falling back to UTC: %s", name, err.Error()))
		return time.UTC
	}
	return loc
}

func lotteryToday() string {
	return time.Now().In(lotteryLocation()).Format("2006-01-02")
}

// LotteryRecord stores one draw per user per day.
type LotteryRecord struct {
	Id         int    `json:"id" gorm:"primaryKey"`
	UserId     int    `json:"user_id" gorm:"index:idx_lottery_user_date,unique"`
	DrawDate   string `json:"draw_date" gorm:"type:varchar(10);index:idx_lottery_user_date,unique;index:idx_lottery_draw_date"`
	PrizeLabel string `json:"prize_label" gorm:"type:varchar(64)"`
	PrizeQuota int    `json:"prize_quota"`
	CreatedAt  int64  `json:"created_at" gorm:"bigint"`
}

// LotteryBudget tracks the quota paid out per draw date. The row is locked
// inside the draw transaction, so concurrent draws on different instances
// cannot jointly exceed the configured daily budget.
type LotteryBudget struct {
	DrawDate   string `json:"draw_date" gorm:"primaryKey;type:varchar(10)"`
	SpentQuota int64  `json:"spent_quota" gorm:"not null;default:0"`
}

func isDuplicateKeyError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, gorm.ErrDuplicatedKey) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "unique constraint") ||
		strings.Contains(msg, "duplicate entry") ||
		strings.Contains(msg, "duplicate key")
}

// DrawLottery performs today's draw for the user, if enabled and unused.
func DrawLottery(userId int) (*LotteryRecord, error) {
	if !operation_setting.IsLotteryEnabled() {
		return nil, ErrLotteryDisabled
	}
	eligible, err := IsUserPromoEligible(userId)
	if err != nil {
		return nil, err
	}
	if !eligible {
		return nil, common.NewMessage("Promotional benefits require a completed top-up for re-registered accounts")
	}

	today := lotteryToday()
	var existing int64
	if err := DB.Model(&LotteryRecord{}).
		Where("user_id = ? AND draw_date = ?", userId, today).
		Count(&existing).Error; err != nil {
		return nil, err
	}
	if existing > 0 {
		return nil, ErrLotteryAlreadyDrawn
	}

	prize := pickLotteryPrize(GetLotteryPrizes())
	budget := operation_setting.SnapshotLotterySetting().DailyBudgetQuota

	record := &LotteryRecord{
		UserId:     userId,
		DrawDate:   today,
		PrizeLabel: prize.Label,
		PrizeQuota: prize.Quota,
		CreatedAt:  time.Now().Unix(),
	}

	err = DB.Transaction(func(tx *gorm.DB) error {
		if budget > 0 {
			// Make sure the day's budget row exists, then lock it for the rest
			// of the transaction. MySQL/PostgreSQL get a row lock; SQLite
			// serializes writers at the database level.
			if err := tx.Clauses(clause.OnConflict{DoNothing: true}).
				Create(&LotteryBudget{DrawDate: today}).Error; err != nil {
				return err
			}
			var daily LotteryBudget
			if err := lockForUpdate(tx).Where("draw_date = ?", today).First(&daily).Error; err != nil {
				return err
			}
			if daily.SpentQuota >= int64(budget) {
				return ErrLotteryBudgetExceeded
			}
			if daily.SpentQuota+int64(prize.Quota) > int64(budget) {
				// The picked prize would overshoot the remaining budget; consume
				// the attempt with the zero-quota outcome instead of exceeding
				// the cap.
				prize = LotteryPrize{Label: "lottery.prize.thanks", Quota: 0}
				record.PrizeLabel = prize.Label
				record.PrizeQuota = prize.Quota
			}
			if err := tx.Create(record).Error; err != nil {
				if isDuplicateKeyError(err) {
					return ErrLotteryAlreadyDrawn
				}
				return err
			}
			if prize.Quota > 0 {
				if err := tx.Model(&LotteryBudget{}).
					Where("draw_date = ?", today).
					Update("spent_quota", gorm.Expr("spent_quota + ?", prize.Quota)).Error; err != nil {
					return err
				}
				return creditTopUpQuota(tx, userId, prize.Quota, nil)
			}
			return nil
		}
		if err := tx.Create(record).Error; err != nil {
			if isDuplicateKeyError(err) {
				return ErrLotteryAlreadyDrawn
			}
			return err
		}
		if prize.Quota > 0 {
			return creditTopUpQuota(tx, userId, prize.Quota, nil)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if prize.Quota > 0 {
		syncCreditUserQuotaCache(userId, prize.Quota, common.LogText("daily lottery"))
	}

	if prize.Quota > 0 {
		RecordLog(userId, LogTypeSystem, common.NewMessage("Daily draw prize {{quota}}", map[string]any{
			"quota": logger.FormatQuota(prize.Quota),
		}))
	}
	return record, nil
}

func pickLotteryPrize(prizes []LotteryPrize) LotteryPrize {
	total := 0
	for _, prize := range prizes {
		if prize.Weight > 0 {
			total += prize.Weight
		}
	}
	if total <= 0 {
		return LotteryPrize{Label: "lottery.prize.thanks", Quota: 0}
	}
	nBig, err := rand.Int(rand.Reader, big.NewInt(int64(total)))
	if err != nil {
		return LotteryPrize{Label: "lottery.prize.thanks", Quota: 0}
	}
	roll := int(nBig.Int64())
	for _, prize := range prizes {
		if prize.Weight <= 0 {
			continue
		}
		if roll < prize.Weight {
			return prize
		}
		roll -= prize.Weight
	}
	return prizes[0]
}

// GetTodayLotteryRecord returns today's record for the user, if any.
func GetTodayLotteryRecord(userId int) (*LotteryRecord, error) {
	today := lotteryToday()
	var record LotteryRecord
	err := DB.Where("user_id = ? AND draw_date = ?", userId, today).First(&record).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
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
