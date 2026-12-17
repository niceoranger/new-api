package dataplane

import (
	"context"
	"errors"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/pkg/nodebilling"
)

// Ledger is the data node's quota ledger for the relay billing session. A
// hold is recorded locally before the request may reach upstream; its outcome
// is written to the durable outbox and delivered by the Sender.
type Ledger struct {
	client       *Client
	store        *Store
	now          func() time.Time
	recoverMu    sync.Mutex
	recoverAfter string
	recoverDueBy int64
}

func NewLedger(client *Client, store *Store) *Ledger {
	return &Ledger{client: client, store: store, now: time.Now}
}

func (l *Ledger) checkBoundNode() error {
	if l == nil || l.client == nil || l.store == nil {
		return errors.New("data node ledger requires client and store")
	}
	return l.store.BindNode(l.client.nodeID)
}

// invalidReserveCode identifies refusals that prove no hold was created. A
// conflict may describe a different existing hold and must stay ambiguous.
func invalidReserveCode(code string) bool {
	switch code {
	case nodebilling.CodeReservationConflict, nodebilling.CodeReservationStateInvalid, nodebilling.CodeReservationNotFound:
		return false
	}
	return nodebilling.IsBusinessErrorCode(code)
}

func reserveRejected(err error) bool {
	var controlErr *nodebilling.APIError
	if !errors.As(err, &controlErr) {
		return false
	}
	// Admission refusals are final even when snapshot_stale carries 409 or
	// rate_limited carries 429. Retrying them would create new intents forever.
	if controlErr.Code == nodebilling.CodeRateLimited || controlErr.Code == nodebilling.CodeSnapshotStale {
		return true
	}
	if controlErr.Status < 400 || controlErr.Status >= 500 ||
		controlErr.Status == http.StatusRequestTimeout || controlErr.Status == http.StatusTooManyRequests {
		return false
	}
	return invalidReserveCode(controlErr.Code)
}

// A closed hold may already have been charged or released. Park it alongside
// other unresolved holds, without granting dispatch or emitting a refund.
func (l *Ledger) finishReserveError(id string, callErr error) (bool, error) {
	var apiErr *nodebilling.APIError
	if errors.As(callErr, &apiErr) && apiErr.Status == http.StatusConflict && apiErr.Code == nodebilling.CodeReservationStateInvalid {
		err := l.store.finishReserve(id, ExecutionReserved, l.now().Unix())
		if err == nil {
			common.SysError(common.LogText("data node reservation already closed; manual reconciliation required: request_id=%s", id))
		}
		return true, err
	}
	if reserveRejected(callErr) {
		return true, l.store.finishReserve(id, ExecutionReserveRejected, l.now().Unix())
	}
	return false, nil
}

// Reserve persists one unconfirmed intent before contacting the control plane.
// Only a successful synchronous call grants dispatch. Unknown results stay
// pending for background recovery. A repeated ID never
// grants another dispatch or releases the existing hold.
func (l *Ledger) Reserve(ctx context.Context, req nodebilling.ReserveRequest) (*nodebilling.Reservation, error) {
	if err := l.checkBoundNode(); err != nil {
		return nil, err
	}
	if err := req.Validate(); err != nil {
		return nil, &InvalidRequestError{Err: err}
	}
	// Claim ownership before writing the pending row so recovery cannot see a
	// new in-flight intent in the gap between insert and network dispatch.
	if _, busy := l.store.inFlight.LoadOrStore(req.RequestID, struct{}{}); busy {
		return nil, ErrOutboxConflict
	}
	defer l.store.inFlight.Delete(req.RequestID)
	if err := l.store.beginReserve(req, l.now().Unix()); err != nil {
		return nil, err
	}

	reservation, callErr := l.client.Reserve(ctx, req)
	if callErr != nil {
		if _, err := l.finishReserveError(req.RequestID, callErr); err != nil {
			return nil, errors.Join(callErr, err)
		}
		return nil, callErr
	}
	if err := l.store.finishReserve(req.RequestID, ExecutionReserved, l.now().Unix()); err != nil {
		if errors.Is(err, ErrOutboxConflict) {
			return nil, errors.New("data node reservation was released during recovery")
		}
		common.SysError(common.LogText("data node hold could not be recorded locally: request_id=%s error=%v", req.RequestID, err))
		return nil, err
	}
	return reservation, nil
}

const (
	recoveryBatch   = 32
	recoveryTimeout = 15 * time.Second
	recoveryBackoff = 30 * time.Second
)

// RecoverPendingReservations visits one page per pass. Freeze the end of a
// sweep so continuously arriving intents cannot starve earlier IDs on wrap.
func (l *Ledger) RecoverPendingReservations(ctx context.Context) (int, error) {
	if err := l.checkBoundNode(); err != nil {
		return 0, err
	}
	if !l.recoverMu.TryLock() {
		return 0, nil
	}
	defer l.recoverMu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, recoveryTimeout)
	defer cancel()
	if l.recoverAfter == "" {
		l.recoverDueBy = l.now().Unix()
	}
	db := l.store.db.WithContext(ctx)
	var ids []string
	if err := db.Model(&DataNodeExecution{}).
		Where("state = ? AND updated_at <= ? AND request_id > ?", ExecutionReservePending, l.recoverDueBy, l.recoverAfter).
		Order("request_id").Limit(recoveryBatch+1).Pluck("request_id", &ids).Error; err != nil {
		return 0, err
	}
	handled := 0
	var firstErr error
	for _, id := range ids[:min(len(ids), recoveryBatch)] {
		if ctx.Err() != nil {
			return handled, errors.Join(firstErr, ctx.Err())
		}
		l.recoverAfter = id
		if _, busy := l.store.inFlight.LoadOrStore(id, struct{}{}); busy {
			continue
		}
		// The original caller may have confirmed the hold since the page was read.
		var pending DataNodeExecution
		row := db.Where("request_id = ? AND state = ? AND updated_at <= ?", id, ExecutionReservePending, l.recoverDueBy).Limit(1).Find(&pending)
		err := row.Error
		if err == nil && row.RowsAffected == 1 {
			err = l.recoverIntent(ctx, pending)
			if err == nil {
				handled++
			} else if ctx.Err() != context.Canceled {
				// While pending, updated_at doubles as the durable next replay time.
				retryErr := l.store.db.Model(&DataNodeExecution{}).Where("request_id = ? AND state = ?", id, ExecutionReservePending).
					UpdateColumn("updated_at", l.now().Add(recoveryBackoff).Unix()).Error
				err = errors.Join(err, retryErr)
			}
		}
		l.store.inFlight.Delete(id)
		if err != nil && firstErr == nil {
			firstErr = err
		}
	}
	if len(ids) <= recoveryBatch {
		l.recoverAfter = ""
	}
	return handled, firstErr
}

func (l *Ledger) recoverIntent(ctx context.Context, execution DataNodeExecution) error {
	var req nodebilling.ReserveRequest
	if err := common.UnmarshalJsonStr(execution.ReserveJSON, &req); err != nil {
		return err
	}
	if req.RequestID != execution.RequestID {
		return errors.New("data node pending reservation request ID mismatch")
	}
	reservation, err := l.client.Reserve(ctx, req)
	if err != nil {
		if final, finishErr := l.finishReserveError(req.RequestID, err); final {
			return finishErr
		}
		return err
	}
	if reservation == nil {
		return errors.New("data node reservation recovery returned no reservation")
	}
	return l.store.finishReserve(req.RequestID, ExecutionReleasePending, l.now().Unix())
}

// UnresolvedReservations returns dispatchable records whose outcome cannot be
// inferred locally. Recovery must never release them automatically.
func (l *Ledger) UnresolvedReservations() ([]DataNodeExecution, error) {
	if err := l.checkBoundNode(); err != nil {
		return nil, err
	}
	return l.store.UnresolvedReservations()
}

func (l *Ledger) EnqueueOutcome(requestIDs []string, actualQuota *int64, channelID int, reason string) error {
	if len(requestIDs) == 0 {
		return errors.New("data node outcome requires request IDs")
	}
	if err := l.checkBoundNode(); err != nil {
		return err
	}
	return l.store.EnqueueOutcome(requestIDs, actualQuota, channelID, reason, l.now().Unix())
}

func (l *Ledger) EnqueueSettle(requestID string, actualQuota int64) error {
	return l.EnqueueOutcome([]string{requestID}, &actualQuota, 0, "")
}

func (l *Ledger) EnqueueRelease(requestID, reason string) error {
	return l.EnqueueOutcome([]string{requestID}, nil, 0, reason)
}

func (l *Ledger) AttachLog(requestID string, log *nodebilling.ConsumeLog) error {
	return l.store.AttachLog(requestID, log, l.now().Unix())
}

// RunFlushLoop drains the outbox until ctx is cancelled. It is the only
// dispatcher of its store: one sender keeps event order and state transitions
// simple. A failure is logged when it first appears and then stays quiet.
func RunFlushLoop(ctx context.Context, sender *Sender, interval time.Duration) {
	if interval <= 0 {
		interval = time.Second
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	lastError := ""
	for {
		_, err := sender.FlushOnce(ctx)
		if err != nil && ctx.Err() == nil && !errors.Is(err, context.Canceled) {
			if text := err.Error(); text != lastError {
				common.SysError(common.LogText("data node outbox flush failed: %v", err))
				lastError = text
			}
		} else {
			lastError = ""
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// Runtime wires the data node's control client, local store, and outbox
// sender from the environment.
type Runtime struct {
	Store         *Store
	Ledger        *Ledger
	sender        *Sender
	retentionDays int
}

// StartFromEnv enables control-plane billing when DATA_NODE_CONTROL_URL is
// configured. DATA_NODE_ID and DATA_NODE_SECRET (at least 32 bytes) sign every
// request; DATA_NODE_STORE_PATH is the local SQLite file for holds and the
// outbox. Nothing is enabled otherwise, and standalone billing is unchanged.
func StartFromEnv() (*Runtime, error) {
	controlURL := strings.TrimSpace(os.Getenv("DATA_NODE_CONTROL_URL"))
	if controlURL == "" {
		return nil, nil
	}
	storePath := strings.TrimSpace(os.Getenv("DATA_NODE_STORE_PATH"))
	if storePath == "" || storePath == ":memory:" {
		return nil, errors.New("DATA_NODE_STORE_PATH must name a durable local SQLite file")
	}
	retentionDays := 30
	if raw := strings.TrimSpace(os.Getenv("DATA_NODE_RETENTION_DAYS")); raw != "" {
		days, err := strconv.Atoi(raw)
		if err != nil || days < 0 || days > 3650 {
			return nil, errors.New("DATA_NODE_RETENTION_DAYS must be between 0 and 3650")
		}
		retentionDays = days
	}
	client, err := NewClient(controlURL, os.Getenv("DATA_NODE_ID"), []byte(os.Getenv("DATA_NODE_SECRET")), nil)
	if err != nil {
		return nil, err
	}
	store, err := OpenStore(storePath)
	if err != nil {
		return nil, err
	}
	if err := store.BindNode(client.nodeID); err != nil {
		_ = store.Close()
		return nil, err
	}
	runtime := &Runtime{Store: store, Ledger: NewLedger(client, store), retentionDays: retentionDays}
	runtime.sender = &Sender{Client: client, Store: store}
	unresolved, err := store.UnresolvedReservations()
	if err != nil {
		_ = store.Close()
		return nil, err
	}
	if len(unresolved) > 0 {
		common.SysError(common.LogText("data node has %d confirmed reservation(s) without an outcome; manual reconciliation is required", len(unresolved)))
	}
	common.SysLog(common.LogText("data node billing enabled: store=%s control=%s", storePath, client.baseURL.String()))
	return runtime, nil
}

// FlushOnce runs a single bounded outbox drain pass.
func (r *Runtime) FlushOnce(ctx context.Context) (FlushResult, error) {
	if r == nil || r.sender == nil {
		return FlushResult{}, nil
	}
	return r.sender.FlushOnce(ctx)
}

// Drain flushes pending outbox events until empty, stalled, or ctx expires.
func (r *Runtime) Drain(ctx context.Context) (FlushResult, error) {
	if r == nil || r.sender == nil {
		return FlushResult{}, nil
	}
	return r.sender.Drain(ctx)
}

// Run keeps recovery independent of settlement and waits for both on shutdown.
func (r *Runtime) Run(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		interval = time.Second
	}
	var recovery sync.WaitGroup
	if r != nil && r.Ledger != nil {
		recovery.Go(func() {
			ticker := time.NewTicker(interval)
			defer ticker.Stop()
			lastError := ""
			for ctx.Err() == nil {
				if _, err := r.Ledger.RecoverPendingReservations(ctx); err != nil && ctx.Err() == nil {
					if text := err.Error(); text != lastError {
						common.SysError(common.LogText("data node reservation recovery failed: %v", err))
						lastError = text
					}
				} else {
					lastError = ""
				}
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
				}
			}
		})
		defer recovery.Wait()
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	lastError := ""
	lastPrune := time.Time{}
	for {
		var (
			res FlushResult
			err error
		)
		batch := defaultSenderBatch
		if r != nil && r.sender != nil {
			if r.sender.Batch > 0 {
				batch = r.sender.Batch
			}
			res, err = r.sender.FlushOnce(ctx)
		}
		if err != nil && ctx.Err() == nil && !errors.Is(err, context.Canceled) {
			if text := err.Error(); text != lastError {
				common.SysError(common.LogText("data node outbox flush failed: %v", err))
				lastError = text
			}
		} else {
			lastError = ""
		}
		if r != nil && r.Store != nil && r.retentionDays > 0 && time.Since(lastPrune) >= time.Hour {
			cutoff := time.Now().AddDate(0, 0, -r.retentionDays).Unix()
			if _, _, pruneErr := r.Store.PruneTerminal(cutoff); pruneErr != nil && ctx.Err() == nil {
				common.SysError(common.LogText("data node store prune failed: %v", pruneErr))
			}
			lastPrune = time.Now()
		}
		// Keep draining immediately when a full batch completed or a settle ack
		// may have unblocked dependent supplementary releases.
		if ctx.Err() == nil && err == nil && (res.Processed >= batch || res.Acked > 0) {
			continue
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// Close releases the local store. Pending events stay on disk for the next start.
func (r *Runtime) Close() error {
	if r == nil || r.Store == nil {
		return nil
	}
	return r.Store.Close()
}
