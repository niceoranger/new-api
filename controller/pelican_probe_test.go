package controller

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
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
