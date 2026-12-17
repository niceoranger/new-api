package model

import (
	"context"
	"errors"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

type cacheQuotaResult int

const (
	cacheQuotaMiss cacheQuotaResult = iota
	cacheQuotaOK
)

const userQuotaDeltaScript = `
if tonumber(redis.call('HGET', KEYS[1], 'Id') or '0') ~= tonumber(ARGV[2])
  or tonumber(redis.call('HGET', KEYS[1], 'CacheSchema') or '0') ~= tonumber(ARGV[3])
  or redis.call('HEXISTS', KEYS[1], 'Quota') == 0 then
  return -1
end
redis.call('HINCRBY', KEYS[1], 'Quota', ARGV[1])
return 1`

const tokenQuotaDeltaScript = `
if tonumber(redis.call('HGET', KEYS[1], 'Id') or '0') ~= tonumber(ARGV[2])
  or redis.call('HEXISTS', KEYS[1], 'RemainQuota') == 0
  or redis.call('HEXISTS', KEYS[1], 'UsedQuota') == 0 then
  return -1
end
redis.call('HINCRBY', KEYS[1], 'RemainQuota', tonumber(ARGV[1]))
redis.call('HINCRBY', KEYS[1], 'UsedQuota', -tonumber(ARGV[1]))
redis.call('HSET', KEYS[1], 'AccessedTime', ARGV[3])
return 1`

func quotaResultFromLua(result int, err error) (cacheQuotaResult, error) {
	if err != nil {
		return cacheQuotaMiss, err
	}
	if result == 1 {
		return cacheQuotaOK, nil
	}
	return cacheQuotaMiss, nil
}

func cacheApplyUserQuotaDelta(userID int, delta int64) (cacheQuotaResult, error) {
	result, err := common.RDB.Eval(context.Background(), userQuotaDeltaScript,
		[]string{getUserCacheKey(userID)}, delta, userID, userCacheSchemaVersion).Int()
	return quotaResultFromLua(result, err)
}

func cacheApplyTokenQuotaDelta(id int, key string, delta int64) (cacheQuotaResult, error) {
	result, err := common.RDB.Eval(context.Background(), tokenQuotaDeltaScript,
		[]string{getTokenCacheKey(key)}, delta, id, common.GetTimestamp()).Int()
	return quotaResultFromLua(result, err)
}

// A cache failure must never cause a committed debit to be retried.
func invalidateWalletBalance(id int) {
	if err := invalidateUserCache(id); err != nil {
		common.SysError(common.LogText("failed to invalidate stale user quota cache: %s", err.Error()))
	}
}

func invalidateTokenBalance(key string) {
	if err := invalidateTokenCacheForMutation(key); err != nil {
		common.SysError(common.LogText("failed to invalidate stale token quota cache: %s", err.Error()))
	}
}

// TryReserveUserQuota atomically checks and deducts the persisted wallet balance.
func TryReserveUserQuota(id int, quota int) (bool, error) {
	if quota < 0 {
		return false, errors.New("quota cannot be negative")
	}
	if quota == 0 {
		return true, nil
	}
	result := DB.Model(&User{}).
		Where("id = ? AND quota >= ?", id, quota).
		Update("quota", gorm.Expr("quota - ?", quota))
	if result.Error != nil {
		return false, result.Error
	}
	if result.RowsAffected == 0 {
		if err := DB.Select("id").Take(&User{}, id).Error; err != nil {
			return false, err
		}
	}
	// An insufficient balance can also mean this node cached an older balance.
	invalidateWalletBalance(id)
	return result.RowsAffected == 1, nil
}

// TryReserveTokenQuota checks the persisted limit and updates both counters atomically.
func TryReserveTokenQuota(id int, key string, quota int, unlimited bool) (bool, error) {
	if quota < 0 {
		return false, errors.New("quota cannot be negative")
	}
	if quota == 0 || (unlimited && id == 0 && key == "") {
		return true, nil
	}
	result := DB.Model(&Token{}).
		Where("id = ? AND (unlimited_quota = ? OR remain_quota >= ?)", id, true, quota).
		Updates(map[string]any{
			"remain_quota":  gorm.Expr("remain_quota - ?", quota),
			"used_quota":    gorm.Expr("used_quota + ?", quota),
			"accessed_time": common.GetTimestamp(),
		})
	if result.Error != nil {
		return false, result.Error
	}
	if result.RowsAffected == 0 {
		if err := DB.Select("id").Take(&Token{}, id).Error; err != nil {
			return false, err
		}
	}
	invalidateTokenBalance(key)
	return result.RowsAffected == 1, nil
}
