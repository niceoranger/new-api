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
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/pkg/nodebilling"
	_ "github.com/QuantumNous/new-api/plugins"
	"github.com/QuantumNous/new-api/setting"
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

	// Changing token RemainQuota must not invalidate the snapshot fingerprint.
	code, response, _ = send(nodebilling.SnapshotRequest{Nonce: "nonce-after-reserve", Fingerprint: fingerprint})
	require.Equal(t, http.StatusOK, code)
	assert.True(t, response.NotModified)

	// Replaying an existing hold must still succeed after pricing changes or
	// the user is removed from scope, instead of returning snapshot_stale/403.
	prevCountToken := constant.CountToken
	constant.CountToken = !prevCountToken
	t.Cleanup(func() { constant.CountToken = prevCountToken })
	code, resp = sendReserve("scope-req-current", currentVersion, 10)
	require.Equal(t, http.StatusOK, code, "replay of existing hold must bypass stale check")
	require.NotNil(t, resp.Reservation)
	assert.Equal(t, "scope-req-current", resp.Reservation.RequestID)
	constant.CountToken = prevCountToken

	// Unsupported task plugin channels are skipped from snapshots and
	// channel.Groups is filtered down to active groups with GroupRatio.
	// Built-in relay-only static-API-key provider plugins (plain key or
	// non-expiring {"api_key":"..."} credential) are included.
	xaiSetting := `{"task_plugin_key":"xai-api"}`
	zhipuSetting := `{"task_plugin_key":"zhipu-glm"}`
	codexSetting := `{"task_plugin_key":"codex"}`
	zhipuCred, err := (jsplugin.Credential{Plugin: "zhipu-glm", Data: json.RawMessage(`{"api_key":"sk-zhipu-1"}`)}).Line()
	require.NoError(t, err)
	expiringCred, err := (jsplugin.Credential{Plugin: "xai-api", Data: json.RawMessage(`{"api_key":"sk-exp"}`), ExpiresAt: 1_900_000_000}).Line()
	require.NoError(t, err)
	needsLoginCred, err := (jsplugin.Credential{Plugin: "xai-api", Data: json.RawMessage(`{"api_key":"sk-login"}`), NeedsLogin: true}).Line()
	require.NoError(t, err)
	extraFieldCred, err := (jsplugin.Credential{Plugin: "xai-api", Data: json.RawMessage(`{"api_key":"sk-extra","refresh_token":"rt"}`)}).Line()
	require.NoError(t, err)
	headerCred, err := (jsplugin.Credential{Plugin: "xai-api", Data: json.RawMessage(`{"api_key":"sk-hdr"}`), Headers: map[string]string{"Cookie": "s=1"}}).Line()
	require.NoError(t, err)
	wrongPluginCred, err := (jsplugin.Credential{Plugin: "zhipu-glm", Data: json.RawMessage(`{"api_key":"sk-wrong"}`)}).Line()
	require.NoError(t, err)

	xaiPlain := model.Channel{Name: "xai-plain", Type: constant.ChannelTypeTaskPlugin, Key: "sk-xai-1\nsk-xai-2", Setting: &xaiSetting, Status: 1, Models: "grok-3", Group: "default"}
	zhipuStatic := model.Channel{Name: "zhipu-static", Type: constant.ChannelTypeTaskPlugin, Key: zhipuCred, Setting: &zhipuSetting, Status: 1, Models: "glm-4.7", Group: "default"}
	skipped := []model.Channel{
		{Name: "plugin-no-setting", Type: constant.ChannelTypeTaskPlugin, Key: "sk-1", Status: 1, Models: "m", Group: "default"},
		{Name: "codex-plain", Type: constant.ChannelTypeTaskPlugin, Key: "sk-fake", Setting: &codexSetting, Status: 1, Models: "m", Group: "default"},
		{Name: "xai-expiring", Type: constant.ChannelTypeTaskPlugin, Key: "sk-ok\n" + expiringCred, Setting: &xaiSetting, Status: 1, Models: "m", Group: "default"},
		{Name: "xai-needs-login", Type: constant.ChannelTypeTaskPlugin, Key: needsLoginCred, Setting: &xaiSetting, Status: 1, Models: "m", Group: "default"},
		{Name: "xai-extra-field", Type: constant.ChannelTypeTaskPlugin, Key: extraFieldCred, Setting: &xaiSetting, Status: 1, Models: "m", Group: "default"},
		{Name: "xai-header-cred", Type: constant.ChannelTypeTaskPlugin, Key: headerCred, Setting: &xaiSetting, Status: 1, Models: "m", Group: "default"},
		{Name: "xai-wrong-plugin", Type: constant.ChannelTypeTaskPlugin, Key: wrongPluginCred, Setting: &xaiSetting, Status: 1, Models: "m", Group: "default"},
		{Name: "xai-malformed-cred", Type: constant.ChannelTypeTaskPlugin, Key: `{"type":"plugin_credential","plugin":"xai-api"`, Setting: &xaiSetting, Status: 1, Models: "m", Group: "default"},
	}
	for _, ch := range append([]model.Channel{xaiPlain, zhipuStatic}, skipped...) {
		require.NoError(t, db.Create(&ch).Error)
		require.NoError(t, db.Create(&model.Ability{Group: "default", Model: ch.Models, ChannelId: ch.Id, Enabled: true}).Error)
	}
	require.NoError(t, db.Model(&channel).Update("group", "default, unratioed-group").Error)
	orphan := model.Channel{Name: "orphan", Key: "unused", Status: 1, Models: "m", Group: "unratioed-group"}
	require.NoError(t, db.Create(&orphan).Error)
	for _, group := range []string{"unratioed-group", "default"} {
		require.NoError(t, db.Create(&model.Ability{Group: group, Model: "m", ChannelId: orphan.Id, Enabled: true}).Error)
	}
	handler.scopes["node-a"] = NodeScope{AllUsers: true, AllChannels: true}
	code, response, _ = send(nodebilling.SnapshotRequest{Nonce: "nonce-all"})
	require.Equal(t, http.StatusOK, code)
	require.NotNil(t, response.Snapshot)
	assert.Len(t, response.Snapshot.Users, 2)
	for _, ability := range response.Snapshot.Abilities {
		assert.NotEqual(t, orphan.Id, ability.ChannelID)
	}
	for _, ch := range response.Snapshot.Channels {
		assert.NotEqual(t, orphan.Id, ch.ID)
	}
	var pluginNames []string
	for _, ch := range response.Snapshot.Channels {
		if ch.Type == constant.ChannelTypeTaskPlugin {
			pluginNames = append(pluginNames, ch.Name)
		}
		if ch.ID == channel.Id {
			assert.Equal(t, "default", ch.Groups)
		}
	}
	assert.ElementsMatch(t, []string{"xai-plain", "zhipu-static"}, pluginNames)

	// Disabling or overriding a factory plugin excludes its channels from snapshots.
	prevSnap := jsplugin.DefaultRegistry.Snapshot()
	prevOverrides := jsplugin.DefaultRegistry.OverridePlugins()
	t.Cleanup(func() {
		jsplugin.DefaultRegistry.SetDisabledFactoryKeys(prevSnap.DisabledFactory)
		restored := make([]*jsplugin.LoadedPlugin, 0, len(prevOverrides))
		for _, p := range prevOverrides {
			restored = append(restored, p)
		}
		_ = jsplugin.DefaultRegistry.ReplaceOverrides(restored)
		jsplugin.DefaultRegistry.SetEnabled(true)
	})
	jsplugin.DefaultRegistry.SetDisabledFactoryKeys([]string{"zhipu-glm"})
	overridePlugin, err := jsplugin.CompilePlugin(`export const meta = { apiVersion: 1, key: "xai-api", name: "xAI Override", version: "9.9.9", author: { name: "test" }, relay: [{ incoming_path: "/v1/chat/completions", upstream_path: "/v1/chat/completions" }] };`, jsplugin.Options{Key: "xai-api"})
	require.NoError(t, err)
	require.NoError(t, jsplugin.DefaultRegistry.ReplaceOverrides([]*jsplugin.LoadedPlugin{overridePlugin}))
	code, response, _ = send(nodebilling.SnapshotRequest{Nonce: "nonce-override"})
	require.Equal(t, http.StatusOK, code)
	require.NotNil(t, response.Snapshot)
	for _, ch := range response.Snapshot.Channels {
		assert.NotEqual(t, constant.ChannelTypeTaskPlugin, ch.Type, "disabled or overridden plugin %s must be excluded", ch.Name)
	}
}

func TestNodeScopeParsingAutoGroupAllowIPsRateLimitSummaryAndReconcile(t *testing.T) {
	secrets := map[string][]byte{"node-a": []byte(strings.Repeat("x", 32))}
	_, err := parseNodeScopes(secrets, `{"node-a":{"user_ids":[],"channel_ids":[1]}}`)
	assert.Error(t, err)
	_, err = parseNodeScopes(secrets, `{"node-a":{"all_users":true,"user_ids":[1],"channel_ids":[1]}}`)
	assert.Error(t, err)
	scopes, err := parseNodeScopes(secrets, `{"node-a":{"all_users":true,"all_channels":true}}`)
	require.NoError(t, err)
	assert.True(t, scopes["node-a"].AllUsers)
	assert.True(t, scopes["node-a"].AllChannels)

	f := newControlFixture(t)
	prevAuto := setting.AutoGroups2JsonString()
	prevUsable := setting.UserUsableGroups2JSONString()
	prevGroupRatio := ratio_setting.GroupRatio2JSONString()
	t.Cleanup(func() {
		_ = setting.UpdateAutoGroupsByJsonString(prevAuto)
		_ = setting.UpdateUserUsableGroupsByJSONString(prevUsable)
		_ = ratio_setting.UpdateGroupRatioByJSONString(prevGroupRatio)
	})
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1,"fast":1.5}`))
	require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(`{"default":"Default","fast":"Fast","auto":"Auto"}`))
	require.NoError(t, setting.UpdateAutoGroupsByJsonString(`["fast"]`))
	require.NoError(t, f.db.Model(&model.Token{}).Where("id = ?", f.token.Id).Updates(map[string]any{
		"group": "auto", "allow_ips": "198.51.100.0/24",
	}).Error)

	// Disallowed client IP is rejected at reserve time.
	badIP := f.reserveRequest()
	badIP.Group = "fast"
	badIP.ClientIP = "203.0.113.9"
	status, resp := f.send(reservePath, badIP)
	assert.Equal(t, http.StatusUnauthorized, status)
	assert.Equal(t, nodebilling.CodeTokenUnavailable, resp.Error.Code)

	// Disallowed resolved auto-group is rejected; allowed group succeeds.
	badGroup := f.reserveRequest()
	badGroup.Group = "default"
	badGroup.ClientIP = "198.51.100.7"
	status, resp = f.send(reservePath, badGroup)
	assert.Equal(t, http.StatusForbidden, status)
	assert.Equal(t, nodebilling.CodeGroupNotAllowed, resp.Error.Code)

	f.handler.maxOpenHolds = 1
	okReq := f.reserveRequest()
	okReq.Group = "fast"
	okReq.EstimatedQuota = 50
	okReq.ClientIP = "198.51.100.7"
	status, resp = f.send(reservePath, okReq)
	require.Equal(t, http.StatusOK, status, "%+v", resp.Error)

	// Second concurrent hold hits HTTP 429 rate_limited instead of 500.
	limited := f.reserveRequest()
	limited.Group = "fast"
	limited.EstimatedQuota = 50
	limited.ClientIP = "198.51.100.7"
	status, resp = f.send(reservePath, limited)
	assert.Equal(t, http.StatusTooManyRequests, status)
	assert.Equal(t, nodebilling.CodeRateLimited, resp.Error.Code)

	// Billing summary requires valid proof and returns current balances.
	prevDisplayToken := common.DisplayTokenStatEnabled
	t.Cleanup(func() { common.DisplayTokenStatEnabled = prevDisplayToken })
	common.DisplayTokenStatEnabled = false
	summaryReq := nodebilling.BillingSummaryRequest{Nonce: "sum-1", UserID: f.user.Id, TokenID: f.token.Id}
	summaryReq.TokenProof = summaryReq.Proof(f.token.Key)
	status, resp = f.send(nodebilling.BillingSummaryPath, summaryReq)
	require.Equal(t, http.StatusOK, status)
	require.NotNil(t, resp.Summary)
	assert.Equal(t, 950, resp.Summary.RemainQuota)

	common.DisplayTokenStatEnabled = true
	status, resp = f.send(nodebilling.BillingSummaryPath, summaryReq)
	require.Equal(t, http.StatusOK, status)
	require.NotNil(t, resp.Summary)
	assert.Equal(t, 550, resp.Summary.RemainQuota)

	summaryReq.TokenProof = summaryReq.Proof("wrong-key")
	status, _ = f.send(nodebilling.BillingSummaryPath, summaryReq)
	assert.Equal(t, http.StatusUnauthorized, status)

	// Error log endpoint records failed relay log when enabled.
	prevErrLog := constant.ErrorLogEnabled
	constant.ErrorLogEnabled = true
	t.Cleanup(func() { constant.ErrorLogEnabled = prevErrLog })
	status, _ = f.send(nodebilling.ErrorLogPath, nodebilling.ErrorLogRequest{
		UserID: f.user.Id, TokenID: f.token.Id, ChannelID: f.channel.Id,
		ModelName: "gpt-4o-mini", Content: "upstream 500", RequestID: "err-1", CreatedAt: f.now.Unix(),
	})
	require.Equal(t, http.StatusOK, status)
	var errCount int64
	require.NoError(t, f.db.Model(&model.Log{}).Where("type = ? AND request_id = ?", model.LogTypeError, "err-1").Count(&errCount).Error)
	assert.Equal(t, int64(1), errCount)

	// Reconcile detects open_only_on_control and unresolved/mismatch rows.
	actual := int64(99)
	line1, _ := common.Marshal(nodebilling.ReconcileRecord{RecordType: "execution", NodeID: "node-a", RequestID: "missing-req", State: "settled", ActualQuota: &actual})
	line2, _ := common.Marshal(nodebilling.ReconcileRecord{RecordType: "outbox", NodeID: "node-a", RequestID: okReq.RequestID, State: "dead", Kind: "settle", LastError: "boom"})
	var out bytes.Buffer
	diffs, err := ReconcileReader("node-a", bytes.NewReader(append(append(line1, '\n'), append(line2, '\n')...)), &out)
	require.NoError(t, err)
	assert.Equal(t, 3, diffs)
	assert.Contains(t, out.String(), "missing_on_control")
	assert.Contains(t, out.String(), "dead_outbox")
	assert.Contains(t, out.String(), "open_only_on_control")

	_, err = model.SettleDataNodeQuota("node-a", nodebilling.SettleRequest{RequestID: okReq.RequestID, ActualQuota: 50})
	require.NoError(t, err)
	for _, state := range []string{"reserve_pending", "reserve_rejected"} {
		record, err := common.Marshal(nodebilling.ReconcileRecord{RecordType: "execution", NodeID: "node-a", RequestID: okReq.RequestID, State: state})
		require.NoError(t, err)
		out.Reset()
		diffs, err := ReconcileReader("node-a", bytes.NewReader(record), &out)
		require.NoError(t, err)
		assert.Equal(t, 1, diffs)
		assert.Contains(t, out.String(), "node_state="+state+" control_status=settled")
	}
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
