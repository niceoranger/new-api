package dataplane

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/pkg/nodebilling"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	gormlogger "gorm.io/gorm/logger"
)

var (
	errLogAttached       = errors.New("consume log attached during settlement delivery")
	ErrExecutionNotFound = errors.New("data node execution not found")
	ErrOutboxConflict    = errors.New("data node outbox event conflicts with existing state")
	ErrLogTooLarge       = errors.New("data node consume log is too large to attach")
	ErrStoreNodeMismatch = errors.New("data node store belongs to a different node")
)

// SettleGraceSeconds delays a settlement so the consume log can travel with
// it. The settlement is durable from the moment it is enqueued; a log that
// arrives later, or never, only means the charge is reported on its own.
const SettleGraceSeconds = 2

const (
	ExecutionReservePending  = "reserve_pending"
	ExecutionReserveRejected = "reserve_rejected"
	ExecutionReserved        = "reserved"
	ExecutionSettlePending   = "settle_pending"
	ExecutionReleasePending  = "release_pending"
	ExecutionSettled         = "settled"
	ExecutionReleased        = "released"

	OutboxPending = "pending"
	OutboxAcked   = "acked"
	OutboxDead    = "dead"

	OutboxKindSettle  = "settle"
	OutboxKindRelease = "release"
)

// DataNodeExecution owns its request ID for the lifetime of the store. Only
// reserve_pending has a replay payload. A reserved execution may already have
// reached upstream, including rows written before intents were introduced.
type DataNodeExecution struct {
	RequestID     string `gorm:"type:varchar(64);primaryKey"`
	ReserveJSON   string `json:"-" gorm:"type:text;not null;default:''"`
	ReservedQuota int64  `gorm:"type:bigint;not null"`
	ActualQuota   *int64 `gorm:"type:bigint"`
	State         string `gorm:"type:varchar(24);not null;index;index:idx_data_node_exec_state_updated,priority:1"`
	CreatedAt     int64  `gorm:"type:bigint;not null"`
	UpdatedAt     int64  `gorm:"type:bigint;not null;index:idx_data_node_exec_state_updated,priority:2"`
}

func (DataNodeExecution) TableName() string { return "data_node_executions" }

// DataNodeOutboxEvent is a durable, retryable settlement or release command.
// It is acknowledged only after the control plane confirms the same
// (node_id, request_id) transition.
type DataNodeOutboxEvent struct {
	Id                 int    `gorm:"primaryKey"`
	RequestID          string `gorm:"type:varchar(64);not null;uniqueIndex:uniq_data_node_outbox_event,priority:1"`
	Kind               string `gorm:"type:varchar(16);not null;uniqueIndex:uniq_data_node_outbox_event,priority:2"`
	State              string `gorm:"type:varchar(16);not null;index;index:idx_data_node_outbox_state_acked,priority:1"`
	DependsOnRequestID string `gorm:"type:varchar(64);not null;default:'';index"`
	ActualQuota        int64  `gorm:"type:bigint;not null;default:0"`
	ChannelID          int    `gorm:"not null;default:0"`
	Reason             string `gorm:"type:varchar(128);not null;default:''"`
	Attempts           int    `gorm:"not null;default:0"`
	NextAttemptAt      int64  `gorm:"type:bigint;not null;default:0;index"`
	LastError          string `gorm:"type:varchar(255);not null;default:''"`
	LogJSON            string `gorm:"type:text;not null;default:''"`
	CreatedAt          int64  `gorm:"type:bigint;not null"`
	UpdatedAt          int64  `gorm:"type:bigint;not null"`
	AckedAt            int64  `gorm:"type:bigint;not null;default:0;index:idx_data_node_outbox_state_acked,priority:2"`
}

func (DataNodeOutboxEvent) TableName() string { return "data_node_outbox_events" }

type storeIdentity struct {
	ID     int    `gorm:"primaryKey;autoIncrement:false"`
	NodeID string `gorm:"type:varchar(64);not null"`
}

func (storeIdentity) TableName() string { return "data_node_store_identity" }

type Store struct {
	db          *gorm.DB
	inFlight    sync.Map // Request IDs owned by a synchronous reserve or a recovery pass.
	boundMu     sync.RWMutex
	boundNodeID string
}

// SQLite creates new journals with the main file's permissions. Restrict that
// file before opening it and also protect any journals left by an older run.
func prepareStoreFile(path string) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	info, err := os.Stat(dir)
	if err != nil {
		return err
	}
	if info.Mode().Perm()&0o022 != 0 {
		return errors.New("data node store directory must not be writable by other users")
	}
	for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
		name := path + suffix
		info, err := os.Lstat(name)
		if errors.Is(err, os.ErrNotExist) {
			if suffix == "" {
				file, err := os.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600)
				if err != nil {
					return err
				}
				if err := file.Close(); err != nil {
					return err
				}
			}
			continue
		}
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("data node store requires a regular file: %s", name)
		}
		if err := os.Chmod(name, 0o600); err != nil {
			return err
		}
	}
	return nil
}

// OpenStore accepts a plain filesystem path, or :memory: for isolated tests.
// A user-supplied SQLite URI could override the durability settings.
func OpenStore(path string) (*Store, error) {
	if strings.TrimSpace(path) == "" || path != strings.TrimSpace(path) ||
		strings.HasPrefix(strings.ToLower(path), "file:") || strings.ContainsAny(path, "?#\x00") {
		return nil, errors.New("data node store requires a plain filesystem path")
	}
	dsn := path
	if path != ":memory:" {
		absolute, err := filepath.Abs(path)
		if err != nil {
			return nil, err
		}
		if err := prepareStoreFile(absolute); err != nil {
			return nil, err
		}
		dsn = absolute + "?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=synchronous(FULL)"
	}
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: gormlogger.Default.LogMode(gormlogger.Silent)})
	if err != nil {
		return nil, err
	}
	sqlDB, err := db.DB()
	if err != nil {
		return nil, err
	}
	sqlDB.SetMaxOpenConns(1)
	sqlDB.SetMaxIdleConns(1)
	sqlDB.SetConnMaxLifetime(0)
	sqlDB.SetConnMaxIdleTime(0)
	if err := db.Transaction(func(tx *gorm.DB) error {
		return tx.AutoMigrate(&DataNodeExecution{}, &DataNodeOutboxEvent{}, &storeIdentity{})
	}); err != nil {
		_ = sqlDB.Close()
		return nil, err
	}
	return &Store{db: db}, nil
}

// BindNode pins a new or legacy store to its first configured node. Never
// overwrite this identity, even when the outbox currently appears empty.
func (s *Store) BindNode(nodeID string) error {
	if err := nodebilling.ValidateNodeID(nodeID); err != nil {
		return err
	}
	s.boundMu.RLock()
	cached := s.boundNodeID
	s.boundMu.RUnlock()
	if cached != "" {
		if cached != nodeID {
			return ErrStoreNodeMismatch
		}
		return nil
	}
	err := s.db.Transaction(func(tx *gorm.DB) error {
		identity := storeIdentity{ID: 1, NodeID: nodeID}
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&identity).Error; err != nil {
			return err
		}
		var existing storeIdentity
		if err := tx.First(&existing, 1).Error; err != nil {
			return err
		}
		if existing.NodeID != nodeID {
			return ErrStoreNodeMismatch
		}
		return nil
	})
	if err == nil {
		s.boundMu.Lock()
		s.boundNodeID = nodeID
		s.boundMu.Unlock()
	}
	return err
}

func closeGormDB(db *gorm.DB) error {
	if db == nil {
		return nil
	}
	sqlDB, err := db.DB()
	if err != nil {
		return err
	}
	return sqlDB.Close()
}

func (s *Store) Close() error {
	if s == nil {
		return nil
	}
	return closeGormDB(s.db)
}

// DB exposes the underlying handle for same-package persistence tests.
func (s *Store) DB() *gorm.DB {
	if s == nil {
		return nil
	}
	return s.db
}

// beginReserve claims an ID exactly once, before any network call. The wire
// request contains the request-bound proof, never the relay's API key.
func (s *Store) beginReserve(req nodebilling.ReserveRequest, now int64) error {
	if err := req.Validate(); err != nil {
		return &InvalidRequestError{Err: err}
	}
	payload, err := common.Marshal(req)
	if err != nil {
		return err
	}
	execution := DataNodeExecution{
		RequestID: req.RequestID, State: ExecutionReservePending, ReserveJSON: string(payload),
		ReservedQuota: req.EstimatedQuota, CreatedAt: now, UpdatedAt: now,
	}
	result := s.db.Clauses(clause.OnConflict{DoNothing: true}).Create(&execution)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return ErrOutboxConflict
	}
	return nil
}

// finishReserve fences both the original caller and recovery on the same
// pending intent. Recovery moves directly to release_pending in the transaction
// that creates the release, without ever making the request dispatchable.
func (s *Store) finishReserve(requestID, state string, now int64) error {
	return s.db.Transaction(func(tx *gorm.DB) error {
		result := tx.Model(&DataNodeExecution{}).
			Where("request_id = ? AND state = ?", requestID, ExecutionReservePending).
			UpdateColumns(map[string]any{"state": state, "reserve_json": "", "updated_at": now})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return ErrOutboxConflict
		}
		if state != ExecutionReleasePending {
			return nil
		}
		return tx.Create(&DataNodeOutboxEvent{
			RequestID: requestID, Kind: OutboxKindRelease, State: OutboxPending,
			Reason: "reserve was never confirmed for dispatch", NextAttemptAt: now, CreatedAt: now, UpdatedAt: now,
		}).Error
	})
}

// UnresolvedReservations lists holds that need operator reconciliation. An
// absent outcome cannot distinguish an interrupted dispatch from a completed
// upstream request. Never infer a refund from the age of these records.
func (s *Store) UnresolvedReservations() ([]DataNodeExecution, error) {
	var executions []DataNodeExecution
	event := s.db.Model(&DataNodeOutboxEvent{}).Select("1").Where("request_id = data_node_executions.request_id")
	err := s.db.Where("state = ? AND NOT EXISTS (?)", ExecutionReserved, event).
		Order("created_at, request_id").Find(&executions).Error
	return executions, err
}

// RecordReserved durably records a successful quota hold before upstream
// dispatch. Repeating the same record is idempotent.
func (s *Store) RecordReserved(requestID string, reservedQuota int64, now int64) error {
	if err := (nodebilling.ReleaseRequest{RequestID: requestID}).Validate(); err != nil {
		return err
	}
	if err := nodebilling.ValidateQuota("reserved_quota", reservedQuota); err != nil {
		return err
	}
	return s.db.Transaction(func(tx *gorm.DB) error {
		var existing DataNodeExecution
		err := tx.Where("request_id = ?", requestID).First(&existing).Error
		if err == nil {
			if existing.ReservedQuota == reservedQuota && existing.State == ExecutionReserved {
				return nil
			}
			return ErrOutboxConflict
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		execution := DataNodeExecution{
			RequestID: requestID, ReservedQuota: reservedQuota, State: ExecutionReserved,
			CreatedAt: now, UpdatedAt: now,
		}
		return tx.Create(&execution).Error
	})
}

func (s *Store) EnqueueSettle(requestID string, actualQuota int64, now int64) error {
	return s.EnqueueOutcome([]string{requestID}, &actualQuota, 0, "", now)
}

func (s *Store) EnqueueRelease(requestID, reason string, now int64) error {
	return s.EnqueueOutcome([]string{requestID}, nil, 0, reason, now)
}

// EnqueueOutcome commits the primary charge and all supplementary releases
// together. A nil charge releases the whole group. Only the charge waits for
// the consume log, and an identical retry never resets an event's delivery.
func (s *Store) EnqueueOutcome(requestIDs []string, actualQuota *int64, channelID int, reason string, now int64) error {
	if len(requestIDs) == 0 || channelID < 0 {
		return errors.New("invalid data node outcome")
	}
	seen := make(map[string]bool, len(requestIDs))
	for i, id := range requestIDs {
		if seen[id] {
			return ErrOutboxConflict
		}
		seen[id] = true
		if i == 0 && actualQuota != nil {
			if err := (nodebilling.SettleRequest{RequestID: id, ActualQuota: *actualQuota, ChannelID: channelID}).Validate(); err != nil {
				return err
			}
			continue
		}
		if err := (nodebilling.ReleaseRequest{RequestID: id, Reason: reason}).Validate(); err != nil {
			return err
		}
	}
	return s.db.Transaction(func(tx *gorm.DB) error {
		for i, id := range requestIDs {
			settle := i == 0 && actualQuota != nil
			var actual *int64
			if settle {
				value := *actualQuota
				actual = &value
			}
			eventReason := reason
			dependsOn := ""
			if settle {
				eventReason = ""
			} else if actualQuota != nil && i > 0 {
				// Never release supplementary holds before the primary settlement
				// is acknowledged, otherwise the user can spend the unlocked
				// balance before the full charge lands.
				dependsOn = requestIDs[0]
			}
			if err := enqueueOutcome(tx, id, settle, actual, channelID, eventReason, dependsOn, i > 0, now); err != nil {
				return err
			}
		}
		return nil
	})
}

func enqueueOutcome(tx *gorm.DB, requestID string, settle bool, actual *int64, channelID int, reason, dependsOn string, allowRecoveredRelease bool, now int64) error {
	var execution DataNodeExecution
	if err := tx.Where("request_id = ?", requestID).Take(&execution).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrExecutionNotFound
		}
		return err
	}
	final := ExecutionReleased
	kind := OutboxKindRelease
	pending := ExecutionReleasePending
	if settle {
		final = ExecutionSettled
		kind = OutboxKindSettle
		pending = ExecutionSettlePending
	}
	eventChannel := 0
	if settle {
		eventChannel = channelID
	}
	var existing DataNodeOutboxEvent
	err := tx.Where("request_id = ?", requestID).Take(&existing).Error
	if err == nil {
		if existing.Kind != kind {
			return ErrOutboxConflict
		}
		if allowRecoveredRelease && kind == OutboxKindRelease &&
			existing.Reason == "reserve was never confirmed for dispatch" &&
			(execution.State == ExecutionReleasePending || execution.State == ExecutionReleased) {
			return nil
		}
		if existing.ActualQuota != actualValue(actual) || existing.ChannelID != eventChannel || existing.Reason != reason {
			return ErrOutboxConflict
		}
		if execution.State != pending && execution.State != final {
			return ErrOutboxConflict
		}
		return nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	if execution.State != ExecutionReserved {
		return ErrOutboxConflict
	}
	if err := tx.Model(&execution).UpdateColumns(map[string]any{
		"state": pending, "actual_quota": actual, "updated_at": now,
	}).Error; err != nil {
		return err
	}
	event := DataNodeOutboxEvent{
		RequestID: requestID, Kind: kind, State: OutboxPending, DependsOnRequestID: dependsOn,
		ChannelID: eventChannel, Reason: reason,
		NextAttemptAt: now, CreatedAt: now, UpdatedAt: now,
	}
	if settle {
		event.ActualQuota = *actual
		event.NextAttemptAt += SettleGraceSeconds
	}
	return tx.Create(&event).Error
}

func actualValue(actual *int64) int64 {
	if actual == nil {
		return 0
	}
	return *actual
}

// AttachLog stores the consume log on a settlement that is still pending and
// makes it due immediately, so the charge and its log reach the control plane
// together.
func (s *Store) AttachLog(requestID string, log *nodebilling.ConsumeLog, now int64) error {
	if log == nil {
		return ErrOutboxConflict
	}
	if err := log.Validate(); err != nil {
		return err
	}
	payload, err := common.Marshal(log)
	if err != nil {
		return err
	}
	if len(payload) > nodebilling.MaxLogBytes {
		return ErrLogTooLarge
	}
	// A settlement has one immutable log. Once delivered, the control plane
	// deduplicates subsequent logs for the same reservation.
	result := s.db.Model(&DataNodeOutboxEvent{}).
		Where("request_id = ? AND kind = ? AND state = ?", requestID, OutboxKindSettle, OutboxPending).
		Where("(channel_id = 0 OR channel_id = ?) AND log_json = ''", log.ChannelId).
		UpdateColumns(map[string]any{"log_json": string(payload), "next_attempt_at": now, "updated_at": now})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		var existing DataNodeOutboxEvent
		err := s.db.Where("request_id = ? AND kind = ? AND state = ?", requestID, OutboxKindSettle, OutboxPending).Take(&existing).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if existing.LogJSON != string(payload) {
			return ErrOutboxConflict
		}
	}
	return nil
}

// PendingEvents returns due events in insertion order. The same pending event
// is retried after a crash or a control-plane failure. Events depending on an
// unacknowledged primary settlement are withheld until that primary is acked.
func (s *Store) PendingEvents(now int64, limit int) ([]DataNodeOutboxEvent, error) {
	return s.pendingEvents(now, limit, false)
}

func (s *Store) pendingEvents(now int64, limit int, ignoreInitialGrace bool) ([]DataNodeOutboxEvent, error) {
	if limit <= 0 {
		limit = 32
	}
	var events []DataNodeOutboxEvent
	query := s.db.Where("state = ?", OutboxPending)
	if ignoreInitialGrace {
		query = query.Where("(next_attempt_at <= ? OR (attempts = 0 AND next_attempt_at <= ?))", now, now+int64(SettleGraceSeconds))
	} else {
		query = query.Where("next_attempt_at <= ?", now)
	}
	err := query.
		Where("depends_on_request_id = '' OR NOT EXISTS (SELECT 1 FROM data_node_outbox_events dep WHERE dep.request_id = data_node_outbox_events.depends_on_request_id AND dep.state <> ?)", OutboxAcked).
		Order("id ASC").Limit(limit).Find(&events).Error
	return events, err
}

// MarkAcked finalizes a pending event and its local execution state.
func (s *Store) MarkAcked(eventID int, now int64) error {
	return s.markAcked(eventID, now, nil)
}

// A log accepted after dispatch must travel on an idempotent replay. Fence
// the ACK in the same transaction as the execution transition.
func (s *Store) markAcked(eventID int, now int64, sentLog *string) error {
	return s.db.Transaction(func(tx *gorm.DB) error {
		var event DataNodeOutboxEvent
		if err := tx.First(&event, eventID).Error; err != nil {
			return err
		}
		if event.State == OutboxAcked {
			return nil
		}
		if event.State != OutboxPending {
			return ErrOutboxConflict
		}
		if sentLog != nil && event.LogJSON != *sentLog {
			return errLogAttached
		}
		update := tx.Model(&event).Where("state = ?", OutboxPending)
		if sentLog != nil && *sentLog == "" {
			update = update.Where("log_json = ''")
		}
		result := update.UpdateColumns(map[string]any{
			"state": OutboxAcked, "attempts": gorm.Expr("attempts + 1"),
			"acked_at": now, "updated_at": now, "last_error": "",
		})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return ErrOutboxConflict
		}
		state := ExecutionSettled
		if event.Kind == OutboxKindRelease {
			state = ExecutionReleased
		}
		return tx.Model(&DataNodeExecution{}).Where("request_id = ?", event.RequestID).
			Updates(map[string]any{"state": state, "updated_at": now}).Error
	})
}

// MarkRetry keeps an event pending and schedules the next attempt. It fails
// when the event is no longer pending, so the caller does not count a
// transition that did not happen.
func (s *Store) MarkRetry(eventID int, reason string, nextAttemptAt, now int64) error {
	if len(reason) > 255 {
		reason = reason[:255]
	}
	result := s.db.Model(&DataNodeOutboxEvent{}).
		Where("id = ? AND state = ?", eventID, OutboxPending).
		Updates(map[string]any{
			"attempts":        gorm.Expr("attempts + 1"),
			"next_attempt_at": nextAttemptAt,
			"last_error":      reason,
			"updated_at":      now,
		})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return ErrOutboxConflict
	}
	return nil
}

// MarkDead stops automatic retries for an event requiring operator action. It
// fails when the event is no longer pending.
func (s *Store) MarkDead(eventID int, reason string, now int64) error {
	if len(reason) > 255 {
		reason = reason[:255]
	}
	result := s.db.Model(&DataNodeOutboxEvent{}).
		Where("id = ? AND state = ?", eventID, OutboxPending).
		Updates(map[string]any{
			"state":      OutboxDead,
			"attempts":   gorm.Expr("attempts + 1"),
			"last_error": reason,
			"updated_at": now,
		})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return ErrOutboxConflict
	}
	return nil
}

// RequeueDeadEvents returns dead-lettered events to the pending queue once
// their cause has been handled. MarkDead leaves the execution record pending,
// so an acknowledged retry still completes the original settlement or release.
func (s *Store) RequeueDeadEvents(now int64) (int64, error) {
	result := s.db.Model(&DataNodeOutboxEvent{}).
		Where("state = ?", OutboxDead).
		Updates(map[string]any{
			"state":           OutboxPending,
			"attempts":        0,
			"next_attempt_at": now,
			"updated_at":      now,
		})
	return result.RowsAffected, result.Error
}

// Events returns all outbox events ordered by insertion for reconciliation and tests.
func (s *Store) Events() ([]DataNodeOutboxEvent, error) {
	var events []DataNodeOutboxEvent
	err := s.db.Order("id ASC").Find(&events).Error
	return events, err
}

// Execution returns the local execution record for requestID.
func (s *Store) Execution(requestID string) (*DataNodeExecution, error) {
	var execution DataNodeExecution
	if err := s.db.Where("request_id = ?", requestID).First(&execution).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrExecutionNotFound
		}
		return nil, err
	}
	return &execution, nil
}

// OutboxStats summarizes outbox and execution counts using SQL aggregation so
// status checks stay constant-memory regardless of history size.
type OutboxStats struct {
	Pending    int64
	Acked      int64
	Dead       int64
	Unresolved int64
}

func (s *Store) Stats() (OutboxStats, error) {
	var stats OutboxStats
	var rows []struct {
		State string
		Count int64
	}
	if err := s.db.Model(&DataNodeOutboxEvent{}).Select("state, COUNT(*) AS count").Group("state").Scan(&rows).Error; err != nil {
		return stats, err
	}
	for _, row := range rows {
		switch row.State {
		case OutboxPending:
			stats.Pending = row.Count
		case OutboxAcked:
			stats.Acked = row.Count
		case OutboxDead:
			stats.Dead = row.Count
		}
	}
	event := s.db.Model(&DataNodeOutboxEvent{}).Select("1").Where("request_id = data_node_executions.request_id")
	if err := s.db.Model(&DataNodeExecution{}).Where("state = ? AND NOT EXISTS (?)", ExecutionReserved, event).Count(&stats.Unresolved).Error; err != nil {
		return stats, err
	}
	return stats, nil
}

// DeadEvents returns dead-lettered outbox events without their log payload.
func (s *Store) DeadEvents(limit int) ([]DataNodeOutboxEvent, error) {
	if limit <= 0 {
		limit = 100
	}
	var events []DataNodeOutboxEvent
	err := s.db.Omit("log_json").Where("state = ?", OutboxDead).Order("id ASC").Limit(limit).Find(&events).Error
	return events, err
}

// NodeID returns the node identifier bound to this store, if initialized.
func (s *Store) NodeID() (string, error) {
	var identity storeIdentity
	if err := s.db.First(&identity, 1).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return "", nil
		}
		return "", err
	}
	return identity.NodeID, nil
}

// PruneTerminal removes acknowledged outbox events and terminal execution rows
// strictly older than or equal to olderThanUnix. In-flight, pending, dead, and
// unresolved rows are never removed.
func (s *Store) PruneTerminal(olderThanUnix int64) (eventsDeleted int64, executionsDeleted int64, err error) {
	err = s.db.Transaction(func(tx *gorm.DB) error {
		res := tx.Where("state = ? AND acked_at > 0 AND acked_at <= ?", OutboxAcked, olderThanUnix).Delete(&DataNodeOutboxEvent{})
		if res.Error != nil {
			return res.Error
		}
		eventsDeleted = res.RowsAffected
		res = tx.Where("state IN ? AND updated_at <= ?",
			[]string{ExecutionReserveRejected, ExecutionSettled, ExecutionReleased}, olderThanUnix).Delete(&DataNodeExecution{})
		if res.Error != nil {
			return res.Error
		}
		executionsDeleted = res.RowsAffected
		return nil
	})
	return eventsDeleted, executionsDeleted, err
}

// ExportJSONL writes sanitized execution and outbox records (excluding
// ReserveJSON and LogJSON) for offline reconciliation with the control plane.
func (s *Store) ExportJSONL(w io.Writer) error {
	return s.db.Transaction(func(tx *gorm.DB) error {
		var identity storeIdentity
		nodeID := ""
		if err := tx.First(&identity, 1).Error; err == nil {
			nodeID = identity.NodeID
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		const pageSize = 500
		lastReq := ""
		for {
			var executions []DataNodeExecution
			if err := tx.Omit("reserve_json").Where("request_id > ?", lastReq).Order("request_id ASC").Limit(pageSize).Find(&executions).Error; err != nil {
				return err
			}
			if len(executions) == 0 {
				break
			}
			for _, ex := range executions {
				lastReq = ex.RequestID
				line, err := common.Marshal(nodebilling.ReconcileRecord{
					RecordType: "execution", NodeID: nodeID, RequestID: ex.RequestID,
					State: ex.State, ReservedQuota: ex.ReservedQuota, ActualQuota: ex.ActualQuota,
					CreatedAt: ex.CreatedAt, UpdatedAt: ex.UpdatedAt,
				})
				if err != nil {
					return err
				}
				if _, err := w.Write(append(line, '\n')); err != nil {
					return err
				}
			}
			if len(executions) < pageSize {
				break
			}
		}
		lastID := 0
		for {
			var events []DataNodeOutboxEvent
			if err := tx.Omit("log_json").Where("id > ?", lastID).Order("id ASC").Limit(pageSize).Find(&events).Error; err != nil {
				return err
			}
			if len(events) == 0 {
				break
			}
			for _, ev := range events {
				lastID = ev.Id
				var actual *int64
				if ev.Kind == OutboxKindSettle {
					v := ev.ActualQuota
					actual = &v
				}
				line, err := common.Marshal(nodebilling.ReconcileRecord{
					RecordType: "outbox", NodeID: nodeID, RequestID: ev.RequestID,
					State: ev.State, Kind: ev.Kind, ActualQuota: actual,
					ChannelID: ev.ChannelID, Attempts: ev.Attempts, LastError: ev.LastError,
					Reason: ev.Reason, CreatedAt: ev.CreatedAt, UpdatedAt: ev.UpdatedAt,
				})
				if err != nil {
					return err
				}
				if _, err := w.Write(append(line, '\n')); err != nil {
					return err
				}
			}
			if len(events) < pageSize {
				break
			}
		}
		return nil
	})
}
