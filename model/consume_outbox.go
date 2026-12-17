package model

import (
	"context"
	"encoding/hex"
	"errors"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/go-sql-driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// EventID stores the SHA-256 digest so case-sensitive settlement IDs work
// even with a case-insensitive MySQL collation. Request IDs may be shared
// by multiple billing events and are never used for deduplication.
type ConsumeLogOutbox struct {
	EventID     string `gorm:"primaryKey;size:64"`
	Payload     string `gorm:"not null"`
	Pending     bool   `gorm:"not null"`
	NextAttempt int64  `gorm:"not null;index"`
	Attempts    int    `gorm:"not null"`
}

// ConsumeLogReceipt is committed alongside the log, including when the
// primary and log databases are the same. Keep receipts across re-enqueues.
type ConsumeLogReceipt struct {
	EventID string `gorm:"primaryKey;size:64"`
}

type consumeLogWorker struct {
	wake chan struct{}
	done chan struct{}
}

var consumeWorker atomic.Pointer[consumeLogWorker]

func ConsumeLogOutboxEnabled() bool { return consumeWorker.Load() != nil }

// StartConsumeLogOutbox runs after database migration. Cancellation leaves
// outstanding work durable for the next process. Stop before closing either DB.
func StartConsumeLogOutbox() func() {
	w := &consumeLogWorker{wake: make(chan struct{}, 1), done: make(chan struct{})}
	if common.IsDataNode || common.UsingLogDatabase(common.DatabaseTypeClickHouse) || !consumeWorker.CompareAndSwap(nil, w) {
		return func() {}
	}
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		defer close(w.done)
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for ctx.Err() == nil {
			more, err := deliverConsumeLogs(ctx)
			if err != nil && ctx.Err() == nil {
				common.SysError(common.LogText("consume log outbox failed: %v", sanitizeDBError(err)))
			} else if more {
				continue
			}
			select {
			case <-ctx.Done():
			case <-w.wake:
			case <-ticker.C:
			}
		}
	}()
	return func() {
		cancel()
		<-w.done
		consumeWorker.CompareAndSwap(w, nil)
	}
}

func consumeEventKey(eventID string) string {
	return hex.EncodeToString(common.Sha256Raw([]byte(eventID)))
}

func recordLocalBillingLog(eventID string, log *Log) error {
	w := consumeWorker.Load()
	if w == nil {
		return createLog(log)
	}
	if eventID == "" {
		eventID = common.GetUUID()
	}
	if err := DB.Transaction(func(tx *gorm.DB) error {
		return EnqueueConsumeLogTx(tx, eventID, log)
	}); err != nil {
		// A commit error can be ambiguous. Use the same receipt even on
		// synchronous fallback so a later replay cannot duplicate the log.
		common.SysError(common.LogText("consume log enqueue failed, trying direct delivery: %v", sanitizeDBError(err)))
		return insertConsumeLogOnce(LOG_DB, consumeEventKey(eventID), log)
	}
	select {
	case w.wake <- struct{}{}:
	default:
	}
	return nil
}

// EnqueuePendingConsumeLogTx saves a settlement fallback in the caller's
// primary DB transaction. Replays never postpone the original deadline.
func EnqueuePendingConsumeLogTx(tx *gorm.DB, eventID string, log *Log) error {
	return enqueueConsumeLog(tx, eventID, log, true)
}

// EnqueueConsumeLogTx promotes a pending fallback or queues a new event.
// A committed final payload is immutable. The worker polls after commit.
func EnqueueConsumeLogTx(tx *gorm.DB, eventID string, log *Log) error {
	return enqueueConsumeLog(tx, eventID, log, false)
}

func enqueueConsumeLog(tx *gorm.DB, eventID string, log *Log, pending bool) error {
	if eventID == "" || log == nil || log.Id != 0 || common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		return errors.New("invalid consume log outbox event or unsupported log database")
	}
	ensureLogRequestId(log)
	payload, err := common.Marshal(log)
	if err != nil {
		return err
	}
	row := ConsumeLogOutbox{
		EventID:     consumeEventKey(eventID),
		Payload:     string(payload),
		Pending:     pending,
		NextAttempt: time.Now().UnixMilli(),
	}
	if pending {
		row.NextAttempt += (30 * time.Second).Milliseconds()
	}
	if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&row).Error; err != nil || pending {
		return err
	}
	return tx.Model(&ConsumeLogOutbox{}).Where("event_id = ? AND pending = ?", row.EventID, true).Updates(map[string]any{
		"pending": false, "payload": row.Payload, "next_attempt": row.NextAttempt, "attempts": 0,
	}).Error
}

func deliverConsumeLogs(ctx context.Context) (bool, error) {
	const batchSize = 32
	db := DB.WithContext(ctx)
	var rows []ConsumeLogOutbox
	err := db.Where("next_attempt <= ?", time.Now().UnixMilli()).Order("next_attempt").Limit(batchSize).Find(&rows).Error
	if err != nil {
		return false, err
	}
	var firstErr error
	for _, row := range rows {
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		// Reserve the next retry before crossing databases. A crash needs no
		// lease cleanup. Checking pending rejects stale fallback snapshots.
		retryAt := time.Now().Add(time.Second << min(row.Attempts, 8)).UnixMilli()
		claim := db.Model(&ConsumeLogOutbox{}).Where(
			"event_id = ? AND next_attempt = ? AND pending = ? AND attempts = ?",
			row.EventID, row.NextAttempt, row.Pending, row.Attempts,
		).Updates(map[string]any{
			"next_attempt": retryAt, "attempts": row.Attempts + 1,
		})
		if claim.Error != nil {
			return false, claim.Error
		}
		if claim.RowsAffected == 0 {
			continue
		}
		var log *Log
		err := common.Unmarshal([]byte(row.Payload), &log)
		if err == nil && (log == nil || log.Id != 0 || log.RequestId == "") {
			err = errors.New("invalid consume log outbox payload")
		}
		if err == nil {
			err = insertConsumeLogOnce(LOG_DB.WithContext(ctx), row.EventID, log)
		}
		if err == nil {
			err = db.Where("event_id = ?", row.EventID).Delete(&ConsumeLogOutbox{}).Error
		}
		if err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return len(rows) == batchSize, firstErr
}

func insertConsumeLogOnce(db *gorm.DB, eventID string, log *Log) error {
	return db.Transaction(func(tx *gorm.DB) error {
		receipt := ConsumeLogReceipt{EventID: eventID}
		if common.UsingLogDatabase(common.DatabaseTypeMySQL) {
			// A no-op upsert can report one affected row with clientFoundRows.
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
		return tx.Create(log).Error
	})
}
