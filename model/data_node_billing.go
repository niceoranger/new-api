package model

import (
	"errors"
	"fmt"
	"math"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/pkg/nodebilling"
	"github.com/go-sql-driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var (
	ErrDataNodeAccountUnavailable      = errors.New("data node account unavailable")
	ErrDataNodeTokenUnavailable        = errors.New("data node token unavailable")
	ErrDataNodeQuotaInsufficient       = errors.New("data node quota insufficient")
	ErrDataNodeGroupNotAllowed         = errors.New("data node group not allowed")
	ErrDataNodeModelNotAllowed         = errors.New("data node model not allowed")
	ErrDataNodeReservationNotFound     = errors.New("data node reservation not found")
	ErrDataNodeReservationConflict     = errors.New("data node reservation conflict")
	ErrDataNodeReservationInvalid      = errors.New("data node reservation state invalid")
	ErrDataNodeRateLimited             = errors.New("data node reservation rate limited")
	ErrDataNodeQuotaOverflow           = errors.New("data node quota overflow")
	ErrDataNodeSnapshotStale           = errors.New("data node snapshot stale")
	ErrDataNodeSubscriptionUnsupported = errors.New("data node subscription billing unsupported")
)

// DataNodeQuotaInsufficient reports the balances the control plane saw when it
// refused a hold. It matches ErrDataNodeQuotaInsufficient.
type DataNodeQuotaInsufficient struct {
	UserQuota      int64
	TokenRemain    int64
	TokenUnlimited bool
}

func (e *DataNodeQuotaInsufficient) Error() string {
	return fmt.Sprintf("data node quota insufficient: wallet %d, token remaining %d", e.UserQuota, e.TokenRemain)
}

func (e *DataNodeQuotaInsufficient) Is(target error) bool {
	return target == ErrDataNodeQuotaInsufficient
}

// DataNodeReservation is the control plane's authoritative hold for one
// request executed by an overseas data node.
type DataNodeReservation struct {
	Id            int    `json:"id" gorm:"primaryKey;index:idx_data_node_status_created_id,priority:3"`
	NodeID        string `json:"node_id" gorm:"type:varchar(64);not null;uniqueIndex:uniq_data_node_reserve_req,priority:1"`
	RequestID     string `json:"request_id" gorm:"type:varchar(64);not null;uniqueIndex:uniq_data_node_reserve_req,priority:2"`
	UserID        int    `json:"user_id" gorm:"not null;index;index:idx_data_node_user_status,priority:1;index:idx_data_node_user_created,priority:1"`
	TokenID       int    `json:"token_id" gorm:"not null;index"`
	Model         string `json:"model" gorm:"type:varchar(255);not null"`
	GroupName     string `json:"group" gorm:"column:group_name;type:varchar(64);not null"`
	PriceVersion  string `json:"price_version" gorm:"type:varchar(128);not null"`
	ReservedQuota int64  `json:"reserved_quota" gorm:"type:bigint;not null"`
	ActualQuota   *int64 `json:"actual_quota,omitempty" gorm:"type:bigint"`
	Status        string `json:"status" gorm:"type:varchar(16);not null;index;index:idx_data_node_user_status,priority:2;index:idx_data_node_status_created_id,priority:1"`
	ReleaseReason string `json:"release_reason,omitempty" gorm:"type:varchar(128);not null;default:''"`
	CreatedAt     int64  `json:"created_at" gorm:"type:bigint;not null;index:idx_data_node_user_created,priority:2;index:idx_data_node_status_created_id,priority:2"`
	UpdatedAt     int64  `json:"updated_at" gorm:"type:bigint;not null"`
	SettledAt     int64  `json:"settled_at,omitempty" gorm:"type:bigint;not null;default:0"`
	ReleasedAt    int64  `json:"released_at,omitempty" gorm:"type:bigint;not null;default:0"`
}

func (DataNodeReservation) TableName() string { return "data_node_reservations" }

// BillingEvent is the shared append-only ledger. Its existing table name and
// unique (node, request, kind) key keep pre-upgrade node events replayable.
type BillingEvent = DataNodeBillingEntry

// DataNodeBillingEntry records a committed funding change. DeltaQuota is the signed change to
// available wallet quota: reserve is negative, release is positive, and settle
// is the final difference between actual and reserved quota.
type DataNodeBillingEntry struct {
	RelayRequestID    string `json:"relay_request_id,omitempty" gorm:"type:varchar(128)"`
	SubscriptionID    int    `json:"subscription_id,omitempty"`
	SubscriptionDelta int64  `json:"subscription_delta,omitempty" gorm:"type:bigint"`
	TokenDelta        int64  `json:"token_delta,omitempty" gorm:"type:bigint"`
	HeldQuota         int64  `json:"held_quota,omitempty" gorm:"type:bigint"`
	Id                int    `json:"id" gorm:"primaryKey"`
	NodeID            string `json:"node_id" gorm:"type:varchar(64);not null;uniqueIndex:uniq_data_node_billing_entry,priority:1"`
	RequestID         string `json:"request_id" gorm:"type:varchar(64);not null;uniqueIndex:uniq_data_node_billing_entry,priority:2"`
	Kind              string `json:"kind" gorm:"type:varchar(16);not null;uniqueIndex:uniq_data_node_billing_entry,priority:3"`
	UserID            int    `json:"user_id" gorm:"not null;index"`
	TokenID           int    `json:"token_id" gorm:"not null"`
	DeltaQuota        int64  `json:"delta_quota" gorm:"type:bigint;not null"`
	UserBalanceAfter  int64  `json:"user_balance_after" gorm:"type:bigint;not null"`
	TokenBalanceAfter int64  `json:"token_balance_after" gorm:"type:bigint;not null"`
	ActualQuota       *int64 `json:"actual_quota,omitempty" gorm:"type:bigint"`
	CreatedAt         int64  `json:"created_at" gorm:"type:bigint;not null"`
}

func (DataNodeBillingEntry) TableName() string { return "data_node_billing_entries" }

// DataNodeLogReceipt lives in the log database. Its composite primary key uses
// the reservation identity, since relay request IDs may be shared by many logs.
type DataNodeLogReceipt struct {
	NodeID    string `gorm:"type:varchar(64);not null;primaryKey"`
	RequestID string `gorm:"type:varchar(64);not null;primaryKey"`
}

func (DataNodeLogReceipt) TableName() string { return "data_node_log_receipts" }

// DataNodePrincipalCheck lets the caller apply policy that depends on
// settings or service state (for example group and model authorization)
// while the user and token rows are locked for reservation.
type DataNodePrincipalCheck func(user *User, token *Token) error

// replayDataNodeReservation returns the existing hold for a repeated reserve.
// The request must describe the same hold, and the hold must still be open: a
// reservation that was already settled or released must never authorize
// another upstream dispatch.
func replayDataNodeReservation(existing *DataNodeReservation, req nodebilling.ReserveRequest) (*DataNodeReservation, error) {
	sameRequest := existing.UserID == req.UserID && existing.TokenID == req.TokenID &&
		existing.Model == req.Model && existing.GroupName == req.Group &&
		existing.PriceVersion == req.PriceVersion && existing.ReservedQuota == req.EstimatedQuota
	if !sameRequest {
		return nil, ErrDataNodeReservationConflict
	}
	if existing.Status != nodebilling.ReservationReserved {
		return nil, ErrDataNodeReservationInvalid
	}
	return dataNodeReservationResult(existing), nil
}

func dataNodeReservationResult(r *DataNodeReservation) *DataNodeReservation {
	copy := *r
	return &copy
}

func checkDataNodeQuotaAdd(value, add int64) (int64, error) {
	if add < 0 || value > common.MaxWalletQuota-add {
		return 0, ErrDataNodeQuotaOverflow
	}
	return value + add, nil
}

func checkDataNodeQuotaSub(value, sub int64) (int64, error) {
	if sub < 0 || value < math.MinInt64+sub {
		return 0, ErrDataNodeQuotaOverflow
	}
	return value - sub, nil
}

func dataNodeQuotaAfter(value, delta int64) (int64, error) {
	if delta >= 0 {
		return checkDataNodeQuotaSub(value, delta)
	}
	return checkDataNodeQuotaAdd(value, -delta)
}

// The control plane requires synchronous quota writes. Eviction is safe even
// after a lost commit acknowledgement, a replay or a concurrent cache refill.
// A replay has no locked token, so look up its cache key after the transaction.
func invalidateDataNodeQuotaCache(reservation *DataNodeReservation, token *Token) {
	if reservation == nil || !common.RedisEnabled {
		return
	}
	if err := invalidateUserCache(reservation.UserID); err != nil {
		common.SysError(common.LogText("failed to invalidate stale user quota cache: %s", err.Error()))
	}
	if token == nil {
		token = &Token{}
		if err := DB.Unscoped().Select(commonKeyCol).Take(token, reservation.TokenID).Error; err != nil {
			if !errors.Is(err, gorm.ErrRecordNotFound) {
				common.SysError(common.LogText("failed to load data node token for cache invalidation: %s", err.Error()))
			}
			return
		}
	}
	if err := invalidateTokenCacheForMutation(token.Key); err != nil {
		common.SysError(common.LogText("failed to invalidate stale token quota cache: %s", err.Error()))
	}
}

// The user lock serializes new holds across nodes. Locking reads see the
// latest commits even after the initial lookup opened a MySQL RR snapshot.
func checkDataNodeWalletAdmission(tx *gorm.DB, user *User, req nodebilling.ReserveRequest, now int64) error {
	// Data nodes currently support only wallet billing.
	if common.NormalizeBillingPreference(user.GetSetting().BillingPreference) == "subscription_only" {
		return ErrDataNodeSubscriptionUnsupported
	}
	active := lockForUpdate(tx).Select("id").
		Where("user_id = ? AND status = ? AND end_time > ?", user.Id, "active", now).
		Limit(1).Find(&UserSubscription{})
	if active.Error != nil {
		return active.Error
	}
	if active.RowsAffected != 0 {
		return ErrDataNodeSubscriptionUnsupported
	}

	// Only the Nth matching ID is needed. A count would not be a locking
	// read on all supported databases. Closed holds still count for the minute.
	for _, limit := range []struct {
		max       int
		condition string
		value     any
	}{
		{req.MaxOpenHolds, "status = ?", nodebilling.ReservationReserved},
		{req.MaxRequestsPerMinute, "created_at > ?", now - 60},
	} {
		if limit.max <= 0 {
			continue
		}
		nth := lockForUpdate(tx).Select("id").Where("user_id = ?", user.Id).
			Where(limit.condition, limit.value).Offset(limit.max - 1).Limit(1).Find(&DataNodeReservation{})
		if nth.Error != nil {
			return nth.Error
		}
		if nth.RowsAffected != 0 {
			return ErrDataNodeRateLimited
		}
	}
	return nil
}

// ReserveDataNodeQuota atomically validates a principal, holds wallet and
// token quota, and records an idempotent reservation for (nodeID, request_id).
func ReserveDataNodeQuota(nodeID string, req nodebilling.ReserveRequest, check DataNodePrincipalCheck) (*DataNodeReservation, error) {
	if err := nodebilling.ValidateNodeID(nodeID); err != nil {
		return nil, err
	}
	if err := req.Validate(); err != nil {
		return nil, err
	}
	var result *DataNodeReservation
	var reservedToken *Token
	err := DB.Transaction(func(tx *gorm.DB) error {
		var existing DataNodeReservation
		findErr := tx.Where("node_id = ? AND request_id = ?", nodeID, req.RequestID).First(&existing).Error
		if findErr == nil {
			replayed, replayErr := replayDataNodeReservation(&existing, req)
			if replayErr != nil {
				return replayErr
			}
			result = replayed
			return nil
		}
		if !errors.Is(findErr, gorm.ErrRecordNotFound) {
			return findErr
		}
		// Reject new holds that fall outside scope or carry a stale pricing
		// version only after checking for an existing reservation, so recovery
		// replays of a lost-response hold still return the existing hold.
		if req.ScopeDenied {
			return ErrDataNodeAccountUnavailable
		}
		if req.ExpectedPriceVersion != "" && req.PriceVersion != req.ExpectedPriceVersion {
			return ErrDataNodeSnapshotStale
		}

		var user User
		if err := lockForUpdate(tx).First(&user, req.UserID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrDataNodeAccountUnavailable
			}
			return err
		}
		if user.Status != common.UserStatusEnabled {
			return ErrDataNodeAccountUnavailable
		}
		var token Token
		if err := lockForUpdate(tx).First(&token, req.TokenID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrDataNodeTokenUnavailable
			}
			return err
		}
		now := common.GetTimestamp()
		if token.UserId != user.Id || token.Status != common.TokenStatusEnabled ||
			(token.ExpiredTime != -1 && token.ExpiredTime < now) {
			return ErrDataNodeTokenUnavailable
		}
		if check != nil {
			if err := check(&user, &token); err != nil {
				return err
			}
		}
		if req.TokenProof != "" {
			if err := checkDataNodeWalletAdmission(tx, &user, req, now); err != nil {
				return err
			}
		}
		estimated := req.EstimatedQuota
		insufficient := &DataNodeQuotaInsufficient{
			UserQuota:      int64(user.Quota),
			TokenRemain:    int64(token.RemainQuota),
			TokenUnlimited: token.UnlimitedQuota,
		}
		if req.AllowZeroBalance && estimated == 0 {
			if int64(user.Quota) < 0 {
				return insufficient
			}
			if !token.UnlimitedQuota && int64(token.RemainQuota) < 0 {
				return insufficient
			}
		} else {
			if int64(user.Quota) <= 0 || int64(user.Quota) < estimated {
				return insufficient
			}
			if !token.UnlimitedQuota && (int64(token.RemainQuota) <= 0 || int64(token.RemainQuota) < estimated) {
				return insufficient
			}
		}
		userBalanceAfter, err := checkDataNodeQuotaSub(int64(user.Quota), estimated)
		if err != nil {
			return err
		}
		tokenBalanceAfter, err := checkDataNodeQuotaSub(int64(token.RemainQuota), estimated)
		if err != nil {
			return err
		}
		if _, err := checkDataNodeQuotaAdd(int64(token.UsedQuota), estimated); err != nil {
			return err
		}

		if estimated > 0 {
			update := tx.Model(&User{}).Where("id = ? AND quota >= ?", user.Id, estimated).
				Update("quota", gorm.Expr("quota - ?", estimated))
			if update.Error != nil {
				return update.Error
			}
			if update.RowsAffected != 1 {
				return ErrDataNodeQuotaInsufficient
			}

			tokenQuery := tx.Model(&Token{}).Where("id = ? AND used_quota <= ?", token.Id, common.MaxWalletQuota-estimated)
			if !token.UnlimitedQuota {
				tokenQuery = tokenQuery.Where("remain_quota >= ?", estimated)
			}
			update = tokenQuery.Updates(map[string]any{
				"remain_quota":  gorm.Expr("remain_quota - ?", estimated),
				"used_quota":    gorm.Expr("used_quota + ?", estimated),
				"accessed_time": now,
			})
			if update.Error != nil {
				return update.Error
			}
			if update.RowsAffected != 1 {
				if token.UnlimitedQuota {
					return ErrDataNodeQuotaOverflow
				}
				return ErrDataNodeQuotaInsufficient
			}
		}

		reservation := DataNodeReservation{
			NodeID:        nodeID,
			RequestID:     req.RequestID,
			UserID:        user.Id,
			TokenID:       token.Id,
			Model:         req.Model,
			GroupName:     req.Group,
			PriceVersion:  req.PriceVersion,
			ReservedQuota: estimated,
			Status:        nodebilling.ReservationReserved,
			CreatedAt:     now,
			UpdatedAt:     now,
		}
		if err := tx.Create(&reservation).Error; err != nil {
			return err
		}
		delta := -estimated
		entry := DataNodeBillingEntry{
			NodeID:     nodeID,
			RequestID:  req.RequestID,
			TokenDelta: delta, HeldQuota: estimated,
			Kind:              "reserve",
			UserID:            user.Id,
			TokenID:           token.Id,
			DeltaQuota:        delta,
			UserBalanceAfter:  userBalanceAfter,
			TokenBalanceAfter: tokenBalanceAfter,
			CreatedAt:         now,
		}
		if err := tx.Create(&entry).Error; err != nil {
			return err
		}
		result = dataNodeReservationResult(&reservation)
		reservedToken = &token
		return nil
	})
	invalidateDataNodeQuotaCache(result, reservedToken)
	if err != nil {
		var existing DataNodeReservation
		if findErr := DB.Where("node_id = ? AND request_id = ?", nodeID, req.RequestID).First(&existing).Error; findErr == nil {
			replayed, replayErr := replayDataNodeReservation(&existing, req)
			if result == nil {
				invalidateDataNodeQuotaCache(&existing, nil)
			}
			return replayed, replayErr
		}
		return nil, err
	}
	return result, nil
}

func loadLockedReservation(tx *gorm.DB, nodeID, requestID string) (*DataNodeReservation, error) {
	var found DataNodeReservation
	if err := tx.Where("node_id = ? AND request_id = ?", nodeID, requestID).First(&found).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrDataNodeReservationNotFound
		}
		return nil, err
	}
	return &found, nil
}

func lockDataNodeUserTokenReservation(tx *gorm.DB, reservation *DataNodeReservation) (*User, *Token, error) {
	var user User
	if err := lockForUpdate(tx).Unscoped().First(&user, reservation.UserID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil, ErrDataNodeAccountUnavailable
		}
		return nil, nil, err
	}
	var token Token
	if err := lockForUpdate(tx).Unscoped().First(&token, reservation.TokenID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil, ErrDataNodeTokenUnavailable
		}
		return nil, nil, err
	}
	var locked DataNodeReservation
	if err := lockForUpdate(tx).First(&locked, reservation.Id).Error; err != nil {
		return nil, nil, err
	}
	*reservation = locked
	return &user, &token, nil
}

func canSettleDataNodeReservation(reservation *DataNodeReservation) bool {
	if reservation.Status == nodebilling.ReservationReserved {
		return true
	}
	// A reservation auto-released by the expiration sweeper during a prolonged
	// disconnect may still receive its real settlement once the link recovers.
	// Explicit pre-dispatch releases from a data node remain final.
	return reservation.Status == nodebilling.ReservationReleased &&
		reservation.ReleaseReason == nodebilling.ExpiredReleaseReason
}

// settleDataNodeUserAndToken moves the held balance to the actual charge and
// returns the computed delta, resulting balances, and the locked
// token whose key is needed to sync its quota cache after commit. used_quota is
// usage statistics, not a balance: a refund may take it below zero, as the
// other refund paths allow, instead of stranding the hold on a token whose
// usage was reset.
func settleDataNodeUserAndToken(tx *gorm.DB, reservation *DataNodeReservation, actual int64, now int64) (delta, userBalanceAfter, tokenBalanceAfter int64, token *Token, err error) {
	user, token, err := lockDataNodeUserTokenReservation(tx, reservation)
	if err != nil {
		return 0, 0, 0, nil, err
	}
	if !canSettleDataNodeReservation(reservation) {
		return 0, 0, 0, nil, ErrDataNodeReservationInvalid
	}
	if reservation.Status == nodebilling.ReservationReleased {
		// The sweeper already refunded ReservedQuota, so collect actual in full.
		delta = actual
	} else {
		delta = actual - reservation.ReservedQuota
	}
	userBalanceAfter, err = dataNodeQuotaAfter(int64(user.Quota), delta)
	if err != nil {
		return 0, 0, 0, nil, err
	}
	tokenBalanceAfter, err = dataNodeQuotaAfter(int64(token.RemainQuota), delta)
	if err != nil {
		return 0, 0, 0, nil, err
	}
	// used_quota moves by +delta in SQL, so the guard checks that direction.
	if _, err := dataNodeQuotaAfter(int64(token.UsedQuota), -delta); err != nil {
		return 0, 0, 0, nil, err
	}
	if _, err := checkDataNodeQuotaAdd(int64(user.UsedQuota), actual); err != nil {
		return 0, 0, 0, nil, err
	}
	if int64(user.RequestCount) < 0 || int64(user.RequestCount) >= common.MaxWalletQuota {
		return 0, 0, 0, nil, ErrDataNodeQuotaOverflow
	}

	if delta != 0 {
		userQuery := tx.Model(&User{}).Unscoped().Where("id = ?", user.Id)
		tokenQuery := tx.Model(&Token{}).Unscoped().Where("id = ?", token.Id)
		if delta > 0 {
			userQuery = userQuery.Where("quota >= ?", math.MinInt64+delta)
			tokenQuery = tokenQuery.Where("remain_quota >= ?", math.MinInt64+delta).
				Where("used_quota <= ?", common.MaxWalletQuota-delta)
		} else {
			refund := -delta
			userQuery = userQuery.Where("quota <= ?", common.MaxWalletQuota-refund)
			tokenQuery = tokenQuery.Where("remain_quota <= ?", common.MaxWalletQuota-refund).
				Where("used_quota >= ?", math.MinInt64+refund)
		}
		update := userQuery.Update("quota", gorm.Expr("quota - ?", delta))
		if update.Error != nil {
			return 0, 0, 0, nil, update.Error
		}
		if update.RowsAffected != 1 {
			return 0, 0, 0, nil, ErrDataNodeQuotaOverflow
		}
		update = tokenQuery.Updates(map[string]any{
			"remain_quota":  gorm.Expr("remain_quota - ?", delta),
			"used_quota":    gorm.Expr("used_quota + ?", delta),
			"accessed_time": now,
		})
		if update.Error != nil {
			return 0, 0, 0, nil, update.Error
		}
		if update.RowsAffected != 1 {
			return 0, 0, 0, nil, ErrDataNodeQuotaOverflow
		}
	}

	usageUpdate := tx.Model(&User{}).Unscoped().
		Where("id = ? AND used_quota <= ? AND request_count < ?", user.Id, common.MaxWalletQuota-actual, common.MaxWalletQuota).
		Updates(map[string]any{
			"used_quota":    gorm.Expr("used_quota + ?", actual),
			"request_count": gorm.Expr("request_count + ?", 1),
		})
	if usageUpdate.Error != nil {
		return 0, 0, 0, nil, usageUpdate.Error
	}
	if usageUpdate.RowsAffected != 1 {
		return 0, 0, 0, nil, ErrDataNodeQuotaOverflow
	}
	return delta, userBalanceAfter, tokenBalanceAfter, token, nil
}

// recordDataNodeChannelUsage runs in the same transaction as the first charge.
// A removed channel has no counter left, but its request still has to settle.
func recordDataNodeChannelUsage(tx *gorm.DB, channelID int, actual int64) error {
	if channelID <= 0 || actual == 0 {
		return nil
	}
	update := tx.Model(&Channel{}).Where("id = ? AND COALESCE(used_quota, 0) <= ?", channelID, common.MaxWalletQuota-actual).
		UpdateColumn("used_quota", gorm.Expr("COALESCE(used_quota, 0) + ?", actual))
	if update.Error != nil || update.RowsAffected != 0 {
		return update.Error
	}
	err := lockForUpdate(tx).Select("id").Take(&Channel{}, channelID).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	return ErrDataNodeQuotaOverflow
}

// DataNodeSettleResult reports the reservation state after settlement and
// whether this call performed the initial balance transition.
type DataNodeSettleResult struct {
	Reservation       *DataNodeReservation
	Applied           bool
	UserBalanceBefore int64
	UserBalanceAfter  int64
}

// SettleDataNodeQuota applies the final charge for a reservation exactly once.
func SettleDataNodeQuota(nodeID string, req nodebilling.SettleRequest) (*DataNodeReservation, error) {
	outcome, err := SettleDataNodeQuotaWithResult(nodeID, req)
	if err != nil {
		return nil, err
	}
	return outcome.Reservation, nil
}

// SettleDataNodeQuotaWithResult applies the final charge once and also returns
// the wallet balance transition so callers can trigger low-quota alerts once.
func SettleDataNodeQuotaWithResult(nodeID string, req nodebilling.SettleRequest) (*DataNodeSettleResult, error) {
	if err := nodebilling.ValidateNodeID(nodeID); err != nil {
		return nil, err
	}
	if err := req.Validate(); err != nil {
		return nil, err
	}
	var outcome *DataNodeSettleResult
	var settledToken *Token
	var err error
	for range 2 {
		outcome = nil
		settledToken = nil
		err = DB.Transaction(func(tx *gorm.DB) error {
			reservation, err := loadLockedReservation(tx, nodeID, req.RequestID)
			if err != nil {
				return err
			}
			now := common.GetTimestamp()
			switch reservation.Status {
			case nodebilling.ReservationSettled:
				if reservation.ActualQuota == nil || *reservation.ActualQuota != req.ActualQuota {
					return ErrDataNodeReservationConflict
				}
				outcome = &DataNodeSettleResult{Reservation: dataNodeReservationResult(reservation)}
				return nil
			default:
				if !canSettleDataNodeReservation(reservation) {
					return ErrDataNodeReservationInvalid
				}
			}
			delta, userBalanceAfter, tokenBalanceAfter, token, err := settleDataNodeUserAndToken(tx, reservation, req.ActualQuota, now)
			if err != nil {
				return err
			}
			actual := req.ActualQuota
			if err := recordDataNodeChannelUsage(tx, req.ChannelID, actual); err != nil {
				return err
			}
			reservation.ActualQuota = &actual
			reservation.Status = nodebilling.ReservationSettled
			reservation.UpdatedAt = now
			reservation.SettledAt = now
			if err := tx.Save(reservation).Error; err != nil {
				return err
			}
			entry := DataNodeBillingEntry{
				NodeID:     nodeID,
				RequestID:  req.RequestID,
				TokenDelta: -delta, HeldQuota: 0,
				Kind:              "settle",
				UserID:            reservation.UserID,
				TokenID:           reservation.TokenID,
				DeltaQuota:        -delta,
				UserBalanceAfter:  userBalanceAfter,
				TokenBalanceAfter: tokenBalanceAfter,
				ActualQuota:       &actual,
				CreatedAt:         now,
			}
			if err := tx.Create(&entry).Error; err != nil {
				return err
			}
			// Reminders track completed charges. Add back other open holds so
			// concurrent reservations cannot hide or duplicate a threshold crossing.
			// Keep the actual available balance in the ledger entry above.
			balance := userBalanceAfter
			if actual > 0 && common.QuotaRemindEnabled {
				var holds []int64
				if err := lockForUpdate(tx).Model(&DataNodeReservation{}).
					Where("user_id = ? AND status = ?", reservation.UserID, nodebilling.ReservationReserved).
					Pluck("reserved_quota", &holds).Error; err != nil {
					return err
				}
				for _, hold := range holds {
					balance += hold
				}
			}
			outcome = &DataNodeSettleResult{
				Reservation:       dataNodeReservationResult(reservation),
				Applied:           true,
				UserBalanceBefore: balance + actual,
				UserBalanceAfter:  balance,
			}
			settledToken = token
			return nil
		})
		if outcome != nil {
			invalidateDataNodeQuotaCache(outcome.Reservation, settledToken)
		}
		if err == nil {
			return outcome, nil
		}
		if !errors.Is(err, ErrDataNodeReservationInvalid) && !errors.Is(err, ErrDataNodeReservationConflict) {
			return nil, err
		}
	}
	return nil, err
}

// ReleaseDataNodeQuota returns a reservation that never reached upstream.
func ReleaseDataNodeQuota(nodeID string, req nodebilling.ReleaseRequest) (*DataNodeReservation, error) {
	return releaseDataNodeQuota(nodeID, req, false)
}

func releaseDataNodeQuota(nodeID string, req nodebilling.ReleaseRequest, allowExpiredReason bool) (*DataNodeReservation, error) {
	if err := nodebilling.ValidateNodeID(nodeID); err != nil {
		return nil, err
	}
	if err := req.Validate(); err != nil {
		return nil, err
	}
	if !allowExpiredReason && req.Reason == nodebilling.ExpiredReleaseReason {
		return nil, errors.New("reserved release reason")
	}
	var result *DataNodeReservation
	var releasedToken *Token
	var err error
	for range 2 {
		result = nil
		releasedToken = nil
		err = DB.Transaction(func(tx *gorm.DB) error {
			reservation, err := loadLockedReservation(tx, nodeID, req.RequestID)
			if err != nil {
				return err
			}
			now := common.GetTimestamp()
			switch reservation.Status {
			case nodebilling.ReservationReleased:
				result = dataNodeReservationResult(reservation)
				return nil
			case nodebilling.ReservationSettled:
				return ErrDataNodeReservationInvalid
			case nodebilling.ReservationReserved:
			default:
				return ErrDataNodeReservationInvalid
			}
			refund := reservation.ReservedQuota
			userBalanceAfter, tokenBalanceAfter, token, err := releaseDataNodeUserAndToken(tx, reservation, refund, now)
			if err != nil {
				return err
			}
			reservation.Status = nodebilling.ReservationReleased
			reservation.ReleaseReason = req.Reason
			reservation.UpdatedAt = now
			reservation.ReleasedAt = now
			if err := tx.Save(reservation).Error; err != nil {
				return err
			}
			entry := DataNodeBillingEntry{
				NodeID:     nodeID,
				RequestID:  req.RequestID,
				TokenDelta: refund, HeldQuota: 0,
				Kind:              "release",
				UserID:            reservation.UserID,
				TokenID:           reservation.TokenID,
				DeltaQuota:        refund,
				UserBalanceAfter:  userBalanceAfter,
				TokenBalanceAfter: tokenBalanceAfter,
				CreatedAt:         now,
			}
			if err := tx.Create(&entry).Error; err != nil {
				return err
			}
			result = dataNodeReservationResult(reservation)
			releasedToken = token
			return nil
		})
		invalidateDataNodeQuotaCache(result, releasedToken)
		if err == nil {
			return result, nil
		}
		if !errors.Is(err, ErrDataNodeReservationInvalid) && !errors.Is(err, ErrDataNodeReservationConflict) {
			return nil, err
		}
	}
	return nil, err
}

func releaseDataNodeUserAndToken(tx *gorm.DB, reservation *DataNodeReservation, refund int64, now int64) (int64, int64, *Token, error) {
	user, token, err := lockDataNodeUserTokenReservation(tx, reservation)
	if err != nil {
		return 0, 0, nil, err
	}
	if reservation.Status != nodebilling.ReservationReserved {
		return 0, 0, nil, ErrDataNodeReservationInvalid
	}
	userBalanceAfter, err := checkDataNodeQuotaAdd(int64(user.Quota), refund)
	if err != nil {
		return 0, 0, nil, err
	}
	tokenBalanceAfter, err := checkDataNodeQuotaAdd(int64(token.RemainQuota), refund)
	if err != nil {
		return 0, 0, nil, err
	}
	if _, err := checkDataNodeQuotaSub(int64(token.UsedQuota), refund); err != nil {
		return 0, 0, nil, err
	}
	if refund != 0 {
		update := tx.Model(&User{}).Unscoped().
			Where("id = ? AND quota <= ?", user.Id, common.MaxWalletQuota-refund).
			Update("quota", gorm.Expr("quota + ?", refund))
		if update.Error != nil {
			return 0, 0, nil, update.Error
		}
		if update.RowsAffected != 1 {
			return 0, 0, nil, ErrDataNodeQuotaOverflow
		}
		update = tx.Model(&Token{}).Unscoped().
			Where("id = ? AND remain_quota <= ? AND used_quota >= ?", token.Id, common.MaxWalletQuota-refund, math.MinInt64+refund).
			Updates(map[string]any{
				"remain_quota":  gorm.Expr("remain_quota + ?", refund),
				"used_quota":    gorm.Expr("used_quota - ?", refund),
				"accessed_time": now,
			})
		if update.Error != nil {
			return 0, 0, nil, update.Error
		}
		if update.RowsAffected != 1 {
			return 0, 0, nil, ErrDataNodeQuotaOverflow
		}
	}
	return userBalanceAfter, tokenBalanceAfter, token, nil
}

// RecordDataNodeConsumeLog stores the consume log and its credential in one
// transaction on the log database. The credential is keyed by the reservation,
// not the relay request ID or an existing log row. Repeated calls, including a
// replay with a different log payload, leave the first stored log unchanged.
// The user, token, and charge come from the reservation.
func RecordDataNodeConsumeLog(reservation *DataNodeReservation, log *nodebilling.ConsumeLog) error {
	if reservation == nil || log == nil || reservation.ActualQuota == nil || !common.LogConsumeEnabled {
		return nil
	}
	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		return errors.New("data node consume logs do not support ClickHouse")
	}
	quota := int(*reservation.ActualQuota)
	row := &Log{
		UserId:            reservation.UserID,
		Username:          log.Username,
		CreatedAt:         log.CreatedAt,
		Type:              LogTypeConsume,
		Content:           log.Content,
		PromptTokens:      log.PromptTokens,
		CompletionTokens:  log.CompletionTokens,
		TokenName:         log.TokenName,
		ModelName:         log.ModelName,
		Quota:             quota,
		ChannelId:         log.ChannelId,
		TokenId:           reservation.TokenID,
		UseTime:           log.UseTime,
		IsStream:          log.IsStream,
		Group:             log.Group,
		RequestId:         log.RequestId,
		UpstreamRequestId: log.UpstreamRequestId,
		Other:             log.Other,
	}
	if row.RequestId == "" {
		row.RequestId = reservation.RequestID
	}
	// Client IP is optional and must be present only when this user permits it.
	row.Ip = ""
	if log.Ip != "" {
		settingMap, err := GetUserSetting(reservation.UserID, false)
		if err != nil {
			return err
		}
		if settingMap.RecordIpLog {
			row.Ip = log.Ip
		}
	}

	inserted := false
	err := LOG_DB.Transaction(func(tx *gorm.DB) error {
		receipt := DataNodeLogReceipt{NodeID: reservation.NodeID, RequestID: reservation.RequestID}
		if common.UsingLogDatabase(common.DatabaseTypeMySQL) {
			// A no-op upsert reports one affected row with clientFoundRows=true.
			// Only a duplicate on the receipt itself is a successful replay.
			if err := tx.Create(&receipt).Error; err != nil {
				var duplicate *mysql.MySQLError
				if errors.Is(err, gorm.ErrDuplicatedKey) || (errors.As(err, &duplicate) && duplicate.Number == 1062) {
					return nil
				}
				return err
			}
		} else {
			result := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&receipt)
			if result.Error != nil || result.RowsAffected == 0 {
				return result.Error
			}
		}
		if err := tx.Create(row).Error; err != nil {
			return err
		}
		inserted = true
		return nil
	})
	if err != nil {
		return err
	}
	if inserted && common.DataExportEnabled {
		var cacheMetrics struct {
			CacheTokens      int64 `json:"cache_tokens"`
			CacheWriteTokens int64 `json:"cache_write_tokens"`
		}
		if log.Other != "" {
			_ = common.UnmarshalJsonStr(log.Other, &cacheMetrics)
		}
		LogQuotaData(QuotaDataLogParams{
			UserID: reservation.UserID, Username: log.Username, ModelName: log.ModelName,
			Quota: quota, CreatedAt: log.CreatedAt, TokenUsed: log.PromptTokens + log.CompletionTokens,
			CacheReadTokens: cacheMetrics.CacheTokens, CacheCreationTokens: cacheMetrics.CacheWriteTokens,
			UseGroup: log.Group, TokenID: reservation.TokenID, ChannelID: log.ChannelId, NodeName: reservation.NodeID,
		})
	}
	return nil
}

// RecordDataNodeErrorLog persists a failed relay log reported asynchronously by
// a data node. It is best-effort and independent of the billing ledger.
func RecordDataNodeErrorLog(nodeID string, req nodebilling.ErrorLogRequest) error {
	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		return errors.New("data node error logs do not support ClickHouse")
	}
	ip := ""
	if req.IP != "" && req.UserID > 0 {
		if settingMap, err := GetUserSetting(req.UserID, false); err == nil && settingMap.RecordIpLog {
			ip = req.IP
		}
	}
	row := &Log{
		UserId:            req.UserID,
		Username:          req.Username,
		CreatedAt:         req.CreatedAt,
		Type:              LogTypeError,
		Content:           req.Content,
		TokenName:         req.TokenName,
		ModelName:         req.ModelName,
		ChannelId:         req.ChannelID,
		TokenId:           req.TokenID,
		UseTime:           req.UseTime,
		IsStream:          req.IsStream,
		Group:             req.Group,
		Ip:                ip,
		RequestId:         req.RequestID,
		UpstreamRequestId: req.UpstreamRequestID,
		Other:             req.Other,
	}
	if row.RequestId == "" {
		row.RequestId = nodeID
	}
	return LOG_DB.Create(row).Error
}

// DataNodeReservationToWire maps a stored reservation to the internal API
// representation without exposing the local primary key.
func DataNodeReservationToWire(r *DataNodeReservation) *nodebilling.Reservation {
	if r == nil {
		return nil
	}
	wire := &nodebilling.Reservation{
		NodeID:        r.NodeID,
		RequestID:     r.RequestID,
		UserID:        r.UserID,
		TokenID:       r.TokenID,
		Model:         r.Model,
		Group:         r.GroupName,
		PriceVersion:  r.PriceVersion,
		ReservedQuota: r.ReservedQuota,
		Status:        r.Status,
		ReleaseReason: r.ReleaseReason,
		CreatedAt:     r.CreatedAt,
		UpdatedAt:     r.UpdatedAt,
		SettledAt:     r.SettledAt,
		ReleasedAt:    r.ReleasedAt,
	}
	if r.ActualQuota != nil {
		value := *r.ActualQuota
		wire.ActualQuota = &value
	}
	return wire
}

// DataNodeReservationSweeper carries the scan cursor between ticks of one
// worker. Reaching the end starts a new pass, including previously failed rows.
type DataNodeReservationSweeper struct {
	lastID int
}

func SweepExpiredDataNodeReservations(now, ttlSeconds int64, limit int) (int, error) {
	var sweeper DataNodeReservationSweeper
	return sweeper.Sweep(now, ttlSeconds, limit)
}

func (s *DataNodeReservationSweeper) Sweep(now, ttlSeconds int64, limit int) (int, error) {
	return s.sweep(now, ttlSeconds, limit, max(limit*10, 2000))
}

func (s *DataNodeReservationSweeper) sweep(now, ttlSeconds int64, limit, maxScan int) (int, error) {
	if ttlSeconds <= 0 {
		return 0, errors.New("reservation ttl must be positive")
	}
	if limit <= 0 {
		limit = 100
	}
	cutoff := now - ttlSeconds
	released := 0
	scanned := 0
	var firstErr error
	for released < limit && scanned < maxScan {
		var expired []DataNodeReservation
		if err := DB.Select("id", "node_id", "request_id").
			Where("status = ? AND created_at <= ? AND id > ?", nodebilling.ReservationReserved, cutoff, s.lastID).
			Order("id ASC").Limit(min(limit, maxScan-scanned)).Find(&expired).Error; err != nil {
			if firstErr == nil {
				firstErr = err
			}
			break
		}
		if len(expired) == 0 {
			s.lastID = 0
			break
		}
		for _, reservation := range expired {
			if released >= limit {
				return released, firstErr
			}
			s.lastID = reservation.Id
			scanned++
			_, releaseErr := releaseDataNodeQuota(reservation.NodeID, nodebilling.ReleaseRequest{
				RequestID: reservation.RequestID, Reason: nodebilling.ExpiredReleaseReason,
			}, true)
			if releaseErr == nil {
				released++
				continue
			}
			if errors.Is(releaseErr, ErrDataNodeReservationInvalid) ||
				errors.Is(releaseErr, ErrDataNodeReservationConflict) ||
				errors.Is(releaseErr, ErrDataNodeReservationNotFound) {
				continue
			}
			if errors.Is(releaseErr, ErrDataNodeAccountUnavailable) || errors.Is(releaseErr, ErrDataNodeTokenUnavailable) {
				common.SysError(common.LogText("data node expired reservation needs manual reconciliation: node=%s request_id=%s error=%v", reservation.NodeID, reservation.RequestID, releaseErr))
				continue
			}
			if firstErr == nil {
				firstErr = releaseErr
			}
		}
	}
	return released, firstErr
}
