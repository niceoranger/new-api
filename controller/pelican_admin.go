package controller

import (
	"maps"
	"net/http"
	"slices"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/pelican"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

func (r pelicanRun) available() bool {
	models, err := model.PelicanModels([]string{r.Group})
	if err != nil {
		return false
	}
	for _, name := range r.Models {
		if !slices.Contains(models[r.Group], name) {
			return false
		}
	}
	return true
}

func pelicanFailures(task *model.SystemTask) (pelicanRun, []string) {
	var run pelicanRun
	var samples []pelicanSample
	failed := []string{}
	if task == nil || task.ActiveKey != nil || task.DecodePayload(&run) != nil || !run.valid() || task.DecodeState(&samples) != nil {
		return pelicanRun{}, failed
	}
	for i, name := range run.Models {
		if i >= len(samples) || samples[i].Status != "complete" {
			failed = append(failed, name)
		}
	}
	return run, failed
}

type pelicanRetryRound struct {
	TaskID string   `json:"task_id"`
	Group  string   `json:"group"`
	Mode   string   `json:"mode"`
	Models []string `json:"models"`
}

// Retry candidates are the models whose latest attempt failed for their group
// and protocol. A later successful check clears an older failure, and each
// round stays tied to the task that supplies its group and protocol.
func latestPelicanRetries() []pelicanRetryRound {
	retries := []pelicanRetryRound{}
	seen := map[pelicanTarget]bool{}
	for offset := 0; offset < pelicanScanTasks; offset += pelicanPageSize {
		tasks, err := model.ListPelicanTaskSnapshots(offset, pelicanPageSize)
		if err != nil {
			return []pelicanRetryRound{}
		}
		for _, task := range tasks {
			if task.ActiveKey != nil {
				continue
			}
			var run pelicanRun
			var samples []pelicanSample
			if task.DecodePayload(&run) != nil || !run.valid() || task.DecodeState(&samples) != nil {
				continue
			}
			models := []string{}
			for i, name := range run.Models {
				target := pelicanTarget{Group: run.Group, Model: name, Mode: run.Mode}
				if seen[target] {
					continue
				}
				seen[target] = true
				if i >= len(samples) || samples[i].Status != "complete" {
					models = append(models, name)
				}
			}
			if len(models) > 0 {
				retries = append(retries, pelicanRetryRound{TaskID: task.TaskID, Group: run.Group, Mode: run.Mode, Models: models})
			}
		}
		if len(tasks) < pelicanPageSize {
			break
		}
	}
	return retries
}

func GetPelicanAdmin(c *gin.Context) {
	models, err := model.PelicanModels(nil)
	if err != nil {
		common.ApiErrorT(c, "Failed to load")
		return
	}
	latest, err := model.GetLatestSystemTask(model.SystemTaskTypePelican)
	if err != nil {
		common.ApiErrorT(c, "Failed to load")
		return
	}
	catalog := make([]gin.H, 0, len(models))
	for _, group := range slices.Sorted(maps.Keys(models)) {
		catalog = append(catalog, gin.H{"group": group, "models": models[group]})
	}
	schedule := currentPelicanSchedule()
	data := gin.H{"catalog": catalog, "schedule": schedule, "retry": []pelicanRetryRound{}, "prompt": pelican.Prompt}
	if latest != nil && latest.ActiveKey != nil {
		data["active_id"] = latest.TaskID
	} else {
		data["retry"] = latestPelicanRetries()
		if schedule.Enabled {
			next := schedule.FirstAt
			if latest != nil {
				next = max(next, latest.UpdatedAt+int64(schedule.IntervalMinutes)*60)
			}
			data["next_at"] = next
		}
	}
	common.ApiSuccess(c, data)
}

func bindPelicanRequest(c *gin.Context, value any) bool {
	if c.ContentType() != "application/json" || common.DecodeJsonBody(http.MaxBytesReader(c.Writer, c.Request.Body, 32<<10), value) != nil {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid parameters"))
		return false
	}
	return true
}

func SavePelicanSchedule(c *gin.Context) {
	var schedule pelicanSchedule
	if !bindPelicanRequest(c, &schedule) {
		return
	}
	if !schedule.validInterval() || !schedule.validSettings() || schedule.Enabled && len(schedule.Models) == 0 {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	// Pausing must still be possible after a model was removed.
	schedule.FirstAt = 0
	if schedule.Enabled {
		if !schedule.available() {
			common.ApiErrorT(c, "A selected model no longer exists. Reload the model list.")
			return
		}
		schedule.FirstAt = time.Now().Unix() + int64(schedule.IntervalMinutes)*60
	}
	raw, err := common.Marshal(schedule)
	if err != nil || model.UpdateOptionsBulk(map[string]string{model.PelicanScheduleOption: string(raw)}) != nil {
		common.ApiErrorT(c, "Failed to save settings")
		return
	}
	clearPelicanSnapshot()
	common.ApiSuccess(c, schedule)
}

func enqueuePelicanRun(c *gin.Context, run pelicanRun) {
	if !run.valid() {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	if !run.available() {
		common.ApiErrorT(c, "A selected model no longer exists. Reload the model list.")
		return
	}
	task, created, err := service.EnqueueSystemTask(model.SystemTaskTypePelican, pelicanPayload{pelicanRun: run})
	if err != nil {
		common.ApiErrorT(c, "Operation failed")
		return
	}
	if !created {
		common.ApiErrorStatus(c, http.StatusConflict, common.NewMessage("A pelican check is already running."))
		return
	}
	clearPelicanSnapshot()
	common.ApiSuccess(c, gin.H{"task_id": task.TaskID})
}

func StartPelicanCheck(c *gin.Context) {
	var run pelicanRun
	if bindPelicanRequest(c, &run) {
		enqueuePelicanRun(c, run)
	}
}

func RetryPelicanCheck(c *gin.Context) {
	var request struct {
		TaskID string   `json:"task_id"`
		Models []string `json:"models"`
	}
	if !bindPelicanRequest(c, &request) {
		return
	}
	original, err := model.GetSystemTaskByTaskID(request.TaskID)
	if err != nil || original == nil || original.Type != model.SystemTaskTypePelican || original.ActiveKey != nil {
		common.ApiErrorStatus(c, http.StatusConflict, common.NewMessage("Invalid request"))
		return
	}
	run, failed := pelicanFailures(original)
	for _, name := range request.Models {
		if !slices.Contains(failed, name) {
			common.ApiErrorT(c, "Invalid parameters")
			return
		}
	}
	if len(request.Models) == 0 {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	run.Models = request.Models
	enqueuePelicanRun(c, run)
}

func StopPelicanCheck(c *gin.Context) {
	var request struct {
		TaskID string `json:"task_id"`
	}
	if !bindPelicanRequest(c, &request) {
		return
	}
	active, err := model.GetActiveSystemTask(model.SystemTaskTypePelican)
	var payload pelicanPayload
	if err != nil || active == nil || active.TaskID != request.TaskID || active.DecodePayload(&payload) != nil {
		common.ApiErrorStatus(c, http.StatusConflict, common.NewMessage("Invalid request"))
		return
	}
	if !payload.Stop {
		payload.Stop = true
		if ok, err := model.StopPelicanTask(active.TaskID, payload); err != nil || !ok {
			common.ApiErrorT(c, "Operation failed")
			return
		}
	}
	common.ApiSuccess(c, nil)
}
