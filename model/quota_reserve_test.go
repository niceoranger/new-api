package model

import (
	"math"
	"os"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func createReserveTestUser(t *testing.T, quota int) User {
	t.Helper()
	user := User{
		Username:    "reserve-user-" + common.GetRandomString(6),
		Password:    "unused-password-hash",
		Role:        common.RoleCommonUser,
		Status:      common.UserStatusEnabled,
		Group:       "default",
		AuthVersion: 1,
		Quota:       quota,
		AffCode:     "reserve-aff-" + common.GetRandomString(8),
	}
	require.NoError(t, DB.Create(&user).Error)
	return user
}

func createReserveTestToken(t *testing.T, remainQuota int) Token {
	t.Helper()
	token := Token{
		UserId:      1,
		Key:         "reserve-token-" + common.GetRandomString(8),
		Name:        "reserve-test",
		Status:      common.TokenStatusEnabled,
		ExpiredTime: -1,
		RemainQuota: remainQuota,
	}
	require.NoError(t, token.Insert())
	return token
}

func getUserQuotaFromDB(t *testing.T, id int) int {
	t.Helper()
	var user User
	require.NoError(t, DB.Select("quota").First(&user, id).Error)
	return user.Quota
}

func getTokenFromDB(t *testing.T, id int) Token {
	t.Helper()
	var token Token
	require.NoError(t, DB.First(&token, id).Error)
	return token
}

func resetBatchUpdateTestState(t *testing.T) {
	t.Helper()
	oldBatchEnabled := common.BatchUpdateEnabled
	common.BatchUpdateEnabled = false
	for i := range BatchUpdateTypeCount {
		batchUpdateLocks[i].Lock()
		batchUpdateStores[i] = make(map[int]int)
		batchUpdateLocks[i].Unlock()
	}
	t.Cleanup(func() {
		common.BatchUpdateEnabled = oldBatchEnabled
		for i := range BatchUpdateTypeCount {
			batchUpdateLocks[i].Lock()
			batchUpdateStores[i] = make(map[int]int)
			batchUpdateLocks[i].Unlock()
		}
	})
}

func TestTryReserveQuotaWithoutRedis(t *testing.T) {
	truncateTables(t)
	resetBatchUpdateTestState(t)

	user := createReserveTestUser(t, 100)
	reserved, err := TryReserveUserQuota(user.Id, 60)
	require.NoError(t, err)
	assert.True(t, reserved)
	assert.Equal(t, 40, getUserQuotaFromDB(t, user.Id))

	reserved, err = TryReserveUserQuota(user.Id, 41)
	require.NoError(t, err)
	assert.False(t, reserved)
	assert.Equal(t, 40, getUserQuotaFromDB(t, user.Id))

	token := createReserveTestToken(t, 80)
	reserved, err = TryReserveTokenQuota(token.Id, token.Key, 25, false)
	require.NoError(t, err)
	assert.True(t, reserved)
	reloaded := getTokenFromDB(t, token.Id)
	assert.Equal(t, 55, reloaded.RemainQuota)
	assert.Equal(t, 25, reloaded.UsedQuota)

	reserved, err = TryReserveTokenQuota(token.Id, token.Key, 56, false)
	require.NoError(t, err)
	assert.False(t, reserved)
	assert.Equal(t, 55, getTokenFromDB(t, token.Id).RemainQuota)

	// The cached unlimited flag can be stale in either direction.
	reserved, err = TryReserveTokenQuota(token.Id, token.Key, 56, true)
	require.NoError(t, err)
	assert.False(t, reserved)
	require.NoError(t, DB.Model(&token).Update("unlimited_quota", true).Error)
	reserved, err = TryReserveTokenQuota(token.Id, token.Key, 56, false)
	require.NoError(t, err)
	assert.True(t, reserved)
	reloaded = getTokenFromDB(t, token.Id)
	assert.Equal(t, -1, reloaded.RemainQuota)
	assert.Equal(t, 81, reloaded.UsedQuota)
}

func TestSynchronousReserveWithIndependentRedis(t *testing.T) {
	mysqlDSN := os.Getenv("TEST_MYSQL_DSN")
	postgresDSN := os.Getenv("TEST_POSTGRES_DSN")
	for _, tc := range []struct {
		dialect common.DatabaseType
		dsn     string
		driver  gorm.Dialector
	}{
		{common.DatabaseTypeSQLite, ":memory:", sqlite.Open(":memory:")},
		{common.DatabaseTypeMySQL, mysqlDSN, mysql.Open(mysqlDSN)},
		{common.DatabaseTypePostgreSQL, postgresDSN, postgres.New(postgres.Config{DSN: postgresDSN, PreferSimpleProtocol: true})},
	} {
		if tc.dsn == "" {
			continue
		}
		t.Run(string(tc.dialect), func(t *testing.T) {
			previousDB, previousType := DB, common.MainDatabaseType()
			DB = commercialMatrixDatabase(t, tc.dialect, tc.dsn, tc.driver)
			common.SetMainDatabaseType(tc.dialect)
			initCol()
			t.Cleanup(func() {
				DB = previousDB
				common.SetMainDatabaseType(previousType)
				initCol()
			})
			require.NoError(t, DB.AutoMigrate(&User{}, &Token{}))
			query := "SELECT version()"
			if tc.dialect == common.DatabaseTypeSQLite {
				query = "SELECT sqlite_version()"
			}
			var version string
			require.NoError(t, DB.Raw(query).Scan(&version).Error)
			t.Logf("database=%s version=%s", tc.dialect, version)

			resetBatchUpdateTestState(t)
			useUserCacheMiniRedis(t)
			user := createReserveTestUser(t, 100)
			token := createReserveTestToken(t, 100)
			_, err := GetUserCache(user.Id)
			require.NoError(t, err)
			_, err = GetTokenByKey(token.Key, true)
			require.NoError(t, err)

			// The nested fixture restores this node's original 100/100 snapshot on exit.
			t.Run("other_node", func(t *testing.T) {
				useUserCacheMiniRedis(t)
				reserved, err := TryReserveUserQuota(user.Id, 80)
				require.NoError(t, err)
				require.True(t, reserved)
				reserved, err = TryReserveTokenQuota(token.Id, token.Key, 80, false)
				require.NoError(t, err)
				require.True(t, reserved)
				cachedUser, err := GetUserCache(user.Id)
				require.NoError(t, err)
				assert.Equal(t, 20, cachedUser.Quota)
				cachedToken, err := GetTokenByKey(token.Key, false)
				require.NoError(t, err)
				assert.Equal(t, 20, cachedToken.RemainQuota)
				assert.Equal(t, 80, cachedToken.UsedQuota)
			})

			reserved, err := TryReserveUserQuota(user.Id, 80)
			require.NoError(t, err)
			assert.False(t, reserved)
			// 数据库拒绝后，上游提示通过业务读取拿到真实余额，而不是本节点的过期快照。
			quota, err := GetUserQuota(user.Id, false)
			require.NoError(t, err)
			assert.Equal(t, 20, quota)
			assert.Equal(t, 20, getUserQuotaFromDB(t, user.Id))

			reserved, err = TryReserveTokenQuota(token.Id, token.Key, 80, false)
			require.NoError(t, err)
			assert.False(t, reserved)
			loaded, err := GetTokenByKey(token.Key, false)
			require.NoError(t, err)
			assert.Equal(t, 20, loaded.RemainQuota)
			assert.Equal(t, 80, loaded.UsedQuota)
			stored := getTokenFromDB(t, token.Id)
			assert.Equal(t, 20, stored.RemainQuota)
			assert.Equal(t, 80, stored.UsedQuota)

			// 本节点恢复后按真实余额继续准入，只扣一次。
			reserved, err = TryReserveUserQuota(user.Id, 15)
			require.NoError(t, err)
			assert.True(t, reserved)
			assert.Equal(t, 5, getUserQuotaFromDB(t, user.Id))
			reserved, err = TryReserveTokenQuota(token.Id, token.Key, 15, false)
			require.NoError(t, err)
			assert.True(t, reserved)
			stored = getTokenFromDB(t, token.Id)
			assert.Equal(t, 5, stored.RemainQuota)
			assert.Equal(t, 95, stored.UsedQuota)
		})
	}
}

func TestRedisBatchReserveUsesPersistedBalance(t *testing.T) {
	truncateTables(t)
	resetBatchUpdateTestState(t)
	useUserCacheMiniRedis(t)
	common.BatchUpdateEnabled = true

	user := createReserveTestUser(t, 1)
	require.NoError(t, populateUserCache(user))
	require.NoError(t, DB.Model(&user).Update("quota", 10).Error)
	reserved, err := TryReserveUserQuota(user.Id, 8)
	require.NoError(t, err)
	assert.True(t, reserved)
	assert.Equal(t, 2, getUserQuotaFromDB(t, user.Id))

	reserved, err = TryReserveUserQuota(user.Id, 3)
	require.NoError(t, err)
	assert.False(t, reserved, "a second spend must respect the committed balance")
	cachedUser, err := GetUserCache(user.Id)
	require.NoError(t, err)
	assert.Equal(t, 2, cachedUser.Quota)

	token := createReserveTestToken(t, 1)
	_, err = GetTokenByKey(token.Key, true)
	require.NoError(t, err)
	require.NoError(t, DB.Model(&token).Update("remain_quota", 9).Error)
	reserved, err = TryReserveTokenQuota(token.Id, token.Key, 7, false)
	require.NoError(t, err)
	assert.True(t, reserved)
	reserved, err = TryReserveTokenQuota(token.Id, token.Key, 3, false)
	require.NoError(t, err)
	assert.False(t, reserved)
	assert.Equal(t, 2, getTokenFromDB(t, token.Id).RemainQuota)

	batchUpdate()
	assert.Equal(t, 2, getUserQuotaFromDB(t, user.Id))
	reloadedToken := getTokenFromDB(t, token.Id)
	assert.Equal(t, 2, reloadedToken.RemainQuota)
	assert.Equal(t, 7, reloadedToken.UsedQuota)
}

func TestBatchModePersistsQuotaChangesBeforeStatistics(t *testing.T) {
	truncateTables(t)
	resetBatchUpdateTestState(t)
	common.BatchUpdateEnabled = true

	user := createReserveTestUser(t, common.MaxQuota*2+100)
	require.NoError(t, DecreaseUserQuota(user.Id, common.MaxQuota, false))
	require.NoError(t, DecreaseUserQuota(user.Id, common.MaxQuota, false))

	require.NoError(t, IncreaseUserQuota(user.Id, 10, false))
	token := createReserveTestToken(t, 100)
	require.NoError(t, DecreaseTokenQuota(token.Id, token.Key, 45))
	require.NoError(t, IncreaseTokenQuota(token.Id, token.Key, 5))
	UpdateUserUsedQuotaAndRequestCount(user.Id, 40)
	for _, wantCount := range []int{0, 1, 1} {
		var stored User
		require.NoError(t, DB.First(&stored, user.Id).Error)
		assert.Equal(t, 110, stored.Quota)
		assert.Equal(t, wantCount, stored.RequestCount)
		assert.Equal(t, 40*wantCount, stored.UsedQuota)
		storedToken := getTokenFromDB(t, token.Id)
		assert.Equal(t, 60, storedToken.RemainQuota)
		assert.Equal(t, 40, storedToken.UsedQuota)
		FlushBatchUpdates()
	}
}

func TestBatchUpdateAccumulatorSaturatesOverflow(t *testing.T) {
	resetBatchUpdateTestState(t)

	addNewRecord(BatchUpdateTypeUsedQuota, 1, math.MaxInt)
	addNewRecord(BatchUpdateTypeUsedQuota, 1, 1)
	batchUpdateLocks[BatchUpdateTypeUsedQuota].Lock()
	assert.Equal(t, math.MaxInt, batchUpdateStores[BatchUpdateTypeUsedQuota][1])
	batchUpdateLocks[BatchUpdateTypeUsedQuota].Unlock()

	batchUpdateLocks[BatchUpdateTypeUsedQuota].Lock()
	batchUpdateStores[BatchUpdateTypeUsedQuota] = make(map[int]int)
	batchUpdateLocks[BatchUpdateTypeUsedQuota].Unlock()
	addNewRecord(BatchUpdateTypeUsedQuota, 1, math.MinInt)
	addNewRecord(BatchUpdateTypeUsedQuota, 1, -1)
	batchUpdateLocks[BatchUpdateTypeUsedQuota].Lock()
	assert.Equal(t, math.MinInt, batchUpdateStores[BatchUpdateTypeUsedQuota][1])
	batchUpdateLocks[BatchUpdateTypeUsedQuota].Unlock()
}

func TestReserveFallsBackToDatabaseWhenRedisIsUnavailable(t *testing.T) {
	truncateTables(t)
	resetBatchUpdateTestState(t)
	server := useUserCacheMiniRedis(t)

	user := createReserveTestUser(t, 20)
	require.NoError(t, populateUserCache(user))
	server.Close()

	// Redis 故障时降级为数据库条件更新：服务保持可用且不会超扣。
	reserved, err := TryReserveUserQuota(user.Id, 5)
	require.NoError(t, err)
	assert.True(t, reserved)
	assert.Equal(t, 15, getUserQuotaFromDB(t, user.Id))

	reserved, err = TryReserveUserQuota(user.Id, 16)
	require.NoError(t, err)
	assert.False(t, reserved)
	assert.Equal(t, 15, getUserQuotaFromDB(t, user.Id))
}

func TestSynchronousReserveLeavesCacheUntouchedWhenPersistenceFails(t *testing.T) {
	truncateTables(t)
	resetBatchUpdateTestState(t)
	useUserCacheMiniRedis(t)

	user := createReserveTestUser(t, 10)
	require.NoError(t, populateUserCache(user))
	require.NoError(t, DB.Delete(&user).Error)

	reserved, err := TryReserveUserQuota(user.Id, 6)
	assert.False(t, reserved)
	assert.ErrorIs(t, err, gorm.ErrRecordNotFound)
	cached, cacheErr := cacheGetUserBase(user.Id)
	require.NoError(t, cacheErr)
	assert.Equal(t, 10, cached.Quota)

	token := createReserveTestToken(t, 12)
	_, err = GetTokenByKey(token.Key, true)
	require.NoError(t, err)
	require.NoError(t, DB.Delete(&token).Error)
	reserved, err = TryReserveTokenQuota(token.Id, token.Key, 7, false)
	assert.False(t, reserved)
	assert.ErrorIs(t, err, gorm.ErrRecordNotFound)
	cachedToken, cacheErr := cacheGetTokenByKey(token.Key)
	require.NoError(t, cacheErr)
	assert.Equal(t, 12, cachedToken.RemainQuota)
	assert.Zero(t, cachedToken.UsedQuota)
}

func TestTokenCacheInitPreservesLiveQuotaAndFenceBlocksStaleSnapshot(t *testing.T) {
	truncateTables(t)
	resetBatchUpdateTestState(t)
	server := useUserCacheMiniRedis(t)

	token := createReserveTestToken(t, 100)
	loaded, err := GetTokenByKey(token.Key, true)
	require.NoError(t, err)
	stale := *loaded

	result, err := cacheApplyTokenQuotaDelta(token.Id, token.Key, -70)
	require.NoError(t, err)
	require.Equal(t, cacheQuotaOK, result)

	// 已存在的哈希只刷新 TTL：数据库快照不得覆盖已被原子预扣的余额。
	code, err := cacheInitToken(stale)
	require.NoError(t, err)
	assert.Equal(t, 2, code)
	cached, err := cacheGetTokenByKey(token.Key)
	require.NoError(t, err)
	assert.Equal(t, 30, cached.RemainQuota)

	// 变更期间：fence 删除缓存并拦截并发读者手中的过期快照。
	require.NoError(t, invalidateTokenCacheForMutation(token.Key))
	code, err = cacheInitToken(stale)
	require.NoError(t, err)
	assert.Zero(t, code, "the pre-mutation snapshot must not be published while fenced")
	_, err = cacheGetTokenByKey(token.Key)
	assert.Error(t, err)

	// fence 过期后可重新从数据库水合。
	server.FastForward(time.Duration(tokenCacheFenceSeconds+1) * time.Second)
	fresh, err := GetTokenByKey(token.Key, false)
	require.NoError(t, err)
	assert.Equal(t, 100, fresh.RemainQuota)
	cached, err = cacheGetTokenByKey(token.Key)
	require.NoError(t, err)
	assert.Equal(t, 100, cached.RemainQuota)
}
