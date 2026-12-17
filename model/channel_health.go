/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
package model

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"golang.org/x/sync/singleflight"
)

const (
	channelHealthCacheTTL = 30 * time.Second
	modelHealthCacheTTL   = 15 * time.Second
)

type cachedChannelHealth struct {
	expiresAt time.Time
	items     []ChannelHealth
}

type cachedModelHealth struct {
	expiresAt time.Time
	items     []ModelHealth
}

var (
	healthCacheMu        sync.RWMutex
	channelHealthCache   = map[string]cachedChannelHealth{}
	modelHealthCache     = map[int]cachedModelHealth{}
	healthCacheLastSweep time.Time
	channelHealthFlight  singleflight.Group
	modelHealthFlight    singleflight.Group
)

// ResetHealthCaches clears in-memory health aggregation caches (primarily for tests).
func ResetHealthCaches() {
	healthCacheMu.Lock()
	clear(channelHealthCache)
	clear(modelHealthCache)
	healthCacheLastSweep = time.Time{}
	healthCacheMu.Unlock()
}

// sweepHealthCachesLocked drops expired entries so a per-user cache cannot grow
// without bound on a long-running process. Callers must hold the write lock.
func sweepHealthCachesLocked(now time.Time) {
	const maxHealthCacheEntries = 4096
	if now.Sub(healthCacheLastSweep) < time.Minute && len(modelHealthCache) < maxHealthCacheEntries && len(channelHealthCache) < maxHealthCacheEntries {
		return
	}
	healthCacheLastSweep = now
	for key, entry := range channelHealthCache {
		if now.After(entry.expiresAt) {
			delete(channelHealthCache, key)
		}
	}
	for key, entry := range modelHealthCache {
		if now.After(entry.expiresAt) {
			delete(modelHealthCache, key)
		}
	}
	if len(channelHealthCache) > maxHealthCacheEntries {
		clear(channelHealthCache)
	}
	if len(modelHealthCache) > maxHealthCacheEntries {
		clear(modelHealthCache)
	}
}

func cloneChannelHealth(items []ChannelHealth) []ChannelHealth {
	cloned := slices.Clone(items)
	for i := range cloned {
		if cloned[i].SuccessRate != nil {
			rate := *cloned[i].SuccessRate
			cloned[i].SuccessRate = &rate
		}
		if cloned[i].Series != nil {
			cloned[i].Series = slices.Clone(cloned[i].Series)
		}
	}
	return cloned
}

// ChannelHealthBucket captures one non-empty time slice inside a channel's
// rolling health window. Requests and Successes are redacted for non-admins.
type ChannelHealthBucket struct {
	Ts           int64   `json:"ts"`
	SuccessRate  float64 `json:"success_rate"`
	AvgLatencyMs float64 `json:"avg_latency_ms,omitempty"`
	Requests     int64   `json:"requests,omitempty"`
	Successes    int64   `json:"successes,omitempty"`
}

// ChannelHealth is the sanitized, user-facing view of a channel: no key, base
// URL, or upstream provider details leave the server.
type ChannelHealth struct {
	Id           int      `json:"id"`
	Name         string   `json:"name"`
	Status       int      `json:"status"`
	ResponseTime int      `json:"response_time"`
	TestTime     int64    `json:"test_time"`
	AvgLatencyMs float64  `json:"avg_latency_ms,omitempty"`
	ModelCount   int      `json:"model_count,omitempty"`
	SuccessRate  *float64 `json:"success_rate,omitempty"`
	// Requests and Successes cover the health window, not all time.
	// Controllers redact raw volume for non-admin callers.
	Requests  int64                 `json:"requests,omitempty"`
	Successes int64                 `json:"successes,omitempty"`
	Series    []ChannelHealthBucket `json:"series,omitempty"`
}

// GetChannelHealthForGroup returns all channels configured for a group (including
// currently disabled or auto-disabled ones) with a rolling success rate derived
// from consume and error logs.
func GetChannelHealthForGroup(group string, window time.Duration) ([]ChannelHealth, error) {
	if group == "" {
		return nil, errors.New("group is required")
	}

	windowSec := max(int64(0), int64(window/time.Second))
	cacheKey := fmt.Sprintf("%s:%d", group, windowSec)

	now := time.Now()
	healthCacheMu.RLock()
	if entry, ok := channelHealthCache[cacheKey]; ok && now.Before(entry.expiresAt) {
		items := cloneChannelHealth(entry.items)
		healthCacheMu.RUnlock()
		return items, nil
	}
	healthCacheMu.RUnlock()

	raw, err, _ := channelHealthFlight.Do(cacheKey, func() (any, error) {
		now := time.Now()
		healthCacheMu.RLock()
		if entry, ok := channelHealthCache[cacheKey]; ok && now.Before(entry.expiresAt) {
			items := cloneChannelHealth(entry.items)
			healthCacheMu.RUnlock()
			return items, nil
		}
		healthCacheMu.RUnlock()

		type channelAbilitySummary struct {
			ChannelId  int
			ModelCount int
		}
		var abilityRows []channelAbilitySummary
		if err := DB.Model(&Ability{}).
			Select("channel_id, COUNT(DISTINCT model) AS model_count").
			Where(commonGroupCol+" = ?", group).
			Group("channel_id").
			Scan(&abilityRows).Error; err != nil {
			return nil, err
		}
		if len(abilityRows) == 0 {
			healthCacheMu.Lock()
			channelHealthCache[cacheKey] = cachedChannelHealth{
				expiresAt: now.Add(channelHealthCacheTTL),
				items:     []ChannelHealth{},
			}
			sweepHealthCachesLocked(now)
			healthCacheMu.Unlock()
			return []ChannelHealth{}, nil
		}
		channelIds := make([]int, 0, len(abilityRows))
		modelCounts := make(map[int]int, len(abilityRows))
		for _, row := range abilityRows {
			channelIds = append(channelIds, row.ChannelId)
			modelCounts[row.ChannelId] = row.ModelCount
		}

		// Exclude manually disabled (maintenance/decommissioned) channels from
		// user-facing status views so internal channel maintenance is not leaked.
		var channels []Channel
		if err := DB.
			Select("id", "status", "response_time", "test_time").
			Where("id IN ? AND status <> ?", channelIds, common.ChannelStatusManuallyDisabled).
			Order("id asc").
			Find(&channels).Error; err != nil {
			return nil, err
		}
		if len(channels) == 0 {
			healthCacheMu.Lock()
			channelHealthCache[cacheKey] = cachedChannelHealth{
				expiresAt: now.Add(channelHealthCacheTTL),
				items:     []ChannelHealth{},
			}
			sweepHealthCachesLocked(now)
			healthCacheMu.Unlock()
			return []ChannelHealth{}, nil
		}
		visibleIds := make([]int, 0, len(channels))
		for _, ch := range channels {
			visibleIds = append(visibleIds, ch.Id)
		}

		bucketSeconds := int64(3600)
		switch {
		case window > 0 && window <= 6*time.Hour:
			bucketSeconds = 900
		case window <= 24*time.Hour:
			bucketSeconds = 3600
		case window <= 72*time.Hour:
			bucketSeconds = 10800
		default:
			bucketSeconds = 21600
		}

		nowTs := now.Unix()
		since := nowTs
		if windowSec > 0 {
			// Align the oldest edge to a bucket boundary so the earliest cell
			// is never truncated, matching perf_metrics queryWindow semantics.
			slots := max(int64(1), windowSec/bucketSeconds)
			since = max(int64(0), nowTs-nowTs%bucketSeconds-(slots-1)*bucketSeconds)
		}

		bucketExpr := fmt.Sprintf("created_at - (created_at %% %d)", bucketSeconds)
		if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
			bucketExpr = fmt.Sprintf("intDiv(created_at, %d) * %d", bucketSeconds, bucketSeconds)
		}

		type bucketAggregate struct {
			ChannelId    int
			BucketTs     int64
			Requests     int64
			Successes    int64
			LatencySum   int64
			LatencyCount int64
		}
		var aggregates []bucketAggregate
		selectClause := "channel_id, " + bucketExpr + " AS bucket_ts, COUNT(*) AS requests, SUM(CASE WHEN type = ? THEN 1 ELSE 0 END) AS successes, SUM(CASE WHEN type = ? AND use_time > 0 THEN use_time ELSE 0 END) AS latency_sum, SUM(CASE WHEN type = ? AND use_time > 0 THEN 1 ELSE 0 END) AS latency_count"
		if err := LOG_DB.Model(&Log{}).
			Select(selectClause, LogTypeConsume, LogTypeConsume, LogTypeConsume).
			Where("channel_id IN ?", visibleIds).
			Where("created_at >= ?", since).
			Where("type IN ?", []int{LogTypeConsume, LogTypeError}).
			Group("channel_id, " + bucketExpr).
			Order("channel_id asc, " + bucketExpr + " asc").
			Scan(&aggregates).Error; err != nil {
			return nil, err
		}

		type channelTotals struct {
			requests     int64
			successes    int64
			latencySum   int64
			latencyCount int64
			series       []ChannelHealthBucket
		}
		byChannel := make(map[int]*channelTotals, len(channels))
		for _, row := range aggregates {
			if row.Requests <= 0 {
				continue
			}
			totals := byChannel[row.ChannelId]
			if totals == nil {
				totals = &channelTotals{}
				byChannel[row.ChannelId] = totals
			}
			totals.requests += row.Requests
			totals.successes += row.Successes
			totals.latencySum += row.LatencySum
			totals.latencyCount += row.LatencyCount
			bucketRate := math.Round((float64(row.Successes)/float64(row.Requests))*10000) / 100
			var bucketLatencyMs float64
			if row.LatencyCount > 0 {
				bucketLatencyMs = math.Round((float64(row.LatencySum)*1000/float64(row.LatencyCount))*100) / 100
			}
			totals.series = append(totals.series, ChannelHealthBucket{
				Ts:           row.BucketTs,
				SuccessRate:  bucketRate,
				AvgLatencyMs: bucketLatencyMs,
				Requests:     row.Requests,
				Successes:    row.Successes,
			})
		}

		health := make([]ChannelHealth, 0, len(channels))
		for _, channel := range channels {
			item := ChannelHealth{
				Id:           channel.Id,
				Name:         fmt.Sprintf("Channel #%d", channel.Id),
				Status:       channel.Status,
				ResponseTime: channel.ResponseTime,
				TestTime:     channel.TestTime,
				ModelCount:   modelCounts[channel.Id],
			}
			if totals := byChannel[channel.Id]; totals != nil && totals.requests > 0 {
				rate := (float64(totals.successes) / float64(totals.requests)) * 100
				item.SuccessRate = &rate
				item.Requests = totals.requests
				item.Successes = totals.successes
				item.Series = totals.series
				if totals.latencyCount > 0 {
					item.AvgLatencyMs = math.Round((float64(totals.latencySum)*1000/float64(totals.latencyCount))*100) / 100
				}
			}
			health = append(health, item)
		}

		healthCacheMu.Lock()
		channelHealthCache[cacheKey] = cachedChannelHealth{
			expiresAt: now.Add(channelHealthCacheTTL),
			items:     cloneChannelHealth(health),
		}
		sweepHealthCachesLocked(now)
		healthCacheMu.Unlock()
		return health, nil
	})
	if err != nil {
		return nil, err
	}
	return cloneChannelHealth(raw.([]ChannelHealth)), nil
}

// ModelHealth is the per-model health derived from the user's own traffic.
type ModelHealth struct {
	ModelName         string  `json:"model_name"`
	Requests          int64   `json:"requests"`
	Successes         int64   `json:"successes"`
	AvgLatencySeconds float64 `json:"avg_latency_seconds"`
	AvgLatencyMs      float64 `json:"avg_latency_ms"`
}

// GetUserModelHealth aggregates the caller's recent traffic per model.
func GetUserModelHealth(userId int, window time.Duration) ([]ModelHealth, error) {
	now := time.Now()
	healthCacheMu.RLock()
	if entry, ok := modelHealthCache[userId]; ok && now.Before(entry.expiresAt) {
		items := slices.Clone(entry.items)
		healthCacheMu.RUnlock()
		return items, nil
	}
	healthCacheMu.RUnlock()

	raw, err, _ := modelHealthFlight.Do(strconv.Itoa(userId), func() (any, error) {
		now := time.Now()
		healthCacheMu.RLock()
		if entry, ok := modelHealthCache[userId]; ok && now.Before(entry.expiresAt) {
			items := slices.Clone(entry.items)
			healthCacheMu.RUnlock()
			return items, nil
		}
		healthCacheMu.RUnlock()

		since := now.Add(-window).Unix()
		type row struct {
			ModelName         string
			Requests          int64
			Successes         int64
			AvgLatencySeconds float64
		}
		var rows []row
		selectClause := "model_name, COUNT(*) AS requests, SUM(CASE WHEN type = ? THEN 1 ELSE 0 END) AS successes, COALESCE(AVG(CASE WHEN type = ? THEN use_time ELSE NULL END), 0) AS avg_latency_seconds"
		if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
			// ClickHouse AVG over an all-filtered group returns NaN rather than NULL.
			selectClause = "model_name, COUNT(*) AS requests, SUM(CASE WHEN type = ? THEN 1 ELSE 0 END) AS successes, if(isNaN(avgIf(use_time, type = ?)), 0, avgIf(use_time, type = ?)) AS avg_latency_seconds"
		}
		query := LOG_DB.Model(&Log{})
		if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
			query = query.Select(selectClause, LogTypeConsume, LogTypeConsume, LogTypeConsume)
		} else {
			query = query.Select(selectClause, LogTypeConsume, LogTypeConsume)
		}
		err := query.
			Where("user_id = ?", userId).
			Where("model_name != ?", "").
			Where("created_at >= ?", since).
			Where("type IN ?", []int{LogTypeConsume, LogTypeError}).
			Group("model_name").
			Order("requests desc").
			Limit(50).
			Scan(&rows).Error
		if err != nil {
			return nil, err
		}
		out := make([]ModelHealth, 0, len(rows))
		for _, r := range rows {
			avgSec := r.AvgLatencySeconds
			if math.IsNaN(avgSec) || math.IsInf(avgSec, 0) || avgSec < 0 {
				avgSec = 0
			}
			out = append(out, ModelHealth{
				ModelName:         r.ModelName,
				Requests:          r.Requests,
				Successes:         r.Successes,
				AvgLatencySeconds: avgSec,
				AvgLatencyMs:      avgSec * 1000,
			})
		}

		healthCacheMu.Lock()
		modelHealthCache[userId] = cachedModelHealth{
			expiresAt: now.Add(modelHealthCacheTTL),
			items:     slices.Clone(out),
		}
		sweepHealthCachesLocked(now)
		healthCacheMu.Unlock()
		return out, nil
	})
	if err != nil {
		return nil, err
	}
	return slices.Clone(raw.([]ModelHealth)), nil
}
