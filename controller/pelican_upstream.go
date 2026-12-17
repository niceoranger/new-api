package controller

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"golang.org/x/sync/errgroup"
	"golang.org/x/sync/singleflight"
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
	pelicanUpstreamConcurrency  = 8
)

// A record's screenshot never changes, so one copy serves every visitor for an
// hour. Only raster formats pass: an SVG would be active content on this origin.
const (
	pelicanUpstreamArtKeep     = 256
	pelicanUpstreamArtSize     = 512 << 10
	pelicanUpstreamArtTTL      = time.Hour
	pelicanUpstreamArtRetryTTL = time.Minute
)

// A page of the record gallery is kept for every visitor. New records only
// appear in front, so pages behind a cursor stop changing and are kept longer.
const (
	pelicanUpstreamRecordsKeep    = 128
	pelicanUpstreamRecordsTTL     = time.Minute
	pelicanUpstreamRecordsDeepTTL = 10 * time.Minute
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
	ID      int    `json:"id"`
	Group   string `json:"group"`
	Mode    string `json:"mode"`
	Enabled bool   `json:"enabled"`
	// Total is the number of records the source keeps for the group.
	Total  int                    `json:"total"`
	Models []pelicanUpstreamCheck `json:"models"`
}

type pelicanUpstreamArt struct {
	contentType string
	data        []byte
	// err is set when the source did not provide the screenshot.
	err       error
	expiresAt time.Time
}

// One page of a group's records, newest first, as the source's gallery lists them.
type pelicanUpstreamRecords struct {
	Items   []pelicanUpstreamCheck `json:"items"`
	HasMore bool                   `json:"has_more"`
	// NextAt and NextID ask for the records older than the ones in this page.
	NextAt    string `json:"next_at,omitempty"`
	NextID    string `json:"next_id,omitempty"`
	expiresAt time.Time
}

var (
	pelicanUpstreamArtTypes = []string{"image/webp", "image/png", "image/jpeg", "image/gif", "image/avif"}
	// Only record ids in the source's own format are ever sent back to it.
	pelicanUpstreamArtID = regexp.MustCompile(`^pc_[A-Za-z0-9]{8,64}$`)
	pelicanUpstreamArts  = struct {
		sync.Mutex
		flight singleflight.Group
		items  map[string]pelicanUpstreamArt
		// published remembers when each record was last seen in the feed or in
		// the gallery. Only screenshots of these records can be asked for, so
		// the endpoint cannot be used to pull arbitrary screenshots through
		// this site.
		published map[string]time.Time
	}{items: map[string]pelicanUpstreamArt{}, published: map[string]time.Time{}}
	// Gallery pages, keyed by group, model filter and cursor.
	pelicanUpstreamRecordPages = struct {
		sync.Mutex
		flight singleflight.Group
		pages  map[string]pelicanUpstreamRecords
	}{pages: map[string]pelicanUpstreamRecords{}}
)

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
	CreatedAt        string  `json:"createdAt"`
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
		Total int                        `json:"total"`
	} `json:"data"`
}

type pelicanUpstreamGallery struct {
	pelicanUpstreamEnvelope
	Data struct {
		Items   []pelicanUpstreamFeedCheck `json:"items"`
		HasMore bool                       `json:"hasMore"`
	} `json:"data"`
}

var pelicanUpstream struct {
	sync.Mutex
	flight    singleflight.Group
	snapshot  pelicanUpstreamSnapshot
	fetchedAt time.Time
	// retryAt is set after a failed refresh, which is not attempted again
	// before it.
	retryAt time.Time
}

func pelicanUpstreamConfig() (enabled bool, name, site, baseURL string) {
	if strings.EqualFold(strings.TrimSpace(os.Getenv("PELICAN_UPSTREAM_ENABLED")), "false") {
		return false, "", "", ""
	}
	name = common.GetEnvOrDefaultString("PELICAN_UPSTREAM_NAME", pelicanUpstreamName)
	site = common.GetEnvOrDefaultString("PELICAN_UPSTREAM_SITE", pelicanUpstreamSite)
	baseURL = strings.TrimRight(common.GetEnvOrDefaultString("PELICAN_UPSTREAM_BASE_URL", pelicanUpstreamBaseURL), "/")
	return baseURL != "", name, site, baseURL
}

func GetPelicanUpstream(c *gin.Context) {
	enabled, _, _, _ := pelicanUpstreamConfig()
	if !enabled {
		common.ApiErrorStatus(c, http.StatusNotFound, common.NewMessage("No data available"))
		return
	}
	now := time.Now()
	pelicanUpstream.Lock()
	expired := now.Sub(pelicanUpstream.fetchedAt) >= pelicanUpstreamTTL
	shouldRefresh := expired && now.After(pelicanUpstream.retryAt)
	snapshot := pelicanUpstream.snapshot
	fetchedAt := pelicanUpstream.fetchedAt
	pelicanUpstream.Unlock()

	if !expired {
		common.ApiSuccess(c, snapshot)
		return
	}
	// A failed refresh is not repeated before retryAt, and singleflight runs the
	// upstream HTTP fetch outside the mutex so concurrent gallery requests and
	// visitors do not stall on a slow upstream.
	if shouldRefresh {
		_, _, _ = pelicanUpstream.flight.Do("snapshot", func() (any, error) {
			checkNow := time.Now()
			pelicanUpstream.Lock()
			stillDue := checkNow.Sub(pelicanUpstream.fetchedAt) >= pelicanUpstreamTTL && checkNow.After(pelicanUpstream.retryAt)
			pelicanUpstream.Unlock()
			if !stillDue {
				return nil, nil
			}
			fetched, err := fetchPelicanUpstream(context.Background())
			pelicanUpstream.Lock()
			defer pelicanUpstream.Unlock()
			doneNow := time.Now()
			if err != nil {
				common.SysError(common.LogText("failed to refresh pelican upstream checks: %v", err))
				pelicanUpstream.retryAt = doneNow.Add(pelicanUpstreamRetryDelay)
				return nil, err
			}
			pelicanUpstream.snapshot, pelicanUpstream.fetchedAt = fetched, doneNow
			return nil, nil
		})
		pelicanUpstream.Lock()
		now = time.Now()
		snapshot = pelicanUpstream.snapshot
		refreshed := pelicanUpstream.fetchedAt.After(fetchedAt)
		fetchedAt = pelicanUpstream.fetchedAt
		expired = !refreshed && now.Sub(fetchedAt) >= pelicanUpstreamTTL
		pelicanUpstream.Unlock()
	}
	if expired {
		// Keep showing the last good copy, marked as such, until it is too old
		// to tell visitors anything about the accounts right now.
		if fetchedAt.Add(pelicanUpstreamMaxAge).Before(now) {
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
	_, sourceName, sourceSite, _ := pelicanUpstreamConfig()
	snapshot := pelicanUpstreamSnapshot{
		Source:    pelicanUpstreamSource{Name: sourceName, URL: sourceSite},
		FetchedAt: time.Now().Unix(),
		Monitors:  make([]pelicanUpstreamMonitor, 0, len(monitors)),
	}
	published := make([]string, 0)
	for i, monitor := range monitors {
		// Every check of the source is listed in its history, so the newest record
		// of each model is taken from there and a failed one is shown as failed.
		items := histories[i].Data.Items
		checks := make([]pelicanUpstreamCheck, 0, len(items))
		for _, item := range items {
			if pelicanUpstreamArtID.MatchString(item.ID) {
				published = append(published, item.ID)
			}
			checks = append(checks, newPelicanUpstreamCheck(item))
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
			Total: histories[i].Data.Total, Models: models,
		})
	}
	publishPelicanUpstreamArts(published)
	return snapshot, nil
}

func newPelicanUpstreamCheck(item pelicanUpstreamFeedCheck) pelicanUpstreamCheck {
	check := pelicanUpstreamCheck{
		ID: item.ID, Model: item.Model, ReasoningEffort: item.ReasoningEffort,
		GenerationStatus: item.GenerationStatus, ChecksumStatus: item.ChecksumStatus, DurationMS: item.DurationMS,
	}
	// A time the source cannot express is left empty, not turned into a date.
	if at, err := time.Parse(time.RFC3339, item.CompletedAt); err == nil {
		check.CompletedAt = at.Unix()
	}
	if item.Error != nil {
		check.Error = *item.Error
	}
	return check
}

// Remember which records the source published, so only their screenshots can
// be asked for, and forget them once their copies expire.
func publishPelicanUpstreamArts(ids []string) {
	pelicanUpstreamArts.Lock()
	now := time.Now()
	for key, seen := range pelicanUpstreamArts.published {
		if now.Sub(seen) > pelicanUpstreamArtTTL {
			delete(pelicanUpstreamArts.published, key)
		}
	}
	for _, id := range ids {
		pelicanUpstreamArts.published[id] = now
	}
	pelicanUpstreamArts.Unlock()
}

func GetPelicanUpstreamRecords(c *gin.Context) {
	if enabled, _, _, _ := pelicanUpstreamConfig(); !enabled {
		common.ApiErrorStatus(c, http.StatusNotFound, common.NewMessage("No data available"))
		return
	}
	var request struct {
		Monitor  int    `form:"monitor"`
		Model    string `form:"model"`
		BeforeAt string `form:"before_at"`
		BeforeID string `form:"before_id"`
	}
	if c.ShouldBindQuery(&request) != nil {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid parameters"))
		return
	}
	pelicanUpstream.Lock()
	// Only a group the feed lists is read, and only filtered by one of its models.
	known := slices.ContainsFunc(pelicanUpstream.snapshot.Monitors, func(monitor pelicanUpstreamMonitor) bool {
		return monitor.ID == request.Monitor && (request.Model == "" ||
			slices.ContainsFunc(monitor.Models, func(check pelicanUpstreamCheck) bool { return check.Model == request.Model }))
	})
	// A source that just failed the feed is not asked for gallery pages at once.
	failing := time.Now().Before(pelicanUpstream.retryAt)
	pelicanUpstream.Unlock()
	if !known {
		common.ApiErrorStatus(c, http.StatusNotFound, common.NewMessage("No data available"))
		return
	}
	// A cursor is the creation time and id of the last record of the previous page.
	_, cursorErr := time.Parse(time.RFC3339, request.BeforeAt)
	if (request.BeforeAt == "") != (request.BeforeID == "") ||
		(request.BeforeAt != "" && (cursorErr != nil || !pelicanUpstreamArtID.MatchString(request.BeforeID))) {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid parameters"))
		return
	}
	// A source that just failed the feed is not asked for gallery pages at once.
	if failing {
		common.ApiErrorT(c, "Failed to load")
		return
	}
	records, err := loadPelicanUpstreamRecords(request.Monitor, request.Model, request.BeforeAt, request.BeforeID)
	if err != nil {
		common.SysError(common.LogText("failed to load pelican upstream records: %v", err))
		common.ApiErrorT(c, "Failed to load")
		return
	}
	common.ApiSuccess(c, records)
}

// Concurrent callers for one page share a single request to the source.
func loadPelicanUpstreamRecords(monitor int, model, beforeAt, beforeID string) (pelicanUpstreamRecords, error) {
	key := fmt.Sprintf("%d|%s|%s|%s", monitor, model, beforeAt, beforeID)
	pelicanUpstreamRecordPages.Lock()
	records, cached := pelicanUpstreamRecordPages.pages[key]
	pelicanUpstreamRecordPages.Unlock()
	if !cached || time.Now().After(records.expiresAt) {
		raw, err, _ := pelicanUpstreamRecordPages.flight.Do(key, func() (any, error) {
			pelicanUpstreamRecordPages.Lock()
			records, cached := pelicanUpstreamRecordPages.pages[key]
			pelicanUpstreamRecordPages.Unlock()
			if cached && time.Now().Before(records.expiresAt) {
				return records, nil
			}
			records, err := fetchPelicanUpstreamRecords(monitor, model, beforeAt, beforeID)
			if err != nil {
				return records, err
			}
			records.expiresAt = time.Now().Add(pelicanUpstreamRecordsTTL)
			if beforeAt != "" {
				records.expiresAt = time.Now().Add(pelicanUpstreamRecordsDeepTTL)
			}
			pelicanUpstreamRecordPages.Lock()
			if len(pelicanUpstreamRecordPages.pages) >= pelicanUpstreamRecordsKeep {
				for page, item := range pelicanUpstreamRecordPages.pages {
					if time.Now().After(item.expiresAt) {
						delete(pelicanUpstreamRecordPages.pages, page)
					}
				}
				if len(pelicanUpstreamRecordPages.pages) >= pelicanUpstreamRecordsKeep {
					clear(pelicanUpstreamRecordPages.pages)
				}
			}
			pelicanUpstreamRecordPages.pages[key] = records
			pelicanUpstreamRecordPages.Unlock()
			return records, nil
		})
		if err != nil {
			return pelicanUpstreamRecords{}, err
		}
		records = raw.(pelicanUpstreamRecords)
	}
	return records, nil
}

func fetchPelicanUpstreamRecords(monitor int, model, beforeAt, beforeID string) (pelicanUpstreamRecords, error) {
	ctx, cancel := context.WithTimeout(context.Background(), pelicanUpstreamTimeout)
	defer cancel()
	query := url.Values{}
	if model != "" {
		query.Set("model", model)
	}
	if beforeAt != "" {
		query.Set("before.createdAt", beforeAt)
		query.Set("before.id", beforeID)
	}
	var gallery pelicanUpstreamGallery
	path := fmt.Sprintf("/monitors/%d/gallery-records?%s", monitor, query.Encode())
	if err := getPelicanUpstreamJSON(ctx, service.GetHttpClient(), path, &gallery); err != nil {
		return pelicanUpstreamRecords{}, err
	}
	if gallery.Code != 0 {
		return pelicanUpstreamRecords{}, fmt.Errorf("upstream returned code %d", gallery.Code)
	}
	records := pelicanUpstreamRecords{Items: make([]pelicanUpstreamCheck, 0, len(gallery.Data.Items))}
	ids := make([]string, 0, len(gallery.Data.Items))
	for _, item := range gallery.Data.Items {
		if pelicanUpstreamArtID.MatchString(item.ID) {
			ids = append(ids, item.ID)
		}
		records.Items = append(records.Items, newPelicanUpstreamCheck(item))
	}
	// The source pages by when its last record was created, not finished. A
	// cursor this endpoint would refuse is not offered, so the visitor is never
	// sent on to a page that cannot be read.
	if gallery.Data.HasMore && len(gallery.Data.Items) > 0 {
		last := gallery.Data.Items[len(gallery.Data.Items)-1]
		if _, err := time.Parse(time.RFC3339, last.CreatedAt); err == nil && pelicanUpstreamArtID.MatchString(last.ID) {
			records.NextAt, records.NextID, records.HasMore = last.CreatedAt, last.ID, true
		}
	}
	publishPelicanUpstreamArts(ids)
	return records, nil
}

func GetPelicanUpstreamArt(c *gin.Context) {
	if enabled, _, _, _ := pelicanUpstreamConfig(); !enabled {
		common.ApiErrorStatus(c, http.StatusNotFound, common.NewMessage("No data available"))
		return
	}
	id := c.Param("id")
	pelicanUpstreamArts.Lock()
	seen, published := pelicanUpstreamArts.published[id]
	pelicanUpstreamArts.Unlock()
	// A record the source has not published lately is not fetched at all.
	if !pelicanUpstreamArtID.MatchString(id) || !published || time.Since(seen) > pelicanUpstreamArtTTL {
		common.ApiErrorStatus(c, http.StatusNotFound, common.NewMessage("No data available"))
		return
	}
	art, err := loadPelicanUpstreamArt(id, c.Query("animated") == "1")
	if err != nil {
		common.ApiErrorStatus(c, http.StatusBadGateway, common.NewMessage("Failed to load image"))
		return
	}
	c.Header("Cache-Control", "private, max-age=3600")
	c.Data(http.StatusOK, art.contentType, art.data)
}

// Each screenshot variant uses its upstream URL suffix as the key for both
// in-flight requests and cached results, including failures.
func loadPelicanUpstreamArt(id string, animated bool) (pelicanUpstreamArt, error) {
	key := url.PathEscape(id)
	if animated {
		key += "?animated=1"
	}
	pelicanUpstreamArts.Lock()
	art, cached := pelicanUpstreamArts.items[key]
	pelicanUpstreamArts.Unlock()
	if !cached || time.Now().After(art.expiresAt) {
		raw, _, _ := pelicanUpstreamArts.flight.Do(key, func() (any, error) {
			pelicanUpstreamArts.Lock()
			art, cached := pelicanUpstreamArts.items[key]
			pelicanUpstreamArts.Unlock()
			if cached && time.Now().Before(art.expiresAt) {
				return art, nil
			}
			return fetchPelicanUpstreamArt(key), nil
		})
		art = raw.(pelicanUpstreamArt)
	}
	return art, art.err
}

func fetchPelicanUpstreamArt(key string) pelicanUpstreamArt {
	ctx, cancel := context.WithTimeout(context.Background(), pelicanUpstreamTimeout)
	defer cancel()
	resp, err := getPelicanUpstream(ctx, service.GetHttpClient(), "/screenshots/"+key, "image/webp,image/*;q=0.8")
	art := pelicanUpstreamArt{expiresAt: time.Now().Add(pelicanUpstreamArtTTL)}
	if err == nil {
		defer resp.Body.Close()
		servedType := strings.TrimSpace(strings.ToLower(resp.Header.Get("Content-Type")))
		mediaType, _, _ := strings.Cut(servedType, ";")
		switch {
		case resp.StatusCode != http.StatusOK:
			err = fmt.Errorf("upstream returned status %d", resp.StatusCode)
		case !slices.Contains(pelicanUpstreamArtTypes, mediaType):
			err = fmt.Errorf("upstream returned content type %q", servedType)
		default:
			art.data, err = io.ReadAll(io.LimitReader(resp.Body, pelicanUpstreamArtSize+1))
			if err == nil && len(art.data) > pelicanUpstreamArtSize {
				err = errors.New("screenshot is too large")
			}
			art.contentType = mediaType
		}
	}
	if err != nil {
		// Logged here, where it happens once, and not by every visitor who is
		// then told about it. A missing screenshot is not asked for again at once.
		common.SysError(common.LogText("failed to load pelican upstream screenshot %s: %v", key, err))
		art.err, art.data, art.contentType, art.expiresAt = err, nil, "", time.Now().Add(pelicanUpstreamArtRetryTTL)
	}
	pelicanUpstreamArts.Lock()
	// At the limit the copy closest to expiring makes room. A failure expires
	// within a minute, so the drawings on the first page are the last to go.
	for len(pelicanUpstreamArts.items) >= pelicanUpstreamArtKeep {
		oldest, oldestAt := "", time.Time{}
		for cachedKey, item := range pelicanUpstreamArts.items {
			if oldest == "" || item.expiresAt.Before(oldestAt) {
				oldest, oldestAt = cachedKey, item.expiresAt
			}
		}
		delete(pelicanUpstreamArts.items, oldest)
	}
	pelicanUpstreamArts.items[key] = art
	pelicanUpstreamArts.Unlock()
	return art
}

func getPelicanUpstreamJSON(ctx context.Context, client *http.Client, path string, value any) error {
	resp, err := getPelicanUpstream(ctx, client, path, "application/json")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("upstream returned status %d", resp.StatusCode)
	}
	return common.DecodeJson(io.LimitReader(resp.Body, pelicanUpstreamResponseSize), value)
}

func getPelicanUpstream(ctx context.Context, client *http.Client, path, accept string) (*http.Response, error) {
	_, _, _, baseURL := pelicanUpstreamConfig()
	if baseURL == "" {
		return nil, errors.New("pelican upstream is disabled")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+path, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", accept)
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; ModelMonitor/1.0)")
	noRedirects := *client
	noRedirects.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return noRedirects.Do(req)
}
