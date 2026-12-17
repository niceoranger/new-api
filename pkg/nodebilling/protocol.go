package nodebilling

import (
	"crypto/hmac"
	crand "crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/netip"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
)

const (
	HeaderNodeID    = "X-Data-Node-Id"
	HeaderTimestamp = "X-Data-Timestamp"
	HeaderSignature = "X-Data-Signature"

	ReservationReserved  = "reserved"
	ReservationSettled   = "settled"
	ReservationReleased  = "released"
	ExpiredReleaseReason = "expired without settlement"

	BillingSummaryPath = "/internal/data-node/v1/billing-summary"
	ErrorLogPath       = "/internal/data-node/v1/error-log"

	MaxBodyBytes   = 32 << 10
	MaxClockSkew   = 5 * time.Minute
	MaxRequestID   = 64
	MaxNodeID      = 64
	MaxModelLength = 255
	MaxGroupLength = 64
	MaxPriceLength = 128
	MaxReason      = 128
	// MaxLogBytes bounds the serialized consume log so a settlement always
	// fits in MaxBodyBytes.
	MaxLogBytes = 16 << 10
)

// Protocol-level error codes describe how a request reached the control API
// (authentication, routing, framing). They follow from deployment state such
// as a rotated secret or clock skew, not from the event being sent.
const (
	CodeUnauthorized         = "unauthorized"
	CodeInvalidRequest       = "invalid_request"
	CodeUnsupportedMediaType = "unsupported_media_type"
	CodeMethodNotAllowed     = "method_not_allowed"
	CodeNotFound             = "not_found"
	CodeRateLimited          = "rate_limited"
	CodeSnapshotStale        = "snapshot_stale"
	CodeRequestTooLarge      = "request_too_large"
)

// Business error codes are the control plane's final answers about one event:
// retrying the same event does not change them.
const (
	CodeAccountUnavailable      = "account_unavailable"
	CodeTokenUnavailable        = "token_unavailable"
	CodeInsufficientQuota       = "insufficient_quota"
	CodeGroupNotAllowed         = "group_not_allowed"
	CodeModelNotAllowed         = "model_not_allowed"
	CodeReservationNotFound     = "reservation_not_found"
	CodeReservationConflict     = "reservation_conflict"
	CodeReservationStateInvalid = "reservation_state_invalid"
	CodeQuotaOverflow           = "quota_overflow"
	CodeSubscriptionUnsupported = "subscription_unsupported"
)

func IsProtocolErrorCode(code string) bool {
	switch code {
	case CodeUnauthorized, CodeInvalidRequest, CodeUnsupportedMediaType,
		CodeMethodNotAllowed, CodeNotFound, CodeRequestTooLarge:
		return true
	}
	return false
}

// IsBusinessErrorCode is an allowlist on purpose. A response the data node
// does not recognize, including an error envelope produced by a proxy, must
// never be treated as a final answer about a settlement or a refund.
func IsBusinessErrorCode(code string) bool {
	switch code {
	case CodeAccountUnavailable, CodeTokenUnavailable, CodeInsufficientQuota,
		CodeGroupNotAllowed, CodeModelNotAllowed, CodeReservationNotFound,
		CodeReservationConflict, CodeReservationStateInvalid, CodeQuotaOverflow,
		CodeSubscriptionUnsupported:
		return true
	}
	return false
}

// ReserveRequest asks the control plane to hold wallet and token quota before
// a data node sends a paid request upstream. RequestID is the idempotency key.
type ReserveRequest struct {
	RequestID      string `json:"request_id"`
	UserID         int    `json:"user_id"`
	TokenID        int    `json:"token_id"`
	Model          string `json:"model"`
	Group          string `json:"group"`
	EstimatedQuota int64  `json:"estimated_quota"`
	PriceVersion   string `json:"price_version"`
	ClientIP       string `json:"client_ip,omitempty"`
	TokenProof     string `json:"token_proof,omitempty"`
	// Only the control plane sets admission checks and limits.
	MaxOpenHolds         int    `json:"-"`
	MaxRequestsPerMinute int    `json:"-"`
	ExpectedPriceVersion string `json:"-"`
	ScopeDenied          bool   `json:"-"`
	AllowZeroBalance     bool   `json:"-"`
}

// Proof binds this hold to the API key supplied to the relay, independently
// of the node's transport signature. Neither the key nor its lookup digest
// travels with the reservation.
func (r ReserveRequest) Proof(key string) string {
	mac := hmac.New(sha256.New, []byte(key))
	_, _ = fmt.Fprintf(mac, "hold-v1\n%s\n%d\n%d\n%s\n%s\n%d\n%s\n%s", r.RequestID, r.UserID, r.TokenID, r.Model, r.Group, r.EstimatedQuota, r.PriceVersion, r.ClientIP)
	return hex.EncodeToString(mac.Sum(nil))
}

// SettleRequest reports the final charge for a reserved request. A charge
// below the reservation refunds the difference; a higher charge collects it.
// Log is the consume log produced where the request ran; the control plane
// stores it together with the settlement.
type SettleRequest struct {
	RequestID   string      `json:"request_id"`
	ActualQuota int64       `json:"actual_quota"`
	ChannelID   int         `json:"channel_id,omitempty"`
	Log         *ConsumeLog `json:"log,omitempty"`
}

// ConsumeLog mirrors the consume log row the standalone gateway writes. The
// user and token are taken from the reservation, never from this payload.
type ConsumeLog struct {
	Username          string `json:"username"`
	CreatedAt         int64  `json:"created_at"`
	Content           string `json:"content"`
	TokenName         string `json:"token_name"`
	ModelName         string `json:"model_name"`
	PromptTokens      int    `json:"prompt_tokens"`
	CompletionTokens  int    `json:"completion_tokens"`
	UseTime           int    `json:"use_time"`
	IsStream          bool   `json:"is_stream"`
	ChannelId         int    `json:"channel_id"`
	Group             string `json:"group"`
	Ip                string `json:"ip"`
	RequestId         string `json:"request_id"`
	UpstreamRequestId string `json:"upstream_request_id"`
	Other             string `json:"other"`
}

// ReleaseRequest cancels a reservation for a request that was never sent
// upstream. It must not be used after an upstream attempt could have run.
type ReleaseRequest struct {
	RequestID string `json:"request_id"`
	Reason    string `json:"reason"`
}

// Reservation is the control plane's authoritative state for one request.
type Reservation struct {
	NodeID        string `json:"node_id"`
	RequestID     string `json:"request_id"`
	UserID        int    `json:"user_id"`
	TokenID       int    `json:"token_id"`
	Model         string `json:"model"`
	Group         string `json:"group"`
	PriceVersion  string `json:"price_version"`
	ReservedQuota int64  `json:"reserved_quota"`
	ActualQuota   *int64 `json:"actual_quota,omitempty"`
	Status        string `json:"status"`
	ReleaseReason string `json:"release_reason,omitempty"`
	CreatedAt     int64  `json:"created_at"`
	UpdatedAt     int64  `json:"updated_at"`
	SettledAt     int64  `json:"settled_at,omitempty"`
	ReleasedAt    int64  `json:"released_at,omitempty"`
}

type Response struct {
	Reservation *Reservation    `json:"reservation,omitempty"`
	Summary     *BillingSummary `json:"summary,omitempty"`
	Error       *APIError       `json:"error,omitempty"`
}

// BillingSummaryRequest asks the control plane for a token or wallet balance
// summary for OpenAI-compatible dashboard endpoints. Proof binds the request
// to the caller's API key so a node cannot query arbitrary accounts.
type BillingSummaryRequest struct {
	Nonce      string `json:"nonce"`
	UserID     int    `json:"user_id"`
	TokenID    int    `json:"token_id"`
	TokenProof string `json:"token_proof"`
}

func (r BillingSummaryRequest) Proof(key string) string {
	mac := hmac.New(sha256.New, []byte(key))
	_, _ = fmt.Fprintf(mac, "summary-v1\n%s\n%d\n%d", r.Nonce, r.UserID, r.TokenID)
	return hex.EncodeToString(mac.Sum(nil))
}

func VerifyBillingSummaryProof(req BillingSummaryRequest, key string) bool {
	return hmac.Equal([]byte(req.Proof(key)), []byte(req.TokenProof))
}

func (r BillingSummaryRequest) Validate() error {
	if err := validateIdentifier("nonce", r.Nonce, MaxRequestID); err != nil {
		return err
	}
	if r.UserID <= 0 || r.TokenID <= 0 {
		return errors.New("user_id and token_id must be positive")
	}
	if decoded, err := hex.DecodeString(r.TokenProof); err != nil || len(decoded) != sha256.Size {
		return errors.New("invalid token proof")
	}
	return nil
}

type BillingSummary struct {
	RemainQuota      int     `json:"remain_quota"`
	UsedQuota        int     `json:"used_quota"`
	ExpiredTime      int64   `json:"expired_time"`
	UnlimitedQuota   bool    `json:"unlimited_quota"`
	QuotaDisplayType string  `json:"quota_display_type"`
	QuotaPerUnit     float64 `json:"quota_per_unit"`
	USDExchangeRate  float64 `json:"usd_exchange_rate"`
}

// ErrorLogRequest reports a best-effort failed relay attempt from a data node
// to the control plane's log database, kept separate from the billing outbox.
type ErrorLogRequest struct {
	UserID            int    `json:"user_id"`
	TokenID           int    `json:"token_id"`
	Username          string `json:"username"`
	TokenName         string `json:"token_name"`
	ModelName         string `json:"model_name"`
	ChannelID         int    `json:"channel_id"`
	Group             string `json:"group"`
	Content           string `json:"content"`
	UseTime           int    `json:"use_time"`
	IsStream          bool   `json:"is_stream"`
	IP                string `json:"ip,omitempty"`
	RequestID         string `json:"request_id"`
	UpstreamRequestID string `json:"upstream_request_id,omitempty"`
	Other             string `json:"other,omitempty"`
	CreatedAt         int64  `json:"created_at"`
}

func (r ErrorLogRequest) Validate() error {
	if r.UserID < 0 || r.TokenID < 0 || r.ChannelID < 0 {
		return errors.New("error log identifiers must be non-negative")
	}
	if r.CreatedAt <= 0 || r.UseTime < 0 || r.UseTime > common.MaxQuota {
		return errors.New("invalid error log timestamp or duration")
	}
	if len(r.ModelName) > MaxModelLength || len(r.Group) > MaxGroupLength ||
		len(r.Username) > 255 || len(r.TokenName) > 255 || len(r.IP) > 64 ||
		len(r.RequestID) > 64 || len(r.UpstreamRequestID) > 128 {
		return errors.New("error log identifier fields are too long")
	}
	for _, v := range []string{r.ModelName, r.Group, r.Username, r.TokenName, r.Content, r.Other, r.IP, r.RequestID, r.UpstreamRequestID} {
		if !utf8.ValidString(v) || strings.ContainsRune(v, 0) {
			return errors.New("invalid error log text")
		}
	}
	if len(r.Content)+len(r.Other) > MaxLogBytes {
		return errors.New("error log is too large")
	}
	return nil
}

// ReconcileRecord is a sanitized JSONL record exported by data-node-admin and
// compared against control-plane reservations by data-node-reconcile.
type ReconcileRecord struct {
	RecordType    string `json:"record_type"`
	NodeID        string `json:"node_id"`
	RequestID     string `json:"request_id"`
	State         string `json:"state"`
	Kind          string `json:"kind,omitempty"`
	ReservedQuota int64  `json:"reserved_quota,omitempty"`
	ActualQuota   *int64 `json:"actual_quota,omitempty"`
	ChannelID     int    `json:"channel_id,omitempty"`
	Attempts      int    `json:"attempts,omitempty"`
	LastError     string `json:"last_error,omitempty"`
	Reason        string `json:"reason,omitempty"`
	CreatedAt     int64  `json:"created_at,omitempty"`
	UpdatedAt     int64  `json:"updated_at,omitempty"`
}

// APIError is the control plane's error envelope for one request.
type APIError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	// RemainingQuota is the wallet balance the control plane saw when it
	// refused a hold for insufficient quota. The data node has no current
	// balance of its own and reports this value to the user.
	RemainingQuota *int64 `json:"remaining_quota,omitempty"`
	// Status is the HTTP status of the response. It is not part of the wire
	// format and is filled in by the client.
	Status int `json:"-"`
}

func (e *APIError) Error() string {
	if e == nil {
		return ""
	}
	return fmt.Sprintf("data node control API error: status=%d code=%s", e.Status, e.Code)
}

func (r ReserveRequest) Validate() error {
	if err := validateIdentifier("request_id", r.RequestID, MaxRequestID); err != nil {
		return err
	}
	if r.UserID <= 0 || r.TokenID <= 0 {
		return errors.New("user_id and token_id must be positive")
	}
	if err := validateText("model", r.Model, MaxModelLength); err != nil {
		return err
	}
	if err := validateText("group", r.Group, MaxGroupLength); err != nil {
		return err
	}
	if err := validateIdentifier("price_version", r.PriceVersion, MaxPriceLength); err != nil {
		return err
	}
	if r.TokenProof != "" {
		if decoded, err := hex.DecodeString(r.TokenProof); err != nil || len(decoded) != sha256.Size {
			return errors.New("invalid token proof")
		}
	}
	if r.ClientIP != "" {
		if ip, err := netip.ParseAddr(r.ClientIP); err != nil || ip.Zone() != "" {
			return errors.New("invalid client address")
		}
	}
	return ValidateQuota("estimated_quota", r.EstimatedQuota)
}

func (r SettleRequest) Validate() error {
	if err := validateIdentifier("request_id", r.RequestID, MaxRequestID); err != nil {
		return err
	}
	if r.ChannelID < 0 || (r.Log != nil && r.ChannelID > 0 && r.Log.ChannelId != r.ChannelID) {
		return errors.New("invalid settlement channel")
	}
	if err := ValidateQuota("actual_quota", r.ActualQuota); err != nil {
		return err
	}
	return r.Log.Validate()
}

func (l *ConsumeLog) Validate() error {
	if l == nil {
		return nil
	}
	if err := validateText("log.model_name", l.ModelName, MaxModelLength); err != nil {
		return err
	}
	if err := validateText("log.group", l.Group, MaxGroupLength); err != nil {
		return err
	}
	if len(l.Username) > 255 || len(l.TokenName) > 255 || len(l.Ip) > 64 ||
		len(l.RequestId) > 64 || len(l.UpstreamRequestId) > 128 {
		return errors.New("log identifier fields are too long")
	}
	if l.CreatedAt <= 0 || l.ChannelId < 0 || l.PromptTokens < 0 || l.CompletionTokens < 0 || l.UseTime < 0 ||
		l.PromptTokens > common.MaxQuota || l.CompletionTokens > common.MaxQuota || l.UseTime > common.MaxQuota {
		return errors.New("invalid log usage or timestamp")
	}
	for _, v := range []string{l.Content, l.Other, l.Username, l.TokenName, l.Ip, l.RequestId, l.UpstreamRequestId} {
		if !utf8.ValidString(v) || strings.ContainsRune(v, 0) {
			return errors.New("invalid log text")
		}
	}
	if len(l.Content)+len(l.Other) > MaxLogBytes {
		return errors.New("log is too large")
	}
	return nil
}

func (r ReleaseRequest) Validate() error {
	if err := validateIdentifier("request_id", r.RequestID, MaxRequestID); err != nil {
		return err
	}
	if len(r.Reason) > MaxReason {
		return errors.New("reason is too long")
	}
	if !utf8.ValidString(r.Reason) {
		return errors.New("reason is not valid UTF-8")
	}
	for _, ch := range r.Reason {
		if ch < 0x20 || ch == 0x7f {
			return errors.New("reason contains control characters")
		}
	}
	return nil
}

func ValidateQuota(field string, quota int64) error {
	if quota < 0 || quota > int64(common.MaxQuota) {
		return fmt.Errorf("%s must be between 0 and %d", field, common.MaxQuota)
	}
	return nil
}

func ValidateNodeID(nodeID string) error {
	return validateIdentifier("node_id", nodeID, MaxNodeID)
}

// NewRequestID returns an idempotency key for one hold. It satisfies
// validateIdentifier and stays unique across processes and restarts: relay
// request IDs may contain uppercase letters and must not be used as keys.
func NewRequestID() string {
	var random [8]byte
	_, _ = crand.Read(random[:])
	return common.GetTimeString() + hex.EncodeToString(random[:])
}

// validateIdentifier accepts identifiers that compare the same on every
// supported database. Uppercase letters are excluded because MySQL's default
// collation is case-insensitive: two request IDs differing only in case would
// collide in the unique reservation index and share one hold. Invalid UTF-8 is
// rejected because JSON encoding would replace it and change the byte length.
func validateIdentifier(field, value string, maxLength int) error {
	if value == "" || len(value) > maxLength {
		return fmt.Errorf("%s must be 1-%d lowercase ASCII characters", field, maxLength)
	}
	for _, ch := range value {
		if !(ch >= 'a' && ch <= 'z' || ch >= '0' && ch <= '9' || strings.ContainsRune("._:-", ch)) {
			return fmt.Errorf("%s contains unsupported characters", field)
		}
	}
	return nil
}

func validateText(field, value string, maxLength int) error {
	if strings.TrimSpace(value) == "" || len(value) > maxLength {
		return fmt.Errorf("%s must be 1-%d characters", field, maxLength)
	}
	if !utf8.ValidString(value) {
		return fmt.Errorf("%s is not valid UTF-8", field)
	}
	for _, ch := range value {
		if ch < 0x20 || ch == 0x7f {
			return fmt.Errorf("%s contains control characters", field)
		}
	}
	return nil
}

// SignRequest computes the HMAC-SHA256 signature for one internal API call.
// The node ID, timestamp, method, path, and exact body bytes are all covered.
func SignRequest(secret []byte, nodeID, timestamp, method, path string, body []byte) string {
	bodyHash := sha256.Sum256(body)
	mac := hmac.New(sha256.New, secret)
	_, _ = fmt.Fprintf(mac, "%s\n%s\n%s\n%s\n%x", nodeID, timestamp, method, path, bodyHash)
	return "v1=" + hex.EncodeToString(mac.Sum(nil))
}

// VerifyRequest checks a request signature and its timestamp against now.
func VerifyRequest(secret []byte, nodeID, timestamp, method, path string, body []byte, signature string, now time.Time) error {
	if len(secret) < 32 {
		return errors.New("invalid node secret")
	}
	unix, err := strconv.ParseInt(timestamp, 10, 64)
	if err != nil {
		return errors.New("invalid request timestamp")
	}
	window := int64(MaxClockSkew / time.Second)
	if unix < now.Unix()-window || unix > now.Unix()+window {
		return errors.New("request timestamp outside allowed window")
	}
	expected := SignRequest(secret, nodeID, timestamp, method, path, body)
	if !hmac.Equal([]byte(expected), []byte(signature)) {
		return errors.New("invalid request signature")
	}
	return nil
}
