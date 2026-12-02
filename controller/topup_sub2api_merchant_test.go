package controller

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/operation_setting"

	"github.com/gin-gonic/gin"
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
	origPS := *operation_setting.GetPaymentSetting()
	origClient := sub2ApiMerchantHTTPClient

	common.RedisEnabled = false
	common.SQLitePath = filepath.Join(t.TempDir(), "sub2api-merchant-test.db")
	model.InitDB()
	db := model.DB
	model.LOG_DB = db
	if err := db.AutoMigrate(&model.User{}, &model.TopUp{}, &model.Log{}); err != nil {
		t.Fatalf("automigrate: %v", err)
	}
	common.QuotaPerUnit = 500000
	operation_setting.Price = 7.15

	user := &model.User{
		Username: "paytester",
		Password: "hashedpassword",
		Role:     common.RoleCommonUser,
		Status:   common.UserStatusEnabled,
		Group:    "default",
		Quota:    0,
	}
	if err := db.Create(user).Error; err != nil {
		t.Fatalf("create user: %v", err)
	}

	ps := operation_setting.GetPaymentSetting()
	ps.ComplianceConfirmed = true
	ps.ComplianceTermsVersion = operation_setting.CurrentComplianceTermsVersion
	ps.Sub2ApiMerchantEnabled = true
	ps.Sub2ApiMerchantID = "newapi-site"
	ps.Sub2ApiMerchantSecret = "super-test-secret-0123456789abcdef"
	ps.Sub2ApiMerchantAlipay = true
	ps.Sub2ApiMerchantWxpay = true
	ps.Sub2ApiMerchantMinTopUp = 1

	cleanup := func() {
		model.DB = origDB
		model.LOG_DB = origLogDB
		common.SQLitePath = origSQLitePath
		common.RedisEnabled = origRedisEnabled
		common.QuotaPerUnit = origQuotaPerUnit
		operation_setting.Price = origPrice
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

	if err := VerifySub2ApiMerchantSignature(secret, ts, sig, body, now.Add(120*time.Second)); err != nil {
		t.Fatalf("expected valid signature, got error: %v", err)
	}
	if err := VerifySub2ApiMerchantSignature(secret, ts, sig, body, now.Add(301*time.Second)); err == nil {
		t.Fatalf("expected stale timestamp error")
	}
	if err := VerifySub2ApiMerchantSignature(secret, ts, "deadbeef", body, now); err == nil {
		t.Fatalf("expected invalid signature error")
	}
}

type roundTripperFunc func(*http.Request) (*http.Response, error)

func (f roundTripperFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestSub2ApiMerchantPayPollingAndWebhookIdempotency(t *testing.T) {
	user, cleanup := setupSub2ApiMerchantTestEnv(t)
	defer cleanup()

	ps := operation_setting.GetPaymentSetting()
	remoteStatus := "PENDING"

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
			if err := json.Unmarshal(rawBody, &req); err != nil {
				t.Errorf("unmarshal upstream create order: %v", err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if req.PayMethod != "wxpay" {
				t.Errorf("expected pay_method=wxpay, got %q", req.PayMethod)
			}
			if req.Amount != 71.5 {
				t.Errorf("expected amount=71.5, got %v", req.Amount)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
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
			return
		}
		if r.Method == http.MethodGet && r.URL.Path == "/api/v1/merchant/payment/orders/sub2_test_order_001" {
			_ = json.NewEncoder(w).Encode(map[string]any{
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
			return
		}
		w.WriteHeader(http.StatusNotFound)
	})

	ps.Sub2ApiMerchantBaseURL = "https://wende-ai.cn"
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

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	var payResp struct {
		Message string `json:"message"`
		Data    struct {
			TradeNo string `json:"trade_no"`
			QRCode  string `json:"qr_code"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &payResp); err != nil {
		t.Fatalf("decode pay response: %v", err)
	}
	if payResp.Message != "success" || payResp.Data.TradeNo != "sub2_test_order_001" {
		t.Fatalf("unexpected pay response: %+v", payResp)
	}

	// 2. Poll while still PENDING -> no quota credited yet
	wPoll1 := httptest.NewRecorder()
	cPoll1, _ := gin.CreateTestContext(wPoll1)
	cPoll1.Request = httptest.NewRequest(http.MethodGet, "/api/user/sub2api-merchant/order/sub2_test_order_001", nil)
	cPoll1.Params = gin.Params{{Key: "trade_no", Value: "sub2_test_order_001"}}
	cPoll1.Set("id", user.Id)
	GetSub2ApiMerchantOrderStatus(cPoll1)

	var refreshed model.User
	if err := model.DB.First(&refreshed, user.Id).Error; err != nil {
		t.Fatalf("query user: %v", err)
	}
	if refreshed.Quota != 0 {
		t.Fatalf("expected 0 quota while PENDING, got %d", refreshed.Quota)
	}

	// 3. Upstream flips to COMPLETED -> polling fulfills order atomically
	remoteStatus = "COMPLETED"
	wPoll2 := httptest.NewRecorder()
	cPoll2, _ := gin.CreateTestContext(wPoll2)
	cPoll2.Request = httptest.NewRequest(http.MethodGet, "/api/user/sub2api-merchant/order/sub2_test_order_001", nil)
	cPoll2.Params = gin.Params{{Key: "trade_no", Value: "sub2_test_order_001"}}
	cPoll2.Set("id", user.Id)
	GetSub2ApiMerchantOrderStatus(cPoll2)

	if err := model.DB.First(&refreshed, user.Id).Error; err != nil {
		t.Fatalf("query user after fulfillment: %v", err)
	}
	if refreshed.Quota != 10*500000 {
		t.Fatalf("expected quota %d, got %d", 10*500000, refreshed.Quota)
	}

	// 4. Subsequent signed webhook for same order must be idempotent (no double-credit!)
	notifyBody, _ := json.Marshal(map[string]any{
		"event":        "payment.succeeded",
		"merchant_id":  ps.Sub2ApiMerchantID,
		"out_trade_no": "sub2_test_order_001",
		"status":       "COMPLETED",
		"amount":       71.5,
		"ts":           time.Now().Unix(),
	})
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	sig := SignSub2ApiMerchantPayload(ps.Sub2ApiMerchantSecret, ts, notifyBody)

	wHook := httptest.NewRecorder()
	cHook, _ := gin.CreateTestContext(wHook)
	cHook.Request = httptest.NewRequest(http.MethodPost, "/api/user/sub2api-merchant/notify", bytes.NewReader(notifyBody))
	cHook.Request.Header.Set("Content-Type", "application/json")
	cHook.Request.Header.Set("X-Merchant-Id", ps.Sub2ApiMerchantID)
	cHook.Request.Header.Set("X-Timestamp", ts)
	cHook.Request.Header.Set("X-Signature", sig)
	Sub2ApiMerchantNotify(cHook)

	if wHook.Code != http.StatusOK {
		t.Fatalf("expected 200 for idempotent webhook, got %d: %s", wHook.Code, wHook.Body.String())
	}
	if err := model.DB.First(&refreshed, user.Id).Error; err != nil {
		t.Fatalf("query user after duplicate webhook: %v", err)
	}
	if refreshed.Quota != 10*500000 {
		t.Fatalf("double credit detected! expected %d, got %d", 10*500000, refreshed.Quota)
	}
}

func readAllLimit(r *http.Request) ([]byte, error) {
	if r.Body == nil {
		return nil, nil
	}
	buf := new(bytes.Buffer)
	_, err := buf.ReadFrom(r.Body)
	return buf.Bytes(), err
}
