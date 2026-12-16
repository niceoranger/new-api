package dataplane

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/controlplane"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/nodebilling"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The relay billing session is exercised against the real control-plane
// handler and local durable outbox, including consume log shipping and release.
func TestRemoteBillingSessionThroughRelayService(t *testing.T) {
	ledgerFixture := newControlLedger(t)
	require.NoError(t, i18n.Init())
	secret := []byte(strings.Repeat("z", 32))
	handler, err := controlplane.NewHandler(map[string][]byte{"node-a": secret})
	require.NoError(t, err)
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	now := time.Now().Truncate(time.Second)
	client, err := NewClient(server.URL, "node-a", secret, nil)
	require.NoError(t, err)
	client.Now = func() time.Time { return now }
	store, err := OpenStore(filepath.Join(t.TempDir(), "outbox.db"))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, store.Close()) })
	ledger := NewLedger(client, store)
	ledger.now = func() time.Time { return now }
	service.EnableRemoteBilling(ledger, func() string { return "price-v1" })
	t.Cleanup(service.DisableRemoteBilling)
	sender := &Sender{Client: client, Store: store, Now: func() time.Time { return now }}

	gin.SetMode(gin.TestMode)
	newContext := func(requestID string) *gin.Context {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
		c.Request.RemoteAddr = "203.0.113.5:1234"
		c.Set(common.RequestIdKey, requestID)
		return c
	}
	newInfo := func(requestID string) *relaycommon.RelayInfo {
		return &relaycommon.RelayInfo{
			RequestId: requestID, UserId: ledgerFixture.user.Id, TokenId: ledgerFixture.token.Id,
			TokenKey: ledgerFixture.token.Key, OriginModelName: "gpt-4o-mini",
			UsingGroup: "default", ChannelMeta: &relaycommon.ChannelMeta{ChannelId: 3},
		}
	}
	bal := func() (int, int) {
		var user model.User
		var token model.Token
		require.NoError(t, ledgerFixture.db.First(&user, ledgerFixture.user.Id).Error)
		require.NoError(t, ledgerFixture.db.First(&token, ledgerFixture.token.Id).Error)
		return user.Quota, token.RemainQuota
	}

	c := newContext("relay-e2e-1")
	info := newInfo("relay-e2e-1")
	require.Nil(t, service.PreConsumeBilling(c, 300, info))
	require.NotNil(t, info.Billing)
	assert.Equal(t, 300, info.Billing.GetPreConsumedQuota())
	quota, remain := bal()
	assert.Equal(t, 700, quota)
	assert.Equal(t, 300, remain)

	require.NoError(t, service.SettleBilling(c, info, 250))
	model.RecordConsumeLog(c, ledgerFixture.user.Id, model.RecordConsumeLogParams{
		ChannelId: 3, PromptTokens: 10, CompletionTokens: 5, ModelName: "gpt-4o-mini",
		TokenName: "outbox", Quota: 250, Content: []*common.Message{common.NewMessage("probe")},
		TokenId: ledgerFixture.token.Id, UseTimeSeconds: 1, Group: "default", Other: model.NewLogOther(),
	})
	result, err := sender.FlushOnce(context.Background())
	require.NoError(t, err)
	assert.Equal(t, 1, result.Acked)
	quota, remain = bal()
	assert.Equal(t, 750, quota)
	assert.Equal(t, 350, remain)
	var storedUser model.User
	var storedToken model.Token
	require.NoError(t, ledgerFixture.db.First(&storedUser, ledgerFixture.user.Id).Error)
	require.NoError(t, ledgerFixture.db.First(&storedToken, ledgerFixture.token.Id).Error)
	assert.Equal(t, 250, storedUser.UsedQuota)
	assert.Equal(t, 1, storedUser.RequestCount)
	assert.Equal(t, 300, storedToken.UsedQuota)
	var consumeLog model.Log
	require.NoError(t, ledgerFixture.db.Where("request_id = ?", "relay-e2e-1").First(&consumeLog).Error)
	assert.Equal(t, 250, consumeLog.Quota)
	assert.Equal(t, 10, consumeLog.PromptTokens)
	var channel model.Channel
	require.NoError(t, ledgerFixture.db.First(&channel, 3).Error)
	assert.Equal(t, int64(250), channel.UsedQuota)

	c2 := newContext("relay-e2e-2")
	info2 := newInfo("relay-e2e-2")
	require.Nil(t, service.PreConsumeBilling(c2, 100, info2))
	quota, remain = bal()
	assert.Equal(t, 650, quota)
	assert.Equal(t, 250, remain)
	info2.Billing.Refund(c2)
	now = now.Add(4 * time.Second)
	result, err = sender.FlushOnce(context.Background())
	require.NoError(t, err)
	assert.Equal(t, 1, result.Acked)
	quota, remain = bal()
	assert.Equal(t, 750, quota)
	assert.Equal(t, 350, remain)
	var logCount int64
	require.NoError(t, ledgerFixture.db.Model(&model.Log{}).Where("request_id = ?", "relay-e2e-2").Count(&logCount).Error)
	assert.Zero(t, logCount)

	// A request that the control plane refuses never creates a hold.
	c3 := newContext("relay-e2e-3")
	info3 := newInfo("relay-e2e-3")
	tooMuch := service.PreConsumeBilling(c3, 100000, info3)
	require.NotNil(t, tooMuch)
	assert.Equal(t, "insufficient_user_quota", string(tooMuch.GetErrorCode()))
	quota, remain = bal()
	assert.Equal(t, 750, quota)
	assert.Equal(t, 350, remain)
	_ = nodebilling.ReservationReserved
}
