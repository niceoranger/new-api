package model

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/pkg/nodebilling"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	// localBillingNode cannot be a registered data node ID, so these events
	// never collide with a node's reservation namespace.
	localBillingNode    = "@local"
	localReserve        = "reserve"
	localSettle         = "settle"
	localRelease        = "release"
	localExpiredRelease = "expired_release"
	localMaxAttempts    = 3

	defaultLocalBillingHoldTTL = 6 * 60 * 60
	localBillingSweepInterval  = time.Minute
	localBillingSweepLimit     = 128
)

var (
	ErrLocalWalletInsufficient = errors.New("insufficient wallet quota")
	ErrLocalTokenInsufficient  = errors.New("insufficient token quota")
	ErrLocalBillingClosed      = errors.New("stale or closed local reservation")
)

// LocalBillingHold tracks only currently open @local holds so sweeping stale
// holds and checking refund/delete guards stay O(open holds) instead of
// rescanning the append-only BillingEvent ledger forever.
type LocalBillingHold struct {
	RequestID      string `gorm:"type:varchar(64);primaryKey"`
	UserID         int    `gorm:"not null;index"`
	TokenID        int    `gorm:"not null"`
	SubscriptionID int    `gorm:"not null;default:0"`
	HeldQuota      int64  `gorm:"type:bigint;not null"`
	CreatedAt      int64  `gorm:"type:bigint;not null;index"`
	UpdatedAt      int64  `gorm:"type:bigint;not null;index"`
}

func (LocalBillingHold) TableName() string { return "local_billing_holds" }

// HasOpenBillingHoldsTx reports whether userID currently has any unsettled
// local hold or reserved data-node hold inside tx.
func HasOpenBillingHoldsTx(tx *gorm.DB, userID int) (bool, error) {
	if userID <= 0 {
		return false, nil
	}
	if tx.Migrator().HasTable(&LocalBillingHold{}) {
		var count int64
		if err := tx.Model(&LocalBillingHold{}).Where("user_id = ?", userID).Limit(1).Count(&count).Error; err != nil {
			return false, err
		}
		if count > 0 {
			return true, nil
		}
	}
	if tx.Migrator().HasTable(&DataNodeReservation{}) {
		var count int64
		if err := tx.Model(&DataNodeReservation{}).
			Where("user_id = ? AND status = ?", userID, nodebilling.ReservationReserved).
			Limit(1).Count(&count).Error; err != nil {
			return false, err
		}
		if count > 0 {
			return true, nil
		}
	}
	return false, nil
}

// migrateOpenLocalBillingHolds backfills open @local holds once when upgrading
// from a schema that did not yet have local_billing_holds.
func migrateOpenLocalBillingHolds(hadTableBefore bool) error {
	if hadTableBefore || !DB.Migrator().HasTable(&BillingEvent{}) {
		return nil
	}
	sub := DB.Model(&BillingEvent{}).
		Select("MAX(id) AS max_id").
		Where("node_id = ?", localBillingNode).
		Group("request_id")
	var rows []BillingEvent
	if err := DB.Model(&BillingEvent{}).
		Joins("JOIN (?) latest ON latest.max_id = data_node_billing_entries.id", sub).
		Where("node_id = ? AND kind NOT IN ? AND held_quota > 0",
			localBillingNode, []string{localSettle, localRelease, localExpiredRelease}).
		Find(&rows).Error; err != nil {
		return err
	}
	if len(rows) == 0 {
		return nil
	}
	holds := make([]LocalBillingHold, 0, len(rows))
	for i := range rows {
		r := &rows[i]
		holds = append(holds, LocalBillingHold{
			RequestID: r.RequestID, UserID: r.UserID, TokenID: r.TokenID,
			SubscriptionID: r.SubscriptionID, HeldQuota: r.HeldQuota,
			CreatedAt: r.CreatedAt, UpdatedAt: r.CreatedAt,
		})
	}
	return DB.Clauses(clause.OnConflict{DoNothing: true}).CreateInBatches(holds, 200).Error
}

// LocalBilling is the hold of one server-issued request. Held and
// SubscriptionID follow the last committed event, so a session that lost a
// commit acknowledgement, or whose hold was closed elsewhere, cannot move it
// again.
type LocalBilling struct {
	ID             string // unique event identity issued by the server
	RelayID        string // relay request ID, kept for support lookups only
	UserID         int
	TokenID        int // zero for playground requests
	Subscription   bool
	SubscriptionID int
	Held           int // quota currently held
	// Midjourney, when set, has its refund marker written with the settlement.
	Midjourney *Midjourney
}

type LocalBillingResult struct {
	Pre        *SubscriptionPreConsumeResult // subscription chosen by the first hold
	Settlement SubscriptionSettleResult      // subscription leg of a settlement
	Trusted    bool                          // the first hold was skipped
	Balance    int                           // committed wallet balance before the operation
}

type localBillingOp struct {
	kind           string
	target         int
	strict         bool
	trustThreshold float64
	fallback       *Log
}

// Reserve creates the first hold, or raises an existing one to target. strict
// rejects a raise the committed wallet balance cannot cover. A trustThreshold
// above zero lets a wealthy wallet skip the first hold.
func (b *LocalBilling) Reserve(target int, initial, strict bool, trustThreshold float64) (LocalBillingResult, error) {
	kind := localReserve
	if !initial {
		// Each raised amount is its own event, so a refund can replay them.
		kind = "add:" + strconv.Itoa(target)
	}
	return b.apply(localBillingOp{kind: kind, target: target, strict: strict, trustThreshold: trustThreshold})
}

// Close settles the hold at actual, or releases all of it. fallback is queued
// with the settlement, so a crash before the detailed consume log still
// leaves a record of the charge.
func (b *LocalBilling) Close(actual int, release bool, fallback *Log) (LocalBillingResult, error) {
	if release {
		return b.apply(localBillingOp{kind: localRelease})
	}
	return b.apply(localBillingOp{kind: localSettle, target: actual, fallback: fallback})
}

// apply retries only a confirmed rollback caused by a transient failure. An
// operation whose commit result is unknown is returned to the caller as is.
func (b *LocalBilling) apply(op localBillingOp) (LocalBillingResult, error) {
	if b.ID == "" || b.UserID <= 0 || b.TokenID < 0 || op.target < 0 || op.target > common.MaxQuota || b.Held < 0 || b.Held > common.MaxQuota {
		return LocalBillingResult{}, errors.New("invalid billing request")
	}
	var result LocalBillingResult
	var err error
	for range localMaxAttempts {
		result, err = b.attempt(op)
		if !IsRetryableSettlementError(err) {
			break
		}
	}
	return result, err
}

func (b *LocalBilling) attempt(op localBillingOp) (LocalBillingResult, error) {
	var result LocalBillingResult
	var token Token
	event := BillingEvent{
		NodeID: localBillingNode, RequestID: b.ID, RelayRequestID: b.RelayID, Kind: op.kind,
		UserID: b.UserID, TokenID: b.TokenID, SubscriptionID: b.SubscriptionID, CreatedAt: common.GetTimestamp(),
	}
	tx := DB.Begin()
	if tx.Error != nil {
		return result, tx.Error
	}
	defer func() {
		if v := recover(); v != nil {
			tx.Rollback()
			panic(v)
		}
	}()
	if err := b.post(tx, &event, op, &token, &result); err != nil {
		if rb := tx.Rollback().Error; rb != nil {
			return result, fmt.Errorf("%w: rollback failed: %v: %w", ErrSettlementOutcomeUncertain, rb, err)
		}
		return result, fmt.Errorf("%w: %w", ErrSettlementRolledBack, err)
	}
	err := tx.Commit().Error
	// A lost commit acknowledgement leaves the persisted change in doubt,
	// so the caches are evicted either way.
	if event.DeltaQuota != 0 {
		invalidateWalletBalance(b.UserID)
	}
	if event.TokenDelta != 0 {
		invalidateTokenBalance(token.Key)
	}
	if err != nil {
		return result, fmt.Errorf("%w: commit failed: %w", ErrSettlementOutcomeUncertain, err)
	}
	b.Held = int(event.HeldQuota)
	b.SubscriptionID = event.SubscriptionID
	return result, nil
}

// post applies one operation inside tx. Rows are locked in the shared order
// user, token, subscription, which task and direct charge settlements use as
// well. dataNodeQuotaAfter(value, debit) subtracts a positive debit.
func (b *LocalBilling) post(tx *gorm.DB, event *BillingEvent, op localBillingOp, token *Token, result *LocalBillingResult) error {
	initial := op.kind == localReserve
	closing := op.kind == localSettle || op.kind == localRelease || op.kind == localExpiredRelease
	target := op.target

	var user User
	userQuery := lockForUpdate(tx).Select("id", "quota", "username")
	if closing {
		// A user soft-deleted while a request was in flight still owns its hold.
		userQuery = userQuery.Unscoped()
	}
	if err := userQuery.First(&user, b.UserID).Error; err != nil {
		return err
	}
	result.Balance = user.Quota
	if b.TokenID > 0 {
		query := lockForUpdate(tx).Where("user_id = ?", b.UserID)
		if closing {
			// A token deleted during the request still owns its hold.
			query = query.Unscoped()
		}
		if err := query.First(token, b.TokenID).Error; err != nil {
			return err
		}
	}

	// The first hold has no event to lock. Locking the missing key would take
	// a gap lock, and first holds of other users insert into that same gap,
	// so on MySQL they would deadlock with each other. The unique key rejects
	// a repeated first hold instead.
	var last BillingEvent
	history := tx.Where("node_id = ? AND request_id = ?", event.NodeID, b.ID)
	if !initial {
		history = lockForUpdate(history)
	}
	if err := history.Order("id DESC").Limit(1).Find(&last).Error; err != nil {
		return err
	}
	effectiveHeld := b.Held
	if initial {
		if last.Id != 0 || b.Held != 0 || b.SubscriptionID != 0 {
			return errors.New("duplicate local reservation")
		}
	} else if op.kind == localSettle && last.Kind == localExpiredRelease {
		// A late settlement after TTL expiration must still collect the actual
		// charge so long-running requests cannot become free after release.
		if last.UserID != b.UserID || last.TokenID != b.TokenID ||
			last.SubscriptionID != b.SubscriptionID || b.Subscription != (last.SubscriptionID > 0) {
			return ErrLocalBillingClosed
		}
		effectiveHeld = 0
	} else if err := b.checkOpen(&last); err != nil {
		return err
	}

	if !b.Subscription {
		if initial {
			// Trust never skips a hold the balance could not cover.
			if user.Quota <= 0 || user.Quota < target {
				return ErrLocalWalletInsufficient
			}
			allowed, err := userActiveSubscriptionsAllowWalletOverflowTx(tx, b.UserID)
			if err != nil {
				return err
			}
			if !allowed {
				// An active strict subscription must be billed instead.
				return ErrLocalWalletInsufficient
			}
			if op.trustThreshold > 0 && float64(user.Quota) > op.trustThreshold &&
				(b.TokenID == 0 || token.UnlimitedQuota || float64(token.RemainQuota) > op.trustThreshold) {
				target = 0
				result.Trusted = true
			}
		}
		delta := int64(target - effectiveHeld)
		// A raise asked for before submission must be covered, like the
		// first hold. A later raise and the final charge may go into arrears.
		if op.strict && delta > int64(user.Quota) {
			return ErrLocalWalletInsufficient
		}
		event.DeltaQuota = -delta
	}
	delta := int64(target - effectiveHeld)
	if !closing && b.TokenID > 0 && !token.UnlimitedQuota && delta > 0 && int64(token.RemainQuota) < delta {
		return ErrLocalTokenInsufficient
	}
	if closing {
		actual := int64(target)
		event.ActualQuota = &actual
	} else {
		event.HeldQuota = int64(target)
	}

	if b.Subscription {
		if err := b.applySubscription(tx, event, op.kind, delta, result); err != nil {
			return err
		}
	}
	balance, err := dataNodeQuotaAfter(int64(user.Quota), -event.DeltaQuota)
	if err != nil {
		return err
	}
	event.UserBalanceAfter = balance
	if !b.Subscription && delta != 0 {
		if err := tx.Unscoped().Model(&user).UpdateColumn("quota", balance).Error; err != nil {
			return err
		}
	}
	if b.TokenID > 0 {
		remaining, err := dataNodeQuotaAfter(int64(token.RemainQuota), delta)
		if err != nil {
			return err
		}
		used, err := dataNodeQuotaAfter(int64(token.UsedQuota), -delta)
		if err != nil {
			return err
		}
		event.TokenBalanceAfter, event.TokenDelta = remaining, -delta
		if delta != 0 {
			updates := map[string]any{"remain_quota": remaining, "used_quota": used, "accessed_time": event.CreatedAt}
			if err := tx.Unscoped().Model(token).UpdateColumns(updates).Error; err != nil {
				return err
			}
		}
	}
	if op.kind == localSettle && b.Midjourney != nil {
		if err := b.Midjourney.markChargedTx(tx, event); err != nil {
			return err
		}
	}
	if err := tx.Create(event).Error; err != nil {
		return err
	}
	if closing {
		if err := tx.Where("request_id = ?", b.ID).Delete(&LocalBillingHold{}).Error; err != nil {
			return err
		}
	} else if event.HeldQuota > 0 {
		hold := LocalBillingHold{
			RequestID: b.ID, UserID: b.UserID, TokenID: b.TokenID,
			SubscriptionID: event.SubscriptionID, HeldQuota: event.HeldQuota,
			CreatedAt: event.CreatedAt, UpdatedAt: event.CreatedAt,
		}
		if initial {
			if err := tx.Create(&hold).Error; err != nil {
				return err
			}
		} else if err := tx.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "request_id"}},
			DoUpdates: clause.AssignmentColumns([]string{"held_quota", "updated_at", "subscription_id"}),
		}).Create(&hold).Error; err != nil {
			return err
		}
	}
	if op.fallback != nil && common.LogConsumeEnabled && ConsumeLogOutboxEnabled() {
		row := *op.fallback
		row.UserId, row.Username = b.UserID, user.Username
		row.TokenId, row.TokenName = b.TokenID, token.Name
		row.Quota, row.Type, row.CreatedAt = target, LogTypeConsume, event.CreatedAt
		return EnqueuePendingConsumeLogTx(tx, b.ID, &row)
	}
	return nil
}

// checkOpen rejects an operation that does not continue the last committed
// event: the hold was already closed, or this session is behind it.
func (b *LocalBilling) checkOpen(last *BillingEvent) error {
	switch {
	case last.Id == 0,
		last.UserID != b.UserID,
		last.TokenID != b.TokenID,
		last.SubscriptionID != b.SubscriptionID,
		b.Subscription != (last.SubscriptionID > 0),
		last.HeldQuota != int64(b.Held),
		last.Kind == localSettle,
		last.Kind == localRelease,
		last.Kind == localExpiredRelease:
		return ErrLocalBillingClosed
	}
	return nil
}

// applySubscription performs the subscription leg. delta is the change of
// held usage: positive takes more, negative gives back.
func (b *LocalBilling) applySubscription(tx *gorm.DB, event *BillingEvent, kind string, delta int64, result *LocalBillingResult) error {
	var err error
	switch kind {
	case localReserve:
		result.Pre, err = preConsumeUserSubscriptionTx(tx, b.ID, b.UserID, delta)
		if err == nil {
			event.SubscriptionID = result.Pre.UserSubscriptionId
		}
	case localRelease, localExpiredRelease:
		// The pre-consume record returns the first hold. A raise has no
		// record of its own, so its amount is given back directly.
		err = refundSubscriptionPreConsumeTx(tx, b.ID)
		if err == nil {
			var first BillingEvent
			err = tx.Where("node_id = ? AND request_id = ? AND kind = ?", event.NodeID, b.ID, localReserve).First(&first).Error
			if err == nil && first.HeldQuota < int64(b.Held) {
				err = postConsumeUserSubscriptionDeltaTx(tx, b.SubscriptionID, first.HeldQuota-int64(b.Held))
			}
		}
	case localSettle:
		// Usage has happened, so a capped overrun may charge the wallet.
		result.Settlement, err = settleUserSubscriptionDeltaTx(tx, b.SubscriptionID, b.UserID, delta, true)
		event.DeltaQuota = -int64(result.Settlement.WalletDeducted)
	default:
		err = postConsumeUserSubscriptionDeltaStrictTx(tx, b.SubscriptionID, b.UserID, delta)
	}
	if err != nil {
		return err
	}
	event.SubscriptionDelta = delta
	if kind == localSettle {
		// A cap can leave part of the delta unapplied.
		event.SubscriptionDelta = result.Settlement.Applied
	}
	return nil
}

// LocalBillingSweeper releases local holds whose process disappeared before
// settle or refund. It queries the compact LocalBillingHold index (only active
// holds) rather than rescanning the entire append-only ledger.
type LocalBillingSweeper struct {
	lastRequestID string
}

// Sweep releases holds left open for longer than ttlSeconds. Expired holds are
// recorded with localExpiredRelease so a late Settle can still collect the
// actual charge instead of granting free usage.
func (s *LocalBillingSweeper) Sweep(now, ttlSeconds int64, limit int) (int, error) {
	if ttlSeconds <= 0 || limit <= 0 || now <= ttlSeconds {
		return 0, errors.New("invalid local billing sweep")
	}
	limit = min(limit, 500)
	cutoff := now - ttlSeconds
	var holds []LocalBillingHold
	err := DB.Where("updated_at <= ? AND request_id > ?", cutoff, s.lastRequestID).
		Order("request_id ASC").Limit(limit).Find(&holds).Error
	if err != nil {
		return 0, err
	}
	lastScanned := s.lastRequestID
	var firstErr error
	released := 0
	for i := range holds {
		hold := &holds[i]
		lastScanned = hold.RequestID
		if hold.HeldQuota <= 0 || hold.HeldQuota > int64(common.MaxQuota) {
			_ = DB.Where("request_id = ?", hold.RequestID).Delete(&LocalBillingHold{}).Error
			continue
		}
		billing := LocalBilling{
			ID: hold.RequestID, UserID: hold.UserID, TokenID: hold.TokenID,
			Subscription: hold.SubscriptionID > 0, SubscriptionID: hold.SubscriptionID,
			Held: int(hold.HeldQuota),
		}
		if _, err := billing.apply(localBillingOp{kind: localExpiredRelease}); err != nil {
			if errors.Is(err, ErrLocalBillingClosed) {
				// Self-heal stale hold index entry already closed elsewhere.
				_ = DB.Where("request_id = ? AND updated_at = ?", hold.RequestID, hold.UpdatedAt).Delete(&LocalBillingHold{}).Error
				continue
			}
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		released++
		common.SysError(common.LogText("released stale local billing hold: event=%s user_id=%d held=%d", hold.RequestID, hold.UserID, hold.HeldQuota))
	}
	s.lastRequestID = lastScanned
	if len(holds) < limit {
		s.lastRequestID = ""
	}
	return released, firstErr
}

func localBillingHoldTTL() int64 {
	ttl := int64(common.GetEnvOrDefault("LOCAL_BILLING_HOLD_TTL_SECONDS", defaultLocalBillingHoldTTL))
	if ttl < 300 || ttl > 7*24*3600 {
		common.SysError(common.LogText("LOCAL_BILLING_HOLD_TTL_SECONDS must be between 300 and 604800, using %d", defaultLocalBillingHoldTTL))
		return defaultLocalBillingHoldTTL
	}
	return ttl
}

// StartLocalBillingRecovery releases stale local holds on the master node.
// Data nodes keep their own SQLite outbox and remote reservations.
func StartLocalBillingRecovery() func() {
	if common.IsDataNode || !common.IsMasterNode {
		return func() {}
	}
	ttl := localBillingHoldTTL()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		sweeper := &LocalBillingSweeper{}
		sweep := func() {
			if DB == nil {
				return
			}
			released, err := sweeper.Sweep(time.Now().Unix(), ttl, localBillingSweepLimit)
			if released > 0 {
				common.SysLog(common.LogText("released %d stale local billing holds", released))
			}
			if err != nil {
				common.SysError(common.LogText("local billing hold recovery failed: %v", err))
			}
		}
		sweep()
		ticker := time.NewTicker(localBillingSweepInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				sweep()
			}
		}
	}()
	return func() {
		cancel()
		<-done
	}
}
