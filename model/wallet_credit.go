package model

import (
	"crypto/sha256"
	"errors"
	"fmt"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

// The caller has already updated the wallet in this transaction. Duplicate
// business IDs must abort the whole credit, including the balance change.
func recordWalletCreditTx(tx *gorm.DB, operation, businessID string, userID, signedDelta int) error {
	if businessID == "" || userID <= 0 || (operation != "topup" && operation != "topup_refund") || (operation == "topup" && signedDelta < 0) || (operation == "topup_refund" && signedDelta > 0) {
		return errors.New("invalid wallet credit event")
	}
	var user User
	if err := tx.Select("quota").First(&user, userID).Error; err != nil {
		return err
	}
	if user.Quota > common.MaxWalletQuota || user.Quota < -common.MaxWalletQuota {
		return errors.New("wallet balance out of range")
	}
	return tx.Create(&BillingEvent{NodeID: "@wallet", RequestID: fmt.Sprintf("%x", sha256.Sum256([]byte(businessID))), Kind: operation, UserID: userID, DeltaQuota: int64(signedDelta), UserBalanceAfter: int64(user.Quota), CreatedAt: common.GetTimestamp()}).Error
}
