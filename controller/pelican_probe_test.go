package controller

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/pelican"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/relayconvert"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setupPelicanProbe(t *testing.T, upstream http.HandlerFunc) {
	t.Helper()
	db := modelManagementDB(t, "sqlite", "")
	require.NoError(t, db.AutoMigrate(&model.Log{}))
	user := model.User{Username: "probe-owner", Role: common.RoleRootUser, Quota: 1234}
	require.NoError(t, db.Create(&user).Error)
	previousTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 10
	t.Cleanup(func() { constant.StreamingTimeout = previousTimeout })
	service.InitHttpClient()
	server := httptest.NewServer(upstream)
	t.Cleanup(server.Close)

	// The high-priority route only serves Responses. Chat must select the
	// ordinary channel despite its lower priority.
	for _, channelType := range []int{constant.ChannelTypeOpenAI, constant.ChannelTypeAdvancedCustom} {
		ch := model.Channel{
			Type: channelType, Name: "probe", Key: "local-one\nlocal-two", BaseURL: &server.URL,
			Group: "probe-group", Models: "draw", Status: common.ChannelStatusEnabled,
			ModelMapping: new(`{"draw":"chat-upstream"}`),
			ChannelInfo:  model.ChannelInfo{IsMultiKey: true, MultiKeySize: 2, MultiKeyMode: constant.MultiKeyModePolling},
		}
		if channelType == constant.ChannelTypeAdvancedCustom {
			ch.Priority = new(int64(10))
			ch.ModelMapping = new(`{"draw":"responses-upstream"}`)
			ch.SetOtherSettings(dto.ChannelOtherSettings{AdvancedCustom: &dto.AdvancedCustomConfig{
				Routes: []dto.AdvancedCustomRoute{{IncomingPath: "/v1/responses", UpstreamPath: "/v1/responses"}},
			}})
		}
		require.NoError(t, db.Create(&ch).Error)
		require.NoError(t, ch.AddAbilities(db))
	}
	t.Cleanup(func() {
		var current model.User
		require.NoError(t, db.First(&current, user.Id).Error)
		assert.Equal(t, user.Quota, current.Quota)
		assert.Zero(t, current.UsedQuota)
		var count int64
		require.NoError(t, db.Model(&model.Log{}).Count(&count).Error)
		assert.Zero(t, count)
		var channels []model.Channel
		require.NoError(t, db.Find(&channels).Error)
		require.Len(t, channels, 2)
		for _, ch := range channels {
			assert.Equal(t, common.ChannelStatusEnabled, ch.Status)
			assert.Zero(t, ch.ChannelInfo.MultiKeyPollingIndex)
			assert.Zero(t, ch.UsedQuota)
			assert.Zero(t, ch.TestTime)
		}
	})
}

func TestGeneratePelican(t *testing.T) {
	const chatStart = `data: {"choices":[{"delta":{"role":"assistant","reasoning_content":"private"}}]}

data: {"choices":[{"delta":{"content":"<svg>"}}]}

`
	const responsesStart = `event: response.output_text.delta
data: {"type":"response.output_text.delta","delta":"<svg></svg>"}

`
	const output = `{"type":"message","role":"assistant","content":[{"type":"output_text","text":"<svg></svg>"}]}`
	const completed = `{"status":"completed","output":[` + output + `]}`
	for _, tc := range []struct {
		name, mode, body string
		status           int
		wantErr          error
	}{
		{"chat with usage on final frame", "chat", chatStart + `data: {"choices":[{"delta":{"content":"</svg>"},"finish_reason":"stop"}],"usage":{"prompt_tokens":5,"completion_tokens":6,"total_tokens":11}}

data: [DONE]

`, 200, nil},
		{"responses repeated snapshots", "responses", responsesStart + `data: {"type":"response.output_text.done","text":"<svg></svg>"}

data: {"type":"response.output_item.done","item":` + output + `}

data: {"type":"response.completed","response":` + completed + `}

`, 200, nil},
		{"responses only at completion", "responses", `data: {"type":"response.completed","response":` + completed + `}`, 200, nil},
		{"responses deltas only", "responses", responsesStart + `data: {"type":"response.done","response":{"status":"completed"}}`, 200, nil},
		{"chat JSON fallback", "chat", `{"choices":[{"message":{"content":"<svg></svg>"},"finish_reason":"stop"}]}`, 200, nil},
		{"responses JSON fallback", "responses", completed, 200, nil},
		{"truncated before finish", "chat", chatStart + `data: [DONE]`, 200, pelican.ErrIncomplete},
		{"partial JSON", "chat", `{"choices":[{"message":{"content":"private`, 200, pelican.ErrIncomplete},
		{"broken final frame", "chat", chatStart + `data: {"private`, 200, pelican.ErrIncomplete},
		{"length limit", "chat", chatStart + `data: {"choices":[{"delta":{},"finish_reason":"length"}]}`, 200, pelican.ErrIncomplete},
		{"refusal", "chat", `{"choices":[{"message":{"content":"private","refusal":"no"},"finish_reason":"stop"}]}`, 200, pelican.ErrIncomplete},
		{"tool call", "chat", chatStart + `data: {"choices":[{"finish_reason":"tool_calls"}]}`, 200, pelican.ErrIncomplete},
		{"no terminal event", "responses", responsesStart, 200, pelican.ErrIncomplete},
		{"incomplete status", "responses", responsesStart + `data: {"type":"response.completed","response":{"status":"incomplete"}}`, 200, pelican.ErrIncomplete},
		{"cancelled upstream", "responses", responsesStart + `data: {"type":"response.cancelled"}`, 200, pelican.ErrIncomplete},
		{"refusal event", "responses", responsesStart + `data: {"type":"response.refusal.delta","delta":"no"}

data: {"type":"response.completed","response":` + completed + `}`, 200, pelican.ErrIncomplete},
		{"chat error", "chat", chatStart + `data: {"error":{"message":"private"}}`, 200, errPelicanProbe},
		{"responses error", "responses", responsesStart + `data: {"type":"response.failed","response":{"error":{"message":"private"}}}`, 200, errPelicanProbe},
		{"upstream rejection", "chat", `{"error":{"message":"private"}}`, 401, errPelicanProbe},
		{"answer too large", "responses", `{"status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"` + strings.Repeat("x", 2*pelican.MaxSVGBytes+1) + `"}]}]}`, 200, pelican.ErrTooLarge},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			setupPelicanProbe(t, func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				assert.Equal(t, http.MethodPost, r.Method)
				var request map[string]any
				assert.NoError(t, common.DecodeJson(r.Body, &request))
				assert.Equal(t, true, request["stream"])
				assert.NotContains(t, request, "tools")
				assert.NotContains(t, request, "instructions")
				assert.NotContains(t, request, "previous_response_id")
				assert.Equal(t, tc.mode+"-upstream", request["model"])
				messages := []any{map[string]any{"role": "user", "content": pelican.Prompt}}
				if tc.mode == "chat" {
					assert.Equal(t, "/v1/chat/completions", r.URL.Path)
					assert.Equal(t, messages, request["messages"])
				} else {
					assert.Equal(t, "/v1/responses", r.URL.Path)
					assert.Equal(t, messages, request["input"])
					assert.Equal(t, false, request["store"])
				}
				if strings.HasPrefix(tc.body, "{") {
					w.Header().Set("Content-Type", "application/json; charset=utf-8")
				} else {
					w.Header().Set("Content-Type", "text/event-stream")
				}
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			})
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			answer, err := generatePelican(ctx, "probe-group", "draw", tc.mode)
			assert.Equal(t, int32(1), calls.Load())
			if tc.wantErr != nil {
				require.ErrorIs(t, err, tc.wantErr)
				assert.NotContains(t, err.Error(), "private")
				assert.Empty(t, answer)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, "<svg></svg>", answer)
		})
	}
}

func TestGeneratePelicanConvertedStreamRequiresTerminal(t *testing.T) {
	const svg = `<svg></svg>`
	responsesComplete := `data: {"type":"response.created","response":{"id":"resp_1","model":"draw","created_at":1}}

data: {"type":"response.output_text.delta","delta":"<svg></svg>"}

data: {"type":"response.output_text.done","text":"<svg></svg>"}

data: {"type":"response.completed","response":{"status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"<svg></svg>"}]}]}}

`
	responsesTruncated := `data: {"type":"response.created","response":{"id":"resp_1","model":"draw","created_at":1}}

data: {"type":"response.output_text.delta","delta":"<svg></svg>"}

`
	chatComplete := `data: {"id":"chatcmpl_1","object":"chat.completion.chunk","created":1,"model":"draw","choices":[{"index":0,"delta":{"role":"assistant"},"finish_reason":null}]}

data: {"id":"chatcmpl_1","object":"chat.completion.chunk","created":1,"model":"draw","choices":[{"index":0,"delta":{"content":"<svg></svg>"},"finish_reason":null}]}

data: {"id":"chatcmpl_1","object":"chat.completion.chunk","created":1,"model":"draw","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}

data: [DONE]

`
	chatTruncated := `data: {"id":"chatcmpl_1","object":"chat.completion.chunk","created":1,"model":"draw","choices":[{"index":0,"delta":{"role":"assistant"},"finish_reason":null}]}

data: {"id":"chatcmpl_1","object":"chat.completion.chunk","created":1,"model":"draw","choices":[{"index":0,"delta":{"content":"<svg></svg>"},"finish_reason":null}]}

`
	for _, tc := range []struct {
		name, mode, upstreamPath, body string
		wantErr                        error
	}{
		{"chat complete", "chat", "/v1/responses", responsesComplete, nil},
		{"chat truncated", "chat", "/v1/responses", responsesTruncated, pelican.ErrIncomplete},
		{"responses complete", "responses", "/v1/chat/completions", chatComplete, nil},
		{"responses truncated", "responses", "/v1/chat/completions", chatTruncated, pelican.ErrIncomplete},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := modelManagementDB(t, "sqlite", "")
			require.NoError(t, db.AutoMigrate(&model.Log{}))
			user := model.User{Username: "convert-probe", Role: common.RoleRootUser, Quota: 1234}
			require.NoError(t, db.Create(&user).Error)
			previousTimeout := constant.StreamingTimeout
			constant.StreamingTimeout = 10
			t.Cleanup(func() { constant.StreamingTimeout = previousTimeout })
			service.InitHttpClient()
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				assert.Equal(t, http.MethodPost, r.Method)
				assert.Equal(t, tc.upstreamPath, r.URL.Path)
				var request map[string]any
				assert.NoError(t, common.DecodeJson(r.Body, &request))
				assert.Equal(t, "draw", request["model"])
				assert.Equal(t, true, request["stream"])
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = io.WriteString(w, tc.body)
			}))
			t.Cleanup(server.Close)
			ch := model.Channel{
				Type: constant.ChannelTypeAdvancedCustom, Name: "pelican-convert", Key: "local",
				BaseURL: &server.URL, Group: "convert-group", Models: "draw", Status: common.ChannelStatusEnabled,
			}
			ch.SetOtherSettings(dto.ChannelOtherSettings{AdvancedCustom: &dto.AdvancedCustomConfig{
				Routes: []dto.AdvancedCustomRoute{
					{
						IncomingPath: "/v1/chat/completions", UpstreamPath: "/v1/responses",
						Converter: relayconvert.ConverterOpenAIChatToOpenAIResponses,
					},
					{
						IncomingPath: "/v1/responses", UpstreamPath: "/v1/chat/completions",
						Converter: relayconvert.ConverterOpenAIResponsesToOpenAIChat,
					},
				},
			}})
			require.NoError(t, db.Create(&ch).Error)
			require.NoError(t, ch.AddAbilities(db))
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			answer, err := generatePelican(ctx, "convert-group", "draw", tc.mode)
			assert.Equal(t, int32(1), calls.Load())
			if tc.wantErr != nil {
				require.ErrorIs(t, err, tc.wantErr)
				assert.Empty(t, answer)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, svg, answer)
		})
	}
}

func TestGeneratePelicanWireLimit(t *testing.T) {
	upstreamClosed := make(chan struct{})
	setupPelicanProbe(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		w.(http.Flusher).Flush() // chunked response without Content-Length
		// Even ignored SSE comments must count toward the input budget.
		_, _ = io.WriteString(w, ":"+strings.Repeat(" ", 8<<20))
		w.(http.Flusher).Flush()
		select {
		case <-r.Context().Done():
			close(upstreamClosed)
		case <-t.Context().Done():
		}
	})
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	answer, err := generatePelican(ctx, "probe-group", "draw", "responses")
	require.ErrorIs(t, err, pelican.ErrTooLarge)
	assert.Empty(t, answer)
	select {
	case <-upstreamClosed:
	case <-time.After(3 * time.Second):
		t.Fatal("upstream was not closed after the byte limit")
	}
}

func TestGeneratePelicanCancellation(t *testing.T) {
	for _, mode := range []string{"chat", "responses"} {
		t.Run(mode, func(t *testing.T) {
			closed := make(chan struct{})
			parent, cancelRequest := context.WithCancel(t.Context())
			defer cancelRequest()
			setupPelicanProbe(t, func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.Copy(io.Discard, r.Body)
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = io.WriteString(w, ": waiting\n\n")
				w.(http.Flusher).Flush()
				if mode == "chat" {
					cancelRequest()
				}
				select {
				case <-r.Context().Done():
					close(closed)
				case <-t.Context().Done():
				}
			})
			// Cancel one attempt explicitly. Leave the other stream open until
			// the caller's deadline interrupts a blocked read in DoResponse.
			ctx, cancel := context.WithTimeout(parent, time.Second)
			defer cancel()
			answer, err := generatePelican(ctx, "probe-group", "draw", mode)
			if mode == "chat" {
				require.ErrorIs(t, err, context.Canceled)
			} else {
				require.ErrorIs(t, err, context.DeadlineExceeded)
			}
			assert.Empty(t, answer)
			select {
			case <-closed:
			case <-time.After(3 * time.Second):
				t.Fatal("upstream stream remained open after cancellation")
			}
		})
	}
	expired, cancel := context.WithDeadline(t.Context(), time.Time{})
	defer cancel()
	_, err := generatePelican(expired, "probe-group", "draw", "chat")
	require.ErrorIs(t, err, context.DeadlineExceeded)
}

// pelicanUpstreamFake serves the shape of the relay upstream's feed: a monitor
// list and, per visible monitor, a history that is not sorted and includes a
// failed record.
type pelicanUpstreamFake struct {
	failing   atomic.Bool
	rejecting atomic.Value // string: the path answered with an error code
	mu        sync.Mutex
	paths     []string
	// queries holds the raw query string of every gallery page request.
	queries []string
}

func (f *pelicanUpstreamFake) requested() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.paths)
}

func (f *pelicanUpstreamFake) galleryQueries() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.queries)
}

func (f *pelicanUpstreamFake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.paths = append(f.paths, r.URL.RequestURI())
	f.mu.Unlock()
	if f.failing.Load() {
		http.Error(w, "unavailable", http.StatusBadGateway)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if rejected, _ := f.rejecting.Load().(string); r.URL.Path == rejected {
		_, _ = io.WriteString(w, `{"code":1,"message":"not allowed","data":null}`)
		return
	}
	switch r.URL.Path {
	case "/monitors":
		_, _ = io.WriteString(w, `{"code":0,"data":[
			{"id":2,"enabled":true,"visible":true,"protocol":"responses","group":{"name":"Pro group"},"modelConfigs":[{"model":"m-a"},{"model":"m-b"},{"model":"m-c"},{"model":"m-a"}]},
			{"id":7,"enabled":false,"visible":false,"protocol":"responses","group":{"name":"Hidden group"},"modelConfigs":[{"model":"m-x"}]}]}`)
	case "/monitors/2/history":
		_, _ = io.WriteString(w, `{"code":0,"data":{"items":[
			{"id":"pc_11111111111111111111111111111111","model":"m-a","reasoningEffort":"low","checksumStatus":"matched","generationStatus":"success","completedAt":"2026-12-15T10:00:00Z","durationMs":1000},
			{"id":"pc_22222222222222222222222222222222","model":"m-b","reasoningEffort":"high","checksumStatus":"pending","generationStatus":"failed","completedAt":"2026-12-15T10:05:00Z","durationMs":2000,"error":"upstream request failed"},
			{"id":"pc_33333333333333333333333333333333","model":"m-a","reasoningEffort":"low","checksumStatus":"matched","generationStatus":"success","completedAt":"2026-12-15T09:30:00Z","durationMs":1500},
			{"id":"pc_44444444444444444444444444444444","model":"m-b","reasoningEffort":"high","checksumStatus":"mismatched","generationStatus":"success","completedAt":"2026-12-15T09:35:00Z","durationMs":900},
			{"id":"pc_55555555555555555555555555555555","model":"m-c","reasoningEffort":"low","checksumStatus":"pending","generationStatus":"success","completedAt":"yesterday","durationMs":500},
			{"id":"pc_66666666666666666666666666666666","model":"m-e","reasoningEffort":"low","checksumStatus":"matched","generationStatus":"success","completedAt":"2026-12-15T10:10:00Z","durationMs":100}],"total":4041}}`)
	case "/monitors/2/gallery-records":
		f.mu.Lock()
		f.queries = append(f.queries, r.URL.RawQuery)
		f.mu.Unlock()
		query := r.URL.Query()
		switch {
		case query.Get("model") == "m-b" && len(query) == 1:
			_, _ = io.WriteString(w, `{"code":0,"data":{"hasMore":false,"items":[`+pelicanFakeB1+`]}}`)
		case query.Get("model") == "m-c" && len(query) == 1:
			// The source promises more but its cursor cannot be parsed.
			_, _ = io.WriteString(w, `{"code":0,"data":{"hasMore":true,"items":[
				{"id":"pc_55555555555555555555555555555555","model":"m-c","reasoningEffort":"low","checksumStatus":"pending","generationStatus":"success","createdAt":"yesterday","completedAt":"yesterday","durationMs":500}]}}`)
		case query.Get("before.createdAt") == "2026-12-15T09:29:00Z" && query.Get("before.id") == "pc_33333333333333333333333333333333" && len(query) == 2:
			_, _ = io.WriteString(w, `{"code":0,"data":{"hasMore":false,"items":[`+pelicanFakeB0+`]}}`)
		case len(query) == 0:
			_, _ = io.WriteString(w, `{"code":0,"data":{"hasMore":true,"items":[`+pelicanFakeA1+`,`+pelicanFakeB1+`,`+pelicanFakeA0+`]}}`)
		default:
			_, _ = io.WriteString(w, `{"code":400,"message":"bad cursor","data":null}`)
		}
	case "/screenshots/pc_44444444444444444444444444444444":
		w.Header().Set("Content-Type", "image/webp")
		_, _ = io.WriteString(w, "RIFF-older-screenshot")
	case "/screenshots/pc_11111111111111111111111111111111":
		w.Header().Set("Content-Type", "image/webp")
		if r.URL.RawQuery == "animated=1" {
			_, _ = io.WriteString(w, "RIFF-animated\x00\xff")
			return
		}
		_, _ = io.WriteString(w, "RIFF-fake-screenshot")
	case "/screenshots/pc_55555555555555555555555555555555":
		w.Header().Set("Content-Type", "image/svg+xml")
		_, _ = io.WriteString(w, "<svg onload='alert(1)'/>")
	case "/screenshots/pc_66666666666666666666666666666666":
		w.Header().Set("Content-Type", "image/webp")
		_, _ = w.Write(bytes.Repeat([]byte{0}, pelicanUpstreamArtSize+1))
	case "/screenshots/pc_22222222222222222222222222222222":
		// The failed record never got a screenshot.
		http.NotFound(w, r)
	default:
		http.Error(w, "unexpected "+r.URL.Path, http.StatusNotFound)
	}
}

func setupPelicanUpstream(t *testing.T) *pelicanUpstreamFake {
	t.Helper()
	service.InitHttpClient()
	fake := &pelicanUpstreamFake{}
	server := httptest.NewServer(fake)
	t.Cleanup(server.Close)
	baseURL, ttl := pelicanUpstreamBaseURL, pelicanUpstreamTTL
	pelicanUpstreamBaseURL, pelicanUpstreamTTL = server.URL, 0
	t.Cleanup(func() {
		pelicanUpstreamBaseURL, pelicanUpstreamTTL = baseURL, ttl
		pelicanUpstream.Lock()
		pelicanUpstream.snapshot, pelicanUpstream.fetchedAt, pelicanUpstream.retryAt = pelicanUpstreamSnapshot{}, time.Time{}, time.Time{}
		pelicanUpstream.Unlock()
		pelicanUpstreamArts.Lock()
		clear(pelicanUpstreamArts.items)
		clear(pelicanUpstreamArts.published)
		pelicanUpstreamArts.Unlock()
		pelicanUpstreamRecordPages.Lock()
		clear(pelicanUpstreamRecordPages.pages)
		pelicanUpstreamRecordPages.Unlock()
	})
	return fake
}

// Gallery records as the source lists them. The cursor of a page is the
// creation time and id of its last record.
const (
	pelicanFakeA1 = `{"id":"pc_11111111111111111111111111111111","model":"m-a","reasoningEffort":"low","checksumStatus":"matched","generationStatus":"success","createdAt":"2026-12-15T09:59:00Z","completedAt":"2026-12-15T10:00:00Z","durationMs":1000}`
	pelicanFakeB1 = `{"id":"pc_22222222222222222222222222222222","model":"m-b","reasoningEffort":"high","checksumStatus":"pending","generationStatus":"failed","createdAt":"2026-12-15T10:04:00Z","completedAt":"2026-12-15T10:05:00Z","durationMs":2000,"error":"upstream request failed"}`
	pelicanFakeA0 = `{"id":"pc_33333333333333333333333333333333","model":"m-a","reasoningEffort":"low","checksumStatus":"matched","generationStatus":"success","createdAt":"2026-12-15T09:29:00Z","completedAt":"2026-12-15T09:30:00Z","durationMs":1500}`
	pelicanFakeB0 = `{"id":"pc_44444444444444444444444444444444","model":"m-b","reasoningEffort":"high","checksumStatus":"mismatched","generationStatus":"success","createdAt":"2026-12-15T09:34:00Z","completedAt":"2026-12-15T09:35:00Z","durationMs":900}`
)

func (f *pelicanUpstreamFake) requestedScreenshots() []string {
	return slices.DeleteFunc(f.requested(), func(p string) bool { return !strings.HasPrefix(p, "/screenshots/") })
}

// setupPelicanUpstreamArt loads the feed once. That is what publishes the
// records whose screenshots may be asked for.
func setupPelicanUpstreamArt(t *testing.T) *pelicanUpstreamFake {
	t.Helper()
	fake := setupPelicanUpstream(t)
	success, _, _ := pelicanUpstreamResponse(t)
	require.True(t, success)
	return fake
}

func pelicanUpstreamResponse(t *testing.T) (bool, string, pelicanUpstreamSnapshot) {
	t.Helper()
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	GetPelicanUpstream(c)
	var body struct {
		Success bool                    `json:"success"`
		Message string                  `json:"message"`
		Data    pelicanUpstreamSnapshot `json:"data"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &body))
	return body.Success, body.Message, body.Data
}

func TestGetPelicanUpstream(t *testing.T) {
	at := func(clock string) int64 {
		parsed, err := time.Parse(time.RFC3339, "2026-12-15T"+clock+"Z")
		require.NoError(t, err)
		return parsed.Unix()
	}

	t.Run("shows the newest record of every visible model, including a failed one", func(t *testing.T) {
		fake := setupPelicanUpstream(t)
		success, _, data := pelicanUpstreamResponse(t)
		require.True(t, success)
		assert.False(t, data.Stale)
		assert.Equal(t, pelicanUpstreamSource{Name: pelicanUpstreamName, URL: pelicanUpstreamSite}, data.Source)
		require.Len(t, data.Monitors, 1)
		monitor := data.Monitors[0]
		assert.Equal(t, 2, monitor.ID)
		assert.Equal(t, "Pro group", monitor.Group)
		assert.Equal(t, "responses", monitor.Mode)
		assert.True(t, monitor.Enabled)
		assert.Equal(t, 4041, monitor.Total)
		// m-a is listed twice in the source and keeps one row.
		require.Len(t, monitor.Models, 3)
		assert.Equal(t, "pc_11111111111111111111111111111111", monitor.Models[0].ID)
		assert.Equal(t, "m-a", monitor.Models[0].Model)
		assert.Equal(t, "low", monitor.Models[0].ReasoningEffort)
		assert.Equal(t, "matched", monitor.Models[0].ChecksumStatus)
		assert.Equal(t, at("10:00:00"), monitor.Models[0].CompletedAt)
		assert.Equal(t, int64(1000), monitor.Models[0].DurationMS)
		assert.Equal(t, "m-b", monitor.Models[1].Model)
		assert.Equal(t, at("10:05:00"), monitor.Models[1].CompletedAt)
		assert.Equal(t, "failed", monitor.Models[1].GenerationStatus)
		assert.Equal(t, "pending", monitor.Models[1].ChecksumStatus)
		assert.Equal(t, "upstream request failed", monitor.Models[1].Error)
		// A time the source cannot express is left empty, not turned into a date.
		assert.Equal(t, "m-c", monitor.Models[2].Model)
		assert.Zero(t, monitor.Models[2].CompletedAt)
		assert.ElementsMatch(t, []string{"/monitors", "/monitors/2/history"}, fake.requested())
	})

	t.Run("serves the cached copy until it expires", func(t *testing.T) {
		fake := setupPelicanUpstream(t)
		pelicanUpstreamTTL = time.Minute
		success, _, first := pelicanUpstreamResponse(t)
		require.True(t, success)
		_, _, second := pelicanUpstreamResponse(t)
		assert.Equal(t, first, second)
		assert.Len(t, fake.requested(), 2)
		pelicanUpstreamTTL = 0
		pelicanUpstreamResponse(t)
		assert.Len(t, fake.requested(), 4)
	})

	t.Run("keeps the last good copy while the source fails", func(t *testing.T) {
		fake := setupPelicanUpstream(t)
		_, _, first := pelicanUpstreamResponse(t)
		fake.failing.Store(true)
		success, _, stale := pelicanUpstreamResponse(t)
		require.True(t, success)
		assert.True(t, stale.Stale)
		first.Stale = true
		assert.Equal(t, first, stale)
		// The next visitor does not make the source fail once more.
		_, _, again := pelicanUpstreamResponse(t)
		assert.Equal(t, stale, again)
		assert.Len(t, fake.requested(), 3)
	})

	for _, tc := range []struct {
		name, reject string
	}{
		{name: "unreachable source"},
		{name: "rejected monitor list", reject: "/monitors"},
		{name: "rejected history", reject: "/monitors/2/history"},
	} {
		t.Run("reports an "+tc.name+" before any copy exists", func(t *testing.T) {
			fake := setupPelicanUpstream(t)
			fake.failing.Store(tc.reject == "")
			fake.rejecting.Store(tc.reject)
			success, message, _ := pelicanUpstreamResponse(t)
			assert.False(t, success)
			assert.NotEmpty(t, message)
		})
	}

	t.Run("reports a failure once the last good copy is too old", func(t *testing.T) {
		fake := setupPelicanUpstream(t)
		success, _, _ := pelicanUpstreamResponse(t)
		require.True(t, success)
		pelicanUpstream.Lock()
		pelicanUpstream.fetchedAt = time.Now().Add(-pelicanUpstreamMaxAge - time.Minute)
		pelicanUpstream.Unlock()
		fake.failing.Store(true)
		success, _, _ = pelicanUpstreamResponse(t)
		assert.False(t, success)
	})
}

func pelicanUpstreamArtResponse(t *testing.T, id string, query ...string) *httptest.ResponseRecorder {
	t.Helper()
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/pelican/upstream/art/"+id, nil)
	c.Request.URL.RawQuery = strings.Join(query, "&")
	c.Params = gin.Params{{Key: "id", Value: id}}
	GetPelicanUpstreamArt(c)
	return recorder
}

func TestGetPelicanUpstreamArt(t *testing.T) {
	const drawn = "pc_11111111111111111111111111111111"
	const failed = "pc_22222222222222222222222222222222"
	const vector = "pc_55555555555555555555555555555555"
	const huge = "pc_66666666666666666666666666666666"
	const unknown = "pc_99999999999999999999999999999999"

	t.Run("serves a screenshot once and keeps it for the next visitor", func(t *testing.T) {
		fake := setupPelicanUpstreamArt(t)
		first := pelicanUpstreamArtResponse(t, drawn)
		require.Equal(t, http.StatusOK, first.Code)
		assert.Equal(t, "image/webp", first.Header().Get("Content-Type"))
		assert.Equal(t, "RIFF-fake-screenshot", first.Body.String())
		assert.Equal(t, "private, max-age=3600", first.Header().Get("Cache-Control"))
		assert.Equal(t, http.StatusOK, pelicanUpstreamArtResponse(t, drawn).Code)
		assert.Equal(t, []string{"/screenshots/" + drawn}, fake.requestedScreenshots())
	})

	t.Run("caches each variant and forwards only the fixed animation flag", func(t *testing.T) {
		fake := setupPelicanUpstreamArt(t)
		for _, tc := range []struct{ query, want string }{
			{"animated=1&path=..%2Fmonitors&id=" + unknown, "RIFF-animated\x00\xff"},
			{"animated=1%26path%3D..%2Fmonitors", "RIFF-fake-screenshot"},
			{"animated=1", "RIFF-animated\x00\xff"},
			{"animated=true", "RIFF-fake-screenshot"},
			{"", "RIFF-fake-screenshot"},
		} {
			resp := pelicanUpstreamArtResponse(t, drawn, tc.query)
			require.Equal(t, http.StatusOK, resp.Code, tc.query)
			assert.Equal(t, "image/webp", resp.Header().Get("Content-Type"))
			assert.Equal(t, tc.want, resp.Body.String(), tc.query)
		}
		assert.Equal(t, http.StatusNotFound, pelicanUpstreamArtResponse(t, unknown, "animated=1&id="+drawn).Code)
		assert.Equal(t, []string{"/screenshots/" + drawn + "?animated=1", "/screenshots/" + drawn}, fake.requestedScreenshots())
	})

	t.Run("a cached animation failure leaves the still image available", func(t *testing.T) {
		fake := setupPelicanUpstreamArt(t)
		fake.failing.Store(true)
		require.Equal(t, http.StatusBadGateway, pelicanUpstreamArtResponse(t, drawn, "animated=1").Code)
		fake.failing.Store(false)
		assert.Equal(t, http.StatusOK, pelicanUpstreamArtResponse(t, drawn).Code)
		assert.Equal(t, http.StatusBadGateway, pelicanUpstreamArtResponse(t, drawn, "animated=1").Code)
		assert.Equal(t, []string{"/screenshots/" + drawn + "?animated=1", "/screenshots/" + drawn}, fake.requestedScreenshots())
	})

	for _, id := range []string{"m-a", "pc_short", "../monitors", "pc_" + strings.Repeat("x", 65)} {
		t.Run("refuses the id "+id[:min(len(id), 12)]+" without asking the source", func(t *testing.T) {
			fake := setupPelicanUpstream(t)
			assert.Equal(t, http.StatusNotFound, pelicanUpstreamArtResponse(t, id).Code)
			assert.Empty(t, fake.requested())
		})
	}

	t.Run("refuses a well-formed record the source has not published", func(t *testing.T) {
		fake := setupPelicanUpstreamArt(t)
		assert.Equal(t, http.StatusNotFound, pelicanUpstreamArtResponse(t, unknown).Code)
		// A record is only fetchable while the feed still lists it.
		pelicanUpstreamArts.Lock()
		pelicanUpstreamArts.published[drawn] = time.Now().Add(-pelicanUpstreamArtTTL - time.Second)
		pelicanUpstreamArts.Unlock()
		assert.Equal(t, http.StatusNotFound, pelicanUpstreamArtResponse(t, drawn).Code)
		assert.Empty(t, fake.requestedScreenshots())
	})

	for _, tc := range []struct {
		name, id, want string
	}{
		{"a record without a screenshot", failed, "/screenshots/" + failed},
		{"a screenshot that is not a raster image", vector, "/screenshots/" + vector},
		{"a screenshot that is too large", huge, "/screenshots/" + huge},
		{"an unreachable source", drawn, "/screenshots/" + drawn},
	} {
		t.Run("answers "+tc.name+" as a failure without asking the source twice", func(t *testing.T) {
			fake := setupPelicanUpstreamArt(t)
			if tc.name == "an unreachable source" {
				fake.failing.Store(true)
			}
			first := pelicanUpstreamArtResponse(t, tc.id)
			require.Equal(t, http.StatusBadGateway, first.Code)
			assert.Contains(t, first.Body.String(), "Failed to load image")
			assert.Equal(t, http.StatusBadGateway, pelicanUpstreamArtResponse(t, tc.id).Code)
			assert.Equal(t, []string{tc.want}, fake.requestedScreenshots())
		})
	}

	t.Run("asks for a failed screenshot again once the wait is over", func(t *testing.T) {
		fake := setupPelicanUpstreamArt(t)
		fake.failing.Store(true)
		require.Equal(t, http.StatusBadGateway, pelicanUpstreamArtResponse(t, drawn).Code)
		pelicanUpstreamArts.Lock()
		art := pelicanUpstreamArts.items[drawn]
		art.expiresAt = time.Now().Add(-time.Second)
		pelicanUpstreamArts.items[drawn] = art
		pelicanUpstreamArts.Unlock()
		fake.failing.Store(false)
		assert.Equal(t, http.StatusOK, pelicanUpstreamArtResponse(t, drawn).Code)
		assert.Len(t, fake.requestedScreenshots(), 2)
	})
}

func pelicanUpstreamRecordsResponse(t *testing.T, query string) (bool, string, pelicanUpstreamRecords) {
	t.Helper()
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/pelican/upstream/records?"+query, nil)
	GetPelicanUpstreamRecords(c)
	var body struct {
		Success bool                   `json:"success"`
		Message string                 `json:"message"`
		Data    pelicanUpstreamRecords `json:"data"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &body))
	return body.Success, body.Message, body.Data
}

func TestGetPelicanUpstreamRecords(t *testing.T) {
	const older = "monitor=2&before_at=2026-12-15T09%3A29%3A00Z&before_id=pc_33333333333333333333333333333333"

	t.Run("lists the newest records of a group with the cursor for the rest", func(t *testing.T) {
		fake := setupPelicanUpstreamArt(t)
		success, _, page := pelicanUpstreamRecordsResponse(t, "monitor=2")
		require.True(t, success)
		require.Len(t, page.Items, 3)
		assert.Equal(t, "pc_11111111111111111111111111111111", page.Items[0].ID)
		assert.Equal(t, "m-b", page.Items[1].Model)
		assert.Equal(t, "upstream request failed", page.Items[1].Error)
		assert.True(t, page.HasMore)
		assert.Equal(t, "2026-12-15T09:29:00Z", page.NextAt)
		assert.Equal(t, "pc_33333333333333333333333333333333", page.NextID)
		_, _, cached := pelicanUpstreamRecordsResponse(t, "monitor=2")
		assert.Equal(t, page, cached)
		assert.Equal(t, []string{""}, fake.galleryQueries())
	})

	t.Run("follows the cursor to older records and lets their screenshots be read", func(t *testing.T) {
		fake := setupPelicanUpstreamArt(t)
		success, _, page := pelicanUpstreamRecordsResponse(t, older)
		require.True(t, success)
		require.Len(t, page.Items, 1)
		assert.Equal(t, "pc_44444444444444444444444444444444", page.Items[0].ID)
		assert.False(t, page.HasMore)
		assert.Empty(t, page.NextAt)
		assert.Equal(t, []string{"before.createdAt=2026-12-15T09%3A29%3A00Z&before.id=pc_33333333333333333333333333333333"}, fake.galleryQueries())
		// The older record is not in the feed; the gallery page published it.
		olderArt := pelicanUpstreamArtResponse(t, page.Items[0].ID)
		require.Equal(t, http.StatusOK, olderArt.Code)
		assert.Equal(t, "RIFF-older-screenshot", olderArt.Body.String())
	})

	t.Run("filters by one of the group's models", func(t *testing.T) {
		fake := setupPelicanUpstreamArt(t)
		success, _, page := pelicanUpstreamRecordsResponse(t, "monitor=2&model=m-b")
		require.True(t, success)
		require.Len(t, page.Items, 1)
		assert.Equal(t, "m-b", page.Items[0].Model)
		assert.False(t, page.HasMore)
		assert.Equal(t, []string{"model=m-b"}, fake.galleryQueries())
	})

	t.Run("does not offer a cursor this endpoint would refuse", func(t *testing.T) {
		setupPelicanUpstreamArt(t)
		success, _, page := pelicanUpstreamRecordsResponse(t, "monitor=2&model=m-c")
		require.True(t, success)
		require.Len(t, page.Items, 1)
		assert.False(t, page.HasMore)
		assert.Empty(t, page.NextAt)
		assert.Empty(t, page.NextID)
	})

	for _, tc := range []struct{ name, query string }{
		{"a group the feed does not list", "monitor=9"},
		{"a model outside the group", "monitor=2&model=m-z"},
		{"a cursor without its record", "monitor=2&before_id=pc_44444444444444444444444444444444"},
		{"a cursor without its time", "monitor=2&before_at=2026-12-15T09%3A29%3A00Z"},
		{"a cursor time that is not a time", "monitor=2&before_at=yesterday&before_id=pc_44444444444444444444444444444444"},
		{"a cursor record that is not a record id", "monitor=2&before_at=2026-12-15T09%3A29%3A00Z&before_id=..%2Fx"},
		{"a group that is not a number", "monitor=x"},
	} {
		t.Run("refuses "+tc.name+" without asking the source", func(t *testing.T) {
			fake := setupPelicanUpstreamArt(t)
			success, message, _ := pelicanUpstreamRecordsResponse(t, tc.query)
			assert.False(t, success)
			assert.NotEmpty(t, message)
			assert.Empty(t, fake.galleryQueries())
		})
	}

	t.Run("answers a failing source as a failure and asks again for the next visitor", func(t *testing.T) {
		fake := setupPelicanUpstreamArt(t)
		fake.failing.Store(true)
		success, message, _ := pelicanUpstreamRecordsResponse(t, "monitor=2")
		assert.False(t, success)
		assert.Contains(t, message, "Failed to load")
		fake.failing.Store(false)
		success, _, _ = pelicanUpstreamRecordsResponse(t, "monitor=2")
		assert.True(t, success)
		assert.Len(t, fake.galleryQueries(), 1)
	})

	t.Run("does not ask for pages while the feed is failing", func(t *testing.T) {
		fake := setupPelicanUpstreamArt(t)
		pelicanUpstream.Lock()
		pelicanUpstream.retryAt = time.Now().Add(time.Minute)
		pelicanUpstream.Unlock()
		success, message, _ := pelicanUpstreamRecordsResponse(t, "monitor=2")
		assert.False(t, success)
		assert.Contains(t, message, "Failed to load")
		assert.Empty(t, fake.galleryQueries())
	})
}
