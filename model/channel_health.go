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
	const maxModelHealthCacheEntries = 4096
	if now.Sub(healthCacheLastSweep) < time.Minute && len(modelHealthCache) < maxModelHealthCacheEntries {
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
	if len(modelHealthCache) > maxModelHealthCacheEntries {
		clear(modelHealthCache)
	}
}

// ChannelHealth is the sanitized, user-facing view of a channel: no key, base
// URL, or upstream provider details leave the server.
type ChannelHealth struct {
	Id           int      `json:"id"`
	Name         string   `json:"name"`
	Status       int      `json:"status"`
	ResponseTime int      `json:"response_time"`
	TestTime     int64    `json:"test_time"`
	SuccessRate  *float64 `json:"success_rate,omitempty"`
	// Requests and Successes cover the health window, not all time.
	// Controllers redact raw volume for non-admin callers.
	Requests  int64 `json:"requests,omitempty"`
	Successes int64 `json:"successes,omitempty"`
}

// GetChannelHealthForGroup returns all channels configured for a group (including
// currently disabled or auto-disabled ones) with a rolling success rate derived
// from consume and error logs.
func GetChannelHealthForGroup(group string, window time.Duration) ([]ChannelHealth, error) {
	if group == "" {
		return nil, errors.New("group is required")
	}

	now := time.Now()
	healthCacheMu.RLock()
	if entry, ok := channelHealthCache[group]; ok && now.Before(entry.expiresAt) {
		items := slices.Clone(entry.items)
		healthCacheMu.RUnlock()
		return items, nil
	}
	healthCacheMu.RUnlock()

	raw, err, _ := channelHealthFlight.Do(group, func() (any, error) {
		now := time.Now()
		healthCacheMu.RLock()
		if entry, ok := channelHealthCache[group]; ok && now.Before(entry.expiresAt) {
			items := slices.Clone(entry.items)
			healthCacheMu.RUnlock()
			return items, nil
		}
		healthCacheMu.RUnlock()

		var channelIds []int
		if err := DB.Model(&Ability{}).
			Where(commonGroupCol+" = ?", group).
			Distinct("channel_id").
			Pluck("channel_id", &channelIds).Error; err != nil {
			return nil, err
		}
		if len(channelIds) == 0 {
			healthCacheMu.Lock()
			channelHealthCache[group] = cachedChannelHealth{
				expiresAt: now.Add(channelHealthCacheTTL),
				items:     []ChannelHealth{},
			}
			sweepHealthCachesLocked(now)
			healthCacheMu.Unlock()
			return []ChannelHealth{}, nil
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
			channelHealthCache[group] = cachedChannelHealth{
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

		since := now.Add(-window).Unix()
		type aggregate struct {
			ChannelId int
			Requests  int64
			Successes int64
		}
		var aggregates []aggregate
		if err := LOG_DB.Model(&Log{}).
			Select("channel_id, COUNT(*) AS requests, SUM(CASE WHEN type = ? THEN 1 ELSE 0 END) AS successes", LogTypeConsume).
			Where("channel_id IN ?", visibleIds).
			Where("created_at >= ?", since).
			Where("type IN ?", []int{LogTypeConsume, LogTypeError}).
			Group("channel_id").
			Scan(&aggregates).Error; err != nil {
			return nil, err
		}

		byChannel := make(map[int]aggregate, len(aggregates))
		for _, row := range aggregates {
			byChannel[row.ChannelId] = row
		}

		health := make([]ChannelHealth, 0, len(channels))
		for _, channel := range channels {
			row := byChannel[channel.Id]
			var successRate *float64
			if row.Requests > 0 {
				rate := (float64(row.Successes) / float64(row.Requests)) * 100
				successRate = &rate
			}
			health = append(health, ChannelHealth{
				Id:           channel.Id,
				Name:         fmt.Sprintf("Channel #%d", channel.Id),
				Status:       channel.Status,
				ResponseTime: channel.ResponseTime,
				TestTime:     channel.TestTime,
				SuccessRate:  successRate,
				Requests:     row.Requests,
				Successes:    row.Successes,
			})
		}

		healthCacheMu.Lock()
		channelHealthCache[group] = cachedChannelHealth{
			expiresAt: now.Add(channelHealthCacheTTL),
			items:     slices.Clone(health),
		}
		sweepHealthCachesLocked(now)
		healthCacheMu.Unlock()
		return health, nil
	})
	if err != nil {
		return nil, err
	}
	return slices.Clone(raw.([]ChannelHealth)), nil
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
