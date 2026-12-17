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
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"

	"github.com/shopspring/decimal"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// ErrTopUpPendingForPartialRefund signals that a partial refund arrived before
// the payment callback settled the order; the gateway should retry after the
// payment is credited so the net paid balance is preserved.
var ErrTopUpPendingForPartialRefund = errors.New("partial refund arrived while order is pending")

// TopUpRefund records one refund applied to a top-up order, whether it came
// from the payment gateway's refund notification or from an operator. The
// refund number is unique so a repeated gateway notification cannot claw the
// same quota back twice.
type TopUpRefund struct {
	Id            int     `json:"id" gorm:"primaryKey"`
	TopUpId       int     `json:"top_up_id" gorm:"index"`
	TradeNo       string  `json:"trade_no" gorm:"type:varchar(191);index"`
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
	Applied             bool
	AlreadyRefunded     bool
	UserId              int
	Currency            string
	Deducted            int
	Shortfall           int
	FullRefund          bool
	SubscriptionRevoked bool
}

func operatorRefundNo(tradeNo string) string {
	refundNo := "operator:" + tradeNo
	if len(refundNo) <= 128 {
		return refundNo
	}
	return "operator:" + common.Sha1([]byte(tradeNo))
}

// sumTopUpRefundsTx sums already-applied refunds for an order using decimal
// arithmetic so repeated partial refunds never drift under float64 addition.
func sumTopUpRefundsTx(tx *gorm.DB, tradeNo string) (money decimal.Decimal, deducted int, shortfall int, err error) {
	var rows []struct {
		Money         float64
		QuotaDeducted int
		Shortfall     int
	}
	if err := tx.Model(&TopUpRefund{}).
		Select("money, quota_deducted, shortfall").
		Where("trade_no = ?", tradeNo).
		Find(&rows).Error; err != nil {
		return decimal.Zero, 0, 0, err
	}
	totalMoney := decimal.Zero
	for _, r := range rows {
		totalMoney = totalMoney.Add(decimal.NewFromFloat(r.Money).Round(2))
		deducted += r.QuotaDeducted
		shortfall += r.Shortfall
	}
	return totalMoney.Round(2), deducted, shortfall, nil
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

	var ownerHint TopUp
	_ = DB.Select("user_id").Where(refCol+" = ?", tradeNo).First(&ownerHint).Error

	result := &GatewayRefundResult{}
	err := DB.Transaction(func(tx *gorm.DB) error {
		// Acquire users lock before top_ups to keep one consistent lock order
		// with invoice requests and operator refunds.
		if ownerHint.UserId > 0 {
			var lockUser User
			if err := lockForUpdate(tx).Unscoped().Select("id").Where("id = ?", ownerHint.UserId).First(&lockUser).Error; err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
				return err
			}
		}

		var topUp TopUp
		if err := lockForUpdate(tx).Where(refCol+" = ?", tradeNo).First(&topUp).Error; err != nil {
			return ErrTopUpNotFound
		}
		result.UserId = topUp.UserId
		result.Currency = topUp.Currency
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
		isPending := topUp.Status == common.TopUpStatusPending || topUp.Status == common.TopUpStatusExpired
		if !isPending && topUp.Status != common.TopUpStatusSuccess {
			return ErrTopUpStatusInvalid
		}

		orderMoney := decimal.NewFromFloat(topUp.Money).Round(2)
		refund := &TopUpRefund{
			TopUpId:   topUp.Id,
			TradeNo:   topUp.TradeNo,
			RefundNo:  refundNo,
			Provider:  topUp.PaymentProvider,
			Money:     refundMoney.Round(2).InexactFloat64(),
			Reason:    reason,
			CreatedAt: common.GetTimestamp(),
		}
		if isPending {
			// A partial refund on a pending order means the payment itself has
			// not been settled yet; ask the gateway to retry once payment lands
			// instead of discarding the net paid portion.
			if orderMoney.IsPositive() && refundMoney.Round(2).LessThan(orderMoney) {
				return ErrTopUpPendingForPartialRefund
			}
			// Full payment and refund arrived before the credit callback.
			// Closing it now prevents a later credit.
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

		alreadyRefunded, alreadyDeducted, alreadyShortfall, err := sumTopUpRefundsTx(tx, topUp.TradeNo)
		if err != nil {
			return err
		}
		remainingMoney := orderMoney.Sub(alreadyRefunded)
		if remainingMoney.IsNegative() {
			remainingMoney = decimal.Zero
		}
		requestedMoney := refundMoney.Round(2)
		if cumulative {
			// The lock is held, so this subtraction sees every refund already
			// recorded for the order.
			requestedMoney = requestedMoney.Sub(alreadyRefunded)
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
		refund.Money = appliedMoney.Round(2).InexactFloat64()

		creditedQuota, quotaErr := topUpCreditedQuota(&topUp)
		if quotaErr != nil {
			return quotaErr
		}
		fullRefund := !alreadyRefunded.Add(appliedMoney).Round(2).LessThan(orderMoney)
		remainingQuota := max(creditedQuota-alreadyDeducted-alreadyShortfall, 0)
		quotaToDeduct := 0
		if remainingQuota > 0 && orderMoney.IsPositive() {
			if fullRefund {
				// Final refund consumes all remaining quota so N partial refunds summing
				// to 100% of orderMoney never leak residual rounding units.
				quotaToDeduct = remainingQuota
			} else {
				// Proportional clawback; the strict wallet conversion saturates and
				// rejects values outside the JavaScript-safe range.
				proportional := decimal.NewFromInt(int64(creditedQuota)).
					Mul(appliedMoney).
					Div(orderMoney)
				converted, err := common.WalletQuotaFromDecimalStrict(proportional)
				if err != nil {
					return ErrInvalidTopUpQuota
				}
				if converted > 0 {
					quotaToDeduct = min(converted, remainingQuota)
				}
			}
		}

		if quotaToDeduct > 0 {
			var user User
			userErr := lockForUpdate(tx).Unscoped().Select("id", "quota", "deleted_at").Where("id = ?", topUp.UserId).First(&user).Error
			if userErr != nil && !errors.Is(userErr, gorm.ErrRecordNotFound) {
				return userErr
			}
			deducted := 0
			if userErr == nil && !user.DeletedAt.Valid {
				deducted = min(max(user.Quota, 0), quotaToDeduct)
				if deducted > 0 {
					res := tx.Model(&User{}).
						Where("id = ? AND quota >= ?", user.Id, deducted).
						Update("quota", gorm.Expr("quota - ?", deducted))
					if res.Error != nil {
						return res.Error
					}
					if res.RowsAffected == 0 {
						var fresh User
						if err := tx.Select("id", "quota").Where("id = ?", user.Id).First(&fresh).Error; err != nil {
							deducted = 0
						} else {
							deducted = min(max(fresh.Quota, 0), quotaToDeduct)
							if deducted > 0 {
								retryRes := tx.Model(&User{}).
									Where("id = ? AND quota >= ?", user.Id, deducted).
									Update("quota", gorm.Expr("quota - ?", deducted))
								if retryRes.Error != nil {
									return retryRes.Error
								}
								if retryRes.RowsAffected == 0 {
									deducted = 0
								}
							}
						}
					}
				}
			}
			result.Deducted = deducted
			result.Shortfall = quotaToDeduct - deducted
		}
		if result.Deducted > 0 {
			if err := recordWalletCreditTx(tx, "topup_refund", "gateway:"+topUp.TradeNo+"\x00"+refundNo, topUp.UserId, -result.Deducted); err != nil {
				return err
			}
		}
		refund.QuotaDeducted = result.Deducted
		refund.Shortfall = result.Shortfall
		if err := tx.Create(refund).Error; err != nil {
			return err
		}

		if fullRefund {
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

// ApplyGatewaySubscriptionRefund applies a gateway refund notification for a
// SubscriptionOrder: it updates the order and its mirrored top_ups record,
// records a TopUpRefund for idempotency and invoice balance deduction, and on
// full refund cancels the active UserSubscription and reverts any group upgrade.
func ApplyGatewaySubscriptionRefund(tradeNo, expectedProvider, refundNo string, refundMoney decimal.Decimal, cumulative bool, reason string) (*GatewayRefundResult, error) {
	if tradeNo == "" || refundNo == "" || !refundMoney.IsPositive() {
		return nil, errors.New("invalid refund parameters")
	}
	refCol := "`trade_no`"
	if common.UsingMainDatabase(common.DatabaseTypePostgreSQL) {
		refCol = `"trade_no"`
	}

	var ownerHint SubscriptionOrder
	_ = DB.Select("user_id").Where(refCol+" = ?", tradeNo).First(&ownerHint).Error

	result := &GatewayRefundResult{}
	groupChanged := false
	err := DB.Transaction(func(tx *gorm.DB) error {
		if ownerHint.UserId > 0 {
			var lockUser User
			if err := lockForUpdate(tx).Unscoped().Select("id").Where("id = ?", ownerHint.UserId).First(&lockUser).Error; err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
				return err
			}
		}

		var order SubscriptionOrder
		if err := lockForUpdate(tx).Where(refCol+" = ?", tradeNo).First(&order).Error; err != nil {
			return ErrSubscriptionOrderNotFound
		}
		result.UserId = order.UserId
		if expectedProvider != "" && order.PaymentProvider != expectedProvider {
			return ErrPaymentMethodMismatch
		}
		missingCurrency := strings.TrimSpace(order.Currency) == ""
		if err := resolveLegacySubscriptionCurrencies(tx, &order); err != nil {
			return err
		}
		result.Currency = order.PaymentCurrency(nil)

		var existing int64
		if err := tx.Model(&TopUpRefund{}).Where("refund_no = ?", refundNo).Count(&existing).Error; err != nil {
			return err
		}
		if existing > 0 || order.Status == common.TopUpStatusRefunded {
			result.AlreadyRefunded = true
			return nil
		}
		isPending := order.Status == common.TopUpStatusPending || order.Status == common.TopUpStatusExpired
		awaitingReview := order.Status == SubscriptionOrderPaidPendingReview
		if !isPending && !awaitingReview && order.Status != common.TopUpStatusSuccess {
			return ErrSubscriptionOrderStatusInvalid
		}

		orderMoney := decimal.NewFromFloat(order.Money).Round(2)
		if isPending {
			if orderMoney.IsPositive() && refundMoney.Round(2).LessThan(orderMoney) {
				return ErrTopUpPendingForPartialRefund
			}
			order.Status = common.TopUpStatusRefunded
			if err := tx.Save(&order).Error; err != nil {
				return err
			}
			if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&TopUpRefund{
				TopUpId:   0,
				TradeNo:   order.TradeNo,
				RefundNo:  refundNo,
				Provider:  order.PaymentProvider,
				Money:     refundMoney.Round(2).InexactFloat64(),
				Reason:    reason,
				CreatedAt: common.GetTimestamp(),
			}).Error; err != nil {
				return err
			}
			result.Applied = true
			result.FullRefund = true
			return nil
		}

		alreadyRefunded, _, _, err := sumTopUpRefundsTx(tx, order.TradeNo)
		if err != nil {
			return err
		}
		remainingMoney := orderMoney.Sub(alreadyRefunded)
		if remainingMoney.IsNegative() {
			remainingMoney = decimal.Zero
		}
		requestedMoney := refundMoney.Round(2)
		if cumulative {
			requestedMoney = requestedMoney.Sub(alreadyRefunded)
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

		fullRefund := !alreadyRefunded.Add(appliedMoney).Round(2).LessThan(orderMoney)
		var mirror TopUp
		hasMirror := false
		if mirrorErr := lockForUpdate(tx).Where(refCol+" = ?", order.TradeNo).First(&mirror).Error; mirrorErr == nil {
			hasMirror = true
		} else if !errors.Is(mirrorErr, gorm.ErrRecordNotFound) {
			return mirrorErr
		}

		refund := &TopUpRefund{
			TopUpId:   mirror.Id,
			TradeNo:   order.TradeNo,
			RefundNo:  refundNo,
			Provider:  order.PaymentProvider,
			Money:     appliedMoney.Round(2).InexactFloat64(),
			Reason:    reason,
			CreatedAt: common.GetTimestamp(),
		}
		if err := tx.Create(refund).Error; err != nil {
			return err
		}

		now := common.GetTimestamp()
		if hasMirror {
			mirror.RefundTime = now
			mirror.RefundReason = reason
			if fullRefund {
				mirror.Status = common.TopUpStatusRefunded
			}
			if err := tx.Save(&mirror).Error; err != nil {
				return err
			}
		}

		if fullRefund {
			order.Status = common.TopUpStatusRefunded
			if err := tx.Save(&order).Error; err != nil {
				return err
			}
			if !awaitingReview {
				revoked, changed, err := revokeSubscriptionByOrderTx(tx, &order)
				if err != nil {
					return err
				}
				result.SubscriptionRevoked = revoked
				groupChanged = changed
			}
			result.FullRefund = true
		} else if missingCurrency && (mirror.Amount != 0 || strings.TrimSpace(mirror.Currency) == "") {
			// Without a ledger currency, pin the fallback before a plan edit can change it.
			if err := tx.Model(&order).Update("currency", result.Currency).Error; err != nil {
				return err
			}
		}
		result.Applied = true
		return nil
	})
	if err != nil {
		return nil, err
	}
	if result.Applied {
		if groupChanged && result.UserId > 0 {
			refreshSubscriptionUserGroupCache(result.UserId, common.LogText("subscription refund"))
		}
		RecordLog(result.UserId, LogTypeRefund, common.NewMessage("Subscription refunded, order: {{trade_no}}, reason: {{reason}}", map[string]any{
			"trade_no": tradeNo,
			"reason":   reason,
		}))
		common.SysLog(common.LogText("gateway subscription refund applied trade_no=%s provider=%s refund_no=%s full_refund=%t revoked=%t", tradeNo, expectedProvider, refundNo, result.FullRefund, result.SubscriptionRevoked))
	}
	return result, nil
}
