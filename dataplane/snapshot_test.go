package dataplane

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/pkg/nodebilling"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func testSnapshot() *nodebilling.Snapshot {
	return &nodebilling.Snapshot{
		Version: 1,
		Users:   []nodebilling.SnapshotUser{{ID: 1, Username: "node-user", Group: "default"}},
		Tokens: []nodebilling.SnapshotToken{{
			ID: 2, UserID: 1, Lookup: strings.Repeat("a", 64), Name: "node-token",
			Expires: -1, Group: "default", Unlimited: true,
		}},
		Channels: []nodebilling.SnapshotChannel{{
			ID: 3, Type: 1, Name: "node-channel", Key: "upstream-secret",
			Models: "gpt-4o-mini", Groups: "default",
		}},
		Abilities: []nodebilling.SnapshotAbility{{ChannelID: 3, Model: "gpt-4o-mini", Group: "default"}},
		Options:   map[string]string{"QuotaPerUnit": "500000"},
	}
}

func snapshotTestServer(t *testing.T, secret []byte, snapshot *nodebilling.Snapshot, tamper bool) *httptest.Server {
	t.Helper()
	fingerprint, err := nodebilling.SnapshotContentFingerprint(snapshot)
	require.NoError(t, err)
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req nodebilling.SnapshotRequest
		require.NoError(t, json.NewDecoder(r.Body).Decode(&req))
		response := nodebilling.SnapshotResponse{Fingerprint: fingerprint, Snapshot: snapshot}
		if req.Fingerprint != "" && req.Fingerprint == fingerprint {
			response = nodebilling.SnapshotResponse{Fingerprint: fingerprint, NotModified: true}
		}
		body, err := json.Marshal(response)
		require.NoError(t, err)
		sig := nodebilling.SignSnapshotResponse(secret, r.Header.Get(nodebilling.HeaderNodeID), req.Nonce, fingerprint, http.StatusOK, body)
		if tamper {
			sig = "deadbeef"
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set(nodebilling.HeaderFingerprint, fingerprint)
		w.Header().Set(nodebilling.HeaderSnapshotSig, sig)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(body)
	}))
}

func TestSnapshotFetchVerifiesSignatureAndConditionalReply(t *testing.T) {
	secret := []byte(strings.Repeat("s", 32))
	snapshot := testSnapshot()
	server := snapshotTestServer(t, secret, snapshot, false)
	t.Cleanup(server.Close)
	client, err := NewClient(server.URL, "node-a", secret, nil)
	require.NoError(t, err)

	nonce := nodebilling.NewRequestID()
	got, fingerprint, err := client.Snapshot(context.Background(), nodebilling.SnapshotRequest{Nonce: nonce})
	require.NoError(t, err)
	require.NotNil(t, got)
	assert.Equal(t, "node-user", got.Users[0].Username)
	assert.Len(t, fingerprint, 64)

	unchanged, fingerprint2, err := client.Snapshot(context.Background(), nodebilling.SnapshotRequest{Nonce: nodebilling.NewRequestID(), Fingerprint: fingerprint})
	require.NoError(t, err)
	assert.Nil(t, unchanged)
	assert.Equal(t, fingerprint, fingerprint2)

	tampered := snapshotTestServer(t, secret, snapshot, true)
	t.Cleanup(tampered.Close)
	badClient, err := NewClient(tampered.URL, "node-a", secret, nil)
	require.NoError(t, err)
	_, _, err = badClient.Snapshot(context.Background(), nodebilling.SnapshotRequest{Nonce: nodebilling.NewRequestID()})
	assert.ErrorIs(t, err, ErrSnapshotInvalid)
}

func TestSnapshotCachePersistsExpiresAndRejectsRollback(t *testing.T) {
	cache, err := OpenSnapshotCache(filepath.Join(t.TempDir(), "snapshot.db"))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, cache.Close()) })
	snapshot := testSnapshot()
	fingerprint, err := nodebilling.SnapshotContentFingerprint(snapshot)
	require.NoError(t, err)
	now := time.Unix(1_800_000_000, 0)

	_, _, err = cache.Current(now)
	assert.ErrorIs(t, err, ErrSnapshotStale)

	require.NoError(t, cache.Apply(snapshot, fingerprint, now))
	got, fp, err := cache.Current(now.Add(time.Second))
	require.NoError(t, err)
	assert.Equal(t, fingerprint, fp)
	assert.Empty(t, got.Channels[0].Key, "cached snapshot must not hold plaintext channel keys")
	assert.NotEmpty(t, cache.PriceVersion())

	_, _, err = cache.Current(now.Add(nodebilling.SnapshotLifetime))
	assert.ErrorIs(t, err, ErrSnapshotStale)

	// An earlier fetch time cannot replace a newer state.
	err = cache.Apply(snapshot, fingerprint, now.Add(-time.Second))
	assert.ErrorIs(t, err, ErrSnapshotRollback)

	require.ErrorIs(t, cache.Apply(&nodebilling.Snapshot{Version: 2}, fingerprint, now.Add(time.Second)), ErrSnapshotInvalid)

	// Custom lifetime scales expiry for refresh intervals longer than 30s.
	cache.SetLifetime(5 * time.Minute)
	require.NoError(t, cache.Confirm(fingerprint, now.Add(2*time.Minute)))
	assert.True(t, cache.Fresh(now.Add(6*time.Minute)))
	assert.False(t, cache.Fresh(now.Add(7*time.Minute)))
	fp, ok := cache.Fingerprint(now.Add(6 * time.Minute))
	assert.True(t, ok)
	assert.Equal(t, fingerprint, fp)
	assert.NotEmpty(t, cache.PriceVersionAt(now.Add(6*time.Minute)))
	assert.Empty(t, cache.PriceVersionAt(now.Add(7*time.Minute)))
}
