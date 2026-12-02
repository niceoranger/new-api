package controller

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/operation_setting"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setupSub2ApiMerchantTestEnv(t *testing.T) (*model.User, func()) {
	t.Helper()
	gin.SetMode(gin.TestMode)

	origDB := model.DB
	origLogDB := model.LOG_DB
	origSQLitePath := common.SQLitePath
	origRedisEnabled := common.RedisEnabled
	origQuotaPerUnit := common.QuotaPerUnit
	origPrice := operation_setting.Price
	origGS := *operation_setting.GetGeneralSetting()
	origPS := *operation_setting.GetPaymentSetting()
	origClient := sub2ApiMerchantHTTPClient

	resetSub2ApiMerchantPollThrottle()
	common.RedisEnabled = false
	common.SQLitePath = filepath.Join(t.TempDir(), "sub2api-merchant-test.db")
	model.InitDB()
	db := model.DB
	model.LOG_DB = db
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.TopUp{}, &model.Log{}))
	common.QuotaPerUnit = 500000
	operation_setting.Price = 7.15
	operation_setting.GetGeneralSetting().QuotaDisplayType = operation_setting.QuotaDisplayTypeUSD

	user := &model.User{
		Username: "paytester",
		Password: "hashedpassword",
		Role:     common.RoleCommonUser,
		Status:   common.UserStatusEnabled,
		Group:    "default",
		Quota:    0,
	}
	require.NoError(t, db.Create(user).Error)

	ps := operation_setting.GetPaymentSetting()
	ps.ComplianceConfirmed = true
	ps.ComplianceTermsVersion = operation_setting.CurrentComplianceTermsVersion
	ps.Sub2ApiMerchantEnabled = true
	ps.Sub2ApiMerchantID = "newapi-site"
	ps.Sub2ApiMerchantSecret = "super-test-secret-0123456789abcdef"
	ps.Sub2ApiMerchantAlipay = true
	ps.Sub2ApiMerchantWxpay = true
	ps.Sub2ApiMerchantMinTopUp = 1
	ps.Sub2ApiMerchantBaseURL = "https://wende-ai.cn"

	cleanup := func() {
		resetSub2ApiMerchantPollThrottle()
		model.DB = origDB
		model.LOG_DB = origLogDB
		common.SQLitePath = origSQLitePath
		common.RedisEnabled = origRedisEnabled
		common.QuotaPerUnit = origQuotaPerUnit
		operation_setting.Price = origPrice
		*operation_setting.GetGeneralSetting() = origGS
		*operation_setting.GetPaymentSetting() = origPS
		sub2ApiMerchantHTTPClient = origClient
	}
	return user, cleanup
}

func TestSub2ApiMerchantSignatureVerification(t *testing.T) {
	secret := "test-merchant-secret"
	body := []byte(`{"event":"payment.succeeded","status":"COMPLETED"}`)
	now := time.Unix(1700000000, 0)
	ts := strconv.FormatInt(now.Unix(), 10)
	sig := SignSub2ApiMerchantPayload(secret, ts, body)

	require.NoError(t, VerifySub2ApiMerchantSignature(secret, ts, sig, body, now.Add(120*time.Second)))
	assert.Error(t, VerifySub2ApiMerchantSignature(secret, ts, sig, body, now.Add(301*time.Second)))
	assert.Error(t, VerifySub2ApiMerchantSignature(secret, ts, "deadbeef", body, now))
}

func TestValidateSub2ApiMerchantHTTPURL(t *testing.T) {
	cases := []struct {
		name       string
		raw        string
		allowEmpty bool
		want       string
		wantErr    bool
	}{
		{name: "valid https", raw: "https://pay.example.com/", want: "https://pay.example.com"},
		{name: "empty allowed", raw: "  ", allowEmpty: true, want: ""},
		{name: "empty rejected", raw: "", allowEmpty: false, wantErr: true},
		{name: "invalid scheme", raw: "ftp://pay.example.com", wantErr: true},
		{name: "localhost blocked", raw: "http://localhost:8080", wantErr: true},
		{name: "loopback ip blocked", raw: "http://127.0.0.1:8080", wantErr: true},
		{name: "private ip blocked", raw: "http://10.0.0.5/api", wantErr: true},
		{name: "link local metadata blocked", raw: "http://169.254.169.254/latest", wantErr: true},
		{name: "dot local blocked", raw: "https://merchant.local", wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := validateSub2ApiMerchantHTTPURL(tc.raw, tc.allowEmpty)
			if tc.wantErr {
				assert.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

type roundTripperFunc func(*http.Request) (*http.Response, error)

func (f roundTripperFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func postSignedSub2ApiWebhook(t *testing.T, ps *operation_setting.PaymentSetting, payload map[string]any) *httptest.ResponseRecorder {
	t.Helper()
	notifyBody, err := common.Marshal(payload)
	require.NoError(t, err)
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	sig := SignSub2ApiMerchantPayload(ps.Sub2ApiMerchantSecret, ts, notifyBody)

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/user/sub2api-merchant/notify", bytes.NewReader(notifyBody))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Request.Header.Set("X-Merchant-Id", ps.Sub2ApiMerchantID)
	c.Request.Header.Set("X-Timestamp", ts)
	c.Request.Header.Set("X-Signature", sig)
	Sub2ApiMerchantNotify(c)
	return w
}

func pollSub2ApiOrder(userId int, tradeNo string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/user/sub2api-merchant/order/"+tradeNo, nil)
	c.Params = gin.Params{{Key: "trade_no", Value: tradeNo}}
	c.Set("id", userId)
	GetSub2ApiMerchantOrderStatus(c)
	return w
}

func TestSub2ApiMerchantPayPollingAndWebhookIdempotency(t *testing.T) {
	user, cleanup := setupSub2ApiMerchantTestEnv(t)
	defer cleanup()

	ps := operation_setting.GetPaymentSetting()
	remoteStatus := "PENDING"
	var upstreamPollCalls atomic.Int32

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rawBody, _ := readAllLimit(r)
		if r.Header.Get("X-Merchant-Id") != ps.Sub2ApiMerchantID {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if err := VerifySub2ApiMerchantSignature(
			ps.Sub2ApiMerchantSecret,
			r.Header.Get("X-Timestamp"),
			r.Header.Get("X-Signature"),
			rawBody,
			time.Now(),
		); err != nil {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}

		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPost && r.URL.Path == "/api/v1/merchant/payment/orders" {
			var req sub2ApiMerchantCreateOrderPayload
			require.NoError(t, common.Unmarshal(rawBody, &req))
			assert.Equal(t, "wxpay", req.PayMethod)
			assert.Equal(t, 71.5, req.Amount)
			resp, _ := common.Marshal(map[string]any{
				"code":    0,
				"message": "success",
				"data": map[string]any{
					"out_trade_no": "sub2_test_order_001",
					"qr_code":      "weixin://wxpay/bizpayurl?pr=mock123",
					"pay_url":      "",
					"amount":       req.Amount,
					"status":       "PENDING",
					"expires_at":   time.Now().Add(2 * time.Hour).Format(time.RFC3339),
				},
			})
			_, _ = w.Write(resp)
			return
		}
		if r.Method == http.MethodGet && r.URL.Path == "/api/v1/merchant/payment/orders/sub2_test_order_001" {
			upstreamPollCalls.Add(1)
			resp, _ := common.Marshal(map[string]any{
				"code":    0,
				"message": "success",
				"data": map[string]any{
					"out_trade_no": "sub2_test_order_001",
					"out_order_id": "local-ref",
					"status":       remoteStatus,
					"amount":       71.5,
					"pay_amount":   71.5,
				},
			})
			_, _ = w.Write(resp)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	})

	sub2ApiMerchantHTTPClient = &http.Client{
		Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			return rec.Result(), nil
		}),
	}

	// 1. Create order via RequestSub2ApiMerchantPay
	payBody := []byte(`{"amount":10,"payment_method":"sub2api_wxpay","is_mobile":false}`)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/user/sub2api-merchant/pay", bytes.NewReader(payBody))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Set("id", user.Id)
	RequestSub2ApiMerchantPay(c)

	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var payResp struct {
		Message string `json:"message"`
		Data    struct {
			TradeNo string `json:"trade_no"`
			QRCode  string `json:"qr_code"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(w.Body.Bytes(), &payResp))
	require.Equal(t, "success", payResp.Message)
	require.Equal(t, "sub2_test_order_001", payResp.Data.TradeNo)

	// 2. Poll while still PENDING -> no quota credited yet
	wPoll1 := pollSub2ApiOrder(user.Id, "sub2_test_order_001")
	require.Equal(t, http.StatusOK, wPoll1.Code)
	assert.Equal(t, int32(1), upstreamPollCalls.Load())

	// Immediate repeat poll within cooldown skips upstream call.
	wPollThrottled := pollSub2ApiOrder(user.Id, "sub2_test_order_001")
	require.Equal(t, http.StatusOK, wPollThrottled.Code)
	assert.Equal(t, int32(1), upstreamPollCalls.Load())

	var refreshed model.User
	require.NoError(t, model.DB.First(&refreshed, user.Id).Error)
	assert.Equal(t, 0, refreshed.Quota)

	// 3. After cooldown, upstream flips to COMPLETED -> polling fulfills order atomically
	resetSub2ApiMerchantPollThrottle()
	remoteStatus = "COMPLETED"
	wPoll2 := pollSub2ApiOrder(user.Id, "sub2_test_order_001")
	require.Equal(t, http.StatusOK, wPoll2.Code)
	assert.Equal(t, int32(2), upstreamPollCalls.Load())

	require.NoError(t, model.DB.First(&refreshed, user.Id).Error)
	assert.Equal(t, 10*500000, refreshed.Quota)

	// 4. Subsequent signed webhook for same order must be idempotent (no double-credit)
	wHook := postSignedSub2ApiWebhook(t, ps, map[string]any{
		"event":        "payment.succeeded",
		"merchant_id":  ps.Sub2ApiMerchantID,
		"out_trade_no": "sub2_test_order_001",
		"status":       "COMPLETED",
		"amount":       71.5,
		"ts":           time.Now().Unix(),
	})
	require.Equal(t, http.StatusOK, wHook.Code, wHook.Body.String())

	require.NoError(t, model.DB.First(&refreshed, user.Id).Error)
	assert.Equal(t, 10*500000, refreshed.Quota)
}

func TestSub2ApiMerchantSecurityAndEdgeCases(t *testing.T) {
	user, cleanup := setupSub2ApiMerchantTestEnv(t)
	defer cleanup()
	ps := operation_setting.GetPaymentSetting()

	t.Run("webhook rejects amount mismatch without crediting quota", func(t *testing.T) {
		topUp := &model.TopUp{
			UserId:          user.Id,
			Amount:          10,
			Money:           71.5,
			TradeNo:         "sub2_mismatch_webhook",
			PaymentMethod:   model.PaymentMethodSub2ApiAlipay,
			PaymentProvider: model.PaymentProviderSub2ApiMerchant,
			CreateTime:      time.Now().Unix(),
			Status:          common.TopUpStatusPending,
		}
		require.NoError(t, topUp.Insert())

		w := postSignedSub2ApiWebhook(t, ps, map[string]any{
			"event":        "payment.succeeded",
			"merchant_id":  ps.Sub2ApiMerchantID,
			"out_trade_no": topUp.TradeNo,
			"status":       "COMPLETED",
			"amount":       1.0,
			"ts":           time.Now().Unix(),
		})
		assert.Equal(t, http.StatusConflict, w.Code)

		var u model.User
		require.NoError(t, model.DB.First(&u, user.Id).Error)
		assert.Equal(t, 0, u.Quota)
		assert.Equal(t, common.TopUpStatusPending, model.GetTopUpByTradeNo(topUp.TradeNo).Status)
	})

	t.Run("polling rejects amount mismatch without crediting quota", func(t *testing.T) {
		topUp := &model.TopUp{
			UserId:          user.Id,
			Amount:          10,
			Money:           71.5,
			TradeNo:         "sub2_mismatch_poll",
			PaymentMethod:   model.PaymentMethodSub2ApiAlipay,
			PaymentProvider: model.PaymentProviderSub2ApiMerchant,
			CreateTime:      time.Now().Unix(),
			Status:          common.TopUpStatusPending,
		}
		require.NoError(t, topUp.Insert())

		sub2ApiMerchantHTTPClient = &http.Client{
			Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
				rec := httptest.NewRecorder()
				rec.Header().Set("Content-Type", "application/json")
				resp, _ := common.Marshal(map[string]any{
					"code":    0,
					"message": "success",
					"data": map[string]any{
						"out_trade_no": topUp.TradeNo,
						"status":       "COMPLETED",
						"amount":       1.0,
						"pay_amount":   1.0,
					},
				})
				_, _ = rec.Write(resp)
				return rec.Result(), nil
			}),
		}

		resetSub2ApiMerchantPollThrottle()
		w := pollSub2ApiOrder(user.Id, topUp.TradeNo)
		require.Equal(t, http.StatusOK, w.Code)

		var body struct {
			Success bool `json:"success"`
			Data    struct {
				Status string `json:"status"`
			} `json:"data"`
		}
		require.NoError(t, common.Unmarshal(w.Body.Bytes(), &body))
		assert.Equal(t, common.TopUpStatusPending, body.Data.Status)

		var u model.User
		require.NoError(t, model.DB.First(&u, user.Id).Error)
		assert.Equal(t, 0, u.Quota)
	})

	t.Run("expired webhook marks pending order expired", func(t *testing.T) {
		topUp := &model.TopUp{
			UserId:          user.Id,
			Amount:          5,
			Money:           35.75,
			TradeNo:         "sub2_expire_hook",
			PaymentMethod:   model.PaymentMethodSub2ApiWxpay,
			PaymentProvider: model.PaymentProviderSub2ApiMerchant,
			CreateTime:      time.Now().Unix(),
			Status:          common.TopUpStatusPending,
		}
		require.NoError(t, topUp.Insert())

		w := postSignedSub2ApiWebhook(t, ps, map[string]any{
			"event":        "payment.expired",
			"merchant_id":  ps.Sub2ApiMerchantID,
			"out_trade_no": topUp.TradeNo,
			"status":       "EXPIRED",
			"amount":       35.75,
			"ts":           time.Now().Unix(),
		})
		require.Equal(t, http.StatusOK, w.Code)
		assert.Equal(t, common.TopUpStatusExpired, model.GetTopUpByTradeNo(topUp.TradeNo).Status)
	})

	t.Run("polling EXPIRED after concurrent fulfillment preserves success status", func(t *testing.T) {
		topUp := &model.TopUp{
			UserId:          user.Id,
			Amount:          5,
			Money:           35.75,
			TradeNo:         "sub2_race_expire",
			PaymentMethod:   model.PaymentMethodSub2ApiWxpay,
			PaymentProvider: model.PaymentProviderSub2ApiMerchant,
			CreateTime:      time.Now().Unix(),
			Status:          common.TopUpStatusPending,
		}
		require.NoError(t, topUp.Insert())

		sub2ApiMerchantHTTPClient = &http.Client{
			Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
				// Simulate a webhook fulfilling the order while the poll request is in flight.
				_, err := model.RechargeSub2ApiMerchant(topUp.TradeNo, "127.0.0.1")
				require.NoError(t, err)
				rec := httptest.NewRecorder()
				rec.Header().Set("Content-Type", "application/json")
				resp, _ := common.Marshal(map[string]any{
					"code":    0,
					"message": "success",
					"data": map[string]any{
						"out_trade_no": topUp.TradeNo,
						"status":       "EXPIRED",
					},
				})
				_, _ = rec.Write(resp)
				return rec.Result(), nil
			}),
		}

		resetSub2ApiMerchantPollThrottle()
		w := pollSub2ApiOrder(user.Id, topUp.TradeNo)
		require.Equal(t, http.StatusOK, w.Code)
		var body struct {
			Data struct {
				Status string `json:"status"`
			} `json:"data"`
		}
		require.NoError(t, common.Unmarshal(w.Body.Bytes(), &body))
		assert.Equal(t, common.TopUpStatusSuccess, body.Data.Status)
		assert.Equal(t, common.TopUpStatusSuccess, model.GetTopUpByTradeNo(topUp.TradeNo).Status)
	})

	t.Run("max payment money returns upper bound message key", func(t *testing.T) {
		body := []byte(`{"amount":1000}`)
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPost, "/api/user/sub2api-merchant/amount", bytes.NewReader(body))
		c.Request.Header.Set("Content-Type", "application/json")
		c.Set("id", user.Id)
		RequestSub2ApiMerchantAmount(c)

		require.Equal(t, http.StatusOK, w.Code)
		var resp map[string]any
		require.NoError(t, common.Unmarshal(w.Body.Bytes(), &resp))
		assert.Equal(t, "error", resp["message"])
		assert.Equal(t, "Payment amount cannot exceed {{max}}", resp["message_key"])
	})

	t.Run("tokens display mode charges exact whole units stored", func(t *testing.T) {
		origMode := operation_setting.GetGeneralSetting().QuotaDisplayType
		operation_setting.GetGeneralSetting().QuotaDisplayType = operation_setting.QuotaDisplayTypeTokens
		defer func() { operation_setting.GetGeneralSetting().QuotaDisplayType = origMode }()

		// 1.5 units = 750000 tokens -> normalized to 1 whole unit (500000 tokens = 7.15 CNY)
		billable, stored := normalizeSub2ApiMerchantTopUpAmount(750000)
		assert.Equal(t, int64(500000), billable)
		assert.Equal(t, int64(1), stored)

		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPost, "/api/user/sub2api-merchant/amount", bytes.NewReader([]byte(`{"amount":750000}`)))
		c.Request.Header.Set("Content-Type", "application/json")
		c.Set("id", user.Id)
		RequestSub2ApiMerchantAmount(c)

		require.Equal(t, http.StatusOK, w.Code)
		var resp map[string]any
		require.NoError(t, common.Unmarshal(w.Body.Bytes(), &resp))
		assert.Equal(t, "success", resp["message"])
		assert.Equal(t, "7.15", resp["data"])
	})
}

func readAllLimit(r *http.Request) ([]byte, error) {
	if r.Body == nil {
		return nil, nil
	}
	buf := new(bytes.Buffer)
	_, err := buf.ReadFrom(r.Body)
	return buf.Bytes(), err
}
