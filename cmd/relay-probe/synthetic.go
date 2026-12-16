package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"log"
	"mime"
	"net"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/common"
)

type syntheticServer struct {
	cfg      probeConfig
	key      string
	keyHash  [sha256.Size]byte
	server   *http.Server
	listener net.Listener
	URL      string
	received atomic.Int64
	active   atomic.Int64
	logs     *logScrubber
}

func startSyntheticServer(cfg probeConfig, key string, logs *logScrubber) (*syntheticServer, error) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, errors.New("synthetic upstream listen failed")
	}
	tcp, ok := ln.Addr().(*net.TCPAddr)
	if !ok || !tcp.IP.IsLoopback() {
		_ = ln.Close()
		return nil, errors.New("synthetic upstream is not loopback")
	}
	s := &syntheticServer{
		cfg:      cfg,
		key:      key,
		keyHash:  sha256.Sum256([]byte(key)),
		listener: ln,
		URL:      "http://" + ln.Addr().String(),
		logs:     logs,
	}
	s.server = &http.Server{
		Handler:           http.HandlerFunc(s.handle),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		IdleTimeout:       15 * time.Second,
		MaxHeaderBytes:    8 << 10,
		ErrorLog:          log.New(logs, "", 0),
	}
	go func() {
		_ = s.server.Serve(ln)
	}()
	return s, nil
}

func (s *syntheticServer) Close(ctx context.Context) error {
	if s == nil || s.server == nil {
		return nil
	}
	err := s.server.Shutdown(ctx)
	if err != nil {
		_ = s.server.Close()
	}
	return err
}

func (s *syntheticServer) Requests() int64 {
	if s == nil {
		return 0
	}
	return s.received.Load()
}

func (s *syntheticServer) ActiveCount() int64 {
	if s == nil {
		return 0
	}
	return s.active.Load()
}

func (s *syntheticServer) WaitIdle(ctx context.Context) bool {
	for {
		if s == nil || s.ActiveCount() == 0 {
			return true
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(5 * time.Millisecond):
		}
	}
}

func (s *syntheticServer) handle(w http.ResponseWriter, r *http.Request) {
	s.received.Add(1)
	s.active.Add(1)
	defer s.active.Add(-1)

	if r.Method != http.MethodPost || r.URL.Path != probePath || r.URL.RawQuery != "" ||
		r.Host != s.listener.Addr().String() {
		http.Error(w, "synthetic route required", http.StatusForbidden)
		return
	}
	if len(r.Header.Values("Authorization")) != 1 || !credentialMatches(r.Header.Get("Authorization"), s.keyHash) {
		http.Error(w, "invalid synthetic upstream credential", http.StatusUnauthorized)
		return
	}
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || !strings.EqualFold(mediaType, "application/json") {
		http.Error(w, "synthetic JSON required", http.StatusUnsupportedMediaType)
		return
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, probeBodyMax+1))
	_ = r.Body.Close()
	if err != nil || len(raw) > probeBodyMax {
		http.Error(w, "synthetic body limit", http.StatusBadRequest)
		return
	}
	maxTokens, ok := validateProbeBody(raw, s.cfg.maxTokens)
	if !ok {
		http.Error(w, "synthetic request contract mismatch", http.StatusBadRequest)
		return
	}
	s.stream(w, r, maxTokens)
}

func (s *syntheticServer) stream(w http.ResponseWriter, r *http.Request, maxTokens int) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unavailable", http.StatusInternalServerError)
		return
	}
	schedule := makeSyntheticSchedule(s.cfg.duration, s.cfg.slotInterval, maxTokens)
	frames, err := newSyntheticFrames(schedule.contentSlots)
	if err != nil {
		http.Error(w, "synthetic frame error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	// Avoid a fixed server WriteTimeout so long streams are allowed while a
	// stalled write cannot pin the handler forever.
	writeFrame := func(frame []byte) bool {
		_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(20 * time.Second))
		if _, err := w.Write(frame); err != nil {
			return false
		}
		flusher.Flush()
		return true
	}
	w.WriteHeader(http.StatusOK)
	for slot := 0; slot < schedule.slots; slot++ {
		if slot > 0 {
			wait := time.Until(schedule.start.Add(time.Duration(slot) * schedule.interval))
			if wait > 0 {
				timer := time.NewTimer(wait)
				select {
				case <-r.Context().Done():
					timer.Stop()
					return
				case <-timer.C:
				}
			}
		}
		if r.Context().Err() != nil {
			return
		}
		if slot < len(frames.contents) {
			if !writeFrame(frames.contents[slot]) {
				return
			}
		}
		// The relay's OpenAI stream handler forwards one data frame behind.
		// An explicit empty delta after every content frame flushes the
		// preceding text immediately while adding no output tokens.
		if !writeFrame(frames.empty) {
			return
		}
	}
	if !writeFrame(frames.final) {
		return
	}
	_, _ = w.Write([]byte("data: [DONE]\n\n"))
	flusher.Flush()
}

type streamSchedule struct {
	slots        int
	contentSlots int
	interval     time.Duration
	start        time.Time
}

// syntheticSchedule holds at most 61 slots. For a positive duration it spans
// that duration with a data frame at each slot (default every 30 seconds).
// Duration 0 is the immediate benchmark path.
func makeSyntheticSchedule(duration, beat time.Duration, maxTokens int) streamSchedule {
	if maxTokens < 1 {
		maxTokens = 1
	}
	if duration <= 0 {
		slots := min(maxTokens, 12)
		return streamSchedule{slots: slots, contentSlots: slots, start: time.Now()}
	}
	if beat <= 0 {
		beat = 30 * time.Second
	}
	if beat > duration {
		beat = duration
	}
	slots := int(duration/beat) + 1
	if slots > 61 {
		slots = 61
	}
	if slots < 2 {
		slots = 2
	}
	// Spread any remainder so the last slot lands at the requested duration.
	interval := duration / time.Duration(slots-1)
	contentSlots := min(maxTokens, slots)
	return streamSchedule{slots: slots, contentSlots: contentSlots, interval: interval, start: time.Now()}
}

type syntheticFrames struct {
	contents [][]byte
	empty    []byte
	final    []byte
}

type syntheticDelta struct {
	Content string `json:"content,omitempty"`
}

type syntheticChoice struct {
	Index        int            `json:"index"`
	Delta        syntheticDelta `json:"delta"`
	FinishReason *string        `json:"finish_reason,omitempty"`
}

type syntheticChunk struct {
	ID      string            `json:"id"`
	Object  string            `json:"object"`
	Created int64             `json:"created"`
	Model   string            `json:"model"`
	Choices []syntheticChoice `json:"choices"`
}

func marshalSyntheticChunk(content string, finish *string) ([]byte, error) {
	chunk := syntheticChunk{
		ID:      "chatcmpl-relay-probe-synthetic",
		Object:  "chat.completion.chunk",
		Created: 0,
		Model:   probeModel,
		Choices: []syntheticChoice{{
			Index:        0,
			Delta:        syntheticDelta{Content: content},
			FinishReason: finish,
		}},
	}
	encoded, err := common.Marshal(chunk)
	if err != nil {
		return nil, err
	}
	return append(append([]byte("data: "), encoded...), '\n', '\n'), nil
}

func newSyntheticFrames(contentSlots int) (syntheticFrames, error) {
	empty, err := marshalSyntheticChunk("", nil)
	if err != nil {
		return syntheticFrames{}, err
	}
	stop := "stop"
	final, err := marshalSyntheticChunk("", &stop)
	if err != nil {
		return syntheticFrames{}, err
	}
	content, err := marshalSyntheticChunk("a", nil)
	if err != nil {
		return syntheticFrames{}, err
	}
	frames := syntheticFrames{contents: make([][]byte, contentSlots), empty: empty, final: final}
	for i := range contentSlots {
		frames.contents[i] = content
	}
	return frames, nil
}
