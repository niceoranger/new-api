package controlplane

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/nodebilling"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/billing_setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"gorm.io/gorm"
)

const (
	reservePath = "/internal/data-node/v1/reserve"
	settlePath  = "/internal/data-node/v1/settle"
	releasePath = "/internal/data-node/v1/release"
)

type Handler struct {
	secrets              map[string][]byte
	scopes               map[string]NodeScope
	maxOpenHolds         int
	maxRequestsPerMinute int
	now                  func() time.Time
	errorLogLimiter      common.InMemoryRateLimiter
	errorLogLimiterOnce  sync.Once
	errorLogSeenMu       sync.Mutex
	errorLogSeen         map[string]int64
}

func NewHandler(secrets map[string][]byte, scopes ...map[string]NodeScope) (*Handler, error) {
	validated := make(map[string][]byte, len(secrets))
	for nodeID, secret := range secrets {
		if err := nodebilling.ValidateNodeID(nodeID); err != nil {
			return nil, fmt.Errorf("invalid data node id: %w", err)
		}
		if len(secret) < 32 {
			return nil, errors.New("data node secret must contain at least 32 bytes")
		}
		copySecret := append([]byte(nil), secret...)
		validated[nodeID] = copySecret
	}
	if len(validated) == 0 {
		return nil, errors.New("at least one data node secret is required")
	}
	h := &Handler{secrets: validated, now: time.Now}
	if len(scopes) > 0 {
		h.scopes = scopes[0]
	}
	return h, nil
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	defer func() {
		if rec := recover(); rec != nil {
			common.SysError(common.LogText("panic in data node control API path=%s: %v", r.URL.Path, rec))
			writeError(w, http.StatusInternalServerError, "internal_error", "internal error")
		}
	}()
	body, err := readBody(w, r)
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeError(w, http.StatusRequestEntityTooLarge, nodebilling.CodeRequestTooLarge, "request body too large")
		} else {
			writeError(w, http.StatusBadRequest, nodebilling.CodeInvalidRequest, "invalid request body")
		}
		return
	}
	nodeID := r.Header.Get(nodebilling.HeaderNodeID)
	secret, ok := h.secrets[nodeID]
	if !ok {
		writeError(w, http.StatusUnauthorized, nodebilling.CodeUnauthorized, "invalid data node credentials")
		return
	}
	if err := nodebilling.VerifyRequest(secret, nodeID, r.Header.Get(nodebilling.HeaderTimestamp), r.Method, r.URL.Path, body, r.Header.Get(nodebilling.HeaderSignature), h.now()); err != nil {
		writeError(w, http.StatusUnauthorized, nodebilling.CodeUnauthorized, "invalid data node credentials")
		return
	}

	switch {
	case r.Method == http.MethodPost && r.URL.Path == reservePath:
		h.reserve(w, r, nodeID, body)
	case r.Method == http.MethodPost && r.URL.Path == settlePath:
		h.settle(w, r, nodeID, body)
	case r.Method == http.MethodPost && r.URL.Path == releasePath:
		h.release(w, r, nodeID, body)
	case r.Method == http.MethodPost && r.URL.Path == nodebilling.SnapshotPath:
		h.snapshot(w, r, nodeID, secret, body)
	case r.Method == http.MethodPost && r.URL.Path == nodebilling.BillingSummaryPath:
		h.billingSummary(w, r, nodeID, body)
	case r.Method == http.MethodPost && r.URL.Path == nodebilling.ErrorLogPath:
		h.errorLog(w, r, nodeID, body)
	case r.URL.Path == reservePath || r.URL.Path == settlePath || r.URL.Path == releasePath ||
		r.URL.Path == nodebilling.SnapshotPath || r.URL.Path == nodebilling.BillingSummaryPath || r.URL.Path == nodebilling.ErrorLogPath:
		w.Header().Set("Allow", http.MethodPost)
		writeError(w, http.StatusMethodNotAllowed, nodebilling.CodeMethodNotAllowed, "method not allowed")
	default:
		writeError(w, http.StatusNotFound, nodebilling.CodeNotFound, "not found")
	}
}

func readBody(w http.ResponseWriter, r *http.Request) ([]byte, error) {
	if r.Body == nil {
		return nil, nil
	}
	r.Body = http.MaxBytesReader(w, r.Body, nodebilling.MaxBodyBytes+1)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		return nil, err
	}
	if len(body) > nodebilling.MaxBodyBytes {
		return nil, &http.MaxBytesError{Limit: nodebilling.MaxBodyBytes}
	}
	return body, nil
}

func decodeJSONRequest(w http.ResponseWriter, r *http.Request, body []byte, dst any) bool {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || !strings.EqualFold(mediaType, "application/json") {
		writeError(w, http.StatusUnsupportedMediaType, nodebilling.CodeUnsupportedMediaType, "application/json is required")
		return false
	}
	if err := common.Unmarshal(body, dst); err != nil {
		writeError(w, http.StatusBadRequest, nodebilling.CodeInvalidRequest, "invalid request")
		return false
	}
	return true
}

func (h *Handler) reserve(w http.ResponseWriter, r *http.Request, nodeID string, body []byte) {
	var req nodebilling.ReserveRequest
	if !decodeJSONRequest(w, r, body, &req) {
		return
	}
	if err := req.Validate(); err != nil {
		writeError(w, http.StatusBadRequest, nodebilling.CodeInvalidRequest, err.Error())
		return
	}
	scope := h.scopeFor(nodeID)
	req.ScopeDenied = !userInScope(scope, req.UserID)
	if scope != nil {
		req.ExpectedPriceVersion = nodebilling.PriceVersion(model.DataNodeOptions(), constant.CountToken)
	}
	req.MaxOpenHolds = h.maxOpenHolds
	req.MaxRequestsPerMinute = h.maxRequestsPerMinute
	req.AllowZeroBalance = req.EstimatedQuota == 0 &&
		!operation_setting.GetQuotaSetting().EnableFreeModelPreConsume &&
		isFreeDataNodeModel(req.Model, req.Group)
	reservation, err := model.ReserveDataNodeQuota(nodeID, req, validateReservePrincipal(req))
	if err != nil {
		writeModelError(w, nodeID, req.RequestID, err)
		return
	}
	writeReservation(w, reservation)
}

func isFreeDataNodeModel(modelName, group string) bool {
	if ratio_setting.ContainsGroupRatio(group) && ratio_setting.GetGroupRatio(group) == 0 {
		return true
	}
	if billing_setting.GetBillingMode(modelName) == billing_setting.BillingModeTieredExpr {
		return false
	}
	if price, ok := ratio_setting.GetModelPrice(modelName, false); ok {
		return price == 0
	}
	if ratio, ok, _ := ratio_setting.GetModelRatio(modelName); ok {
		return ratio == 0
	}
	return false
}

func (h *Handler) settle(w http.ResponseWriter, r *http.Request, nodeID string, body []byte) {
	var req nodebilling.SettleRequest
	if !decodeJSONRequest(w, r, body, &req) {
		return
	}
	if err := req.Validate(); err != nil {
		writeError(w, http.StatusBadRequest, nodebilling.CodeInvalidRequest, err.Error())
		return
	}
	scope := h.scopeFor(nodeID)
	if !channelInScope(scope, req.ChannelID) || (req.Log != nil && !channelInScope(scope, req.Log.ChannelId)) {
		common.SysError(common.LogText("data node settle rejected: channel outside scope node=%s request_id=%s channel_id=%d", nodeID, req.RequestID, req.ChannelID))
		writeError(w, http.StatusForbidden, "channel_out_of_scope", "channel is outside node scope")
		return
	}
	outcome, err := model.SettleDataNodeQuotaWithResult(nodeID, req)
	if err != nil {
		writeModelError(w, nodeID, req.RequestID, err)
		return
	}
	reservation := outcome.Reservation
	if outcome.Applied && outcome.UserBalanceAfter < outcome.UserBalanceBefore {
		service.NotifyUserQuotaAfterDataNodeSettlement(reservation.UserID, outcome.UserBalanceBefore, outcome.UserBalanceAfter)
	}
	if err := model.RecordDataNodeConsumeLog(reservation, req.Log); err != nil {
		// The hold is settled. The response still fails so the data node sends
		// the log again; the repeated settlement is idempotent.
		common.SysError(common.LogText("data node consume log was not stored: node=%s request_id=%s error=%v", nodeID, req.RequestID, err))
		writeError(w, http.StatusInternalServerError, "internal_error", "consume log was not stored")
		return
	}
	writeReservation(w, reservation)
}

func (h *Handler) release(w http.ResponseWriter, r *http.Request, nodeID string, body []byte) {
	var req nodebilling.ReleaseRequest
	if !decodeJSONRequest(w, r, body, &req) {
		return
	}
	if err := req.Validate(); err != nil || req.Reason == nodebilling.ExpiredReleaseReason {
		writeError(w, http.StatusBadRequest, nodebilling.CodeInvalidRequest, "invalid release request")
		return
	}
	reservation, err := model.ReleaseDataNodeQuota(nodeID, req)
	if err != nil {
		writeModelError(w, nodeID, req.RequestID, err)
		return
	}
	writeReservation(w, reservation)
}

func (h *Handler) billingSummary(w http.ResponseWriter, r *http.Request, nodeID string, body []byte) {
	var req nodebilling.BillingSummaryRequest
	if !decodeJSONRequest(w, r, body, &req) {
		return
	}
	if err := req.Validate(); err != nil {
		writeError(w, http.StatusBadRequest, nodebilling.CodeInvalidRequest, err.Error())
		return
	}
	if !userInScope(h.scopeFor(nodeID), req.UserID) {
		writeError(w, http.StatusForbidden, nodebilling.CodeAccountUnavailable, "account is unavailable")
		return
	}
	var user model.User
	if err := model.DB.Where("id = ? AND status = ?", req.UserID, common.UserStatusEnabled).First(&user).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			writeError(w, http.StatusForbidden, nodebilling.CodeAccountUnavailable, "account is unavailable")
			return
		}
		writeError(w, http.StatusInternalServerError, "internal_error", "internal error")
		return
	}
	var token model.Token
	if err := model.DB.Where("id = ? AND user_id = ? AND status = ?", req.TokenID, req.UserID, common.TokenStatusEnabled).First(&token).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			writeError(w, http.StatusUnauthorized, nodebilling.CodeTokenUnavailable, "token is unavailable")
			return
		}
		writeError(w, http.StatusInternalServerError, "internal_error", "internal error")
		return
	}
	if (token.ExpiredTime != -1 && token.ExpiredTime < h.now().Unix()) || !nodebilling.VerifyBillingSummaryProof(req, token.Key) {
		writeError(w, http.StatusUnauthorized, nodebilling.CodeTokenUnavailable, "token is unavailable")
		return
	}
	summary := &nodebilling.BillingSummary{
		QuotaDisplayType: operation_setting.GetQuotaDisplayType(),
		QuotaPerUnit:     common.QuotaPerUnit,
		USDExchangeRate:  operation_setting.USDExchangeRate,
	}
	if common.DisplayTokenStatEnabled {
		summary.RemainQuota = token.RemainQuota
		summary.UsedQuota = token.UsedQuota
		summary.UnlimitedQuota = token.UnlimitedQuota
		if token.ExpiredTime > 0 {
			summary.ExpiredTime = token.ExpiredTime
		}
	} else {
		summary.RemainQuota = user.Quota
		summary.UsedQuota = user.UsedQuota
	}
	writeJSON(w, http.StatusOK, nodebilling.Response{Summary: summary})
}

func (h *Handler) errorLog(w http.ResponseWriter, r *http.Request, nodeID string, body []byte) {
	var req nodebilling.ErrorLogRequest
	if !decodeJSONRequest(w, r, body, &req) {
		return
	}
	if err := req.Validate(); err != nil {
		writeError(w, http.StatusBadRequest, nodebilling.CodeInvalidRequest, err.Error())
		return
	}
	scope := h.scopeFor(nodeID)
	if (req.UserID == 0 && scope != nil && !scope.AllUsers) || (req.UserID > 0 && !userInScope(scope, req.UserID)) {
		writeError(w, http.StatusForbidden, nodebilling.CodeAccountUnavailable, "account is unavailable")
		return
	}
	if !channelInScope(scope, req.ChannelID) {
		writeError(w, http.StatusForbidden, "channel_out_of_scope", "channel is outside node scope")
		return
	}
	// Deduplicate replayed signed error-log requests within the signature window
	// and cap per-node ingestion rate so a captured request cannot flood LOG_DB.
	sigKey := nodeID + ":" + r.Header.Get(nodebilling.HeaderTimestamp) + ":" + r.Header.Get(nodebilling.HeaderSignature)
	if h.seenErrorLog(sigKey) {
		writeJSON(w, http.StatusOK, nodebilling.Response{})
		return
	}
	h.errorLogLimiterOnce.Do(func() { h.errorLogLimiter.Init(2 * time.Minute) })
	if !h.errorLogLimiter.Request("dn_errlog:"+nodeID, 600, 60) {
		writeError(w, http.StatusTooManyRequests, nodebilling.CodeRateLimited, "error log rate limit exceeded")
		return
	}
	if constant.ErrorLogEnabled {
		if err := model.RecordDataNodeErrorLog(nodeID, req); err != nil {
			common.SysError(common.LogText("data node error log was not stored: node=%s request_id=%s error=%v", nodeID, req.RequestID, err))
			writeError(w, http.StatusInternalServerError, "internal_error", "error log was not stored")
			return
		}
	}
	writeJSON(w, http.StatusOK, nodebilling.Response{})
}

func validateReservePrincipal(req nodebilling.ReserveRequest) model.DataNodePrincipalCheck {
	return func(user *model.User, token *model.Token) error {
		if token.Group == "auto" {
			var allowed []string
			if token.AutoGroups == "" {
				allowed = service.GetUserAutoGroup(user.Group)
			} else {
				parsed, err := token.GetAutoGroups()
				if err != nil {
					return model.ErrDataNodeGroupNotAllowed
				}
				allowed = service.FilterUserTokenAutoGroups(user.Group, parsed)
			}
			if !slices.Contains(allowed, req.Group) {
				return model.ErrDataNodeGroupNotAllowed
			}
		} else {
			group := user.Group
			if token.Group != "" {
				if !service.GroupInUserUsableGroups(user.Group, token.Group) {
					return model.ErrDataNodeGroupNotAllowed
				}
				if !ratio_setting.ContainsGroupRatio(token.Group) {
					return model.ErrDataNodeGroupNotAllowed
				}
				group = token.Group
			}
			if req.Group != group {
				return model.ErrDataNodeGroupNotAllowed
			}
		}
		if req.TokenProof == "" || !nodebilling.VerifyTokenProof(req, token.Key) {
			return model.ErrDataNodeTokenUnavailable
		}
		if allowIPs := token.GetIpLimits(); len(allowIPs) > 0 {
			ip := net.ParseIP(req.ClientIP)
			if ip == nil || !common.IsIpInCIDRList(ip, allowIPs) {
				return model.ErrDataNodeTokenUnavailable
			}
		}
		if token.ModelLimitsEnabled {
			limits := token.GetModelLimitsMap()
			if !limits[req.Model] &&
				!limits[ratio_setting.FormatMatchingModelName(req.Model)] &&
				!limits[ratio_setting.RoutingMatchModelName(req.Model)] {
				return model.ErrDataNodeModelNotAllowed
			}
		}
		return nil
	}
}

func writeReservation(w http.ResponseWriter, reservation *model.DataNodeReservation) {
	writeJSON(w, http.StatusOK, nodebilling.Response{Reservation: model.DataNodeReservationToWire(reservation)})
}

func writeModelError(w http.ResponseWriter, nodeID, requestID string, err error) {
	switch {
	case errors.Is(err, model.ErrDataNodeAccountUnavailable):
		writeError(w, http.StatusForbidden, nodebilling.CodeAccountUnavailable, "account is unavailable")
	case errors.Is(err, model.ErrDataNodeTokenUnavailable):
		writeError(w, http.StatusUnauthorized, nodebilling.CodeTokenUnavailable, "token is unavailable")
	case errors.Is(err, model.ErrDataNodeQuotaInsufficient):
		insufficient := &nodebilling.APIError{Code: nodebilling.CodeInsufficientQuota, Message: "insufficient quota"}
		var refused *model.DataNodeQuotaInsufficient
		if errors.As(err, &refused) {
			remaining := refused.UserQuota
			insufficient.RemainingQuota = &remaining
		}
		writeJSON(w, http.StatusForbidden, nodebilling.Response{Error: insufficient})
	case errors.Is(err, model.ErrDataNodeGroupNotAllowed):
		writeError(w, http.StatusForbidden, nodebilling.CodeGroupNotAllowed, "group is not allowed")
	case errors.Is(err, model.ErrDataNodeModelNotAllowed):
		writeError(w, http.StatusForbidden, nodebilling.CodeModelNotAllowed, "model is not allowed")
	case errors.Is(err, model.ErrDataNodeReservationNotFound):
		writeError(w, http.StatusNotFound, nodebilling.CodeReservationNotFound, "reservation not found")
	case errors.Is(err, model.ErrDataNodeReservationConflict):
		writeError(w, http.StatusConflict, nodebilling.CodeReservationConflict, "request conflicts with an existing reservation")
	case errors.Is(err, model.ErrDataNodeReservationInvalid):
		writeError(w, http.StatusConflict, nodebilling.CodeReservationStateInvalid, "reservation state does not allow this operation")
	case errors.Is(err, model.ErrDataNodeQuotaOverflow):
		writeError(w, http.StatusConflict, nodebilling.CodeQuotaOverflow, "quota update would overflow")
	case errors.Is(err, model.ErrDataNodeRateLimited):
		writeError(w, http.StatusTooManyRequests, nodebilling.CodeRateLimited, "too many reservation requests")
	case errors.Is(err, model.ErrDataNodeSnapshotStale):
		writeError(w, http.StatusConflict, nodebilling.CodeSnapshotStale, "pricing snapshot is stale")
	case errors.Is(err, model.ErrDataNodeSubscriptionUnsupported):
		writeError(w, http.StatusForbidden, nodebilling.CodeSubscriptionUnsupported, "subscription billing is not supported on data nodes")
	case errors.Is(err, gorm.ErrRecordNotFound):
		writeError(w, http.StatusNotFound, "reservation_not_found", "reservation not found")
	default:
		common.SysError(common.LogText("data node control request failed: node=%s request_id=%s error=%v", nodeID, requestID, err))
		writeError(w, http.StatusInternalServerError, "internal_error", "internal error")
	}
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, nodebilling.Response{Error: &nodebilling.APIError{Code: code, Message: message}})
}

func writeJSON(w http.ResponseWriter, status int, response nodebilling.Response) {
	payload, err := common.Marshal(response)
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_, _ = w.Write(payload)
}

// Server is the loopback-only internal control API used by data nodes.
type Server struct {
	httpServer *http.Server
	listener   net.Listener
	cancel     context.CancelFunc
	sweepWG    sync.WaitGroup
}

func (h *Handler) seenErrorLog(key string) bool {
	now := h.now().Unix()
	const ttlSeconds = 360
	h.errorLogSeenMu.Lock()
	defer h.errorLogSeenMu.Unlock()
	if h.errorLogSeen == nil {
		h.errorLogSeen = make(map[string]int64, 128)
	}
	if exp, ok := h.errorLogSeen[key]; ok && exp > now {
		return true
	}
	if len(h.errorLogSeen) >= 10000 {
		for k, exp := range h.errorLogSeen {
			if exp <= now {
				delete(h.errorLogSeen, k)
			}
		}
		if len(h.errorLogSeen) >= 10000 {
			clear(h.errorLogSeen)
		}
	}
	h.errorLogSeen[key] = now + ttlSeconds
	return false
}

const (
	defaultReservationTTLSeconds = 21600
	reservationSweepInterval     = 5 * time.Minute
	reservationSweepBatch        = 200
)

func reservationTTLFromEnv() (int64, error) {
	raw := strings.TrimSpace(os.Getenv("DATA_NODE_RESERVATION_TTL_SECONDS"))
	if raw == "" {
		return defaultReservationTTLSeconds, nil
	}
	ttl, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || ttl < 300 || ttl > 7*24*3600 {
		return 0, errors.New("DATA_NODE_RESERVATION_TTL_SECONDS must be between 300 and 604800")
	}
	return ttl, nil
}

func nonNegativeIntEnv(name string, maxValue int) (int, error) {
	raw := strings.TrimSpace(os.Getenv(name))
	if raw == "" {
		return 0, nil
	}
	value, err := strconv.Atoi(raw)
	if err != nil || value < 0 || value > maxValue {
		return 0, fmt.Errorf("%s must be between 0 and %d", name, maxValue)
	}
	return value, nil
}

func runReservationSweeper(ctx context.Context, ttl int64) {
	var sweeper model.DataNodeReservationSweeper
	sweep := func() {
		if model.DB == nil {
			return
		}
		released, err := sweeper.Sweep(time.Now().Unix(), ttl, reservationSweepBatch)
		if released > 0 {
			common.SysLog(common.LogText("released %d expired data node reservations", released))
		}
		if err != nil {
			common.SysError(common.LogText("data node expired reservation sweep failed: %v", err))
		}
	}
	sweep()
	ticker := time.NewTicker(reservationSweepInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			sweep()
		}
	}
}

// StartFromEnv starts the internal control API only when
// CONTROL_INTERNAL_LISTEN is configured. DATA_NODE_SECRETS is a JSON object
// mapping node IDs to secrets of at least 32 bytes. The listener must be on a
// loopback address; an authenticated TLS tunnel belongs in front of it.
func StartFromEnv() (*Server, error) {
	listenAddr := strings.TrimSpace(os.Getenv("CONTROL_INTERNAL_LISTEN"))
	if listenAddr == "" {
		return nil, nil
	}
	host, port, err := net.SplitHostPort(listenAddr)
	if err != nil {
		return nil, errors.New("CONTROL_INTERNAL_LISTEN must be host:port")
	}
	if host == "localhost" {
		host = "127.0.0.1"
		listenAddr = net.JoinHostPort(host, port)
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	if ip == nil || !ip.IsLoopback() {
		return nil, errors.New("CONTROL_INTERNAL_LISTEN must bind a loopback address")
	}
	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		return nil, errors.New("ClickHouse log storage is not supported with the data node control API")
	}
	reservationTTL, err := reservationTTLFromEnv()
	if err != nil {
		return nil, err
	}
	rawSecrets := strings.TrimSpace(os.Getenv("DATA_NODE_SECRETS"))
	if rawSecrets == "" {
		return nil, errors.New("DATA_NODE_SECRETS is required when CONTROL_INTERNAL_LISTEN is set")
	}
	var parsed map[string]string
	if err := common.UnmarshalJsonStr(rawSecrets, &parsed); err != nil {
		return nil, errors.New("DATA_NODE_SECRETS must be a JSON object")
	}
	secrets := make(map[string][]byte, len(parsed))
	for nodeID, secret := range parsed {
		secrets[nodeID] = []byte(secret)
	}
	scopes, err := parseNodeScopes(secrets, os.Getenv("DATA_NODE_SCOPES"))
	if err != nil {
		return nil, err
	}
	maxOpenHolds, err := nonNegativeIntEnv("DATA_NODE_MAX_OPEN_HOLDS", 100000)
	if err != nil {
		return nil, err
	}
	maxRPM, err := nonNegativeIntEnv("DATA_NODE_MAX_REQUESTS_PER_MINUTE", 100000)
	if err != nil {
		return nil, err
	}
	handler, err := NewHandler(secrets, scopes)
	if err != nil {
		return nil, err
	}
	handler.maxOpenHolds = maxOpenHolds
	handler.maxRequestsPerMinute = maxRPM
	ln, err := net.Listen("tcp", listenAddr)
	if err != nil {
		return nil, err
	}
	server := &Server{
		listener: ln,
		httpServer: &http.Server{
			Handler:           handler,
			ReadHeaderTimeout: 5 * time.Second,
			ReadTimeout:       15 * time.Second,
			WriteTimeout:      15 * time.Second,
			IdleTimeout:       60 * time.Second,
			MaxHeaderBytes:    16 << 10,
		},
	}
	sweepCtx, cancel := context.WithCancel(context.Background())
	server.cancel = cancel
	if common.IsMasterNode {
		server.sweepWG.Go(func() { runReservationSweeper(sweepCtx, reservationTTL) })
	}
	go func() {
		if err := server.httpServer.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			common.SysError(common.LogText("data node control server stopped unexpectedly: %v", err))
		}
	}()
	common.SysLog(common.LogText("data node control API listening on %s", ln.Addr().String()))
	return server, nil
}

func (s *Server) Addr() string {
	if s == nil || s.listener == nil {
		return ""
	}
	return s.listener.Addr().String()
}

func (s *Server) Shutdown(ctx context.Context) error {
	if s == nil || s.httpServer == nil {
		return nil
	}
	if s.cancel != nil {
		s.cancel()
	}
	err := s.httpServer.Shutdown(ctx)
	s.sweepWG.Wait()
	return err
}
