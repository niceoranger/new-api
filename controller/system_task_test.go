package controller

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestPelicanQualityNeedsComparableCompletedDrawings(t *testing.T) {
	const now = int64(1800000000)
	for _, tc := range []struct {
		name   string
		scores []int // newest first, -1 is a timeout
		want   string
		median *float64
	}{
		{"first check", []int{4}, "baseline", nil},
		{"two previous drawings", []int{1, 6, 6}, "baseline", nil},
		{"single drop", []int{3, 6, 5, 6}, "watch", new(6.0)},
		{"consecutive drops", []int{3, 3, 6, 6, 5}, "suspect", new(5.5)},
		{"timeout interrupts drops", []int{2, -1, 3, 6, 6, 5}, "watch", new(5.5)},
		{"timeout is not degradation", []int{-1, 3, 6, 6, 5}, "unknown", nil},
		{"recovered", []int{6, 3, 3, 6, 6, 5}, "stable", new(5.0)},
		{"zero is a real score", []int{0, 2, 4, 4, 4, 5, 1, 1}, "suspect", new(4.0)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var row pelicanRow
			for i, score := range tc.scores {
				point := pelicanPoint{Status: "complete", Score: &score, CheckedAt: now - int64(i)*60}
				if score < 0 {
					point.Status, point.Score = "timeout", nil
				}
				row.History = append(row.History, point)
			}
			row.pelicanPoint = row.History[0]
			row.evaluate(now, pelicanSchedule{})
			assert.Equal(t, tc.want, row.Verdict)
			assert.Equal(t, tc.median, row.Baseline)
			row.evaluate(now+86401, pelicanSchedule{})
			assert.True(t, row.Stale)
			assert.Equal(t, "unknown", row.Verdict)
		})
	}
}

func TestPelicanChecksDatabaseMatrix(t *testing.T) {
	for _, dialect := range []struct{ kind, env string }{{"sqlite", ""}, {"mysql", "TEST_MYSQL_DSN"}, {"postgres", "TEST_POSTGRES_DSN"}} {
		if dialect.env != "" && os.Getenv(dialect.env) == "" {
			continue
		}
		t.Run(dialect.kind, func(t *testing.T) {
			db := modelManagementDB(t, dialect.kind, os.Getenv(dialect.env))
			require.NoError(t, db.AutoMigrate(&model.SystemTask{}, &model.SystemTaskLock{}))
			t.Setenv("PELICAN_ART_DIR", t.TempDir())
			clearPelicanSnapshot()
			t.Cleanup(clearPelicanSnapshot)
			require.NoError(t, db.Create(&[]model.Ability{
				{Group: "default", Model: "draw", ChannelId: 1, Enabled: true},
				{Group: "default", Model: "draw", ChannelId: 2, Enabled: true},
				{Group: "default", Model: "slow", ChannelId: 1, Enabled: true},
				{Group: "default", Model: "disabled", ChannelId: 1, Enabled: false},
				{Group: "private-test", Model: "private-only", ChannelId: 3, Enabled: true},
			}).Error)
			root := &model.User{Id: 1, Role: common.RoleRootUser}
			user := &model.User{Id: 2, Role: common.RoleCommonUser}
			run := pelicanRun{Group: "default", Models: []string{"draw", "slow"}, Mode: "chat", Concurrency: 2, TimeoutSeconds: 60}
			handler := pelicanTaskHandler{generate: func(ctx context.Context, group, name, mode string) (string, error) {
				if name == "slow" {
					return "private response detail", context.DeadlineExceeded
				}
				return `<svg viewBox="0 0 800 500"><circle r="5"/></svg>`, nil
			}}
			assert.False(t, handler.Enabled())
			schedule := pelicanSchedule{pelicanRun: run, IntervalMinutes: 60, Enabled: true}
			saved := doJSONRequest(t, SavePelicanSchedule, http.MethodPut, "/api/pelican/schedule", root, nil, schedule)
			require.Contains(t, saved.Body.String(), `"success":true`)
			first := currentPelicanSchedule().FirstAt
			assert.False(t, currentPelicanSchedule().ready(first-1))
			assert.True(t, currentPelicanSchedule().ready(first))
			assert.False(t, handler.Enabled(), "saving a schedule must not immediately spend quota")
			invalid := run
			invalid.Models = []string{"disabled"}
			bad := doJSONRequest(t, StartPelicanCheck, http.MethodPost, "/api/pelican/run", root, nil, invalid)
			assert.Contains(t, bad.Body.String(), `"success":false`)

			claim := func() *model.SystemTask {
				active, err := model.GetActiveSystemTask(handler.Type())
				require.NoError(t, err)
				require.NotNil(t, active)
				task, ok, err := model.ClaimSystemTask(active.ID, handler.Type(), "worker", time.Now().Unix()+60)
				require.NoError(t, err)
				require.True(t, ok)
				return task
			}
			start := doJSONRequest(t, StartPelicanCheck, http.MethodPost, "/api/pelican/run", root, nil, run)
			require.Contains(t, start.Body.String(), `"success":true`, start.Body.String())
			dup := doJSONRequest(t, StartPelicanCheck, http.MethodPost, "/api/pelican/run", root, nil, run)
			assert.Equal(t, http.StatusConflict, dup.Code)
			pending := doJSONRequest(t, GetPelicanChecks, http.MethodGet, "/api/pelican", user, nil, nil)
			assert.Contains(t, pending.Body.String(), `"running":true`)
			assert.Contains(t, pending.Body.String(), `"status":"queued"`)
			task := claim()
			handler.Run(t.Context(), task, "worker")
			admin := doJSONRequest(t, GetPelicanAdmin, http.MethodGet, "/api/pelican/admin", root, nil, nil)
			assert.Contains(t, admin.Body.String(), `"retry":[{"task_id":"`)
			assert.Contains(t, admin.Body.String(), `"models":["slow"]`)
			assert.NotContains(t, admin.Body.String(), "private response detail")
			retry := gin.H{"task_id": task.TaskID, "models": []string{"draw"}}
			bad = doJSONRequest(t, RetryPelicanCheck, http.MethodPost, "/api/pelican/retry", root, nil, retry)
			assert.Contains(t, bad.Body.String(), `"success":false`)
			retry["models"] = []string{"slow"}
			retried := doJSONRequest(t, RetryPelicanCheck, http.MethodPost, "/api/pelican/retry", root, nil, retry)
			require.Contains(t, retried.Body.String(), `"success":true`)
			task = claim()
			var params pelicanPayload
			require.NoError(t, task.DecodePayload(&params))
			assert.Equal(t, []string{"slow"}, params.Models)
			assert.Equal(t, run.Mode, params.Mode)
			stop := doJSONRequest(t, StopPelicanCheck, http.MethodPost, "/api/pelican/stop", root, nil, gin.H{"task_id": task.TaskID})
			require.Contains(t, stop.Body.String(), `"success":true`)
			handler.Run(t.Context(), task, "worker")

			private := run
			private.Group, private.Models = "private-test", []string{"private-only"}
			start = doJSONRequest(t, StartPelicanCheck, http.MethodPost, "/api/pelican/run", root, nil, private)
			require.Contains(t, start.Body.String(), `"success":true`)
			handler.Run(t.Context(), claim(), "worker")
			run.Models = []string{"draw"}
			start = doJSONRequest(t, StartPelicanCheck, http.MethodPost, "/api/pelican/run", root, nil, run)
			require.Contains(t, start.Body.String(), `"success":true`)
			handler.generate = func(context.Context, string, string, string) (string, error) { return "<svg>", nil }
			handler.Run(t.Context(), claim(), "worker")
			w := doJSONRequest(t, GetPelicanChecks, http.MethodGet, "/api/pelican?group=private-test", user, nil, nil)
			assert.NotContains(t, w.Body.String(), "private-test")
			assert.NotContains(t, w.Body.String(), "private-only")
			assert.NotContains(t, w.Body.String(), "<svg")
			var snapshot struct {
				Data struct {
					Rows []pelicanRow `json:"rows"`
				} `json:"data"`
			}
			require.NoError(t, common.Unmarshal(w.Body.Bytes(), &snapshot))
			require.Len(t, snapshot.Data.Rows, 2)
			row := snapshot.Data.Rows[0]
			assert.Equal(t, "draw", row.Model)
			assert.Equal(t, "incomplete", row.Status)
			assert.Nil(t, row.Score)
			assert.Equal(t, "unknown", row.Verdict)
			require.Len(t, row.History, 2)
			assert.Equal(t, new(1), row.History[1].Score)
			assert.Equal(t, "cancelled", snapshot.Data.Rows[1].Status)
			require.NotEmpty(t, row.ArtID, "the last good preview survives failed runs")
			artParams := gin.Params{{Key: "id", Value: row.ArtID}}
			artPath := "/api/pelican/art/" + row.ArtID + "?mode=chat&group=default&model=draw"
			art := doJSONRequest(t, GetPelicanArt, http.MethodGet, artPath, user, artParams, nil)
			assert.Equal(t, http.StatusOK, art.Code)
			assert.Contains(t, art.Body.String(), "circle")
			denied := doJSONRequest(t, GetPelicanArt, http.MethodGet, "/api/pelican/art/"+row.ArtID+"?mode=chat&group=private-test&model=private-only", user, artParams, nil)
			assert.Equal(t, http.StatusNotFound, denied.Code)
			require.NoError(t, db.Model(&model.Ability{}).Where("model = ?", "draw").Update("enabled", false).Error)
			denied = doJSONRequest(t, GetPelicanArt, http.MethodGet, artPath, user, artParams, nil)
			assert.Equal(t, http.StatusNotFound, denied.Code, "cached artwork cannot outlive group access")
			schedule.Enabled = false
			paused := doJSONRequest(t, SavePelicanSchedule, http.MethodPut, "/api/pelican/schedule", root, nil, schedule)
			assert.Contains(t, paused.Body.String(), `"success":true`)
			raw, err := model.StoredPelicanSchedule()
			require.NoError(t, err)
			assert.Contains(t, raw, `"enabled":false`)
		})
	}
}

func TestPelicanStopKeepsFinishedDrawings(t *testing.T) {
	db := modelManagementDB(t, "sqlite", "")
	require.NoError(t, db.AutoMigrate(&model.SystemTask{}, &model.SystemTaskLock{}))
	t.Setenv("PELICAN_ART_DIR", t.TempDir())
	clearPelicanSnapshot()
	t.Cleanup(clearPelicanSnapshot)
	slowStarted := make(chan struct{}, 1)
	handler := pelicanTaskHandler{generate: func(ctx context.Context, group, name, mode string) (string, error) {
		if name == "slow" {
			slowStarted <- struct{}{}
			<-ctx.Done()
			return "", ctx.Err()
		}
		return `<svg viewBox="0 0 800 500"><circle r="5"/></svg>`, nil
	}}
	run := pelicanRun{Group: "default", Models: []string{"fast", "slow"}, Mode: "chat", Concurrency: 2, TimeoutSeconds: 60}
	created, err := model.CreateSystemTask(model.SystemTaskTypePelican, pelicanPayload{pelicanRun: run}, nil)
	require.NoError(t, err)
	claimed, ok, err := model.ClaimSystemTask(created.ID, created.Type, "worker", time.Now().Unix()+60)
	require.NoError(t, err)
	require.True(t, ok)
	done := make(chan struct{})
	go func() {
		handler.Run(t.Context(), claimed, "worker")
		close(done)
	}()
	<-slowStarted
	root := &model.User{Id: 1, Role: common.RoleRootUser}
	require.Eventually(t, func() bool {
		current, err := model.GetSystemTaskByTaskID(created.TaskID)
		if err != nil || current == nil {
			return false
		}
		var state []pelicanSample
		if current.DecodeState(&state) != nil || len(state) != 2 {
			return false
		}
		return state[0].Status == "complete" && state[1].Status == "running"
	}, 3*time.Second, 10*time.Millisecond)
	stopped := doJSONRequest(t, StopPelicanCheck, http.MethodPost, "/api/pelican/stop", root, nil, gin.H{"task_id": created.TaskID})
	require.Contains(t, stopped.Body.String(), `"success":true`)
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("pelican check did not stop")
	}
	stored, err := model.GetSystemTaskByTaskID(created.TaskID)
	require.NoError(t, err)
	var state []pelicanSample
	require.NoError(t, stored.DecodeState(&state))
	require.Len(t, state, 2)
	assert.Equal(t, "complete", state[0].Status)
	require.NotNil(t, state[0].Score)
	assert.Equal(t, 1, *state[0].Score)
	assert.NotEmpty(t, state[0].ArtID)
	_, err = readPelicanArt(state[0].ArtID)
	assert.NoError(t, err)
	assert.Equal(t, "cancelled", state[1].Status)
	assert.Nil(t, state[1].Score)
}

func TestPelicanRetryUsesLatestFailedRound(t *testing.T) {
	db := modelManagementDB(t, "sqlite", "")
	require.NoError(t, db.AutoMigrate(&model.SystemTask{}, &model.SystemTaskLock{}, &model.Ability{}))
	require.NoError(t, db.Create(&[]model.Ability{
		{Group: "default", Model: "draw", ChannelId: 1, Enabled: true},
		{Group: "default", Model: "slow", ChannelId: 1, Enabled: true},
		{Group: "default", Model: "flaky", ChannelId: 1, Enabled: true},
		{Group: "other", Model: "draw2", ChannelId: 2, Enabled: true},
	}).Error)
	t.Setenv("PELICAN_ART_DIR", t.TempDir())
	clearPelicanSnapshot()
	t.Cleanup(clearPelicanSnapshot)
	failing := map[string]bool{"slow": true, "flaky": true}
	handler := pelicanTaskHandler{generate: func(ctx context.Context, group, name, mode string) (string, error) {
		if failing[name] {
			return "", context.DeadlineExceeded
		}
		return `<svg viewBox="0 0 800 500"><circle r="5"/></svg>`, nil
	}}
	runRound := func(run pelicanRun) *model.SystemTask {
		created, err := model.CreateSystemTask(model.SystemTaskTypePelican, pelicanPayload{pelicanRun: run}, nil)
		require.NoError(t, err)
		claimed, ok, err := model.ClaimSystemTask(created.ID, created.Type, "worker", time.Now().Unix()+60)
		require.NoError(t, err)
		require.True(t, ok)
		handler.Run(t.Context(), claimed, "worker")
		stored, err := model.GetSystemTaskByTaskID(created.TaskID)
		require.NoError(t, err)
		return stored
	}
	readRetries := func() []pelicanRetryRound {
		root := &model.User{Id: 1, Role: common.RoleRootUser}
		admin := doJSONRequest(t, GetPelicanAdmin, http.MethodGet, "/api/pelican/admin", root, nil, nil)
		var response struct {
			Success bool `json:"success"`
			Data    struct {
				Retry []pelicanRetryRound `json:"retry"`
			} `json:"data"`
		}
		require.NoError(t, common.Unmarshal(admin.Body.Bytes(), &response), admin.Body.String())
		require.True(t, response.Success)
		return response.Data.Retry
	}

	first := runRound(pelicanRun{Group: "default", Models: []string{"draw", "slow", "flaky"}, Mode: "chat", Concurrency: 2, TimeoutSeconds: 60})
	assert.Equal(t, []pelicanRetryRound{
		{TaskID: first.TaskID, Group: "default", Mode: "chat", Models: []string{"slow", "flaky"}},
	}, readRetries())

	// Retrying one failing model leaves the other failed model attributable to
	// the original round, while the newer failed round supplies its own name.
	second := runRound(pelicanRun{Group: "default", Models: []string{"slow"}, Mode: "chat", Concurrency: 1, TimeoutSeconds: 60})
	assert.Equal(t, []pelicanRetryRound{
		{TaskID: second.TaskID, Group: "default", Mode: "chat", Models: []string{"slow"}},
		{TaskID: first.TaskID, Group: "default", Mode: "chat", Models: []string{"flaky"}},
	}, readRetries())

	// A later success clears that target even when another group runs after it.
	failing["slow"] = false
	runRound(pelicanRun{Group: "default", Models: []string{"slow"}, Mode: "chat", Concurrency: 1, TimeoutSeconds: 60})
	runRound(pelicanRun{Group: "other", Models: []string{"draw2"}, Mode: "responses", Concurrency: 1, TimeoutSeconds: 60})
	assert.Equal(t, []pelicanRetryRound{
		{TaskID: first.TaskID, Group: "default", Mode: "chat", Models: []string{"flaky"}},
	}, readRetries())

	root := &model.User{Id: 1, Role: common.RoleRootUser}
	bad := doJSONRequest(t, RetryPelicanCheck, http.MethodPost, "/api/pelican/retry", root, nil, gin.H{"task_id": first.TaskID, "models": []string{"draw"}})
	assert.Contains(t, bad.Body.String(), `"success":false`)
	retried := doJSONRequest(t, RetryPelicanCheck, http.MethodPost, "/api/pelican/retry", root, nil, gin.H{"task_id": first.TaskID, "models": []string{"flaky"}})
	require.Contains(t, retried.Body.String(), `"success":true`)
	active, err := model.GetActiveSystemTask(model.SystemTaskTypePelican)
	require.NoError(t, err)
	require.NotNil(t, active)
	var payload pelicanPayload
	require.NoError(t, active.DecodePayload(&payload))
	assert.Equal(t, []string{"flaky"}, payload.Models)
	assert.Equal(t, "default", payload.Group)
	assert.Equal(t, "chat", payload.Mode)
	claimed, ok, err := model.ClaimSystemTask(active.ID, active.Type, "worker", time.Now().Unix()+60)
	require.NoError(t, err)
	require.True(t, ok)
	failing["flaky"] = false
	handler.Run(t.Context(), claimed, "worker")
	assert.Empty(t, readRetries())
}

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
