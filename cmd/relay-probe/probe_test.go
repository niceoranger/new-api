package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func testEnv(values map[string]string) func(string) (string, bool) {
	return func(key string) (string, bool) {
		value, ok := values[key]
		return value, ok
	}
}

func testConfig(t *testing.T, key string, duration, beat, keepalive time.Duration, maxRequests, maxConcurrent, maxTokens int) probeConfig {
	cfg, err := parseConfig([]string{
		"--listen", "127.0.0.1:0",
		"--max-requests", fmt.Sprintf("%d", maxRequests),
		"--max-concurrency", fmt.Sprintf("%d", maxConcurrent),
		"--max-tokens", fmt.Sprintf("%d", maxTokens),
	}, testEnv(map[string]string{"RELAY_PROBE_KEY": key}))
	require.NoError(t, err)
	cfg.duration = duration
	cfg.slotInterval = beat
	cfg.keepalive = keepalive
	return cfg
}

func testKey(seed byte) string {
	return "sk-" + strings.Repeat(string(seed), 48)
}

func TestParseConfigAndLoopbackBounds(t *testing.T) {
	validKey := testKey('a')
	for _, tc := range []struct {
		seconds string
		want    time.Duration
	}{
		{"", 0}, {"0", 0}, {"60", 60 * time.Second}, {"300", 300 * time.Second},
		{"900", 900 * time.Second}, {"1800", 1800 * time.Second},
	} {
		cfg, err := parseConfig(nil, testEnv(map[string]string{
			"RELAY_PROBE_KEY": validKey, "RELAY_PROBE_SECONDS": tc.seconds,
			"RELAY_PROBE_KEEPALIVE_SECONDS": "15",
		}))
		require.NoError(t, err)
		assert.Equal(t, tc.want, cfg.duration)
		assert.Equal(t, 15*time.Second, cfg.keepalive)
		assert.Equal(t, 30*time.Second, cfg.slotInterval)
	}
	base := map[string]string{"RELAY_PROBE_KEY": validKey}
	for _, args := range [][]string{
		{"--listen", "0.0.0.0:18443"},
		{"--listen", ":18443"},
		{"--listen", "example.com:18443"},
		{"--listen", "127.0.0.1:notaport"},
		{"--max-requests", "0"},
		{"--max-requests", "65"},
		{"--max-concurrency", "0"},
		{"--max-concurrency", "33"},
		{"--max-tokens", "0"},
		{"--max-tokens", "129"},
		{"unexpected"},
	} {
		_, err := parseConfig(args, testEnv(base))
		assert.Error(t, err, "args=%v", args)
	}
	for _, env := range []map[string]string{
		{},
		{"RELAY_PROBE_KEY": "not-sk"},
		{"RELAY_PROBE_KEY": "sk-short"},
		{"RELAY_PROBE_KEY": "sk-" + strings.Repeat("a", 65)},
		{"RELAY_PROBE_KEY": "sk-" + strings.Repeat("a", 31)},
		{"RELAY_PROBE_KEY": "sk-" + strings.Repeat("a", 47) + "-"},
	} {
		_, err := parseConfig(nil, testEnv(env))
		assert.Error(t, err)
	}
	for _, env := range []map[string]string{
		{"RELAY_PROBE_KEY": validKey, "RELAY_PROBE_SECONDS": "1"},
		{"RELAY_PROBE_KEY": validKey, "RELAY_PROBE_SECONDS": "3600"},
		{"RELAY_PROBE_KEY": validKey, "RELAY_PROBE_KEEPALIVE_SECONDS": "0"},
		{"RELAY_PROBE_KEY": validKey, "RELAY_PROBE_KEEPALIVE_SECONDS": "31"},
	} {
		_, err := parseConfig(nil, testEnv(env))
		assert.Error(t, err)
	}
	assert.True(t, validProbeKey(validKey))
	assert.False(t, validProbeKey("sk-"+strings.Repeat("a", 31)))
}

func probePayload(t *testing.T, content string, maxTokens int) []byte {
	t.Helper()
	payload := map[string]any{
		"model": probeModel, "stream": true, "max_tokens": maxTokens,
		"messages": []map[string]any{{"role": "user", "content": content}},
	}
	raw, err := common.Marshal(payload)
	require.NoError(t, err)
	return raw
}

func TestValidateProbeBodySyntheticContract(t *testing.T) {
	raw := probePayload(t, probePrompt, 32)
	got, ok := validateProbeBody(raw, probeMaxTokens)
	require.True(t, ok)
	assert.Equal(t, 32, got)
	repeated := probePayload(t, strings.Repeat(probePrompt, 3), 32)
	_, ok = validateProbeBody(repeated, probeMaxTokens)
	assert.True(t, ok, "repeated fixed prompt is allowed without separators")
	_, ok = validateProbeBody(raw, 31)
	assert.False(t, ok, "configured max_tokens limit is enforced")

	var base map[string]common.RawMessage
	require.NoError(t, common.Unmarshal(raw, &base))
	reject := func(mutate func(map[string]common.RawMessage)) {
		t.Helper()
		copyMap := map[string]common.RawMessage{}
		for key, value := range base {
			copyMap[key] = value
		}
		mutate(copyMap)
		encoded, err := common.Marshal(copyMap)
		require.NoError(t, err)
		_, ok := validateProbeBody(encoded, probeMaxTokens)
		assert.False(t, ok)
	}
	reject(func(m map[string]common.RawMessage) { m["tools"] = []byte(`[{"type":"function"}]`) })
	reject(func(m map[string]common.RawMessage) { m["stream_options"] = []byte(`{"include_usage":false}`) })
	reject(func(m map[string]common.RawMessage) { m["model"] = []byte(`"gpt-4o"`) })
	reject(func(m map[string]common.RawMessage) { m["stream"] = []byte(`false`) })
	reject(func(m map[string]common.RawMessage) { m["max_tokens"] = []byte(`0`) })
	reject(func(m map[string]common.RawMessage) { m["max_tokens"] = []byte(`129`) })
	reject(func(m map[string]common.RawMessage) { delete(m, "max_tokens") })
	reject(func(m map[string]common.RawMessage) { m["messages"] = []byte(`[]`) })
	reject(func(m map[string]common.RawMessage) {
		m["messages"] = []byte(`[{"role":"user","content":"hello"}]`)
	})
	reject(func(m map[string]common.RawMessage) {
		m["messages"] = []byte(`[{"role":"user","content":[{"type":"image_url","image_url":{"url":"http://127.0.0.1/x"}}]}]`)
	})
	reject(func(m map[string]common.RawMessage) {
		m["messages"] = []byte(`[{"role":"user","content":[{"type":"text","text":"Count from 1 to 12, separated by spaces."}]}]`)
	})
	reject(func(m map[string]common.RawMessage) {
		m["messages"] = []byte(`[{"role":"user","content":"Count from 1 to 12, separated by spaces."},{"role":"user","content":"x"}]`)
	})
	tooBig := probePayload(t, strings.Repeat("x", probeBodyMax+1), 1)
	_, ok = validateProbeBody(tooBig, probeMaxTokens)
	assert.False(t, ok)
}

func TestSyntheticScheduleFramesAndKeyComparison(t *testing.T) {
	for _, duration := range []time.Duration{60 * time.Second, 300 * time.Second, 900 * time.Second, 1800 * time.Second} {
		sched := makeSyntheticSchedule(duration, 30*time.Second, 128)
		assert.LessOrEqual(t, sched.slots, 61)
		assert.LessOrEqual(t, sched.contentSlots, 128)
		assert.Equal(t, duration, time.Duration(sched.slots-1)*sched.interval)
	}
	quick := makeSyntheticSchedule(0, 30*time.Second, 5)
	assert.Equal(t, 5, quick.slots)
	assert.Zero(t, quick.interval)
	clamped := makeSyntheticSchedule(0, 30*time.Second, 128)
	assert.Equal(t, 12, clamped.slots)
	frames, err := newSyntheticFrames(3)
	require.NoError(t, err)
	require.Len(t, frames.contents, 3)
	for _, frame := range append(append([][]byte{}, frames.contents...), frames.empty, frames.final) {
		assert.NotContains(t, strings.ToLower(string(frame)), "usage")
		assert.Contains(t, string(frame), "data: ")
	}
	assert.LessOrEqual(t, len(frames.contents), 128)
	digest := sha256.Sum256([]byte("synthetic-key"))
	assert.True(t, credentialMatches("Bearer synthetic-key", digest))
	assert.False(t, credentialMatches("Bearer synthetic-keX", digest))
	assert.False(t, credentialMatches("Basic synthetic-key", digest))
}

type streamOutcome struct {
	err          error
	status       int
	content      []string
	times        []time.Time
	pings        int
	done         bool
	raw          string
	headers      http.Header
	elapsed      time.Duration
	firstErr     string
	firstLatency time.Duration
}

func runStream(client *http.Client, endpoint, key string, payload []byte, onFirstContent func()) streamOutcome {
	started := time.Now()
	out := streamOutcome{}
	req, err := http.NewRequest(http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		out.err = err
		return out
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	req = req.WithContext(ctx)
	resp, err := client.Do(req)
	if err != nil {
		out.err = err
		out.elapsed = time.Since(started)
		return out
	}
	defer resp.Body.Close()
	out.status = resp.StatusCode
	out.headers = resp.Header.Clone()
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		out.elapsed = time.Since(started)
		return out
	}
	reader := bufio.NewReader(resp.Body)
	var raw strings.Builder
	var firstOnce sync.Once
	for {
		line, readErr := reader.ReadString('\n')
		if line != "" {
			raw.WriteString(line)
			trimmed := strings.TrimSpace(line)
			if trimmed == ": PING" {
				out.pings++
			}
			if value, ok := strings.CutPrefix(trimmed, "data:"); ok {
				value = strings.TrimSpace(value)
				if value == "[DONE]" {
					out.done = true
					break
				}
				if value != "" {
					var chunk struct {
						Choices []struct {
							Delta struct {
								Content string `json:"content"`
							} `json:"delta"`
						} `json:"choices"`
					}
					if jsonErr := common.UnmarshalJsonStr(value, &chunk); jsonErr != nil {
						out.firstErr = "invalid_json"
					} else if len(chunk.Choices) > 0 && chunk.Choices[0].Delta.Content != "" {
						out.content = append(out.content, chunk.Choices[0].Delta.Content)
						now := time.Now()
						out.times = append(out.times, now)
						firstOnce.Do(func() {
							out.firstLatency = now.Sub(started)
							if onFirstContent != nil {
								onFirstContent()
							}
						})
					}
				}
			}
		}
		if readErr != nil {
			if !errors.Is(readErr, io.EOF) {
				out.firstErr = "read"
			}
			break
		}
	}
	out.raw = raw.String()
	out.elapsed = time.Since(started)
	return out
}

func doRequest(t *testing.T, client *http.Client, method, url, key, contentType, origin, encoding string, body []byte, noAuth, duplicateAuth bool, authOverride string) (int, http.Header, string) {
	t.Helper()
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequest(method, url, reader)
	require.NoError(t, err)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	if encoding != "" {
		req.Header.Set("Content-Encoding", encoding)
	}
	if authOverride != "" {
		req.Header.Set("Authorization", authOverride)
	} else if !noAuth {
		req.Header.Set("Authorization", "Bearer "+key)
		if duplicateAuth {
			req.Header.Add("Authorization", "Bearer "+key)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	resp, err := client.Do(req.WithContext(ctx))
	require.NoError(t, err)
	defer resp.Body.Close()
	bodyBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
	return resp.StatusCode, resp.Header.Clone(), string(bodyBytes)
}

func TestProbeIsolationBillingAndLimits(t *testing.T) {
	key := testKey('a')
	cfg := testConfig(t, key, 1600*time.Millisecond, 400*time.Millisecond, time.Second, 2, 1, 8)
	logBuf := &lockedBuffer{}
	ctx, cancel := context.WithCancel(context.Background())
	// Deliberately expose production-looking environment variables; startProbe
	// must clear them before initializing its isolated SQLite database.
	t.Setenv("SQL_DSN", "postgres://prod.invalid:5432/prod")
	t.Setenv("LOG_SQL_DSN", "mysql://prod.invalid:3306/prod")
	t.Setenv("REDIS_CONN_STRING", "redis://127.0.0.1:6379/0")
	t.Setenv("CRYPTO_SECRET", "prod-secret-that-must-not-be-read")
	probe, err := startProbe(ctx, cfg, logBuf)
	require.NoError(t, err)
	defer func() {
		cancel()
		_, _ = probe.Wait()
	}()
	assert.Equal(t, "local", os.Getenv("SQL_DSN"))
	assert.Empty(t, os.Getenv("LOG_SQL_DSN"))
	assert.Empty(t, os.Getenv("REDIS_CONN_STRING"))
	assert.Empty(t, os.Getenv("CRYPTO_SECRET"))
	assert.False(t, common.RedisEnabled)
	require.Equal(t, "sqlite", model.DB.Dialector.Name())

	client := &http.Client{Transport: &http.Transport{Proxy: nil, DisableCompression: true, DisableKeepAlives: true}}
	endpoint := "http://" + probe.Addr() + probePath
	baseURL := "http://" + probe.Addr()
	validBody := probePayload(t, probePrompt, 8)
	attempted := 0
	assertReject := func(name string, wantStatus int, method, path, contentType, origin, encoding, authOverride string, body []byte, noAuth, duplicateAuth bool) {
		t.Helper()
		attempted++
		status, headers, respBody := doRequest(t, client, method, baseURL+path, key, contentType, origin, encoding, body, noAuth, duplicateAuth, authOverride)
		require.Equal(t, wantStatus, status, name)
		assert.Equal(t, "loopback", headers.Get("X-Synthetic-Upstream"), name)
		assert.NotContains(t, respBody, key, name)
		assert.NotContains(t, respBody, probePrompt, name)
		var envelope struct {
			Error struct {
				Message string `json:"message"`
				Type    string `json:"type"`
			} `json:"error"`
		}
		require.NoError(t, common.UnmarshalJsonStr(respBody, &envelope), name)
		assert.Equal(t, "relay probe rejected request", envelope.Error.Message, name)
		assert.NotEmpty(t, envelope.Error.Type, name)
	}

	assertReject("wrong method", http.StatusMethodNotAllowed, http.MethodGet, probePath, "application/json", "", "", "", validBody, false, false)
	assertReject("models route", http.StatusNotFound, http.MethodPost, "/v1/models", "application/json", "", "", "", validBody, false, false)
	assertReject("messages route", http.StatusNotFound, http.MethodPost, "/v1/messages", "application/json", "", "", "", validBody, false, false)
	assertReject("images route", http.StatusNotFound, http.MethodPost, "/v1/images/generations", "application/json", "", "", "", validBody, false, false)
	assertReject("playground route", http.StatusNotFound, http.MethodPost, "/pg/chat/completions", "application/json", "", "", "", validBody, false, false)
	assertReject("admin route", http.StatusNotFound, http.MethodPost, "/api/user/self", "application/json", "", "", "", validBody, false, false)
	assertReject("query rejected", http.StatusBadRequest, http.MethodPost, probePath+"?key=value", "application/json", "", "", "", validBody, false, false)
	assertReject("missing auth", http.StatusUnauthorized, http.MethodPost, probePath, "application/json", "", "", "", validBody, true, false)
	assertReject("basic auth", http.StatusUnauthorized, http.MethodPost, probePath, "application/json", "", "", "Basic abc", validBody, false, false)
	assertReject("duplicate auth", http.StatusUnauthorized, http.MethodPost, probePath, "application/json", "", "", "", validBody, false, true)
	assertReject("browser origin", http.StatusForbidden, http.MethodPost, probePath, "application/json", "https://example.invalid", "", "", validBody, false, false)
	assertReject("plain content type", http.StatusUnsupportedMediaType, http.MethodPost, probePath, "text/plain", "", "", "", validBody, false, false)
	assertReject("compressed body", http.StatusUnsupportedMediaType, http.MethodPost, probePath, "application/json", "", "gzip", "", validBody, false, false)
	assertReject("malformed JSON", http.StatusBadRequest, http.MethodPost, probePath, "application/json", "", "", "", []byte("{"), false, false)
	assertReject("arbitrary prompt", http.StatusBadRequest, http.MethodPost, probePath, "application/json", "", "", "", probePayload(t, "hello", 8), false, false)
	toolBody, err := common.Marshal(map[string]any{
		"model": probeModel, "stream": true, "max_tokens": 8,
		"messages": []map[string]any{{"role": "user", "content": probePrompt}},
		"tools":    []map[string]any{{"type": "function"}},
	})
	require.NoError(t, err)
	assertReject("tools rejected", http.StatusBadRequest, http.MethodPost, probePath, "application/json", "", "", "", toolBody, false, false)
	mediaBody, err := common.Marshal(map[string]any{
		"model": probeModel, "stream": true, "max_tokens": 8,
		"messages": []map[string]any{{"role": "user", "content": []map[string]any{
			{"type": "image_url", "image_url": map[string]any{"url": "http://127.0.0.1:1/x.png"}},
		}}},
	})
	require.NoError(t, err)
	assertReject("media rejected", http.StatusBadRequest, http.MethodPost, probePath, "application/json", "", "", "", mediaBody, false, false)
	assertReject("max_tokens zero", http.StatusBadRequest, http.MethodPost, probePath, "application/json", "", "", "", probePayload(t, probePrompt, 0), false, false)
	oversize := bytes.Repeat([]byte("x"), probeBodyMax+1)
	assertReject("oversized body", http.StatusRequestEntityTooLarge, http.MethodPost, probePath, "application/json", "", "", "", oversize, false, false)

	// wrong auth uses a syntactically valid but different synthetic key
	attempted++
	status, headers, body := doRequest(t, client, http.MethodPost, endpoint, testKey('b'), "application/json", "", "", validBody, false, false, "")
	assert.Equal(t, http.StatusUnauthorized, status)
	assert.Equal(t, "loopback", headers.Get("X-Synthetic-Upstream"))
	assert.NotContains(t, body, key)
	assert.NotContains(t, body, testKey('b'))
	assert.Equal(t, int64(0), probe.synthetic.Requests(), "rejected requests never reach synthetic upstream")
	assert.Equal(t, 0, countConsumeLogs(t, probe))

	// Start one accepted stream; while it is active a second valid request must
	// be refused by max-concurrency=1.
	attempted++
	firstStarted := make(chan struct{})
	firstResult := make(chan streamOutcome, 1)
	go func() {
		var once sync.Once
		firstResult <- runStream(client, endpoint, key, validBody, func() {
			once.Do(func() { close(firstStarted) })
		})
	}()
	select {
	case <-firstStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("first stream produced no text in time")
	}
	attempted++
	status, _, body = doRequest(t, client, http.MethodPost, endpoint, key, "application/json", "", "", validBody, false, false, "")
	assert.Equal(t, http.StatusTooManyRequests, status)
	assert.NotContains(t, body, key)
	first := <-firstResult
	require.NoError(t, first.err)
	assert.Equal(t, http.StatusOK, first.status)
	assert.Empty(t, first.firstErr)
	assert.True(t, first.done)
	assert.Equal(t, "loopback", first.headers.Get("X-Synthetic-Upstream"))
	assert.Less(t, first.elapsed, 3*time.Second)
	assert.GreaterOrEqual(t, first.elapsed, 1200*time.Millisecond)
	assert.Equal(t, 5, len(first.content), "max_tokens=8 and 5 schedule slots")
	assert.Equal(t, strings.Repeat("a", 5), strings.Join(first.content, ""))
	require.GreaterOrEqual(t, len(first.times), 2)
	maxGap := time.Duration(0)
	for i := 1; i < len(first.times); i++ {
		if gap := first.times[i].Sub(first.times[i-1]); gap > maxGap {
			maxGap = gap
		}
	}
	assert.Less(t, maxGap, 1200*time.Millisecond, "content is flushed per slot, not delayed by buffering")
	assert.Less(t, first.firstLatency, time.Second, "first synthetic text reaches the client promptly")
	assert.GreaterOrEqual(t, first.pings, 1, "project SSE keepalive surfaced downstream")
	assert.NotContains(t, first.raw, key)
	assert.NotContains(t, first.raw, probePrompt)
	assert.Contains(t, first.raw, "[DONE]")
	waitProbeIdle(t, probe)

	// Concurrency slot is released, so the second accepted request fits within
	// max-requests=2; a third valid request is then refused by the total cap.
	attempted++
	second := runStream(client, endpoint, key, validBody, nil)
	require.NoError(t, second.err)
	assert.Equal(t, http.StatusOK, second.status)
	assert.True(t, second.done)
	assert.Equal(t, strings.Repeat("a", 5), strings.Join(second.content, ""))
	attempted++
	status, _, body = doRequest(t, client, http.MethodPost, endpoint, key, "application/json", "", "", validBody, false, false, "")
	assert.Equal(t, http.StatusTooManyRequests, status)
	assert.NotContains(t, body, key)
	assert.Equal(t, int64(2), probe.synthetic.Requests())
	waitProbeIdle(t, probe)

	rows := consumeLogs(t, probe)
	require.Len(t, rows, 2)
	requestIDs := map[string]struct{}{}
	for _, row := range rows {
		assert.Equal(t, probeModel, row.ModelName)
		assert.Equal(t, probeChannelID, row.ChannelId)
		assert.Equal(t, probeTokenID, row.TokenId)
		assert.True(t, row.IsStream)
		assert.Greater(t, row.Quota, 0)
		assert.Greater(t, row.PromptTokens, 0)
		assert.Greater(t, row.CompletionTokens, 0)
		assert.LessOrEqual(t, row.CompletionTokens, 8)
		requestIDs[row.RequestId] = struct{}{}
		encoded, err := common.Marshal(row)
		require.NoError(t, err)
		assert.NotContains(t, string(encoded), key)
		assert.NotContains(t, string(encoded), probePrompt)
	}
	assert.Len(t, requestIDs, 2)

	cancel()
	summary, waitErr := probe.Wait()
	require.NoError(t, waitErr)
	assert.True(t, summary.Consistent, "checks=%v", summary.Checks)
	assert.True(t, summary.SyntheticUpstream)
	assert.NotEmpty(t, summary.UpstreamUsageSource)
	assert.Equal(t, int64(2), summary.RequestsForwarded)
	assert.Equal(t, int64(attempted), summary.RequestsAttempted)
	assert.Equal(t, int64(attempted-2), summary.RequestsRejected)
	assert.Zero(t, summary.ActiveAtShutdown)
	assert.Equal(t, 1, summary.PeakActive)
	assert.Equal(t, 2, summary.ConsumeLogCount)
	assert.Equal(t, 2, summary.DistinctRequestIDs)
	assert.Equal(t, int64(2), summary.UserRequestCount)
	assert.Greater(t, summary.WalletSpent, int64(0))
	assert.Equal(t, summary.WalletSpent, summary.ConsumeLogQuota)
	assert.Equal(t, summary.WalletSpent, summary.UserUsedQuota)
	assert.Equal(t, summary.WalletSpent, summary.TokenSpent)
	assert.Equal(t, summary.WalletSpent, summary.TokenUsedQuota)
	assert.Equal(t, summary.WalletSpent, summary.ChannelUsedQuotaDelta)
	for name, ok := range summary.Checks {
		assert.True(t, ok, name)
	}
	summaryJSON, err := common.Marshal(summary)
	require.NoError(t, err)
	assert.NotContains(t, string(summaryJSON), key)
	assert.NotContains(t, string(summaryJSON), probePrompt)
	assert.NotContains(t, string(summaryJSON), probe.upstreamKey)
	logs := logBuf.String()
	assert.NotContains(t, logs, key)
	assert.NotContains(t, logs, strings.TrimPrefix(key, "sk-"))
	assert.NotContains(t, logs, probePrompt)
	assert.NotContains(t, logs, probe.upstreamKey)
	assert.NotContains(t, logs, "prod-secret-that-must-not-be-read")
	// Shutdown restored the caller's environment in this process.
	assert.Equal(t, "postgres://prod.invalid:5432/prod", os.Getenv("SQL_DSN"))
}

func waitProbeIdle(t *testing.T, p *runningProbe) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if p.state.snapshot().Active == 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("probe request did not finish")
}

func countConsumeLogs(t *testing.T, p *runningProbe) int {
	t.Helper()
	return len(consumeLogs(t, p))
}

func consumeLogs(t *testing.T, p *runningProbe) []model.Log {
	t.Helper()
	var rows []model.Log
	require.NoError(t, p.db.Where("type = ?", model.LogTypeConsume).Find(&rows).Error)
	return rows
}

func TestProbePoolKeepsInMemoryTablesPastDefaultLifetime(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:probe-lifetime-test?mode=memory&cache=shared&_pragma=busy_timeout(5000)"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
	require.NoError(t, db.Exec("CREATE TABLE probe_lifetime (id integer)").Error)
	require.NoError(t, db.Exec("INSERT INTO probe_lifetime (id) VALUES (1)").Error)

	// Simulate the 60-second lifetime inherited from model.InitDB, then expire it.
	sqlDB.SetMaxOpenConns(1)
	sqlDB.SetMaxIdleConns(1)
	sqlDB.SetConnMaxLifetime(15 * time.Millisecond)
	require.NoError(t, configureProbeDBPool(db))
	time.Sleep(35 * time.Millisecond)

	var count int64
	require.NoError(t, db.Table("probe_lifetime").Count(&count).Error)
	assert.Equal(t, int64(1), count)
}

func TestProbeStopsActiveLongStreamPromptly(t *testing.T) {
	key := testKey('c')
	cfg := testConfig(t, key, 30*time.Second, 30*time.Second, time.Second, 4, 1, 8)
	logBuf := &lockedBuffer{}
	ctx, cancel := context.WithCancel(context.Background())
	probe, err := startProbe(ctx, cfg, logBuf)
	require.NoError(t, err)
	client := &http.Client{Transport: &http.Transport{Proxy: nil, DisableCompression: true, DisableKeepAlives: true}}
	endpoint := "http://" + probe.Addr() + probePath
	payload := probePayload(t, probePrompt, 8)
	firstText := make(chan struct{})
	done := make(chan streamOutcome, 1)
	go func() {
		var once sync.Once
		done <- runStream(client, endpoint, key, payload, func() { once.Do(func() { close(firstText) }) })
	}()
	select {
	case <-firstText:
	case <-time.After(3 * time.Second):
		t.Fatal("long stream produced no first text")
	}
	started := time.Now()
	cancel()
	summaryCh := make(chan accountingSummary, 1)
	go func() {
		got, _ := probe.Wait()
		summaryCh <- got
	}()
	select {
	case summary := <-summaryCh:
		assert.Less(t, time.Since(started), 4*time.Second)
		assert.Zero(t, summary.ActiveAtShutdown)
		assert.Equal(t, int64(1), summary.RequestsForwarded)
		assert.Zero(t, probe.synthetic.ActiveCount())
		// The in-flight stream may legitimately be unlogged when aborted.
		assert.Equal(t, int64(1), summary.RequestsAttempted)
	case <-time.After(4 * time.Second):
		t.Fatal("shutdown waited for the 30s synthetic stream instead of canceling it")
	}
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("client stream did not finish after shutdown")
	}
	assert.NotContains(t, logBuf.String(), key)
	assert.NotContains(t, logBuf.String(), probePrompt)
}
