package controlplane

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/nodebilling"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

var testSecret = strings.Repeat("a", 32)

type controlFixture struct {
	t        *testing.T
	db       *gorm.DB
	handler  *Handler
	user     model.User
	token    model.Token
	channel  model.Channel
	nodeID   string
	secret   []byte
	now      time.Time
	requestN int
}

func newControlFixture(t *testing.T) *controlFixture {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	require.NoError(t, db.AutoMigrate(
		&model.User{}, &model.Token{}, &model.UserSubscription{}, &model.Channel{},
		&model.DataNodeReservation{}, &model.DataNodeBillingEntry{}, &model.Log{}, &model.DataNodeLogReceipt{},
	))
	oldConsume, oldExport := common.LogConsumeEnabled, common.DataExportEnabled
	common.LogConsumeEnabled, common.DataExportEnabled = true, false
	t.Cleanup(func() { common.LogConsumeEnabled, common.DataExportEnabled = oldConsume, oldExport })
	oldDB := model.DB
	model.DB = db
	oldLogDB := model.LOG_DB
	model.LOG_DB = db
	oldRedis := common.RedisEnabled
	common.RedisEnabled = false
	ratio_setting.InitRatioSettings()
	t.Cleanup(func() {
		model.DB = oldDB
		model.LOG_DB = oldLogDB
		common.RedisEnabled = oldRedis
		require.NoError(t, sqlDB.Close())
	})
	f := &controlFixture{
		t: t, db: db, nodeID: "node-a", secret: []byte(testSecret),
		now: time.Unix(1_800_000_000, 0), requestN: 0,
	}
	f.handler, err = NewHandler(map[string][]byte{f.nodeID: f.secret})
	require.NoError(t, err)
	f.handler.now = func() time.Time { return f.now }
	f.user = model.User{
		Username: "node-user", AffCode: "node-aff", Status: common.UserStatusEnabled,
		Group: "default", Quota: 1000, UsedQuota: 0, RequestCount: 0, AuthVersion: 1,
	}
	require.NoError(t, db.Create(&f.user).Error)
	f.token = model.Token{
		UserId: f.user.Id, Key: "node-token-key", Name: "node-token", Status: common.TokenStatusEnabled,
		RemainQuota: 600, UsedQuota: 50, ExpiredTime: -1, UnlimitedQuota: false,
	}
	require.NoError(t, db.Create(&f.token).Error)
	f.channel = model.Channel{Name: "node-channel", Key: "node-channel-key"}
	require.NoError(t, db.Create(&f.channel).Error)
	return f
}

func (f *controlFixture) reserveRequest() nodebilling.ReserveRequest {
	f.requestN++
	req := nodebilling.ReserveRequest{
		RequestID: "req-" + strconv.Itoa(f.requestN), UserID: f.user.Id, TokenID: f.token.Id,
		Model: "gpt-4o-mini", Group: "default", EstimatedQuota: 300, PriceVersion: "price-v1",
	}
	req.TokenProof = req.Proof(f.token.Key)
	return req
}

func (f *controlFixture) send(path string, payload any) (int, nodebilling.Response) {
	f.t.Helper()
	if req, ok := payload.(nodebilling.ReserveRequest); ok {
		req.TokenProof = req.Proof(f.token.Key)
		payload = req
	}
	body, err := common.Marshal(payload)
	require.NoError(f.t, err)
	timestamp := strconv.FormatInt(f.now.Unix(), 10)
	signature := nodebilling.SignRequest(f.secret, f.nodeID, timestamp, http.MethodPost, path, body)
	req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(nodebilling.HeaderNodeID, f.nodeID)
	req.Header.Set(nodebilling.HeaderTimestamp, timestamp)
	req.Header.Set(nodebilling.HeaderSignature, signature)
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	var response nodebilling.Response
	if rec.Body.Len() > 0 {
		require.NoError(f.t, common.Unmarshal(rec.Body.Bytes(), &response), rec.Body.String())
	}
	return rec.Code, response
}

func (f *controlFixture) balances() (userQuota, userUsed, userRequests, tokenRemain, tokenUsed int64) {
	f.t.Helper()
	var user model.User
	var token model.Token
	require.NoError(f.t, f.db.First(&user, f.user.Id).Error)
	require.NoError(f.t, f.db.First(&token, f.token.Id).Error)
	return int64(user.Quota), int64(user.UsedQuota), int64(user.RequestCount), int64(token.RemainQuota), int64(token.UsedQuota)
}

func (f *controlFixture) ledger() []model.DataNodeBillingEntry {
	f.t.Helper()
	var entries []model.DataNodeBillingEntry
	require.NoError(f.t, f.db.Order("id").Find(&entries).Error)
	return entries
}

func TestStartFromEnvRequiresLoopbackAndStrongSecrets(t *testing.T) {
	t.Setenv("CONTROL_INTERNAL_LISTEN", "")
	t.Setenv("DATA_NODE_SECRETS", "")
	server, err := StartFromEnv()
	require.NoError(t, err)
	assert.Nil(t, server)

	t.Setenv("CONTROL_INTERNAL_LISTEN", "0.0.0.0:19090")
	t.Setenv("DATA_NODE_SECRETS", `{"node-a":"`+testSecret+`"}`)
	_, err = StartFromEnv()
	assert.Error(t, err)

	t.Setenv("CONTROL_INTERNAL_LISTEN", "127.0.0.1:0")
	t.Setenv("DATA_NODE_SECRETS", `{"node-a":"short"}`)
	_, err = StartFromEnv()
	assert.Error(t, err)

	t.Setenv("DATA_NODE_SECRETS", `{"node-a":"`+testSecret+`"}`)
	// Only statistics are batched. Holds always see committed balances.
	t.Setenv("BATCH_UPDATE_ENABLED", "true")
	t.Setenv("DATA_NODE_SCOPES", "")
	_, err = StartFromEnv()
	require.ErrorContains(t, err, "DATA_NODE_SCOPES")
	t.Setenv("DATA_NODE_SCOPES", `{"node-a":{"user_ids":[1],"channel_ids":[3]}}`)
	server, err = StartFromEnv()
	require.NoError(t, err)
	require.NotNil(t, server)
	assert.True(t, strings.HasPrefix(server.Addr(), "127.0.0.1:"))
	require.NoError(t, server.Shutdown(context.Background()))
}

func TestControlRejectsUnsignedAndInvalidRequests(t *testing.T) {
	f := newControlFixture(t)
	path := reservePath
	req := f.reserveRequest()
	body, err := common.Marshal(req)
	require.NoError(t, err)

	makeRequest := func(node, timestamp, signature, contentType string, body []byte) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(body))
		r.Header.Set("Content-Type", contentType)
		r.Header.Set(nodebilling.HeaderNodeID, node)
		r.Header.Set(nodebilling.HeaderTimestamp, timestamp)
		r.Header.Set(nodebilling.HeaderSignature, signature)
		rec := httptest.NewRecorder()
		f.handler.ServeHTTP(rec, r)
		return rec
	}
	ts := strconv.FormatInt(f.now.Unix(), 10)
	sig := nodebilling.SignRequest(f.secret, f.nodeID, ts, http.MethodPost, path, body)

	assert.Equal(t, http.StatusUnauthorized, makeRequest("unknown", ts, sig, "application/json", body).Code)
	assert.Equal(t, http.StatusUnauthorized, makeRequest(f.nodeID, ts, "v1=bad", "application/json", body).Code)
	stale := strconv.FormatInt(f.now.Add(-nodebilling.MaxClockSkew-time.Second).Unix(), 10)
	assert.Equal(t, http.StatusUnauthorized, makeRequest(f.nodeID, stale, nodebilling.SignRequest(f.secret, f.nodeID, stale, http.MethodPost, path, body), "application/json", body).Code)
	assert.Equal(t, http.StatusUnsupportedMediaType, makeRequest(f.nodeID, ts, sig, "text/plain", body).Code)

	unknown := httptest.NewRequest(http.MethodPost, "/unknown", bytes.NewReader(body))
	unknown.Header.Set("Content-Type", "application/json")
	unknown.Header.Set(nodebilling.HeaderNodeID, f.nodeID)
	unknown.Header.Set(nodebilling.HeaderTimestamp, ts)
	unknown.Header.Set(nodebilling.HeaderSignature, nodebilling.SignRequest(f.secret, f.nodeID, ts, http.MethodPost, "/unknown", body))
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, unknown)
	assert.Equal(t, http.StatusNotFound, rec.Code)

	userQuota, _, _, tokenRemain, _ := f.balances()
	assert.Equal(t, int64(1000), userQuota)
	assert.Equal(t, int64(600), tokenRemain)
	assert.Empty(t, f.ledger())
}

func TestReserveIsIdempotentAndSettleReconcilesWalletAndToken(t *testing.T) {
	f := newControlFixture(t)
	req := f.reserveRequest()
	status, resp := f.send(reservePath, req)
	require.Equal(t, http.StatusOK, status)
	require.NotNil(t, resp.Reservation)
	assert.Equal(t, nodebilling.ReservationReserved, resp.Reservation.Status)
	assert.Equal(t, int64(300), resp.Reservation.ReservedQuota)
	assert.Equal(t, "price-v1", resp.Reservation.PriceVersion)
	userQuota, userUsed, userRequests, tokenRemain, tokenUsed := f.balances()
	assert.Equal(t, int64(700), userQuota)
	assert.Equal(t, int64(0), userUsed)
	assert.Equal(t, int64(0), userRequests)
	assert.Equal(t, int64(300), tokenRemain)
	assert.Equal(t, int64(350), tokenUsed)
	entries := f.ledger()
	require.Len(t, entries, 1)
	assert.Equal(t, "reserve", entries[0].Kind)
	assert.Equal(t, int64(-300), entries[0].DeltaQuota)
	assert.Equal(t, int64(700), entries[0].UserBalanceAfter)
	assert.Equal(t, int64(300), entries[0].TokenBalanceAfter)

	// A retried reserve returns the same hold without charging twice.
	status, resp = f.send(reservePath, req)
	require.Equal(t, http.StatusOK, status)
	assert.Equal(t, nodebilling.ReservationReserved, resp.Reservation.Status)
	userQuota, _, _, tokenRemain, tokenUsed = f.balances()
	assert.Equal(t, int64(700), userQuota)
	assert.Equal(t, int64(300), tokenRemain)
	assert.Equal(t, int64(350), tokenUsed)
	assert.Len(t, f.ledger(), 1)

	// Reusing the id with different terms is a conflict.
	conflict := req
	conflict.EstimatedQuota = 301
	conflict.TokenProof = conflict.Proof(f.token.Key)
	status, _ = f.send(reservePath, conflict)
	assert.Equal(t, http.StatusConflict, status)
	assert.Len(t, f.ledger(), 1)

	// Settlement below the hold refunds the difference and records usage once.
	// The consume log travels with it and is stored under the relay request ID.
	settle := nodebilling.SettleRequest{RequestID: req.RequestID, ActualQuota: 250, ChannelID: f.channel.Id, Log: &nodebilling.ConsumeLog{
		Username: "node-user", CreatedAt: f.now.Unix(), Content: "[]", TokenName: "node-token",
		ModelName: "gpt-4o-mini", PromptTokens: 12, CompletionTokens: 7, ChannelId: f.channel.Id, Group: "default",
		RequestId: "relay-req-1",
	}}
	status, resp = f.send(settlePath, settle)
	require.Equal(t, http.StatusOK, status)
	require.NotNil(t, resp.Reservation)
	assert.Equal(t, nodebilling.ReservationSettled, resp.Reservation.Status)
	require.NotNil(t, resp.Reservation.ActualQuota)
	assert.Equal(t, int64(250), *resp.Reservation.ActualQuota)
	var consumeLog model.Log
	require.NoError(t, f.db.Where("request_id = ?", "relay-req-1").First(&consumeLog).Error)
	assert.Equal(t, 250, consumeLog.Quota)
	assert.Equal(t, f.user.Id, consumeLog.UserId)
	assert.Equal(t, f.token.Id, consumeLog.TokenId)
	assert.Equal(t, 12, consumeLog.PromptTokens)
	assert.Equal(t, model.LogTypeConsume, consumeLog.Type)
	userQuota, userUsed, userRequests, tokenRemain, tokenUsed = f.balances()
	assert.Equal(t, int64(750), userQuota)
	assert.Equal(t, int64(250), userUsed)
	assert.Equal(t, int64(1), userRequests)
	assert.Equal(t, int64(350), tokenRemain)
	assert.Equal(t, int64(300), tokenUsed)
	entries = f.ledger()
	require.Len(t, entries, 2)
	assert.Equal(t, "settle", entries[1].Kind)
	assert.Equal(t, int64(50), entries[1].DeltaQuota)
	assert.Equal(t, int64(750), entries[1].UserBalanceAfter)
	assert.Equal(t, int64(350), entries[1].TokenBalanceAfter)
	assert.Equal(t, int64(-250), entries[0].DeltaQuota+entries[1].DeltaQuota)
	var channel model.Channel
	require.NoError(t, f.db.First(&channel, f.channel.Id).Error)
	assert.Equal(t, int64(250), channel.UsedQuota)

	status, _ = f.send(settlePath, settle)
	require.Equal(t, http.StatusOK, status)
	userQuota, userUsed, userRequests, tokenRemain, tokenUsed = f.balances()
	assert.Equal(t, int64(750), userQuota)
	assert.Equal(t, int64(250), userUsed)
	assert.Equal(t, int64(1), userRequests)
	assert.Equal(t, int64(350), tokenRemain)
	assert.Equal(t, int64(300), tokenUsed)
	assert.Len(t, f.ledger(), 2)
	var logCount int64
	require.NoError(t, f.db.Model(&model.Log{}).Where("request_id = ?", "relay-req-1").Count(&logCount).Error)
	assert.Equal(t, int64(1), logCount)

	// A retry carrying a different log payload neither replaces the stored
	// log nor updates channel usage again.
	alternate := nodebilling.SettleRequest{RequestID: req.RequestID, ActualQuota: 250, Log: &nodebilling.ConsumeLog{
		Username: "other-user", CreatedAt: f.now.Unix() + 10, Content: "changed", TokenName: "other-token",
		ModelName: "gpt-4o-mini", PromptTokens: 99, CompletionTokens: 1, ChannelId: f.channel.Id, Group: "default",
		RequestId: "relay-req-alternate",
	}}
	status, _ = f.send(settlePath, alternate)
	require.Equal(t, http.StatusOK, status)
	require.NoError(t, f.db.Where("request_id = ?", "relay-req-1").First(&consumeLog).Error)
	assert.Equal(t, 12, consumeLog.PromptTokens)
	assert.Equal(t, "[]", consumeLog.Content)
	require.NoError(t, f.db.Model(&model.Log{}).Where("request_id = ?", "relay-req-alternate").Count(&logCount).Error)
	assert.Zero(t, logCount)
	require.NoError(t, f.db.First(&channel, f.channel.Id).Error)
	assert.Equal(t, int64(250), channel.UsedQuota)
	require.NoError(t, f.db.Model(&model.DataNodeLogReceipt{}).Count(&logCount).Error)
	assert.Equal(t, int64(1), logCount)

	// A hold that already settled must not authorize another dispatch.
	status, resp = f.send(reservePath, req)
	assert.Equal(t, http.StatusConflict, status)
	require.NotNil(t, resp.Error)
	assert.Equal(t, "reservation_state_invalid", resp.Error.Code)
	assert.Len(t, f.ledger(), 2)

	status, _ = f.send(settlePath, nodebilling.SettleRequest{RequestID: req.RequestID, ActualQuota: 251})
	assert.Equal(t, http.StatusConflict, status)
	status, _ = f.send(releasePath, nodebilling.ReleaseRequest{RequestID: req.RequestID, Reason: "too late"})
	assert.Equal(t, http.StatusConflict, status)
}

func TestSettleRetriesConsumeLogWithoutRecharging(t *testing.T) {
	f := newControlFixture(t)
	req := f.reserveRequest()
	status, _ := f.send(reservePath, req)
	require.Equal(t, http.StatusOK, status)
	settle := nodebilling.SettleRequest{RequestID: req.RequestID, ActualQuota: 250, ChannelID: f.channel.Id, Log: &nodebilling.ConsumeLog{
		Username: "node-user", CreatedAt: f.now.Unix(), Content: "log content", TokenName: "node-token",
		ModelName: "gpt-4o-mini", PromptTokens: 12, CompletionTokens: 7, ChannelId: f.channel.Id, Group: "default",
		RequestId: "relay-req-retry",
	}}
	failLogs := true
	callbackName := "test:controlplane_fail_log_insert"
	require.NoError(t, f.db.Callback().Create().Before("gorm:create").Register(callbackName, func(tx *gorm.DB) {
		if failLogs && tx.Statement.Table == "logs" {
			_ = tx.AddError(errors.New("injected log failure"))
		}
	}))
	t.Cleanup(func() { _ = f.db.Callback().Create().Remove(callbackName) })

	status, resp := f.send(settlePath, settle)
	assert.Equal(t, http.StatusInternalServerError, status)
	require.NotNil(t, resp.Error)
	userQuota, userUsed, userRequests, tokenRemain, tokenUsed := f.balances()
	assert.Equal(t, int64(750), userQuota)
	assert.Equal(t, int64(250), userUsed)
	assert.Equal(t, int64(1), userRequests)
	assert.Equal(t, int64(350), tokenRemain)
	assert.Equal(t, int64(300), tokenUsed)
	var channel model.Channel
	require.NoError(t, f.db.First(&channel, f.channel.Id).Error)
	assert.Equal(t, int64(250), channel.UsedQuota)
	var count int64
	require.NoError(t, f.db.Model(&model.Log{}).Count(&count).Error)
	assert.Zero(t, count)
	require.NoError(t, f.db.Model(&model.DataNodeLogReceipt{}).Count(&count).Error)
	assert.Zero(t, count)

	failLogs = false
	for range 2 {
		status, resp = f.send(settlePath, settle)
		require.Equal(t, http.StatusOK, status)
		require.NotNil(t, resp.Reservation)
		assert.Equal(t, nodebilling.ReservationSettled, resp.Reservation.Status)
	}
	userQuota, userUsed, userRequests, tokenRemain, tokenUsed = f.balances()
	assert.Equal(t, int64(750), userQuota)
	assert.Equal(t, int64(250), userUsed)
	assert.Equal(t, int64(1), userRequests)
	assert.Equal(t, int64(350), tokenRemain)
	assert.Equal(t, int64(300), tokenUsed)
	require.NoError(t, f.db.First(&channel, f.channel.Id).Error)
	assert.Equal(t, int64(250), channel.UsedQuota)
	var storedLog model.Log
	require.NoError(t, f.db.Where("request_id = ?", "relay-req-retry").First(&storedLog).Error)
	assert.Equal(t, "log content", storedLog.Content)
	assert.Equal(t, 250, storedLog.Quota)
	require.NoError(t, f.db.Model(&model.Log{}).Count(&count).Error)
	assert.Equal(t, int64(1), count)
	require.NoError(t, f.db.Model(&model.DataNodeLogReceipt{}).Count(&count).Error)
	assert.Equal(t, int64(1), count)
}

func TestSettleOverrunAndReleaseLifecycle(t *testing.T) {
	f := newControlFixture(t)
	overrun := f.reserveRequest()
	status, _ := f.send(reservePath, overrun)
	require.Equal(t, http.StatusOK, status)
	status, resp := f.send(settlePath, nodebilling.SettleRequest{RequestID: overrun.RequestID, ActualQuota: 500})
	require.Equal(t, http.StatusOK, status)
	require.NotNil(t, resp.Reservation.ActualQuota)
	assert.Equal(t, int64(500), *resp.Reservation.ActualQuota)
	userQuota, userUsed, userRequests, tokenRemain, tokenUsed := f.balances()
	assert.Equal(t, int64(500), userQuota)
	assert.Equal(t, int64(500), userUsed)
	assert.Equal(t, int64(1), userRequests)
	assert.Equal(t, int64(100), tokenRemain)
	assert.Equal(t, int64(550), tokenUsed)

	released := f.reserveRequest()
	released.EstimatedQuota = 100
	released.TokenProof = released.Proof(f.token.Key)
	status, _ = f.send(reservePath, released)
	require.Equal(t, http.StatusOK, status)
	userQuota, _, _, tokenRemain, tokenUsed = f.balances()
	assert.Equal(t, int64(400), userQuota)
	assert.Equal(t, int64(0), tokenRemain)
	assert.Equal(t, int64(650), tokenUsed)

	release := nodebilling.ReleaseRequest{RequestID: released.RequestID, Reason: "upstream not attempted"}
	status, resp = f.send(releasePath, release)
	require.Equal(t, http.StatusOK, status)
	require.NotNil(t, resp.Reservation)
	assert.Equal(t, nodebilling.ReservationReleased, resp.Reservation.Status)
	assert.Equal(t, "upstream not attempted", resp.Reservation.ReleaseReason)
	userQuota, userUsed, userRequests, tokenRemain, tokenUsed = f.balances()
	assert.Equal(t, int64(500), userQuota)
	assert.Equal(t, int64(500), userUsed)
	assert.Equal(t, int64(1), userRequests)
	assert.Equal(t, int64(100), tokenRemain)
	assert.Equal(t, int64(550), tokenUsed)

	// A released hold is final as well: the request ID cannot be reused.
	status, resp = f.send(reservePath, released)
	assert.Equal(t, http.StatusConflict, status)
	require.NotNil(t, resp.Error)
	assert.Equal(t, "reservation_state_invalid", resp.Error.Code)

	before := len(f.ledger())
	status, _ = f.send(releasePath, release)
	require.Equal(t, http.StatusOK, status)
	assert.Len(t, f.ledger(), before)
	status, _ = f.send(settlePath, nodebilling.SettleRequest{RequestID: released.RequestID, ActualQuota: 10})
	assert.Equal(t, http.StatusConflict, status)
	status, _ = f.send(settlePath, nodebilling.SettleRequest{RequestID: "missing", ActualQuota: 10})
	assert.Equal(t, http.StatusNotFound, status)
}

// A user or token removed after the hold leaves nothing to charge or refund.
// The outcome is reported with the principal's own code so the data node can
// dead-letter it for reconciliation instead of retrying a generic failure.
func TestSettleAndReleaseReportRemovedPrincipal(t *testing.T) {
	f := newControlFixture(t)
	principalRemoved := f.reserveRequest()
	status, _ := f.send(reservePath, principalRemoved)
	require.Equal(t, http.StatusOK, status)
	tokenRemoved := f.reserveRequest()
	status, _ = f.send(reservePath, tokenRemoved)
	require.Equal(t, http.StatusOK, status)

	require.NoError(t, f.db.Unscoped().Where("id = ?", f.token.Id).Delete(&model.Token{}).Error)
	settle := nodebilling.SettleRequest{RequestID: tokenRemoved.RequestID, ActualQuota: 10}
	status, resp := f.send(settlePath, settle)
	assert.Equal(t, http.StatusUnauthorized, status)
	require.NotNil(t, resp.Error)
	assert.Equal(t, "token_unavailable", resp.Error.Code)

	require.NoError(t, f.db.Unscoped().Where("id = ?", f.user.Id).Delete(&model.User{}).Error)
	release := nodebilling.ReleaseRequest{RequestID: principalRemoved.RequestID, Reason: "not dispatched"}
	status, resp = f.send(releasePath, release)
	assert.Equal(t, http.StatusForbidden, status)
	require.NotNil(t, resp.Error)
	assert.Equal(t, "account_unavailable", resp.Error.Code)
	assert.Len(t, f.ledger(), 2)
}

func TestReserveRejectsUnauthorizedPrincipalsWithoutCharging(t *testing.T) {
	tests := []struct {
		name   string
		setup  func(*controlFixture, *nodebilling.ReserveRequest)
		status int
		code   string
	}{
		{"insufficient wallet", func(f *controlFixture, r *nodebilling.ReserveRequest) { r.EstimatedQuota = 1001 }, http.StatusForbidden, "insufficient_quota"},
		{"disabled user", func(f *controlFixture, r *nodebilling.ReserveRequest) {
			require.NoError(f.t, f.db.Model(&model.User{}).Where("id = ?", f.user.Id).Update("status", common.UserStatusDisabled).Error)
		}, http.StatusForbidden, "account_unavailable"},
		{"disabled token", func(f *controlFixture, r *nodebilling.ReserveRequest) {
			require.NoError(f.t, f.db.Model(&model.Token{}).Where("id = ?", f.token.Id).Update("status", common.TokenStatusDisabled).Error)
		}, http.StatusUnauthorized, "token_unavailable"},
		{"expired token", func(f *controlFixture, r *nodebilling.ReserveRequest) {
			require.NoError(f.t, f.db.Model(&model.Token{}).Where("id = ?", f.token.Id).Update("expired_time", common.GetTimestamp()-1).Error)
		}, http.StatusUnauthorized, "token_unavailable"},
		{"wrong owner", func(f *controlFixture, r *nodebilling.ReserveRequest) {
			other := model.User{Username: "other", AffCode: "other-aff", Status: common.UserStatusEnabled, Group: "default", Quota: 1000, AuthVersion: 1}
			require.NoError(f.t, f.db.Create(&other).Error)
			r.UserID = other.Id
		}, http.StatusUnauthorized, "token_unavailable"},
		{"wrong group", func(f *controlFixture, r *nodebilling.ReserveRequest) { r.Group = "vip" }, http.StatusForbidden, "group_not_allowed"},
		{"model not allowed", func(f *controlFixture, r *nodebilling.ReserveRequest) {
			require.NoError(f.t, f.db.Model(&model.Token{}).Where("id = ?", f.token.Id).Updates(map[string]any{
				"model_limits_enabled": true, "model_limits": "claude-sonnet-4",
			}).Error)
		}, http.StatusForbidden, "model_not_allowed"},
		{"finite token quota insufficient", func(f *controlFixture, r *nodebilling.ReserveRequest) {
			require.NoError(f.t, f.db.Model(&model.Token{}).Where("id = ?", f.token.Id).Update("remain_quota", 100).Error)
		}, http.StatusForbidden, "insufficient_quota"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := newControlFixture(t)
			req := f.reserveRequest()
			tc.setup(f, &req)
			req.TokenProof = req.Proof(f.token.Key)
			beforeUser, _, _, beforeRemain, beforeUsed := f.balances()
			status, resp := f.send(reservePath, req)
			assert.Equal(t, tc.status, status)
			require.NotNil(t, resp.Error)
			assert.Equal(t, tc.code, resp.Error.Code)
			afterUser, _, _, afterRemain, afterUsed := f.balances()
			assert.Equal(t, beforeUser, afterUser)
			assert.Equal(t, beforeRemain, afterRemain)
			assert.Equal(t, beforeUsed, afterUsed)
			var reservations, entries int64
			require.NoError(t, f.db.Model(&model.DataNodeReservation{}).Count(&reservations).Error)
			require.NoError(t, f.db.Model(&model.DataNodeBillingEntry{}).Count(&entries).Error)
			assert.Zero(t, reservations)
			assert.Zero(t, entries)
		})
	}
}

func TestReserveAllowsUnlimitedTokenAndRejectsNodeScopeLeak(t *testing.T) {
	f := newControlFixture(t)
	require.NoError(t, f.db.Model(&model.Token{}).Where("id = ?", f.token.Id).Updates(map[string]any{
		"unlimited_quota": true, "remain_quota": -50,
	}).Error)
	req := f.reserveRequest()
	status, _ := f.send(reservePath, req)
	require.Equal(t, http.StatusOK, status)
	userQuota, _, _, remain, used := f.balances()
	assert.Equal(t, int64(700), userQuota)
	assert.Equal(t, int64(-350), remain)
	assert.Equal(t, int64(350), used)

	otherSecret := []byte(strings.Repeat("b", 32))
	otherHandler, err := NewHandler(map[string][]byte{"node-b": otherSecret})
	require.NoError(t, err)
	otherHandler.now = func() time.Time { return f.now }
	body, err := common.Marshal(req)
	require.NoError(t, err)
	ts := strconv.FormatInt(f.now.Unix(), 10)
	httpReq := httptest.NewRequest(http.MethodPost, reservePath, bytes.NewReader(body))
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set(nodebilling.HeaderNodeID, "node-b")
	httpReq.Header.Set(nodebilling.HeaderTimestamp, ts)
	httpReq.Header.Set(nodebilling.HeaderSignature, nodebilling.SignRequest(otherSecret, "node-b", ts, http.MethodPost, reservePath, body))
	rec := httptest.NewRecorder()
	otherHandler.ServeHTTP(rec, httpReq)
	require.Equal(t, http.StatusOK, rec.Code, "request IDs are scoped per node")
	userQuota, _, _, _, _ = f.balances()
	assert.Equal(t, int64(400), userQuota)
}

func TestControlEnforcesChannelScopeAndDeduplicatesErrorLogs(t *testing.T) {
	f := newControlFixture(t)
	scoped, err := NewHandler(
		map[string][]byte{f.nodeID: f.secret},
		map[string]NodeScope{f.nodeID: {UserIDs: []int{f.user.Id}, ChannelIDs: []int{f.channel.Id}}},
	)
	require.NoError(t, err)
	scoped.now = func() time.Time { return f.now }
	f.handler = scoped

	prevErrorLog := constant.ErrorLogEnabled
	constant.ErrorLogEnabled = true
	t.Cleanup(func() { constant.ErrorLogEnabled = prevErrorLog })

	// Settle with an out-of-scope channel (either top-level or inside Log) is rejected.
	status, resp := f.send(settlePath, nodebilling.SettleRequest{RequestID: "req-scope-1", ActualQuota: 10, ChannelID: f.channel.Id + 99})
	assert.Equal(t, http.StatusForbidden, status)
	require.NotNil(t, resp.Error)
	assert.Equal(t, "channel_out_of_scope", resp.Error.Code)

	status, resp = f.send(settlePath, nodebilling.SettleRequest{
		RequestID: "req-scope-2", ActualQuota: 10,
		Log: &nodebilling.ConsumeLog{ChannelId: f.channel.Id + 99, CreatedAt: f.now.Unix(), ModelName: "gpt-4o", Group: "default"},
	})
	assert.Equal(t, http.StatusForbidden, status)
	require.NotNil(t, resp.Error)
	assert.Equal(t, "channel_out_of_scope", resp.Error.Code)

	// ErrorLog rejects UserID == 0 and out-of-scope channels for scoped nodes.
	status, resp = f.send(nodebilling.ErrorLogPath, nodebilling.ErrorLogRequest{
		UserID: 0, ChannelID: f.channel.Id, ModelName: "gpt-4o", Content: "fail", RequestID: "err-0", CreatedAt: f.now.Unix(),
	})
	assert.Equal(t, http.StatusForbidden, status)
	require.NotNil(t, resp.Error)
	assert.Equal(t, nodebilling.CodeAccountUnavailable, resp.Error.Code)

	status, resp = f.send(nodebilling.ErrorLogPath, nodebilling.ErrorLogRequest{
		UserID: f.user.Id, ChannelID: f.channel.Id + 99, ModelName: "gpt-4o", Content: "fail", RequestID: "err-ch", CreatedAt: f.now.Unix(),
	})
	assert.Equal(t, http.StatusForbidden, status)
	require.NotNil(t, resp.Error)
	assert.Equal(t, "channel_out_of_scope", resp.Error.Code)

	// Replaying an identical signed ErrorLog request returns 200 but writes only one log row.
	errReq := nodebilling.ErrorLogRequest{
		UserID: f.user.Id, TokenID: f.token.Id, ChannelID: f.channel.Id,
		ModelName: "gpt-4o", Content: "upstream 500", RequestID: "err-dup", CreatedAt: f.now.Unix(),
	}
	status, _ = f.send(nodebilling.ErrorLogPath, errReq)
	require.Equal(t, http.StatusOK, status)
	status, _ = f.send(nodebilling.ErrorLogPath, errReq)
	require.Equal(t, http.StatusOK, status)
	var count int64
	require.NoError(t, f.db.Model(&model.Log{}).Where("request_id = ?", "err-dup").Count(&count).Error)
	assert.Equal(t, int64(1), count)
}
