package model

import (
	"slices"

	"github.com/QuantumNous/new-api/common"
)

const PelicanScheduleOption = "PelicanSchedule"

// PelicanModels returns only enabled group/model pairs. A nil group list is
// the operator catalog. An empty list grants no access.
func PelicanModels(groups []string) (map[string][]string, error) {
	models := make(map[string][]string)
	if groups != nil && len(groups) == 0 {
		return models, nil
	}
	query := DB.Model(&Ability{}).Where("enabled = ?", true)
	if groups != nil {
		query = query.Where(map[string]any{"group": groups})
	}
	var pairs []Ability
	if err := query.Distinct("group", "model").Find(&pairs).Error; err != nil {
		return nil, err
	}
	for _, pair := range pairs {
		// Some databases use case-insensitive comparisons for group names.
		if pair.Group == "" || pair.Group == "auto" || pair.Model == "" || (groups != nil && !slices.Contains(groups, pair.Group)) {
			continue
		}
		models[pair.Group] = append(models[pair.Group], pair.Model)
	}
	for _, names := range models {
		slices.Sort(names)
	}
	return models, nil
}

// Read the authoritative switch before dispatching a scheduled round. A
// recently paused schedule may still be enabled in another node's option map.
func StoredPelicanSchedule() (string, error) {
	var option Option
	err := DB.Where(&Option{Key: PelicanScheduleOption}).Limit(1).Find(&option).Error
	return option.Value, err
}

// ListPelicanTaskSnapshots reads task progress newest first without loading
// large result bodies. Use small pages and a caller-owned scan bound.
func ListPelicanTaskSnapshots(offset, limit int) ([]*SystemTask, error) {
	var tasks []*SystemTask
	err := DB.Select("id", "task_id", "type", "status", "payload", "state", "active_key", "updated_at").
		Where("type = ?", SystemTaskTypePelican).Order("id desc").Offset(offset).Limit(limit).Find(&tasks).Error
	return tasks, err
}

// The runner owns state and result. Mark the original payload so cancellation
// also reaches a pending task and a worker on a different node.
func StopPelicanTask(taskID string, payload any) (bool, error) {
	encoded, err := common.Marshal(payload)
	if err != nil {
		return false, err
	}
	result := DB.Model(&SystemTask{}).
		Where("type = ? AND task_id = ? AND status IN ?", SystemTaskTypePelican, taskID, activeSystemTaskStatuses()).
		UpdateColumn("payload", string(encoded))
	return result.RowsAffected > 0, result.Error
}
