package controller

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestSystemTaskListFiltersAndPaginationResponse(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	previousDB := model.DB
	model.DB = db
	t.Cleanup(func() {
		model.DB = previousDB
		require.NoError(t, sqlDB.Close())
	})
	require.NoError(t, db.AutoMigrate(&model.SystemTask{}))
	require.NoError(t, db.Create(&[]model.SystemTask{
		{TaskID: "older", Type: model.SystemTaskTypeModelUpdate, Status: model.SystemTaskStatusFailed},
		{TaskID: "newer", Type: model.SystemTaskTypeModelUpdate, Status: model.SystemTaskStatusFailed},
		{TaskID: "other-status", Type: model.SystemTaskTypeModelUpdate, Status: model.SystemTaskStatusSucceeded},
		{TaskID: "other-type", Type: model.SystemTaskTypeChannelTest, Status: model.SystemTaskStatusFailed},
	}).Error)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/system-task/list?scope=history&type=model_update&status=failed&offset=1&limit=1", nil)
	ListSystemTasks(c)
	require.Equal(t, http.StatusOK, recorder.Code)
	var response struct {
		Success bool                       `json:"success"`
		Total   int64                      `json:"total"`
		Data    []model.SystemTaskResponse `json:"data"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	assert.True(t, response.Success)
	assert.EqualValues(t, 2, response.Total)
	require.Len(t, response.Data, 1)
	assert.Equal(t, "older", response.Data[0].TaskID)
}

func TestSystemTaskInvalidFiltersAreRejected(t *testing.T) {
	for _, tc := range []struct {
		query   string
		handler gin.HandlerFunc
	}{
		{"?scope=invalid", ListSystemTasks},
		{"?status=unknown", ListSystemTasks},
		{"?offset=-1", ListSystemTasks},
		{"?limit=invalid", ListSystemTasks},
		{"?status=unknown", DeleteSystemTaskHistory},
		{"?scope=invalid", DeleteSystemTaskHistory},
	} {
		t.Run(tc.query, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequest(http.MethodGet, "/"+tc.query, nil)
			tc.handler(c)
			assert.Equal(t, http.StatusBadRequest, recorder.Code)
			assert.JSONEq(t, `{"success":false,"message":"invalid system task filters"}`, recorder.Body.String())
		})
	}
}

func TestPaymentReconciliationWithoutDirectPay(t *testing.T) {
	confirmPaymentComplianceForTest(t)
	require.False(t, isAlipayDirectConfigured() || isWechatPayDirectConfigured())
	require.True(t, paymentReconcileHandler{}.Enabled())
	_, _, _, cleanup := setupConsoleFeaturesTestEnv(t)
	defer cleanup()
	require.NoError(t, model.DB.AutoMigrate(&model.SubscriptionOrder{}))
	now := common.GetTimestamp()
	orders := []model.SubscriptionOrder{
		{TradeNo: "old", PaymentProvider: model.PaymentProviderStripe, Status: common.TopUpStatusPending, CreateTime: now - 86400},
		{TradeNo: "fresh", PaymentProvider: model.PaymentProviderStripe, Status: common.TopUpStatusPending, CreateTime: now},
		{TradeNo: "direct", PaymentProvider: model.PaymentProviderAlipay, Status: common.TopUpStatusPending, CreateTime: now - 86400},
	}
	require.NoError(t, model.DB.Create(&orders).Error)
	summary, err := runPaymentReconcile(t.Context())
	require.NoError(t, err)
	assert.EqualValues(t, 1, summary["subscriptions_expired"])
	var stored []model.SubscriptionOrder
	require.NoError(t, model.DB.Order("id").Find(&stored).Error)
	require.Len(t, stored, 3)
	assert.Equal(t, common.TopUpStatusExpired, stored[0].Status)
	assert.Equal(t, common.TopUpStatusPending, stored[1].Status)
	assert.Equal(t, common.TopUpStatusPending, stored[2].Status)
}

func TestCancelledModelUpdatePreservesProgressAndFails(t *testing.T) {
	_, _, _, cleanup := setupConsoleFeaturesTestEnv(t)
	defer cleanup()
	require.NoError(t, model.DB.AutoMigrate(&model.SystemTask{}, &model.SystemTaskLock{}))
	task, err := model.CreateSystemTask(model.SystemTaskTypeModelUpdate, nil, map[string]int{"processed": 2, "total": 5})
	require.NoError(t, err)
	running, claimed, err := model.ClaimSystemTask(task.ID, task.Type, "runner", common.GetTimestamp()+60)
	require.NoError(t, err)
	require.True(t, claimed)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	modelUpdateHandler{}.Run(ctx, running, "runner")
	stored, err := model.GetSystemTaskByTaskID(task.TaskID)
	require.NoError(t, err)
	assert.Equal(t, model.SystemTaskStatusFailed, stored.Status)
	assert.Contains(t, stored.Error, context.Canceled.Error())
	assert.JSONEq(t, `{"processed":2,"total":5}`, stored.State)
}
