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

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"

	"github.com/shopspring/decimal"
	"gorm.io/gorm"
)

// TopUpRefund records one refund applied to a top-up order, whether it came
// from the payment gateway's refund notification or from an operator. The
// refund number is unique so a repeated gateway notification cannot claw the
// same quota back twice.
type TopUpRefund struct {
	Id            int     `json:"id" gorm:"primaryKey"`
	TopUpId       int     `json:"top_up_id" gorm:"index"`
	TradeNo       string  `json:"trade_no" gorm:"type:varchar(255);index"`
	RefundNo      string  `json:"refund_no" gorm:"type:varchar(128);uniqueIndex"`
	Provider      string  `json:"provider" gorm:"type:varchar(50)"`
	Money         float64 `json:"money"`
	QuotaDeducted int     `json:"quota_deducted"`
	Shortfall     int     `json:"shortfall"`
	Reason        string  `json:"reason" gorm:"type:varchar(255)"`
	CreatedAt     int64   `json:"created_at" gorm:"bigint"`
}

// GatewayRefundResult reports what a refund did to the local order.
type GatewayRefundResult struct {
	Applied         bool
	AlreadyRefunded bool
	UserId          int
	Deducted        int
	Shortfall       int
	FullRefund      bool
}

// ApplyGatewayRefund applies a refund reported by a payment gateway to its
// order. refundMoney is the amount of this refund, not the order's cumulative
// refunded total. The deduction is proportional to the credited quota and
// capped by the current wallet balance, so a spent wallet never goes negative.
func ApplyGatewayRefund(tradeNo, expectedProvider, refundNo string, refundMoney decimal.Decimal, reason string) (*GatewayRefundResult, error) {
	return applyGatewayRefund(tradeNo, expectedProvider, refundNo, refundMoney, false, reason)
}

// ApplyGatewayCumulativeRefund applies a gateway report that carries the total
// refunded amount so far. The increment is computed under the order row lock,
// so two notifications racing with different totals cannot both claw back an
// overlapping amount.
func ApplyGatewayCumulativeRefund(tradeNo, expectedProvider, refundNo string, reportedTotal decimal.Decimal, reason string) (*GatewayRefundResult, error) {
	return applyGatewayRefund(tradeNo, expectedProvider, refundNo, reportedTotal, true, reason)
}

func applyGatewayRefund(tradeNo, expectedProvider, refundNo string, refundMoney decimal.Decimal, cumulative bool, reason string) (*GatewayRefundResult, error) {
	if tradeNo == "" || refundNo == "" || !refundMoney.IsPositive() {
		return nil, errors.New("invalid refund parameters")
	}
	refCol := "`trade_no`"
	if common.UsingMainDatabase(common.DatabaseTypePostgreSQL) {
		refCol = `"trade_no"`
	}

	result := &GatewayRefundResult{}
	err := DB.Transaction(func(tx *gorm.DB) error {
		var topUp TopUp
		if err := lockForUpdate(tx).Where(refCol+" = ?", tradeNo).First(&topUp).Error; err != nil {
			return ErrTopUpNotFound
		}
		result.UserId = topUp.UserId
		if expectedProvider != "" && topUp.PaymentProvider != expectedProvider {
			return ErrPaymentMethodMismatch
		}

		var existing int64
		if err := tx.Model(&TopUpRefund{}).Where("refund_no = ?", refundNo).Count(&existing).Error; err != nil {
			return err
		}
		if existing > 0 {
			result.AlreadyRefunded = true
			return nil
		}
		if topUp.Status == common.TopUpStatusRefunded {
			result.AlreadyRefunded = true
			return nil
		}
		isPending := topUp.Status == common.TopUpStatusPending
		if !isPending && topUp.Status != common.TopUpStatusSuccess {
			return ErrTopUpStatusInvalid
		}

		refund := &TopUpRefund{
			TopUpId:   topUp.Id,
			TradeNo:   topUp.TradeNo,
			RefundNo:  refundNo,
			Provider:  topUp.PaymentProvider,
			Money:     refundMoney.InexactFloat64(),
			Reason:    reason,
			CreatedAt: common.GetTimestamp(),
		}
		if isPending {
			// The payment and its refund both arrived before the callback that
			// credited the order. Closing it now prevents a later credit.
			topUp.Status = common.TopUpStatusRefunded
			topUp.RefundTime = common.GetTimestamp()
			topUp.RefundReason = reason
			if err := tx.Save(&topUp).Error; err != nil {
				return err
			}
			if err := tx.Create(refund).Error; err != nil {
				return err
			}
			result.Applied = true
			result.FullRefund = true
			return nil
		}

		var alreadyRefundedMoney float64
		if err := tx.Model(&TopUpRefund{}).Where("top_up_id = ?", topUp.Id).
			Select("COALESCE(SUM(money), 0)").Scan(&alreadyRefundedMoney).Error; err != nil {
			return err
		}
		remainingMoney := decimal.NewFromFloat(topUp.Money).Sub(decimal.NewFromFloat(alreadyRefundedMoney))
		if remainingMoney.IsNegative() {
			remainingMoney = decimal.Zero
		}
		requestedMoney := refundMoney
		if cumulative {
			// The lock is held, so this subtraction sees every refund already
			// recorded for the order.
			requestedMoney = refundMoney.Sub(decimal.NewFromFloat(alreadyRefundedMoney))
		}
		if !requestedMoney.IsPositive() {
			result.AlreadyRefunded = true
			return nil
		}
		appliedMoney := requestedMoney
		if appliedMoney.GreaterThan(remainingMoney) {
			appliedMoney = remainingMoney
		}
		if !appliedMoney.IsPositive() {
			result.AlreadyRefunded = true
			return nil
		}
		refund.Money = appliedMoney.InexactFloat64()

		creditedQuota, quotaErr := topUpCreditedQuota(&topUp)
		if quotaErr != nil {
			return quotaErr
		}
		quotaToDeduct := 0
		if creditedQuota > 0 && topUp.Money > 0 {
			// Proportional clawback; the strict wallet conversion saturates and
			// rejects values outside the JavaScript-safe range.
			proportional := decimal.NewFromInt(int64(creditedQuota)).
				Mul(appliedMoney).
				Div(decimal.NewFromFloat(topUp.Money))
			converted, err := common.WalletQuotaFromDecimalStrict(proportional)
			if err != nil {
				return ErrInvalidTopUpQuota
			}
			if converted > 0 {
				quotaToDeduct = min(converted, creditedQuota)
			}
		}

		if quotaToDeduct > 0 {
			var user User
			if err := lockForUpdate(tx).Select("id", "quota").Where("id = ?", topUp.UserId).First(&user).Error; err != nil {
				return err
			}
			deducted := min(max(user.Quota, 0), quotaToDeduct)
			if deducted > 0 {
				if err := tx.Model(&User{}).
					Where("id = ? AND quota >= ?", user.Id, deducted).
					Update("quota", gorm.Expr("quota - ?", deducted)).Error; err != nil {
					return err
				}
			}
			result.Deducted = deducted
			result.Shortfall = quotaToDeduct - deducted
		}
		refund.QuotaDeducted = result.Deducted
		refund.Shortfall = result.Shortfall
		if err := tx.Create(refund).Error; err != nil {
			return err
		}

		if !decimal.NewFromFloat(alreadyRefundedMoney).Add(appliedMoney).LessThan(decimal.NewFromFloat(topUp.Money)) {
			topUp.Status = common.TopUpStatusRefunded
			topUp.RefundTime = common.GetTimestamp()
			topUp.RefundReason = reason
			result.FullRefund = true
		} else {
			// Keep a trace of partial refunds on the order while it stays active.
			topUp.RefundTime = common.GetTimestamp()
			topUp.RefundReason = reason
		}
		if err := tx.Save(&topUp).Error; err != nil {
			return err
		}
		result.Applied = true
		return nil
	})
	if err != nil {
		return nil, err
	}
	if result.Applied {
		if result.Deducted > 0 {
			if cacheErr := cacheDecrUserQuota(result.UserId, int64(result.Deducted)); cacheErr != nil {
				common.SysLog(common.LogText("failed to sync gateway refund to user quota cache: %s", cacheErr.Error()))
			}
		}
		if result.Deducted > 0 || result.FullRefund {
			RecordLog(result.UserId, LogTypeRefund, common.NewMessage("Top-up refunded: {{quota}}, shortfall: {{shortfall}}, reason: {{reason}}", map[string]any{
				"quota":     logger.FormatQuota(result.Deducted),
				"shortfall": logger.FormatQuota(result.Shortfall),
				"reason":    reason,
			}))
		}
		common.SysLog(common.LogText("gateway refund applied trade_no=%s provider=%s refund_no=%s deducted=%d shortfall=%d full_refund=%t", tradeNo, expectedProvider, refundNo, result.Deducted, result.Shortfall, result.FullRefund))
	}
	return result, nil
}
