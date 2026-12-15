package controller

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/pelican"
)

const (
	pelicanScanTasks = 500
	pelicanPageSize  = 100
	pelicanRetention = 50
)

// Each task samples one real routing group and one protocol. Resolve dynamic
// groups before selection so runs used for comparison always have the same key.
type pelicanRun struct {
	Group          string   `json:"group"`
	Models         []string `json:"models"`
	Mode           string   `json:"mode"`
	TimeoutSeconds int      `json:"timeout_seconds"`
	Concurrency    int      `json:"concurrency"`
}

func (r pelicanRun) valid() bool {
	return len(r.Models) > 0 && r.validSettings()
}

func (r pelicanRun) validSettings() bool {
	if strings.TrimSpace(r.Group) == "" || len(r.Group) > 64 || r.Group == "auto" || (r.Mode != "chat" && r.Mode != "responses") ||
		r.Concurrency < 1 || r.Concurrency > 8 || r.TimeoutSeconds < 10 || r.TimeoutSeconds > 600 || len(r.Models) > 64 {
		return false
	}
	for i, name := range r.Models {
		if name == "" || strings.TrimSpace(name) != name || len(name) > 255 || slices.Contains(r.Models[:i], name) {
			return false
		}
	}
	return true
}

type pelicanSchedule struct {
	pelicanRun
	IntervalMinutes int   `json:"interval_minutes"`
	Enabled         bool  `json:"enabled"`
	FirstAt         int64 `json:"first_at,omitempty"`
}

func (s pelicanSchedule) validInterval() bool {
	return s.IntervalMinutes >= 60 && s.IntervalMinutes <= 7*24*60
}

func (s pelicanSchedule) ready(now int64) bool {
	return s.Enabled && s.FirstAt > 0 && s.FirstAt <= now && s.validInterval() && s.valid()
}

func currentPelicanSchedule() pelicanSchedule {
	common.OptionMapRWMutex.RLock()
	raw := common.OptionMap[model.PelicanScheduleOption]
	common.OptionMapRWMutex.RUnlock()
	var s pelicanSchedule
	if raw == "" || common.UnmarshalJsonStr(raw, &s) != nil || !s.validInterval() {
		return pelicanSchedule{pelicanRun: pelicanRun{Group: "default", Models: []string{}, Mode: "chat", Concurrency: 3, TimeoutSeconds: 180}, IntervalMinutes: 180}
	}
	return s
}

type pelicanPayload struct {
	pelicanRun
	Scheduled bool `json:"scheduled,omitempty"`
	Stop      bool `json:"stop,omitempty"`
}

// State entries correspond to Models in the immutable run parameters. Keep
// the task row small even on MySQL and never store arbitrary model text.
type pelicanPoint struct {
	Status    string `json:"status"`
	CheckedAt int64  `json:"checked_at"`
	LatencyMS int64  `json:"latency_ms"`
	Score     *int   `json:"score,omitempty"`
}

type pelicanSample struct {
	pelicanPoint
	Checks []string `json:"checks,omitempty"`
	ArtID  string   `json:"art_id,omitempty"`
}

type pelicanTaskHandler struct {
	generate func(context.Context, string, string, string) (string, error)
}

func (pelicanTaskHandler) Type() string { return model.SystemTaskTypePelican }

func (pelicanTaskHandler) Enabled() bool {
	return currentPelicanSchedule().ready(time.Now().Unix())
}

func (pelicanTaskHandler) Interval() time.Duration {
	return time.Duration(currentPelicanSchedule().IntervalMinutes) * time.Minute
}

func (pelicanTaskHandler) NewPayload() any {
	return pelicanPayload{pelicanRun: currentPelicanSchedule().pelicanRun, Scheduled: true}
}

func (h pelicanTaskHandler) check(ctx context.Context, run pelicanRun, name string) (sample pelicanSample, svg string) {
	start := time.Now()
	ctx, cancel := context.WithTimeout(ctx, time.Duration(run.TimeoutSeconds)*time.Second)
	defer cancel()
	defer func() {
		// A broken adaptor must not terminate the task runner or the other checks.
		if recover() != nil {
			sample, svg = pelicanSample{pelicanPoint: pelicanPoint{Status: "failed"}}, ""
			common.SysError(common.LogText("pelican probe failed unexpectedly"))
		}
		sample.CheckedAt = time.Now().Unix()
		sample.LatencyMS = time.Since(start).Milliseconds()
	}()
	text, err := h.generate(ctx, run.Group, name, run.Mode)
	if err == nil && ctx.Err() == nil {
		svg, sample.Checks, err = pelican.Analyze(text)
	}
	switch {
	case ctx.Err() == context.DeadlineExceeded || errors.Is(err, context.DeadlineExceeded):
		sample.Status = "timeout"
	case ctx.Err() != nil || errors.Is(err, context.Canceled):
		sample.Status = "cancelled"
	case errors.Is(err, pelican.ErrIncomplete):
		sample.Status = "incomplete"
	case errors.Is(err, pelican.ErrUnsafe):
		sample.Status = "unsafe"
	case errors.Is(err, pelican.ErrTooLarge):
		sample.Status = "too_large"
	case err != nil:
		sample.Status = "failed"
	default:
		sample.Status = "complete"
		sample.Score = new(len(sample.Checks))
		return sample, svg
	}
	return sample, ""
}

func (h pelicanTaskHandler) Run(ctx context.Context, task *model.SystemTask, runnerID string) {
	// A stop request may arrive while the runner is claiming the row. Read the
	// stored payload before dispatching any model call; the loop checks it again
	// before starting further calls and while calls are in flight.
	if current, err := model.GetSystemTaskByTaskID(task.TaskID); err == nil && current != nil {
		if current.Status != model.SystemTaskStatusRunning || current.LockedBy != runnerID {
			return
		}
		task.Payload, task.CreatedAt = current.Payload, current.CreatedAt
	}
	var payload pelicanPayload
	if err := task.DecodePayload(&payload); err != nil || !payload.valid() {
		finishSystemTaskHandler(ctx, task, runnerID, nil, errors.New("invalid pelican check parameters"))
		return
	}
	if payload.Scheduled {
		raw, err := model.StoredPelicanSchedule()
		var saved pelicanSchedule
		if err != nil || common.UnmarshalJsonStr(raw, &saved) != nil || !saved.ready(time.Now().Unix()) || saved.FirstAt > task.CreatedAt {
			payload.Stop = true
		}
	}
	completed, err := h.runBatch(ctx, task, runnerID, payload)
	finishSystemTaskHandler(ctx, task, runnerID, map[string]int{"total": len(payload.Models), "completed": completed}, err)
	clearPelicanSnapshot()
}

func pelicanTaskActive(task *model.SystemTask, runnerID string) bool {
	current, err := model.GetSystemTaskByTaskID(task.TaskID)
	return err == nil && current != nil && current.Status == model.SystemTaskStatusRunning && current.LockedBy == runnerID && current.Payload == task.Payload
}

// One coordinator publishes progress. Wait for probes to exit before releasing
// the task lease. A successful response received before cancellation is kept.
func (h pelicanTaskHandler) runBatch(parent context.Context, task *model.SystemTask, runnerID string, run pelicanPayload) (int, error) {
	ctx, cancel := context.WithCancel(parent)
	var workers sync.WaitGroup
	defer workers.Wait()
	defer cancel()
	type result struct {
		index  int
		sample pelicanSample
		svg    string
	}
	done := make(chan result, run.Concurrency)
	state := make([]pelicanSample, len(run.Models))
	for i := range state {
		state[i].Status = "queued"
	}
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	if run.Stop {
		cancel()
	}
	completed, next, busy := 0, 0, 0
	store := func(item result) {
		busy--
		if item.sample.Status == "complete" {
			completed++
			var err error
			item.sample.ArtID, err = storePelicanArt(item.svg)
			if err != nil {
				common.SysError(common.LogText("failed to store pelican preview: %v", err))
			}
		}
		state[item.index] = item.sample
	}
	publish := func() error {
		if err := model.UpdateSystemTaskState(task.TaskID, runnerID, state); err != nil {
			return err
		}
		clearPelicanSnapshot()
		return nil
	}
	for {
		if next < len(state) && ctx.Err() == nil && !pelicanTaskActive(task, runnerID) {
			cancel()
		}
		for next < len(state) && busy < run.Concurrency && ctx.Err() == nil {
			i := next
			state[i].Status = "running"
			next++
			busy++
			workers.Go(func() {
				sample, svg := h.check(ctx, run.pelicanRun, run.Models[i])
				done <- result{i, sample, svg}
			})
		}
		if ctx.Err() != nil {
			for i := range state {
				if state[i].Status == "queued" {
					state[i].Status, state[i].CheckedAt = "cancelled", time.Now().Unix()
				}
			}
			for busy > 0 {
				store(<-done)
			}
			if err := publish(); err != nil {
				return completed, err
			}
			return completed, ctx.Err()
		}
		if err := publish(); err != nil {
			return completed, err
		}
		if busy == 0 {
			return completed, nil
		}
		select {
		case <-ctx.Done():
		case <-ticker.C:
			if !pelicanTaskActive(task, runnerID) {
				cancel()
			}
		case item := <-done:
			store(item)
		}
	}
}
