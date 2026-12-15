package controller

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"golang.org/x/sync/errgroup"
)

// The relay upstream publishes its degradation checks as an anonymous feed and
// allowed this site to republish them. Every browser reads this cached copy, so
// the source sees one round of requests per cache period instead of one per
// visitor.
const (
	pelicanUpstreamName         = "吉吉 API"
	pelicanUpstreamSite         = "https://www.jiji.cc/extension/pelican"
	pelicanUpstreamTimeout      = 10 * time.Second
	pelicanUpstreamResponseSize = 4 << 20
	pelicanUpstreamMaxAge       = 24 * time.Hour
	pelicanUpstreamRecent       = 6
	pelicanUpstreamConcurrency  = 8
)

var (
	pelicanUpstreamBaseURL = "https://www.jiji.cc/extension/api/pelican"
	pelicanUpstreamTTL     = 10 * time.Minute
	// A failed refresh stays unserved for a while, so an unreachable source is
	// not asked again by every visitor.
	pelicanUpstreamRetryDelay = time.Minute
)

type pelicanUpstreamSource struct {
	Name string `json:"name"`
	URL  string `json:"url"`
}

// The source reports a check in two steps: whether the drawing was generated,
// and whether it still equals the checksum recorded for the model and account
// group. The second is only known once the first succeeded.
type pelicanUpstreamCheck struct {
	ID               string `json:"id,omitempty"`
	Model            string `json:"model"`
	ReasoningEffort  string `json:"reasoning_effort"`
	GenerationStatus string `json:"generation_status"`
	ChecksumStatus   string `json:"checksum_status"`
	CompletedAt      int64  `json:"completed_at"`
	DurationMS       int64  `json:"duration_ms"`
	Error            string `json:"error,omitempty"`
}

type pelicanUpstreamMonitor struct {
	ID      int                    `json:"id"`
	Group   string                 `json:"group"`
	Mode    string                 `json:"mode"`
	Enabled bool                   `json:"enabled"`
	Models  []pelicanUpstreamCheck `json:"models"`
	Recent  []pelicanUpstreamCheck `json:"recent"`
}

type pelicanUpstreamSnapshot struct {
	Source    pelicanUpstreamSource `json:"source"`
	FetchedAt int64                 `json:"fetched_at"`
	// Stale marks the last good copy, served while the source cannot be read.
	Stale    bool                     `json:"stale"`
	Monitors []pelicanUpstreamMonitor `json:"monitors"`
}

type pelicanUpstreamFeedCheck struct {
	ID               string  `json:"id"`
	Model            string  `json:"model"`
	ReasoningEffort  string  `json:"reasoningEffort"`
	GenerationStatus string  `json:"generationStatus"`
	ChecksumStatus   string  `json:"checksumStatus"`
	CompletedAt      string  `json:"completedAt"`
	DurationMS       int64   `json:"durationMs"`
	Error            *string `json:"error"`
}

type pelicanUpstreamFeedMonitor struct {
	ID       int    `json:"id"`
	Enabled  bool   `json:"enabled"`
	Visible  bool   `json:"visible"`
	Protocol string `json:"protocol"`
	Group    struct {
		Name string `json:"name"`
	} `json:"group"`
	ModelConfigs []struct {
		Model string `json:"model"`
	} `json:"modelConfigs"`
}

type pelicanUpstreamEnvelope struct {
	Code int `json:"code"`
}

type pelicanUpstreamFeed struct {
	pelicanUpstreamEnvelope
	Data []pelicanUpstreamFeedMonitor `json:"data"`
}

type pelicanUpstreamHistory struct {
	pelicanUpstreamEnvelope
	Data struct {
		Items []pelicanUpstreamFeedCheck `json:"items"`
	} `json:"data"`
}

var pelicanUpstream struct {
	sync.Mutex
	snapshot  pelicanUpstreamSnapshot
	fetchedAt time.Time
	// retryAt is set after a failed refresh, which is not attempted again
	// before it.
	retryAt time.Time
}

func GetPelicanUpstream(c *gin.Context) {
	pelicanUpstream.Lock()
	defer pelicanUpstream.Unlock()
	now := time.Now()
	expired := now.Sub(pelicanUpstream.fetchedAt) >= pelicanUpstreamTTL
	if !expired {
		common.ApiSuccess(c, pelicanUpstream.snapshot)
		return
	}
	// A failed refresh is not repeated before retryAt, so an unreachable source
	// is not asked again by every visitor. A refresh outlives the visitor's
	// request: its result is shared by every later caller, and a canceled
	// browser must not abort it.
	if now.After(pelicanUpstream.retryAt) {
		fetched, err := fetchPelicanUpstream(context.Background())
		if err != nil {
			common.SysError(common.LogText("failed to refresh pelican upstream checks: %v", err))
			pelicanUpstream.retryAt = now.Add(pelicanUpstreamRetryDelay)
		} else {
			pelicanUpstream.snapshot, pelicanUpstream.fetchedAt = fetched, now
			expired = false
		}
	}
	snapshot := pelicanUpstream.snapshot
	if expired {
		// Keep showing the last good copy, marked as such, until it is too old
		// to tell visitors anything about the accounts right now.
		if pelicanUpstream.fetchedAt.Add(pelicanUpstreamMaxAge).Before(now) {
			common.ApiErrorT(c, "Failed to load")
			return
		}
		snapshot.Stale = true
	}
	common.ApiSuccess(c, snapshot)
}

func fetchPelicanUpstream(ctx context.Context) (pelicanUpstreamSnapshot, error) {
	ctx, cancel := context.WithTimeout(ctx, pelicanUpstreamTimeout)
	defer cancel()
	client := service.GetHttpClient()
	var feed pelicanUpstreamFeed
	if err := getPelicanUpstreamJSON(ctx, client, "/monitors", &feed); err != nil {
		return pelicanUpstreamSnapshot{}, err
	}
	if feed.Code != 0 {
		return pelicanUpstreamSnapshot{}, fmt.Errorf("upstream returned code %d", feed.Code)
	}
	monitors := slices.DeleteFunc(feed.Data, func(monitor pelicanUpstreamFeedMonitor) bool { return !monitor.Visible })
	histories := make([]pelicanUpstreamHistory, len(monitors))
	group, groupCtx := errgroup.WithContext(ctx)
	// Do not open one connection to the source per monitor at once.
	group.SetLimit(pelicanUpstreamConcurrency)
	for i, monitor := range monitors {
		group.Go(func() error {
			path := fmt.Sprintf("/monitors/%d/history", monitor.ID)
			return getPelicanUpstreamJSON(groupCtx, client, path, &histories[i])
		})
	}
	if err := group.Wait(); err != nil {
		return pelicanUpstreamSnapshot{}, err
	}
	if slices.ContainsFunc(histories, func(history pelicanUpstreamHistory) bool { return history.Code != 0 }) {
		return pelicanUpstreamSnapshot{}, errors.New("upstream rejected a history request")
	}
	snapshot := pelicanUpstreamSnapshot{
		Source:    pelicanUpstreamSource{Name: pelicanUpstreamName, URL: pelicanUpstreamSite},
		FetchedAt: time.Now().Unix(),
		Monitors:  make([]pelicanUpstreamMonitor, 0, len(monitors)),
	}
	for i, monitor := range monitors {
		// The gallery view of the source only keeps successful drawings. The
		// history lists every check, so the newest record of each model is
		// taken from there and a failed one is shown as failed.
		items := histories[i].Data.Items
		checks := make([]pelicanUpstreamCheck, 0, len(items))
		for _, item := range items {
			check := pelicanUpstreamCheck{
				ID: item.ID, Model: item.Model, ReasoningEffort: item.ReasoningEffort,
				GenerationStatus: item.GenerationStatus, ChecksumStatus: item.ChecksumStatus, DurationMS: item.DurationMS,
			}
			if at, err := time.Parse(time.RFC3339, item.CompletedAt); err == nil {
				check.CompletedAt = at.Unix()
			}
			if item.Error != nil {
				check.Error = *item.Error
			}
			checks = append(checks, check)
		}
		slices.SortStableFunc(checks, func(a, b pelicanUpstreamCheck) int {
			return cmp.Compare(b.CompletedAt, a.CompletedAt)
		})
		newest := make(map[string]int, len(monitor.ModelConfigs))
		for index, check := range checks {
			if _, found := newest[check.Model]; !found {
				newest[check.Model] = index
			}
		}
		models := make([]pelicanUpstreamCheck, 0, len(monitor.ModelConfigs))
		for _, config := range monitor.ModelConfigs {
			index, found := newest[config.Model]
			if !found {
				continue
			}
			// A model listed twice keeps only its first position.
			delete(newest, config.Model)
			models = append(models, checks[index])
		}
		snapshot.Monitors = append(snapshot.Monitors, pelicanUpstreamMonitor{
			ID: monitor.ID, Group: monitor.Group.Name, Mode: monitor.Protocol, Enabled: monitor.Enabled,
			Models: models, Recent: checks[:min(len(checks), pelicanUpstreamRecent)],
		})
	}
	return snapshot, nil
}

func getPelicanUpstreamJSON(ctx context.Context, client *http.Client, path string, value any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, pelicanUpstreamBaseURL+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "new-api")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("upstream returned status %d", resp.StatusCode)
	}
	return common.DecodeJson(io.LimitReader(resp.Body, pelicanUpstreamResponseSize), value)
}
