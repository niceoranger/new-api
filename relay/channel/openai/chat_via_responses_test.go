package openai

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/relayconvert"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newResponsesChatTestContext(t *testing.T, body string, isStream bool) (*gin.Context, *httptest.ResponseRecorder, *http.Response, *relaycommon.RelayInfo) {
	t.Helper()

	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	c.Set(common.RequestIdKey, "responses-test")

	resp := &http.Response{
		StatusCode: http.StatusOK,
		Body:       io.NopCloser(strings.NewReader(body)),
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
	}
	info := &relaycommon.RelayInfo{
		ChannelMeta:        &relaycommon.ChannelMeta{UpstreamModelName: "gpt-test"},
		IsStream:           isStream,
		RelayFormat:        types.RelayFormatOpenAI,
		ShouldIncludeUsage: true,
		DisablePing:        true,
	}
	return c, recorder, resp, info
}

func TestOaiResponsesToChatStreamHandlerConvertsSSEOrderAndUsage(t *testing.T) {
	oldMode := gin.Mode()
	gin.SetMode(gin.TestMode)
	t.Cleanup(func() { gin.SetMode(oldMode) })

	oldTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 30
	t.Cleanup(func() { constant.StreamingTimeout = oldTimeout })

	body := strings.Join([]string{
		`data: {"type":"response.created","response":{"id":"resp_1","model":"gpt-test","created_at":1710000000}}`,
		`data: {"type":"response.output_text.delta","delta":"hello"}`,
		`data: {"type":"response.output_item.added","output_index":1,"item":{"type":"function_call","id":"fc_1","call_id":"call_1","name":"lookup"}}`,
		`data: {"type":"response.function_call_arguments.delta","output_index":1,"delta":"{\"q\":\"x\"}"}`,
		`data: {"type":"response.completed","response":{"status":"completed","usage":{"input_tokens":2,"output_tokens":3,"total_tokens":5}}}`,
		`data: [DONE]`,
		``,
	}, "\n")

	c, recorder, resp, info := newResponsesChatTestContext(t, body, true)

	usage, err := OaiResponsesToChatStreamHandler(c, info, resp)
	require.Nil(t, err)
	require.NotNil(t, usage)
	require.Equal(t, 2, usage.PromptTokens)
	require.Equal(t, 3, usage.CompletionTokens)
	require.Equal(t, 5, usage.TotalTokens)

	got := recorder.Body.String()
	require.Equal(t, "text/event-stream", recorder.Header().Get("Content-Type"))
	require.Contains(t, got, `"role":"assistant"`)
	require.Contains(t, got, `"content":"hello"`)
	require.Contains(t, got, `"name":"lookup"`)
	require.Contains(t, got, `"arguments":"{\"q\":\"x\"}"`)
	require.Contains(t, got, `"finish_reason":"tool_calls"`)
	require.Contains(t, got, `"usage":{"prompt_tokens":2,"completion_tokens":3,"total_tokens":5`)
	require.Contains(t, got, `data: [DONE]`)
	requireOrderedSubstrings(t, got,
		`"role":"assistant"`,
		`"content":"hello"`,
		`"name":"lookup"`,
		`"arguments":"{\"q\":\"x\"}"`,
		`"finish_reason":"tool_calls"`,
		`"usage":{"prompt_tokens":2,"completion_tokens":3,"total_tokens":5`,
		`data: [DONE]`,
	)
}

func TestOaiResponsesToChatStreamHandlerConvertsClaudeSSETerminalsAndUsage(t *testing.T) {
	oldMode := gin.Mode()
	gin.SetMode(gin.TestMode)
	t.Cleanup(func() { gin.SetMode(oldMode) })

	oldTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 30
	t.Cleanup(func() { constant.StreamingTimeout = oldTimeout })

	body := strings.Join([]string{
		`data: {"type":"response.created","response":{"id":"resp_1","model":"gpt-test","created_at":1710000000}}`,
		`data: {"type":"response.output_text.delta","delta":"hello"}`,
		`data: {"type":"response.completed","response":{"status":"completed","usage":{"input_tokens":2,"output_tokens":3,"total_tokens":5}}}`,
		`data: [DONE]`,
		``,
	}, "\n")

	c, recorder, resp, info := newResponsesChatTestContext(t, body, true)
	info.RelayFormat = types.RelayFormatClaude

	usage, err := OaiResponsesToChatStreamHandler(c, info, resp)
	require.Nil(t, err)
	require.NotNil(t, usage)
	assert.Equal(t, 2, usage.PromptTokens)
	assert.Equal(t, 3, usage.CompletionTokens)
	assert.Equal(t, 5, usage.TotalTokens)

	got := recorder.Body.String()
	assert.Equal(t, "text/event-stream", recorder.Header().Get("Content-Type"))
	assert.Equal(t, 1, strings.Count(got, "event: message_start\n"))
	assert.Equal(t, 1, strings.Count(got, "event: content_block_stop\n"))
	assert.Equal(t, 1, strings.Count(got, "event: message_delta\n"))
	assert.Equal(t, 1, strings.Count(got, "event: message_stop\n"))

	messageDeltaFrame := ""
	for frame := range strings.SplitSeq(got, "\n\n") {
		if strings.HasPrefix(frame, "event: message_delta\n") {
			messageDeltaFrame = frame
			break
		}
	}
	require.NotEmpty(t, messageDeltaFrame)
	assert.Contains(t, messageDeltaFrame, `"type":"message_delta"`)
	assert.Contains(t, messageDeltaFrame, `"stop_reason":"end_turn"`)
	assert.Contains(t, messageDeltaFrame, `"input_tokens":2`)
	assert.Contains(t, messageDeltaFrame, `"output_tokens":3`)
	requireOrderedSubstrings(t, got,
		"event: message_start\n",
		"event: content_block_stop\n",
		"event: message_delta\n",
		"event: message_stop\n",
	)
}

func TestOaiResponsesToChatBufferedStreamHandlerReturnsJSONFromSSE(t *testing.T) {
	oldMode := gin.Mode()
	gin.SetMode(gin.TestMode)
	t.Cleanup(func() { gin.SetMode(oldMode) })

	body := strings.Join([]string{
		`data: {"type":"response.output_text.delta","delta":"buffered text"}`,
		`data: {"type":"response.output_item.added","output_index":0,"item":{"type":"function_call","id":"fc_1","call_id":"call_1","name":"lookup"}}`,
		`data: {"type":"response.function_call_arguments.delta","output_index":0,"delta":"{\"q\":\"x\"}"}`,
		`data: {"type":"response.done","response":{"model":"gpt-test","status":"completed","usage":{"input_tokens":1,"output_tokens":2,"total_tokens":3}}}`,
		`data: [DONE]`,
		``,
	}, "\n")

	c, recorder, resp, info := newResponsesChatTestContext(t, body, false)

	usage, err := OaiResponsesToChatBufferedStreamHandler(c, info, resp)
	require.Nil(t, err)
	require.NotNil(t, usage)
	require.Equal(t, 3, usage.TotalTokens)

	got := recorder.Body.String()
	require.NotContains(t, got, `data:`)
	require.Contains(t, got, `"object":"chat.completion"`)
	require.Contains(t, got, `"content":"buffered text"`)
	require.Contains(t, got, `"name":"lookup"`)
	require.Contains(t, got, `"arguments":"{\"q\":\"x\"}"`)
	require.Contains(t, got, `"finish_reason":"tool_calls"`)
}

func TestOaiResponsesToChatBufferedStreamHandlerPreservesInterleavedClaudeContent(t *testing.T) {
	oldMode := gin.Mode()
	gin.SetMode(gin.TestMode)
	t.Cleanup(func() { gin.SetMode(oldMode) })

	body := strings.Join([]string{
		`data: {"type":"response.output_item.added","output_index":0,"item":{"type":"reasoning","id":"rs_1","summary":[]}}`,
		`data: {"type":"response.reasoning_summary_text.delta","output_index":0,"item_id":"rs_1","delta":"**Planning file inspection**"}`,
		`data: {"type":"response.output_item.added","output_index":1,"item":{"type":"message","id":"msg_1","role":"assistant","content":[]}}`,
		`data: {"type":"response.output_text.delta","output_index":1,"item_id":"msg_1","delta":"I’ll inspect the starter repository."}`,
		`data: {"type":"response.output_item.added","output_index":2,"item":{"type":"reasoning","id":"rs_2","summary":[]}}`,
		`data: {"type":"response.reasoning_summary_text.delta","output_index":2,"item_id":"rs_2","delta":"**Clarifying environment task requirements**"}`,
		`data: {"type":"response.output_item.added","output_index":3,"item":{"type":"message","id":"msg_2","role":"assistant","content":[]}}`,
		`data: {"type":"response.output_text.delta","output_index":3,"item_id":"msg_2","delta":"What would you like me to build?"}`,
		`data: {"type":"response.done","response":{"id":"resp_1","model":"gpt-test","status":"completed","usage":{"input_tokens":1,"output_tokens":2,"total_tokens":3}}}`,
		`data: [DONE]`,
		``,
	}, "\n")

	c, recorder, resp, info := newResponsesChatTestContext(t, body, false)
	info.RelayFormat = types.RelayFormatClaude

	usage, apiErr := OaiResponsesToChatBufferedStreamHandler(c, info, resp)
	require.Nil(t, apiErr)
	require.NotNil(t, usage)
	assert.Equal(t, 3, usage.TotalTokens)

	var claudeResponse dto.ClaudeResponse
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &claudeResponse))
	require.Len(t, claudeResponse.Content, 4)
	assert.Equal(t, []string{"thinking", "text", "thinking", "text"}, []string{
		claudeResponse.Content[0].Type,
		claudeResponse.Content[1].Type,
		claudeResponse.Content[2].Type,
		claudeResponse.Content[3].Type,
	})
	require.NotNil(t, claudeResponse.Content[0].Thinking)
	require.NotNil(t, claudeResponse.Content[2].Thinking)
	assert.Equal(t, "**Planning file inspection**", *claudeResponse.Content[0].Thinking)
	assert.Equal(t, "I’ll inspect the starter repository.", claudeResponse.Content[1].GetText())
	assert.Equal(t, "**Clarifying environment task requirements**", *claudeResponse.Content[2].Thinking)
	assert.Equal(t, "What would you like me to build?", claudeResponse.Content[3].GetText())
}

func TestOaiChatToResponsesStreamHandlerConvertsSSEOrderAndUsage(t *testing.T) {
	oldMode := gin.Mode()
	gin.SetMode(gin.TestMode)
	t.Cleanup(func() { gin.SetMode(oldMode) })

	oldTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 30
	t.Cleanup(func() { constant.StreamingTimeout = oldTimeout })

	body := strings.Join([]string{
		`data: {"id":"chatcmpl_1","object":"chat.completion.chunk","created":1710000000,"model":"gpt-test","choices":[{"index":0,"delta":{"role":"assistant"},"finish_reason":null}]}`,
		`data: {"id":"chatcmpl_1","object":"chat.completion.chunk","created":1710000000,"model":"gpt-test","choices":[{"index":0,"delta":{"content":"hello"},"finish_reason":null}]}`,
		`data: {"id":"chatcmpl_1","object":"chat.completion.chunk","created":1710000000,"model":"gpt-test","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"lookup"}}]},"finish_reason":null}]}`,
		`data: {"id":"chatcmpl_1","object":"chat.completion.chunk","created":1710000000,"model":"gpt-test","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"{\"q\":\"x\"}"}}]},"finish_reason":null}]}`,
		`data: {"id":"chatcmpl_1","object":"chat.completion.chunk","created":1710000000,"model":"gpt-test","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`,
		`data: {"id":"chatcmpl_1","object":"chat.completion.chunk","created":1710000000,"model":"gpt-test","choices":[],"usage":{"prompt_tokens":2,"completion_tokens":3,"total_tokens":5}}`,
		`data: [DONE]`,
		``,
	}, "\n")

	c, recorder, resp, info := newResponsesChatTestContext(t, body, true)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)

	usage, err := OaiChatToResponsesStreamHandler(c, info, resp)
	require.Nil(t, err)
	require.NotNil(t, usage)
	require.Equal(t, 2, usage.PromptTokens)
	require.Equal(t, 3, usage.CompletionTokens)
	require.Equal(t, 5, usage.TotalTokens)

	got := recorder.Body.String()
	require.Equal(t, "text/event-stream", recorder.Header().Get("Content-Type"))
	require.Contains(t, got, `event: response.created`)
	require.Contains(t, got, `event: response.output_text.delta`)
	require.Contains(t, got, `"delta":"hello"`)
	require.Contains(t, got, `event: response.function_call_arguments.delta`)
	require.Contains(t, got, `"delta":"{\"q\":\"x\"}"`)
	require.Contains(t, got, `event: response.completed`)
	require.Contains(t, got, `"input_tokens":2`)
	require.Contains(t, got, `"output_tokens":3`)
	requireOrderedSubstrings(t, got,
		`event: response.created`,
		`event: response.output_item.added`,
		`event: response.output_text.delta`,
		`event: response.output_item.added`,
		`event: response.function_call_arguments.delta`,
		`event: response.output_text.done`,
		`event: response.function_call_arguments.done`,
		`event: response.completed`,
	)
}

func TestOaiChatToResponsesStreamHandlerRestoresCodexCustomToolCall(t *testing.T) {
	oldMode := gin.Mode()
	gin.SetMode(gin.TestMode)
	t.Cleanup(func() { gin.SetMode(oldMode) })

	oldTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 30
	t.Cleanup(func() { constant.StreamingTimeout = oldTimeout })

	body := strings.Join([]string{
		`data: {"id":"chatcmpl_1","object":"chat.completion.chunk","created":1710000000,"model":"gpt-test","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_exec","type":"function","function":{"name":"exec","arguments":"{\"input\":"}}]},"finish_reason":null}]}`,
		`data: {"id":"chatcmpl_1","object":"chat.completion.chunk","created":1710000000,"model":"gpt-test","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"\"ls -la\"}"}}]},"finish_reason":null}]}`,
		`data: {"id":"chatcmpl_1","object":"chat.completion.chunk","created":1710000000,"model":"gpt-test","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`,
		`data: [DONE]`,
		``,
	}, "\n")

	c, recorder, resp, info := newResponsesChatTestContext(t, body, true)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	tools, marshalErr := common.Marshal([]map[string]any{
		{"type": "custom", "name": "exec", "description": "Run a shell command", "format": map[string]any{"type": "text"}},
	})
	require.NoError(t, marshalErr)
	converted, convertErr := service.ConvertRequestByID(c, info, relayconvert.ConverterOpenAIResponsesToOpenAIChat, &dto.OpenAIResponsesRequest{
		Model: "gpt-test",
		Input: []byte(`"list files"`),
		Tools: tools,
	})
	require.NoError(t, convertErr)
	chatRequest, ok := converted.Value.(*dto.GeneralOpenAIRequest)
	require.True(t, ok)
	require.Len(t, chatRequest.Tools, 1)
	assert.Equal(t, "function", chatRequest.Tools[0].Type)
	assert.Equal(t, "exec", chatRequest.Tools[0].Function.Name)

	_, err := OaiChatToResponsesStreamHandler(c, info, resp)
	require.Nil(t, err)

	got := recorder.Body.String()
	assert.NotContains(t, got, `event: response.function_call_arguments`)
	assert.Contains(t, got, `"delta":"ls -la"`)
	assert.Contains(t, got, `"input":"ls -la"`)
	requireOrderedSubstrings(t, got,
		`event: response.output_item.added`,
		`"type":"custom_tool_call"`,
		`event: response.custom_tool_call_input.delta`,
		`event: response.custom_tool_call_input.done`,
		`event: response.output_item.done`,
		`event: response.completed`,
		`"type":"custom_tool_call"`,
	)
}

func TestConvertedStreamHandlersRecordUpstreamTerminal(t *testing.T) {
	oldMode := gin.Mode()
	gin.SetMode(gin.TestMode)
	t.Cleanup(func() { gin.SetMode(oldMode) })

	oldTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 30
	t.Cleanup(func() { constant.StreamingTimeout = oldTimeout })

	responsesComplete := strings.Join([]string{
		`data: {"type":"response.created","response":{"id":"resp_1","model":"gpt-test","created_at":1710000000}}`,
		`data: {"type":"response.output_text.delta","delta":"hello"}`,
		`data: {"type":"response.completed","response":{"status":"completed","usage":{"input_tokens":2,"output_tokens":3,"total_tokens":5}}}`,
		`data: [DONE]`,
		``,
	}, "\n")
	responsesTruncated := strings.Join([]string{
		`data: {"type":"response.created","response":{"id":"resp_1","model":"gpt-test","created_at":1710000000}}`,
		`data: {"type":"response.output_text.delta","delta":"hello"}`,
		``,
	}, "\n")
	chatComplete := strings.Join([]string{
		`data: {"id":"chatcmpl_1","object":"chat.completion.chunk","created":1710000000,"model":"gpt-test","choices":[{"index":0,"delta":{"content":"hello"},"finish_reason":null}]}`,
		`data: {"id":"chatcmpl_1","object":"chat.completion.chunk","created":1710000000,"model":"gpt-test","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`,
		`data: [DONE]`,
		``,
	}, "\n")
	chatTruncated := strings.Join([]string{
		`data: {"id":"chatcmpl_1","object":"chat.completion.chunk","created":1710000000,"model":"gpt-test","choices":[{"index":0,"delta":{"content":"hello"},"finish_reason":null}]}`,
		``,
	}, "\n")

	for _, tc := range []struct {
		name    string
		body    string
		handler func(*gin.Context, *relaycommon.RelayInfo, *http.Response) (*dto.Usage, *types.NewAPIError)
		want    relaycommon.ResponseOutcome
	}{
		{"responses to chat complete", responsesComplete, OaiResponsesToChatStreamHandler, relaycommon.ResponseOutcomeCompleted},
		{"responses to chat truncated", responsesTruncated, OaiResponsesToChatStreamHandler, relaycommon.ResponseOutcomeUnknown},
		{"chat to responses complete", chatComplete, OaiChatToResponsesStreamHandler, relaycommon.ResponseOutcomeCompleted},
		{"chat to responses truncated", chatTruncated, OaiChatToResponsesStreamHandler, relaycommon.ResponseOutcomeUnknown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _, resp, info := newResponsesChatTestContext(t, tc.body, true)
			_, err := tc.handler(c, info, resp)
			require.Nil(t, err)
			outcome := info.StreamStatus.OutcomeSnapshot()
			assert.True(t, outcome.ExpectsTerminal)
			assert.Equal(t, tc.want, outcome.Response)
		})
	}
}

const oaiStreamChunkHead = `{"id":"chatcmpl_1","object":"chat.completion.chunk","created":1710000000,"model":"gpt-test","choices":[`

const oaiStreamUsageChunk = `{"id":"chatcmpl_1","object":"chat.completion.chunk","created":1710000000,"model":"gpt-test","choices":[],"usage":{"prompt_tokens":2,"completion_tokens":3,"total_tokens":5}}`

// gatedStreamBody hands the stream scanner one upstream SSE frame per token the
// test sends on release. The handler cannot read further until the test allows
// it, so the test decides exactly when each upstream frame arrives.
type gatedStreamBody struct {
	frames  []string
	release chan struct{}
	closed  chan struct{}
	once    sync.Once
	pending string
}

func newGatedStreamBody(frames ...string) *gatedStreamBody {
	return &gatedStreamBody{
		frames:  frames,
		release: make(chan struct{}, len(frames)),
		closed:  make(chan struct{}),
	}
}

func (b *gatedStreamBody) Read(p []byte) (int, error) {
	if b.pending == "" {
		select {
		case <-b.closed:
			return 0, io.EOF
		default:
		}
		select {
		case <-b.release:
			if len(b.frames) == 0 {
				return 0, io.EOF
			}
			b.pending = b.frames[0]
			b.frames = b.frames[1:]
		case <-b.closed:
			return 0, io.EOF
		}
	}
	n := copy(p, b.pending)
	b.pending = b.pending[n:]
	return n, nil
}

func (b *gatedStreamBody) Close() error {
	b.once.Do(func() { close(b.closed) })
	return nil
}

// notifyWriter reports every payload the handler writes so a test can wait for
// one client frame to be flushed instead of sleeping.
type notifyWriter struct {
	gin.ResponseWriter
	writes chan<- string
}

func (w *notifyWriter) Write(p []byte) (int, error) {
	n, err := w.ResponseWriter.Write(p)
	w.notify(string(p))
	return n, err
}

func (w *notifyWriter) WriteString(s string) (int, error) {
	n, err := io.WriteString(w.ResponseWriter, s)
	w.notify(s)
	return n, err
}

func (w *notifyWriter) notify(payload string) {
	select {
	case w.writes <- payload:
	default:
	}
}

// gatedChatStream runs OaiStreamHandler over a frame-gated upstream and
// exposes what the client received.
type gatedChatStream struct {
	c        *gin.Context
	recorder *httptest.ResponseRecorder
	resp     *http.Response
	info     *relaycommon.RelayInfo
	body     *gatedStreamBody
	writes   chan string
	done     chan gatedChatStreamResult
}

type gatedChatStreamResult struct {
	usage *dto.Usage
	err   *types.NewAPIError
}

func newGatedChatStream(t *testing.T, includeUsage bool, frames ...string) *gatedChatStream {
	t.Helper()
	c, recorder, resp, info := newResponsesChatTestContext(t, "", true)
	info.ShouldIncludeUsage = includeUsage
	info.RelayMode = relayconstant.RelayModeChatCompletions
	stream := &gatedChatStream{
		c:        c,
		recorder: recorder,
		resp:     resp,
		info:     info,
		body:     newGatedStreamBody(frames...),
		writes:   make(chan string, 64),
		done:     make(chan gatedChatStreamResult, 1),
	}
	c.Writer = &notifyWriter{ResponseWriter: c.Writer, writes: stream.writes}
	resp.Body = stream.body
	return stream
}

func (s *gatedChatStream) start() {
	go func() {
		usage, err := OaiStreamHandler(s.c, s.info, s.resp)
		s.done <- gatedChatStreamResult{usage: usage, err: err}
	}()
}

func (s *gatedChatStream) wait(t *testing.T) gatedChatStreamResult {
	t.Helper()
	select {
	case result := <-s.done:
		return result
	case <-time.After(10 * time.Second):
		t.Fatal("OaiStreamHandler did not return")
		return gatedChatStreamResult{}
	}
}

func waitForClientWrite(t *testing.T, writes <-chan string, marker string) {
	t.Helper()
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	for {
		select {
		case payload := <-writes:
			if strings.Contains(payload, marker) {
				return
			}
		case <-timer.C:
			t.Fatalf("client never received %q before the next upstream frame was released", marker)
		}
	}
}

func sseFrames(frames ...string) []string {
	sse := make([]string, 0, len(frames)+1)
	for _, frame := range frames {
		sse = append(sse, "data: "+frame+"\n\n")
	}
	return append(sse, "data: [DONE]\n\n")
}

// TestOaiStreamHandlerForwardsChunksWithoutOneFrameLag reproduces the slow
// upstream first-token delay: a chunk that carries output must reach the client
// as soon as it arrives, not when the following chunk arrives. Only a
// usage-only chunk the client did not ask for stays buffered, because the
// end-of-stream filter may still drop it.
func TestOaiStreamHandlerForwardsChunksWithoutOneFrameLag(t *testing.T) {
	oldMode := gin.Mode()
	gin.SetMode(gin.TestMode)
	t.Cleanup(func() { gin.SetMode(oldMode) })

	oldTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 30
	t.Cleanup(func() { constant.StreamingTimeout = oldTimeout })

	role := oaiStreamChunkHead + `{"index":0,"delta":{"role":"assistant","content":""},"finish_reason":null}]}`
	hello := oaiStreamChunkHead + `{"index":0,"delta":{"content":"Hello"},"finish_reason":null}]}`
	toolCall := oaiStreamChunkHead + `{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"lookup","arguments":"{\"q\":"}}]},"finish_reason":null}]}`
	finish := oaiStreamChunkHead + `{"index":0,"delta":{},"finish_reason":"stop"}]}`
	emptyTail := `{"id":"chatcmpl_1","object":"chat.completion.chunk","created":1710000000,"model":"gpt-test","choices":[],"system_fingerprint":"fp_tail"}`

	for _, tc := range []struct {
		name         string
		frames       []string
		includeUsage bool
		// immediate lists, per upstream frame, the text the client must have
		// received before the next frame is released; "" marks a buffered frame.
		immediate []string
		forwarded []string
	}{
		{
			name:         "usage requested forwards every chunk on arrival",
			frames:       []string{role, hello, toolCall, finish, oaiStreamUsageChunk},
			includeUsage: true,
			immediate:    []string{`"role":"assistant"`, `"content":"Hello"`, `"name":"lookup"`, `"finish_reason":"stop"`, `"prompt_tokens":2`},
			forwarded:    []string{role, hello, toolCall, finish, oaiStreamUsageChunk},
		},
		{
			name:         "usage not requested drops the usage-only last chunk",
			frames:       []string{role, hello, finish, oaiStreamUsageChunk},
			includeUsage: false,
			immediate:    []string{`"role":"assistant"`, `"content":"Hello"`, `"finish_reason":"stop"`, ""},
			forwarded:    []string{role, hello, finish},
		},
		{
			name:         "usage on the second-to-last chunk is still forwarded",
			frames:       []string{hello, oaiStreamUsageChunk, emptyTail},
			includeUsage: false,
			immediate:    []string{`"content":"Hello"`, "", `fp_tail`},
			forwarded:    []string{hello, oaiStreamUsageChunk, emptyTail},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stream := newGatedChatStream(t, tc.includeUsage, sseFrames(tc.frames...)...)
			stream.start()
			for _, marker := range tc.immediate {
				stream.body.release <- struct{}{}
				if marker != "" {
					waitForClientWrite(t, stream.writes, marker)
				}
			}
			stream.body.release <- struct{}{} // data: [DONE]
			result := stream.wait(t)
			require.Nil(t, result.err)
			require.NotNil(t, result.usage)
			assert.Equal(t, 2, result.usage.PromptTokens)
			assert.Equal(t, 3, result.usage.CompletionTokens)
			assert.Equal(t, 5, result.usage.TotalTokens)

			var want strings.Builder
			for _, frame := range tc.forwarded {
				want.WriteString("data: " + frame + "\n\n")
			}
			want.WriteString("data: [DONE]\n\n")
			assert.Equal(t, want.String(), stream.recorder.Body.String())
		})
	}
}

// TestOaiStreamHandlerThinkingToContentKeepsTagOrderWithImmediateForwarding
// covers the stateful think-tag conversion: the opening tag, the closing tag
// and the text deltas must still be emitted once and in order when every chunk
// is forwarded on arrival.
func TestOaiStreamHandlerThinkingToContentKeepsTagOrderWithImmediateForwarding(t *testing.T) {
	oldMode := gin.Mode()
	gin.SetMode(gin.TestMode)
	t.Cleanup(func() { gin.SetMode(oldMode) })

	oldTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 30
	t.Cleanup(func() { constant.StreamingTimeout = oldTimeout })

	reason1 := oaiStreamChunkHead + `{"index":0,"delta":{"reasoning_content":"plan"},"finish_reason":null}]}`
	reason2 := oaiStreamChunkHead + `{"index":0,"delta":{"reasoning_content":" more"},"finish_reason":null}]}`
	content := oaiStreamChunkHead + `{"index":0,"delta":{"content":"Hi"},"finish_reason":null}]}`
	finish := oaiStreamChunkHead + `{"index":0,"delta":{},"finish_reason":"stop"}]}`

	stream := newGatedChatStream(t, false, sseFrames(reason1, reason2, content, finish, oaiStreamUsageChunk)...)
	stream.info.ChannelSetting.ThinkingToContent = true
	stream.info.ThinkingContentInfo = relaycommon.ThinkingContentInfo{IsFirstThinkingContent: true}
	stream.start()
	for _, marker := range []string{`plan`, `" more"`, `"Hi"`, `"stop"`, ""} {
		stream.body.release <- struct{}{}
		if marker != "" {
			waitForClientWrite(t, stream.writes, marker)
		}
	}
	stream.body.release <- struct{}{} // data: [DONE]
	result := stream.wait(t)
	require.Nil(t, result.err)

	// The re-marshalled deltas escape the tag brackets, so compare decoded content.
	var deltas []string
	doneEvents := 0
	for frame := range strings.SplitSeq(stream.recorder.Body.String(), "\n\n") {
		payload, ok := strings.CutPrefix(frame, "data: ")
		if !ok {
			continue
		}
		if payload == "[DONE]" {
			doneEvents++
			continue
		}
		var chunkResponse dto.ChatCompletionsStreamResponse
		require.NoError(t, common.UnmarshalJsonStr(payload, &chunkResponse))
		require.Len(t, chunkResponse.Choices, 1)
		assert.Empty(t, chunkResponse.Choices[0].Delta.GetReasoningContent(), "reasoning must be converted to content")
		deltas = append(deltas, chunkResponse.Choices[0].Delta.GetContentString())
	}
	assert.Equal(t, []string{"<think>\nplan", " more", "\n</think>\n", "Hi", ""}, deltas)
	assert.Equal(t, 1, doneEvents)
	assert.True(t, strings.HasSuffix(stream.recorder.Body.String(), "data: [DONE]\n\n"))
}

// TestOaiStreamHandlerWritesSingleChunkStreamOnce guards the end-of-stream
// flush against re-sending a frame that was already forwarded on arrival, and
// keeps dropping a usage-only frame the client did not ask for.
func TestOaiStreamHandlerWritesSingleChunkStreamOnce(t *testing.T) {
	oldMode := gin.Mode()
	gin.SetMode(gin.TestMode)
	t.Cleanup(func() { gin.SetMode(oldMode) })

	oldTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 30
	t.Cleanup(func() { constant.StreamingTimeout = oldTimeout })

	single := `{"id":"chatcmpl_1","object":"chat.completion.chunk","created":1710000000,"model":"gpt-test","choices":[{"index":0,"delta":{"content":"Hi"},"finish_reason":"stop"}],"usage":{"prompt_tokens":2,"completion_tokens":3,"total_tokens":5}}`
	for _, tc := range []struct {
		name         string
		frame        string
		includeUsage bool
		forwarded    bool
	}{
		{"content chunk with usage requested", single, true, true},
		{"content chunk without usage request", single, false, true},
		{"usage-only chunk without usage request", oaiStreamUsageChunk, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stream := newGatedChatStream(t, tc.includeUsage, sseFrames(tc.frame)...)
			stream.start()
			stream.body.release <- struct{}{}
			stream.body.release <- struct{}{} // data: [DONE]
			result := stream.wait(t)
			require.Nil(t, result.err)
			require.NotNil(t, result.usage)
			assert.Equal(t, 2, result.usage.PromptTokens)
			assert.Equal(t, 3, result.usage.CompletionTokens)

			want := ""
			if tc.forwarded {
				want += "data: " + tc.frame + "\n\n"
			}
			want += "data: [DONE]\n\n"
			assert.Equal(t, want, stream.recorder.Body.String())
			if tc.forwarded {
				assert.Equal(t, 1, stream.info.SendResponseCount)
			} else {
				assert.Equal(t, 0, stream.info.SendResponseCount)
			}
		})
	}
}

// TestOaiStreamHandlerClientDisconnectAfterFirstChunkWritesNothingMore covers
// a client that leaves right after the first chunk while the upstream is still
// slow: the first chunk must not be written twice and no later chunk or
// terminal event may follow it.
func TestOaiStreamHandlerClientDisconnectAfterFirstChunkWritesNothingMore(t *testing.T) {
	oldMode := gin.Mode()
	gin.SetMode(gin.TestMode)
	t.Cleanup(func() { gin.SetMode(oldMode) })

	oldTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 30
	t.Cleanup(func() { constant.StreamingTimeout = oldTimeout })

	first := oaiStreamChunkHead + `{"index":0,"delta":{"content":"first"},"finish_reason":null}]}`
	second := oaiStreamChunkHead + `{"index":0,"delta":{"content":"second"},"finish_reason":null}]}`
	c, recorder, resp, info := newResponsesChatTestContext(t, "", true)
	info.RelayMode = relayconstant.RelayModeChatCompletions
	ctx, cancel := context.WithCancel(c.Request.Context())
	t.Cleanup(cancel)
	c.Request = c.Request.WithContext(ctx)
	c.Writer = &cancelAfterWriter{ResponseWriter: c.Writer, needle: `"content":"first"`, cancel: cancel}
	body := newGatedStreamBody(sseFrames(first, second)...)
	resp.Body = body
	body.release <- struct{}{} // only the first frame ever leaves the upstream

	usage, apiErr := OaiStreamHandler(c, info, resp)

	require.Nil(t, apiErr)
	require.NotNil(t, usage)
	require.NotNil(t, info.StreamStatus)
	assert.Contains(t,
		[]relaycommon.StreamEndReason{relaycommon.StreamEndReasonClientGone, relaycommon.StreamEndReasonHandlerStop},
		info.StreamStatus.EndReason)
	got := recorder.Body.String()
	assert.Equal(t, 1, strings.Count(got, `"content":"first"`), "first chunk must be written exactly once")
	assert.NotContains(t, got, "second")
	assert.NotContains(t, got, "[DONE]")
	assert.Equal(t, 1, info.SendResponseCount)
}

func requireOrderedSubstrings(t *testing.T, s string, parts ...string) {
	t.Helper()

	offset := 0
	for _, part := range parts {
		idx := strings.Index(s[offset:], part)
		require.NotEqualf(t, -1, idx, "missing %q after byte offset %d", part, offset)
		offset += idx + len(part)
	}
}
