package service

import (
	"context"
	"errors"
	"net/http"
	"sync"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/nodebilling"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
)

const BillingSourceDataNode = "data_node"

// The first hold carries the final charge. Releasing supplementary holds and
// recording that charge must be a single durable operation on the data node.
type RemoteQuotaLedger interface {
	Reserve(context.Context, nodebilling.ReserveRequest) (*nodebilling.Reservation, error)
	EnqueueOutcome(requestIDs []string, actualQuota *int64, channelID int, reason string) error
	AttachLog(requestID string, log *nodebilling.ConsumeLog) error
}

var (
	remoteLedger        RemoteQuotaLedger
	remotePriceVersion  func() string
	remoteSnapshotStale func()
	remoteBillingQuery  func(context.Context, nodebilling.BillingSummaryRequest) (*nodebilling.BillingSummary, error)
	remoteErrorLogSink  func(nodebilling.ErrorLogRequest)
)

// SetRemoteSnapshotStaleNotifier requests an immediate snapshot refresh when
// the control plane rejects a hold because its pricing version is stale.
func SetRemoteSnapshotStaleNotifier(notify func()) {
	remoteSnapshotStale = notify
}

// SetRemoteBillingSummary registers the control-plane balance query hook used
// by OpenAI-compatible dashboard endpoints on a data node.
func SetRemoteBillingSummary(fn func(context.Context, nodebilling.BillingSummaryRequest) (*nodebilling.BillingSummary, error)) {
	remoteBillingQuery = fn
}

// SetRemoteErrorLogSink registers a non-blocking sink for forwarding failed
// relay error logs to the control plane without blocking billing delivery.
func SetRemoteErrorLogSink(sink func(nodebilling.ErrorLogRequest)) {
	remoteErrorLogSink = sink
}

// FetchRemoteBillingSummary queries the control plane for the authenticated
// caller's current quota summary using a proof bound to their API key.
func FetchRemoteBillingSummary(c *gin.Context) (*nodebilling.BillingSummary, error) {
	if remoteBillingQuery == nil {
		return nil, errors.New("remote billing summary is unavailable")
	}
	req := nodebilling.BillingSummaryRequest{
		Nonce:   nodebilling.NewRequestID(),
		UserID:  c.GetInt("id"),
		TokenID: c.GetInt("token_id"),
	}
	req.TokenProof = req.Proof(c.GetString("token_key"))
	return remoteBillingQuery(c.Request.Context(), req)
}

// ForwardRemoteErrorLog delivers a failed relay log if a sink is registered.
func ForwardRemoteErrorLog(req nodebilling.ErrorLogRequest) {
	if remoteErrorLogSink == nil {
		return
	}
	remoteErrorLogSink(req)
}

func RemoteBilling() bool { return remoteLedger != nil }

// EnableRemoteBilling runs once at startup, before any relay requests.
func EnableRemoteBilling(ledger RemoteQuotaLedger, priceVersion func() string) {
	remoteLedger, remotePriceVersion = ledger, priceVersion
	model.RemoteConsumeLogSink = forwardConsumeLog
}

func DisableRemoteBilling() {
	remoteLedger, remotePriceVersion = nil, nil
	remoteSnapshotStale = nil
	remoteBillingQuery = nil
	remoteErrorLogSink = nil
	model.RemoteConsumeLogSink = nil
}

func forwardConsumeLog(c *gin.Context, row *model.Log) bool {
	session, _ := common.GetContextKeyType[*RemoteBillingSession](c, constant.ContextKeyRemoteBilling)
	if session == nil {
		return true
	}
	session.mu.Lock()
	defer session.mu.Unlock()
	if session.settled == nil {
		return true
	}
	log := &nodebilling.ConsumeLog{
		Username: row.Username, CreatedAt: row.CreatedAt, Content: row.Content,
		TokenName: row.TokenName, ModelName: row.ModelName,
		PromptTokens: row.PromptTokens, CompletionTokens: row.CompletionTokens,
		UseTime: row.UseTime, IsStream: row.IsStream, ChannelId: row.ChannelId,
		Group: row.Group, Ip: row.Ip, RequestId: row.RequestId,
		UpstreamRequestId: row.UpstreamRequestId, Other: row.Other,
	}
	// Large diagnostics (including JSON escaping overhead) must never prevent
	// the consume log and its token counts from traveling with the settlement.
	if len(log.UpstreamRequestId) > 128 {
		log.UpstreamRequestId = ""
	}
	if err := log.Validate(); err != nil {
		log.Content, log.Other = "", ""
	} else if encoded, err := common.Marshal(log); err != nil || len(encoded) > nodebilling.MaxLogBytes {
		log.Content, log.Other = "", ""
	}
	if err := session.ledger.AttachLog(session.holds[0], log); err != nil {
		common.SysError(common.LogText("data node consume log was not attached to its settlement: request_id=%s error=%v", session.holds[0], err))
	}
	return true
}

// RemoteBillingSession is scoped to one relay request. Authorization observes
// request cancellation. Persisting an outcome must survive a disconnected caller.
type RemoteBillingSession struct {
	mu                           sync.Mutex
	ctx                          context.Context
	info                         *relaycommon.RelayInfo
	ledger                       RemoteQuotaLedger
	lang, clientIP, priceVersion string
	holds                        []string
	held                         int
	settlementStarted            bool
	settled                      *int64
	released                     bool
}

func NewRemoteBillingSession(c *gin.Context, info *relaycommon.RelayInfo) *RemoteBillingSession {
	s := &RemoteBillingSession{
		ctx: c.Request.Context(), info: info, ledger: remoteLedger,
		lang: i18n.StatedLang(c), clientIP: c.ClientIP(), priceVersion: remotePriceVersion(),
	}
	common.SetContextKey(c, constant.ContextKeyRemoteBilling, s)
	return s
}

func (s *RemoteBillingSession) ReserveBeforeSubmit(target int) error { return s.Reserve(target) }

func (s *RemoteBillingSession) Reserve(target int) error {
	if err := nodebilling.ValidateQuota("estimated_quota", int64(target)); err != nil {
		return types.NewErrorWithStatusCode(err, types.ErrorCodeModelPriceError, http.StatusBadRequest, types.ErrOptionWithSkipRetry())
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.released || s.settlementStarted {
		return errors.New("data node reservation already closed")
	}
	// First authorization is mandatory even for a zero-priced request.
	if len(s.holds) > 0 && target <= s.held {
		return nil
	}
	priceVersion := s.priceVersion
	// Incremental holds on long-lived sessions (such as Realtime WebSocket turns)
	// use the current local pricing version so an unrelated option update does
	// not terminate the session.
	if len(s.holds) > 0 && remotePriceVersion != nil {
		if latest := remotePriceVersion(); latest != "" {
			priceVersion = latest
		}
	}
	req := nodebilling.ReserveRequest{
		RequestID: nodebilling.NewRequestID(), UserID: s.info.UserId, TokenID: s.info.TokenId,
		Model: s.info.OriginModelName, Group: s.info.UsingGroup, ClientIP: s.clientIP,
		EstimatedQuota: int64(target - s.held), PriceVersion: priceVersion,
	}
	req.TokenProof = req.Proof(s.info.TokenKey)
	r, err := s.ledger.Reserve(s.ctx, req)
	if err != nil {
		return s.reserveError(err, req.EstimatedQuota)
	}
	if r == nil || r.Status != nodebilling.ReservationReserved || r.RequestID != req.RequestID || r.ReservedQuota != req.EstimatedQuota {
		return s.reserveError(errors.New("unexpected data node hold"), req.EstimatedQuota)
	}
	s.holds = append(s.holds, req.RequestID)
	s.held = target
	s.info.FinalPreConsumedQuota = target
	s.info.BillingSource = BillingSourceDataNode
	return nil
}

func (s *RemoteBillingSession) reserveError(err error, required int64) error {
	code, status, message := types.ErrorCodeUpdateDataError, http.StatusServiceUnavailable, i18n.Translate(s.lang, i18n.MsgDatabaseError)
	var control *nodebilling.APIError
	if errors.As(err, &control) {
		switch control.Code {
		case nodebilling.CodeInsufficientQuota:
			code, status = types.ErrorCodeInsufficientUserQuota, http.StatusForbidden
			if control.RemainingQuota != nil {
				message = i18n.Translate(s.lang, i18n.MsgQuotaPreConsumeInsufficient, map[string]any{
					"Remaining": logger.FormatQuota(int(*control.RemainingQuota)), "Required": logger.FormatQuota(int(required)),
				})
			} else {
				message = i18n.Translate(s.lang, i18n.MsgTokenStatusUnavailable)
			}
		case nodebilling.CodeTokenUnavailable, nodebilling.CodeAccountUnavailable:
			code, status, message = types.ErrorCodeAccessDenied, http.StatusUnauthorized, i18n.Translate(s.lang, i18n.MsgTokenInvalid)
		case nodebilling.CodeSubscriptionUnsupported:
			code, status, message = types.ErrorCodeAccessDenied, http.StatusForbidden, i18n.Translate(s.lang, i18n.MsgQuotaDataNodeSubscriptionUnsupported)
		case nodebilling.CodeGroupNotAllowed, nodebilling.CodeModelNotAllowed:
			code, status, message = types.ErrorCodeAccessDenied, http.StatusForbidden, i18n.Translate(s.lang, i18n.MsgRelayRequestRejected)
		case nodebilling.CodeRateLimited:
			code, status, message = types.ErrorCodeAccessDenied, http.StatusTooManyRequests, i18n.Translate(s.lang, i18n.MsgRelayRequestRejected)
		case nodebilling.CodeSnapshotStale:
			if remoteSnapshotStale != nil {
				remoteSnapshotStale()
			}
			code, status, message = types.ErrorCodeUpdateDataError, http.StatusServiceUnavailable, i18n.Translate(s.lang, i18n.MsgDatabaseError)
		}
	}
	return types.NewErrorWithStatusCode(errors.New(message), code, status, types.ErrOptionWithSkipRetry(), types.ErrOptionWithNoRecordErrorLog())
}

func (s *RemoteBillingSession) Settle(actualQuota int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.released || len(s.holds) == 0 {
		return errors.New("missing active data node reservation")
	}
	s.settlementStarted = true
	actual := int64(actualQuota)
	if s.settled != nil {
		if *s.settled != actual {
			return errors.New("conflicting data node settlement")
		}
		return nil
	}
	if err := nodebilling.ValidateQuota("actual_quota", actual); err != nil {
		return err
	}
	if err := s.ledger.EnqueueOutcome(s.holds, &actual, s.info.GetChannelID(), "covered by primary hold"); err != nil {
		return err
	}
	s.settled = &actual
	return nil
}

func (s *RemoteBillingSession) Refund(c *gin.Context) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.settlementStarted || s.released || len(s.holds) == 0 {
		return
	}
	if err := s.ledger.EnqueueOutcome(s.holds, nil, 0, "relay failed before settlement"); err != nil {
		logger.LogError(c, common.LogText("error releasing data node hold: request_id=%s error=%v", s.holds[0], err))
		return
	}
	s.released = true
}

func (s *RemoteBillingSession) NeedsRefund() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !s.settlementStarted && !s.released && len(s.holds) > 0
}

func (s *RemoteBillingSession) GetPreConsumedQuota() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.held
}
