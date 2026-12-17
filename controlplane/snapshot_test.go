package controlplane

import (
	"bytes"
	"encoding/json"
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

func TestSnapshotEndpointIsScopedSignedAndConditional(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.Token{}, &model.Channel{}, &model.Ability{}, &model.UserSubscription{}, &model.DataNodeReservation{}, &model.DataNodeBillingEntry{}, &model.DataNodeLogReceipt{}))
	oldDB := model.DB
	model.DB = db
	oldRedis := common.RedisEnabled
	common.RedisEnabled = false
	ratio_setting.InitRatioSettings()
	t.Cleanup(func() {
		model.DB = oldDB
		common.RedisEnabled = oldRedis
		require.NoError(t, sqlDB.Close())
	})

	user := model.User{Username: "scoped-user", AffCode: "scoped-aff", Status: common.UserStatusEnabled, Group: "default", Quota: 1000, AuthVersion: 1}
	require.NoError(t, db.Create(&user).Error)
	token := model.Token{UserId: user.Id, Key: "snapshot-token-key", Name: "snapshot-token", Status: common.TokenStatusEnabled, RemainQuota: 600, ExpiredTime: -1}
	require.NoError(t, db.Create(&token).Error)
	other := model.User{Username: "other-user", AffCode: "other-aff", Status: common.UserStatusEnabled, Group: "default", Quota: 1000, AuthVersion: 1}
	require.NoError(t, db.Create(&other).Error)
	require.NoError(t, db.Create(&model.Token{UserId: other.Id, Key: "other-token-key", Name: "other-token", Status: common.TokenStatusEnabled, RemainQuota: 600, ExpiredTime: -1}).Error)
	channel := model.Channel{Name: "scoped-channel", Key: "upstream-secret", Status: 1, Models: "gpt-4o-mini", Group: "default"}
	require.NoError(t, db.Create(&channel).Error)
	require.NoError(t, db.Create(&model.Ability{Group: "default", Model: "gpt-4o-mini", ChannelId: channel.Id, Enabled: true}).Error)
	hidden := model.Channel{Name: "hidden-channel", Key: "hidden-secret", Status: 1, Models: "gpt-4o-mini", Group: "default"}
	require.NoError(t, db.Create(&hidden).Error)
	require.NoError(t, db.Create(&model.Ability{Group: "default", Model: "gpt-4o-mini", ChannelId: hidden.Id, Enabled: true}).Error)

	secret := []byte(strings.Repeat("n", 32))
	handler, err := NewHandler(map[string][]byte{"node-a": secret}, map[string]NodeScope{
		"node-a": {UserIDs: []int{user.Id}, ChannelIDs: []int{channel.Id}},
	})
	require.NoError(t, err)
	now := time.Unix(1_800_000_000, 0)
	handler.now = func() time.Time { return now }

	send := func(req nodebilling.SnapshotRequest) (int, nodebilling.SnapshotResponse, *httptest.ResponseRecorder) {
		t.Helper()
		body, err := common.Marshal(req)
		require.NoError(t, err)
		ts := strconv.FormatInt(now.Unix(), 10)
		httpReq := httptest.NewRequest(http.MethodPost, nodebilling.SnapshotPath, bytes.NewReader(body))
		httpReq.Header.Set("Content-Type", "application/json")
		httpReq.Header.Set(nodebilling.HeaderNodeID, "node-a")
		httpReq.Header.Set(nodebilling.HeaderTimestamp, ts)
		httpReq.Header.Set(nodebilling.HeaderSignature, nodebilling.SignRequest(secret, "node-a", ts, http.MethodPost, nodebilling.SnapshotPath, body))
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httpReq)
		var envelope nodebilling.SnapshotResponse
		if rec.Body.Len() > 0 && rec.Code == http.StatusOK {
			require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &envelope))
		}
		return rec.Code, envelope, rec
	}

	code, response, rec := send(nodebilling.SnapshotRequest{Nonce: "nonce-1"})
	require.Equal(t, http.StatusOK, code)
	require.NotNil(t, response.Snapshot)
	fingerprint := rec.Header().Get(nodebilling.HeaderFingerprint)
	assert.Equal(t, response.Fingerprint, fingerprint)
	assert.True(t, nodebilling.VerifySnapshotResponse(secret, "node-a", "nonce-1", fingerprint, code, rec.Body.Bytes(), rec.Header().Get(nodebilling.HeaderSnapshotSig)))

	snap := response.Snapshot
	assert.Len(t, snap.Users, 1)
	assert.Equal(t, "scoped-user", snap.Users[0].Username)
	require.Len(t, snap.Tokens, 1)
	assert.Equal(t, nodebilling.TokenLookup(secret, "node-a", "snapshot-token-key"), snap.Tokens[0].Lookup)
	assert.NotContains(t, string(rec.Body.Bytes()), "snapshot-token-key")
	assert.NotContains(t, string(rec.Body.Bytes()), "password")
	require.Len(t, snap.Channels, 1)
	assert.Equal(t, "scoped-channel", snap.Channels[0].Name)
	assert.NotContains(t, string(rec.Body.Bytes()), "hidden-secret")
	for _, ability := range snap.Abilities {
		assert.Equal(t, channel.Id, ability.ChannelID)
	}

	code, response, rec = send(nodebilling.SnapshotRequest{Nonce: "nonce-2", Fingerprint: fingerprint})
	require.Equal(t, http.StatusOK, code)
	assert.True(t, response.NotModified)
	assert.Nil(t, response.Snapshot)
	assert.Equal(t, fingerprint, response.Fingerprint)
	assert.True(t, nodebilling.VerifySnapshotResponse(secret, "node-a", "nonce-2", fingerprint, code, rec.Body.Bytes(), rec.Header().Get(nodebilling.HeaderSnapshotSig)))

	// A node without scopes for the other user cannot reserve its token.
	reserveBody, err := common.Marshal(nodebilling.ReserveRequest{
		RequestID: "scope-req", UserID: other.Id, TokenID: 2, Model: "gpt-4o-mini",
		Group: "default", EstimatedQuota: 10, PriceVersion: "price-v1",
	})
	require.NoError(t, err)
	ts := strconv.FormatInt(now.Unix(), 10)
	r := httptest.NewRequest(http.MethodPost, reservePath, bytes.NewReader(reserveBody))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set(nodebilling.HeaderNodeID, "node-a")
	r.Header.Set(nodebilling.HeaderTimestamp, ts)
	r.Header.Set(nodebilling.HeaderSignature, nodebilling.SignRequest(secret, "node-a", ts, http.MethodPost, reservePath, reserveBody))
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, r)
	assert.Equal(t, http.StatusForbidden, rec.Code)
	var errResp nodebilling.Response
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &errResp))
	require.NotNil(t, errResp.Error)
	assert.Equal(t, nodebilling.CodeAccountUnavailable, errResp.Error.Code)

	// A scoped production node must present the control plane's current
	// pricing version; an old snapshot is refused without reserving quota.
	sendReserve := func(requestID, priceVersion string, estimated int64) (int, nodebilling.Response) {
		req := nodebilling.ReserveRequest{
			RequestID: requestID, UserID: user.Id, TokenID: token.Id, Model: "gpt-4o-mini",
			Group: "default", EstimatedQuota: estimated, PriceVersion: priceVersion,
		}
		req.TokenProof = req.Proof(token.Key)
		body, err := common.Marshal(req)
		require.NoError(t, err)
		ts := strconv.FormatInt(now.Unix(), 10)
		httpReq := httptest.NewRequest(http.MethodPost, reservePath, bytes.NewReader(body))
		httpReq.Header.Set("Content-Type", "application/json")
		httpReq.Header.Set(nodebilling.HeaderNodeID, "node-a")
		httpReq.Header.Set(nodebilling.HeaderTimestamp, ts)
		httpReq.Header.Set(nodebilling.HeaderSignature, nodebilling.SignRequest(secret, "node-a", ts, http.MethodPost, reservePath, body))
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httpReq)
		var resp nodebilling.Response
		require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &resp))
		return rec.Code, resp
	}
	code, resp := sendReserve("scope-req-stale", "old-price", 10)
	assert.Equal(t, http.StatusConflict, code)
	require.NotNil(t, resp.Error)
	assert.Equal(t, nodebilling.CodeSnapshotStale, resp.Error.Code)

	currentVersion := nodebilling.PriceVersion(model.DataNodeOptions(), constant.CountToken)
	code, resp = sendReserve("scope-req-current", currentVersion, 10)
	require.Equal(t, http.StatusOK, code, "%+v", resp.Error)
	require.NotNil(t, resp.Reservation)
	assert.Equal(t, nodebilling.ReservationReserved, resp.Reservation.Status)
}

func TestReservationTTLFromEnvValidation(t *testing.T) {
	t.Setenv("DATA_NODE_RESERVATION_TTL_SECONDS", "")
	ttl, err := reservationTTLFromEnv()
	require.NoError(t, err)
	assert.Equal(t, int64(defaultReservationTTLSeconds), ttl)
	for _, invalid := range []string{"abc", "299", "604801", "-1"} {
		t.Setenv("DATA_NODE_RESERVATION_TTL_SECONDS", invalid)
		_, err = reservationTTLFromEnv()
		assert.Error(t, err, invalid)
	}
	t.Setenv("DATA_NODE_RESERVATION_TTL_SECONDS", "600")
	ttl, err = reservationTTLFromEnv()
	require.NoError(t, err)
	assert.Equal(t, int64(600), ttl)
}
