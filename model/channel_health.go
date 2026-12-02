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
	"time"
)

// ChannelHealth is the sanitized, user-facing view of a channel: no key, base
// URL, or upstream provider details leave the server.
type ChannelHealth struct {
	Id           int    `json:"id"`
	Name         string `json:"name"`
	Status       int    `json:"status"`
	ResponseTime int    `json:"response_time"`
	TestTime     int64  `json:"test_time"`
	// Requests and Successes cover the health window, not all time
	Requests  int64 `json:"requests"`
	Successes int64 `json:"successes"`
}

// GetChannelHealthForGroup returns the enabled channels serving a group with a
// rolling success rate derived from consume and error logs.
func GetChannelHealthForGroup(group string, window time.Duration) ([]ChannelHealth, error) {
	if group == "" {
		return nil, errors.New("group is required")
	}

	var channelIds []int
	if err := DB.Model(&Ability{}).
		Where(commonGroupCol+" = ?", group).
		Where("enabled = ?", true).
		Distinct("channel_id").
		Pluck("channel_id", &channelIds).Error; err != nil {
		return nil, err
	}
	if len(channelIds) == 0 {
		return []ChannelHealth{}, nil
	}

	var channels []Channel
	if err := DB.
		Select("id", "name", "status", "response_time", "test_time").
		Where("id IN ?", channelIds).
		Find(&channels).Error; err != nil {
		return nil, err
	}

	since := time.Now().Add(-window).Unix()
	type aggregate struct {
		ChannelId int
		Requests  int64
		Successes int64
	}
	var aggregates []aggregate
	if err := LOG_DB.Model(&Log{}).
		Select("channel_id, COUNT(*) AS requests, SUM(CASE WHEN type = ? THEN 1 ELSE 0 END) AS successes", LogTypeConsume).
		Where("channel_id IN ?", channelIds).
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
		health = append(health, ChannelHealth{
			Id:           channel.Id,
			Name:         channel.Name,
			Status:       channel.Status,
			ResponseTime: channel.ResponseTime,
			TestTime:     channel.TestTime,
			Requests:     row.Requests,
			Successes:    row.Successes,
		})
	}
	return health, nil
}

// ModelHealth is the per-model health derived from the user's own traffic.
type ModelHealth struct {
	ModelName    string  `json:"model_name"`
	Requests     int64   `json:"requests"`
	Successes    int64   `json:"successes"`
	AvgLatencyMs float64 `json:"avg_latency_ms"`
}

// GetUserModelHealth aggregates the caller's recent traffic per model.
func GetUserModelHealth(userId int, window time.Duration) ([]ModelHealth, error) {
	since := time.Now().Add(-window).Unix()
	type row struct {
		ModelName    string
		Requests     int64
		Successes    int64
		AvgLatencyMs float64
	}
	var rows []row
	err := LOG_DB.Model(&Log{}).
		Select("model_name, COUNT(*) AS requests, SUM(CASE WHEN type = ? THEN 1 ELSE 0 END) AS successes, COALESCE(AVG(CASE WHEN type = ? THEN use_time ELSE NULL END), 0) AS avg_latency_ms", LogTypeConsume, LogTypeConsume).
		Where("user_id = ?", userId).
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
		out = append(out, ModelHealth{
			ModelName:    r.ModelName,
			Requests:     r.Requests,
			Successes:    r.Successes,
			AvgLatencyMs: r.AvgLatencyMs,
		})
	}
	return out, nil
}
