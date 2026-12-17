package model

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/pkg/nodebilling"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

// The following connection wrapper commits for real but reports a lost
// acknowledgement once, reproducing a process crash after the commit.
type dataNodeLostAckPool struct {
	db            *sql.DB
	loseCommitAck *bool
}

func (p *dataNodeLostAckPool) PrepareContext(ctx context.Context, query string) (*sql.Stmt, error) {
	return p.db.PrepareContext(ctx, query)
}

func (p *dataNodeLostAckPool) ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error) {
	return p.db.ExecContext(ctx, query, args...)
}

func (p *dataNodeLostAckPool) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	return p.db.QueryContext(ctx, query, args...)
}

func (p *dataNodeLostAckPool) QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row {
	return p.db.QueryRowContext(ctx, query, args...)
}

func (p *dataNodeLostAckPool) BeginTx(ctx context.Context, opts *sql.TxOptions) (gorm.ConnPool, error) {
	tx, err := p.db.BeginTx(ctx, opts)
	if err != nil {
		return nil, err
	}
	return &dataNodeLostAckTx{Tx: tx, loseCommitAck: p.loseCommitAck}, nil
}

type dataNodeLostAckTx struct {
	*sql.Tx
	loseCommitAck *bool
}

func (tx *dataNodeLostAckTx) Commit() error {
	err := tx.Tx.Commit()
	if err == nil && *tx.loseCommitAck {
		*tx.loseCommitAck = false
		return errors.New("commit acknowledgement lost")
	}
	return err
}

func TestDataNodeBillingEvictsCacheAfterUncertainCommit(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	oldDB, oldLogDB := DB, LOG_DB
	t.Cleanup(func() {
		DB, LOG_DB = oldDB, oldLogDB
		require.NoError(t, sqlDB.Close())
	})
	DB, LOG_DB = db, db
	redis := useUserCacheMiniRedis(t)
	user, token := dataNodeTestFixture(t, db)
	channel := Channel{Name: "uncertain-commit", Key: "uncertain-commit-key"}
	require.NoError(t, db.Create(&channel).Error)

	loseCommitAck := false
	pool := &dataNodeLostAckPool{db: sqlDB, loseCommitAck: &loseCommitAck}
	wrapped := db.Session(&gorm.Session{NewDB: true})
	wrapped.ConnPool = pool
	wrapped.Statement.ConnPool = pool
	DB = wrapped
	userKey, tokenKey := getUserCacheKey(user.Id), getTokenCacheKey(token.Key)
	hydrate := func() {
		t.Helper()
		redis.FastForward(11 * time.Second)
		_, err := GetUserCache(user.Id)
		require.NoError(t, err)
		_, err = GetTokenByKey(token.Key, false)
		require.NoError(t, err)
		for _, key := range []string{userKey, tokenKey} {
			exists, err := common.RDB.Exists(context.Background(), key).Result()
			require.NoError(t, err)
			assert.Equal(t, int64(1), exists)
		}
	}
	assertEvicted := func() {
		t.Helper()
		for _, key := range []string{userKey, tokenKey} {
			exists, err := common.RDB.Exists(context.Background(), key).Result()
			require.NoError(t, err)
			assert.Zero(t, exists)
		}
	}

	hydrate()
	loseCommitAck = true
	req := dataNodeTestRequest(user, token, "uncertain-1", 300)
	reservation, err := ReserveDataNodeQuota("node-a", req, nil)
	require.NoError(t, err)
	assert.Equal(t, nodebilling.ReservationReserved, reservation.Status)
	assert.False(t, loseCommitAck, "the commit acknowledgement must have been lost")
	assertEvicted()

	hydrate()
	loseCommitAck = true
	settle := nodebilling.SettleRequest{RequestID: req.RequestID, ActualQuota: 250, ChannelID: channel.Id}
	_, err = SettleDataNodeQuota("node-a", settle)
	require.ErrorContains(t, err, "commit acknowledgement lost")
	assertEvicted()
	var stored User
	var storedToken Token
	var storedChannel Channel
	require.NoError(t, db.First(&stored, user.Id).Error)
	require.NoError(t, db.First(&storedToken, token.Id).Error)
	require.NoError(t, db.First(&storedChannel, channel.Id).Error)
	assert.Equal(t, 750, stored.Quota)
	assert.Equal(t, 250, stored.UsedQuota)
	assert.Equal(t, 350, storedToken.RemainQuota)
	assert.Equal(t, 300, storedToken.UsedQuota)
	assert.Equal(t, int64(250), storedChannel.UsedQuota)

	// The retry observes the committed settlement and does not charge or
	// count the channel again.
	settled, err := SettleDataNodeQuota("node-a", settle)
	require.NoError(t, err)
	assert.Equal(t, nodebilling.ReservationSettled, settled.Status)
	require.NoError(t, db.First(&stored, user.Id).Error)
	require.NoError(t, db.First(&storedChannel, channel.Id).Error)
	assert.Equal(t, 750, stored.Quota)
	assert.Equal(t, int64(250), storedChannel.UsedQuota)
	var entries int64
	require.NoError(t, db.Model(&DataNodeBillingEntry{}).Count(&entries).Error)
	assert.Equal(t, int64(2), entries)
	local := LocalBilling{ID: "uncertain-local", UserID: user.Id, TokenID: token.Id}
	_, err = local.Reserve(80, true, true, 0)
	require.NoError(t, err)
	hydrate()
	loseCommitAck = true
	_, err = local.Close(100, false, nil)
	require.ErrorIs(t, err, ErrSettlementOutcomeUncertain)
	assertEvicted()
	_, err = local.Close(0, true, nil)
	require.Error(t, err)
	require.NoError(t, db.First(&stored, user.Id).Error)
	require.NoError(t, db.First(&storedToken, token.Id).Error)
	assert.Equal(t, 650, stored.Quota)
	assert.Equal(t, 250, storedToken.RemainQuota)

}

func dataNodeTestFixture(t *testing.T, db *gorm.DB) (User, Token) {
	t.Helper()
	require.NoError(t, db.AutoMigrate(&User{}, &Token{}, &UserSubscription{}, &Channel{}, &DataNodeReservation{}, &DataNodeBillingEntry{}, &LocalBillingHold{}))
	require.NoError(t, LOG_DB.AutoMigrate(&Log{}, &DataNodeLogReceipt{}))
	oldConsume, oldExport := common.LogConsumeEnabled, common.DataExportEnabled
	common.LogConsumeEnabled, common.DataExportEnabled = true, false
	t.Cleanup(func() { common.LogConsumeEnabled, common.DataExportEnabled = oldConsume, oldExport })
	user := User{
		Username: "data-node-user", AffCode: "data-node-aff", Status: common.UserStatusEnabled,
		Group: "default", Quota: 1000, AuthVersion: 1,
	}
	require.NoError(t, db.Create(&user).Error)
	token := Token{
		UserId: user.Id, Key: "data-node-token", Name: "data-node-token", Status: common.TokenStatusEnabled,
		RemainQuota: 600, UsedQuota: 50, ExpiredTime: -1,
	}
	require.NoError(t, db.Create(&token).Error)
	return user, token
}

func dataNodeTestRequest(user User, token Token, requestID string, estimated int64) nodebilling.ReserveRequest {
	return nodebilling.ReserveRequest{
		RequestID: requestID, UserID: user.Id, TokenID: token.Id, Model: "gpt-4o-mini",
		Group: "default", EstimatedQuota: estimated, PriceVersion: "price-v1",
	}
}

func TestDataNodeBillingLedgerDatabaseMatrix(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			var dsn string
			var driver gorm.Dialector
			switch dialect {
			case "sqlite":
				driver = sqlite.Open(":memory:")
			case "mysql":
				dsn = strings.TrimSpace(os.Getenv("TEST_MYSQL_DSN"))
				if dsn == "" {
					t.Skip("TEST_MYSQL_DSN is not configured")
				}
				driver = mysql.Open(dsn)
			case "postgres":
				dsn = strings.TrimSpace(os.Getenv("TEST_POSTGRES_DSN"))
				if dsn == "" {
					t.Skip("TEST_POSTGRES_DSN is not configured")
				}
				driver = postgres.New(postgres.Config{DSN: dsn, PreferSimpleProtocol: true})
			}
			db := commercialMatrixDatabase(t, common.DatabaseType(dialect), dsn, driver)
			oldDB, oldLogDB := DB, LOG_DB
			oldMain, oldLog := common.MainDatabaseType(), common.LogDatabaseType()
			DB, LOG_DB = db, commercialMatrixDatabase(t, common.DatabaseType(dialect), dsn, driver)
			common.SetDatabaseTypes(common.DatabaseType(dialect), common.DatabaseType(dialect))
			initCol()
			t.Cleanup(func() {
				DB, LOG_DB = oldDB, oldLogDB
				common.SetDatabaseTypes(oldMain, oldLog)
				initCol()
			})
			user, token := dataNodeTestFixture(t, db)

			first := dataNodeTestRequest(user, token, "matrix-1", 300)
			reservation, err := ReserveDataNodeQuota("node-a", first, nil)
			require.NoError(t, err)
			assert.Equal(t, nodebilling.ReservationReserved, reservation.Status)
			replay, err := ReserveDataNodeQuota("node-a", first, nil)
			require.NoError(t, err)
			assert.Equal(t, reservation.Id, replay.Id)
			differentTerms := first
			differentTerms.EstimatedQuota = 301
			_, err = ReserveDataNodeQuota("node-a", differentTerms, nil)
			assert.ErrorIs(t, err, ErrDataNodeReservationConflict)
			var stored User
			var storedToken Token
			require.NoError(t, db.First(&stored, user.Id).Error)
			require.NoError(t, db.First(&storedToken, token.Id).Error)
			assert.Equal(t, 700, stored.Quota)
			assert.Equal(t, 300, storedToken.RemainQuota)
			assert.Equal(t, 350, storedToken.UsedQuota)

			result, err := SettleDataNodeQuotaWithResult("node-a", nodebilling.SettleRequest{RequestID: first.RequestID, ActualQuota: 250})
			require.NoError(t, err)
			settled := result.Reservation
			assert.EqualValues(t, 1000, result.UserBalanceBefore)
			assert.EqualValues(t, 750, result.UserBalanceAfter)
			assert.Equal(t, nodebilling.ReservationSettled, settled.Status)
			result, err = SettleDataNodeQuotaWithResult("node-a", nodebilling.SettleRequest{RequestID: first.RequestID, ActualQuota: 250})
			require.NoError(t, err)
			assert.False(t, result.Applied)
			// A hold that already settled must not authorize another dispatch.
			_, err = ReserveDataNodeQuota("node-a", first, nil)
			assert.ErrorIs(t, err, ErrDataNodeReservationInvalid)
			require.NoError(t, db.First(&stored, user.Id).Error)
			require.NoError(t, db.First(&storedToken, token.Id).Error)
			assert.Equal(t, 750, stored.Quota)
			assert.Equal(t, 250, stored.UsedQuota)
			assert.Equal(t, 1, stored.RequestCount)
			assert.Equal(t, 350, storedToken.RemainQuota)
			assert.Equal(t, 300, storedToken.UsedQuota)

			// The consume log is stored once, keyed by the relay request, with
			// the user and token of the reservation.
			consumeLog := &nodebilling.ConsumeLog{
				Username: "data-node-user", CreatedAt: 1_800_000_000, Content: "[]", TokenName: "data-node-token",
				ModelName: "gpt-4o-mini", PromptTokens: 10, CompletionTokens: 5, ChannelId: 7, Group: "default",
				RequestId: "relay-matrix-1",
			}
			require.NoError(t, RecordDataNodeConsumeLog(settled, consumeLog))
			require.NoError(t, RecordDataNodeConsumeLog(settled, consumeLog))
			var storedLog Log
			require.NoError(t, LOG_DB.Where("request_id = ?", "relay-matrix-1").First(&storedLog).Error)
			assert.Equal(t, 250, storedLog.Quota)
			assert.Equal(t, user.Id, storedLog.UserId)
			assert.Equal(t, token.Id, storedLog.TokenId)
			assert.Equal(t, 10, storedLog.PromptTokens)
			var consumeLogs int64
			require.NoError(t, LOG_DB.Model(&Log{}).Where("request_id = ?", "relay-matrix-1").Count(&consumeLogs).Error)
			assert.Equal(t, int64(1), consumeLogs)

			third := dataNodeTestRequest(user, token, "matrix-3", 100)
			_, err = ReserveDataNodeQuota("node-a", third, nil)
			require.NoError(t, err)
			_, err = ReleaseDataNodeQuota("node-a", nodebilling.ReleaseRequest{RequestID: third.RequestID, Reason: "not dispatched"})
			require.NoError(t, err)
			_, err = ReserveDataNodeQuota("node-a", third, nil)
			assert.ErrorIs(t, err, ErrDataNodeReservationInvalid)
			require.NoError(t, db.First(&stored, user.Id).Error)
			require.NoError(t, db.First(&storedToken, token.Id).Error)
			assert.Equal(t, 750, stored.Quota)
			assert.Equal(t, 250, stored.UsedQuota)
			assert.Equal(t, 1, stored.RequestCount)
			assert.Equal(t, 350, storedToken.RemainQuota)
			assert.Equal(t, 300, storedToken.UsedQuota)

			second := dataNodeTestRequest(user, token, "matrix-2", 300)
			_, err = ReserveDataNodeQuota("node-a", second, nil)
			require.NoError(t, err)
			_, err = SettleDataNodeQuota("node-a", nodebilling.SettleRequest{RequestID: second.RequestID, ActualQuota: 500})
			require.NoError(t, err)
			require.NoError(t, db.First(&stored, user.Id).Error)
			require.NoError(t, db.First(&storedToken, token.Id).Error)
			assert.Equal(t, 250, stored.Quota)
			assert.Equal(t, 750, stored.UsedQuota)
			assert.Equal(t, 2, stored.RequestCount)
			assert.Equal(t, -150, storedToken.RemainQuota)
			assert.Equal(t, 800, storedToken.UsedQuota)

			var entries []DataNodeBillingEntry
			require.NoError(t, db.Order("id").Find(&entries).Error)
			require.Len(t, entries, 6)
			var ledgerSum int64
			for _, entry := range entries {
				ledgerSum += entry.DeltaQuota
			}
			assert.Equal(t, int64(-750), ledgerSum)
			assert.Equal(t, int64(250), entries[len(entries)-1].UserBalanceAfter)
			assert.Equal(t, int64(-150), entries[len(entries)-1].TokenBalanceAfter)
			var count int64
			require.NoError(t, db.Model(&DataNodeReservation{}).Count(&count).Error)
			assert.Equal(t, int64(3), count)

			// used_quota is usage statistics, not a balance: resetting it between
			// the hold and its outcome must not strand a refund or a release.
			resetToken := Token{
				UserId: user.Id, Key: "data-node-token-reset", Name: "data-node-token-reset", Status: common.TokenStatusEnabled,
				RemainQuota: 1000, UsedQuota: 50, ExpiredTime: -1,
			}
			require.NoError(t, db.Create(&resetToken).Error)
			settleAfterReset := dataNodeTestRequest(user, resetToken, "matrix-4", 100)
			_, err = ReserveDataNodeQuota("node-a", settleAfterReset, nil)
			require.NoError(t, err)
			require.NoError(t, db.Model(&Token{}).Where("id = ?", resetToken.Id).Update("used_quota", 0).Error)
			_, err = SettleDataNodeQuota("node-a", nodebilling.SettleRequest{RequestID: settleAfterReset.RequestID, ActualQuota: 40})
			require.NoError(t, err)
			storedToken = Token{}
			require.NoError(t, db.First(&storedToken, resetToken.Id).Error)
			assert.Equal(t, -60, storedToken.UsedQuota)
			releaseAfterReset := dataNodeTestRequest(user, resetToken, "matrix-5", 100)
			_, err = ReserveDataNodeQuota("node-a", releaseAfterReset, nil)
			require.NoError(t, err)
			require.NoError(t, db.Model(&Token{}).Where("id = ?", resetToken.Id).Update("used_quota", 0).Error)
			_, err = ReleaseDataNodeQuota("node-a", nodebilling.ReleaseRequest{RequestID: releaseAfterReset.RequestID, Reason: "not dispatched"})
			require.NoError(t, err)
			require.NoError(t, db.First(&stored, user.Id).Error)
			// GORM adds the destination's primary key as a condition, so the
			// struct must not still carry the first token's ID.
			storedToken = Token{}
			require.NoError(t, db.First(&storedToken, resetToken.Id).Error)
			assert.Equal(t, 210, stored.Quota)
			assert.Equal(t, 790, stored.UsedQuota)
			assert.Equal(t, 3, stored.RequestCount)
			assert.Equal(t, 960, storedToken.RemainQuota)
			assert.Equal(t, -100, storedToken.UsedQuota)

			// Token usage at the wallet cap before the hold: the refund lowers
			// it, and the overflow guard must check the direction SQL applies.
			cappedToken := Token{
				UserId: user.Id, Key: "data-node-token-capped", Name: "data-node-token-capped", Status: common.TokenStatusEnabled,
				RemainQuota: 1000, UsedQuota: int(common.MaxWalletQuota) - 100, ExpiredTime: -1,
			}
			require.NoError(t, db.Create(&cappedToken).Error)
			capped := dataNodeTestRequest(user, cappedToken, "matrix-6", 100)
			_, err = ReserveDataNodeQuota("node-a", capped, nil)
			require.NoError(t, err)
			_, err = SettleDataNodeQuota("node-a", nodebilling.SettleRequest{RequestID: capped.RequestID, ActualQuota: 40})
			require.NoError(t, err)
			require.NoError(t, db.First(&stored, user.Id).Error)
			storedToken = Token{}
			require.NoError(t, db.First(&storedToken, cappedToken.Id).Error)
			assert.Equal(t, 170, stored.Quota)
			assert.Equal(t, 830, stored.UsedQuota)
			assert.Equal(t, 4, stored.RequestCount)
			assert.Equal(t, 960, storedToken.RemainQuota)
			assert.Equal(t, int(common.MaxWalletQuota)-60, storedToken.UsedQuota)

			entries = nil
			require.NoError(t, db.Order("id").Find(&entries).Error)
			require.Len(t, entries, 12)
			ledgerSum = 0
			for _, entry := range entries {
				ledgerSum += entry.DeltaQuota
			}
			assert.Equal(t, int64(-830), ledgerSum)
			assert.Equal(t, int64(60), entries[len(entries)-1].DeltaQuota)
			assert.Equal(t, int64(170), entries[len(entries)-1].UserBalanceAfter)
			assert.Equal(t, int64(960), entries[len(entries)-1].TokenBalanceAfter)
			require.NoError(t, db.Model(&DataNodeReservation{}).Count(&count).Error)
			assert.Equal(t, int64(6), count)
		})
	}
}

// Admission reads shared Redis quota caches while they exist. Control plane
// writes must evict them rather than apply a non-idempotent increment, so an
// uncertain commit, replay, or stale refill can never add a delta twice.
func TestDataNodeBillingInvalidatesQuotaCaches(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	oldDB := DB
	DB = db
	t.Cleanup(func() {
		DB = oldDB
		require.NoError(t, sqlDB.Close())
	})
	redis := useUserCacheMiniRedis(t)
	user, token := dataNodeTestFixture(t, db)
	userKey, tokenKey := getUserCacheKey(user.Id), getTokenCacheKey(token.Key)
	hydrate := func() {
		t.Helper()
		var storedUser User
		var storedToken Token
		require.NoError(t, db.First(&storedUser, user.Id).Error)
		require.NoError(t, db.First(&storedToken, token.Id).Error)
		redis.FastForward(11 * time.Second)
		cache, err := GetUserCache(user.Id)
		require.NoError(t, err)
		assert.Equal(t, storedUser.Quota, cache.Quota)
		cachedToken, err := GetTokenByKey(token.Key, false)
		require.NoError(t, err)
		assert.Equal(t, storedToken.RemainQuota, cachedToken.RemainQuota)
		assert.Equal(t, storedToken.UsedQuota, cachedToken.UsedQuota)
		for _, key := range []string{userKey, tokenKey} {
			exists, err := common.RDB.Exists(context.Background(), key).Result()
			require.NoError(t, err)
			assert.Equal(t, int64(1), exists, "expected hydrated cache %s", key)
		}
	}
	assertEvicted := func() {
		t.Helper()
		for _, key := range []string{userKey, tokenKey} {
			exists, err := common.RDB.Exists(context.Background(), key).Result()
			require.NoError(t, err)
			assert.Zero(t, exists, "expected evicted cache %s", key)
		}
	}

	hydrate()
	first := dataNodeTestRequest(user, token, "cache-1", 300)
	reservation, err := ReserveDataNodeQuota("node-a", first, nil)
	require.NoError(t, err)
	assertEvicted()
	hydrate()
	// A successful retry returns the same hold without changing either cache.
	replay, err := ReserveDataNodeQuota("node-a", first, nil)
	require.NoError(t, err)
	assert.Equal(t, reservation.Id, replay.Id)
	assertEvicted()

	hydrate()
	settle := nodebilling.SettleRequest{RequestID: first.RequestID, ActualQuota: 250}
	_, err = SettleDataNodeQuota("node-a", settle)
	require.NoError(t, err)
	assertEvicted()
	hydrate()
	_, err = SettleDataNodeQuota("node-a", settle)
	require.NoError(t, err)
	assertEvicted()

	// Rejected state replays drop the hydrated cache; a failed hold commits
	// nothing, so its cached snapshot is still the database balance.
	hydrate()
	_, err = ReserveDataNodeQuota("node-a", first, nil)
	assert.ErrorIs(t, err, ErrDataNodeReservationInvalid)
	assertEvicted()
	hydrate()
	rejected := dataNodeTestRequest(user, token, "cache-rejected", 2000)
	_, err = ReserveDataNodeQuota("node-a", rejected, nil)
	assert.ErrorIs(t, err, ErrDataNodeQuotaInsufficient)

	hydrate()
	second := dataNodeTestRequest(user, token, "cache-2", 100)
	_, err = ReserveDataNodeQuota("node-a", second, nil)
	require.NoError(t, err)
	assertEvicted()
	hydrate()
	release := nodebilling.ReleaseRequest{RequestID: second.RequestID, Reason: "not dispatched"}
	_, err = ReleaseDataNodeQuota("node-a", release)
	require.NoError(t, err)
	assertEvicted()
	hydrate()
	_, err = ReleaseDataNodeQuota("node-a", release)
	require.NoError(t, err)
	assertEvicted()

	// Hydrating after eviction observes committed database balances, not deltas
	// applied to a previous snapshot.
	hydrate()
	var stored User
	var storedToken Token
	require.NoError(t, db.First(&stored, user.Id).Error)
	require.NoError(t, db.First(&storedToken, token.Id).Error)
	assert.Equal(t, 750, stored.Quota)
	assert.Equal(t, 250, stored.UsedQuota)
	assert.Equal(t, 350, storedToken.RemainQuota)
	assert.Equal(t, 300, storedToken.UsedQuota)
}

func TestDataNodeBillingConcurrentIdempotencyDatabaseMatrix(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			var dsn string
			var driver gorm.Dialector
			switch dialect {
			case "sqlite":
				driver = sqlite.Open(":memory:")
			case "mysql":
				dsn = strings.TrimSpace(os.Getenv("TEST_MYSQL_DSN"))
				if dsn == "" {
					t.Skip("TEST_MYSQL_DSN is not configured")
				}
				driver = mysql.Open(dsn)
			case "postgres":
				dsn = strings.TrimSpace(os.Getenv("TEST_POSTGRES_DSN"))
				if dsn == "" {
					t.Skip("TEST_POSTGRES_DSN is not configured")
				}
				driver = postgres.New(postgres.Config{DSN: dsn, PreferSimpleProtocol: true})
			}
			db := commercialMatrixDatabase(t, common.DatabaseType(dialect), dsn, driver)
			oldDB, oldLogDB := DB, LOG_DB
			oldMain, oldLog := common.MainDatabaseType(), common.LogDatabaseType()
			DB, LOG_DB = db, db
			common.SetDatabaseTypes(common.DatabaseType(dialect), common.DatabaseType(dialect))
			initCol()
			t.Cleanup(func() {
				DB, LOG_DB = oldDB, oldLogDB
				common.SetDatabaseTypes(oldMain, oldLog)
				initCol()
			})
			user, token := dataNodeTestFixture(t, db)
			channel := Channel{Name: "data-node-channel", Key: "channel-key"}
			require.NoError(t, db.Create(&channel).Error)
			req := dataNodeTestRequest(user, token, "concurrent-1", 300)

			runPair := func(fn func() (*DataNodeReservation, error)) []*DataNodeReservation {
				t.Helper()
				start := make(chan struct{})
				results := make([]*DataNodeReservation, 2)
				errs := make([]error, 2)
				var wg sync.WaitGroup
				for i := range 2 {
					wg.Add(1)
					go func(index int) {
						defer wg.Done()
						<-start
						results[index], errs[index] = fn()
					}(i)
				}
				close(start)
				wg.Wait()
				for i := range errs {
					require.NoError(t, errs[i], fmt.Sprintf("worker %d", i))
					require.NotNil(t, results[i])
				}
				return results
			}
			results := runPair(func() (*DataNodeReservation, error) { return ReserveDataNodeQuota("node-a", req, nil) })
			assert.Equal(t, results[0].Id, results[1].Id)
			var stored User
			var storedToken Token
			require.NoError(t, db.First(&stored, user.Id).Error)
			require.NoError(t, db.First(&storedToken, token.Id).Error)
			assert.Equal(t, 700, stored.Quota)
			assert.Equal(t, 300, storedToken.RemainQuota)
			assert.Equal(t, 350, storedToken.UsedQuota)
			var entries int64
			require.NoError(t, db.Model(&DataNodeBillingEntry{}).Count(&entries).Error)
			assert.Equal(t, int64(1), entries)

			settleReq := nodebilling.SettleRequest{RequestID: req.RequestID, ActualQuota: 250, ChannelID: channel.Id}
			settled := runPair(func() (*DataNodeReservation, error) { return SettleDataNodeQuota("node-a", settleReq) })
			assert.Equal(t, nodebilling.ReservationSettled, settled[0].Status)
			assert.Equal(t, nodebilling.ReservationSettled, settled[1].Status)
			require.NoError(t, db.First(&stored, user.Id).Error)
			require.NoError(t, db.First(&storedToken, token.Id).Error)
			assert.Equal(t, 750, stored.Quota)
			assert.Equal(t, 250, stored.UsedQuota)
			assert.Equal(t, 1, stored.RequestCount)
			assert.Equal(t, 350, storedToken.RemainQuota)
			assert.Equal(t, 300, storedToken.UsedQuota)
			require.NoError(t, db.Model(&DataNodeBillingEntry{}).Count(&entries).Error)
			assert.Equal(t, int64(2), entries)
			var storedChannel Channel
			require.NoError(t, db.First(&storedChannel, channel.Id).Error)
			assert.Equal(t, int64(250), storedChannel.UsedQuota)
			// Two local workers see the same committed remote settlement. Only one
			// can reserve 300 of the remaining 350 token units.
			holds := [2]LocalBilling{{ID: "local-a", UserID: user.Id, TokenID: token.Id}, {ID: "local-b", UserID: user.Id, TokenID: token.Id}}
			var workers sync.WaitGroup
			var failures [2]error
			for i := range holds {
				workers.Go(func() { _, failures[i] = holds[i].Reserve(300, true, true, 0) })
			}
			workers.Wait()
			winner := 0
			if failures[0] != nil {
				winner = 1
			}
			require.NoError(t, failures[winner])
			require.ErrorIs(t, failures[1-winner], ErrLocalTokenInsufficient)
			hold := holds[winner]
			stale := hold
			_, err := hold.Reserve(340, false, true, 0)
			require.NoError(t, err)
			_, err = stale.Close(0, true, nil)
			require.Error(t, err)
			stale = hold
			_, err = hold.Close(340, false, nil)
			require.NoError(t, err)
			_, err = stale.Close(0, true, nil)
			require.Error(t, err)
			require.NoError(t, db.First(&stored, user.Id).Error)
			require.NoError(t, db.First(&storedToken, token.Id).Error)
			assert.Equal(t, 410, stored.Quota)
			assert.Equal(t, 10, storedToken.RemainQuota)
			var events []BillingEvent
			require.NoError(t, db.Where("node_id = ?", "@local").Order("id").Find(&events).Error)
			require.Len(t, events, 3)
			assert.Equal(t, "settle", events[2].Kind)
			assert.Equal(t, int64(0), events[2].DeltaQuota)
			require.NotNil(t, events[2].ActualQuota)
			assert.Equal(t, int64(340), *events[2].ActualQuota)

		})
	}
}

// First holds of different users must not block one another. Their IDs share a
// time prefix, so on MySQL they all land in the same index gap.
func TestLocalBillingConcurrentFirstHoldsDatabaseMatrix(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			var dsn string
			var driver gorm.Dialector
			switch dialect {
			case "sqlite":
				driver = sqlite.Open(":memory:")
			case "mysql":
				dsn = strings.TrimSpace(os.Getenv("TEST_MYSQL_DSN"))
				if dsn == "" {
					t.Skip("TEST_MYSQL_DSN is not configured")
				}
				driver = mysql.Open(dsn)
			case "postgres":
				dsn = strings.TrimSpace(os.Getenv("TEST_POSTGRES_DSN"))
				if dsn == "" {
					t.Skip("TEST_POSTGRES_DSN is not configured")
				}
				driver = postgres.New(postgres.Config{DSN: dsn, PreferSimpleProtocol: true})
			}
			db := commercialMatrixDatabase(t, common.DatabaseType(dialect), dsn, driver)
			oldDB, oldLogDB := DB, LOG_DB
			oldMain, oldLog := common.MainDatabaseType(), common.LogDatabaseType()
			DB, LOG_DB = db, db
			common.SetDatabaseTypes(common.DatabaseType(dialect), common.DatabaseType(dialect))
			initCol()
			t.Cleanup(func() {
				DB, LOG_DB = oldDB, oldLogDB
				common.SetDatabaseTypes(oldMain, oldLog)
				initCol()
			})
			dataNodeTestFixture(t, db)

			const workers = 8
			holds := make([]LocalBilling, workers)
			for i := range holds {
				user := User{
					Username: fmt.Sprintf("local-user-%d", i), AffCode: fmt.Sprintf("local-aff-%d", i), Status: common.UserStatusEnabled,
					Group: "default", Quota: 1000, AuthVersion: 1,
				}
				require.NoError(t, db.Create(&user).Error)
				token := Token{
					UserId: user.Id, Key: fmt.Sprintf("local-token-%d", i), Name: "local-token", Status: common.TokenStatusEnabled,
					RemainQuota: 600, UsedQuota: 50, ExpiredTime: -1,
				}
				require.NoError(t, db.Create(&token).Error)
				holds[i] = LocalBilling{ID: nodebilling.NewRequestID(), UserID: user.Id, TokenID: token.Id}
			}
			failures := make([]error, workers)
			start := make(chan struct{})
			var wg sync.WaitGroup
			for i := range holds {
				wg.Go(func() {
					<-start
					_, failures[i] = holds[i].Reserve(300, true, true, 0)
				})
			}
			close(start)
			wg.Wait()
			for i, err := range failures {
				require.NoError(t, err, "worker %d", i)
			}
			for i := range holds {
				_, err := holds[i].Close(250, false, nil)
				require.NoError(t, err, "worker %d", i)
				var stored User
				require.NoError(t, db.First(&stored, holds[i].UserID).Error)
				assert.Equal(t, 750, stored.Quota, "worker %d", i)
			}
		})
	}
}

func TestLocalBillingSweepReleasesStaleHoldsDatabaseMatrix(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			var dsn string
			var driver gorm.Dialector
			switch dialect {
			case "sqlite":
				driver = sqlite.Open(":memory:")
			case "mysql":
				dsn = strings.TrimSpace(os.Getenv("TEST_MYSQL_DSN"))
				if dsn == "" {
					t.Skip("TEST_MYSQL_DSN is not configured")
				}
				driver = mysql.Open(dsn)
			case "postgres":
				dsn = strings.TrimSpace(os.Getenv("TEST_POSTGRES_DSN"))
				if dsn == "" {
					t.Skip("TEST_POSTGRES_DSN is not configured")
				}
				driver = postgres.New(postgres.Config{DSN: dsn, PreferSimpleProtocol: true})
			}
			db := commercialMatrixDatabase(t, common.DatabaseType(dialect), dsn, driver)
			oldDB, oldLogDB := DB, LOG_DB
			oldMain, oldLog := common.MainDatabaseType(), common.LogDatabaseType()
			DB, LOG_DB = db, db
			common.SetDatabaseTypes(common.DatabaseType(dialect), common.DatabaseType(dialect))
			initCol()
			t.Cleanup(func() {
				DB, LOG_DB = oldDB, oldLogDB
				common.SetDatabaseTypes(oldMain, oldLog)
				initCol()
			})
			user, token := dataNodeTestFixture(t, db)
			require.NoError(t, db.AutoMigrate(&SubscriptionPlan{}, &SubscriptionPreConsumeRecord{}))

			active := LocalBilling{ID: "sweep-active", UserID: user.Id, TokenID: token.Id}
			_, err := active.Reserve(300, true, true, 0)
			require.NoError(t, err)
			stale := LocalBilling{ID: "sweep-stale", UserID: user.Id, TokenID: token.Id}
			_, err = stale.Reserve(200, true, true, 0)
			require.NoError(t, err)
			_, err = active.Close(250, false, nil)
			require.NoError(t, err)

			now := common.GetTimestamp()
			sweeper := &LocalBillingSweeper{}
			released, err := sweeper.Sweep(now, 3600, 100)
			require.NoError(t, err)
			assert.Zero(t, released, "a fresh hold must stay open")
			var storedUser User
			var storedToken Token
			require.NoError(t, db.First(&storedUser, user.Id).Error)
			require.NoError(t, db.First(&storedToken, token.Id).Error)
			assert.Equal(t, 550, storedUser.Quota)
			assert.Equal(t, 150, storedToken.RemainQuota)

			released, err = sweeper.Sweep(now+3601, 3600, 100)
			require.NoError(t, err)
			assert.Equal(t, 1, released)
			require.NoError(t, db.First(&storedUser, user.Id).Error)
			require.NoError(t, db.First(&storedToken, token.Id).Error)
			assert.Equal(t, 750, storedUser.Quota)
			assert.Equal(t, 350, storedToken.RemainQuota)
			assert.Equal(t, 300, storedToken.UsedQuota)
			// Late settle after TTL expiration must still collect the actual charge
			// instead of granting free usage, and a duplicate settle must be rejected.
			_, err = stale.Close(250, false, nil)
			require.NoError(t, err)
			require.NoError(t, db.First(&storedUser, user.Id).Error)
			require.NoError(t, db.First(&storedToken, token.Id).Error)
			assert.Equal(t, 500, storedUser.Quota)
			assert.Equal(t, 100, storedToken.RemainQuota)
			assert.Equal(t, 550, storedToken.UsedQuota)
			_, err = stale.Close(250, false, nil)
			require.ErrorIs(t, err, ErrLocalBillingClosed)
			released, err = sweeper.Sweep(now+7200, 3600, 100)
			require.NoError(t, err)
			assert.Zero(t, released, "a released hold must not be refunded again")

			// Subscription holds return the subscription and token units too.
			plan := SubscriptionPlan{Id: 9811, Title: "Monthly", TotalAmount: 1000}
			require.NoError(t, db.Create(&plan).Error)
			subUser := User{Username: "sweep-sub-user", AffCode: "sweep-sub-aff", Status: common.UserStatusEnabled, Group: "default", Quota: 100, AuthVersion: 1}
			require.NoError(t, db.Create(&subUser).Error)
			subToken := Token{UserId: subUser.Id, Key: "sweep-sub-token", Name: "sweep-sub-token", Status: common.TokenStatusEnabled, RemainQuota: 600, UsedQuota: 50, ExpiredTime: -1}
			require.NoError(t, db.Create(&subToken).Error)
			sub := UserSubscription{UserId: subUser.Id, PlanId: plan.Id, Status: "active", EndTime: now + 3600, AmountTotal: 1000, AmountUsed: 800, AllowWalletOverflow: true}
			require.NoError(t, db.Create(&sub).Error)
			subHeld := LocalBilling{ID: "sweep-sub-hold", UserID: subUser.Id, TokenID: subToken.Id, Subscription: true}
			res, err := subHeld.Reserve(50, true, true, 0)
			require.NoError(t, err)
			assert.Equal(t, sub.Id, res.Pre.UserSubscriptionId)
			released, err = sweeper.Sweep(now+3601, 3600, 100)
			require.NoError(t, err)
			assert.Equal(t, 1, released)
			var storedSub UserSubscription
			require.NoError(t, db.First(&storedSub, sub.Id).Error)
			assert.Equal(t, int64(800), storedSub.AmountUsed)
			var subStoredToken Token
			require.NoError(t, db.First(&subStoredToken, subToken.Id).Error)
			assert.Equal(t, 600, subStoredToken.RemainQuota)
			assert.Equal(t, 50, subStoredToken.UsedQuota)
			var refunded []SubscriptionPreConsumeRecord
			require.NoError(t, db.Where("request_id = ? AND status = ?", subHeld.ID, "refunded").Find(&refunded).Error)
			assert.Len(t, refunded, 1)
		})
	}
}

func TestAdjustTaskQuotaDatabaseMatrix(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			var dsn string
			var driver gorm.Dialector
			switch dialect {
			case "sqlite":
				driver = sqlite.Open(":memory:")
			case "mysql":
				dsn = strings.TrimSpace(os.Getenv("TEST_MYSQL_DSN"))
				if dsn == "" {
					t.Skip("TEST_MYSQL_DSN is not configured")
				}
				driver = mysql.Open(dsn)
			case "postgres":
				dsn = strings.TrimSpace(os.Getenv("TEST_POSTGRES_DSN"))
				if dsn == "" {
					t.Skip("TEST_POSTGRES_DSN is not configured")
				}
				driver = postgres.New(postgres.Config{DSN: dsn, PreferSimpleProtocol: true})
			}
			db := commercialMatrixDatabase(t, common.DatabaseType(dialect), dsn, driver)
			oldDB, oldLogDB := DB, LOG_DB
			oldMain, oldLog := common.MainDatabaseType(), common.LogDatabaseType()
			DB, LOG_DB = db, db
			common.SetDatabaseTypes(common.DatabaseType(dialect), common.DatabaseType(dialect))
			initCol()
			oldLogEnabled := common.LogConsumeEnabled
			common.LogConsumeEnabled = true
			t.Cleanup(func() {
				common.LogConsumeEnabled = oldLogEnabled
				DB, LOG_DB = oldDB, oldLogDB
				common.SetDatabaseTypes(oldMain, oldLog)
				initCol()
			})
			_, _ = dataNodeTestFixture(t, db)
			require.NoError(t, db.AutoMigrate(&Task{}))

			user := User{Username: "task-adjust-user", AffCode: "task-adjust-aff", Status: common.UserStatusEnabled, Group: "default", Quota: 1000, UsedQuota: 500, AuthVersion: 1}
			require.NoError(t, db.Create(&user).Error)
			token := Token{UserId: user.Id, Key: "task-adjust-token", Name: "task-adjust-token", Status: common.TokenStatusEnabled, RemainQuota: 300, UsedQuota: 200, ExpiredTime: -1}
			require.NoError(t, db.Create(&token).Error)
			channel := Channel{Name: "task-adjust-channel", Key: "task-adjust-channel-key", UsedQuota: 500}
			require.NoError(t, db.Create(&channel).Error)
			// A task submitted on a data node is settled in the control-plane
			// wallet; its source must not be rejected as unknown.
			task := Task{TaskID: "data-node-task", UserId: user.Id, ChannelId: channel.Id, Quota: 100,
				PrivateData: TaskPrivateData{BillingSource: "data_node", TokenId: token.Id}}
			require.NoError(t, db.Create(&task).Error)

			params := func() RecordTaskBillingLogParams {
				return RecordTaskBillingLogParams{ModelName: "test-model", Group: "default", Other: NewLogOther()}
			}
			require.NoError(t, AdjustTaskQuota(&task, 60, params()))
			var storedUser User
			var storedToken Token
			var storedChannel Channel
			var storedTask Task
			require.NoError(t, db.First(&storedUser, user.Id).Error)
			require.NoError(t, db.First(&storedToken, token.Id).Error)
			require.NoError(t, db.First(&storedChannel, channel.Id).Error)
			require.NoError(t, db.First(&storedTask, task.ID).Error)
			assert.Equal(t, 1040, storedUser.Quota)
			assert.Equal(t, 460, storedUser.UsedQuota)
			assert.Equal(t, 340, storedToken.RemainQuota)
			assert.Equal(t, 160, storedToken.UsedQuota)
			assert.Equal(t, int64(460), storedChannel.UsedQuota)
			assert.Equal(t, 60, storedTask.Quota)
			var settled BillingEvent
			require.NoError(t, db.Where("node_id = ? AND request_id = ? AND kind = ?", "@task", fmt.Sprint(task.ID), "settle").First(&settled).Error)
			assert.Equal(t, int64(100), settled.HeldQuota)
			assert.Equal(t, int64(60), *settled.ActualQuota)
			assert.Equal(t, int64(40), settled.DeltaQuota)
			assert.Equal(t, int64(1040), settled.UserBalanceAfter)

			require.NoError(t, AdjustTaskQuota(&task, 0, params()))
			require.NoError(t, db.First(&storedUser, user.Id).Error)
			require.NoError(t, db.First(&storedToken, token.Id).Error)
			require.NoError(t, db.First(&storedChannel, channel.Id).Error)
			require.NoError(t, db.First(&storedTask, task.ID).Error)
			assert.Equal(t, 1100, storedUser.Quota)
			assert.Equal(t, 400, storedUser.UsedQuota)
			assert.Equal(t, 400, storedToken.RemainQuota)
			assert.Equal(t, 100, storedToken.UsedQuota)
			assert.Equal(t, int64(400), storedChannel.UsedQuota)
			assert.Zero(t, storedTask.Quota)
			var refunded BillingEvent
			require.NoError(t, db.Where("node_id = ? AND request_id = ? AND kind = ?", "@task", fmt.Sprint(task.ID), "refund").First(&refunded).Error)
			assert.Equal(t, int64(60), refunded.DeltaQuota)
		})
	}
}

func TestDataNodeConsumeLogIdempotencyAcrossNodes(t *testing.T) {
	mainDB, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	logDB, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	oldDB, oldLogDB := DB, LOG_DB
	oldMain, oldLog := common.MainDatabaseType(), common.LogDatabaseType()
	DB, LOG_DB = mainDB, logDB
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	initCol()
	t.Cleanup(func() {
		DB, LOG_DB = oldDB, oldLogDB
		common.SetDatabaseTypes(oldMain, oldLog)
		initCol()
		for _, db := range []*gorm.DB{mainDB, logDB} {
			conn, connErr := db.DB()
			require.NoError(t, connErr)
			require.NoError(t, conn.Close())
		}
	})
	user, token := dataNodeTestFixture(t, mainDB)
	require.NoError(t, logDB.Create(&Log{
		UserId: 999, Type: LogTypeError, RequestId: "shared-request", Content: "existing error",
	}).Error)

	settled := func(nodeID, requestID string, actual int64) *DataNodeReservation {
		t.Helper()
		req := dataNodeTestRequest(user, token, requestID, actual)
		_, err := ReserveDataNodeQuota(nodeID, req, nil)
		require.NoError(t, err)
		reservation, err := SettleDataNodeQuota(nodeID, nodebilling.SettleRequest{RequestID: requestID, ActualQuota: actual})
		require.NoError(t, err)
		return reservation
	}
	first := settled("node-a", "receipt-node-a", 250)
	log := &nodebilling.ConsumeLog{
		Username: "payload-user", CreatedAt: 1_800_000_000, Content: "first", TokenName: "payload-token",
		ModelName: "gpt-4o-mini", PromptTokens: 12, CompletionTokens: 7, ChannelId: 3, Group: "default",
		Ip: "203.0.113.9", RequestId: "shared-request", UpstreamRequestId: "upstream-9", Other: `{"a":1}`,
	}
	require.NoError(t, RecordDataNodeConsumeLog(first, log))
	require.NoError(t, RecordDataNodeConsumeLog(first, log))
	// A repeated settlement carrying a different log must not change the
	// stored log or create a second receipt for the reservation.
	different := *log
	different.Content, different.PromptTokens, different.RequestId = "changed", 999, "other-request"
	different.Ip = "198.51.100.20"
	require.NoError(t, RecordDataNodeConsumeLog(first, &different))

	otherNode := settled("node-b", "receipt-node-b", 250)
	require.NoError(t, RecordDataNodeConsumeLog(otherNode, log))
	var consumeRows []Log
	require.NoError(t, logDB.Where("type = ? AND request_id = ?", LogTypeConsume, "shared-request").Order("id").Find(&consumeRows).Error)
	require.Len(t, consumeRows, 2)
	for _, row := range consumeRows {
		assert.Equal(t, "first", row.Content)
		assert.Equal(t, 12, row.PromptTokens)
		assert.Equal(t, 250, row.Quota)
		assert.Equal(t, user.Id, row.UserId)
		assert.Equal(t, token.Id, row.TokenId)
		assert.Equal(t, "", row.Ip)
		assert.Equal(t, "shared-request", row.RequestId)
		assert.Equal(t, "upstream-9", row.UpstreamRequestId)
		assert.Equal(t, `{"a":1}`, row.Other)
	}
	var receiptCount int64
	require.NoError(t, logDB.Model(&DataNodeLogReceipt{}).Count(&receiptCount).Error)
	assert.Equal(t, int64(2), receiptCount)

	// Missing relay request IDs fall back to the reservation ID, and an
	// enabled user setting permits the IP from the supplied log.
	require.NoError(t, mainDB.Model(&User{}).Where("id = ?", user.Id).Update("setting", `{"record_ip_log":true}`).Error)
	withIP := settled("node-c", "receipt-c", 80)
	ipLog := *log
	ipLog.RequestId, ipLog.Ip = "", "198.51.100.7"
	require.NoError(t, RecordDataNodeConsumeLog(withIP, &ipLog))
	var ipRow Log
	require.NoError(t, logDB.Where("user_id = ? AND request_id = ?", user.Id, "receipt-c").First(&ipRow).Error)
	assert.Equal(t, "198.51.100.7", ipRow.Ip)
	assert.Equal(t, "receipt-c", ipRow.RequestId)

	// Consume logging disabled writes neither a log nor a credential.
	oldConsume := common.LogConsumeEnabled
	common.LogConsumeEnabled = false
	t.Cleanup(func() { common.LogConsumeEnabled = oldConsume })
	disabled := settled("node-d", "receipt-disabled", 10)
	require.NoError(t, RecordDataNodeConsumeLog(disabled, log))
	var disabledLogs, disabledReceipts int64
	require.NoError(t, logDB.Model(&Log{}).Where("user_id = ? AND request_id = ?", user.Id, "shared-request").Count(&disabledLogs).Error)
	assert.Equal(t, int64(2), disabledLogs)
	require.NoError(t, logDB.Model(&DataNodeLogReceipt{}).Count(&disabledReceipts).Error)
	assert.Equal(t, int64(3), disabledReceipts)
	common.LogConsumeEnabled = true

	// The log and its credential roll back together; a retry then stores both.
	failed := settled("node-e", "receipt-failed", 10)
	fail := true
	callbackName := "test:fail_data_node_log_insert"
	require.NoError(t, logDB.Callback().Create().Before("gorm:create").Register(callbackName, func(tx *gorm.DB) {
		if fail && tx.Statement.Table == "logs" {
			_ = tx.AddError(errors.New("log insert failed"))
		}
	}))
	t.Cleanup(func() { _ = logDB.Callback().Create().Remove(callbackName) })
	failureLog := *log
	failureLog.RequestId = "failed-log"
	require.ErrorContains(t, RecordDataNodeConsumeLog(failed, &failureLog), "log insert failed")
	var beforeRetry int64
	require.NoError(t, logDB.Model(&DataNodeLogReceipt{}).Where("node_id = ? AND request_id = ?", "node-e", failed.RequestID).Count(&beforeRetry).Error)
	assert.Zero(t, beforeRetry)
	require.NoError(t, logDB.Model(&Log{}).Where("request_id = ?", "failed-log").Count(&beforeRetry).Error)
	assert.Zero(t, beforeRetry)
	fail = false
	require.NoError(t, RecordDataNodeConsumeLog(failed, &failureLog))
	require.NoError(t, RecordDataNodeConsumeLog(failed, &failureLog))
	require.NoError(t, logDB.Model(&Log{}).Where("request_id = ?", "failed-log").Count(&beforeRetry).Error)
	assert.Equal(t, int64(1), beforeRetry)
}

func TestDataNodeChannelUsageSettlement(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	oldDB, oldLogDB := DB, LOG_DB
	DB, LOG_DB = db, db
	t.Cleanup(func() {
		DB, LOG_DB = oldDB, oldLogDB
		require.NoError(t, sqlDB.Close())
	})
	user, token := dataNodeTestFixture(t, db)
	firstChannel := Channel{Name: "first", Key: "first-key", UsedQuota: 10}
	secondChannel := Channel{Name: "second", Key: "second-key"}
	fullChannel := Channel{Name: "full", Key: "full-key", UsedQuota: int64(common.MaxWalletQuota) - 10}
	for _, channel := range []*Channel{&firstChannel, &secondChannel, &fullChannel} {
		require.NoError(t, db.Create(channel).Error)
	}
	settle := func(requestID, nodeID string, estimated, actual int64, channelID int) (*DataNodeReservation, error) {
		t.Helper()
		_, err := ReserveDataNodeQuota(nodeID, dataNodeTestRequest(user, token, requestID, estimated), nil)
		require.NoError(t, err)
		return SettleDataNodeQuota(nodeID, nodebilling.SettleRequest{
			RequestID: requestID, ActualQuota: actual, ChannelID: channelID,
		})
	}
	_, err = settle("channel-1", "node-a", 300, 250, firstChannel.Id)
	require.NoError(t, err)
	var stored Channel
	require.NoError(t, db.First(&stored, firstChannel.Id).Error)
	assert.Equal(t, int64(260), stored.UsedQuota)

	// A replay with another channel does not move that channel or count twice.
	_, err = SettleDataNodeQuota("node-a", nodebilling.SettleRequest{
		RequestID: "channel-1", ActualQuota: 250, ChannelID: secondChannel.Id,
	})
	require.NoError(t, err)
	require.NoError(t, db.First(&stored, firstChannel.Id).Error)
	assert.Equal(t, int64(260), stored.UsedQuota)
	stored = Channel{}
	require.NoError(t, db.First(&stored, secondChannel.Id).Error)
	assert.Zero(t, stored.UsedQuota)

	// Legacy settlements without a channel still apply to the wallet only.
	_, err = settle("channel-legacy", "node-a", 100, 60, 0)
	require.NoError(t, err)
	stored = Channel{}
	require.NoError(t, db.First(&stored, firstChannel.Id).Error)
	assert.Equal(t, int64(260), stored.UsedQuota)

	// Removing a channel must not strand a valid user settlement.
	_, err = ReserveDataNodeQuota("node-a", dataNodeTestRequest(user, token, "channel-removed", 100), nil)
	require.NoError(t, err)
	require.NoError(t, db.Delete(&Channel{}, secondChannel.Id).Error)
	removed, err := SettleDataNodeQuota("node-a", nodebilling.SettleRequest{
		RequestID: "channel-removed", ActualQuota: 80, ChannelID: secondChannel.Id,
	})
	require.NoError(t, err)
	assert.Equal(t, nodebilling.ReservationSettled, removed.Status)

	// A channel overflow rolls back the entire first settlement.
	_, err = ReserveDataNodeQuota("node-a", dataNodeTestRequest(user, token, "channel-overflow", 50), nil)
	require.NoError(t, err)
	var beforeUser User
	var beforeToken Token
	require.NoError(t, db.First(&beforeUser, user.Id).Error)
	require.NoError(t, db.First(&beforeToken, token.Id).Error)
	_, err = SettleDataNodeQuota("node-a", nodebilling.SettleRequest{
		RequestID: "channel-overflow", ActualQuota: 100, ChannelID: fullChannel.Id,
	})
	require.ErrorIs(t, err, ErrDataNodeQuotaOverflow)
	stored = Channel{}
	require.NoError(t, db.First(&stored, fullChannel.Id).Error)
	assert.Equal(t, int64(common.MaxWalletQuota)-10, stored.UsedQuota)
	var afterUser User
	var afterToken Token
	var reservation DataNodeReservation
	require.NoError(t, db.First(&afterUser, user.Id).Error)
	require.NoError(t, db.First(&afterToken, token.Id).Error)
	require.NoError(t, db.Where("node_id = ? AND request_id = ?", "node-a", "channel-overflow").First(&reservation).Error)
	assert.Equal(t, nodebilling.ReservationReserved, reservation.Status)
	assert.Equal(t, beforeUser.Quota, afterUser.Quota)
	assert.Equal(t, beforeUser.UsedQuota, afterUser.UsedQuota)
	assert.Equal(t, beforeToken.RemainQuota, afterToken.RemainQuota)
	assert.Equal(t, beforeToken.UsedQuota, afterToken.UsedQuota)
	var settleEntries int64
	require.NoError(t, db.Model(&DataNodeBillingEntry{}).Where("request_id = ? AND kind = ?", "channel-overflow", "settle").Count(&settleEntries).Error)
	assert.Zero(t, settleEntries)

	// Zero-quota usage still settles and needs no channel update.
	_, err = ReserveDataNodeQuota("node-a", dataNodeTestRequest(user, token, "channel-zero", 50), nil)
	require.NoError(t, err)
	zero, err := SettleDataNodeQuota("node-a", nodebilling.SettleRequest{
		RequestID: "channel-zero", ActualQuota: 0, ChannelID: firstChannel.Id,
	})
	require.NoError(t, err)
	assert.Equal(t, nodebilling.ReservationSettled, zero.Status)
	stored = Channel{}
	require.NoError(t, db.First(&stored, firstChannel.Id).Error)
	assert.Equal(t, int64(260), stored.UsedQuota)
}

func TestDataNodeProofAdmissionDatabaseMatrix(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			var dsn string
			var driver gorm.Dialector
			switch dialect {
			case "sqlite":
				driver = sqlite.Open(":memory:")
			case "mysql":
				dsn = strings.TrimSpace(os.Getenv("TEST_MYSQL_DSN"))
				if dsn == "" {
					t.Skip("TEST_MYSQL_DSN is not configured")
				}
				driver = mysql.Open(dsn)
			case "postgres":
				dsn = strings.TrimSpace(os.Getenv("TEST_POSTGRES_DSN"))
				if dsn == "" {
					t.Skip("TEST_POSTGRES_DSN is not configured")
				}
				driver = postgres.New(postgres.Config{DSN: dsn, PreferSimpleProtocol: true})
			}
			db := commercialMatrixDatabase(t, common.DatabaseType(dialect), dsn, driver)
			oldDB, oldLogDB := DB, LOG_DB
			oldMain, oldLog := common.MainDatabaseType(), common.LogDatabaseType()
			DB, LOG_DB = db, db
			common.SetDatabaseTypes(common.DatabaseType(dialect), common.DatabaseType(dialect))
			initCol()
			t.Cleanup(func() {
				DB, LOG_DB = oldDB, oldLogDB
				common.SetDatabaseTypes(oldMain, oldLog)
				initCol()
			})
			user, token := dataNodeTestFixture(t, db)
			withProof := func(requestID string, estimated int64) nodebilling.ReserveRequest {
				req := dataNodeTestRequest(user, token, requestID, estimated)
				req.TokenProof = req.Proof(token.Key)
				return req
			}
			readBalance := func() (int64, int64, int, int) {
				t.Helper()
				var storedUser User
				var storedToken Token
				require.NoError(t, db.First(&storedUser, user.Id).Error)
				require.NoError(t, db.First(&storedToken, token.Id).Error)
				return int64(storedUser.Quota), int64(storedToken.RemainQuota), storedToken.UsedQuota, storedUser.RequestCount
			}
			now := common.GetTimestamp()

			preferenceOnly := withProof("admission-subscription-only", 20)
			require.NoError(t, db.Model(&User{}).Where("id = ?", user.Id).Update("setting", `{"billing_preference":" subscription_only "}`).Error)
			_, err := ReserveDataNodeQuota("node-a", preferenceOnly, nil)
			assert.ErrorIs(t, err, ErrDataNodeSubscriptionUnsupported)
			active := UserSubscription{UserId: user.Id, Status: "active", EndTime: now + 3600}
			require.NoError(t, db.Create(&active).Error)
			require.NoError(t, db.Model(&User{}).Where("id = ?", user.Id).Update("setting", `{"billing_preference":"wallet_first"}`).Error)
			_, err = ReserveDataNodeQuota("node-a", preferenceOnly, nil)
			assert.ErrorIs(t, err, ErrDataNodeSubscriptionUnsupported)
			var reservationCount int64
			require.NoError(t, db.Model(&DataNodeReservation{}).Where("user_id = ?", user.Id).Count(&reservationCount).Error)
			assert.Zero(t, reservationCount)

			// Expired subscriptions and legacy requests without proof keep
			// their existing wallet behavior.
			require.NoError(t, db.Model(&UserSubscription{}).Where("id = ?", active.Id).Update("end_time", now-1).Error)
			accepted, err := ReserveDataNodeQuota("node-a", preferenceOnly, nil)
			require.NoError(t, err)
			assert.Equal(t, nodebilling.ReservationReserved, accepted.Status)
			_, err = ReleaseDataNodeQuota("node-a", nodebilling.ReleaseRequest{RequestID: preferenceOnly.RequestID, Reason: "test cleanup"})
			require.NoError(t, err)
			require.NoError(t, db.Model(&User{}).Where("id = ?", user.Id).Update("setting", `{"billing_preference":"subscription_only"}`).Error)
			legacy := dataNodeTestRequest(user, token, "admission-legacy", 10)
			_, err = ReserveDataNodeQuota("node-a", legacy, nil)
			require.NoError(t, err)
			_, err = ReleaseDataNodeQuota("node-a", nodebilling.ReleaseRequest{RequestID: legacy.RequestID, Reason: "test cleanup"})
			require.NoError(t, err)
			require.NoError(t, db.Model(&User{}).Where("id = ?", user.Id).Update("setting", `{"billing_preference":"wallet_first"}`).Error)
			require.NoError(t, db.Model(&DataNodeReservation{}).Where("user_id = ?", user.Id).Update("created_at", now-3600).Error)

			openHold := withProof("admission-open-1", 10)
			openHold.MaxOpenHolds = 1
			_, err = ReserveDataNodeQuota("node-a", openHold, nil)
			require.NoError(t, err)
			blockedOpen := withProof("admission-open-2", 10)
			blockedOpen.MaxOpenHolds = 1
			beforeQuota, beforeRemain, beforeUsed, beforeRequests := readBalance()
			_, err = ReserveDataNodeQuota("node-b", blockedOpen, nil)
			assert.ErrorIs(t, err, ErrDataNodeRateLimited)
			afterQuota, afterRemain, afterUsed, afterRequests := readBalance()
			assert.Equal(t, beforeQuota, afterQuota)
			assert.Equal(t, beforeRemain, afterRemain)
			assert.Equal(t, beforeUsed, afterUsed)
			assert.Equal(t, beforeRequests, afterRequests)
			// Retrying an existing hold is a replay, not a new open hold.
			_, err = ReserveDataNodeQuota("node-a", openHold, nil)
			require.NoError(t, err)
			_, err = ReleaseDataNodeQuota("node-a", nodebilling.ReleaseRequest{RequestID: openHold.RequestID, Reason: "free slot"})
			require.NoError(t, err)
			nextOpen := withProof("admission-open-3", 10)
			nextOpen.MaxOpenHolds = 1
			_, err = ReserveDataNodeQuota("node-b", nextOpen, nil)
			require.NoError(t, err)
			_, err = ReleaseDataNodeQuota("node-b", nodebilling.ReleaseRequest{RequestID: nextOpen.RequestID, Reason: "free slot"})
			require.NoError(t, err)

			require.NoError(t, db.Model(&DataNodeReservation{}).Where("user_id = ?", user.Id).Update("created_at", now-3600).Error)
			var firstMinute nodebilling.ReserveRequest
			for i := range 2 {
				req := withProof(fmt.Sprintf("admission-minute-%d", i+1), 10)
				req.MaxRequestsPerMinute = 2
				if i == 0 {
					firstMinute = req
				}
				_, err = ReserveDataNodeQuota("node-a", req, nil)
				require.NoError(t, err)
			}
			// Closed reservations still count toward the per-user minute limit.
			_, err = ReleaseDataNodeQuota("node-a", nodebilling.ReleaseRequest{RequestID: firstMinute.RequestID, Reason: "still counted"})
			require.NoError(t, err)
			blockedMinute := withProof("admission-minute-3", 10)
			blockedMinute.MaxRequestsPerMinute = 2
			beforeQuota, beforeRemain, beforeUsed, beforeRequests = readBalance()
			_, err = ReserveDataNodeQuota("node-b", blockedMinute, nil)
			assert.ErrorIs(t, err, ErrDataNodeRateLimited)
			afterQuota, afterRemain, afterUsed, afterRequests = readBalance()
			assert.Equal(t, beforeQuota, afterQuota)
			assert.Equal(t, beforeRemain, afterRemain)
			assert.Equal(t, beforeUsed, afterUsed)
			assert.Equal(t, beforeRequests, afterRequests)
			require.NoError(t, db.Model(&DataNodeReservation{}).Where("user_id = ?", user.Id).Update("created_at", now-3600).Error)
			_, err = ReserveDataNodeQuota("node-a", blockedMinute, nil)
			require.NoError(t, err)
		})
	}
}

func TestDataNodeSweepExpiredReservationsDatabaseMatrix(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			var dsn string
			var driver gorm.Dialector
			switch dialect {
			case "sqlite":
				driver = sqlite.Open(":memory:")
			case "mysql":
				dsn = strings.TrimSpace(os.Getenv("TEST_MYSQL_DSN"))
				if dsn == "" {
					t.Skip("TEST_MYSQL_DSN is not configured")
				}
				driver = mysql.Open(dsn)
			case "postgres":
				dsn = strings.TrimSpace(os.Getenv("TEST_POSTGRES_DSN"))
				if dsn == "" {
					t.Skip("TEST_POSTGRES_DSN is not configured")
				}
				driver = postgres.New(postgres.Config{DSN: dsn, PreferSimpleProtocol: true})
			}
			db := commercialMatrixDatabase(t, common.DatabaseType(dialect), dsn, driver)
			oldDB, oldLogDB := DB, LOG_DB
			oldMain, oldLog := common.MainDatabaseType(), common.LogDatabaseType()
			DB, LOG_DB = db, db
			common.SetDatabaseTypes(common.DatabaseType(dialect), common.DatabaseType(dialect))
			initCol()
			t.Cleanup(func() {
				DB, LOG_DB = oldDB, oldLogDB
				common.SetDatabaseTypes(oldMain, oldLog)
				initCol()
			})
			user, token := dataNodeTestFixture(t, db)
			now := common.GetTimestamp()
			expired := dataNodeTestRequest(user, token, "sweep-1", 200)
			_, err := ReserveDataNodeQuota("node-a", expired, nil)
			require.NoError(t, err)
			settledReq := dataNodeTestRequest(user, token, "sweep-2", 100)
			_, err = ReserveDataNodeQuota("node-a", settledReq, nil)
			require.NoError(t, err)
			_, err = SettleDataNodeQuota("node-a", nodebilling.SettleRequest{RequestID: settledReq.RequestID, ActualQuota: 50})
			require.NoError(t, err)
			require.NoError(t, db.Model(&DataNodeReservation{}).
				Where("request_id IN ?", []string{"sweep-1", "sweep-2"}).
				Update("created_at", now-1000).Error)

			released, err := SweepExpiredDataNodeReservations(now, 600, 100)
			require.NoError(t, err)
			assert.Equal(t, 1, released)
			var stored DataNodeReservation
			require.NoError(t, db.Where("request_id = ?", "sweep-1").First(&stored).Error)
			assert.Equal(t, nodebilling.ReservationReleased, stored.Status)
			assert.Equal(t, "expired without settlement", stored.ReleaseReason)
			stored = DataNodeReservation{}
			require.NoError(t, db.Where("request_id = ?", "sweep-2").First(&stored).Error)
			assert.Equal(t, nodebilling.ReservationSettled, stored.Status)

			fresh := dataNodeTestRequest(user, token, "sweep-3", 100)
			_, err = ReserveDataNodeQuota("node-a", fresh, nil)
			require.NoError(t, err)
			released, err = SweepExpiredDataNodeReservations(now, 600, 100)
			require.NoError(t, err)
			assert.Zero(t, released)

			var storedUser User
			var storedToken Token
			require.NoError(t, db.First(&storedUser, user.Id).Error)
			require.NoError(t, db.First(&storedToken, token.Id).Error)
			assert.Equal(t, 850, storedUser.Quota)
			assert.Equal(t, 50, storedUser.UsedQuota)
			assert.Equal(t, 1, storedUser.RequestCount)
			assert.Equal(t, 450, storedToken.RemainQuota)
			assert.Equal(t, 200, storedToken.UsedQuota)

			// Late settlement for a sweeper-expired reservation collects the full
			// actual charge once connectivity returns (net delta = -actual).
			lateSettled, err := SettleDataNodeQuotaWithResult("node-a", nodebilling.SettleRequest{RequestID: "sweep-1", ActualQuota: 120})
			require.NoError(t, err)
			assert.Equal(t, nodebilling.ReservationSettled, lateSettled.Reservation.Status)
			assert.EqualValues(t, 950, lateSettled.UserBalanceBefore)
			assert.EqualValues(t, 830, lateSettled.UserBalanceAfter)
			require.NoError(t, db.First(&storedUser, user.Id).Error)
			require.NoError(t, db.First(&storedToken, token.Id).Error)
			assert.Equal(t, 730, storedUser.Quota)
			assert.Equal(t, 170, storedUser.UsedQuota)
			assert.Equal(t, 2, storedUser.RequestCount)
			assert.Equal(t, 330, storedToken.RemainQuota)
			assert.Equal(t, 320, storedToken.UsedQuota)

			// External callers cannot spoof the sweeper's expiration release reason.
			_, err = ReleaseDataNodeQuota("node-a", nodebilling.ReleaseRequest{RequestID: "sweep-3", Reason: nodebilling.ExpiredReleaseReason})
			assert.Error(t, err)

			// Cursor pagination skips expired rows whose user was hard-deleted.
			ghostUser := User{Username: "ghost-sweep", AffCode: "ghost-aff", Status: common.UserStatusEnabled, Group: "default", Quota: 500, AuthVersion: 1}
			require.NoError(t, db.Create(&ghostUser).Error)
			ghostToken := Token{UserId: ghostUser.Id, Key: "ghost-token-key", Status: common.TokenStatusEnabled, RemainQuota: 500, ExpiredTime: -1}
			require.NoError(t, db.Create(&ghostToken).Error)
			_, err = ReserveDataNodeQuota("node-a", dataNodeTestRequest(ghostUser, ghostToken, "sweep-ghost", 50), nil)
			require.NoError(t, err)
			_, err = ReserveDataNodeQuota("node-a", dataNodeTestRequest(user, token, "sweep-after-ghost", 40), nil)
			require.NoError(t, err)
			require.NoError(t, db.Unscoped().Delete(&User{}, ghostUser.Id).Error)
			require.NoError(t, db.Model(&DataNodeReservation{}).
				Where("request_id IN ?", []string{"sweep-ghost", "sweep-after-ghost"}).
				Update("created_at", now-1000).Error)
			var sweeper DataNodeReservationSweeper
			released, err = sweeper.sweep(now, 600, 1, 1)
			require.NoError(t, err)
			assert.Zero(t, released)
			released, err = sweeper.sweep(now, 600, 1, 1)
			require.NoError(t, err)
			assert.Equal(t, 1, released)
			stored = DataNodeReservation{}
			require.NoError(t, db.Where("request_id = ?", "sweep-after-ghost").First(&stored).Error)
			assert.Equal(t, nodebilling.ReservationReleased, stored.Status)

			// A zero-delta settlement still crosses the 800-unit threshold.
			outcome, err := SettleDataNodeQuotaWithResult("node-a", nodebilling.SettleRequest{RequestID: fresh.RequestID, ActualQuota: 100})
			require.NoError(t, err)
			assert.EqualValues(t, 830, outcome.UserBalanceBefore)
			assert.EqualValues(t, 730, outcome.UserBalanceAfter)
		})
	}
}
