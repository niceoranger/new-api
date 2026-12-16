package dataplane

import (
	"context"
	"errors"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/pkg/nodebilling"
)

// NodeRuntime adds signed snapshot synchronization to the billing runtime.
type NodeRuntime struct {
	Runtime  *Runtime
	cache    *SnapshotCache
	apply    func(*nodebilling.Snapshot) error
	now      func() time.Time
	interval time.Duration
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
	return &NodeRuntime{Runtime: runtime, cache: cache, apply: apply, now: time.Now, interval: interval}, nil
}

// Sync refreshes the snapshot at most once. A full snapshot is applied to the
// local replica before the cache records its fingerprint; a not-modified reply
// only extends the existing cache entry's validity.
func (n *NodeRuntime) Sync(ctx context.Context) (bool, error) {
	if n == nil || n.Runtime == nil || n.cache == nil {
		return false, errors.New("data node runtime is not initialized")
	}
	fingerprint := ""
	if _, fp, err := n.cache.Current(n.now()); err == nil {
		fingerprint = fp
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
			return false, err
		}
	}
	if err := n.cache.Apply(snapshot, fingerprint, now); err != nil {
		return false, err
	}
	return true, nil
}

// Run refreshes snapshots and drains billing events until ctx is cancelled.
func (n *NodeRuntime) Run(ctx context.Context) {
	if n == nil || n.Runtime == nil {
		return
	}
	go n.Runtime.Run(ctx, time.Second)
	interval := n.interval
	if interval <= 0 {
		interval = nodebilling.SnapshotInterval
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	lastError := ""
	for {
		_, err := n.Sync(ctx)
		if err != nil && ctx.Err() == nil {
			if text := err.Error(); text != lastError {
				common.SysError(common.LogText("data node snapshot refresh failed: %v", err))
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

// PriceVersion returns the pricing snapshot that estimates and holds use.
func (n *NodeRuntime) PriceVersion() string {
	if n == nil || n.cache == nil {
		return ""
	}
	if _, _, err := n.cache.Current(n.now()); err != nil {
		return ""
	}
	return n.cache.PriceVersion()
}

// SnapshotFresh reports whether the local replica is within its validity window.
func (n *NodeRuntime) SnapshotFresh() bool {
	if n == nil || n.cache == nil {
		return false
	}
	_, _, err := n.cache.Current(n.now())
	return err == nil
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
