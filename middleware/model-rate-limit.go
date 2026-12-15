package middleware

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/common/limiter"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/i18n"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/setting"

	"github.com/gin-gonic/gin"
	"github.com/go-redis/redis/v8"
)

const (
	ModelRequestRateLimitCountMark        = "MRRL"
	ModelRequestRateLimitSuccessCountMark = "MRRLS"
	modelRateLimitTimeFormat              = "2006-01-02T15:04:05.000Z"
)

// Keep in-flight leases separate from successes. A long stream renews its
// lease until completion, and a crashed worker cannot strand a reservation.
const successReservationLease = 2 * time.Minute

var redisSuccessReserveScript = redis.NewScript(`
local now = tonumber(ARGV[1])
local window = tonumber(ARGV[2])
local lease = tonumber(ARGV[5])
redis.call('ZREMRANGEBYSCORE', KEYS[1], '-inf', now - window)
local count = redis.call('ZCARD', KEYS[1])
if KEYS[2] then
	redis.call('ZREMRANGEBYSCORE', KEYS[2], '-inf', now - lease)
	count = count + redis.call('ZCARD', KEYS[2])
end
if count >= tonumber(ARGV[3]) then return 0 end
local key = KEYS[2] or KEYS[1]
redis.call('ZADD', key, now, ARGV[4])
redis.call('PEXPIRE', key, KEYS[2] and lease or window)
return 1
`)

var redisSuccessRenewScript = redis.NewScript(`
if redis.call('ZSCORE', KEYS[1], ARGV[1]) then
	redis.call('ZADD', KEYS[1], ARGV[2], ARGV[1])
	redis.call('PEXPIRE', KEYS[1], ARGV[3])
end
return 1
`)

var redisSuccessCompleteScript = redis.NewScript(`
redis.call('ZREM', KEYS[2], ARGV[1])
redis.call('ZADD', KEYS[1], ARGV[2], ARGV[1])
return redis.call('PEXPIRE', KEYS[1], ARGV[3])
`)

func newRateLimitMember(nowMs int64) string {
	var buf [8]byte
	_, _ = rand.Read(buf[:])
	return strconv.FormatInt(nowMs, 10) + ":" + hex.EncodeToString(buf[:])
}

func reserveRedisSuccessLimit(ctx context.Context, rdb *redis.Client, keys []string, maxCount int, duration int64) (string, bool, error) {
	if maxCount <= 0 || duration <= 0 {
		return "", true, nil
	}
	nowMs := time.Now().UTC().UnixMilli()
	windowMs := min(duration, math.MaxInt64/1000) * 1000
	member := newRateLimitMember(nowMs)
	res, err := redisSuccessReserveScript.Run(ctx, rdb, keys, nowMs, windowMs, maxCount, member, successReservationLease.Milliseconds()).Int()
	if err != nil {
		return "", false, err
	}
	if res == 0 {
		return "", false, nil
	}
	return member, true, nil
}

func renewSuccessReservation(rdb *redis.Client, key, member string, done <-chan struct{}) {
	ticker := time.NewTicker(successReservationLease / 3)
	defer ticker.Stop()
	for {
		select {
		case <-done:
			return
		case <-ticker.C:
			if err := redisSuccessRenewScript.Run(context.Background(), rdb, []string{key}, member, time.Now().UnixMilli(), successReservationLease.Milliseconds()).Err(); err != nil {
				common.SysError(common.LogText("failed to renew successful request reservation: %s", err.Error()))
			}
		}
	}
}

// 检查Redis中的请求限制
func checkRedisRateLimit(ctx context.Context, rdb *redis.Client, key string, maxCount int, duration int64) (bool, error) {
	// 如果maxCount为0，表示不限制
	if maxCount == 0 {
		return true, nil
	}

	// 获取当前计数
	length, err := rdb.LLen(ctx, key).Result()
	if err != nil {
		return false, err
	}

	// 如果未达到限制，允许请求
	if length < int64(maxCount) {
		return true, nil
	}

	// 检查时间窗口
	oldTimeStr, _ := rdb.LIndex(ctx, key, -1).Result()
	oldTime, err := time.Parse(modelRateLimitTimeFormat, oldTimeStr)
	if err != nil {
		return false, err
	}

	nowTimeStr := time.Now().UTC().Format(modelRateLimitTimeFormat)
	nowTime, err := time.Parse(modelRateLimitTimeFormat, nowTimeStr)
	if err != nil {
		return false, err
	}
	// 如果在时间窗口内已达到限制，拒绝请求
	subTime := nowTime.Sub(oldTime).Seconds()
	if int64(subTime) < duration {
		rdb.Expire(ctx, key, time.Duration(setting.ModelRequestRateLimitDurationMinutes)*time.Minute)
		return false, nil
	}

	return true, nil
}

// 记录Redis请求
func recordRedisRequest(ctx context.Context, rdb *redis.Client, key string, maxCount int) {
	// 如果maxCount为0，不记录请求
	if maxCount == 0 {
		return
	}

	now := time.Now().UTC().Format(modelRateLimitTimeFormat)
	rdb.LPush(ctx, key, now)
	rdb.LTrim(ctx, key, 0, int64(maxCount-1))
	rdb.Expire(ctx, key, time.Duration(setting.ModelRequestRateLimitDurationMinutes)*time.Minute)
}

// Redis限流处理器
func redisRateLimitHandler(subject string, duration int64, totalMaxCount, successMaxCount int) gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx := context.Background()
		rdb := common.RDB

		// 1. 原子预占成功请求额度，避免高并发瞬间同时通过 LLEN 检查
		successKey := fmt.Sprintf("rateLimit:%s:z:%s", ModelRequestRateLimitSuccessCountMark, subject)
		pendingKey := fmt.Sprintf("rateLimit:%s:pending:%s", ModelRequestRateLimitSuccessCountMark, subject)
		keys := []string{successKey, pendingKey}
		member, allowed, err := reserveRedisSuccessLimit(ctx, rdb, keys, successMaxCount, duration)
		if err != nil {
			fmt.Println(common.LogText("failed to check the successful request limit: %s", err.Error()))
			abortWithOpenAiMessage(c, http.StatusInternalServerError, "rate_limit_check_failed")
			return
		}
		if !allowed {
			abortWithOpenAiMessage(c, http.StatusTooManyRequests, i18n.T(c, i18n.MsgRateLimitReached, map[string]any{"Minutes": setting.ModelRequestRateLimitDurationMinutes, "Max": successMaxCount}))
			return
		}
		completed := false
		if member != "" {
			done := make(chan struct{})
			go renewSuccessReservation(rdb, pendingKey, member, done)
			defer func() {
				close(done)
				var err error
				if completed {
					err = redisSuccessCompleteScript.Run(ctx, rdb, keys, member, time.Now().UnixMilli(), min(duration, math.MaxInt64/1000)*1000).Err()
				} else {
					err = rdb.ZRem(ctx, pendingKey, member).Err()
				}
				if err != nil {
					common.SysError(common.LogText("failed to finalize successful request reservation: %s", err.Error()))
				}
			}()
		}

		// 2. 检查总请求数限制并记录总请求（当 totalMaxCount 为 0 时自动跳过）
		if totalMaxCount > 0 {
			totalKey := fmt.Sprintf("rateLimit:%s", subject)
			tb := limiter.New(ctx, rdb)
			allowed, err = tb.Allow(
				ctx,
				totalKey,
				limiter.WithCapacity(rateLimitCapacity(totalMaxCount, duration)),
				limiter.WithRate(int64(totalMaxCount)),
				limiter.WithRequested(duration),
			)

			if err != nil {
				fmt.Println(common.LogText("failed to check the total request limit: %s", err.Error()))
				abortWithOpenAiMessage(c, http.StatusInternalServerError, "rate_limit_check_failed")
				return
			}

			if !allowed {
				abortWithOpenAiMessage(c, http.StatusTooManyRequests, i18n.T(c, i18n.MsgRateLimitTotalReached, map[string]any{"Minutes": setting.ModelRequestRateLimitDurationMinutes, "Max": totalMaxCount}))
				return
			}
		}

		// 3. 处理请求
		c.Next()

		// 4. 成功时从完成时间计入窗口，失败时释放预占名额。
		completed = modelRequestSucceeded(c)
	}
}

// 内存限流处理器
func memoryRateLimitHandler(subject string, duration int64, totalMaxCount, successMaxCount int) gin.HandlerFunc {
	inMemoryRateLimiter.Init(time.Duration(setting.ModelRequestRateLimitDurationMinutes) * time.Minute)

	return func(c *gin.Context) {
		totalKey := ModelRequestRateLimitCountMark + subject
		successKey := ModelRequestRateLimitSuccessCountMark + subject

		// 1. 检查总请求数限制（当totalMaxCount为0时跳过）
		if totalMaxCount > 0 && !inMemoryRateLimiter.Request(totalKey, totalMaxCount, duration) {
			abortWithOpenAiMessage(c, http.StatusTooManyRequests, i18n.T(c, i18n.MsgRateLimitTotalReached, map[string]any{"Minutes": setting.ModelRequestRateLimitDurationMinutes, "Max": totalMaxCount}))
			return
		}

		var reservation *common.RateLimitReservation
		if successMaxCount > 0 {
			reservation = inMemoryRateLimiter.Reserve(successKey, successMaxCount, duration)
			if reservation == nil {
				abortWithOpenAiMessage(c, http.StatusTooManyRequests, i18n.T(c, i18n.MsgRateLimitReached, map[string]any{"Minutes": setting.ModelRequestRateLimitDurationMinutes, "Max": successMaxCount}))
				return
			}
			defer reservation.Complete(false)
		}

		// 3. 处理请求
		c.Next()

		// 4. 如果请求成功，记录到实际的成功请求计数中
		reservation.Complete(modelRequestSucceeded(c))
	}
}

func modelRequestSucceeded(c *gin.Context) bool {
	status, _ := common.GetContextKeyType[*relaycommon.StreamStatus](c, constant.ContextKeyResponseStreamStatus)
	return c.Writer.Status() < 400 && !status.ResponseFailed()
}

// ModelRequestRateLimit 模型请求限流中间件
func ModelRequestRateLimit() func(c *gin.Context) {
	return func(c *gin.Context) {
		// 在每个请求时检查是否启用限流
		if !setting.ModelRequestRateLimitEnabled {
			c.Next()
			return
		}

		// 计算限流参数
		duration := rateLimitDurationSeconds(setting.ModelRequestRateLimitDurationMinutes)
		totalMaxCount := setting.ModelRequestRateLimitCount
		successMaxCount := setting.ModelRequestRateLimitSuccessCount

		// 获取分组
		group := common.GetContextKeyString(c, constant.ContextKeyTokenGroup)
		if group == "" {
			group = common.GetContextKeyString(c, constant.ContextKeyUserGroup)
		}

		// 获取分组的限流配置。配置了独立限流的分组按用户和分组单独计数，
		// 其余分组共用该用户的全局计数
		subject := strconv.Itoa(c.GetInt("id"))
		groupTotalCount, groupSuccessCount, found := setting.GetGroupRateLimit(group)
		if found {
			totalMaxCount = groupTotalCount
			successMaxCount = groupSuccessCount
			subject += ":" + group
		}

		// 根据存储类型选择并执行限流处理器
		if common.RedisEnabled {
			redisRateLimitHandler(subject, duration, totalMaxCount, successMaxCount)(c)
		} else {
			memoryRateLimitHandler(subject, duration, totalMaxCount, successMaxCount)(c)
		}
	}
}

// PlaygroundRateLimit enforces a dedicated per-user rate limit on the web
// Playground endpoint (/pg/chat/completions) even when global
// ModelRequestRateLimitEnabled is off, preventing session-JWT automation from
// bypassing API-token throttles.
func PlaygroundRateLimit() gin.HandlerFunc {
	maxRequests := common.GetEnvOrDefault("PLAYGROUND_RATE_LIMIT", 30)
	duration := int64(common.GetEnvOrDefault("PLAYGROUND_RATE_LIMIT_DURATION", 60))
	if maxRequests <= 0 || duration <= 0 {
		return func(c *gin.Context) { c.Next() }
	}
	return func(c *gin.Context) {
		userID := c.GetInt("id")
		key := fmt.Sprintf("PG:%d", userID)
		if userID <= 0 {
			key = "PG:ip:" + c.ClientIP()
		}
		if common.RedisEnabled && common.RDB != nil {
			redisKey := "rateLimit:" + key
			_, allowed, err := reserveRedisSuccessLimit(context.Background(), common.RDB, []string{redisKey}, maxRequests, duration)
			if err == nil {
				if !allowed {
					abortWithOpenAiMessage(c, http.StatusTooManyRequests, i18n.T(c, i18n.MsgRateLimitTotalReached, map[string]any{"Minutes": max(int(duration/60), 1), "Max": maxRequests}))
					return
				}
				c.Next()
				return
			}
		}
		inMemoryRateLimiter.Init(time.Duration(duration) * time.Second)
		if !inMemoryRateLimiter.Request(key, maxRequests, duration) {
			abortWithOpenAiMessage(c, http.StatusTooManyRequests, i18n.T(c, i18n.MsgRateLimitTotalReached, map[string]any{"Minutes": max(int(duration/60), 1), "Max": maxRequests}))
			return
		}
		c.Next()
	}
}

func rateLimitDurationSeconds(durationMinutes int) int64 {
	if durationMinutes <= 0 {
		return 0
	}
	minutes := int64(durationMinutes)
	if minutes > math.MaxInt64/60 {
		return math.MaxInt64
	}
	return minutes * 60
}

func rateLimitCapacity(count int, durationSeconds int64) int64 {
	if count <= 0 || durationSeconds <= 0 {
		return 0
	}
	c := int64(count)
	if c > math.MaxInt64/durationSeconds {
		return math.MaxInt64
	}
	return c * durationSeconds
}
