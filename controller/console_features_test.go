package controller

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service/authz"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/system_setting"

	"github.com/gin-gonic/gin"
	"github.com/pquerna/otp/totp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setupConsoleFeaturesTestEnv(t *testing.T) (user, otherUser, admin *model.User, cleanup func()) {
	t.Helper()
	gin.SetMode(gin.TestMode)

	origDB := model.DB
	origLogDB := model.LOG_DB
	origSQLitePath := common.SQLitePath
	origRedisEnabled := common.RedisEnabled
	origLottery := *operation_setting.GetLotterySetting()

	model.ResetHealthCaches()
	common.RedisEnabled = false
	common.SQLitePath = filepath.Join(t.TempDir(), "console-features-test.db")
	model.InitDB()
	db := model.DB
	model.LOG_DB = db
	require.NoError(t, db.AutoMigrate(
		&model.User{},
		&model.TopUp{},
		&model.TopUpRefund{},
		&model.Log{},
		&model.LotteryRecord{},
		&model.InvoiceRequest{},
		&model.SupportTicket{},
		&model.SupportTicketMessage{},
		&model.Channel{},
		&model.Ability{},
	))
	operation_setting.GetLotterySetting().Enabled = true

	user = &model.User{
		Username: "alice",
		Password: "hashedpassword",
		Role:     common.RoleCommonUser,
		Status:   common.UserStatusEnabled,
		Group:    "default",
		AffCode:  "alice1",
		Quota:    1000,
	}
	otherUser = &model.User{
		Username: "bob",
		Password: "hashedpassword",
		Role:     common.RoleCommonUser,
		Status:   common.UserStatusEnabled,
		Group:    "default",
		AffCode:  "bob002",
		Quota:    1000,
	}
	admin = &model.User{
		Username: "rootadmin",
		Password: "hashedpassword",
		Role:     common.RoleAdminUser,
		Status:   common.UserStatusEnabled,
		Group:    "default",
		AffCode:  "adm003",
		Quota:    1000,
	}
	require.NoError(t, db.Create(user).Error)
	require.NoError(t, db.Create(otherUser).Error)
	require.NoError(t, db.Create(admin).Error)

	cleanup = func() {
		model.ResetHealthCaches()
		model.DB = origDB
		model.LOG_DB = origLogDB
		common.SQLitePath = origSQLitePath
		common.RedisEnabled = origRedisEnabled
		*operation_setting.GetLotterySetting() = origLottery
	}
	return user, otherUser, admin, cleanup
}

func doJSONRequest(t *testing.T, handler gin.HandlerFunc, method, path string, user *model.User, params gin.Params, body any) *httptest.ResponseRecorder {
	t.Helper()
	var reader *bytes.Reader
	if body != nil {
		raw, err := common.Marshal(body)
		require.NoError(t, err)
		reader = bytes.NewReader(raw)
	} else {
		reader = bytes.NewReader(nil)
	}
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(method, path, reader)
	if body != nil {
		c.Request.Header.Set("Content-Type", "application/json")
	}
	if params != nil {
		c.Params = params
	}
	if user != nil {
		c.Set("id", user.Id)
		c.Set("role", user.Role)
	}
	handler(c)
	return w
}

func TestConsoleFeaturesLottery(t *testing.T) {
	user, _, _, cleanup := setupConsoleFeaturesTestEnv(t)
	defer cleanup()

	// Verify prize weights total 10000 and rare+jackpot stay at <= 3%.
	totalWeight := 0
	highTierWeight := 0
	for _, prize := range model.DefaultLotteryPrizes {
		totalWeight += prize.Weight
		if prize.Quota >= 100000 {
			highTierWeight += prize.Weight
		}
	}
	assert.Equal(t, 10000, totalWeight)
	assert.LessOrEqual(t, highTierWeight, 300)

	// Disabled setting blocks draw.
	operation_setting.GetLotterySetting().Enabled = false
	wDisabled := doJSONRequest(t, DrawLottery, http.MethodPost, "/api/user/lottery/draw", user, nil, nil)
	var respDisabled map[string]any
	require.NoError(t, common.Unmarshal(wDisabled.Body.Bytes(), &respDisabled))
	assert.Equal(t, false, respDisabled["success"])
	assert.Equal(t, "Daily lottery is currently disabled", respDisabled["message_key"])

	// Re-enable: first draw succeeds, second draw today fails with clean message.
	operation_setting.GetLotterySetting().Enabled = true
	wFirst := doJSONRequest(t, DrawLottery, http.MethodPost, "/api/user/lottery/draw", user, nil, nil)
	var respFirst struct {
		Success bool                `json:"success"`
		Data    model.LotteryRecord `json:"data"`
	}
	require.NoError(t, common.Unmarshal(wFirst.Body.Bytes(), &respFirst))
	require.True(t, respFirst.Success)
	assert.Equal(t, user.Id, respFirst.Data.UserId)

	var refreshed model.User
	require.NoError(t, model.DB.First(&refreshed, user.Id).Error)
	assert.Equal(t, 1000+respFirst.Data.PrizeQuota, refreshed.Quota)

	wSecond := doJSONRequest(t, DrawLottery, http.MethodPost, "/api/user/lottery/draw", user, nil, nil)
	var respSecond map[string]any
	require.NoError(t, common.Unmarshal(wSecond.Body.Bytes(), &respSecond))
	assert.Equal(t, false, respSecond["success"])
	assert.Equal(t, "Already drawn today", respSecond["message_key"])
}

func TestConsoleFeaturesInvoice(t *testing.T) {
	user, otherUser, admin, cleanup := setupConsoleFeaturesTestEnv(t)
	defer cleanup()

	// Seed paid top-up (100.00) and unpaid top-up (50.00, must be ignored).
	require.NoError(t, (&model.TopUp{
		UserId:     user.Id,
		Amount:     10,
		Money:      100.0,
		Currency:   "CNY",
		TradeNo:    "inv_paid_1",
		Status:     common.TopUpStatusSuccess,
		CreateTime: time.Now().Unix(),
	}).Insert())
	require.NoError(t, (&model.TopUp{
		UserId:     user.Id,
		Amount:     5,
		Money:      50.0,
		Currency:   "CNY",
		TradeNo:    "inv_pending_1",
		Status:     common.TopUpStatusPending,
		CreateTime: time.Now().Unix(),
	}).Insert())

	// Summary reflects only paid top-ups.
	wSum := doJSONRequest(t, GetInvoiceSummary, http.MethodGet, "/api/user/invoice/summary", user, nil, nil)
	var sumResp struct {
		Success bool                   `json:"success"`
		Data    []model.InvoiceSummary `json:"data"`
	}
	require.NoError(t, common.Unmarshal(wSum.Body.Bytes(), &sumResp))
	require.True(t, sumResp.Success)
	require.Len(t, sumResp.Data, 1)
	assert.Equal(t, "CNY", sumResp.Data[0].Currency)
	assert.Equal(t, 100.0, sumResp.Data[0].TotalPaid)
	assert.Equal(t, 0.0, sumResp.Data[0].UsedAmount)
	assert.Equal(t, 100.0, sumResp.Data[0].AvailableAmount)

	// Exceeding available amount is rejected.
	wOver := doJSONRequest(t, CreateInvoiceRequest, http.MethodPost, "/api/user/invoice", user, nil, map[string]any{
		"amount":   100.01,
		"currency": "CNY",
		"title":    "Acme Corp",
		"email":    "billing@acme.example",
	})
	var overResp map[string]any
	require.NoError(t, common.Unmarshal(wOver.Body.Bytes(), &overResp))
	assert.Equal(t, false, overResp["success"])
	assert.Equal(t, "Requested amount exceeds available invoiceable balance", overResp["message_key"])

	// Invalid email is rejected.
	wBadEmail := doJSONRequest(t, CreateInvoiceRequest, http.MethodPost, "/api/user/invoice", user, nil, map[string]any{
		"amount":   20,
		"currency": "CNY",
		"title":    "Acme Corp",
		"email":    "not-an-email",
	})
	var badEmailResp map[string]any
	require.NoError(t, common.Unmarshal(wBadEmail.Body.Bytes(), &badEmailResp))
	assert.Equal(t, false, badEmailResp["success"])
	assert.Equal(t, "Invalid email address", badEmailResp["message_key"])

	// Create 60.00 invoice -> succeeds, available drops to 40.00.
	wCreate := doJSONRequest(t, CreateInvoiceRequest, http.MethodPost, "/api/user/invoice", user, nil, map[string]any{
		"amount":   60,
		"currency": "CNY",
		"title":    "Acme Corp",
		"email":    "billing@acme.example",
	})
	var created struct {
		Success bool                 `json:"success"`
		Data    model.InvoiceRequest `json:"data"`
	}
	require.NoError(t, common.Unmarshal(wCreate.Body.Bytes(), &created))
	require.True(t, created.Success)
	require.Positive(t, created.Data.Id)

	// Admin listing populates username.
	wAdminList := doJSONRequest(t, ListAllInvoiceRequests, http.MethodGet, "/api/user/invoice-admin", admin, nil, nil)
	var adminList struct {
		Success bool `json:"success"`
		Data    struct {
			Items []model.InvoiceRequest `json:"items"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(wAdminList.Body.Bytes(), &adminList))
	require.True(t, adminList.Success)
	require.Len(t, adminList.Data.Items, 1)
	assert.Equal(t, "alice", adminList.Data.Items[0].Username)

	// Other user cannot cancel alice's invoice.
	wOtherCancel := doJSONRequest(t, CancelInvoiceRequest, http.MethodDelete, "/api/user/invoice/"+strconv.Itoa(created.Data.Id), otherUser, gin.Params{{Key: "id", Value: strconv.Itoa(created.Data.Id)}}, nil)
	var otherCancelResp map[string]any
	require.NoError(t, common.Unmarshal(wOtherCancel.Body.Bytes(), &otherCancelResp))
	assert.Equal(t, false, otherCancelResp["success"])

	// Owner cancels pending invoice -> available returns to 100.00.
	wCancel := doJSONRequest(t, CancelInvoiceRequest, http.MethodDelete, "/api/user/invoice/"+strconv.Itoa(created.Data.Id), user, gin.Params{{Key: "id", Value: strconv.Itoa(created.Data.Id)}}, nil)
	var cancelResp map[string]any
	require.NoError(t, common.Unmarshal(wCancel.Body.Bytes(), &cancelResp))
	assert.Equal(t, true, cancelResp["success"])

	summary, err := model.GetUserInvoiceSummary(user.Id)
	require.NoError(t, err)
	require.Len(t, summary, 1)
	assert.Equal(t, 100.0, summary[0].AvailableAmount)

	// Create again, admin marks issued; second transition to rejected must fail.
	wCreate2 := doJSONRequest(t, CreateInvoiceRequest, http.MethodPost, "/api/user/invoice", user, nil, map[string]any{
		"amount":   40,
		"currency": "CNY",
		"title":    "Acme Corp",
	})
	var created2 struct {
		Success bool                 `json:"success"`
		Data    model.InvoiceRequest `json:"data"`
	}
	require.NoError(t, common.Unmarshal(wCreate2.Body.Bytes(), &created2))
	require.True(t, created2.Success)

	idParam := gin.Params{{Key: "id", Value: strconv.Itoa(created2.Data.Id)}}
	wIssue := doJSONRequest(t, UpdateInvoiceRequestStatus, http.MethodPut, "/api/user/invoice-admin/"+strconv.Itoa(created2.Data.Id)+"/status", admin, idParam, map[string]any{
		"status":     model.InvoiceStatusIssued,
		"invoice_no": "INV-2026-0001",
	})
	var issueResp map[string]any
	require.NoError(t, common.Unmarshal(wIssue.Body.Bytes(), &issueResp))
	assert.Equal(t, true, issueResp["success"])

	wReReject := doJSONRequest(t, UpdateInvoiceRequestStatus, http.MethodPut, "/api/user/invoice-admin/"+strconv.Itoa(created2.Data.Id)+"/status", admin, idParam, map[string]any{"status": model.InvoiceStatusRejected})
	var reRejectResp map[string]any
	require.NoError(t, common.Unmarshal(wReReject.Body.Bytes(), &reRejectResp))
	assert.Equal(t, false, reRejectResp["success"])
	assert.Equal(t, "Invoice request status cannot be changed", reRejectResp["message_key"])
}

func TestConsoleFeaturesSupportTickets(t *testing.T) {
	user, otherUser, admin, cleanup := setupConsoleFeaturesTestEnv(t)
	defer cleanup()

	// Create ticket with first message.
	wCreate := doJSONRequest(t, CreateSupportTicket, http.MethodPost, "/api/user/ticket", user, nil, map[string]any{
		"title":    "Billing question",
		"category": "billing",
		"content":  "Need help with order",
	})
	var created struct {
		Success bool                `json:"success"`
		Data    model.SupportTicket `json:"data"`
	}
	require.NoError(t, common.Unmarshal(wCreate.Body.Bytes(), &created))
	require.True(t, created.Success)
	ticketIdStr := strconv.Itoa(created.Data.Id)
	idParam := gin.Params{{Key: "id", Value: ticketIdStr}}

	// Non-owner receives HTTP 403 JSON.
	wForbid := doJSONRequest(t, GetSupportTicket, http.MethodGet, "/api/user/ticket/"+ticketIdStr, otherUser, idParam, nil)
	assert.Equal(t, http.StatusForbidden, wForbid.Code)
	var forbidResp map[string]any
	require.NoError(t, common.Unmarshal(wForbid.Body.Bytes(), &forbidResp))
	assert.Equal(t, false, forbidResp["success"])

	// First admin reply transitions open -> processing.
	wAdmin1 := doJSONRequest(t, AdminReplySupportTicket, http.MethodPost, "/api/user/ticket-admin/"+ticketIdStr+"/reply", admin, idParam, map[string]any{"content": "Looking into it"})
	require.Equal(t, http.StatusOK, wAdmin1.Code)
	ticket, err := model.GetSupportTicket(created.Data.Id)
	require.NoError(t, err)
	assert.Equal(t, model.TicketStatusProcessing, ticket.Status)
	assert.Equal(t, "alice", ticket.Username)

	// Rewind timestamps, then send a 2nd admin reply: timestamps must still update.
	stale := time.Now().Unix() - 120
	require.NoError(t, model.DB.Model(&model.SupportTicket{}).Where("id = ?", created.Data.Id).Updates(map[string]any{
		"last_reply_at": stale,
		"updated_at":    stale,
	}).Error)

	wAdmin2 := doJSONRequest(t, AdminReplySupportTicket, http.MethodPost, "/api/user/ticket-admin/"+ticketIdStr+"/reply", admin, idParam, map[string]any{"content": "Follow-up answer"})
	require.Equal(t, http.StatusOK, wAdmin2.Code)
	ticket, err = model.GetSupportTicket(created.Data.Id)
	require.NoError(t, err)
	assert.Equal(t, model.TicketStatusProcessing, ticket.Status)
	assert.Greater(t, ticket.LastReplyAt, stale)
	assert.Greater(t, ticket.UpdatedAt, stale)

	// Admin list populates username.
	wList := doJSONRequest(t, ListAllSupportTickets, http.MethodGet, "/api/user/ticket-admin", admin, nil, nil)
	var listResp struct {
		Success bool `json:"success"`
		Data    struct {
			Items []model.SupportTicket `json:"items"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(wList.Body.Bytes(), &listResp))
	require.Len(t, listResp.Data.Items, 1)
	assert.Equal(t, "alice", listResp.Data.Items[0].Username)

	// Owner closes ticket; subsequent replies are rejected.
	wClose := doJSONRequest(t, CloseSupportTicket, http.MethodPut, "/api/user/ticket/"+ticketIdStr+"/close", user, idParam, nil)
	var closeResp map[string]any
	require.NoError(t, common.Unmarshal(wClose.Body.Bytes(), &closeResp))
	assert.Equal(t, true, closeResp["success"])

	wReplyClosed := doJSONRequest(t, ReplySupportTicket, http.MethodPost, "/api/user/ticket/"+ticketIdStr+"/reply", user, idParam, map[string]any{"content": "Still there?"})
	var closedResp map[string]any
	require.NoError(t, common.Unmarshal(wReplyClosed.Body.Bytes(), &closedResp))
	assert.Equal(t, false, closedResp["success"])
	assert.Equal(t, "Ticket is closed", closedResp["message_key"])

	// Admin updating nonexistent ticket returns not found.
	wMissing := doJSONRequest(t, UpdateSupportTicketStatus, http.MethodPut, "/api/user/ticket-admin/99999/status", admin, gin.Params{{Key: "id", Value: "99999"}}, map[string]any{"status": model.TicketStatusClosed})
	var missingResp map[string]any
	require.NoError(t, common.Unmarshal(wMissing.Body.Bytes(), &missingResp))
	assert.Equal(t, false, missingResp["success"])
	assert.Equal(t, "Ticket not found", missingResp["message_key"])
}

func TestUserRequestSummaryDatabaseMatrix(t *testing.T) {
	previousMaster := common.IsMasterNode
	common.IsMasterNode = true
	t.Cleanup(func() { common.IsMasterNode = previousMaster })
	previousDays := operation_setting.GetLogSetting().MaxRangeDays
	operation_setting.GetLogSetting().MaxRangeDays = 2
	t.Cleanup(func() { operation_setting.GetLogSetting().MaxRangeDays = previousDays })
	for _, tc := range []struct {
		kind, env string
		typ       common.DatabaseType
	}{
		{"sqlite", "", common.DatabaseTypeSQLite},
		{"mysql", "AUDIT_MYSQL_DSN", common.DatabaseTypeMySQL},
		{"postgres", "AUDIT_POSTGRES_DSN", common.DatabaseTypePostgreSQL},
		{"clickhouse", "AUDIT_CLICKHOUSE_DSN", common.DatabaseTypeClickHouse},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			dsn := os.Getenv(tc.env)
			if tc.env != "" && dsn == "" {
				t.Skip(tc.env + " is not configured")
			}
			mainDB, _ := newAuditTestDatabase(t, "sqlite", "")
			logDB, isolatedDSN := newAuditTestDatabase(t, tc.kind, dsn)
			useLogExportDatabases(t, mainDB, logDB, common.DatabaseTypeSQLite, tc.typ)
			if tc.typ == common.DatabaseTypeClickHouse {
				t.Setenv("LOG_SQL_DSN", isolatedDSN)
				require.NoError(t, model.InitLogDB())
			} else {
				require.NoError(t, logDB.AutoMigrate(&model.Log{}))
			}
			versionSQL := "SELECT version()"
			if tc.kind == "sqlite" {
				versionSQL = "SELECT sqlite_version()"
			}
			var version string
			require.NoError(t, model.LOG_DB.Raw(versionSQL).Scan(&version).Error)
			t.Logf("log database: %s %s", tc.kind, version)

			end := time.Now().Unix()
			start := end - 3600
			logs := []model.Log{
				{UserId: 1, CreatedAt: end - 2*86400, Type: model.LogTypeConsume, PromptTokens: 30, UseTime: 3},
				{UserId: 1, CreatedAt: start - 1, Type: model.LogTypeConsume, PromptTokens: 50, UseTime: 10},
				{UserId: 1, CreatedAt: start, Type: model.LogTypeConsume, Quota: 10},
				{UserId: 1, CreatedAt: start, Type: model.LogTypeConsume, PromptTokens: 80, CompletionTokens: 5, UseTime: 2},
				{UserId: 1, CreatedAt: end, Type: model.LogTypeConsume, TokenId: 3, TokenName: "Model test", PromptTokens: 40, CompletionTokens: 25},
				{UserId: 1, CreatedAt: end, Type: model.LogTypeConsume, TokenName: "Model test", PromptTokens: 90, UseTime: 80},
				{UserId: 1, CreatedAt: end, Type: model.LogTypeError, PromptTokens: 60, UseTime: 40},
				{UserId: 1, CreatedAt: end + 1, Type: model.LogTypeConsume, CompletionTokens: 90, UseTime: 20},
				{UserId: 1, CreatedAt: end - 3*86400, Type: model.LogTypeConsume, UseTime: 120},
				{UserId: 2, CreatedAt: end, Type: model.LogTypeConsume, PromptTokens: 1000, UseTime: 60},
			}
			for i := range logs {
				require.NoError(t, model.LOG_DB.Create(&logs[i]).Error)
			}
			query := fmt.Sprintf("start_timestamp=%d&end_timestamp=%d&user_id=2", start, end)
			own := callLogHandler(t, GetUserRequestSummary, 1, common.RoleCommonUser, query)[0]
			require.Equal(t, true, own["success"])
			assert.Equal(t, map[string]any{"prompt_tokens": 120.0, "completion_tokens": 30.0, "average_use_time": 3.75}, own["data"])
			empty := callLogHandler(t, GetUserRequestSummary, 3, common.RoleAdminUser, query)[0]
			assert.Equal(t, map[string]any{"prompt_tokens": 0.0, "completion_tokens": 0.0, "average_use_time": nil}, empty["data"])
			invalid := callLogHandler(t, GetUserRequestSummary, 1, common.RoleCommonUser, "start_timestamp=10&end_timestamp=9")[0]
			assert.Equal(t, false, invalid["success"])

			// A dedicated period avoids mixing historical overview latency with
			// the dashboard and exercises both cache accounting conventions.
			periodStart := start - 7200
			periodEnd := periodStart + 60
			for _, log := range []model.Log{
				{UserId: 1, Username: "alice", CreatedAt: periodStart, Type: model.LogTypeConsume, PromptTokens: 80, CompletionTokens: 12, Quota: 60, UseTime: 3, Other: `{"cache_tokens":30,"cache_write_tokens":10,"cache_creation_tokens_12h":6,"standard_quota":120}`},
				{UserId: 1, Username: "alice", CreatedAt: periodEnd, Type: model.LogTypeConsume, PromptTokens: 20, CompletionTokens: 8, Quota: 30, Other: `{"usage_semantic":"anthropic","cache_tokens":60,"cache_write_tokens":20,"standard_quota":80}`},
				{UserId: 1, Username: "alice", CreatedAt: periodEnd, Type: model.LogTypeConsume, PromptTokens: 10, Quota: 10, UseTime: 1, Other: `{"cache_tokens":9,"cache_write_tokens":7,"standard_quota":10}`},
				{UserId: 1, Username: "alice", CreatedAt: periodEnd, Type: model.LogTypeConsume, TokenName: "Model test", UseTime: 100, Quota: 300},
				{UserId: 1, Username: "alice", CreatedAt: periodEnd, Type: model.LogTypeError, UseTime: 80, Quota: 100},
				{UserId: 2, Username: "bob", CreatedAt: periodEnd, Type: model.LogTypeConsume, Quota: 25},
			} {
				require.NoError(t, model.LOG_DB.Create(&log).Error)
			}
			period := fmt.Sprintf("start_timestamp=%d&end_timestamp=%d", periodStart, periodEnd)
			self := callLogHandler(t, GetUserModelUsageSummary, 1, common.RoleAdminUser, period+"&username=bob&user_id=2")[0]
			require.Equal(t, true, self["success"])
			assert.Equal(t, map[string]any{
				"count": 3.0, "input_tokens": 60.0, "output_tokens": 20.0, "cache_tokens": 130.0,
				"cache_read_tokens": 99.0, "cache_write_tokens": 37.0, "quota": 100.0,
				"standard_quota": 210.0, "average_use_time": 4.0 / 3,
			}, self["data"])
			filtered := callLogHandler(t, GetAllModelUsageSummary, 3, common.RoleAdminUser, period+"&username=alice")[0]
			assert.Equal(t, self, filtered)
			all := callLogHandler(t, GetAllModelUsageSummary, 3, common.RoleAdminUser, period)[0]
			totals := all["data"].(map[string]any)
			assert.Equal(t, 4.0, totals["count"])
			assert.Equal(t, 125.0, totals["quota"])
			assert.Nil(t, totals["standard_quota"], "old logs have no verified standard amount")
			assert.Equal(t, 4.0/3, totals["average_use_time"], "untimed billing entries do not dilute request duration")
			missing := callLogHandler(t, GetUserModelUsageSummary, 3, common.RoleCommonUser, period)[0]["data"].(map[string]any)
			assert.Zero(t, missing["count"])
			assert.Nil(t, missing["average_use_time"])
			assert.Nil(t, missing["standard_quota"])
			tooLong := callLogHandler(t, GetUserModelUsageSummary, 1, common.RoleCommonUser, "start_timestamp=1&end_timestamp=9999999999")[0]
			assert.Equal(t, false, tooLong["success"])
		})
	}
}

func TestConsoleFeaturesChannelAndModelHealth(t *testing.T) {
	user, _, admin, cleanup := setupConsoleFeaturesTestEnv(t)
	defer cleanup()

	chEnabled := &model.Channel{Name: "Primary-US", Status: common.ChannelStatusEnabled, Key: "sk-secret", ResponseTime: 320}
	chDisabled := &model.Channel{Name: "Backup-EU", Status: common.ChannelStatusAutoDisabled, Key: "sk-secret-2", ResponseTime: 900}
	require.NoError(t, model.DB.Create(chEnabled).Error)
	require.NoError(t, model.DB.Create(chDisabled).Error)

	require.NoError(t, model.DB.Create(&model.Ability{Group: "default", Model: "gpt-4o", ChannelId: chEnabled.Id, Enabled: true}).Error)
	require.NoError(t, model.DB.Create(&model.Ability{Group: "default", Model: "gpt-4o", ChannelId: chDisabled.Id, Enabled: false}).Error)

	now := time.Now().Unix()
	logs := []model.Log{
		{UserId: user.Id, CreatedAt: now - 60, Type: model.LogTypeConsume, ModelName: "gpt-4o", UseTime: 2, ChannelId: chEnabled.Id},
		{UserId: user.Id, CreatedAt: now - 30, Type: model.LogTypeConsume, ModelName: "gpt-4o", UseTime: 4, ChannelId: chEnabled.Id},
		{UserId: user.Id, CreatedAt: now - 20, Type: model.LogTypeError, ModelName: "claude-broken", UseTime: 0, ChannelId: chDisabled.Id},
		{UserId: user.Id, CreatedAt: now - 10, Type: model.LogTypeError, ModelName: "", UseTime: 0, ChannelId: chDisabled.Id},
	}
	for i := range logs {
		require.NoError(t, model.LOG_DB.Create(&logs[i]).Error)
	}

	model.ResetHealthCaches()
	wChan := doJSONRequest(t, GetChannelStatus, http.MethodGet, "/api/channels/status", user, nil, nil)
	var chanResp struct {
		Success bool                  `json:"success"`
		Data    []model.ChannelHealth `json:"data"`
	}
	require.NoError(t, common.Unmarshal(wChan.Body.Bytes(), &chanResp))
	require.True(t, chanResp.Success)
	require.Len(t, chanResp.Data, 2)
	assert.Equal(t, chEnabled.Name, chanResp.Data[0].Name)
	assert.Equal(t, chDisabled.Name, chanResp.Data[1].Name)
	assert.Equal(t, common.ChannelStatusEnabled, chanResp.Data[0].Status)
	assert.Equal(t, 1, chanResp.Data[0].ModelCount)
	assert.Equal(t, float64(3000), chanResp.Data[0].AvgLatencyMs)
	require.NotNil(t, chanResp.Data[0].SuccessRate)
	assert.Equal(t, float64(100), *chanResp.Data[0].SuccessRate)
	assert.Zero(t, chanResp.Data[0].Requests, "non-admin callers must not receive raw site-wide request counts")
	assert.Zero(t, chanResp.Data[0].Successes)
	require.NotEmpty(t, chanResp.Data[0].Series)
	for _, bucket := range chanResp.Data[0].Series {
		assert.Zero(t, bucket.Requests, "non-admin bucket series must redact request counts")
		assert.Zero(t, bucket.Successes, "non-admin bucket series must redact success counts")
	}
	assert.Equal(t, common.ChannelStatusAutoDisabled, chanResp.Data[1].Status)
	assert.Equal(t, 1, chanResp.Data[1].ModelCount)
	require.NotNil(t, chanResp.Data[1].SuccessRate)
	assert.Equal(t, float64(0), *chanResp.Data[1].SuccessRate)
	assert.Zero(t, chanResp.Data[1].Requests)
	assert.Zero(t, chanResp.Data[1].Successes)

	// Admin callers hitting the same cached window still receive raw volume counts alongside series buckets.
	wAdminChan := doJSONRequest(t, GetChannelStatus, http.MethodGet, "/api/channels/status", admin, nil, nil)
	var adminChanResp struct {
		Success bool                  `json:"success"`
		Data    []model.ChannelHealth `json:"data"`
	}
	require.NoError(t, common.Unmarshal(wAdminChan.Body.Bytes(), &adminChanResp))
	require.True(t, adminChanResp.Success)
	require.Len(t, adminChanResp.Data, 2)
	assert.Equal(t, int64(2), adminChanResp.Data[0].Requests)
	assert.Equal(t, int64(2), adminChanResp.Data[0].Successes)
	var adminBucketReqs int64
	for _, bucket := range adminChanResp.Data[0].Series {
		adminBucketReqs += bucket.Requests
	}
	assert.Equal(t, int64(2), adminBucketReqs)
	assert.Equal(t, int64(2), adminChanResp.Data[1].Requests)
	assert.Equal(t, int64(0), adminChanResp.Data[1].Successes)

	// Unsupported hours parameter is rejected.
	wBadHours := doJSONRequest(t, GetChannelStatus, http.MethodGet, "/api/channels/status?hours=999", user, nil, nil)
	assert.Equal(t, http.StatusBadRequest, wBadHours.Code)

	// Window parameter isolates older traffic into separate cache entries.
	require.NoError(t, model.LOG_DB.Create(&model.Log{
		UserId: admin.Id, CreatedAt: now - 10*3600, Type: model.LogTypeError, ModelName: "gpt-4o", ChannelId: chEnabled.Id,
	}).Error)
	model.ResetHealthCaches()
	wSix := doJSONRequest(t, GetChannelStatus, http.MethodGet, "/api/channels/status?hours=6", admin, nil, nil)
	var sixResp struct {
		Success bool                  `json:"success"`
		Data    []model.ChannelHealth `json:"data"`
	}
	require.NoError(t, common.Unmarshal(wSix.Body.Bytes(), &sixResp))
	require.True(t, sixResp.Success)
	require.Len(t, sixResp.Data, 2)
	assert.Equal(t, int64(2), sixResp.Data[0].Requests)
	wDay := doJSONRequest(t, GetChannelStatus, http.MethodGet, "/api/channels/status?hours=24", admin, nil, nil)
	var dayResp struct {
		Success bool                  `json:"success"`
		Data    []model.ChannelHealth `json:"data"`
	}
	require.NoError(t, common.Unmarshal(wDay.Body.Bytes(), &dayResp))
	require.True(t, dayResp.Success)
	require.Len(t, dayResp.Data, 2)
	assert.Equal(t, int64(3), dayResp.Data[0].Requests)
	assert.GreaterOrEqual(t, len(dayResp.Data[0].Series), 2)

	wModel := doJSONRequest(t, GetModelStatus, http.MethodGet, "/api/channels/model-status", user, nil, nil)
	var modelResp struct {
		Success bool                `json:"success"`
		Data    []model.ModelHealth `json:"data"`
	}
	require.NoError(t, common.Unmarshal(wModel.Body.Bytes(), &modelResp))
	require.True(t, modelResp.Success)
	// Empty model_name row must be excluded.
	require.Len(t, modelResp.Data, 2)

	byModel := map[string]model.ModelHealth{}
	for _, row := range modelResp.Data {
		byModel[row.ModelName] = row
	}
	assert.Equal(t, float64(3), byModel["gpt-4o"].AvgLatencySeconds)
	assert.Equal(t, float64(3000), byModel["gpt-4o"].AvgLatencyMs)
	assert.Equal(t, float64(0), byModel["claude-broken"].AvgLatencySeconds)
	assert.Equal(t, float64(0), byModel["claude-broken"].AvgLatencyMs)
}

func TestSecurityBatch2Hardening(t *testing.T) {
	user, _, admin, cleanup := setupConsoleFeaturesTestEnv(t)
	defer cleanup()
	require.NoError(t, model.DB.AutoMigrate(&model.Option{}, &model.TwoFA{}, &model.CasbinRule{}, &model.AuthzRole{}))
	prevMaster := common.IsMasterNode
	common.IsMasterNode = true
	t.Cleanup(func() { common.IsMasterNode = prevMaster })
	require.NoError(t, authz.Init(model.DB))
	common.OptionMapRWMutex.Lock()
	prevOptionMap := common.OptionMap
	common.OptionMap = map[string]string{}
	common.OptionMapRWMutex.Unlock()
	t.Cleanup(func() {
		common.OptionMapRWMutex.Lock()
		common.OptionMap = prevOptionMap
		common.OptionMapRWMutex.Unlock()
	})

	// 1. PAT scope check on GET /api/user/ticket/:id prevents reading other users'
	// tickets when the admin PAT lacks support_ticket:read.
	ticket := &model.SupportTicket{UserId: user.Id, Title: "Private billing question", Category: "billing", Status: model.TicketStatusOpen}
	require.NoError(t, model.CreateSupportTicket(ticket, "Please check invoice"))
	ticketIDStr := strconv.Itoa(ticket.Id)

	wNoScope := httptest.NewRecorder()
	cNoScope, _ := gin.CreateTestContext(wNoScope)
	cNoScope.Request = httptest.NewRequest(http.MethodGet, "/api/user/ticket/"+ticketIDStr, nil)
	cNoScope.Params = gin.Params{{Key: "id", Value: ticketIDStr}}
	cNoScope.Set("id", admin.Id)
	cNoScope.Set("role", admin.Role)
	cNoScope.Set("use_access_token", true)
	cNoScope.Set("access_token_scopes", []string{"wallet:read"})
	GetSupportTicket(cNoScope)
	assert.Equal(t, http.StatusForbidden, wNoScope.Code)

	wWithScope := httptest.NewRecorder()
	cWithScope, _ := gin.CreateTestContext(wWithScope)
	cWithScope.Request = httptest.NewRequest(http.MethodGet, "/api/user/ticket/"+ticketIDStr, nil)
	cWithScope.Params = gin.Params{{Key: "id", Value: ticketIDStr}}
	cWithScope.Set("id", admin.Id)
	cWithScope.Set("role", admin.Role)
	cWithScope.Set("use_access_token", true)
	cWithScope.Set("access_token_scopes", []string{"support_ticket:read"})
	GetSupportTicket(cWithScope)
	assert.Equal(t, http.StatusOK, wWithScope.Code)

	// 2. GET /api/option/waffo-pancake/catalog rejects private_key in URL query.
	wLeak := httptest.NewRecorder()
	cLeak, _ := gin.CreateTestContext(wLeak)
	cLeak.Request = httptest.NewRequest(http.MethodGet, "/api/option/waffo-pancake/catalog?merchant_id=m1&private_key=secret-key", nil)
	ListWaffoPancakeCatalog(cLeak)
	assert.Contains(t, wLeak.Body.String(), `"message":"error"`)
	assert.Equal(t, "no-store", wLeak.Header().Get("Cache-Control"))

	// 3. Overseas legal documents publish when ICPLicense is empty, and
	// ConfirmPaymentCompliance requires published legal docs first.
	legal := system_setting.GetLegalSettings()
	prevLegal := *legal
	t.Cleanup(func() { *legal = prevLegal })
	legal.OperatorName = ""
	legal.ContactEmail = ""
	legal.ICPLicense = ""
	assert.False(t, system_setting.HasPublishedLegalDocs())

	wCompBlocked := doJSONRequest(t, ConfirmPaymentCompliance, http.MethodPost, "/api/option/payment_compliance", admin, nil, map[string]any{"confirmed": true})
	assert.Contains(t, wCompBlocked.Body.String(), `"success":false`)

	legal.OperatorName = "Global AI Corp"
	legal.ContactEmail = "support@globalai.example"
	legal.ICPLicense = ""
	assert.True(t, system_setting.HasPublishedLegalDocs())
	assert.Contains(t, system_setting.EffectiveUserAgreement(), "Global AI Corp")
	assert.NotContains(t, system_setting.EffectiveUserAgreement(), "【ICP备案号】")

	// 4. Sensitive options are encrypted at rest in DB and decrypted on load.
	prevConfigured := common.CryptoSecretConfigured
	prevSecret := common.CryptoSecret
	common.CryptoSecretConfigured = true
	common.CryptoSecret = "test-at-rest-encryption-secret"
	t.Cleanup(func() {
		common.CryptoSecretConfigured = prevConfigured
		common.CryptoSecret = prevSecret
	})
	require.NoError(t, model.UpdateOption("EpayKey", "epay-super-secret"))
	var storedOpt model.Option
	require.NoError(t, model.DB.Where("`key` = ?", "EpayKey").First(&storedOpt).Error)
	assert.NotEqual(t, "epay-super-secret", storedOpt.Value)
	assert.True(t, strings.HasPrefix(storedOpt.Value, "enc:v1:"))
	common.OptionMapRWMutex.Lock()
	common.OptionMap["EpayKey"] = ""
	common.OptionMapRWMutex.Unlock()
	require.NoError(t, model.LoadOptionsFromDatabase())
	common.OptionMapRWMutex.RLock()
	loadedEpayKey := common.OptionMap["EpayKey"]
	common.OptionMapRWMutex.RUnlock()
	assert.Equal(t, "epay-super-secret", loadedEpayKey)

	// 5. TwoFA.ValidateTOTPAndUpdateUsage rejects replay within the same step.
	key, err := common.GenerateTOTPSecret(user.Username)
	require.NoError(t, err)
	twoFA := &model.TwoFA{UserId: user.Id, Secret: key.Secret(), IsEnabled: true}
	require.NoError(t, model.DB.Create(twoFA).Error)
	code, err := totp.GenerateCode(key.Secret(), time.Now())
	require.NoError(t, err)
	ok, err := twoFA.ValidateTOTPAndUpdateUsage(code)
	require.NoError(t, err)
	assert.True(t, ok)
	okReplay, err := twoFA.ValidateTOTPAndUpdateUsage(code)
	require.NoError(t, err)
	assert.False(t, okReplay, "replaying the same 30s TOTP code must be rejected")

	// 6. Batch 3: health endpoints, case-insensitive substring ticket search,
	// and subscription plan duration validation.
	wHealth := httptest.NewRecorder()
	cHealth, _ := gin.CreateTestContext(wHealth)
	cHealth.Request = httptest.NewRequest(http.MethodGet, "/healthz", nil)
	Healthz(cHealth)
	assert.Equal(t, http.StatusOK, wHealth.Code)

	wReady := httptest.NewRecorder()
	cReady, _ := gin.CreateTestContext(wReady)
	cReady.Request = httptest.NewRequest(http.MethodGet, "/readyz", nil)
	Readyz(cReady)
	assert.Equal(t, http.StatusOK, wReady.Code)

	tickets, total, err := model.ListUserSupportTickets(user.Id, &common.PageInfo{Page: 1, PageSize: 10}, model.SupportTicketFilter{Keyword: "INVOICE"})
	require.NoError(t, err)
	assert.Equal(t, int64(1), total)
	require.Len(t, tickets, 1)
	assert.Equal(t, ticket.Id, tickets[0].Id)

	assert.Error(t, validateSubscriptionPlanDuration("bogus", 0))
	assert.Error(t, validateSubscriptionPlanDuration(model.SubscriptionDurationCustom, 0))
	assert.NoError(t, validateSubscriptionPlanDuration(model.SubscriptionDurationCustom, 3600))
	assert.NoError(t, validateSubscriptionPlanDuration(model.SubscriptionDurationMonth, 0))

	// 7. Legal documents MUST NOT fall back to common.SystemName when OperatorName
	// is empty; both OperatorName and ContactEmail are required to publish.
	prevSystemName := common.SystemName
	common.SystemName = "Acme Gateway"
	t.Cleanup(func() { common.SystemName = prevSystemName })
	legal.OperatorName = ""
	legal.ContactEmail = "support@acme.example"
	legal.ICPLicense = ""
	assert.False(t, system_setting.HasPublishedLegalDocs())
	assert.Empty(t, system_setting.EffectiveUserAgreement())
	assert.Empty(t, system_setting.LegalDocsVersion())

	// 8. AdminCompleteTopUp and AdminRefundTopUp reject PAT authentication.
	for _, tc := range []struct {
		name    string
		handler gin.HandlerFunc
		path    string
	}{
		{"complete", AdminCompleteTopUp, "/api/topup/admin/complete"},
		{"refund", AdminRefundTopUp, "/api/topup/admin/refund"},
	} {
		t.Run("pat_blocked_"+tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest(http.MethodPost, tc.path, strings.NewReader(`{"trade_no":"ord-1"}`))
			c.Request.Header.Set("Content-Type", "application/json")
			c.Set("id", admin.Id)
			c.Set("role", admin.Role)
			c.Set("use_access_token", true)
			tc.handler(c)
			assert.Equal(t, http.StatusForbidden, w.Code)
		})
	}

	// 9. Self-deletion blocks on pending invoice requests, and once cleared
	// purges credentials/tokens and scrubs PII before soft-deleting.
	require.NoError(t, model.DB.AutoMigrate(&model.UserSession{}, &model.UserAccessToken{}, &model.Token{}, &model.SubscriptionOrder{}, &model.UserSubscription{}, &model.DeletedIdentityHash{}))
	delUser := &model.User{
		Username:    "pii_delete_user",
		DisplayName: "Alice Real Name",
		Email:       "alice.pii@example.com",
		Password:    "hashedpassword",
		Role:        common.RoleCommonUser,
		Status:      common.UserStatusEnabled,
		Group:       "default",
		AffCode:     "del009",
		AuthVersion: 1,
	}
	require.NoError(t, model.DB.Create(delUser).Error)
	require.NoError(t, model.DB.Create(&model.Token{
		UserId: delUser.Id,
		Key:    "sk-del-test-token-key",
		Name:   "default",
	}).Error)
	require.NoError(t, model.DB.Create(&model.TwoFA{
		UserId:    delUser.Id,
		Secret:    "JBSWY3DPEHPK3PXP",
		IsEnabled: true,
	}).Error)
	pendingInv := &model.InvoiceRequest{
		UserId:      delUser.Id,
		Currency:    "CNY",
		InvoiceType: model.InvoiceTypePersonal,
		Title:       "Alice",
		Amount:      10,
		Status:      model.InvoiceStatusPending,
	}
	require.NoError(t, model.DB.Create(pendingInv).Error)

	now := time.Now().Unix()
	require.NoError(t, model.CreateUserSession(&model.UserSession{
		SID:             "del-test-session",
		UserID:          delUser.Id,
		Version:         1,
		UserAuthVersion: delUser.AuthVersion,
		Status:          model.UserSessionStatusActive,
		RefreshHash:     "del-test-refresh-hash",
		LoginMethod:     "password",
		LastActiveAt:    now,
		ExpiresAt:       now + 3600,
	}))
	identity := model.AuthSessionIdentity{
		UserID:          delUser.Id,
		SessionID:       "del-test-session",
		UserAuthVersion: delUser.AuthVersion,
		SessionVersion:  1,
	}
	_, err = model.DeleteUserForSession(identity)
	require.ErrorIs(t, err, model.ErrAccountHasPendingFinancialRecords)

	require.NoError(t, model.DB.Model(pendingInv).Update("status", model.InvoiceStatusCancelled).Error)
	_, err = model.DeleteUserForSession(identity)
	require.NoError(t, err)

	var deletedRow model.User
	require.NoError(t, model.DB.Unscoped().First(&deletedRow, delUser.Id).Error)
	assert.True(t, deletedRow.DeletedAt.Valid)
	assert.Empty(t, deletedRow.Email)
	assert.Empty(t, deletedRow.DisplayName)
	assert.Empty(t, deletedRow.Password)
	assert.True(t, strings.HasPrefix(deletedRow.Username, "deleted_"))

	var remTokens, remTwoFA int64
	require.NoError(t, model.DB.Unscoped().Model(&model.Token{}).Where("user_id = ?", delUser.Id).Count(&remTokens).Error)
	require.NoError(t, model.DB.Unscoped().Model(&model.TwoFA{}).Where("user_id = ?", delUser.Id).Count(&remTwoFA).Error)
	assert.Zero(t, remTokens)
	assert.Zero(t, remTwoFA)

	// 10. Register enforces server-side legal_consent_agreed and separate
	// cross_border_consent_agreed when legal docs are published, records docs_version,
	// and SecurityHeaders emits baseline Content-Security-Policy.
	legal.OperatorName = "Acme Gateway Co., Ltd."
	legal.ContactEmail = "support@acme.example"
	require.True(t, system_setting.HasPublishedLegalDocs())
	assert.Contains(t, system_setting.EffectivePrivacyPolicy(), "开票信息")
	assert.Contains(t, system_setting.EffectivePrivacyPolicy(), "向境外提供个人信息")
	docsVersion := system_setting.LegalDocsVersion()
	assert.Len(t, docsVersion, 16)

	prevReg, prevPwdReg, prevEmailVerify := common.RegisterEnabled, common.PasswordRegisterEnabled, common.EmailVerificationEnabled
	common.RegisterEnabled, common.PasswordRegisterEnabled, common.EmailVerificationEnabled = true, true, false
	t.Cleanup(func() {
		common.RegisterEnabled = prevReg
		common.PasswordRegisterEnabled = prevPwdReg
		common.EmailVerificationEnabled = prevEmailVerify
	})
	wNoConsent := httptest.NewRecorder()
	cNoConsent, _ := gin.CreateTestContext(wNoConsent)
	cNoConsent.Request = httptest.NewRequest(http.MethodPost, "/api/user/register", strings.NewReader(`{"username":"consent_u1","password":"StrongPass123!"}`))
	cNoConsent.Request.Header.Set("Content-Type", "application/json")
	Register(cNoConsent)
	assert.Contains(t, wNoConsent.Body.String(), `"success":false`)
	assert.Contains(t, wNoConsent.Body.String(), `Please agree to the User Agreement`)

	wNoCrossBorder := httptest.NewRecorder()
	cNoCrossBorder, _ := gin.CreateTestContext(wNoCrossBorder)
	cNoCrossBorder.Request = httptest.NewRequest(http.MethodPost, "/api/user/register", strings.NewReader(`{"username":"consent_u1b","password":"StrongPass123!","legal_consent_agreed":true}`))
	cNoCrossBorder.Request.Header.Set("Content-Type", "application/json")
	Register(cNoCrossBorder)
	assert.Contains(t, wNoCrossBorder.Body.String(), `"success":false`)
	assert.Contains(t, wNoCrossBorder.Body.String(), `Please agree to the cross-border data transfer notice`)

	wWithConsent := httptest.NewRecorder()
	cWithConsent, _ := gin.CreateTestContext(wWithConsent)
	cWithConsent.Request = httptest.NewRequest(http.MethodPost, "/api/user/register", strings.NewReader(`{"username":"consent_u2","password":"StrongPass123!","legal_consent_agreed":true,"cross_border_consent_agreed":true}`))
	cWithConsent.Request.Header.Set("Content-Type", "application/json")
	Register(cWithConsent)
	assert.Contains(t, wWithConsent.Body.String(), `"success":true`)

	secRouter := gin.New()
	secRouter.Use(middleware.SecurityHeaders())
	secRouter.GET("/ping", func(c *gin.Context) { c.String(http.StatusOK, "ok") })
	wSec := httptest.NewRecorder()
	secRouter.ServeHTTP(wSec, httptest.NewRequest(http.MethodGet, "/ping", nil))
	assert.Contains(t, wSec.Header().Get("Content-Security-Policy"), "default-src 'self'")
	assert.Contains(t, wSec.Header().Get("Content-Security-Policy"), "object-src 'none'")
}

func TestLegacySupportTicketPaginationAndReadProgress(t *testing.T) {
	user, _, admin, cleanup := setupConsoleFeaturesTestEnv(t)
	defer cleanup()
	ticket := &model.SupportTicket{UserId: user.Id, Title: "History"}
	require.NoError(t, model.CreateSupportTicket(ticket, "first"))
	last := time.Now().Unix() - 30
	replies := make([]model.SupportTicketMessage, model.MaxMessagesPerTicket)
	for i := range replies {
		replies[i] = model.SupportTicketMessage{TicketId: ticket.Id, UserId: admin.Id, IsAdmin: true, Content: strconv.Itoa(i + 2), CreatedAt: last}
	}
	require.NoError(t, model.DB.CreateInBatches(&replies, 50).Error)
	require.NoError(t, model.DB.Model(ticket).Updates(map[string]any{"last_reply_by_admin": true, "last_reply_at": last}).Error)
	id := strconv.Itoa(ticket.Id)
	read := func(query string) ([]model.SupportTicketMessage, bool) {
		w := doJSONRequest(t, GetSupportTicket, http.MethodGet, "/api/user/ticket/"+id+query, user, gin.Params{{Key: "id", Value: id}}, nil)
		var resp struct {
			Success bool `json:"success"`
			Data    struct {
				Messages []model.SupportTicketMessage `json:"messages"`
				HasMore  bool                         `json:"has_more"`
			} `json:"data"`
		}
		require.NoError(t, common.Unmarshal(w.Body.Bytes(), &resp))
		require.True(t, resp.Success)
		return resp.Data.Messages, resp.Data.HasMore
	}
	older, more := read("?offset=0&limit=1")
	require.Len(t, older, 1)
	assert.Equal(t, "first", older[0].Content)
	assert.True(t, more)
	stored, err := model.GetSupportTicket(ticket.Id)
	require.NoError(t, err)
	assert.Zero(t, stored.UserLastReadAt)
	latest, more := read("")
	require.Len(t, latest, model.MaxMessagesPerTicket)
	assert.True(t, more)
	assert.Equal(t, "2", latest[0].Content)
	assert.Equal(t, "201", latest[len(latest)-1].Content)
	stored, err = model.GetSupportTicket(ticket.Id)
	require.NoError(t, err)
	assert.Equal(t, last, stored.UserLastReadAt)
	history, more := read("?before_id=" + strconv.Itoa(latest[0].Id))
	assert.False(t, more)
	assert.Equal(t, older, history)
	stored, err = model.GetSupportTicket(ticket.Id)
	require.NoError(t, err)
	assert.Equal(t, last, stored.UserLastReadAt)
}
