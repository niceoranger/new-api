package dataplane

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/controlplane"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/nodebilling"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestStorePersistsExecutionAndOutboxAcrossReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "dataplane.db")
	store, err := OpenStore(path)
	require.NoError(t, err)
	now := int64(1_800_000_000)
	require.NoError(t, store.RecordReserved("req-1", 300, now))
	require.NoError(t, store.RecordReserved("req-1", 300, now))
	assert.ErrorIs(t, store.RecordReserved("req-1", 301, now), ErrOutboxConflict)
	require.NoError(t, store.EnqueueSettle("req-1", 250, now))
	require.NoError(t, store.EnqueueSettle("req-1", 250, now))
	assert.ErrorIs(t, store.EnqueueSettle("req-1", 251, now), ErrOutboxConflict)
	assert.ErrorIs(t, store.EnqueueRelease("req-1", "too late", now), ErrOutboxConflict)
	// The settlement waits for its log only within the grace period.
	pending, err := store.PendingEvents(now, 10)
	require.NoError(t, err)
	assert.Empty(t, pending)
	consumeLog := &nodebilling.ConsumeLog{
		Username: "outbox-user", CreatedAt: now, Content: "[]", TokenName: "outbox", ModelName: "gpt-4o-mini",
		PromptTokens: 10, CompletionTokens: 5, ChannelId: 3, Group: "default", RequestId: "relay-req-1",
	}
	require.NoError(t, store.AttachLog("req-1", consumeLog, now))
	// Passes field validation, but the JSON envelope pushes it over the limit.
	oversized := *consumeLog
	oversized.Other = strings.Repeat("x", nodebilling.MaxLogBytes-len(oversized.Content))
	assert.ErrorIs(t, store.AttachLog("req-1", &oversized, now), ErrLogTooLarge)
	require.NoError(t, store.Close())

	store, err = OpenStore(path)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, store.Close()) })
	execution, err := store.Execution("req-1")
	require.NoError(t, err)
	assert.Equal(t, ExecutionSettlePending, execution.State)
	require.NotNil(t, execution.ActualQuota)
	assert.Equal(t, int64(250), *execution.ActualQuota)
	events, err := store.PendingEvents(now, 10)
	require.NoError(t, err)
	require.Len(t, events, 1)
	assert.Equal(t, OutboxKindSettle, events[0].Kind)
	assert.Equal(t, int64(250), events[0].ActualQuota)
	assert.Contains(t, events[0].LogJSON, `"model_name":"gpt-4o-mini"`)

	require.NoError(t, store.MarkRetry(events[0].Id, "temporary network failure", now+30, now+5))
	events, err = store.PendingEvents(now+10, 10)
	require.NoError(t, err)
	assert.Empty(t, events)
	events, err = store.PendingEvents(now+30, 10)
	require.NoError(t, err)
	require.Len(t, events, 1)
	assert.Equal(t, 1, events[0].Attempts)
	assert.Equal(t, "temporary network failure", events[0].LastError)

	require.NoError(t, store.MarkAcked(events[0].Id, now+30))
	require.NoError(t, store.MarkAcked(events[0].Id, now+30))
	execution, err = store.Execution("req-1")
	require.NoError(t, err)
	assert.Equal(t, ExecutionSettled, execution.State)
	events, err = store.PendingEvents(now+100, 10)
	require.NoError(t, err)
	assert.Empty(t, events)
	all, err := store.Events()
	require.NoError(t, err)
	require.Len(t, all, 1)
	assert.Equal(t, OutboxAcked, all[0].State)
	assert.Equal(t, 2, all[0].Attempts)
	assert.Equal(t, now+30, all[0].AckedAt)
	// A finished event is no longer pending: a late retry or dead-letter must
	// be refused instead of counted as a transition.
	assert.ErrorIs(t, store.MarkRetry(all[0].Id, "late", now+40, now+31), ErrOutboxConflict)
	assert.ErrorIs(t, store.MarkDead(all[0].Id, "late", now+31), ErrOutboxConflict)
	// A settlement that already left cannot pick up a late log.
	assert.ErrorIs(t, store.AttachLog("req-1", consumeLog, now+31), ErrOutboxConflict)

	require.NoError(t, store.RecordReserved("req-2", 100, now))
	require.NoError(t, store.EnqueueRelease("req-2", "not dispatched", now))
	assert.ErrorIs(t, store.EnqueueSettle("req-2", 10, now), ErrOutboxConflict)
	events, err = store.PendingEvents(now, 10)
	require.NoError(t, err)
	require.Len(t, events, 1)
	require.NoError(t, store.MarkAcked(events[0].Id, now))
	execution, err = store.Execution("req-2")
	require.NoError(t, err)
	assert.Equal(t, ExecutionReleased, execution.State)
	assert.ErrorIs(t, store.EnqueueSettle("unknown", 1, now), ErrExecutionNotFound)
}

func TestClientRejectsInsecureOrAmbiguousBaseURLs(t *testing.T) {
	secret := []byte(strings.Repeat("s", 32))
	_, err := NewClient("http://control.example.com", "node-a", secret, nil)
	assert.Error(t, err)
	_, err = NewClient("https://"+"user"+":"+"secret"+"@"+"control.example.com", "node-a", secret, nil)
	assert.Error(t, err)
	_, err = NewClient("https://control.example.com/base", "node-a", secret, nil)
	assert.Error(t, err)
	_, err = NewClient("https://control.example.com?debug=1", "node-a", secret, nil)
	assert.Error(t, err)
	_, err = NewClient("https://control.example.com", "node-a", []byte("short"), nil)
	assert.Error(t, err)
	client, err := NewClient("https://control.example.com/", "node-a", secret, nil)
	require.NoError(t, err)
	assert.Equal(t, "https://control.example.com", client.baseURL.String())
	client, err = NewClient("http://127.0.0.1:19090", "node-a", secret, nil)
	require.NoError(t, err)
	assert.Equal(t, "http://127.0.0.1:19090", client.baseURL.String())
}

type failFirstRoundTripper struct {
	base  http.RoundTripper
	calls int
	fail  int
}

func (f *failFirstRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	f.calls++
	if f.calls <= f.fail {
		return nil, errors.New("simulated network outage")
	}
	return f.base.RoundTrip(req)
}

type controlLedger struct {
	db    *gorm.DB
	user  model.User
	token model.Token
}

// newControlLedger points model.DB at an isolated SQLite ledger so the real
// control plane handler can apply outbox events.
func newControlLedger(t *testing.T) *controlLedger {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.Token{}, &model.Channel{}, &model.Ability{}, &model.UserSubscription{}, &model.DataNodeReservation{}, &model.DataNodeBillingEntry{}, &model.Log{}, &model.DataNodeLogReceipt{}))
	oldDB := model.DB
	model.DB = db
	// The control plane stores the consume log that travels with a settlement.
	oldLogDB := model.LOG_DB
	model.LOG_DB = db
	oldRedis := common.RedisEnabled
	common.RedisEnabled = false
	oldConsume := common.LogConsumeEnabled
	common.LogConsumeEnabled = true
	t.Cleanup(func() {
		model.DB = oldDB
		model.LOG_DB = oldLogDB
		common.RedisEnabled = oldRedis
		common.LogConsumeEnabled = oldConsume
		require.NoError(t, sqlDB.Close())
	})
	require.NoError(t, db.Create(&model.Channel{Id: 3, Name: "outbox-channel", Key: "outbox-channel-key"}).Error)
	user := model.User{Username: "outbox-user", AffCode: "outbox-aff", Status: common.UserStatusEnabled, Group: "default", Quota: 1000, AuthVersion: 1}
	// Keep asynchronous low-balance notifications out of ledger tests.
	settings := user.GetSetting()
	settings.QuotaWarningEnabled = new(false)
	user.SetSetting(settings)
	require.NoError(t, db.Create(&user).Error)
	token := model.Token{UserId: user.Id, Key: "outbox-token", Name: "outbox", Status: common.TokenStatusEnabled, RemainQuota: 600, UsedQuota: 50, ExpiredTime: -1}
	require.NoError(t, db.Create(&token).Error)
	return &controlLedger{db: db, user: user, token: token}
}

func TestSenderRetriesDurablyAndAcknowledgesControlLedger(t *testing.T) {
	ledger := newControlLedger(t)
	db, user, token := ledger.db, ledger.user, ledger.token

	secret := []byte(strings.Repeat("z", 32))
	handler, err := controlplane.NewHandler(map[string][]byte{"node-a": secret})
	require.NoError(t, err)
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)

	now := time.Now().Truncate(time.Second)
	transport := &failFirstRoundTripper{base: &http.Transport{Proxy: nil}}
	client, err := NewClient(server.URL, "node-a", secret, &http.Client{Timeout: 5 * time.Second, Transport: transport})
	require.NoError(t, err)
	client.Now = func() time.Time { return now }

	reserveReq := nodebilling.ReserveRequest{
		RequestID: "outbox-req-1", UserID: user.Id, TokenID: token.Id, Model: "gpt-4o-mini",
		Group: "default", EstimatedQuota: 300, PriceVersion: "price-v1", ClientIP: "203.0.113.7",
	}
	reserveReq.TokenProof = reserveReq.Proof(token.Key)
	reservation, err := client.Reserve(context.Background(), reserveReq)
	require.NoError(t, err)
	assert.Equal(t, nodebilling.ReservationReserved, reservation.Status)

	storePath := filepath.Join(t.TempDir(), "outbox.db")
	store, err := OpenStore(storePath)
	require.NoError(t, err)
	transport.fail = transport.calls + 1
	require.NoError(t, store.RecordReserved("outbox-req-1", 300, now.Unix()))
	actual := int64(250)
	require.NoError(t, store.EnqueueOutcome([]string{"outbox-req-1"}, &actual, 3, "", now.Unix()))
	require.NoError(t, store.AttachLog("outbox-req-1", &nodebilling.ConsumeLog{
		Username: "outbox-user", CreatedAt: now.Unix(), Content: "[]", TokenName: "outbox", ModelName: "gpt-4o-mini",
		PromptTokens: 10, CompletionTokens: 5, ChannelId: 3, Group: "default", RequestId: "relay-outbox-1",
	}, now.Unix()))
	require.NoError(t, store.Close())

	// Reopen: pending settlement survives process restart.
	store, err = OpenStore(storePath)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, store.Close()) })
	sender := &Sender{Client: client, Store: store, Now: func() time.Time { return now }}
	result, flushErr := sender.FlushOnce(context.Background())
	require.Error(t, flushErr)
	assert.Equal(t, 1, result.Retried)
	assert.Zero(t, result.Acked)
	events, err := store.PendingEvents(now.Add(2*time.Second).Unix(), 10)
	require.NoError(t, err)
	require.Len(t, events, 1)
	assert.Equal(t, 1, events[0].Attempts)

	now = now.Add(3 * time.Second)
	result, flushErr = sender.FlushOnce(context.Background())
	require.NoError(t, flushErr)
	assert.Equal(t, 1, result.Acked)
	execution, err := store.Execution("outbox-req-1")
	require.NoError(t, err)
	assert.Equal(t, ExecutionSettled, execution.State)

	var storedUser model.User
	var storedToken model.Token
	require.NoError(t, db.First(&storedUser, user.Id).Error)
	require.NoError(t, db.First(&storedToken, token.Id).Error)
	assert.Equal(t, 750, storedUser.Quota)
	assert.Equal(t, 250, storedUser.UsedQuota)
	assert.Equal(t, 1, storedUser.RequestCount)
	assert.Equal(t, 350, storedToken.RemainQuota)
	assert.Equal(t, 300, storedToken.UsedQuota)
	var entries []model.DataNodeBillingEntry
	require.NoError(t, db.Order("id").Find(&entries).Error)
	require.Len(t, entries, 2)
	assert.Equal(t, int64(-250), entries[0].DeltaQuota+entries[1].DeltaQuota)
	assert.Equal(t, 3, transport.calls, "reserve, one failed settlement, then one successful settlement")
	// The log travelled with the acknowledged settlement and was stored once
	// under the relay request ID, with the user and token of the reservation.
	var consumeLog model.Log
	require.NoError(t, ledger.db.Where("request_id = ?", "relay-outbox-1").First(&consumeLog).Error)
	assert.Equal(t, 250, consumeLog.Quota)
	assert.Equal(t, user.Id, consumeLog.UserId)
	assert.Equal(t, token.Id, consumeLog.TokenId)
	assert.Equal(t, "gpt-4o-mini", consumeLog.ModelName)
	assert.Equal(t, 10, consumeLog.PromptTokens)
	assert.Equal(t, 3, consumeLog.ChannelId)
	var logCount int64
	require.NoError(t, ledger.db.Model(&model.Log{}).Where("request_id = ?", "relay-outbox-1").Count(&logCount).Error)
	assert.Equal(t, int64(1), logCount)
}

func TestSettlementReplaysLogAttachedBeforeAck(t *testing.T) {
	control := newControlLedger(t)
	store, err := OpenStore(":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, store.Close()) })
	now := time.Now().Unix()
	secret := bytes.Repeat([]byte("s"), 32)
	handler, err := controlplane.NewHandler(map[string][]byte{"node-a": secret})
	require.NoError(t, err)
	req := nodebilling.ReserveRequest{RequestID: "late-log", UserID: control.user.Id, TokenID: control.token.Id, Model: "gpt-4o-mini", Group: "default", EstimatedQuota: 10, PriceVersion: "price-v1"}
	req.TokenProof = req.Proof(control.token.Key)
	log := &nodebilling.ConsumeLog{RequestId: req.RequestID, ModelName: req.Model, Group: req.Group, ChannelId: 3, CreatedAt: now, Content: "[]"}
	var attach sync.Once
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		handler.ServeHTTP(w, r)
		if r.URL.Path == SettlePath {
			// Control has committed, but the response has not reached the sender yet.
			attach.Do(func() { assert.NoError(t, store.AttachLog(req.RequestID, log, now)) })
		}
	}))
	t.Cleanup(server.Close)
	client, err := NewClient(server.URL, "node-a", secret, nil)
	require.NoError(t, err)
	ledger := NewLedger(client, store)
	_, err = ledger.Reserve(t.Context(), req)
	require.NoError(t, err)
	actual := int64(5)
	require.NoError(t, store.EnqueueOutcome([]string{req.RequestID}, &actual, 3, "", now-SettleGraceSeconds))
	sender := Sender{Store: store, Client: client}
	result, err := sender.FlushOnce(t.Context())
	require.NoError(t, err)
	assert.Equal(t, FlushResult{Processed: 1, Retried: 1}, result)
	execution, err := store.Execution(req.RequestID)
	require.NoError(t, err)
	assert.Equal(t, ExecutionSettlePending, execution.State)
	require.NoError(t, store.AttachLog(req.RequestID, log, now))
	other := *log
	other.PromptTokens = 1
	assert.ErrorIs(t, store.AttachLog(req.RequestID, &other, now), ErrOutboxConflict)
	result, err = sender.FlushOnce(t.Context())
	require.NoError(t, err)
	assert.Equal(t, FlushResult{Processed: 1, Acked: 1}, result)
	var count int64
	require.NoError(t, control.db.Model(&model.Log{}).Where("request_id = ?", req.RequestID).Count(&count).Error)
	assert.Equal(t, int64(1), count)
	var user model.User
	require.NoError(t, control.db.First(&user, control.user.Id).Error)
	assert.Equal(t, 995, user.Quota)
	assert.Equal(t, 1, user.RequestCount)
}

// Only a business error from the control plane is final. Rejected credentials
// and responses from a proxy or tunnel depend on deployment state, so the same
// event is retried instead of being dead-lettered.
func TestSenderRetriesProtocolAndIntermediaryFailures(t *testing.T) {
	newControlLedger(t)
	secret := []byte(strings.Repeat("q", 32))
	handler, err := controlplane.NewHandler(map[string][]byte{"node-a": secret})
	require.NoError(t, err)
	controlServer := httptest.NewServer(handler)
	t.Cleanup(controlServer.Close)
	plainTextProxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte("forbidden"))
	}))
	t.Cleanup(plainTextProxy.Close)
	jsonProxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"message":"no route"}`))
	}))
	t.Cleanup(jsonProxy.Close)
	// Shaped like a control error envelope, but the code is not one the data
	// node knows, so it cannot be allowed to park a real refund.
	lookalikeProxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"error":{"code":"blocked","message":"denied by edge"}}`))
	}))
	t.Cleanup(lookalikeProxy.Close)

	for _, tc := range []struct {
		name   string
		target *httptest.Server
		status int
	}{
		{"rejected signature", controlServer, http.StatusUnauthorized},
		{"proxy plain text", plainTextProxy, http.StatusForbidden},
		{"proxy json without control envelope", jsonProxy, http.StatusNotFound},
		{"proxy json with unknown error code", lookalikeProxy, http.StatusForbidden},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Every case signs with a secret the target does not accept or
			// never checks; none of them is an answer about the event itself.
			client, err := NewClient(tc.target.URL, "node-a", []byte(strings.Repeat("x", 32)), &http.Client{Timeout: 5 * time.Second})
			require.NoError(t, err)
			store, err := OpenStore(filepath.Join(t.TempDir(), "retry.db"))
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, store.Close()) })
			now := time.Now().Truncate(time.Second)
			require.NoError(t, store.RecordReserved("req-retry", 100, now.Unix()))
			require.NoError(t, store.EnqueueRelease("req-retry", "not sent", now.Unix()))
			sender := &Sender{Client: client, Store: store, Now: func() time.Time { return now }}
			result, flushErr := sender.FlushOnce(context.Background())
			require.Error(t, flushErr)
			assert.Equal(t, 1, result.Retried)
			assert.Zero(t, result.Dead)
			events, err := store.Events()
			require.NoError(t, err)
			require.Len(t, events, 1)
			assert.Equal(t, OutboxPending, events[0].State)
			assert.Contains(t, events[0].LastError, strconv.Itoa(tc.status))
		})
	}
}

// A redirect would carry the path-bound signature to another target. The
// client surfaces it as an ordinary retriable response instead of following.
func TestClientDoesNotFollowRedirects(t *testing.T) {
	hits := 0
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(target.Close)
	redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusTemporaryRedirect)
	}))
	t.Cleanup(redirector.Close)
	client, err := NewClient(redirector.URL, "node-a", []byte(strings.Repeat("z", 32)), nil)
	require.NoError(t, err)

	_, err = client.Release(context.Background(), nodebilling.ReleaseRequest{RequestID: "req-redirect", Reason: "not sent"})
	require.Error(t, err)
	assert.False(t, IsPermanent(err))
	assert.Zero(t, hits)
}

// A business rejection stops automatic retries but stays recoverable: once the
// control plane can accept the event, requeueing completes the original
// settlement or release.
func TestSenderDeadLettersBusinessErrorsAndRequeueCompletesThem(t *testing.T) {
	ledger := newControlLedger(t)
	secret := []byte(strings.Repeat("z", 32))
	handler, err := controlplane.NewHandler(map[string][]byte{"node-a": secret})
	require.NoError(t, err)
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	now := time.Now().Truncate(time.Second)
	client, err := NewClient(server.URL, "node-a", secret, &http.Client{Timeout: 5 * time.Second})
	require.NoError(t, err)
	client.Now = func() time.Time { return now }
	store, err := OpenStore(filepath.Join(t.TempDir(), "dead.db"))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, store.Close()) })
	sender := &Sender{Client: client, Store: store, Now: func() time.Time { return now }}

	// The control plane never saw this hold, for example after a restore from
	// an older backup, so the release is rejected and parked.
	require.NoError(t, store.RecordReserved("late-req", 100, now.Unix()))
	require.NoError(t, store.EnqueueRelease("late-req", "not sent", now.Unix()))
	result, flushErr := sender.FlushOnce(context.Background())
	require.Error(t, flushErr)
	assert.Equal(t, 1, result.Dead)
	assert.Zero(t, result.Retried)
	events, err := store.Events()
	require.NoError(t, err)
	require.Len(t, events, 1)
	assert.Equal(t, OutboxDead, events[0].State)
	assert.Contains(t, events[0].LastError, "reservation_not_found")
	pending, err := store.PendingEvents(now.Add(time.Hour).Unix(), 10)
	require.NoError(t, err)
	assert.Empty(t, pending)
	execution, err := store.Execution("late-req")
	require.NoError(t, err)
	assert.Equal(t, ExecutionReleasePending, execution.State)

	// The hold is restored on the control plane, then an operator requeues.
	lateReq := nodebilling.ReserveRequest{
		RequestID: "late-req", UserID: ledger.user.Id, TokenID: ledger.token.Id, Model: "gpt-4o-mini",
		Group: "default", EstimatedQuota: 100, PriceVersion: "price-v1",
	}
	lateReq.TokenProof = lateReq.Proof(ledger.token.Key)
	restored, err := client.Reserve(context.Background(), lateReq)
	require.NoError(t, err)
	assert.Equal(t, nodebilling.ReservationReserved, restored.Status)
	requeued, err := store.RequeueDeadEvents(now.Add(time.Second).Unix())
	require.NoError(t, err)
	assert.Equal(t, int64(1), requeued)
	requeued, err = store.RequeueDeadEvents(now.Add(time.Second).Unix())
	require.NoError(t, err)
	assert.Zero(t, requeued)

	now = now.Add(2 * time.Second)
	result, flushErr = sender.FlushOnce(context.Background())
	require.NoError(t, flushErr)
	assert.Equal(t, 1, result.Acked)
	execution, err = store.Execution("late-req")
	require.NoError(t, err)
	assert.Equal(t, ExecutionReleased, execution.State)
	var storedUser model.User
	var storedToken model.Token
	require.NoError(t, ledger.db.First(&storedUser, ledger.user.Id).Error)
	require.NoError(t, ledger.db.First(&storedToken, ledger.token.Id).Error)
	assert.Equal(t, 1000, storedUser.Quota)
	assert.Equal(t, 600, storedToken.RemainQuota)
	assert.Equal(t, 50, storedToken.UsedQuota)
	var entries int64
	require.NoError(t, ledger.db.Model(&model.DataNodeBillingEntry{}).Count(&entries).Error)
	assert.Equal(t, int64(2), entries)
}

// An event the control client could never send is rejected before it is
// persisted, and a row damaged outside the API is parked rather than retried.
func TestStoreRejectsUnsendableEventsAndSenderParksThem(t *testing.T) {
	newControlLedger(t)
	secret := []byte(strings.Repeat("q", 32))
	handler, err := controlplane.NewHandler(map[string][]byte{"node-a": secret})
	require.NoError(t, err)
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	client, err := NewClient(server.URL, "node-a", secret, &http.Client{Timeout: 5 * time.Second})
	require.NoError(t, err)
	store, err := OpenStore(filepath.Join(t.TempDir(), "validate.db"))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, store.Close()) })
	// The control plane verifies signatures against the real clock.
	now := time.Now().Truncate(time.Second)
	require.NoError(t, store.RecordReserved("req-valid", 100, now.Unix()))
	require.Error(t, store.EnqueueRelease("req-valid", "line\nbreak", now.Unix()))
	require.Error(t, store.EnqueueRelease("req-valid", strings.Repeat("r", nodebilling.MaxReason+1), now.Unix()))
	// Valid byte length, but JSON encoding would replace the broken byte and
	// make the reason too long on the control plane.
	require.Error(t, store.EnqueueRelease("req-valid", strings.Repeat("r", nodebilling.MaxReason-1)+"\xff", now.Unix()))
	require.Error(t, store.EnqueueSettle("req-valid", int64(common.MaxQuota)+1, now.Unix()))
	events, err := store.Events()
	require.NoError(t, err)
	assert.Empty(t, events)
	execution, err := store.Execution("req-valid")
	require.NoError(t, err)
	assert.Equal(t, ExecutionReserved, execution.State)
	require.NoError(t, store.EnqueueRelease("req-valid", "not sent", now.Unix()))

	require.NoError(t, store.RecordReserved("req-damaged", 100, now.Unix()))
	require.NoError(t, store.DB().Create(&DataNodeOutboxEvent{
		RequestID: "req-damaged", Kind: OutboxKindRelease, State: OutboxPending,
		Reason: "line\nbreak", NextAttemptAt: now.Unix(), CreatedAt: now.Unix(), UpdatedAt: now.Unix(),
	}).Error)
	sender := &Sender{Client: client, Store: store, Now: func() time.Time { return now }}
	result, flushErr := sender.FlushOnce(context.Background())
	require.Error(t, flushErr)
	assert.Equal(t, 2, result.Dead)
	events, err = store.Events()
	require.NoError(t, err)
	require.Len(t, events, 2)
	assert.Equal(t, OutboxDead, events[0].State)
	assert.Contains(t, events[0].LastError, "reservation_not_found")
	assert.Equal(t, OutboxDead, events[1].State)
	assert.Contains(t, events[1].LastError, "data node control request is invalid")

	for _, bad := range []struct {
		id    string
		quota int64
	}{
		{"", 100}, {"Upper", 100}, {"line\nbreak", 100}, {strings.Repeat("r", nodebilling.MaxRequestID+1), 100},
		{"req-valid", -1}, {"req-valid", int64(common.MaxQuota) + 1},
	} {
		assert.Error(t, store.RecordReserved(bad.id, bad.quota, now.Unix()))
	}
}

func TestReserveIntentIsDurableBeforeNetworkAndDuplicateNeverReleases(t *testing.T) {
	secret := []byte(strings.Repeat("s", 32))
	store, err := OpenStore(filepath.Join(t.TempDir(), "intent.db"))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, store.Close()) })
	req := nodebilling.ReserveRequest{
		RequestID: "intent-req", UserID: 7, TokenID: 9, Model: "gpt-4o-mini", Group: "default",
		EstimatedQuota: 120, PriceVersion: "price-v1", ClientIP: "203.0.113.7",
	}
	req.TokenProof = req.Proof("raw-user-token-must-never-be-stored")

	var mu sync.Mutex
	var calls int
	var duringState, duringPayload string
	var duringErr error
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		calls++
		mu.Unlock()
		execution, err := store.Execution(req.RequestID)
		mu.Lock()
		duringErr = err
		duringState, duringPayload = "", ""
		if execution != nil {
			duringState, duringPayload = execution.State, execution.ReserveJSON
		}
		mu.Unlock()
		body, err := common.Marshal(nodebilling.Response{Reservation: &nodebilling.Reservation{
			NodeID: "node-a", RequestID: req.RequestID, UserID: req.UserID, TokenID: req.TokenID,
			Model: req.Model, Group: req.Group, PriceVersion: req.PriceVersion,
			ReservedQuota: req.EstimatedQuota, Status: nodebilling.ReservationReserved,
		}})
		if err != nil {
			http.Error(w, "encode failed", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(body)
	}))
	t.Cleanup(server.Close)
	client, err := NewClient(server.URL, "node-a", secret, &http.Client{Timeout: 5 * time.Second})
	require.NoError(t, err)
	ledger := NewLedger(client, store)

	reservation, err := ledger.Reserve(context.Background(), req)
	require.NoError(t, err)
	assert.Equal(t, int64(120), reservation.ReservedQuota)
	mu.Lock()
	assert.Equal(t, 1, calls)
	require.NoError(t, duringErr)
	assert.Equal(t, ExecutionReservePending, duringState)
	assert.Contains(t, duringPayload, `"token_proof":"`)
	assert.Contains(t, duringPayload, `"client_ip":"203.0.113.7"`)
	assert.NotContains(t, duringPayload, "raw-user-token-must-never-be-stored")
	mu.Unlock()

	execution, err := store.Execution(req.RequestID)
	require.NoError(t, err)
	assert.Equal(t, ExecutionReserved, execution.State)
	assert.Empty(t, execution.ReserveJSON, "confirmed rows must not retain the replay payload")
	_, err = ledger.Reserve(context.Background(), req)
	assert.ErrorIs(t, err, ErrOutboxConflict)
	mu.Lock()
	assert.Equal(t, 1, calls, "a repeated request ID must not reach the control plane again")
	mu.Unlock()
	events, err := store.Events()
	require.NoError(t, err)
	assert.Empty(t, events)
	execution, err = store.Execution(req.RequestID)
	require.NoError(t, err)
	assert.Equal(t, ExecutionReserved, execution.State)

	invalid := req
	invalid.RequestID = "Bad-ID"
	_, err = ledger.Reserve(context.Background(), invalid)
	var invalidErr *InvalidRequestError
	assert.ErrorAs(t, err, &invalidErr)
	mu.Lock()
	assert.Equal(t, 1, calls)
	mu.Unlock()
}

// Recovery must skip an intent owned by a synchronous Reserve, even when its
// row is already pending and its network call is still running.
func TestPendingRecoveryDoesNotContendWithInFlightReserve(t *testing.T) {
	secret := []byte(strings.Repeat("s", 32))
	store, err := OpenStore(filepath.Join(t.TempDir(), "concurrent.db"))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, store.Close()) })
	entered, release := make(chan struct{}), make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(entered)
		<-release
		body, _ := common.Marshal(nodebilling.Response{Reservation: &nodebilling.Reservation{
			NodeID: "node-a", RequestID: "inflight-req", UserID: 7, TokenID: 9, Model: "gpt-4o-mini",
			Group: "default", PriceVersion: "price-v1", ReservedQuota: 10, Status: nodebilling.ReservationReserved,
		}})
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(body)
	}))
	t.Cleanup(server.Close)
	client, err := NewClient(server.URL, "node-a", secret, &http.Client{Timeout: 5 * time.Second})
	require.NoError(t, err)
	ledger := NewLedger(client, store)
	req := nodebilling.ReserveRequest{
		RequestID: "inflight-req", UserID: 7, TokenID: 9, Model: "gpt-4o-mini", Group: "default",
		EstimatedQuota: 10, PriceVersion: "price-v1",
	}
	done := make(chan error, 1)
	go func() {
		_, err := ledger.Reserve(context.Background(), req)
		done <- err
	}()
	<-entered
	handled, err := ledger.RecoverPendingReservations(context.Background())
	require.NoError(t, err)
	assert.Zero(t, handled)
	close(release)
	require.NoError(t, <-done)
	execution, err := store.Execution(req.RequestID)
	require.NoError(t, err)
	assert.Equal(t, ExecutionReserved, execution.State)
	events, err := store.Events()
	require.NoError(t, err)
	assert.Empty(t, events)
}

func TestRecoveryBoundsAndRotatesPastFailedIntents(t *testing.T) {
	store, err := OpenStore(":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, store.Close()) })
	now := time.Now()
	req := nodebilling.ReserveRequest{UserID: 7, TokenID: 9, Model: "gpt-4o-mini", Group: "default", EstimatedQuota: 10, PriceVersion: "price-v1"}
	for i := range recoveryBatch + 1 {
		req.RequestID = "intent-" + strconv.Itoa(100+i)
		require.NoError(t, store.beginReserve(req, now.Unix()))
	}
	calls := make(chan string, 3*recoveryBatch)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request nodebilling.ReserveRequest
		assert.NoError(t, common.DecodeJson(r.Body, &request))
		calls <- request.RequestID
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`{"error":{"code":"reservation_state_invalid"}}`))
	}))
	t.Cleanup(server.Close)
	client, err := NewClient(server.URL, "node-a", bytes.Repeat([]byte("s"), 32), nil)
	require.NoError(t, err)
	ledger := NewLedger(client, store)
	ledger.now = func() time.Time { return now }
	handled, err := ledger.RecoverPendingReservations(t.Context())
	require.Error(t, err)
	assert.Zero(t, handled)
	require.Len(t, calls, recoveryBatch)
	for range recoveryBatch {
		<-calls
	}
	now = now.Add(recoveryBackoff)
	_, err = ledger.RecoverPendingReservations(t.Context())
	require.Error(t, err)
	require.Len(t, calls, 1)
	assert.Equal(t, req.RequestID, <-calls)
	_, err = ledger.RecoverPendingReservations(t.Context())
	require.Error(t, err)
	require.Len(t, calls, recoveryBatch)
	_, err = NewLedger(client, store).RecoverPendingReservations(t.Context())
	require.NoError(t, err)
	assert.Len(t, calls, recoveryBatch)
}

func TestRuntimeFlushesWhileRecoveryBlocked(t *testing.T) {
	store, err := OpenStore(":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, store.Close()) })
	now := time.Now().Unix()
	require.NoError(t, store.beginReserve(nodebilling.ReserveRequest{RequestID: "blocked", UserID: 7, TokenID: 9, Model: "gpt-4o-mini", Group: "default", EstimatedQuota: 10, PriceVersion: "price-v1"}, now))
	entered, settled := make(chan struct{}), make(chan struct{})
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == ReservePath {
			close(entered)
			<-ctx.Done()
			return
		}
		assert.Equal(t, SettlePath, r.URL.Path)
		close(settled)
		_, _ = w.Write([]byte(`{"reservation":{"node_id":"node-a","request_id":"ready","status":"settled","actual_quota":5}}`))
	}))
	t.Cleanup(server.Close)
	client, err := NewClient(server.URL, "node-a", bytes.Repeat([]byte("s"), 32), nil)
	require.NoError(t, err)
	runtime := &Runtime{Store: store, Ledger: NewLedger(client, store), sender: &Sender{Client: client, Store: store}}
	done := make(chan struct{})
	go func() { defer close(done); runtime.Run(ctx, 10*time.Millisecond) }()
	defer func() { cancel(); <-done }()
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal("recovery never started")
	}
	require.NoError(t, store.RecordReserved("ready", 10, now))
	require.NoError(t, store.EnqueueSettle("ready", 5, now-SettleGraceSeconds))
	select {
	case <-settled:
	case <-ctx.Done():
		t.Fatal("recovery blocked settlement")
	}
}

func TestLostReserveResponseIsReplayedThenReleasedAfterRestart(t *testing.T) {
	control := newControlLedger(t)
	secret := []byte(strings.Repeat("z", 32))
	handler, err := controlplane.NewHandler(map[string][]byte{"node-a": secret})
	require.NoError(t, err)
	target := httptest.NewServer(handler)
	t.Cleanup(target.Close)
	var mu sync.Mutex
	reserveCalls, releaseCalls := 0, 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, "read failed", http.StatusBadRequest)
			return
		}
		outbound, err := http.NewRequest(r.Method, target.URL+r.URL.Path, bytes.NewReader(body))
		if err != nil {
			http.Error(w, "forward failed", http.StatusBadRequest)
			return
		}
		for key, values := range r.Header {
			for _, value := range values {
				outbound.Header.Add(key, value)
			}
		}
		response, err := http.DefaultClient.Do(outbound)
		if err != nil {
			http.Error(w, "forward failed", http.StatusBadGateway)
			return
		}
		defer response.Body.Close()
		responseBody, _ := io.ReadAll(response.Body)
		mu.Lock()
		loseFirst := false
		if r.URL.Path == ReservePath {
			reserveCalls++
			loseFirst = reserveCalls == 1
		}
		if r.URL.Path == ReleasePath {
			releaseCalls++
		}
		mu.Unlock()
		if loseFirst {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"error":{"code":"internal_error","message":"response lost after commit"}}`))
			return
		}
		for key, values := range response.Header {
			for _, value := range values {
				w.Header().Add(key, value)
			}
		}
		w.WriteHeader(response.StatusCode)
		_, _ = w.Write(responseBody)
	}))
	t.Cleanup(server.Close)

	path := filepath.Join(t.TempDir(), "recover.db")
	store, err := OpenStore(path)
	require.NoError(t, err)
	now := time.Now().Truncate(time.Second)
	httpClient := &http.Client{Timeout: 5 * time.Second}
	client, err := NewClient(server.URL, "node-a", secret, httpClient)
	require.NoError(t, err)
	client.Now = func() time.Time { return now }
	ledger := NewLedger(client, store)
	ledger.now = func() time.Time { return now }
	req := nodebilling.ReserveRequest{
		RequestID: "lost-response", UserID: control.user.Id, TokenID: control.token.Id,
		Model: "gpt-4o-mini", Group: "default", EstimatedQuota: 300, PriceVersion: "price-v1",
		ClientIP: "203.0.113.9",
	}
	req.TokenProof = req.Proof(control.token.Key)
	_, err = ledger.Reserve(context.Background(), req)
	require.Error(t, err)
	execution, err := store.Execution(req.RequestID)
	require.NoError(t, err)
	assert.Equal(t, ExecutionReservePending, execution.State)
	assert.Contains(t, execution.ReserveJSON, req.TokenProof)
	events, err := store.Events()
	require.NoError(t, err)
	assert.Empty(t, events)
	var held model.DataNodeReservation
	require.NoError(t, control.db.Where("node_id = ? AND request_id = ?", "node-a", req.RequestID).First(&held).Error)
	assert.Equal(t, nodebilling.ReservationReserved, held.Status, "the forwarder committed the lost response")
	require.NoError(t, store.Close())

	store, err = OpenStore(path)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, store.Close()) })
	client, err = NewClient(server.URL, "node-a", secret, httpClient)
	require.NoError(t, err)
	client.Now = func() time.Time { return now }
	ledger = NewLedger(client, store)
	ledger.now = func() time.Time { return now }
	handled, err := ledger.RecoverPendingReservations(context.Background())
	require.NoError(t, err)
	assert.Equal(t, 1, handled)
	execution, err = store.Execution(req.RequestID)
	require.NoError(t, err)
	assert.Equal(t, ExecutionReleasePending, execution.State)
	assert.Empty(t, execution.ReserveJSON)
	events, err = store.Events()
	require.NoError(t, err)
	require.Len(t, events, 1)
	assert.Equal(t, OutboxKindRelease, events[0].Kind)
	assert.Equal(t, OutboxPending, events[0].State)
	sender := &Sender{Client: client, Store: store, Now: func() time.Time { return now }}
	result, err := sender.FlushOnce(context.Background())
	require.NoError(t, err)
	assert.Equal(t, 1, result.Acked)
	execution, err = store.Execution(req.RequestID)
	require.NoError(t, err)
	assert.Equal(t, ExecutionReleased, execution.State)
	require.NoError(t, control.db.Where("node_id = ? AND request_id = ?", "node-a", req.RequestID).First(&held).Error)
	assert.Equal(t, nodebilling.ReservationReleased, held.Status)
	var storedUser model.User
	var storedToken model.Token
	require.NoError(t, control.db.First(&storedUser, control.user.Id).Error)
	require.NoError(t, control.db.First(&storedToken, control.token.Id).Error)
	assert.Equal(t, 1000, storedUser.Quota)
	assert.Equal(t, 600, storedToken.RemainQuota)
	mu.Lock()
	assert.Equal(t, 2, reserveCalls, "one lost call, one idempotent replay with the same key")
	assert.Equal(t, 1, releaseCalls)
	mu.Unlock()
}

func TestAdmissionRefusalsEndPendingIntentWithoutEndlessReplay(t *testing.T) {
	secret := []byte(strings.Repeat("r", 32))
	for _, tc := range []struct {
		name   string
		status int
		code   string
		state  string
	}{
		{"rate limited", http.StatusTooManyRequests, nodebilling.CodeRateLimited, ExecutionReserveRejected},
		{"stale snapshot", http.StatusConflict, nodebilling.CodeSnapshotStale, ExecutionReserveRejected},
		{"closed hold", http.StatusConflict, nodebilling.CodeReservationStateInvalid, ExecutionReserved},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store, err := OpenStore(filepath.Join(t.TempDir(), "reject.db"))
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, store.Close()) })
			var mu sync.Mutex
			calls := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				calls++
				call := calls
				mu.Unlock()
				w.Header().Set("Content-Type", "application/json")
				if call == 1 {
					w.WriteHeader(http.StatusServiceUnavailable)
					_, _ = w.Write([]byte(`{"error":{"code":"internal_error","message":"unknown"}}`))
					return
				}
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(`{"error":{"code":"` + tc.code + `","message":"not admitted"}}`))
			}))
			t.Cleanup(server.Close)
			client, err := NewClient(server.URL, "node-a", secret, &http.Client{Timeout: 5 * time.Second})
			require.NoError(t, err)
			ledger := NewLedger(client, store)
			req := nodebilling.ReserveRequest{
				RequestID: "refused-req", UserID: 7, TokenID: 9, Model: "gpt-4o-mini", Group: "default",
				EstimatedQuota: 100, PriceVersion: "price-v1",
			}
			_, err = ledger.Reserve(context.Background(), req)
			require.Error(t, err)
			execution, err := store.Execution(req.RequestID)
			require.NoError(t, err)
			assert.Equal(t, ExecutionReservePending, execution.State)

			handled, err := ledger.RecoverPendingReservations(context.Background())
			require.NoError(t, err)
			assert.Equal(t, 1, handled)
			execution, err = store.Execution(req.RequestID)
			require.NoError(t, err)
			assert.Equal(t, tc.state, execution.State)
			if tc.state == ExecutionReserved {
				unresolved, err := ledger.UnresolvedReservations()
				require.NoError(t, err)
				require.Len(t, unresolved, 1)
				assert.Equal(t, req.RequestID, unresolved[0].RequestID)
			}
			assert.Empty(t, execution.ReserveJSON)
			events, err := store.Events()
			require.NoError(t, err)
			assert.Empty(t, events)
			handled, err = ledger.RecoverPendingReservations(context.Background())
			require.NoError(t, err)
			assert.Zero(t, handled)
			mu.Lock()
			assert.Equal(t, 2, calls)
			mu.Unlock()
		})
	}
}

func TestEnqueueOutcomeIsAtomicIdempotentAndCarriesChannel(t *testing.T) {
	store, err := OpenStore(filepath.Join(t.TempDir(), "outcome.db"))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, store.Close()) })
	now := int64(1_800_000_100)
	for _, id := range []string{"primary", "extra"} {
		require.NoError(t, store.RecordReserved(id, 100, now))
	}
	actual := int64(75)
	assert.ErrorIs(t, store.EnqueueOutcome([]string{"primary", "missing"}, &actual, 3, "covered", now), ErrExecutionNotFound)
	assert.ErrorIs(t, store.EnqueueOutcome([]string{"primary", "primary"}, &actual, 3, "covered", now), ErrOutboxConflict)
	execution, err := store.Execution("primary")
	require.NoError(t, err)
	assert.Equal(t, ExecutionReserved, execution.State)
	events, err := store.Events()
	require.NoError(t, err)
	assert.Empty(t, events, "a failed group must roll back the first item and its event")

	require.NoError(t, store.EnqueueOutcome([]string{"primary", "extra"}, &actual, 3, "covered", now))
	events, err = store.Events()
	require.NoError(t, err)
	require.Len(t, events, 2)
	settleEvent, releaseEvent := events[0], events[1]
	assert.Equal(t, OutboxKindSettle, settleEvent.Kind)
	assert.Equal(t, int64(75), settleEvent.ActualQuota)
	assert.Equal(t, 3, settleEvent.ChannelID)
	assert.Equal(t, now+int64(SettleGraceSeconds), settleEvent.NextAttemptAt)
	assert.Empty(t, settleEvent.Reason)
	assert.Equal(t, OutboxKindRelease, releaseEvent.Kind)
	assert.Equal(t, "primary", releaseEvent.DependsOnRequestID)
	assert.Equal(t, "covered", releaseEvent.Reason)
	assert.Zero(t, releaseEvent.ChannelID)
	// Supplementary release must remain withheld until the primary settle is acked.
	dueAtNow, err := store.PendingEvents(now, 10)
	require.NoError(t, err)
	assert.Empty(t, dueAtNow)
	dueAfterGrace, err := store.PendingEvents(now+int64(SettleGraceSeconds), 10)
	require.NoError(t, err)
	require.Len(t, dueAfterGrace, 1)
	assert.Equal(t, "primary", dueAfterGrace[0].RequestID)
	execution, err = store.Execution("primary")
	require.NoError(t, err)
	assert.Equal(t, ExecutionSettlePending, execution.State)
	require.NotNil(t, execution.ActualQuota)
	assert.Equal(t, int64(75), *execution.ActualQuota)
	supplementary, err := store.Execution("extra")
	require.NoError(t, err)
	assert.Equal(t, ExecutionReleasePending, supplementary.State)

	log := &nodebilling.ConsumeLog{
		Username: "outbox-user", CreatedAt: now, Content: "[]", TokenName: "outbox", ModelName: "gpt-4o-mini",
		PromptTokens: 10, CompletionTokens: 5, ChannelId: 4, Group: "default", RequestId: "relay-outcome",
	}
	assert.ErrorIs(t, store.AttachLog("primary", log, now), ErrOutboxConflict)
	log.ChannelId = 3
	require.NoError(t, store.AttachLog("primary", log, now))
	require.NoError(t, store.MarkRetry(settleEvent.Id, "network", now+30, now+1))

	require.NoError(t, store.EnqueueOutcome([]string{"primary", "extra"}, &actual, 3, "covered", now))
	events, err = store.Events()
	require.NoError(t, err)
	require.Len(t, events, 2)
	assert.Equal(t, settleEvent.Id, events[0].Id)
	assert.Equal(t, now+30, events[0].NextAttemptAt, "idempotent replay must not reset backoff or logs")
	assert.Equal(t, 1, events[0].Attempts)
	assert.Contains(t, events[0].LogJSON, `"channel_id":3`)
	assert.Equal(t, releaseEvent.Id, events[1].Id)
	other := int64(76)
	assert.ErrorIs(t, store.EnqueueOutcome([]string{"primary", "extra"}, &other, 3, "covered", now), ErrOutboxConflict)
	assert.ErrorIs(t, store.EnqueueRelease("extra", "different reason", now), ErrOutboxConflict)

	for _, id := range []string{"release-a", "release-b"} {
		require.NoError(t, store.RecordReserved(id, 40, now))
	}
	require.NoError(t, store.EnqueueOutcome([]string{"release-a", "release-b"}, nil, 3, "failed early", now))
	require.NoError(t, store.EnqueueOutcome([]string{"release-a", "release-b"}, nil, 0, "failed early", now))
	events, err = store.Events()
	require.NoError(t, err)
	require.Len(t, events, 4)
	assert.Equal(t, OutboxKindRelease, events[2].Kind)
	assert.Equal(t, OutboxKindRelease, events[3].Kind)
	assert.Zero(t, events[2].ChannelID)
	assert.Zero(t, events[3].ChannelID)
}

func TestStoreUpgradesLegacySchemaBindsNodeAndListsUnresolvedReservations(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy.db")
	legacy, err := gorm.Open(sqlite.Open(path), &gorm.Config{})
	require.NoError(t, err)
	for _, statement := range []string{
		"CREATE TABLE `data_node_executions` (`request_id` varchar(64),`reserved_quota` bigint NOT NULL,`actual_quota` bigint,`state` varchar(24) NOT NULL,`created_at` bigint NOT NULL,`updated_at` bigint NOT NULL,PRIMARY KEY (`request_id`))",
		"CREATE INDEX `idx_data_node_executions_state` ON `data_node_executions`(`state`)",
		"CREATE TABLE `data_node_outbox_events` (`id` integer PRIMARY KEY AUTOINCREMENT,`request_id` varchar(64) NOT NULL,`kind` varchar(16) NOT NULL,`state` varchar(16) NOT NULL,`actual_quota` bigint NOT NULL DEFAULT 0,`reason` varchar(128) NOT NULL DEFAULT '',`attempts` integer NOT NULL DEFAULT 0,`next_attempt_at` bigint NOT NULL DEFAULT 0,`last_error` varchar(255) NOT NULL DEFAULT '',`log_json` text NOT NULL DEFAULT '',`created_at` bigint NOT NULL,`updated_at` bigint NOT NULL,`acked_at` bigint NOT NULL DEFAULT 0)",
		"CREATE UNIQUE INDEX `uniq_data_node_outbox_event` ON `data_node_outbox_events`(`request_id`,`kind`)",
		"INSERT INTO `data_node_executions` VALUES ('legacy-open',200,NULL,'reserved',10,10)",
		"INSERT INTO `data_node_executions` VALUES ('legacy-settled',300,NULL,'reserved',10,10)",
		"INSERT INTO `data_node_outbox_events` (`request_id`,`kind`,`state`,`actual_quota`,`next_attempt_at`,`created_at`,`updated_at`) VALUES ('legacy-settled','settle','pending',250,100,10,10)",
	} {
		require.NoError(t, legacy.Exec(statement).Error)
	}
	require.NoError(t, closeGormDB(legacy))
	require.NoError(t, os.Chmod(path, 0o644))

	store, err := OpenStore(path)
	require.NoError(t, err)
	info, err := os.Stat(path)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
	assert.True(t, store.DB().Migrator().HasColumn(&DataNodeExecution{}, "reserve_json"))
	assert.True(t, store.DB().Migrator().HasColumn(&DataNodeOutboxEvent{}, "channel_id"))
	unresolved, err := store.UnresolvedReservations()
	require.NoError(t, err)
	require.Len(t, unresolved, 1)
	assert.Equal(t, "legacy-open", unresolved[0].RequestID)
	assert.Equal(t, int64(200), unresolved[0].ReservedQuota)
	require.NoError(t, store.BindNode("node-a"))
	assert.ErrorIs(t, store.BindNode("node-b"), ErrStoreNodeMismatch)
	require.NoError(t, store.Close())

	store, err = OpenStore(path)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, store.Close()) })
	require.NoError(t, store.BindNode("node-a"))
	unresolved, err = store.UnresolvedReservations()
	require.NoError(t, err)
	require.Len(t, unresolved, 1)
	events, err := store.Events()
	require.NoError(t, err)
	require.Len(t, events, 1)
	assert.Equal(t, OutboxKindSettle, events[0].Kind)
	assert.Equal(t, int64(250), events[0].ActualQuota)
	assert.Zero(t, events[0].ChannelID)

	secret := []byte(strings.Repeat("b", 32))
	var calls int
	var mu sync.Mutex
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		calls++
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(server.Close)
	client, err := NewClient(server.URL, "node-b", secret, &http.Client{Timeout: time.Second})
	require.NoError(t, err)
	ledger := NewLedger(client, store)
	req := nodebilling.ReserveRequest{
		RequestID: "other-node", UserID: 1, TokenID: 1, Model: "gpt-4o-mini", Group: "default",
		EstimatedQuota: 1, PriceVersion: "price-v1",
	}
	_, err = ledger.Reserve(context.Background(), req)
	assert.ErrorIs(t, err, ErrStoreNodeMismatch)
	_, err = ledger.UnresolvedReservations()
	assert.ErrorIs(t, err, ErrStoreNodeMismatch)
	mu.Lock()
	assert.Zero(t, calls, "a mismatched node must not reach its control plane")
	mu.Unlock()

	settled := int64(180)
	require.NoError(t, store.EnqueueOutcome([]string{"legacy-open"}, &settled, 0, "", 20))
	execution, err := store.Execution("legacy-open")
	require.NoError(t, err)
	assert.Equal(t, ExecutionSettlePending, execution.State)
}

func TestStartFromEnvRequiresDurableStoreAndBindsNodeIdentity(t *testing.T) {
	t.Setenv("DATA_NODE_CONTROL_URL", "https://control.example.com")
	t.Setenv("DATA_NODE_ID", "node-a")
	t.Setenv("DATA_NODE_SECRET", strings.Repeat("s", 32))
	t.Setenv("DATA_NODE_STORE_PATH", ":memory:")
	runtime, err := StartFromEnv()
	assert.Error(t, err)
	assert.Nil(t, runtime)
	t.Setenv("DATA_NODE_STORE_PATH", "file:test.db?mode=memory")
	runtime, err = StartFromEnv()
	assert.Error(t, err)
	assert.Nil(t, runtime)

	dir := filepath.Join(t.TempDir(), "nested")
	path := filepath.Join(dir, "runtime.db")
	t.Setenv("DATA_NODE_STORE_PATH", path)
	runtime, err = StartFromEnv()
	require.NoError(t, err)
	require.NotNil(t, runtime)
	require.NotNil(t, runtime.Store)
	require.NotNil(t, runtime.Ledger)
	require.NotNil(t, runtime.sender)
	require.NotNil(t, runtime.sender.Client)
	require.NoError(t, runtime.Close())
	info, err := os.Stat(path)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
	dirInfo, err := os.Stat(dir)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o700), dirInfo.Mode().Perm())

	t.Setenv("DATA_NODE_ID", "node-b")
	runtime, err = StartFromEnv()
	assert.ErrorIs(t, err, ErrStoreNodeMismatch)
	assert.Nil(t, runtime)

	_, err = OpenStore("relative?mode=memory")
	assert.Error(t, err)
}

func TestSupplementaryReleaseWaitsForPrimaryAckAndStaysBlockedWhenDead(t *testing.T) {
	store, err := OpenStore(filepath.Join(t.TempDir(), "order.db"))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, store.Close()) })
	require.NoError(t, store.BindNode("node-a"))
	require.NoError(t, store.BindNode("node-a"))
	assert.ErrorIs(t, store.BindNode("node-b"), ErrStoreNodeMismatch)

	now := int64(1_800_000_500)
	for _, id := range []string{"p-ok", "e-ok", "p-dead", "e-dead"} {
		require.NoError(t, store.RecordReserved(id, 50, now))
	}
	actual := int64(80)
	require.NoError(t, store.EnqueueOutcome([]string{"p-ok", "e-ok"}, &actual, 1, "covered", now))
	require.NoError(t, store.EnqueueOutcome([]string{"p-dead", "e-dead"}, &actual, 1, "covered", now))

	due, err := store.pendingEvents(now, 10, true)
	require.NoError(t, err)
	require.Len(t, due, 2)
	assert.Equal(t, []string{"p-ok", "p-dead"}, []string{due[0].RequestID, due[1].RequestID})

	require.NoError(t, store.MarkAcked(due[0].Id, now+1))
	require.NoError(t, store.MarkDead(due[1].Id, "permanent", now+1))

	due, err = store.PendingEvents(now+1, 10)
	require.NoError(t, err)
	require.Len(t, due, 1)
	assert.Equal(t, "e-ok", due[0].RequestID)
}
