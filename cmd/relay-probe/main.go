package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"mime"
	"net"
	"net/http"
	"os"
	"os/signal"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/router"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/perf_metrics_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

const (
	probePath          = "/v1/chat/completions"
	probeModel         = "gpt-4o-mini"
	probeGroup         = "default"
	probeUserID        = 1
	probeTokenID       = 1
	probeChannelID     = 1
	probeWalletQuota   = 10_000_000
	probeContentMax    = 1 << 20
	probeBodyMax       = probeContentMax + 4<<10
	probeMaxRequests   = 64
	probeMaxConcurrent = 32
	probeMaxTokens     = 128
	probePrompt        = "Count from 1 to 12, separated by spaces."
	probeMaxDuration   = 1800 * time.Second
	probeWriteStall    = 30 * time.Second
)

type probeConfig struct {
	key           string
	listen        string
	duration      time.Duration
	slotInterval  time.Duration
	keepalive     time.Duration
	maxRequests   int
	maxConcurrent int
	maxTokens     int
}

func durationFromEnv(getenv func(string) (string, bool)) (time.Duration, error) {
	raw, ok := getenv("RELAY_PROBE_SECONDS")
	if !ok || raw == "" {
		return 0, nil
	}
	switch raw {
	case "0", "60", "300", "900", "1800":
	default:
		return 0, errors.New("RELAY_PROBE_SECONDS must be 0, 60, 300, 900, or 1800")
	}
	seconds, _ := strconv.Atoi(raw)
	return time.Duration(seconds) * time.Second, nil
}

func keepaliveFromEnv(getenv func(string) (string, bool)) (time.Duration, error) {
	raw, ok := getenv("RELAY_PROBE_KEEPALIVE_SECONDS")
	if !ok || raw == "" {
		return 10 * time.Second, nil
	}
	seconds, err := strconv.Atoi(raw)
	if err != nil || seconds < 1 || seconds > 30 {
		return 0, errors.New("RELAY_PROBE_KEEPALIVE_SECONDS must be 1-30 seconds")
	}
	return time.Duration(seconds) * time.Second, nil
}

func validProbeKey(key string) bool {
	if !strings.HasPrefix(key, "sk-") || len(key) < 32+3 || len(key) > 64+3 {
		return false
	}
	for _, r := range key[3:] {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9') {
			return false
		}
	}
	return true
}

func validateListenAddress(addr string, allowPortZero bool) error {
	host, port, err := net.SplitHostPort(addr)
	if err != nil || host == "" || port == "" {
		return errors.New("--listen requires a loopback IP and port")
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	if ip == nil || !ip.IsLoopback() {
		return errors.New("--listen must be a loopback IP address")
	}
	value, err := parsePort(port)
	if err != nil || value > 65535 || (!allowPortZero && value == 0) {
		return errors.New("invalid --listen port")
	}
	return nil
}

func parsePort(value string) (int, error) {
	port, err := strconv.Atoi(value)
	if err != nil || port < 0 || strconv.Itoa(port) != value {
		return 0, errors.New("invalid port")
	}
	return port, nil
}

func parseConfig(args []string, getenv func(string) (string, bool)) (probeConfig, error) {
	flags := flag.NewFlagSet("relay-probe", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	listen := flags.String("listen", "127.0.0.1:18443", "loopback address for TLS reverse proxy")
	maxRequests := flags.Int("max-requests", probeMaxRequests, "accepted synthetic request cap (1-64)")
	maxConcurrency := flags.Int("max-concurrency", probeMaxConcurrent, "concurrent synthetic request cap (1-32)")
	maxTokens := flags.Int("max-tokens", probeMaxTokens, "per-request output cap (1-128)")
	if err := flags.Parse(args); err != nil {
		return probeConfig{}, err
	}
	if flags.NArg() != 0 {
		return probeConfig{}, errors.New("unexpected positional arguments")
	}
	if err := validateListenAddress(*listen, true); err != nil {
		return probeConfig{}, err
	}
	if *maxRequests < 1 || *maxRequests > probeMaxRequests {
		return probeConfig{}, fmt.Errorf("--max-requests must be between 1 and %d", probeMaxRequests)
	}
	if *maxConcurrency < 1 || *maxConcurrency > probeMaxConcurrent {
		return probeConfig{}, fmt.Errorf("--max-concurrency must be between 1 and %d", probeMaxConcurrent)
	}
	if *maxTokens < 1 || *maxTokens > probeMaxTokens {
		return probeConfig{}, fmt.Errorf("--max-tokens must be between 1 and %d", probeMaxTokens)
	}
	duration, err := durationFromEnv(getenv)
	if err != nil {
		return probeConfig{}, err
	}
	keepalive, err := keepaliveFromEnv(getenv)
	if err != nil {
		return probeConfig{}, err
	}
	key, ok := getenv("RELAY_PROBE_KEY")
	if !ok || !validProbeKey(key) {
		return probeConfig{}, errors.New("RELAY_PROBE_KEY must be a synthetic sk- key (32-64 letters or digits after sk-)")
	}
	return probeConfig{
		key:           key,
		listen:        *listen,
		duration:      duration,
		slotInterval:  30 * time.Second,
		keepalive:     keepalive,
		maxRequests:   *maxRequests,
		maxConcurrent: *maxConcurrency,
		maxTokens:     *maxTokens,
	}, nil
}

func validateProbeBody(raw []byte, maxTokenLimit int) (int, bool) {
	if len(raw) == 0 || len(raw) > probeBodyMax {
		return 0, false
	}
	var top map[string]common.RawMessage
	if err := common.Unmarshal(raw, &top); err != nil || len(top) != 4 {
		return 0, false
	}
	for _, key := range []string{"model", "stream", "max_tokens", "messages"} {
		if _, ok := top[key]; !ok {
			return 0, false
		}
	}
	var modelName string
	if common.Unmarshal(top["model"], &modelName) != nil || modelName != probeModel {
		return 0, false
	}
	var stream bool
	if common.Unmarshal(top["stream"], &stream) != nil || !stream {
		return 0, false
	}
	var maxTokens int
	if common.Unmarshal(top["max_tokens"], &maxTokens) != nil || maxTokens < 1 || maxTokens > maxTokenLimit {
		return 0, false
	}
	var messages []common.RawMessage
	if common.Unmarshal(top["messages"], &messages) != nil || len(messages) != 1 {
		return 0, false
	}
	var message map[string]common.RawMessage
	if common.Unmarshal(messages[0], &message) != nil || len(message) != 2 {
		return 0, false
	}
	roleRaw, hasRole := message["role"]
	contentRaw, hasContent := message["content"]
	if !hasRole || !hasContent {
		return 0, false
	}
	var role, content string
	if common.Unmarshal(roleRaw, &role) != nil || role != "user" ||
		common.Unmarshal(contentRaw, &content) != nil {
		return 0, false
	}
	if !validSyntheticPrompt(content) {
		return 0, false
	}
	return maxTokens, true
}

func validSyntheticPrompt(content string) bool {
	if content == "" || len(content) > probeContentMax || len(content)%len(probePrompt) != 0 {
		return false
	}
	for offset := 0; offset < len(content); offset += len(probePrompt) {
		if content[offset:offset+len(probePrompt)] != probePrompt {
			return false
		}
	}
	return true
}

func credentialMatches(header string, digest [sha256.Size]byte) bool {
	if len(header) < len("Bearer ")+1 || len(header) > 512 {
		return false
	}
	scheme, token, ok := strings.Cut(header, " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") || token == "" || strings.ContainsAny(token, " \t\r\n") {
		return false
	}
	got := sha256.Sum256([]byte(token))
	return subtle.ConstantTimeCompare(got[:], digest[:]) == 1
}

func writeRejected(w http.ResponseWriter, status int, code string) {
	payload, err := common.Marshal(map[string]any{
		"error": map[string]any{
			"message": "relay probe rejected request",
			"type":    code,
		},
	})
	if err != nil {
		payload = []byte(`{"error":{"message":"relay probe rejected request","type":"probe_error"}}`)
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_, _ = w.Write(payload)
}

type deadlineWriter struct {
	http.ResponseWriter
	timeout time.Duration
}

func (w *deadlineWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

func (w *deadlineWriter) arm() {
	if w.timeout > 0 {
		_ = http.NewResponseController(w.ResponseWriter).SetWriteDeadline(time.Now().Add(w.timeout))
	}
}

func (w *deadlineWriter) Write(p []byte) (int, error) {
	w.arm()
	return w.ResponseWriter.Write(p)
}

func (w *deadlineWriter) Flush() {
	w.arm()
	if flusher, ok := w.ResponseWriter.(http.Flusher); ok {
		flusher.Flush()
	}
}

type logScrubber struct {
	mu       sync.Mutex
	out      io.Writer
	literals []string
}

var (
	tokenLogPattern  = regexp.MustCompile(`sk-[A-Za-z0-9_-]{8,}`)
	bearerLogPattern = regexp.MustCompile(`(?i)Bearer\s+[A-Za-z0-9._~+/=-]{8,}`)
)

func newLogScrubber(out io.Writer) *logScrubber {
	return &logScrubber{out: out}
}

func (s *logScrubber) addLiteral(value string) {
	if value == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.literals = append(s.literals, value)
}

func (s *logScrubber) scrub(raw string) string {
	for _, literal := range s.literals {
		raw = strings.ReplaceAll(raw, literal, "[redacted]")
	}
	raw = tokenLogPattern.ReplaceAllString(raw, "[redacted-token]")
	raw = bearerLogPattern.ReplaceAllString(raw, "[redacted-token]")
	return raw
}

func (s *logScrubber) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := io.WriteString(s.out, s.scrub(string(p)))
	if err != nil {
		return 0, err
	}
	return len(p), nil
}

func (s *logScrubber) scrubBytes(p []byte) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.scrub(string(p))
}

func randomHex(n int) (string, error) {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

func memorySQLiteDSN() (string, error) {
	id, err := randomHex(8)
	if err != nil {
		return "", err
	}
	return "file:relay-probe-" + id + "?mode=memory&cache=shared&_pragma=busy_timeout(5000)", nil
}

type probeState struct {
	mu            sync.Mutex
	stopping      bool
	attempted     int64
	accepted      int64
	rejected      int64
	active        int
	peak          int
	maxRequests   int
	maxConcurrent int
}

func (s *probeState) beginAttempt() {
	s.mu.Lock()
	s.attempted++
	s.mu.Unlock()
}

func (s *probeState) reject() {
	s.mu.Lock()
	s.rejected++
	s.mu.Unlock()
}

func (s *probeState) enter() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopping || s.active >= s.maxConcurrent {
		s.rejected++
		return false
	}
	s.active++
	if s.active > s.peak {
		s.peak = s.active
	}
	return true
}

func (s *probeState) leave() {
	s.mu.Lock()
	if s.active > 0 {
		s.active--
	}
	s.mu.Unlock()
}

func (s *probeState) admit() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopping || s.accepted >= int64(s.maxRequests) {
		s.rejected++
		return false
	}
	s.accepted++
	return true
}

func (s *probeState) stopAccepting() {
	s.mu.Lock()
	s.stopping = true
	s.mu.Unlock()
}

func (s *probeState) waitActive(ctx context.Context) bool {
	for {
		s.mu.Lock()
		active := s.active
		s.mu.Unlock()
		if active == 0 {
			return true
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(5 * time.Millisecond):
		}
	}
}

func (s *probeState) snapshot() probeCounts {
	s.mu.Lock()
	defer s.mu.Unlock()
	return probeCounts{
		Attempted: s.attempted,
		Accepted:  s.accepted,
		Rejected:  s.rejected,
		Active:    s.active,
		Peak:      s.peak,
	}
}

type probeCounts struct {
	Attempted int64 `json:"requests_attempted"`
	Accepted  int64 `json:"requests_forwarded"`
	Rejected  int64 `json:"requests_rejected_before_relay"`
	Active    int   `json:"active_at_shutdown"`
	Peak      int   `json:"peak_active"`
}

type baseline struct {
	userQuota          int
	userUsedQuota      int
	userRequests       int
	tokenRemainQuota   int
	tokenUsedQuota     int
	channelUsedQuota   int64
	consumeLogs        int
	consumeLogQuota    int64
	distinctRequestIds int
}

type accountingSummary struct {
	Kind                  string          `json:"kind"`
	SyntheticUpstream     bool            `json:"synthetic_upstream"`
	UpstreamUsageSource   string          `json:"upstream_usage_source"`
	RequestsForwarded     int64           `json:"requests_forwarded"`
	RequestsAttempted     int64           `json:"requests_attempted"`
	RequestsRejected      int64           `json:"requests_rejected_before_relay"`
	ActiveAtShutdown      int             `json:"active_at_shutdown"`
	PeakActive            int             `json:"peak_active"`
	WalletSpent           int64           `json:"wallet_spent"`
	UserUsedQuota         int64           `json:"user_used_quota"`
	UserRequestCount      int64           `json:"user_request_count"`
	TokenSpent            int64           `json:"token_spent"`
	TokenUsedQuota        int64           `json:"token_used_quota"`
	ChannelUsedQuotaDelta int64           `json:"channel_used_quota_delta"`
	ConsumeLogCount       int             `json:"consume_log_count"`
	ConsumeLogQuota       int64           `json:"consume_log_quota"`
	DistinctRequestIDs    int             `json:"distinct_request_ids"`
	Checks                map[string]bool `json:"checks"`
	Consistent            bool            `json:"consistent"`
	Error                 string          `json:"error,omitempty"`
}

type runningProbe struct {
	cfg         probeConfig
	ctx         context.Context
	cancel      context.CancelFunc
	listener    net.Listener
	server      *http.Server
	synthetic   *syntheticServer
	state       *probeState
	keyDigest   [sha256.Size]byte
	logs        *logScrubber
	upstreamKey string
	base        baseline
	restoreEnv  func()
	db          *gorm.DB
	serveErr    chan error
	waitOnce    sync.Once
	summary     accountingSummary
	waitErr     error
}

func hashKey(key string) [sha256.Size]byte {
	return sha256.Sum256([]byte(key))
}

func configureProbeDBPool(db *gorm.DB) error {
	sqlDB, err := db.DB()
	if err != nil {
		return err
	}
	sqlDB.SetMaxOpenConns(1)
	sqlDB.SetMaxIdleConns(1)
	// An in-memory database disappears when its only connection expires.
	// Keep that connection for the whole probe lifetime.
	sqlDB.SetConnMaxLifetime(0)
	sqlDB.SetConnMaxIdleTime(0)
	return nil
}

func startProbe(parent context.Context, cfg probeConfig, logOut io.Writer) (*runningProbe, error) {
	if parent == nil {
		parent = context.Background()
	}
	if logOut == nil {
		logOut = io.Discard
	}
	if !validProbeKey(cfg.key) {
		return nil, errors.New("invalid synthetic probe key")
	}
	if cfg.duration < 0 || cfg.duration > probeMaxDuration {
		return nil, errors.New("invalid stream duration")
	}
	if cfg.slotInterval <= 0 {
		cfg.slotInterval = 30 * time.Second
	}
	if cfg.keepalive < time.Second || cfg.keepalive > 30*time.Second {
		return nil, errors.New("invalid keepalive interval")
	}
	if cfg.maxRequests < 1 || cfg.maxRequests > probeMaxRequests ||
		cfg.maxConcurrent < 1 || cfg.maxConcurrent > probeMaxConcurrent {
		return nil, errors.New("invalid request limits")
	}
	if err := validateListenAddress(cfg.listen, true); err != nil {
		return nil, err
	}
	if cfg.maxTokens < 1 || cfg.maxTokens > probeMaxTokens {
		return nil, errors.New("invalid max_tokens limit")
	}
	ln, err := listenLoopback(cfg.listen)
	if err != nil {
		return nil, err
	}
	p := &runningProbe{
		cfg:      cfg,
		state:    &probeState{maxRequests: cfg.maxRequests, maxConcurrent: cfg.maxConcurrent},
		logs:     newLogScrubber(logOut),
		serveErr: make(chan error, 1),
	}
	p.logs.addLiteral(cfg.key)
	p.logs.addLiteral(strings.TrimPrefix(cfg.key, "sk-"))
	p.logs.addLiteral(probePrompt)
	p.keyDigest = hashKey(cfg.key)
	fail := func(cause error) (*runningProbe, error) {
		if p.synthetic != nil {
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			_ = p.synthetic.Close(ctx)
			cancel()
		}
		if p.db != nil {
			if sqlDB, err := p.db.DB(); err == nil {
				_ = sqlDB.Close()
			}
			p.db = nil
		}
		_ = ln.Close()
		if p.restoreEnv != nil {
			p.restoreEnv()
			p.restoreEnv = nil
		}
		return nil, cause
	}

	dsn, err := memorySQLiteDSN()
	if err != nil {
		return fail(errors.New("could not allocate isolated SQLite database"))
	}
	p.restoreEnv = isolateEnvironment(dsn)
	gin.SetMode(gin.ReleaseMode)
	log.SetOutput(p.logs)
	log.SetFlags(0)
	common.LogWriterMu.Lock()
	gin.DefaultWriter = p.logs
	gin.DefaultErrorWriter = p.logs
	common.LogWriterMu.Unlock()

	sessionSecret, err := randomString(32)
	if err != nil {
		return fail(errors.New("could not generate session secret"))
	}
	cryptoSecret, err := randomString(32)
	if err != nil {
		return fail(errors.New("could not generate crypto secret"))
	}
	common.SessionSecret = sessionSecret
	common.CryptoSecret = cryptoSecret
	common.CryptoSecretConfigured = false
	common.SessionCookieSecure = true
	common.DebugEnabled = false
	common.MemoryCacheEnabled = false
	common.RedisEnabled = false
	common.RDB = nil
	common.BatchUpdateEnabled = false
	common.DataExportEnabled = false
	common.LogConsumeEnabled = true
	common.RetryTimes = 0
	common.IsMasterNode = true
	common.RelayTimeout = 0
	common.RelayResponseHeaderTimeout = 30
	common.RelayIdleConnTimeout = 30
	common.SQLitePath = dsn
	constant.CountToken = true
	constant.GetMediaToken = false
	constant.GetMediaTokenNotStream = false
	constant.ForceStreamOption = false
	constant.StreamingTimeout = int(max(300*time.Second, cfg.duration+120*time.Second) / time.Second)
	constant.StreamScannerMaxBufferMB = 1
	constant.MaxRequestBodyMB = 2
	constant.TaskPluginEnabled = false
	constant.UpdateTask = false
	constant.ErrorLogEnabled = false
	operation_setting.GetGeneralSetting().PingIntervalEnabled = true
	operation_setting.GetGeneralSetting().PingIntervalSeconds = int(cfg.keepalive / time.Second)
	ratio_setting.InitRatioSettings()
	if perf, ok := config.GlobalConfig.Get("perf_metrics_setting").(*perf_metrics_setting.PerfMetricsSetting); ok {
		perf.Enabled = false
	}
	if err := i18n.Init(); err != nil {
		return fail(errors.New("i18n initialization failed"))
	}
	service.InitHttpClient()
	// Direct loopback transport: never inherit a cached proxy decision from
	// the process environment that existed before isolateEnvironment ran.
	if client := service.GetHttpClient(); client != nil {
		if transport, ok := client.Transport.(*http.Transport); ok {
			transport.Proxy = nil
		}
	}

	// Model initialization reads only the explicitly set local SQLite values.
	oldStdout := os.Stdout
	os.Stdout = os.Stderr
	err = model.InitDB()
	os.Stdout = oldStdout
	if err != nil {
		if model.DB != nil {
			if sqlDB, closeErr := model.DB.DB(); closeErr == nil {
				_ = sqlDB.Close()
			}
		}
		return fail(errors.New("isolated database initialization failed"))
	}
	model.LOG_DB = model.DB
	if err := configureProbeDBPool(model.DB); err != nil {
		return fail(errors.New("isolated database pool configuration failed"))
	}
	p.db = model.DB

	upstreamKey, err := randomHex(24)
	if err != nil {
		return fail(errors.New("could not generate synthetic upstream key"))
	}
	p.upstreamKey = "probe-upstream-" + upstreamKey
	p.logs.addLiteral(p.upstreamKey)

	synthetic, err := startSyntheticServer(cfg, p.upstreamKey, p.logs)
	if err != nil {
		return fail(errors.New("synthetic upstream startup failed"))
	}
	p.synthetic = synthetic

	channelKey := p.upstreamKey
	baseURL := synthetic.URL
	if err := seedProbeDatabase(model.DB, baseURL, channelKey, cfg.key); err != nil {
		return fail(errors.New("isolated database seed failed"))
	}
	p.base, err = readSnapshot(model.DB)
	if err != nil {
		return fail(errors.New("isolated baseline snapshot failed"))
	}

	app := gin.New()
	if err := app.SetTrustedProxies(nil); err != nil {
		return fail(errors.New("could not disable proxy trust"))
	}
	app.Use(gin.Recovery(), middleware.RequestId())
	router.SetRelayRouter(app)

	p.ctx, p.cancel = context.WithCancel(parent)
	p.server = &http.Server{
		Handler:           p.gateHandler(app),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       0,
		IdleTimeout:       30 * time.Second,
		MaxHeaderBytes:    16 << 10,
		BaseContext:       func(net.Listener) context.Context { return p.ctx },
		ErrorLog:          log.New(p.logs, "", 0),
		ConnContext: func(ctx context.Context, _ net.Conn) context.Context {
			return ctx
		},
	}
	p.listener = ln
	go func() {
		serveErr := p.server.Serve(ln)
		if errors.Is(serveErr, http.ErrServerClosed) {
			serveErr = nil
		}
		p.serveErr <- serveErr
	}()
	return p, nil
}

func (p *runningProbe) Addr() string {
	if p.listener == nil {
		return ""
	}
	return p.listener.Addr().String()
}

func (p *runningProbe) Stop() {
	if p.cancel != nil {
		p.cancel()
	}
}

func (p *runningProbe) Wait() (accountingSummary, error) {
	p.waitOnce.Do(func() {
		p.summary, p.waitErr = p.shutdownAndSummarize()
	})
	return p.summary, p.waitErr
}

func (p *runningProbe) requestTimeout() time.Duration {
	if p.cfg.duration <= 0 {
		return 15 * time.Second
	}
	return p.cfg.duration + 15*time.Second
}

func (p *runningProbe) gateHandler(app *gin.Engine) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestCtx, requestCancel := context.WithCancel(r.Context())
		defer requestCancel()
		stopCancel := context.AfterFunc(p.ctx, requestCancel)
		defer stopCancel()
		r = r.WithContext(requestCtx)
		p.state.beginAttempt()
		headers := w.Header()
		headers.Set("Cache-Control", "no-store")
		headers.Set("X-Content-Type-Options", "nosniff")
		headers.Set("Referrer-Policy", "no-referrer")
		headers.Set("X-Synthetic-Upstream", "loopback")
		dw := &deadlineWriter{ResponseWriter: w, timeout: probeWriteStall}

		if r.URL.Path != probePath {
			p.state.reject()
			writeRejected(dw, http.StatusNotFound, "not_found")
			return
		}
		if r.Method != http.MethodPost {
			p.state.reject()
			dw.Header().Set("Allow", http.MethodPost)
			writeRejected(dw, http.StatusMethodNotAllowed, "method_not_allowed")
			return
		}
		if r.URL.RawQuery != "" || r.URL.ForceQuery {
			p.state.reject()
			writeRejected(dw, http.StatusBadRequest, "invalid_request")
			return
		}
		if r.Header.Get("Origin") != "" {
			p.state.reject()
			writeRejected(dw, http.StatusForbidden, "forbidden_origin")
			return
		}
		if len(r.Header.Values("Authorization")) != 1 || !credentialMatches(r.Header.Get("Authorization"), p.keyDigest) {
			p.state.reject()
			writeRejected(dw, http.StatusUnauthorized, "unauthorized")
			return
		}
		if r.Header.Get("Content-Encoding") != "" && !strings.EqualFold(r.Header.Get("Content-Encoding"), "identity") {
			p.state.reject()
			writeRejected(dw, http.StatusUnsupportedMediaType, "unsupported_content_encoding")
			return
		}
		mediaType, _, mediaErr := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if mediaErr != nil || !strings.EqualFold(mediaType, "application/json") {
			p.state.reject()
			writeRejected(dw, http.StatusUnsupportedMediaType, "unsupported_media_type")
			return
		}
		if !p.state.enter() {
			writeRejected(dw, http.StatusTooManyRequests, "limit_reached")
			return
		}
		defer p.state.leave()

		// Bound only the request body read, leaving long-lived response writes
		// independent of any connection read deadline.
		_ = http.NewResponseController(dw).SetReadDeadline(time.Now().Add(15 * time.Second))
		body, readErr := io.ReadAll(io.LimitReader(r.Body, probeBodyMax+1))
		_ = http.NewResponseController(dw).SetReadDeadline(time.Time{})
		_ = r.Body.Close()
		if readErr != nil {
			p.state.reject()
			writeRejected(dw, http.StatusBadRequest, "invalid_request")
			return
		}
		if len(body) > probeBodyMax {
			p.state.reject()
			writeRejected(dw, http.StatusRequestEntityTooLarge, "request_too_large")
			return
		}
		if _, ok := validateProbeBody(body, p.cfg.maxTokens); !ok {
			p.state.reject()
			writeRejected(dw, http.StatusBadRequest, "invalid_synthetic_request")
			return
		}
		if !p.state.admit() {
			writeRejected(dw, http.StatusTooManyRequests, "limit_reached")
			return
		}

		requestCtx, cancel := context.WithTimeout(r.Context(), p.requestTimeout())
		defer cancel()
		r = r.WithContext(requestCtx)
		r.Body = io.NopCloser(bytes.NewReader(body))
		r.ContentLength = int64(len(body))
		app.ServeHTTP(dw, r)
	})
}

func (p *runningProbe) shutdownAndSummarize() (accountingSummary, error) {
	var runErr error
	select {
	case <-p.ctx.Done():
	case err := <-p.serveErr:
		if err != nil {
			runErr = errors.New("local listener stopped unexpectedly")
		}
	}
	p.state.stopAccepting()
	p.cancel()

	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 5*time.Second)
	err := p.server.Shutdown(shutdownCtx)
	shutdownCancel()
	if err != nil {
		_ = p.server.Close()
	}
	waitCtx, waitCancel := context.WithTimeout(context.Background(), 3*time.Second)
	p.state.waitActive(waitCtx)
	waitCancel()
	if p.synthetic != nil {
		upstreamCtx, upstreamCancel := context.WithTimeout(context.Background(), 3*time.Second)
		_ = p.synthetic.Close(upstreamCtx)
		upstreamCancel()
	}
	upstreamIdleCtx, upstreamIdleCancel := context.WithTimeout(context.Background(), 2*time.Second)
	p.synthetic.WaitIdle(upstreamIdleCtx)
	upstreamIdleCancel()
	service.ResetProxyClientCache()

	counts := p.state.snapshot()
	summary := accountingSummary{
		Kind:                "relay-probe-summary",
		SyntheticUpstream:   true,
		UpstreamUsageSource: "omitted by synthetic upstream; existing relay estimates locally",
		RequestsForwarded:   counts.Accepted,
		RequestsAttempted:   counts.Attempted,
		RequestsRejected:    counts.Rejected,
		ActiveAtShutdown:    counts.Active,
		PeakActive:          counts.Peak,
		Checks:              map[string]bool{},
	}
	if p.db != nil {
		snap, err := readSnapshot(p.db)
		if err != nil {
			summary.Error = p.logs.scrubBytes([]byte("accounting snapshot failed"))
			summary.Consistent = false
		} else {
			p.fillAccounting(&summary, snap, counts)
		}
	}
	if p.synthetic != nil && p.synthetic.ActiveCount() != 0 {
		summary.Checks["synthetic_upstream_idle"] = false
		summary.Consistent = false
	}
	if runErr != nil {
		summary.Error = runErr.Error()
	}
	if p.restoreEnv != nil {
		p.restoreEnv()
	}
	if model.DB != nil {
		if sqlDB, sqlErr := model.DB.DB(); sqlErr == nil {
			_ = sqlDB.Close()
		}
	}
	return summary, runErr
}

func (p *runningProbe) fillAccounting(summary *accountingSummary, snap baseline, counts probeCounts) {
	walletSpent := int64(p.base.userQuota - snap.userQuota)
	walletUsedDelta := int64(snap.userUsedQuota - p.base.userUsedQuota)
	tokenSpent := int64(p.base.tokenRemainQuota - snap.tokenRemainQuota)
	tokenUsedDelta := int64(snap.tokenUsedQuota - p.base.tokenUsedQuota)
	channelDelta := snap.channelUsedQuota - p.base.channelUsedQuota
	logCount := snap.consumeLogs - p.base.consumeLogs
	logQuota := snap.consumeLogQuota - p.base.consumeLogQuota
	userRequestsDelta := int64(snap.userRequests - p.base.userRequests)
	summary.WalletSpent = walletSpent
	summary.UserUsedQuota = walletUsedDelta
	summary.UserRequestCount = userRequestsDelta
	summary.TokenSpent = tokenSpent
	summary.TokenUsedQuota = tokenUsedDelta
	summary.ChannelUsedQuotaDelta = channelDelta
	summary.ConsumeLogCount = logCount
	summary.ConsumeLogQuota = logQuota
	summary.DistinctRequestIDs = snap.distinctRequestIds - p.base.distinctRequestIds
	summary.Checks = map[string]bool{
		"wallet_delta_matches_logs":   walletSpent == logQuota,
		"user_used_matches_logs":      walletUsedDelta == logQuota,
		"token_spent_matches_logs":    tokenSpent == logQuota,
		"token_used_matches_logs":     tokenUsedDelta == logQuota,
		"channel_delta_matches_logs":  channelDelta == logQuota,
		"log_count_matches_forwarded": int64(logCount) == counts.Accepted,
		"log_request_ids_unique":      summary.DistinctRequestIDs == logCount,
		"user_requests_match_logs":    userRequestsDelta == int64(logCount),
		"positive_charge_for_relay":   counts.Accepted == 0 || logQuota > 0,
		"request_counts_balance":      counts.Attempted == counts.Accepted+counts.Rejected,
		"no_active_requests":          counts.Active == 0,
		"synthetic_upstream_idle":     p.synthetic == nil || p.synthetic.ActiveCount() == 0,
	}
	summary.Consistent = true
	for _, ok := range summary.Checks {
		if !ok {
			summary.Consistent = false
			break
		}
	}
}

func isolateEnvironment(memoryDSN string) func() {
	saved := os.Environ()
	os.Clearenv()
	_ = os.Setenv("SQL_DSN", "local")
	_ = os.Setenv("SQLITE_PATH", memoryDSN)
	return func() {
		os.Clearenv()
		for _, entry := range saved {
			key, value, ok := strings.Cut(entry, "=")
			if ok {
				_ = os.Setenv(key, value)
			}
		}
	}
}

func listenLoopback(addr string) (net.Listener, error) {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, errors.New("could not listen on loopback address")
	}
	tcp, ok := ln.Addr().(*net.TCPAddr)
	if !ok || !tcp.IP.IsLoopback() {
		_ = ln.Close()
		return nil, errors.New("refusing a non-loopback listener")
	}
	return ln, nil
}

func randomString(n int) (string, error) {
	value, err := randomHex((n + 1) / 2)
	if err != nil {
		return "", err
	}
	return value[:n], nil
}

func run() int {
	cfg, err := parseConfig(os.Args[1:], os.LookupEnv)
	if err != nil {
		fmt.Fprintln(os.Stderr, "relay-probe:", err)
		return 2
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	probe, err := startProbe(ctx, cfg, os.Stderr)
	if err != nil {
		fmt.Fprintln(os.Stderr, "relay-probe: startup failed")
		return 1
	}
	fmt.Fprintf(os.Stderr, "relay-probe ready listen=%s synthetic_upstream=loopback\n", probe.Addr())
	summary, waitErr := probe.Wait()
	encoded, encodeErr := common.Marshal(summary)
	if encodeErr != nil {
		fmt.Fprintln(os.Stderr, "relay-probe: summary encoding failed")
		return 1
	}
	fmt.Fprintln(os.Stdout, string(encoded))
	if waitErr != nil || !summary.Consistent {
		return 1
	}
	return 0
}

func main() {
	os.Exit(run())
}
