package nodebilling

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"time"

	"github.com/QuantumNous/new-api/common"
)

const (
	SnapshotPath      = "/internal/data-node/v1/snapshot"
	SnapshotInterval  = 30 * time.Second
	SnapshotLifetime  = 90 * time.Second
	MaxSnapshotBytes  = 32 << 20
	HeaderFingerprint = "X-Data-Fingerprint"
	HeaderSnapshotSig = "X-Data-Snapshot-Signature"
)

type SnapshotRequest struct {
	Nonce       string `json:"nonce"`
	Fingerprint string `json:"fingerprint,omitempty"`
}

// SnapshotResponse is signed over the nonce and the exact body digest.
type SnapshotResponse struct {
	Fingerprint string    `json:"fingerprint"`
	NotModified bool      `json:"not_modified,omitempty"`
	Snapshot    *Snapshot `json:"snapshot,omitempty"`
}

// Snapshot is an explicit whitelist of configuration needed by a data node.
// It never includes passwords, API tokens, emails, payment or SMTP settings.
type Snapshot struct {
	Version    int               `json:"version"`
	Users      []SnapshotUser    `json:"users"`
	Tokens     []SnapshotToken   `json:"tokens"`
	Channels   []SnapshotChannel `json:"channels"`
	Abilities  []SnapshotAbility `json:"abilities"`
	Options    map[string]string `json:"options"`
	CountToken bool              `json:"count_token"`
	LogConsume bool              `json:"log_consume"`
	ErrorLog   bool              `json:"error_log,omitempty"`
}

type SnapshotUser struct {
	ID                    int    `json:"id"`
	Username              string `json:"username"`
	Group                 string `json:"group"`
	RecordIP              bool   `json:"record_ip"`
	Language              string `json:"language"`
	IsAdmin               bool   `json:"is_admin,omitempty"`
	AcceptUnsetRatioModel bool   `json:"accept_unset_ratio_model,omitempty"`
}

type SnapshotToken struct {
	ID              int     `json:"id"`
	UserID          int     `json:"user_id"`
	Lookup          string  `json:"lookup"`
	Name            string  `json:"name"`
	Expires         int64   `json:"expires"`
	Group           string  `json:"group"`
	LimitsEnabled   bool    `json:"limits_enabled"`
	Models          string  `json:"models"`
	AllowIPs        *string `json:"allow_ips"`
	Unlimited       bool    `json:"unlimited_quota"`
	RemainQuota     int     `json:"remain_quota"`
	AutoGroups      string  `json:"auto_groups,omitempty"`
	CrossGroupRetry bool    `json:"cross_group_retry,omitempty"`
}

// SnapshotChannelInfo carries multi-key routing configuration without the
// mutable polling index, which each node keeps in memory across reloads.
type SnapshotChannelInfo struct {
	IsMultiKey         bool        `json:"is_multi_key"`
	MultiKeySize       int         `json:"multi_key_size,omitempty"`
	MultiKeyStatusList map[int]int `json:"multi_key_status_list,omitempty"`
	MultiKeyMode       string      `json:"multi_key_mode,omitempty"`
}

type SnapshotChannel struct {
	ID                 int                  `json:"id"`
	Type               int                  `json:"type"`
	Name               string               `json:"name"`
	Key                string               `json:"key"`
	OpenAIOrganization *string              `json:"openai_organization,omitempty"`
	Models             string               `json:"models"`
	Groups             string               `json:"groups"`
	Priority           *int64               `json:"priority"`
	Weight             *uint                `json:"weight"`
	AutoBan            *int                 `json:"auto_ban,omitempty"`
	Tag                *string              `json:"tag,omitempty"`
	ModelMapping       *string              `json:"model_mapping"`
	StatusMapping      *string              `json:"status_mapping"`
	BaseURL            *string              `json:"base_url"`
	Other              string               `json:"other"`
	OtherSettings      string               `json:"settings"`
	Setting            *string              `json:"setting"`
	ParamOverride      *string              `json:"param_override,omitempty"`
	HeaderOverride     *string              `json:"header_override,omitempty"`
	ChannelInfo        *SnapshotChannelInfo `json:"channel_info,omitempty"`
}

type SnapshotAbility struct {
	ChannelID int    `json:"channel_id"`
	Model     string `json:"model"`
	Group     string `json:"group"`
	Weight    uint   `json:"weight"`
	Priority  *int64 `json:"priority"`
}

func TokenLookup(secret []byte, node, key string) string {
	mac := hmac.New(sha256.New, secret)
	_, _ = fmt.Fprintf(mac, "lookup-v1\n%s\n%s", node, key)
	return hex.EncodeToString(mac.Sum(nil))
}

// VerifyTokenProof compares the proof carried in a hold to the API key whose
// quota is being held. It is verified against the loaded token, never trusted.
func VerifyTokenProof(req ReserveRequest, key string) bool {
	expected := req.Proof(key)
	return hmac.Equal([]byte(expected), []byte(req.TokenProof))
}

func snapshotMAC(secret []byte, purpose, node, nonce, fingerprint string, status int, body []byte) string {
	sum := sha256.Sum256(body)
	mac := hmac.New(sha256.New, secret)
	_, _ = fmt.Fprintf(mac, "%s\n%s\n%s\n%s\n%d\n%x", purpose, node, nonce, fingerprint, status, sum)
	return hex.EncodeToString(mac.Sum(nil))
}

func SignSnapshotResponse(secret []byte, node, nonce, fingerprint string, status int, body []byte) string {
	return snapshotMAC(secret, "snapshot-v1", node, nonce, fingerprint, status, body)
}

func VerifySnapshotResponse(secret []byte, node, nonce, fingerprint string, status int, body []byte, signature string) bool {
	expected := SignSnapshotResponse(secret, node, nonce, fingerprint, status, body)
	return hmac.Equal([]byte(expected), []byte(signature))
}

// SnapshotContentFingerprint hashes the stable routing and auth view of a
// snapshot. Mutable token RemainQuota is excluded so every billing mutation on
// the control plane does not invalidate NotModified responses; exhausted tokens
// are omitted from Tokens by buildSnapshot and still change the fingerprint.
func SnapshotContentFingerprint(snapshot *Snapshot) (string, error) {
	if snapshot != nil && len(snapshot.Tokens) > 0 {
		copied := *snapshot
		copied.Tokens = append([]SnapshotToken(nil), snapshot.Tokens...)
		for i := range copied.Tokens {
			copied.Tokens[i].RemainQuota = 0
		}
		snapshot = &copied
	}
	payload, err := common.Marshal(snapshot)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:]), nil
}

func PriceVersion(options map[string]string, countToken bool) string {
	h := sha256.New()
	_, _ = fmt.Fprintf(h, "price-v1\n%t\n", countToken)
	for _, key := range slices.Sorted(maps.Keys(options)) {
		_, _ = fmt.Fprintf(h, "%s:%s\n", strconv.Quote(key), strconv.Quote(options[key]))
	}
	return hex.EncodeToString(h.Sum(nil))
}
