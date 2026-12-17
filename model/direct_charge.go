package model

import (
	"errors"
	"fmt"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

// DirectCharge adjusts a legacy request without a LocalBilling reservation.
type DirectCharge struct {
	ID, Kind                        string
	UserID, TokenID, SubscriptionID int
	Delta, PreConsumed              int
	Midjourney                      *Midjourney
	Log                             Log
}

func (c DirectCharge) Apply() (SubscriptionSettleResult, error) {
	if c.ID == "" || c.UserID <= 0 || c.TokenID < 0 || c.SubscriptionID < 0 || c.Delta < -common.MaxQuota || c.Delta > common.MaxQuota || c.PreConsumed < 0 || c.PreConsumed > common.MaxQuota || c.Delta > common.MaxQuota-c.PreConsumed {
		return SubscriptionSettleResult{}, errors.New("invalid direct charge")
	}
	var result SubscriptionSettleResult
	var err error
	for range 3 {
		result, err = c.attempt()
		if !IsRetryableSettlementError(err) {
			break
		}
	}
	return result, err
}

func (c DirectCharge) event() BillingEvent {
	return BillingEvent{NodeID: "@direct", RequestID: c.ID, RelayRequestID: c.Log.RequestId, Kind: c.Kind, UserID: c.UserID, TokenID: c.TokenID, SubscriptionID: c.SubscriptionID, CreatedAt: common.GetTimestamp()}
}

func (c DirectCharge) attempt() (SubscriptionSettleResult, error) {
	var settlement SubscriptionSettleResult
	var token Token
	tx := DB.Begin()
	if tx.Error != nil {
		return settlement, tx.Error
	}
	defer func() {
		if v := recover(); v != nil {
			tx.Rollback()
			panic(v)
		}
	}()
	event := c.event()
	if err := c.post(tx, &event, &token, &settlement); err != nil {
		if rb := tx.Rollback().Error; rb != nil {
			return settlement, fmt.Errorf("%w: rollback failed: %v: %w", ErrSettlementOutcomeUncertain, rb, err)
		}
		return settlement, fmt.Errorf("%w: %w", ErrSettlementRolledBack, err)
	}
	err := tx.Commit().Error
	if event.DeltaQuota != 0 {
		invalidateWalletBalance(c.UserID)
	}
	if event.TokenDelta != 0 {
		invalidateTokenBalance(token.Key)
	}
	if err != nil {
		return settlement, fmt.Errorf("%w: commit failed: %w", ErrSettlementOutcomeUncertain, err)
	}
	return settlement, nil
}

func (c DirectCharge) post(tx *gorm.DB, event *BillingEvent, token *Token, settlement *SubscriptionSettleResult) error {
	var user User
	if err := lockForUpdate(tx).Unscoped().Select("id", "quota", "username").First(&user, c.UserID).Error; err != nil {
		return err
	}
	if c.TokenID > 0 {
		if err := lockForUpdate(tx).Unscoped().Where("user_id = ?", c.UserID).First(token, c.TokenID).Error; err != nil {
			return err
		}
	}
	actual := int64(c.PreConsumed + c.Delta)
	event.ActualQuota = &actual
	delta := int64(c.Delta)
	if c.SubscriptionID > 0 {
		var err error
		*settlement, err = settleUserSubscriptionDeltaTx(tx, c.SubscriptionID, c.UserID, delta, true)
		if err != nil {
			return err
		}
		event.SubscriptionDelta = settlement.Applied
		event.DeltaQuota = -int64(settlement.WalletDeducted)
	} else {
		event.DeltaQuota = -delta
	}
	balance, err := dataNodeQuotaAfter(int64(user.Quota), -event.DeltaQuota)
	if err != nil {
		return err
	}
	event.UserBalanceAfter = balance
	if c.SubscriptionID == 0 && delta != 0 {
		if err := tx.Unscoped().Model(&user).UpdateColumn("quota", balance).Error; err != nil {
			return err
		}
	}
	if c.TokenID > 0 {
		event.TokenBalanceAfter, err = dataNodeQuotaAfter(int64(token.RemainQuota), delta)
		if err != nil {
			return err
		}
		if _, err = dataNodeQuotaAfter(int64(token.UsedQuota), -delta); err != nil {
			return err
		}
		event.TokenDelta = -delta
		if delta != 0 {
			if err := increaseTokenQuotaTx(tx, c.TokenID, -c.Delta); err != nil {
				return err
			}
		}
	}
	if c.Midjourney != nil {
		if err := c.Midjourney.markChargedTx(tx, event); err != nil {
			return err
		}
	} else if c.Kind == "violation" {
		if err := recordDirectUsageTx(tx, c.UserID, c.Log.ChannelId, c.Delta); err != nil {
			return err
		}
	}
	if err := tx.Create(event).Error; err != nil {
		return err
	}
	if c.Kind != "reserve" && (common.LogConsumeEnabled || c.Kind == "mj_refund") && ConsumeLogOutboxEnabled() {
		row := c.Log
		row.UserId, row.Username, row.TokenId, row.TokenName = c.UserID, user.Username, c.TokenID, token.Name
		row.Type, row.Quota, row.CreatedAt = LogTypeConsume, int(actual), event.CreatedAt
		if c.Kind == "mj_refund" {
			row.Type, row.Quota = LogTypeRefund, -c.Delta
		}
		return EnqueuePendingConsumeLogTx(tx, c.ID, &row)
	}
	return nil
}
