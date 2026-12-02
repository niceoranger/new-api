package controller

import (
	"bytes"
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

func TestConsoleFeaturesChannelAndModelHealth(t *testing.T) {
	user, _, _, cleanup := setupConsoleFeaturesTestEnv(t)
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
	assert.Equal(t, common.ChannelStatusEnabled, chanResp.Data[0].Status)
	assert.Equal(t, int64(2), chanResp.Data[0].Successes)
	assert.Equal(t, common.ChannelStatusAutoDisabled, chanResp.Data[1].Status)
	assert.Equal(t, int64(2), chanResp.Data[1].Requests)
	assert.Equal(t, int64(0), chanResp.Data[1].Successes)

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
