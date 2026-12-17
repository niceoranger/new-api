package model

import (
	"errors"
	"math"
	"os"
	"strings"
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

func TestSubscriptionTransactionDatabaseMatrix(t *testing.T) {
	for _, engine := range []common.DatabaseType{common.DatabaseTypeSQLite, common.DatabaseTypeMySQL, common.DatabaseTypePostgreSQL} {
		t.Run(string(engine), func(t *testing.T) {
			var dsn string
			var driver gorm.Dialector
			versionQuery := "SELECT version()"
			switch engine {
			case common.DatabaseTypeSQLite:
				driver = sqlite.Open(":memory:")
				versionQuery = "SELECT sqlite_version()"
			case common.DatabaseTypeMySQL:
				dsn = os.Getenv("TEST_MYSQL_DSN")
				if dsn == "" {
					t.Skip("TEST_MYSQL_DSN is not configured")
				}
				driver = mysql.Open(dsn)
			case common.DatabaseTypePostgreSQL:
				dsn = os.Getenv("TEST_POSTGRES_DSN")
				if dsn == "" {
					t.Skip("TEST_POSTGRES_DSN is not configured")
				}
				driver = postgres.Open(dsn)
			}
			db := commercialMatrixDatabase(t, engine, dsn, driver)
			previousDB, previousLogDB, mainType, logType := DB, LOG_DB, common.MainDatabaseType(), common.LogDatabaseType()
			DB, LOG_DB = db, db
			common.SetDatabaseTypes(engine, engine)
			initCol()
			t.Cleanup(func() {
				DB, LOG_DB = previousDB, previousLogDB
				common.SetDatabaseTypes(mainType, logType)
				initCol()
			})
			var version string
			require.NoError(t, db.Raw(versionQuery).Scan(&version).Error)
			t.Log(version)
			require.NoError(t, db.AutoMigrate(&User{}, &SubscriptionPlan{}, &UserSubscription{}, &SubscriptionPreConsumeRecord{}, &SubscriptionOrder{}, &Log{}))
			user := User{Username: "subscriber", Quota: 100}
			require.NoError(t, db.Create(&user).Error)
			plan := SubscriptionPlan{Id: 9712, Title: "Monthly", TotalAmount: 100}
			seedSubscriptionResetPlan(t, &plan)
			require.NoError(t, PurgeSubscriptionPlanCache())
			t.Cleanup(func() { require.NoError(t, PurgeSubscriptionPlanCache()) })
			sub := UserSubscription{PlanId: plan.Id, UserId: user.Id, Status: "active", EndTime: GetDBTimestamp() + 3600, AmountTotal: 100, AllowWalletOverflow: true}
			seedSubscriptionResetSub(t, &sub)
			abort := errors.New("outer transaction failed")
			err := db.Transaction(func(tx *gorm.DB) error {
				require.NoError(t, lockForUpdate(tx).First(&User{}, user.Id).Error)
				reserved, err := preConsumeUserSubscriptionTx(tx, "reserve", user.Id, 40)
				require.NoError(t, err)
				assert.Equal(t, sub.Id, reserved.UserSubscriptionId)
				require.NoError(t, postConsumeUserSubscriptionDeltaStrictTx(tx, sub.Id, user.Id, 20))
				settled, err := settleUserSubscriptionDeltaTx(tx, sub.Id, user.Id, 50, true)
				require.NoError(t, err)
				assert.Equal(t, 10, settled.WalletDeducted)
				return abort
			})
			require.ErrorIs(t, err, abort)
			assert.Equal(t, 100, getUserQuotaFromDB(t, user.Id))
			assert.Zero(t, getSubscriptionResetSub(t, sub.Id).AmountUsed)
			for range 2 {
				_, err = PreConsumeUserSubscription("reserve", user.Id, "", 0, 40)
				require.NoError(t, err)
			}
			assert.EqualValues(t, 40, getSubscriptionResetSub(t, sub.Id).AmountUsed)
			err = db.Transaction(func(tx *gorm.DB) error {
				require.ErrorIs(t, postConsumeUserSubscriptionDeltaStrictTx(tx, sub.Id, user.Id+1, 1), gorm.ErrRecordNotFound)
				require.Error(t, postConsumeUserSubscriptionDeltaStrictTx(tx, sub.Id, user.Id, 61))
				require.Error(t, postConsumeUserSubscriptionDeltaTx(tx, sub.Id, math.MaxInt64))
				require.NoError(t, refundSubscriptionPreConsumeTx(tx, "reserve"))
				return abort
			})
			require.ErrorIs(t, err, abort)
			assert.EqualValues(t, 40, getSubscriptionResetSub(t, sub.Id).AmountUsed)
			require.NoError(t, db.Model(&sub).Update("status", "expired").Error)
			require.ErrorIs(t, db.Transaction(func(tx *gorm.DB) error {
				return postConsumeUserSubscriptionDeltaStrictTx(tx, sub.Id, user.Id, 1)
			}), gorm.ErrRecordNotFound)
			for range 2 {
				require.NoError(t, RefundSubscriptionPreConsume("reserve"))
			}
			assert.Zero(t, getSubscriptionResetSub(t, sub.Id).AmountUsed)
			_, err = PreConsumeUserSubscription("reserve", user.Id, "", 0, 40)
			require.ErrorContains(t, err, "already refunded")

			purchase := SubscriptionPlan{Id: 9713, Title: "Balance", Currency: "USD", PriceAmount: 1, DurationUnit: SubscriptionDurationMonth, DurationValue: 1, Enabled: true}
			seedSubscriptionResetPlan(t, &purchase)
			cost, err := purchase.BalanceCost()
			require.NoError(t, err)
			require.NoError(t, db.Model(&user).Update("quota", cost).Error)
			cache := useUserCacheMiniRedis(t)
			key := getUserCacheKey(user.Id)
			cache.HSet(key, "Quota", "0", "marker", "stale")
			require.NoError(t, PurchaseSubscriptionWithBalance(user.Id, purchase.Id))
			assert.Zero(t, getUserQuotaFromDB(t, user.Id))
			assert.Empty(t, cache.HGet(key, "marker"))
			cache.HSet(key, "marker", "keep")
			require.Error(t, PurchaseSubscriptionWithBalance(user.Id, purchase.Id))
			assert.Equal(t, "keep", cache.HGet(key, "marker"))
			var orders int64
			require.NoError(t, db.Model(&SubscriptionOrder{}).Where("user_id = ?", user.Id).Count(&orders).Error)
			assert.EqualValues(t, 1, orders)
		})
	}
}

func seedSubscriptionResetPlan(t *testing.T, plan *SubscriptionPlan) {
	t.Helper()
	require.NoError(t, DB.Create(plan).Error)
}

func seedSubscriptionResetSub(t *testing.T, sub *UserSubscription) {
	t.Helper()
	require.NoError(t, DB.Create(sub).Error)
}

func getSubscriptionResetSub(t *testing.T, id int) UserSubscription {
	t.Helper()
	var sub UserSubscription
	require.NoError(t, DB.Where("id = ?", id).First(&sub).Error)
	return sub
}

func TestAdminResetUserSubscriptionsByPlanResetsAllActiveMatchesAndAdvancesTime(t *testing.T) {
	truncateTables(t)

	now := GetDBTimestamp()
	plan := &SubscriptionPlan{
		Id:               9101,
		Title:            "Pro",
		PriceAmount:      10,
		DurationUnit:     SubscriptionDurationMonth,
		DurationValue:    1,
		TotalAmount:      1000,
		QuotaResetPeriod: SubscriptionResetDaily,
	}
	otherPlan := &SubscriptionPlan{
		Id:               9102,
		Title:            "Basic",
		PriceAmount:      1,
		DurationUnit:     SubscriptionDurationMonth,
		DurationValue:    1,
		TotalAmount:      100,
		QuotaResetPeriod: SubscriptionResetDaily,
	}
	seedSubscriptionResetPlan(t, plan)
	seedSubscriptionResetPlan(t, otherPlan)

	activeEnd := now + 30*24*3600
	expiredEnd := now - 1
	seedSubscriptionResetSub(t, &UserSubscription{Id: 9201, UserId: 101, PlanId: plan.Id, AmountTotal: 1000, AmountUsed: 300, StartTime: now - 3600, EndTime: activeEnd, Status: "active", LastResetTime: now - 3600, NextResetTime: now + 120})
	seedSubscriptionResetSub(t, &UserSubscription{Id: 9202, UserId: 101, PlanId: plan.Id, AmountTotal: 1000, AmountUsed: 500, StartTime: now - 3600, EndTime: activeEnd, Status: "active", LastResetTime: now - 3600, NextResetTime: now + 120})
	seedSubscriptionResetSub(t, &UserSubscription{Id: 9203, UserId: 101, PlanId: otherPlan.Id, AmountTotal: 100, AmountUsed: 60, StartTime: now - 3600, EndTime: activeEnd, Status: "active", LastResetTime: now - 3600, NextResetTime: now + 120})
	seedSubscriptionResetSub(t, &UserSubscription{Id: 9204, UserId: 101, PlanId: plan.Id, AmountTotal: 1000, AmountUsed: 700, StartTime: now - 7200, EndTime: expiredEnd, Status: "active", LastResetTime: now - 3600, NextResetTime: now - 10})
	seedSubscriptionResetSub(t, &UserSubscription{Id: 9205, UserId: 102, PlanId: plan.Id, AmountTotal: 1000, AmountUsed: 800, StartTime: now - 3600, EndTime: activeEnd, Status: "active", LastResetTime: now - 3600, NextResetTime: now + 120})
	seedSubscriptionResetSub(t, &UserSubscription{Id: 9206, UserId: 101, PlanId: plan.Id, AmountTotal: 1000, AmountUsed: 900, StartTime: now - 3600, EndTime: activeEnd, Status: "cancelled", LastResetTime: now - 3600, NextResetTime: now + 120})

	beforeReset := GetDBTimestamp()
	result, err := AdminResetUserSubscriptionsByPlan(101, plan.Id, true)
	afterReset := GetDBTimestamp()

	require.NoError(t, err)
	require.NotNil(t, result)
	assert.Equal(t, plan.Id, result.PlanId)
	assert.Equal(t, 2, result.MatchedCount)
	assert.Equal(t, 2, result.ResetCount)
	assert.Equal(t, 1, result.UserCount)
	assert.Equal(t, []int{101}, result.AffectedUserIds)
	assert.True(t, result.AdvanceResetTime)

	for _, id := range []int{9201, 9202} {
		sub := getSubscriptionResetSub(t, id)
		assert.Zero(t, sub.AmountUsed)
		assert.GreaterOrEqual(t, sub.LastResetTime, beforeReset)
		assert.LessOrEqual(t, sub.LastResetTime, afterReset)
		assert.Equal(t, calcNextResetTime(time.Unix(sub.LastResetTime, 0), plan, sub.EndTime), sub.NextResetTime)
	}
	assert.EqualValues(t, 60, getSubscriptionResetSub(t, 9203).AmountUsed)
	assert.EqualValues(t, 700, getSubscriptionResetSub(t, 9204).AmountUsed)
	assert.EqualValues(t, 800, getSubscriptionResetSub(t, 9205).AmountUsed)
	assert.EqualValues(t, 900, getSubscriptionResetSub(t, 9206).AmountUsed)
}

func TestAdminResetUserSubscriptionsByPlanKeepsResetTimes(t *testing.T) {
	truncateTables(t)

	now := GetDBTimestamp()
	plan := &SubscriptionPlan{
		Id:               9301,
		Title:            "Team",
		PriceAmount:      20,
		DurationUnit:     SubscriptionDurationMonth,
		DurationValue:    1,
		TotalAmount:      2000,
		QuotaResetPeriod: SubscriptionResetMonthly,
	}
	seedSubscriptionResetPlan(t, plan)

	lastReset := now - 86400
	nextReset := now + 86400
	seedSubscriptionResetSub(t, &UserSubscription{Id: 9302, UserId: 201, PlanId: plan.Id, AmountTotal: 2000, AmountUsed: 1200, StartTime: now - 172800, EndTime: now + 30*24*3600, Status: "active", LastResetTime: lastReset, NextResetTime: nextReset})

	result, err := AdminResetUserSubscriptionsByPlan(201, plan.Id, false)

	require.NoError(t, err)
	assert.False(t, result.AdvanceResetTime)
	sub := getSubscriptionResetSub(t, 9302)
	assert.Zero(t, sub.AmountUsed)
	assert.Equal(t, lastReset, sub.LastResetTime)
	assert.Equal(t, nextReset, sub.NextResetTime)
}

func TestAdminResetUserSubscriptionsByPlanNoActiveMatchReturnsError(t *testing.T) {
	truncateTables(t)

	now := GetDBTimestamp()
	plan := &SubscriptionPlan{
		Id:            9401,
		Title:         "Expired",
		PriceAmount:   10,
		DurationUnit:  SubscriptionDurationMonth,
		DurationValue: 1,
		TotalAmount:   1000,
	}
	seedSubscriptionResetPlan(t, plan)
	seedSubscriptionResetSub(t, &UserSubscription{Id: 9402, UserId: 301, PlanId: plan.Id, AmountTotal: 1000, AmountUsed: 500, StartTime: now - 7200, EndTime: now - 1, Status: "active"})

	result, err := AdminResetUserSubscriptionsByPlan(301, plan.Id, true)

	require.Error(t, err)
	assert.Nil(t, result)
	assert.True(t, strings.Contains(err.Error(), "This user has no active subscription to this plan"))
}

func TestAdminResetPlanSubscriptionsResetsAllActiveUsers(t *testing.T) {
	truncateTables(t)

	now := GetDBTimestamp()
	plan := &SubscriptionPlan{
		Id:               9501,
		Title:            "Business",
		PriceAmount:      30,
		DurationUnit:     SubscriptionDurationMonth,
		DurationValue:    1,
		TotalAmount:      3000,
		QuotaResetPeriod: SubscriptionResetNever,
	}
	seedSubscriptionResetPlan(t, plan)

	activeEnd := now + 30*24*3600
	seedSubscriptionResetSub(t, &UserSubscription{Id: 9502, UserId: 401, PlanId: plan.Id, AmountTotal: 3000, AmountUsed: 1000, StartTime: now - 3600, EndTime: activeEnd, Status: "active", LastResetTime: now - 3600, NextResetTime: now + 10})
	seedSubscriptionResetSub(t, &UserSubscription{Id: 9503, UserId: 401, PlanId: plan.Id, AmountTotal: 3000, AmountUsed: 1100, StartTime: now - 3500, EndTime: activeEnd, Status: "active", LastResetTime: now - 3600, NextResetTime: now + 10})
	seedSubscriptionResetSub(t, &UserSubscription{Id: 9504, UserId: 402, PlanId: plan.Id, AmountTotal: 3000, AmountUsed: 1200, StartTime: now - 3400, EndTime: activeEnd, Status: "active", LastResetTime: now - 3600, NextResetTime: now + 10})
	seedSubscriptionResetSub(t, &UserSubscription{Id: 9505, UserId: 403, PlanId: plan.Id, AmountTotal: 3000, AmountUsed: 1300, StartTime: now - 7200, EndTime: now - 1, Status: "active", LastResetTime: now - 3600, NextResetTime: now - 10})
	seedSubscriptionResetSub(t, &UserSubscription{Id: 9506, UserId: 404, PlanId: plan.Id, AmountTotal: 3000, AmountUsed: 1400, StartTime: now - 3600, EndTime: activeEnd, Status: "cancelled", LastResetTime: now - 3600, NextResetTime: now + 10})

	result, err := AdminResetPlanSubscriptions(plan.Id, true)

	require.NoError(t, err)
	require.NotNil(t, result)
	assert.Equal(t, 3, result.MatchedCount)
	assert.Equal(t, 3, result.ResetCount)
	assert.Equal(t, 2, result.UserCount)
	assert.Equal(t, []int{401, 402}, result.AffectedUserIds)
	for _, id := range []int{9502, 9503, 9504} {
		sub := getSubscriptionResetSub(t, id)
		assert.Zero(t, sub.AmountUsed)
		assert.Zero(t, sub.LastResetTime)
		assert.Zero(t, sub.NextResetTime)
	}
	assert.EqualValues(t, 1300, getSubscriptionResetSub(t, 9505).AmountUsed)
	assert.EqualValues(t, 1400, getSubscriptionResetSub(t, 9506).AmountUsed)
}

func TestAdminResetPlanSubscriptionsNoMatchSucceeds(t *testing.T) {
	truncateTables(t)

	plan := &SubscriptionPlan{
		Id:            9601,
		Title:         "Empty",
		PriceAmount:   10,
		DurationUnit:  SubscriptionDurationMonth,
		DurationValue: 1,
		TotalAmount:   1000,
	}
	seedSubscriptionResetPlan(t, plan)

	result, err := AdminResetPlanSubscriptions(plan.Id, true)

	require.NoError(t, err)
	require.NotNil(t, result)
	assert.Zero(t, result.MatchedCount)
	assert.Zero(t, result.ResetCount)
	assert.Zero(t, result.UserCount)
	assert.Empty(t, result.AffectedUserIds)
}

func TestSubscriptionStackedGroupDowngradeAndOrderLifecycle(t *testing.T) {
	truncateTables(t)

	now := GetDBTimestamp()
	user := &User{Id: 9701, Username: "sub_stack_u", Group: "svip", AffCode: "sst1", Status: common.UserStatusEnabled}
	require.NoError(t, DB.Create(user).Error)

	vipPlan := &SubscriptionPlan{Id: 9711, Title: "VIP", PriceAmount: 20, Currency: "CNY", DurationUnit: SubscriptionDurationMonth, DurationValue: 1, TotalAmount: 1000, UpgradeGroup: "vip"}
	svipPlan := &SubscriptionPlan{Id: 9712, Title: "SVIP", PriceAmount: 100, Currency: "CNY", DurationUnit: SubscriptionDurationMonth, DurationValue: 1, TotalAmount: 5000, UpgradeGroup: "svip"}
	seedSubscriptionResetPlan(t, vipPlan)
	seedSubscriptionResetPlan(t, svipPlan)

	// User holds an active VIP subscription and an expired SVIP subscription.
	seedSubscriptionResetSub(t, &UserSubscription{Id: 9721, UserId: user.Id, PlanId: vipPlan.Id, AmountTotal: 1000, StartTime: now - 3600, EndTime: now + 86400, Status: "active", UpgradeGroup: "vip"})
	seedSubscriptionResetSub(t, &UserSubscription{Id: 9722, UserId: user.Id, PlanId: svipPlan.Id, AmountTotal: 5000, StartTime: now - 7200, EndTime: now - 60, Status: "active", UpgradeGroup: "svip"})

	expiredCount, err := ExpireDueSubscriptions(100)
	require.NoError(t, err)
	assert.Equal(t, 1, expiredCount)

	var reloaded User
	require.NoError(t, DB.First(&reloaded, user.Id).Error)
	assert.Equal(t, "vip", reloaded.Group, "expiring SVIP while VIP stays active must downgrade group to vip, not keep svip")

	// A direct-pay order remains reserved until its gateway confirms closure.
	pendingOrder := &SubscriptionOrder{UserId: user.Id, PlanId: vipPlan.Id, Money: 20, TradeNo: "SUBCANCEL1", PaymentMethod: "alipay_direct", PaymentProvider: PaymentProviderAlipay, Status: common.TopUpStatusPending, CreateTime: now}
	require.NoError(t, DB.Create(pendingOrder).Error)

	// Stale non-direct-pay pending subscription orders are expired by sweeper.
	staleOrder := &SubscriptionOrder{UserId: user.Id, PlanId: vipPlan.Id, Money: 20, TradeNo: "SUBSTALE1", PaymentMethod: "stripe", PaymentProvider: PaymentProviderStripe, Status: common.TopUpStatusPending, CreateTime: now - 7200}
	require.NoError(t, DB.Create(staleOrder).Error)
	staleCount, err := ExpireStaleNonDirectPaySubscriptionOrders(now)
	require.NoError(t, err)
	assert.Equal(t, int64(1), staleCount)
	assert.Equal(t, common.TopUpStatusPending, GetSubscriptionOrderByTradeNo(pendingOrder.TradeNo).Status)
	var staleReloaded SubscriptionOrder
	require.NoError(t, DB.Where("trade_no = ?", "SUBSTALE1").First(&staleReloaded).Error)
	assert.Equal(t, common.TopUpStatusExpired, staleReloaded.Status)
}

func TestSubscriptionKeepsGroupWhileStillSupported(t *testing.T) {
	truncateTables(t)
	user := &User{Username: "active_group_owner", Group: "svip", AffCode: "group1", Status: common.UserStatusEnabled}
	require.NoError(t, DB.Create(user).Error)
	now := GetDBTimestamp()
	for i, row := range []struct {
		group    string
		duration int64
	}{
		{"vip", 31536000}, {"svip", 2592000}, {"", -60}, {"pro", 3600},
	} {
		seedSubscriptionResetSub(t, &UserSubscription{Id: 9801 + i, UserId: user.Id, PlanId: 9901 + i, StartTime: now - 86400, EndTime: now + row.duration, Status: "active", UpgradeGroup: row.group})
	}
	expired, err := ExpireDueSubscriptions(100)
	require.NoError(t, err)
	require.Equal(t, 1, expired)
	require.NoError(t, DB.First(user, user.Id).Error)
	assert.Equal(t, "svip", user.Group)
	_, err = AdminInvalidateUserSubscription(9804)
	require.NoError(t, err)
	require.NoError(t, DB.First(user, user.Id).Error)
	assert.Equal(t, "svip", user.Group)
	_, err = AdminInvalidateUserSubscription(9802)
	require.NoError(t, err)
	require.NoError(t, DB.First(user, user.Id).Error)
	assert.Equal(t, "vip", user.Group)
}

func TestStackedSubscriptionExpiryRestoresOriginalGroup(t *testing.T) {
	for _, previousStatus := range []string{"active", "expired", "cancelled"} {
		t.Run(previousStatus, func(t *testing.T) {
			truncateTables(t)
			user := &User{Username: "stacked_expiry", Group: "svip", AffCode: "group2", Status: common.UserStatusEnabled}
			require.NoError(t, DB.Create(user).Error)
			now := GetDBTimestamp()
			seedSubscriptionResetSub(t, &UserSubscription{UserId: user.Id, PlanId: 1, StartTime: now - 7200, EndTime: now - 30, Status: previousStatus, UpgradeGroup: "vip", PrevUserGroup: "default"})
			seedSubscriptionResetSub(t, &UserSubscription{UserId: user.Id, PlanId: 2, StartTime: now - 3600, EndTime: now - 60, Status: "active", UpgradeGroup: "svip", PrevUserGroup: "vip"})
			_, err := ExpireDueSubscriptions(100)
			require.NoError(t, err)
			require.NoError(t, DB.First(user, user.Id).Error)
			assert.Equal(t, "default", user.Group)
		})
	}
}
