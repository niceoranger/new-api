package controller

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	hostdto "github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/pelican"
	"github.com/QuantumNous/new-api/relay"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

// SSE framing, reasoning and repeated output snapshots can be much larger than
// the answer. The artwork parser applies MaxSVGBytes to the isolated SVG.
const pelicanWireLimit = 8 << 20
const pelicanAnswerLimit = 2 * pelican.MaxSVGBytes

var errPelicanProbe = errors.New("model request failed")

type pelicanCapture struct {
	header http.Header
	body   bytes.Buffer
	cancel context.CancelCauseFunc
}

func (w *pelicanCapture) Header() http.Header { return w.header }
func (w *pelicanCapture) WriteHeader(int)     {}
func (w *pelicanCapture) Flush()              {}

// Legacy Gin streams use CloseNotify. The request context closes the upstream
// reader, so the adaptor can drain its worker before returning.
func (w *pelicanCapture) CloseNotify() <-chan bool { return nil }
func (w *pelicanCapture) Write(p []byte) (int, error) {
	if len(p) > pelicanWireLimit-w.body.Len() {
		w.cancel(pelican.ErrTooLarge)
		return 0, pelican.ErrTooLarge
	}
	return w.body.Write(p)
}

// The shared chat handler logs its last frame verbatim if decoding fails.
// Only pass it frames it can decode, including when the wire limit cuts a line.
type pelicanChatStream struct {
	scanner *bufio.Scanner
	pending []byte
}

func (r *pelicanChatStream) Read(p []byte) (int, error) {
	if len(r.pending) == 0 {
		if !r.scanner.Scan() {
			if r.scanner.Err() != nil {
				return 0, pelican.ErrIncomplete
			}
			return 0, io.EOF
		}
		line := r.scanner.Bytes()
		if data, ok := bytes.CutPrefix(line, []byte("data:")); ok {
			data = bytes.TrimSpace(data)
			if len(data) != 0 && !bytes.Equal(data, []byte("[DONE]")) && common.Unmarshal(data, &dto.ChatCompletionsStreamResponse{}) != nil {
				return 0, pelican.ErrIncomplete
			}
		}
		r.pending = append(line, '\n')
	}
	n := copy(p, r.pending)
	r.pending = r.pending[n:]
	return n, nil
}

// generatePelican runs a single channel-test attempt without a wallet, token,
// retry policy, health update or consume log. The caller owns the deadline.
func generatePelican(ctx context.Context, group, modelName, mode string) (text string, err error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	defer func() {
		if ctx.Err() != nil {
			text, err = "", ctx.Err()
		}
	}()
	if group == "" || modelName == "" {
		return "", errPelicanProbe
	}
	messages := []dto.Message{{Role: "user", Content: pelican.Prompt}}
	var path string
	var format types.RelayFormat
	var request dto.Request
	switch mode {
	case "chat":
		path, format = "/v1/chat/completions", types.RelayFormatOpenAI
		request = &dto.GeneralOpenAIRequest{Model: modelName, Messages: messages, Stream: new(true)}
	case "responses":
		path, format = "/v1/responses", types.RelayFormatOpenAIResponses
		input, err := common.Marshal(messages)
		if err != nil {
			return "", errPelicanProbe
		}
		request = &dto.OpenAIResponsesRequest{Model: modelName, Input: input, Stream: new(true), Store: []byte("false")}
	default:
		return "", errPelicanProbe
	}

	ch, err := model.GetRandomSatisfiedChannel(group, modelName, 0, []hostdto.ChannelFilter{
		{Kind: hostdto.FilterRequestPath, RequestPath: path},
		{Kind: hostdto.FilterTaskPluginIdentity, RequestPath: path},
	})
	if err != nil || ch == nil || ch.Status != common.ChannelStatusEnabled || ctx.Err() != nil {
		return "", errPelicanProbe
	}
	// Standard polling persists the next index. Pick an enabled key on a
	// request-local copy so this probe does not advance production traffic.
	if ch.ChannelInfo.IsMultiKey && ch.ChannelInfo.MultiKeyMode == constant.MultiKeyModePolling {
		lock := model.GetChannelPollingLock(ch.Id)
		lock.Lock()
		local := *ch
		lock.Unlock()
		local.ChannelInfo.MultiKeyMode = constant.MultiKeyModeRandom
		ch = &local
	}
	requestCtx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	capture := &pelicanCapture{header: make(http.Header), cancel: cancel}
	c, _ := gin.CreateTestContext(capture)
	c.Request = httptest.NewRequestWithContext(requestCtx, http.MethodPost, path, nil)
	c.Request.Header.Set("Content-Type", "application/json")
	common.SetContextKey(c, constant.ContextKeyUsingGroup, group)
	common.SetContextKey(c, constant.ContextKeyUserGroup, group)
	defer common.CleanupBodyStorage(c)
	if middleware.SetupContextForSelectedChannel(c, ch, modelName) != nil {
		return "", errPelicanProbe
	}
	info, err := relaycommon.GenRelayInfo(c, format, request, nil)
	if err != nil {
		return "", errPelicanProbe
	}
	info.IsChannelTest, info.DisablePing, info.ShouldIncludeUsage = true, true, true
	info.InitChannelMeta(c)
	// Keep reasoning separate and preserve refusal/error fields on the wire.
	info.ChannelSetting.ThinkingToContent = false
	info.ChannelSetting.ForceFormat = false
	info.ChannelSetting.SystemPrompt = ""
	if helper.ModelMappedHelper(c, info, request) != nil || helper.ApplyReasoningModelSuffix(c, info, request) != nil {
		return "", errPelicanProbe
	}
	adaptor := relay.GetAdaptor(info.ApiType)
	if adaptor == nil {
		return "", errPelicanProbe
	}
	adaptor.Init(info)
	var converted any
	switch req := request.(type) {
	case *dto.GeneralOpenAIRequest:
		converted, err = adaptor.ConvertOpenAIRequest(c, info, req)
	case *dto.OpenAIResponsesRequest:
		converted, err = adaptor.ConvertOpenAIResponsesRequest(c, info, *req)
	}
	if err != nil || converted == nil {
		return "", errPelicanProbe
	}
	relaycommon.AppendRequestConversionFromRequest(info, converted)
	body, err := common.Marshal(converted)
	if err != nil {
		return "", errPelicanProbe
	}
	if len(info.ParamOverride) != 0 {
		before := gjson.ParseBytes(body)
		body, err = relaycommon.ApplyParamOverrideWithRelayInfo(body, info)
		if err != nil {
			return "", errPelicanProbe
		}
		// Keep the configured model parameters, but do not let an override
		// change the benchmark prompt, add tools, or attach an earlier turn.
		after := gjson.ParseBytes(body)
		for _, key := range []string{
			"messages", "input", "contents", "prompt", "instructions", "system", "systemInstruction", "system_instruction",
			"tools", "functions", "stream", "n", "store", "previous_response_id", "conversation",
		} {
			if before.Get(key).Raw != after.Get(key).Raw {
				return "", errPelicanProbe
			}
		}
	}
	c.Request.Body = io.NopCloser(bytes.NewReader(body))
	c.Request.ContentLength = int64(len(body))
	defer c.Request.Body.Close()
	raw, err := adaptor.DoRequest(c, info, bytes.NewReader(body))
	resp, _ := raw.(*http.Response)
	if resp != nil && resp.Body != nil {
		defer resp.Body.Close()
	}
	if err != nil || ctx.Err() != nil {
		return "", errPelicanProbe
	}
	// Bedrock's SDK opens and closes its own stream in DoResponse. All HTTP
	// adaptors also get a wire limit so a huge response cannot fill the relay's
	// own scanner or JSON buffer before the downstream cap takes effect.
	limited := &io.LimitedReader{N: pelicanWireLimit + 1}
	if resp != nil {
		if resp.StatusCode != http.StatusOK || resp.Body == nil {
			return "", errPelicanProbe
		}
		if resp.ContentLength > pelicanWireLimit {
			return "", pelican.ErrTooLarge
		}
		limited.R = resp.Body
		var reader io.Reader = limited
		mediaType, _, _ := strings.Cut(strings.ToLower(resp.Header.Get("Content-Type")), ";")
		if mediaType == "application/json" || strings.HasSuffix(mediaType, "+json") {
			info.IsStream = false
		} else if info.GetFinalRequestRelayFormat() == types.RelayFormatOpenAI && info.ChannelType != constant.ChannelTypeZhipu {
			reader = &pelicanChatStream{scanner: helper.NewStreamScanner(limited, pelicanWireLimit+1)}
		}
		resp.Body = struct {
			io.Reader
			io.Closer
		}{reader, resp.Body}
	} else if info.ApiType != constant.APITypeAws {
		return "", errPelicanProbe
	}
	_, apiErr := adaptor.DoResponse(c, resp, info)
	if limited.N == 0 || context.Cause(requestCtx) == pelican.ErrTooLarge {
		return "", pelican.ErrTooLarge
	}
	if apiErr != nil {
		switch apiErr.GetErrorCode() {
		case types.ErrorCodeBadResponseBody, types.ErrorCodeReadResponseBodyFailed:
			return "", pelican.ErrIncomplete
		}
		return "", errPelicanProbe
	}
	outcome := info.StreamStatus.OutcomeSnapshot()
	if c.Writer.Status() != http.StatusOK || outcome.Response == relaycommon.ResponseOutcomeFailed {
		return "", errPelicanProbe
	}
	if !info.StreamStatus.IsNormalEnd() || outcome.HasErrors || info.PerformanceBusinessRejection ||
		outcome.Response == relaycommon.ResponseOutcomeIncomplete || outcome.Response == relaycommon.ResponseOutcomeCancelled {
		return "", pelican.ErrIncomplete
	}
	text, err = readPelicanAnswer(capture.body.Bytes(), mode)
	// A converter can synthesize a stop frame on EOF even if the upstream
	// protocol did not reach its own terminal event.
	if err == nil && outcome.ExpectsTerminal && outcome.Response != relaycommon.ResponseOutcomeCompleted {
		return "", pelican.ErrIncomplete
	}
	return text, err
}

// Each representation is cumulative across parts. A Responses stream may send
// the same text as deltas, text.done, output_item.done and response.completed.
type pelicanAnswer struct {
	deltas, parts, items, final strings.Builder
	complete                    bool
}

func readPelicanAnswer(body []byte, mode string) (string, error) {
	var answer pelicanAnswer
	body = bytes.TrimSpace(body)
	if bytes.HasPrefix(body, []byte("{")) {
		if err := answer.consume(body, mode); err != nil {
			return "", err
		}
	} else {
		for line := range bytes.SplitSeq(body, []byte("\n")) {
			data, ok := bytes.CutPrefix(line, []byte("data:"))
			data = bytes.TrimSpace(data)
			if !ok || len(data) == 0 || bytes.Equal(data, []byte("[DONE]")) {
				continue
			}
			if err := answer.consume(data, mode); err != nil {
				return "", err
			}
		}
	}
	for _, text := range []*strings.Builder{&answer.final, &answer.items, &answer.parts, &answer.deltas} {
		if text.Len() > pelicanAnswerLimit {
			return "", pelican.ErrTooLarge
		}
		if answer.complete && strings.TrimSpace(text.String()) != "" {
			return text.String(), nil
		}
	}
	return "", pelican.ErrIncomplete
}

func (a *pelicanAnswer) consume(data []byte, mode string) error {
	if !gjson.ValidBytes(data) {
		return pelican.ErrIncomplete
	}
	event := gjson.ParseBytes(data)
	kind := event.Get("type").String()
	if event.Get("error").Type != gjson.Null || kind == "error" || kind == "response.error" || kind == "response.failed" {
		return errPelicanProbe
	}
	if mode == "chat" {
		choice := event.Get("choices.0")
		if choice.Get("index").Int() != 0 {
			return nil
		}
		if choice.Get("message.refusal").String() != "" || choice.Get("delta.refusal").String() != "" {
			return pelican.ErrIncomplete
		}
		if message := choice.Get("message"); message.Exists() {
			a.final.Reset()
			if err := collectPelicanMessage(&a.final, message); err != nil {
				return err
			}
		}
		a.deltas.WriteString(choice.Get("delta.content").String())
		switch choice.Get("finish_reason").String() {
		case "":
		case constant.FinishReasonStop:
			a.complete = true
		default:
			return pelican.ErrIncomplete
		}
		return nil
	}
	switch kind {
	case "response.incomplete", "response.cancelled", "response.canceled", "response.refusal.delta", "response.refusal.done":
		return pelican.ErrIncomplete
	case "response.content_part.added", "response.content_part.done":
		if event.Get("part.type").String() == "refusal" {
			return pelican.ErrIncomplete
		}
	case "response.output_text.delta":
		a.deltas.WriteString(event.Get("delta").String())
	case "response.output_text.done":
		a.parts.WriteString(event.Get("text").String())
	case "response.output_item.done":
		return collectPelicanMessage(&a.items, event.Get("item"))
	case "response.completed", "response.done", "":
		response := event
		if kind != "" {
			response = event.Get("response")
		}
		status := response.Get("status").String()
		if status == "failed" || response.Get("error").Type != gjson.Null {
			return errPelicanProbe
		}
		if status != "completed" && (status != "" || kind == "") || response.Get("incomplete_details").Type != gjson.Null {
			return pelican.ErrIncomplete
		}
		a.complete = true
		a.final.Reset()
		for _, item := range response.Get("output").Array() {
			if err := collectPelicanMessage(&a.final, item); err != nil {
				return err
			}
		}
	}
	return nil
}

func collectPelicanMessage(text *strings.Builder, item gjson.Result) error {
	if kind := item.Get("type").String(); kind != "" && kind != "message" {
		return nil
	}
	if status := item.Get("status").String(); status != "" && status != "completed" {
		return pelican.ErrIncomplete
	}
	if role := item.Get("role").String(); role != "" && role != "assistant" {
		return nil
	}
	content := item.Get("content")
	if content.Type == gjson.String {
		text.WriteString(content.String())
		return nil
	}
	for _, part := range content.Array() {
		switch part.Get("type").String() {
		case "refusal":
			return pelican.ErrIncomplete
		case "output_text", "text":
			text.WriteString(part.Get("text").String())
		}
	}
	return nil
}
