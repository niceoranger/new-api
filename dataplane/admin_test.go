package dataplane

import (
	"bytes"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDataNodeAdminCLIStatusRequeueAndUnresolved(t *testing.T) {
	storePath := filepath.Join(t.TempDir(), "admin.db")
	store, err := OpenStore(storePath)
	require.NoError(t, err)
	now := time.Now().Unix()
	require.NoError(t, store.RecordReserved("req-dead", 100, now))
	require.NoError(t, store.EnqueueRelease("req-dead", "not sent", now))
	events, err := store.Events()
	require.NoError(t, err)
	require.Len(t, events, 1)
	require.NoError(t, store.MarkDead(events[0].Id, "reservation_not_found", now))
	require.NoError(t, store.RecordReserved("req-open", 50, now))
	require.NoError(t, store.Close())

	var out bytes.Buffer
	require.Equal(t, 0, RunAdminCLI([]string{"-store", storePath, "status"}, &out))
	assert.Contains(t, out.String(), "pending=0")
	assert.Contains(t, out.String(), "dead=1")
	assert.Contains(t, out.String(), "unresolved_reservations=1")

	out.Reset()
	require.Equal(t, 0, RunAdminCLI([]string{"-store", storePath, "list-unresolved"}, &out))
	assert.Contains(t, out.String(), "request_id=req-open")
	assert.NotContains(t, out.String(), "req-dead")

	out.Reset()
	require.Equal(t, 0, RunAdminCLI([]string{"-store", storePath, "list-dead"}, &out))
	assert.Contains(t, out.String(), "request_id=req-dead")
	assert.Contains(t, out.String(), "reservation_not_found")

	out.Reset()
	require.Equal(t, 0, RunAdminCLI([]string{"-store", storePath, "requeue-dead"}, &out))
	assert.Contains(t, out.String(), "requeued=1")

	out.Reset()
	require.Equal(t, 0, RunAdminCLI([]string{"-store", storePath, "resolve-unresolved", "-request-id", "req-open", "-action", "settle", "-actual-quota", "42"}, &out))
	assert.Contains(t, out.String(), "action=settle actual_quota=42")

	out.Reset()
	require.Equal(t, 0, RunAdminCLI([]string{"-store", storePath, "export"}, &out))
	assert.Contains(t, out.String(), `"record_type":"execution"`)
	assert.Contains(t, out.String(), `"record_type":"outbox"`)
	assert.NotContains(t, out.String(), "reserve_json")
	assert.NotContains(t, out.String(), "log_json")

	store, err = OpenStore(storePath)
	require.NoError(t, err)
	defer store.Close()
	events, err = store.Events()
	require.NoError(t, err)
	assert.Equal(t, OutboxPending, events[0].State)
	// Prune deletes only old acked/terminal records and keeps pending ones.
	require.NoError(t, store.RecordReserved("req-old", 10, now-40*86400))
	require.NoError(t, store.EnqueueSettle("req-old", 10, now-40*86400))
	oldEvents, err := store.Events()
	require.NoError(t, err)
	for _, ev := range oldEvents {
		if ev.RequestID == "req-old" {
			require.NoError(t, store.MarkAcked(ev.Id, now-40*86400))
		}
	}
	require.NoError(t, store.Close())

	out.Reset()
	require.Equal(t, 0, RunAdminCLI([]string{"-store", storePath, "prune", "-days", "30"}, &out))
	assert.Contains(t, out.String(), "pruned_events=1")
	assert.Contains(t, out.String(), "pruned_executions=1")

	out.Reset()
	require.Equal(t, 2, RunAdminCLI([]string{"-store", storePath, "bogus"}, &out))
	require.Equal(t, 2, RunAdminCLI([]string{"status"}, &out))
}
