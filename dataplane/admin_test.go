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
	require.Equal(t, 0, RunAdminCLI([]string{"-store", storePath, "requeue-dead"}, &out))
	assert.Contains(t, out.String(), "requeued=1")

	store, err = OpenStore(storePath)
	require.NoError(t, err)
	defer store.Close()
	events, err = store.Events()
	require.NoError(t, err)
	assert.Equal(t, OutboxPending, events[0].State)

	out.Reset()
	require.Equal(t, 2, RunAdminCLI([]string{"-store", storePath, "bogus"}, &out))
	require.Equal(t, 2, RunAdminCLI([]string{"status"}, &out))
}
