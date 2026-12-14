package common

import (
	"context"
	"crypto/subtle"
	"strings"
	"sync"
	"time"

	"github.com/go-redis/redis/v8"
	"github.com/google/uuid"
)

type verificationValue struct {
	code string
	time time.Time
	// failedAttempts counts wrong codes presented for this key. The code is
	// discarded once the limit is reached, so guessing one is not a matter of
	// time. The account itself is never locked (OWASP Forgot Password guidance).
	failedAttempts int
}

const (
	EmailVerificationPurpose = "v"
	PasswordResetPurpose     = "r"

	// verificationMaxFailedAttempts is the number of wrong codes after which a
	// code is discarded and the user has to request a new one.
	verificationMaxFailedAttempts = 5
	redisVerificationKeyPrefix    = "verification:v1:"
	redisCooldownKeyPrefix        = "verification_cooldown:v1:"
)

var verificationMutex sync.Mutex
var verificationMap map[string]verificationValue
var verificationCooldownMap map[string]time.Time
var verificationMapMaxSize = 10
var VerificationValidMinutes = 10

// redisVerifyOrConsumeScript atomically checks a Redis-stored verification code,
// enforces the failed-attempt discard cap, and deletes on match when consume==1.
var redisVerifyOrConsumeScript = redis.NewScript(`
local key = KEYS[1]
local candidate = ARGV[1]
local consume = tonumber(ARGV[2])
local maxFailed = tonumber(ARGV[3])

local stored = redis.call('HGET', key, 'code')
if not stored then
	return 0
end
if stored == candidate then
	if consume == 1 then
		redis.call('DEL', key)
	end
	return 1
end
local failed = redis.call('HINCRBY', key, 'failed', 1)
if failed >= maxFailed then
	redis.call('DEL', key)
end
return 0
`)

func redisVerificationKey(key, purpose string) string {
	return redisVerificationKeyPrefix + purpose + ":" + key
}

func GenerateVerificationCode(length int) string {
	code := uuid.New().String()
	code = strings.Replace(code, "-", "", -1)
	if length == 0 {
		return code
	}
	return code[:length]
}

// AcquireVerificationCooldown enforces a per-recipient resend cooldown across
// single-node and Redis multi-node deployments to prevent victim inbox bombing.
func AcquireVerificationCooldown(key, purpose string, cooldown time.Duration) bool {
	if cooldown <= 0 || key == "" {
		return true
	}
	if RedisEnabled && RDB != nil {
		ok, err := RDB.SetNX(context.Background(), redisCooldownKeyPrefix+purpose+":"+key, "1", cooldown).Result()
		if err == nil {
			return ok
		}
	}
	verificationMutex.Lock()
	defer verificationMutex.Unlock()
	now := time.Now()
	ck := purpose + ":" + key
	if until, ok := verificationCooldownMap[ck]; ok && now.Before(until) {
		return false
	}
	verificationCooldownMap[ck] = now.Add(cooldown)
	if len(verificationCooldownMap) > 4096 {
		for k, until := range verificationCooldownMap {
			if !now.Before(until) {
				delete(verificationCooldownMap, k)
			}
		}
	}
	return true
}

func ReleaseVerificationCooldown(key, purpose string) {
	if key == "" {
		return
	}
	if RedisEnabled && RDB != nil {
		_ = RDB.Del(context.Background(), redisCooldownKeyPrefix+purpose+":"+key).Err()
	}
	verificationMutex.Lock()
	defer verificationMutex.Unlock()
	delete(verificationCooldownMap, purpose+":"+key)
}

func RegisterVerificationCodeWithKey(key string, code string, purpose string) {
	if RedisEnabled && RDB != nil {
		ctx := context.Background()
		rk := redisVerificationKey(key, purpose)
		pipe := RDB.TxPipeline()
		pipe.HSet(ctx, rk, "code", code, "failed", 0)
		pipe.Expire(ctx, rk, time.Duration(VerificationValidMinutes)*time.Minute)
		if _, err := pipe.Exec(ctx); err == nil {
			return
		}
	}
	verificationMutex.Lock()
	defer verificationMutex.Unlock()
	verificationMap[purpose+key] = verificationValue{
		code: code,
		time: time.Now(),
	}
	if len(verificationMap) > verificationMapMaxSize {
		removeExpiredPairs()
	}
}

func VerifyCodeWithKey(key string, code string, purpose string) bool {
	if RedisEnabled && RDB != nil {
		res, err := redisVerifyOrConsumeScript.Run(
			context.Background(), RDB,
			[]string{redisVerificationKey(key, purpose)},
			code, 0, verificationMaxFailedAttempts,
		).Int()
		if err == nil {
			return res == 1
		}
	}
	verificationMutex.Lock()
	defer verificationMutex.Unlock()
	mapKey := purpose + key
	value, okay := verificationMap[mapKey]
	now := time.Now()
	if !okay || int(now.Sub(value.time).Seconds()) >= VerificationValidMinutes*60 {
		return false
	}
	if subtle.ConstantTimeCompare([]byte(code), []byte(value.code)) == 1 {
		return true
	}
	value.failedAttempts++
	if value.failedAttempts >= verificationMaxFailedAttempts {
		delete(verificationMap, mapKey)
	} else {
		verificationMap[mapKey] = value
	}
	return false
}

// ConsumeCodeWithKey atomically verifies and removes a single-use code so
// concurrent requests cannot replay the same token.
func ConsumeCodeWithKey(key string, code string, purpose string) bool {
	if RedisEnabled && RDB != nil {
		res, err := redisVerifyOrConsumeScript.Run(
			context.Background(), RDB,
			[]string{redisVerificationKey(key, purpose)},
			code, 1, verificationMaxFailedAttempts,
		).Int()
		if err == nil {
			return res == 1
		}
	}
	verificationMutex.Lock()
	defer verificationMutex.Unlock()
	mapKey := purpose + key
	value, okay := verificationMap[mapKey]
	now := time.Now()
	if !okay || int(now.Sub(value.time).Seconds()) >= VerificationValidMinutes*60 {
		if okay {
			delete(verificationMap, mapKey)
		}
		return false
	}
	if subtle.ConstantTimeCompare([]byte(code), []byte(value.code)) != 1 {
		value.failedAttempts++
		if value.failedAttempts >= verificationMaxFailedAttempts {
			delete(verificationMap, mapKey)
		} else {
			verificationMap[mapKey] = value
		}
		return false
	}
	delete(verificationMap, mapKey)
	return true
}

func DeleteKey(key string, purpose string) {
	if RedisEnabled && RDB != nil {
		_ = RDB.Del(context.Background(), redisVerificationKey(key, purpose)).Err()
	}
	verificationMutex.Lock()
	defer verificationMutex.Unlock()
	delete(verificationMap, purpose+key)
}

// no lock inside, so the caller must lock the verificationMap before calling!
func removeExpiredPairs() {
	now := time.Now()
	for key := range verificationMap {
		if int(now.Sub(verificationMap[key].time).Seconds()) >= VerificationValidMinutes*60 {
			delete(verificationMap, key)
		}
	}
}

func init() {
	verificationMutex.Lock()
	defer verificationMutex.Unlock()
	verificationMap = make(map[string]verificationValue)
	verificationCooldownMap = make(map[string]time.Time)
}
