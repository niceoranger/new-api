package model

import (
	"context"

	"github.com/QuantumNous/new-api/common"
)

// InputTokens, OutputTokens and CacheTokens are disjoint. The two raw cache
// counters are also available because upstream read/write prefixes can overlap.
type ModelUsageSummary struct {
	Count            int64    `json:"count"`
	InputTokens      int64    `json:"input_tokens"`
	OutputTokens     int64    `json:"output_tokens"`
	CacheTokens      int64    `json:"cache_tokens"`
	CacheReadTokens  int64    `json:"cache_read_tokens"`
	CacheWriteTokens int64    `json:"cache_write_tokens"`
	Quota            int64    `json:"quota"`
	StandardQuota    *int64   `json:"standard_quota"`
	AverageUseTime   *float64 `json:"average_use_time"`
}

// Keep the projection inside the log database: a period can contain millions
// of rows, and the rest of the log metadata is not needed by the dashboard.
func modelUsageLogFields() string {
	switch common.LogDatabaseType() {
	case common.DatabaseTypeClickHouse:
		return `JSONExtractString(other, 'usage_semantic') AS semantic,
			JSONExtractInt(other, 'cache_tokens') AS read_count,
			JSONExtractInt(other, 'cache_write_tokens') AS write_count,
			JSONExtract(other, 'standard_quota', 'Nullable(Int64)') AS standard`
	case common.DatabaseTypePostgreSQL:
		return `NULLIF(other, '')::json ->> 'usage_semantic' AS semantic,
			COALESCE((NULLIF(other, '')::json ->> 'cache_tokens')::bigint, 0) AS read_count,
			COALESCE((NULLIF(other, '')::json ->> 'cache_write_tokens')::bigint, 0) AS write_count,
			(NULLIF(other, '')::json ->> 'standard_quota')::bigint AS standard`
	case common.DatabaseTypeMySQL:
		return `JSON_UNQUOTE(JSON_EXTRACT(NULLIF(other, ''), '$.usage_semantic')) AS semantic,
			COALESCE(CAST(JSON_EXTRACT(NULLIF(other, ''), '$.cache_tokens') AS SIGNED), 0) AS read_count,
			COALESCE(CAST(JSON_EXTRACT(NULLIF(other, ''), '$.cache_write_tokens') AS SIGNED), 0) AS write_count,
			CAST(JSON_EXTRACT(NULLIF(other, ''), '$.standard_quota') AS SIGNED) AS standard`
	default:
		return `json_extract(NULLIF(other, ''), '$.usage_semantic') AS semantic,
			COALESCE(json_extract(NULLIF(other, ''), '$.cache_tokens'), 0) AS read_count,
			COALESCE(json_extract(NULLIF(other, ''), '$.cache_write_tokens'), 0) AS write_count,
			json_extract(NULLIF(other, ''), '$.standard_quota') AS standard`
	}
}

func GetModelUsageSummary(ctx context.Context, start, end int64, username string, userID, role int) (ModelUsageSummary, error) {
	db := LOG_DB.WithContext(ctx)
	logs := db.Model(&Log{}).
		Select("type, prompt_tokens, completion_tokens, use_time, quota, "+modelUsageLogFields()).
		Where("type = ? AND created_at BETWEEN ? AND ?", LogTypeConsume, start, end).
		Where("token_id <> 0 OR token_name <> ?", "Model test")
	if role < common.RoleAdminUser {
		logs = logs.Where("user_id = ?", userID)
	} else if username != "" {
		logs = logs.Where("username = ?", username)
	}

	// Anthropic reports cache separately. For inclusive prompts, cap cache at
	// each request's input, not the period total, before combining providers.
	var result struct {
		ModelUsageSummary
		PromptTotal   int64
		PricedCount   int64
		StandardTotal int64
		TimedCount    int64
		TotalSeconds  int64
	}
	err := db.Table("(?) AS usage_logs", logs).Select(`COUNT(*) AS count, SUM(quota) AS quota,
		SUM(completion_tokens) AS output_tokens, SUM(read_count) AS cache_read_tokens, SUM(write_count) AS cache_write_tokens,
		SUM(prompt_tokens + CASE WHEN semantic = 'anthropic' THEN read_count + write_count ELSE 0 END) AS prompt_total,
		SUM(CASE WHEN semantic = 'anthropic' OR read_count + write_count <= prompt_tokens THEN read_count + write_count ELSE prompt_tokens END) AS cache_tokens,
		COUNT(standard) AS priced_count, SUM(COALESCE(standard, 0)) AS standard_total,
		SUM(use_time) AS total_seconds,
		SUM(CASE WHEN use_time > 0 OR prompt_tokens > 0 OR completion_tokens > 0 OR read_count + write_count > 0 THEN 1 ELSE 0 END) AS timed_count`).
		Group("type").Scan(&result).Error
	if err != nil {
		common.SysError(common.LogText("failed to query log stat: %s", err.Error()))
		return ModelUsageSummary{}, common.NewMessage("Failed to query statistics")
	}
	result.InputTokens = result.PromptTotal - result.CacheTokens
	if result.TimedCount > 0 {
		average := float64(result.TotalSeconds) / float64(result.TimedCount)
		result.AverageUseTime = &average
	}
	// Never compare a partial pre-discount sum with the full settled amount.
	if result.Count > 0 && result.PricedCount == result.Count {
		result.StandardQuota = &result.StandardTotal
	}
	return result.ModelUsageSummary, nil
}
