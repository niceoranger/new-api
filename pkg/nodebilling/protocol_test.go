package nodebilling

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRequestSignatureCoversAllAuthenticatedInputs(t *testing.T) {
	secret := []byte(strings.Repeat("s", 32))
	now := time.Unix(1_800_000_000, 0)
	timestamp := strconv.FormatInt(now.Unix(), 10)
	method := "POST"
	path := "/internal/data-node/v1/reserve"
	body := []byte(`{"request_id":"req-1"}`)
	signature := SignRequest(secret, "node-a", timestamp, method, path, body)

	require.NoError(t, VerifyRequest(secret, "node-a", timestamp, method, path, body, signature, now))
	require.NoError(t, VerifyRequest(secret, "node-a", timestamp, method, path, body, signature, now.Add(MaxClockSkew)))
	assert.Error(t, VerifyRequest(secret, "node-a", timestamp, method, path, body, signature, now.Add(MaxClockSkew+time.Second)))
	assert.Error(t, VerifyRequest(secret, "node-b", timestamp, method, path, body, signature, now))
	assert.Error(t, VerifyRequest(secret, "node-a", timestamp, "GET", path, body, signature, now))
	assert.Error(t, VerifyRequest(secret, "node-a", timestamp, method, path+"/other", body, signature, now))
	assert.Error(t, VerifyRequest(secret, "node-a", timestamp, method, path, []byte(`{"request_id":"req-2"}`), signature, now))
	assert.Error(t, VerifyRequest([]byte(strings.Repeat("x", 32)), "node-a", timestamp, method, path, body, signature, now))
	assert.Error(t, VerifyRequest([]byte("short"), "node-a", timestamp, method, path, body, signature, now))
	assert.Error(t, VerifyRequest(secret, "node-a", "bad", method, path, body, signature, now))
}

func TestDataNodeProtocolValidation(t *testing.T) {
	valid := ReserveRequest{
		RequestID: "req:1", UserID: 7, TokenID: 9, Model: "gpt-4o-mini",
		Group: "default", EstimatedQuota: int64(common.MaxQuota), PriceVersion: "price-2026-12-17",
	}
	require.NoError(t, valid.Validate())

	for _, tc := range []struct {
		name   string
		change func(*ReserveRequest)
	}{
		{"empty request", func(r *ReserveRequest) { r.RequestID = "" }},
		{"request too long", func(r *ReserveRequest) { r.RequestID = strings.Repeat("a", MaxRequestID+1) }},
		{"request injection", func(r *ReserveRequest) { r.RequestID = "req\nnext" }},
		// Identifiers are keys in a unique index: MySQL's default collation is
		// case-insensitive, so case must never be the only difference.
		{"uppercase request id", func(r *ReserveRequest) { r.RequestID = "Req-1" }},
		{"uppercase price version", func(r *ReserveRequest) { r.PriceVersion = "Price-V1" }},
		// JSON encoding would replace a broken byte and change the length.
		{"model with broken utf-8", func(r *ReserveRequest) { r.Model = "gpt-4o-mini\xff" }},
		{"zero user", func(r *ReserveRequest) { r.UserID = 0 }},
		{"zero token", func(r *ReserveRequest) { r.TokenID = 0 }},
		{"empty model", func(r *ReserveRequest) { r.Model = " " }},
		{"empty group", func(r *ReserveRequest) { r.Group = "" }},
		{"missing price version", func(r *ReserveRequest) { r.PriceVersion = "" }},
		{"negative quota", func(r *ReserveRequest) { r.EstimatedQuota = -1 }},
		{"oversized quota", func(r *ReserveRequest) { r.EstimatedQuota = int64(common.MaxQuota) + 1 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := valid
			tc.change(&req)
			assert.Error(t, req.Validate())
		})
	}

	require.NoError(t, (SettleRequest{RequestID: "r", ActualQuota: 0}).Validate())
	assert.Error(t, (SettleRequest{RequestID: "r", ActualQuota: -1}).Validate())
	require.NoError(t, (ReleaseRequest{RequestID: "r", Reason: "upstream not attempted"}).Validate())
	assert.Error(t, (ReleaseRequest{RequestID: "r", Reason: strings.Repeat("x", MaxReason+1)}).Validate())
	assert.Error(t, (ReleaseRequest{RequestID: "r", Reason: "bad\nreason"}).Validate())
	assert.Error(t, (ReleaseRequest{RequestID: "r", Reason: strings.Repeat("x", MaxReason-1) + "\xff"}).Validate())
	assert.NoError(t, ValidateNodeID("node-a:01"))
	assert.Error(t, ValidateNodeID("node a"))
	assert.Error(t, ValidateNodeID("Node-A"))
}

// Only a recognized business code may stop retries for a settlement or refund.
func TestBusinessErrorCodesAreAnAllowlist(t *testing.T) {
	for _, code := range []string{
		CodeAccountUnavailable, CodeTokenUnavailable, CodeInsufficientQuota, CodeGroupNotAllowed,
		CodeModelNotAllowed, CodeReservationNotFound, CodeReservationConflict,
		CodeReservationStateInvalid, CodeQuotaOverflow, CodeSubscriptionUnsupported,
	} {
		assert.True(t, IsBusinessErrorCode(code), code)
		assert.False(t, IsProtocolErrorCode(code), code)
	}
	for _, code := range []string{
		CodeUnauthorized, CodeInvalidRequest, CodeUnsupportedMediaType,
		CodeMethodNotAllowed, CodeNotFound, CodeRequestTooLarge,
	} {
		assert.True(t, IsProtocolErrorCode(code), code)
		assert.False(t, IsBusinessErrorCode(code), code)
	}
	assert.False(t, IsBusinessErrorCode("blocked"))
	assert.False(t, IsBusinessErrorCode(""))
	assert.False(t, IsProtocolErrorCode("blocked"))
}

// Billing keys are compared in a unique index on every database, so they must
// be canonical, and relay request IDs cannot be reused for them.
func TestNewRequestIDIsCanonicalAndUnique(t *testing.T) {
	seen := map[string]bool{}
	for range 1000 {
		id := NewRequestID()
		require.NoError(t, validateIdentifier("request_id", id, MaxRequestID))
		assert.False(t, seen[id], "duplicate id %s", id)
		seen[id] = true
	}
	assert.Len(t, NewRequestID(), 39)
	// Relay request IDs contain uppercase letters and are rejected as keys.
	assert.Error(t, validateIdentifier("request_id", "202612170102030123456789abcdefghABCDEFGH", MaxRequestID))
}

func TestSettleRequestValidatesConsumeLog(t *testing.T) {
	log := ConsumeLog{
		Username: "node-user", CreatedAt: 1_800_000_000, Content: `[]`, TokenName: "node-token",
		ModelName: "gpt-4o-mini", PromptTokens: 10, CompletionTokens: 5, UseTime: 1, ChannelId: 3,
		Group: "default", RequestId: "202612170102030123456789abcdefghABCDEFGH",
	}
	require.NoError(t, (SettleRequest{RequestID: "r", ActualQuota: 5, Log: &log}).Validate())
	require.NoError(t, (SettleRequest{RequestID: "r", ActualQuota: 0}).Validate())

	for name, change := range map[string]func(*ConsumeLog){
		"missing model":     func(l *ConsumeLog) { l.ModelName = "" },
		"missing timestamp": func(l *ConsumeLog) { l.CreatedAt = 0 },
		"negative tokens":   func(l *ConsumeLog) { l.PromptTokens = -1 },
		"negative channel":  func(l *ConsumeLog) { l.ChannelId = -1 },
		"too large":         func(l *ConsumeLog) { l.Other = strings.Repeat("x", MaxLogBytes) },
		"broken utf-8":      func(l *ConsumeLog) { l.Content = "\xff" },
		"request too long":  func(l *ConsumeLog) { l.RequestId = strings.Repeat("r", 129) },
	} {
		t.Run(name, func(t *testing.T) {
			changed := log
			change(&changed)
			assert.Error(t, (SettleRequest{RequestID: "r", ActualQuota: 5, Log: &changed}).Validate())
		})
	}
}

func TestSnapshotFingerprintIgnoresRemainQuotaAndSignatureCoversFingerprint(t *testing.T) {
	snap := &Snapshot{
		Version: 1,
		Tokens:  []SnapshotToken{{ID: 1, UserID: 2, Lookup: strings.Repeat("a", 64), RemainQuota: 500}},
	}
	fp1, err := SnapshotContentFingerprint(snap)
	require.NoError(t, err)
	snap.Tokens[0].RemainQuota = 250
	fp2, err := SnapshotContentFingerprint(snap)
	require.NoError(t, err)
	assert.Equal(t, fp1, fp2)
	assert.Equal(t, 250, snap.Tokens[0].RemainQuota, "caller slice must not be mutated")

	secret := []byte(strings.Repeat("k", 32))
	body := []byte(`{"fingerprint":"` + fp1 + `"}`)
	sig := SignSnapshotResponse(secret, "node-a", "nonce-1", fp1, 200, body)
	assert.True(t, VerifySnapshotResponse(secret, "node-a", "nonce-1", fp1, 200, body, sig))
	assert.False(t, VerifySnapshotResponse(secret, "node-a", "nonce-1", strings.Repeat("b", 64), 200, body, sig))

	summaryReq := BillingSummaryRequest{Nonce: "n-1", UserID: 2, TokenID: 3}
	summaryReq.TokenProof = summaryReq.Proof("raw-key")
	require.NoError(t, summaryReq.Validate())
	assert.True(t, VerifyBillingSummaryProof(summaryReq, "raw-key"))
	assert.False(t, VerifyBillingSummaryProof(summaryReq, "other-key"))

	require.NoError(t, (ErrorLogRequest{UserID: 1, TokenID: 2, ChannelID: 3, CreatedAt: 1_800_000_000, Content: "err"}).Validate())
	assert.Error(t, (ErrorLogRequest{UserID: -1, CreatedAt: 1_800_000_000}).Validate())
}
