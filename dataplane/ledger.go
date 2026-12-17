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
	client    *Client
	store     *Store
	now       func() time.Time
	recoverMu sync.Mutex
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

// Reserve persists one unconfirmed intent before contacting the control plane.
// Only this caller can promote it to reserved. If its answer is unknown, the
// intent stays pending until startup recovery releases it. A repeated ID never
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
		if reserveRejected(callErr) {
			if err := l.store.finishReserve(req.RequestID, ExecutionReserveRejected, l.now().Unix()); err != nil {
				return nil, errors.Join(callErr, err)
			}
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

// RecoverPendingReservations replays only intents left without a final
// outcome. It never touches reserved executions or any request currently owned
// by a synchronous Reserve. A replay that obtains a hold is immediately moved
// to the release outbox; a final refusal releases the intent without a hold.
func (l *Ledger) RecoverPendingReservations(ctx context.Context) (int, error) {
	if err := l.checkBoundNode(); err != nil {
		return 0, err
	}
	l.recoverMu.Lock()
	defer l.recoverMu.Unlock()
	var pending []DataNodeExecution
	if err := l.store.db.Where("state = ?", ExecutionReservePending).Order("created_at, request_id").
		Find(&pending).Error; err != nil {
		return 0, err
	}
	handled := 0
	var firstErr error
	for i := range pending {
		if ctx.Err() != nil {
			if firstErr == nil {
				firstErr = ctx.Err()
			}
			break
		}
		execution := pending[i]
		if _, busy := l.store.inFlight.Load(execution.RequestID); busy {
			continue
		}
		if _, busy := l.store.inFlight.LoadOrStore(execution.RequestID, struct{}{}); busy {
			continue
		}
		err := l.recoverIntent(ctx, execution)
		if err == nil {
			handled++
		}
		l.store.inFlight.Delete(execution.RequestID)
		if err != nil {
			firstErr = errors.Join(firstErr, err)
		}
	}
	return handled, firstErr
}

func (l *Ledger) recoverIntent(ctx context.Context, execution DataNodeExecution) error {
	var req nodebilling.ReserveRequest
	if err := common.UnmarshalJsonStr(execution.ReserveJSON, &req); err != nil {
		return err
	}
	reservation, err := l.client.Reserve(ctx, req)
	now := l.now().Unix()
	if err != nil {
		if reserveRejected(err) {
			return l.store.finishReserve(req.RequestID, ExecutionReserveRejected, now)
		}
		return err
	}
	if reservation == nil {
		return errors.New("data node reservation recovery returned no reservation")
	}
	if err := l.store.finishReserve(req.RequestID, ExecutionReleasePending, now); err != nil {
		return err
	}
	return nil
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

// Run replays unfinished pre-dispatch intents, then drains the outbox, until
// ctx is cancelled. Recovery never releases confirmed holds automatically.
func (r *Runtime) Run(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		interval = time.Second
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	lastError := ""
	lastRecoveryError := ""
	lastPrune := time.Time{}
	for {
		if r != nil && r.Ledger != nil {
			if _, err := r.Ledger.RecoverPendingReservations(ctx); err != nil && ctx.Err() == nil {
				if text := err.Error(); text != lastRecoveryError {
					common.SysError(common.LogText("data node reservation recovery failed: %v", err))
					lastRecoveryError = text
				}
			} else {
				lastRecoveryError = ""
			}
		}
		var err error
		if r != nil && r.sender != nil {
			_, err = r.sender.FlushOnce(ctx)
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
