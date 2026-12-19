package controller

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// enableEpayTopUpForTest configures a compliant, fully configured Epay gateway
// so the amount endpoints run their quota checks instead of the channel gates.
func enableEpayTopUpForTest(t *testing.T) {
	t.Helper()
	confirmPaymentComplianceForTest(t)
	originalPayAddress := operation_setting.PayAddress
	originalEpayID := operation_setting.EpayId
	originalEpayKey := operation_setting.EpayKey
	paymentSetting := operation_setting.GetPaymentSetting()
	originalSignType := paymentSetting.EpaySignType
	originalPayMethods := operation_setting.PayMethods
	t.Cleanup(func() {
		operation_setting.PayAddress = originalPayAddress
		operation_setting.EpayId = originalEpayID
		operation_setting.EpayKey = originalEpayKey
		paymentSetting.EpaySignType = originalSignType
		operation_setting.PayMethods = originalPayMethods
	})
	operation_setting.PayAddress = "https://pay.example.com"
	operation_setting.EpayId = "epay_id"
	operation_setting.EpayKey = "epay_key"
	paymentSetting.EpaySignType = operation_setting.EpaySignTypeMD5
	operation_setting.PayMethods = []map[string]string{{"type": "alipay"}}
}

func TestTopUpQuotaValidation(t *testing.T) {
	oldQuotaPerUnit := common.QuotaPerUnit
	oldDisplayType := operation_setting.GetGeneralSetting().QuotaDisplayType
	common.QuotaPerUnit = 500000
	t.Cleanup(func() {
		common.QuotaPerUnit = oldQuotaPerUnit
		operation_setting.GetGeneralSetting().QuotaDisplayType = oldDisplayType
	})

	testCases := []struct {
		name        string
		displayType string
		amount      int64
		wantQuota   int
		wantErr     bool
	}{
		{
			name:        "currency amount below limit",
			displayType: operation_setting.QuotaDisplayTypeUSD,
			amount:      4294,
			wantQuota:   2_147_000_000,
		},
		{
			name:        "currency amount above limit",
			displayType: operation_setting.QuotaDisplayTypeUSD,
			amount:      4295,
			wantQuota:   2_147_500_000,
		},
		{
			name:        "token amount preserves settlement truncation",
			displayType: operation_setting.QuotaDisplayTypeTokens,
			amount:      2_147_500_000,
			wantQuota:   2_147_500_000,
		},
		{
			name:        "token amount above legacy int32 range",
			displayType: operation_setting.QuotaDisplayTypeTokens,
			amount:      4_294_500_000,
			wantQuota:   4_294_500_000,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			operation_setting.GetGeneralSetting().QuotaDisplayType = tc.displayType
			quota, err := getTopUpQuota(tc.amount)
			if tc.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.wantQuota, quota)
		})
	}
}

func TestValidateTopUpQuotaReturnsMaximumAmount(t *testing.T) {
	oldQuotaPerUnit := common.QuotaPerUnit
	oldDisplayType := operation_setting.GetGeneralSetting().QuotaDisplayType
	common.QuotaPerUnit = 500000
	operation_setting.GetGeneralSetting().QuotaDisplayType = operation_setting.QuotaDisplayTypeUSD
	t.Cleanup(func() {
		common.QuotaPerUnit = oldQuotaPerUnit
		operation_setting.GetGeneralSetting().QuotaDisplayType = oldDisplayType
	})

	maxAmount := decimal.NewFromInt(common.MaxWalletQuota).
		Div(decimal.NewFromFloat(common.QuotaPerUnit)).
		Floor().IntPart()

	_, err := validateTopUpQuota(maxAmount)
	require.NoError(t, err)
	_, err = validateTopUpQuota(maxAmount + 1)
	require.EqualError(t, err, fmt.Sprintf("Top-up amount cannot exceed %d", maxAmount))
}

func TestRequestAmountRejectsTopUpThatCannotBeSettled(t *testing.T) {
	enableEpayTopUpForTest(t)
	oldQuotaPerUnit := common.QuotaPerUnit
	oldDisplayType := operation_setting.GetGeneralSetting().QuotaDisplayType
	common.QuotaPerUnit = 500000
	operation_setting.GetGeneralSetting().QuotaDisplayType = operation_setting.QuotaDisplayTypeUSD
	t.Cleanup(func() {
		common.QuotaPerUnit = oldQuotaPerUnit
		operation_setting.GetGeneralSetting().QuotaDisplayType = oldDisplayType
	})

	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	maxAmount := decimal.NewFromInt(common.MaxWalletQuota).
		Div(decimal.NewFromFloat(common.QuotaPerUnit)).
		Floor().IntPart()
	ctx.Request = httptest.NewRequest(
		http.MethodPost,
		"/api/user/amount",
		strings.NewReader(fmt.Sprintf(`{"amount":%d}`, maxAmount+1)),
	)
	ctx.Request.Header.Set("Content-Type", "application/json")

	RequestAmount(ctx)

	assert.Equal(t, http.StatusOK, recorder.Code)
	assert.JSONEq(t, fmt.Sprintf(`{"message":"error","data":"Top-up amount cannot exceed %d","message_key":"Top-up amount cannot exceed {{max}}","message_params":{"max":%d}}`, maxAmount, maxAmount), recorder.Body.String())
}

func TestRequestAmountRejectsTopUpThatWouldOverflowWallet(t *testing.T) {
	enableEpayTopUpForTest(t)
	oldQuotaPerUnit := common.QuotaPerUnit
	oldDisplayType := operation_setting.GetGeneralSetting().QuotaDisplayType
	oldDB := model.DB
	common.QuotaPerUnit = 500000
	operation_setting.GetGeneralSetting().QuotaDisplayType = operation_setting.QuotaDisplayTypeUSD

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.User{}))
	model.DB = db
	t.Cleanup(func() {
		common.QuotaPerUnit = oldQuotaPerUnit
		operation_setting.GetGeneralSetting().QuotaDisplayType = oldDisplayType
		model.DB = oldDB
		sqlDB, dbErr := db.DB()
		if dbErr == nil {
			require.NoError(t, sqlDB.Close())
		}
	})

	require.NoError(t, model.DB.Create(&model.User{
		Id:       42,
		Username: "topup_capacity_user",
		Quota:    common.MaxWalletQuota - 100_000,
		Status:   common.UserStatusEnabled,
	}).Error)

	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Set("id", 42)
	ctx.Request = httptest.NewRequest(
		http.MethodPost,
		"/api/user/amount",
		strings.NewReader(`{"amount":1}`),
	)
	ctx.Request.Header.Set("Content-Type", "application/json")

	RequestAmount(ctx)

	assert.Equal(t, http.StatusOK, recorder.Code)
	assert.JSONEq(t, `{"message":"error","data":"Top-up quota limit exceeded","message_key":"Top-up quota limit exceeded"}`, recorder.Body.String())
}

func TestValidateCreditedQuotaRejectsOverflow(t *testing.T) {
	_, err := validateCreditedQuota(decimal.NewFromInt(int64(common.MaxWalletQuota / 2)))
	require.NoError(t, err)
	_, err = validateCreditedQuota(decimal.Zero)
	require.EqualError(t, err, "Top-up quota must be greater than 0")
	_, err = validateCreditedQuota(decimal.NewFromInt(common.MaxWalletQuota + 1))
	require.EqualError(
		t,
		err,
		"Top-up quota exceeds the range the system can represent",
	)
}

func TestStripeCreditedQuotaIncludesGroupRatio(t *testing.T) {
	oldQuotaPerUnit := common.QuotaPerUnit
	oldTopupGroupRatio := common.TopupGroupRatio2JSONString()
	common.QuotaPerUnit = 500000
	require.NoError(t, common.UpdateTopupGroupRatioByJSONString(`{"vip":2}`))
	t.Cleanup(func() {
		common.QuotaPerUnit = oldQuotaPerUnit
		require.NoError(t, common.UpdateTopupGroupRatioByJSONString(oldTopupGroupRatio))
	})

	_, err := validateCreditedQuota(getStripeCreditedQuota(2147, "vip"))
	require.NoError(t, err)
	_, err = validateCreditedQuota(getStripeCreditedQuota(2148, "vip"))
	require.NoError(t, err)
	_, err = validateCreditedQuota(getStripeCreditedQuota(int64(common.MaxWalletQuota), "vip"))
	require.Error(t, err)

	require.NoError(t, common.UpdateTopupGroupRatioByJSONString(`{"free":0}`))
	assert.True(t, decimal.NewFromInt(500000).Equal(getStripeCreditedQuota(1, "free")))
}

// setupCnyEpayTopUpTest puts the console on CNY display with Epay enabled at
// 7.15 per unit and a minimum of 1 CNY, and gives one user an empty in-memory
// wallet.
func setupCnyEpayTopUpTest(t *testing.T) *model.User {
	t.Helper()
	enableEpayTopUpForTest(t)
	originalQuotaPerUnit, originalPrice, originalMinTopUp := common.QuotaPerUnit, operation_setting.Price, operation_setting.MinTopUp
	originalDisplayType := operation_setting.GetGeneralSetting().QuotaDisplayType
	common.QuotaPerUnit, operation_setting.Price, operation_setting.MinTopUp = 500000, 7.15, 1
	operation_setting.GetGeneralSetting().QuotaDisplayType = operation_setting.QuotaDisplayTypeCNY
	t.Cleanup(func() {
		common.QuotaPerUnit, operation_setting.Price, operation_setting.MinTopUp = originalQuotaPerUnit, originalPrice, originalMinTopUp
		operation_setting.GetGeneralSetting().QuotaDisplayType = originalDisplayType
	})

	// A database on disk behind the regular database entry point: it sets the
	// column names of the main database, and background cache refreshes open
	// their own connections, which must see the same rows.
	originalDB, originalLogDB := model.DB, model.LOG_DB
	originalSQLitePath, originalRedisEnabled := common.SQLitePath, common.RedisEnabled
	common.RedisEnabled = false
	common.SQLitePath = filepath.Join(t.TempDir(), "cny-topup-test.db")
	require.NoError(t, model.InitDB())
	db := model.DB
	model.LOG_DB = db
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.TopUp{}, &model.BillingEvent{}, &model.LocalBillingHold{}, &model.Log{}))
	t.Cleanup(func() {
		model.DB, model.LOG_DB = originalDB, originalLogDB
		common.SQLitePath, common.RedisEnabled = originalSQLitePath, originalRedisEnabled
		sqlDB, dbErr := db.DB()
		if dbErr == nil {
			require.NoError(t, sqlDB.Close())
		}
	})

	user := &model.User{Id: 43, Username: "cny_topup_user", Status: common.UserStatusEnabled, Group: "default"}
	require.NoError(t, db.Create(user).Error)
	return user
}

// requestEpayQuote posts a raw body to the Epay amount endpoint for a user.
func requestEpayQuote(t *testing.T, userId int, body string) map[string]any {
	t.Helper()
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/api/user/amount", strings.NewReader(body))
	ctx.Request.Header.Set("Content-Type", "application/json")
	ctx.Set("id", userId)
	RequestAmount(ctx)
	response := map[string]any{}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response), recorder.Body.String())
	return response
}

func TestRequestAmountQuotesACnyPricedTopUp(t *testing.T) {
	user := setupCnyEpayTopUpTest(t)

	assert.Equal(t, "10.00", requestEpayQuote(t, user.Id, `{"cny_amount":10}`)["data"])
	// 71.50 CNY is ten units at 7.15 per unit
	assert.Equal(t, "71.50", requestEpayQuote(t, user.Id, `{"cny_amount":71.5}`)["data"])
	// A whole-unit request keeps its price on a CNY console
	assert.Equal(t, "71.50", requestEpayQuote(t, user.Id, `{"amount":10}`)["data"])
}

// The site fixes a unit at 1 CNY, so a hundred yuan always buys a hundred units.
func TestCnyTopUpCreditsOneUnitPerYuanAtTheFixedSitePrice(t *testing.T) {
	user := setupCnyEpayTopUpTest(t)
	operation_setting.Price = 1

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodGet, "/", nil)
	ctx.Set("id", user.Id)

	quote, ok := quoteCnyTopUp(ctx, decimal.NewFromInt(100), 1)
	require.True(t, ok, recorder.Body.String())
	assert.Equal(t, int64(100), quote.amount)
	assert.Equal(t, int(100*common.QuotaPerUnit), quote.exactQuota)
	assert.True(t, quote.money.Equal(decimal.NewFromInt(100)), quote.money.String())

	// A console that shows USD sells whole units, at the same price.
	operation_setting.GetGeneralSetting().QuotaDisplayType = operation_setting.QuotaDisplayTypeUSD
	assert.InDelta(t, 100, getPayMoney(100, "default"), 0.000001)
	assert.Equal(t, "100.00", requestEpayQuote(t, user.Id, `{"amount":100}`)["data"])
}

func TestRequestEpayChargesAndCreditsACnyPricedTopUp(t *testing.T) {
	user := setupCnyEpayTopUpTest(t)

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/api/user/pay", strings.NewReader(`{"cny_amount":10,"payment_method":"alipay"}`))
	ctx.Request.Header.Set("Content-Type", "application/json")
	ctx.Set("id", user.Id)

	RequestEpay(ctx)

	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	response := struct {
		Message string            `json:"message"`
		Data    map[string]string `json:"data"`
	}{}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response), recorder.Body.String())
	require.Equal(t, "success", response.Message, recorder.Body.String())
	// The Epay platform is asked for the CNY amount
	assert.Equal(t, "10.00", response.Data["money"])
	assert.Equal(t, "TUC10.00", response.Data["name"])

	order := model.GetTopUpByTradeNo(response.Data["out_trade_no"])
	require.NotNil(t, order)
	assert.Equal(t, int64(1), order.Amount)
	require.NotNil(t, order.ExactQuota)
	assert.Equal(t, 699300, *order.ExactQuota)
	assert.InDelta(t, 10, order.Money, 0.001)

	alreadyDone, err := model.RechargeEpay(order.TradeNo, "alipay", "127.0.0.1")
	require.NoError(t, err)
	assert.False(t, alreadyDone)
	var reloaded model.User
	require.NoError(t, model.DB.Select("quota").First(&reloaded, user.Id).Error)
	assert.Equal(t, 699300, reloaded.Quota)
}

func TestCnyPricedEpayTopUpRejectsUnpayableRequests(t *testing.T) {
	user := setupCnyEpayTopUpTest(t)

	for _, body := range []string{`{"cny_amount":0.99}`, `{"cny_amount":0}`} {
		response := requestEpayQuote(t, user.Id, body)
		assert.Equal(t, "Top-up amount cannot be less than {{min}}", response["message_key"], body)
		assert.Equal(t, map[string]any{"min": float64(1)}, response["message_params"], body)
	}
	// More quota than the wallet can represent is refused
	response := requestEpayQuote(t, user.Id, `{"cny_amount":9999999999999}`)
	assert.Equal(t, "Top-up quota exceeds the range the system can represent", response["message_key"])
	for _, amount := range []string{`10.005`, `-10`, `"10"`, `1e2`} {
		assert.Equal(t, "Invalid parameters", requestEpayQuote(t, user.Id, `{"cny_amount":`+amount+`}`)["data"], amount)
	}

	// A console that does not show money in CNY does not take CNY amounts
	operation_setting.GetGeneralSetting().QuotaDisplayType = operation_setting.QuotaDisplayTypeUSD
	assert.Equal(t, "Invalid parameters", requestEpayQuote(t, user.Id, `{"cny_amount":10}`)["data"])
}

// The exact quota of a CNY-priced order lives in a column the previous release
// did not have. It is added to a fresh database and to one created before it
// existed, a further startup adds nothing, and pricing and crediting give the
// same result on every supported database.
func TestCnyPricedTopUpDatabaseMatrix(t *testing.T) {
	originalQuotaPerUnit, originalPrice, originalMinTopUp := common.QuotaPerUnit, operation_setting.Price, operation_setting.MinTopUp
	originalDisplayType := operation_setting.GetGeneralSetting().QuotaDisplayType
	originalGroupRatio := common.TopupGroupRatio2JSONString()
	common.QuotaPerUnit, operation_setting.Price, operation_setting.MinTopUp = 500000, 7.15, 1
	operation_setting.GetGeneralSetting().QuotaDisplayType = operation_setting.QuotaDisplayTypeCNY
	require.NoError(t, common.UpdateTopupGroupRatioByJSONString(`{"default":1}`))
	enableEpayTopUpForTest(t)
	t.Cleanup(func() {
		common.QuotaPerUnit, operation_setting.Price, operation_setting.MinTopUp = originalQuotaPerUnit, originalPrice, originalMinTopUp
		operation_setting.GetGeneralSetting().QuotaDisplayType = originalDisplayType
		require.NoError(t, common.UpdateTopupGroupRatioByJSONString(originalGroupRatio))
	})

	for _, dialect := range []struct{ kind, env string }{{"sqlite", ""}, {"mysql", "TEST_MYSQL_DSN"}, {"postgres", "TEST_POSTGRES_DSN"}} {
		t.Run(dialect.kind, func(t *testing.T) {
			if dialect.env != "" && os.Getenv(dialect.env) == "" {
				t.Skip("set " + dialect.env + " to run this database")
			}
			// The helper prepares an empty database and the environment a
			// startup runs in. Only a master node migrates, so every startup
			// below is that of the master node.
			modelManagementDB(t, dialect.kind, os.Getenv(dialect.env))
			var open *gorm.DB
			restart := func() *gorm.DB {
				if open != nil {
					connection, err := open.DB()
					require.NoError(t, err)
					require.NoError(t, connection.Close())
				}
				common.IsMasterNode = true
				require.NoError(t, model.InitDB())
				model.LOG_DB = model.DB
				open = model.DB
				return open
			}
			t.Cleanup(func() {
				if open == nil {
					return
				}
				connection, err := open.DB()
				require.NoError(t, err)
				require.NoError(t, connection.Close())
			})

			// A fresh database gets the column of the exact quota
			db := restart()
			require.True(t, db.Migrator().HasColumn(&model.TopUp{}, "ExactQuota"))

			user := &model.User{Username: "cny_matrix_user", Status: common.UserStatusEnabled, Group: "default"}
			require.NoError(t, db.Create(user).Error)

			// The previous release stored its orders without the column.
			require.NoError(t, db.Migrator().DropColumn(&model.TopUp{}, "ExactQuota"))
			require.False(t, db.Migrator().HasColumn(&model.TopUp{}, "ExactQuota"))
			legacy := &model.TopUp{
				UserId: user.Id, Amount: 10, Money: 71.5, Currency: "CNY", TradeNo: "USRMATRIXNOlegacy",
				PaymentMethod: "alipay", PaymentProvider: model.PaymentProviderEpay,
				CreateTime: time.Now().Unix(), Status: common.TopUpStatusPending,
			}
			require.NoError(t, db.Omit("ExactQuota").Create(legacy).Error)

			// Two startups add the column once and leave the existing order as it was
			for range 2 {
				db = restart()
			}
			assert.True(t, db.Migrator().HasColumn(&model.TopUp{}, "ExactQuota"))
			var stored model.TopUp
			require.NoError(t, db.Where("trade_no = ?", legacy.TradeNo).First(&stored).Error)
			assert.Nil(t, stored.ExactQuota)
			assert.Equal(t, int64(10), stored.Amount)
			assert.Equal(t, 71.5, stored.Money)
			assert.Equal(t, common.TopUpStatusPending, stored.Status)
			assert.Equal(t, 5_000_000, stored.CreditedQuota)
			duplicate := &model.TopUp{UserId: user.Id, Amount: 1, TradeNo: legacy.TradeNo, Status: common.TopUpStatusPending}
			require.Error(t, db.Create(duplicate).Error, "the order number stays unique")

			// A CNY-priced top-up is quoted and its order created on the migrated database
			assert.Equal(t, "10.00", requestEpayQuote(t, user.Id, `{"cny_amount":10}`)["data"])
			recorder := httptest.NewRecorder()
			ctx, _ := gin.CreateTestContext(recorder)
			ctx.Request = httptest.NewRequest(http.MethodPost, "/api/user/pay", strings.NewReader(`{"cny_amount":10,"payment_method":"alipay"}`))
			ctx.Request.Header.Set("Content-Type", "application/json")
			ctx.Set("id", user.Id)
			RequestEpay(ctx)
			var payment struct {
				Message string            `json:"message"`
				Data    map[string]string `json:"data"`
			}
			require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &payment), recorder.Body.String())
			require.Equal(t, "success", payment.Message, recorder.Body.String())
			order := model.GetTopUpByTradeNo(payment.Data["out_trade_no"])
			require.NotNil(t, order)
			require.NotNil(t, order.ExactQuota)
			assert.Equal(t, 699300, *order.ExactQuota)

			// The old order credits its units and the new one its exact quota
			alreadyDone, err := model.RechargeEpay(legacy.TradeNo, "alipay", "127.0.0.1")
			require.NoError(t, err)
			assert.False(t, alreadyDone)
			alreadyDone, err = model.RechargeEpay(order.TradeNo, "alipay", "127.0.0.1")
			require.NoError(t, err)
			assert.False(t, alreadyDone)
			var reloaded model.User
			require.NoError(t, db.Select("quota").First(&reloaded, user.Id).Error)
			assert.Equal(t, 5_000_000+699300, reloaded.Quota)
		})
	}
}

func TestCnyBalanceQuoteMatchesTopUpAndPurchase(t *testing.T) {
	user := setupCnyEpayTopUpTest(t)
	origRate := operation_setting.USDExchangeRate
	t.Cleanup(func() { operation_setting.USDExchangeRate = origRate })
	operation_setting.Price, operation_setting.USDExchangeRate = 7.3, 7.3
	require.NoError(t, model.DB.AutoMigrate(&model.SubscriptionPlan{}, &model.SubscriptionOrder{}, &model.UserSubscription{}))
	plan := &model.SubscriptionPlan{Id: 76543, Title: "CNY", Currency: "CNY", PriceAmount: 99, DurationUnit: model.SubscriptionDurationMonth, DurationValue: 1, TotalAmount: 1000, Enabled: true}
	require.NoError(t, model.DB.Create(plan).Error)
	t.Cleanup(func() { model.InvalidateSubscriptionPlanCache(plan.Id) })
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/subscription/plans", nil)
	c.Set("id", user.Id)
	quote, ok := quoteCnyTopUp(c, decimal.NewFromInt(99), 1)
	require.True(t, ok)
	require.Equal(t, 6_780_821, quote.exactQuota)
	GetSubscriptionPlans(c)
	var resp struct {
		Data []struct {
			BalanceCost int `json:"balance_cost"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &resp))
	require.Len(t, resp.Data, 1)
	assert.Equal(t, quote.exactQuota, resp.Data[0].BalanceCost)
	require.NoError(t, model.DB.Model(user).Update("quota", quote.exactQuota).Error)
	require.NoError(t, model.PurchaseSubscriptionWithBalance(user.Id, plan.Id))
	require.NoError(t, model.DB.First(user, user.Id).Error)
	assert.Zero(t, user.Quota)
}
