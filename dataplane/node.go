package dataplane

import (
	"context"
	"errors"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/pkg/nodebilling"
)

const (
	errorLogQueueSize      = 128
	minRefreshSyncInterval = time.Second
)

// NodeRuntime adds signed snapshot synchronization to the billing runtime.
type NodeRuntime struct {
	Runtime       *Runtime
	cache         *SnapshotCache
	apply         func(*nodebilling.Snapshot) error
	now           func() time.Time
	interval      time.Duration
	refresh       chan struct{}
	errorLogs     chan nodebilling.ErrorLogRequest
	syncMu        sync.Mutex
	syncedInitial atomic.Bool
	wg            sync.WaitGroup
}

// StartNodeFromEnv builds the data-node runtime and opens its local snapshot
// cache. DATA_NODE_SNAPSHOT_PATH must name a durable local SQLite file.
func StartNodeFromEnv(apply func(*nodebilling.Snapshot) error) (*NodeRuntime, error) {
	runtime, err := StartFromEnv()
	if err != nil || runtime == nil {
		return nil, err
	}
	path := strings.TrimSpace(os.Getenv("DATA_NODE_SNAPSHOT_PATH"))
	if path == "" {
		_ = runtime.Close()
		return nil, errors.New("DATA_NODE_SNAPSHOT_PATH is required")
	}
	cache, err := OpenSnapshotCache(path)
	if err != nil {
		_ = runtime.Close()
		return nil, err
	}
	interval := nodebilling.SnapshotInterval
	if raw := strings.TrimSpace(os.Getenv("DATA_NODE_SNAPSHOT_INTERVAL_SECONDS")); raw != "" {
		seconds, err := strconv.Atoi(raw)
		if err != nil || seconds < 5 || seconds > 3600 {
			_ = cache.Close()
			_ = runtime.Close()
			return nil, errors.New("DATA_NODE_SNAPSHOT_INTERVAL_SECONDS must be between 5 and 3600")
		}
		interval = time.Duration(seconds) * time.Second
	}
	// Scale snapshot validity with longer intervals so nodes do not expire
	// between scheduled ticks.
	cache.SetLifetime(max(nodebilling.SnapshotLifetime, interval*3))
	return &NodeRuntime{
		Runtime:   runtime,
		cache:     cache,
		apply:     apply,
		now:       time.Now,
		interval:  interval,
		refresh:   make(chan struct{}, 1),
		errorLogs: make(chan nodebilling.ErrorLogRequest, errorLogQueueSize),
	}, nil
}

// Sync refreshes the snapshot at most once. A full snapshot is applied to the
// local replica before the cache records its fingerprint; a not-modified reply
// only extends the existing cache entry's validity.
func (n *NodeRuntime) Sync(ctx context.Context) (bool, error) {
	return n.sync(ctx, false)
}

// InitialSync always pulls and applies a full snapshot at process start, so a
// persisted snapshot cache can never mask a missing or replaced local replica.
func (n *NodeRuntime) InitialSync(ctx context.Context) (bool, error) {
	updated, err := n.sync(ctx, true)
	if err == nil {
		n.syncedInitial.Store(true)
	}
	return updated, err
}

func (n *NodeRuntime) sync(ctx context.Context, forceFull bool) (bool, error) {
	if n == nil || n.Runtime == nil || n.cache == nil {
		return false, errors.New("data node runtime is not initialized")
	}
	// Serialize fingerprint selection through publication so an older reply
	// cannot confirm a replica left inconsistent by another sync.
	n.syncMu.Lock()
	defer n.syncMu.Unlock()
	fingerprint := ""
	if !forceFull {
		if fp, ok := n.cache.Fingerprint(n.now()); ok {
			fingerprint = fp
		}
	}
	nonce := nodebilling.NewRequestID()
	snapshot, fingerprint, err := n.Runtime.sender.Client.Snapshot(ctx, nodebilling.SnapshotRequest{Nonce: nonce, Fingerprint: fingerprint})
	if err != nil {
		return false, err
	}
	now := n.now()
	if snapshot == nil {
		if err := n.cache.Confirm(fingerprint, now); err != nil {
			return false, err
		}
		return false, nil
	}
	if n.apply != nil {
		if err := n.apply(snapshot); err != nil {
			n.cache.invalidate()
			return false, err
		}
	}
	if err := n.cache.Apply(snapshot, fingerprint, now); err != nil {
		n.cache.invalidate()
		return false, err
	}
	return true, nil
}

// RequestSnapshotRefresh wakes the refresh loop without waiting for its timer.
func (n *NodeRuntime) RequestSnapshotRefresh() {
	if n == nil || n.refresh == nil {
		return
	}
	select {
	case n.refresh <- struct{}{}:
	default:
	}
}

// BillingSummary queries the control plane for the caller's balance summary.
func (n *NodeRuntime) BillingSummary(ctx context.Context, req nodebilling.BillingSummaryRequest) (*nodebilling.BillingSummary, error) {
	if n == nil || n.Runtime == nil || n.Runtime.sender == nil || n.Runtime.sender.Client == nil {
		return nil, errors.New("data node runtime is not initialized")
	}
	return n.Runtime.sender.Client.BillingSummary(ctx, req)
}

// EnqueueErrorLog queues a failed relay log for best-effort delivery. It drops
// logs when full so upstream failure storms cannot block requests or billing.
func (n *NodeRuntime) EnqueueErrorLog(req nodebilling.ErrorLogRequest) {
	if n == nil || n.errorLogs == nil {
		return
	}
	select {
	case n.errorLogs <- req:
	default:
	}
}

// FlushOnce executes a single bounded outbox drain pass (used on shutdown).
func (n *NodeRuntime) FlushOnce(ctx context.Context) (FlushResult, error) {
	if n == nil || n.Runtime == nil {
		return FlushResult{}, nil
	}
	return n.Runtime.FlushOnce(ctx)
}

// Drain repeatedly flushes pending outbox events (including initial-grace
// settlements) until no more progress is made or ctx expires.
func (n *NodeRuntime) Drain(ctx context.Context) (FlushResult, error) {
	if n == nil || n.Runtime == nil {
		return FlushResult{}, nil
	}
	return n.Runtime.Drain(ctx)
}

// Start launches the background loops and tracks them so Wait can guarantee
// clean shutdown before Close releases SQLite handles.
func (n *NodeRuntime) Start(ctx context.Context) {
	if n == nil {
		return
	}
	n.wg.Go(func() { n.Run(ctx) })
}

// Wait blocks until all background loops started via Start have returned.
func (n *NodeRuntime) Wait() {
	if n == nil {
		return
	}
	n.wg.Wait()
}

// Run refreshes snapshots, forwards error logs, and drains billing events until
// ctx is cancelled.
func (n *NodeRuntime) Run(ctx context.Context) {
	if n == nil || n.Runtime == nil {
		return
	}
	var childWG sync.WaitGroup
	childWG.Go(func() { n.Runtime.Run(ctx, time.Second) })
	if n.errorLogs != nil && n.Runtime.sender != nil && n.Runtime.sender.Client != nil {
		client := n.Runtime.sender.Client
		childWG.Go(func() {
			for {
				select {
				case <-ctx.Done():
					return
				case req := <-n.errorLogs:
					sendCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
					_ = client.ReportErrorLog(sendCtx, req)
					cancel()
				}
			}
		})
	}
	defer childWG.Wait()

	lastError := ""
	n.runSnapshotRefresh(ctx, func() {
		_, err := n.Sync(ctx)
		if err != nil && ctx.Err() == nil {
			if text := err.Error(); text != lastError {
				common.SysError(common.LogText("data node snapshot refresh failed: %v", err))
				lastError = text
			}
		} else {
			lastError = ""
		}
	})
}

func (n *NodeRuntime) runSnapshotRefresh(ctx context.Context, runSync func()) {
	interval := n.interval
	if interval <= 0 {
		interval = nodebilling.SnapshotInterval
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	if !n.syncedInitial.Load() {
		runSync()
	}
	lastSync := time.Now()
	var pending <-chan time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-pending:
		case <-n.refresh:
			if delay := minRefreshSyncInterval - time.Since(lastSync); delay > 0 {
				if pending == nil {
					pending = time.After(delay)
				}
				continue
			}
		}
		// Any sync covers all requests queued before it starts. Requests
		// arriving during the fetch stay queued for the next window.
		pending = nil
		select {
		case <-n.refresh:
		default:
		}
		runSync()
		lastSync = time.Now()
	}
}

// PriceVersion returns the pricing snapshot that estimates and holds use.
func (n *NodeRuntime) PriceVersion() string {
	if n == nil || n.cache == nil {
		return ""
	}
	return n.cache.PriceVersionAt(n.now())
}

// SnapshotFresh reports whether the local replica is within its validity window.
func (n *NodeRuntime) SnapshotFresh() bool {
	if n == nil || n.cache == nil {
		return false
	}
	return n.cache.Fresh(n.now())
}

// Close closes the snapshot cache and the billing store.
func (n *NodeRuntime) Close() error {
	if n == nil {
		return nil
	}
	var errs []error
	if n.cache != nil {
		errs = append(errs, n.cache.Close())
	}
	if n.Runtime != nil {
		errs = append(errs, n.Runtime.Close())
	}
	return errors.Join(errs...)
}
