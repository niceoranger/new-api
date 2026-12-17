package model

import (
	"errors"
	"fmt"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

type Midjourney struct {
	BillingPending bool   `json:"-" gorm:"-"`
	Id             int    `json:"id"`
	Code           int    `json:"code"`
	UserId         int    `json:"user_id" gorm:"index"`
	Action         string `json:"action" gorm:"type:varchar(40);index"`
	MjId           string `json:"mj_id" gorm:"index"`
	Prompt         string `json:"prompt"`
	PromptEn       string `json:"prompt_en"`
	Description    string `json:"description"`
	State          string `json:"state"`
	SubmitTime     int64  `json:"submit_time" gorm:"index"`
	StartTime      int64  `json:"start_time" gorm:"index"`
	FinishTime     int64  `json:"finish_time" gorm:"index"`
	ImageUrl       string `json:"image_url"`
	VideoUrl       string `json:"video_url"`
	VideoUrls      string `json:"video_urls"`
	Status         string `json:"status" gorm:"type:varchar(20);index"`
	Progress       string `json:"progress" gorm:"type:varchar(30);index"`
	FailReason     string `json:"fail_reason"`
	ChannelId      int    `json:"channel_id"`
	Quota          int    `json:"quota"`
	Buttons        string `json:"buttons"`
	Properties     string `json:"properties"`

	TokenId          int    `json:"-" gorm:"default:0"`
	BillingChannelId int    `json:"-" gorm:"default:0"`
	BillingSource    string `json:"-" gorm:"type:varchar(20)"`
	SubscriptionId   int    `json:"-" gorm:"default:0"`
}

// TaskQueryParams 用于包含所有搜索条件的结构体，可以根据需求添加更多字段
type TaskQueryParams struct {
	ChannelID      string
	MjID           string
	StartTimestamp string
	EndTimestamp   string
}

func GetAllUserTask(userId int, startIdx int, num int, queryParams TaskQueryParams) []*Midjourney {
	var tasks []*Midjourney
	var err error

	// 初始化查询构建器
	query := DB.Where("user_id = ?", userId)

	if queryParams.MjID != "" {
		query = query.Where("mj_id = ?", queryParams.MjID)
	}
	if queryParams.StartTimestamp != "" {
		// 假设您已将前端传来的时间戳转换为数据库所需的时间格式，并处理了时间戳的验证和解析
		query = query.Where("submit_time >= ?", queryParams.StartTimestamp)
	}
	if queryParams.EndTimestamp != "" {
		query = query.Where("submit_time <= ?", queryParams.EndTimestamp)
	}

	// 获取数据
	err = query.Order("id desc").Limit(num).Offset(startIdx).Find(&tasks).Error
	if err != nil {
		return nil
	}

	return tasks
}

func GetAllTasks(startIdx int, num int, queryParams TaskQueryParams) []*Midjourney {
	var tasks []*Midjourney
	var err error

	// 初始化查询构建器
	query := DB

	// 添加过滤条件
	if queryParams.ChannelID != "" {
		query = query.Where("channel_id = ?", queryParams.ChannelID)
	}
	if queryParams.MjID != "" {
		query = query.Where("mj_id = ?", queryParams.MjID)
	}
	if queryParams.StartTimestamp != "" {
		query = query.Where("submit_time >= ?", queryParams.StartTimestamp)
	}
	if queryParams.EndTimestamp != "" {
		query = query.Where("submit_time <= ?", queryParams.EndTimestamp)
	}

	// 获取数据
	err = query.Order("id desc").Limit(num).Offset(startIdx).Find(&tasks).Error
	if err != nil {
		return nil
	}

	return tasks
}

// Failed tasks remain pending until the refund commits. Only retry terminal
// rows with a funding source, since legacy refunds used a separate marker write.
func pendingMidjourneyTasks() *gorm.DB {
	return DB.Model(&Midjourney{}).Where("progress != ? OR (status = ? AND quota > 0 AND billing_source <> '')", "100%", "FAILURE")
}

func GetAllUnFinishTasks() []*Midjourney {
	var tasks []*Midjourney
	if err := pendingMidjourneyTasks().Find(&tasks).Error; err != nil {
		return nil
	}
	return tasks
}

// HasUnfinishedMidjourneyTasks reports whether at least one Midjourney task is
// still in progress. It is a cheap existence check (LIMIT 1) used to decide
// whether the midjourney_poll system task needs to run; when no task is pending
// the scheduler skips creating a row entirely.
func HasUnfinishedMidjourneyTasks() bool {
	var id int
	err := pendingMidjourneyTasks().
		Limit(1).
		Pluck("id", &id).Error
	return err == nil && id != 0
}

func GetByOnlyMJId(mjId string) *Midjourney {
	var mj *Midjourney
	var err error
	err = DB.Where("mj_id = ?", mjId).First(&mj).Error
	if err != nil {
		return nil
	}
	return mj
}

func GetByMJId(userId int, mjId string) *Midjourney {
	var mj *Midjourney
	var err error
	err = DB.Where("user_id = ? and mj_id = ?", userId, mjId).First(&mj).Error
	if err != nil {
		return nil
	}
	return mj
}

func GetByMJIds(userId int, mjIds []string) []*Midjourney {
	var mj []*Midjourney
	var err error
	err = DB.Where("user_id = ? and mj_id in (?)", userId, mjIds).Find(&mj).Error
	if err != nil {
		return nil
	}
	return mj
}

func GetMjByuId(id int) *Midjourney {
	var mj *Midjourney
	var err error
	err = DB.Where("id = ?", id).First(&mj).Error
	if err != nil {
		return nil
	}
	return mj
}

func UpdateProgress(id int, progress string) error {
	return DB.Model(&Midjourney{}).Where("id = ?", id).Update("progress", progress).Error
}

func (midjourney *Midjourney) Insert() error {
	if !midjourney.BillingPending {
		return DB.Create(midjourney).Error
	}
	// Pollers must never see a refundable charge before settlement commits.
	row := *midjourney
	row.Quota, row.TokenId, row.BillingChannelId, row.SubscriptionId = 0, 0, 0, 0
	row.BillingSource = ""
	if err := DB.Create(&row).Error; err != nil {
		return err
	}
	midjourney.Id = row.Id
	return nil
}

func (midjourney *Midjourney) Update() error {
	return DB.Model(midjourney).Select("*").
		Omit("quota", "token_id", "billing_channel_id", "billing_source", "subscription_id").
		Updates(midjourney).Error
}

func (task *Midjourney) markChargedTx(tx *gorm.DB, event *BillingEvent) error {
	if task.Id <= 0 || task.UserId != event.UserID || task.SubscriptionId != event.SubscriptionID || event.ActualQuota == nil || int64(task.Quota) != *event.ActualQuota {
		return errors.New("Midjourney billing identity mismatch")
	}
	claim := tx.Model(&Midjourney{}).Where("id = ? AND user_id = ? AND quota = 0 AND billing_source = ?", task.Id, event.UserID, "").Updates(map[string]any{
		"quota": task.Quota, "token_id": event.TokenID, "billing_channel_id": task.GetBillingChannelId(), "billing_source": task.BillingSource, "subscription_id": event.SubscriptionID,
	})
	if claim.Error != nil {
		return claim.Error
	}
	if claim.RowsAffected != 1 {
		return errors.New("Midjourney task already billed or missing")
	}
	return recordDirectUsageTx(tx, event.UserID, task.GetBillingChannelId(), task.Quota)
}

func recordDirectUsageTx(tx *gorm.DB, userID, channelID, quota int) error {
	if err := tx.Model(&User{}).Where("id = ?", userID).Updates(map[string]any{
		"used_quota": gorm.Expr("used_quota + ?", quota), "request_count": gorm.Expr("request_count + 1"),
	}).Error; err != nil {
		return err
	}
	return recordDataNodeChannelUsage(tx, channelID, int64(quota))
}

func (midjourney *Midjourney) GetBillingChannelId() int {
	if midjourney.BillingChannelId > 0 {
		return midjourney.BillingChannelId
	}
	return midjourney.ChannelId
}

func (task *Midjourney) RefundEventID() string { return fmt.Sprintf("mj:refund:%d", task.Id) }

// RefundMidjourneyBilling claims the marker once, including for legacy tasks.
func RefundMidjourneyBilling(id int) (*Midjourney, error) {
	var task Midjourney
	var token Token
	var event BillingEvent
	err := DB.Transaction(func(tx *gorm.DB) error {
		if err := lockForUpdate(tx).First(&task, id).Error; err != nil {
			return err
		}
		if task.Quota <= 0 {
			return nil
		}
		if task.Quota > common.MaxQuota || task.UserId <= 0 || task.TokenId < 0 {
			return errors.New("invalid Midjourney refund")
		}
		claim := tx.Model(&Midjourney{}).Where("id = ? AND quota = ?", id, task.Quota).Update("quota", 0)
		if claim.Error != nil {
			return claim.Error
		}
		if claim.RowsAffected == 0 {
			task.Quota = 0
			return nil
		}
		charge := DirectCharge{ID: task.RefundEventID(), Kind: "mj_refund", UserID: task.UserId, TokenID: task.TokenId, Delta: -task.Quota, PreConsumed: task.Quota, Log: Log{ChannelId: task.GetBillingChannelId(), RequestId: task.RefundEventID()}}
		switch task.BillingSource {
		case "subscription":
			if task.SubscriptionId <= 0 {
				return errors.New("subscription id is missing")
			}
			charge.SubscriptionID = task.SubscriptionId
		case "", "wallet": // Older wallet tasks have no funding metadata.
		default:
			return errors.New("unknown Midjourney billing source")
		}
		event = charge.event()
		if err := charge.post(tx, &event, &token, &SubscriptionSettleResult{}); err != nil {
			return err
		}
		used := gorm.Expr("used_quota - ?", task.Quota)
		if err := tx.Model(&User{}).Where("id = ?", task.UserId).Update("used_quota", used).Error; err != nil {
			return err
		}
		return tx.Model(&Channel{}).Where("id = ?", task.GetBillingChannelId()).Update("used_quota", used).Error
	})
	if event.DeltaQuota != 0 {
		invalidateWalletBalance(task.UserId)
	}
	if event.TokenDelta != 0 {
		invalidateTokenBalance(token.Key)
	}
	if err != nil || task.Quota <= 0 {
		return nil, err
	}
	return &task, nil
}

// UpdateWithStatus performs a conditional UPDATE guarded by fromStatus (CAS).
// A stale poll must not overwrite the refund marker.
func (midjourney *Midjourney) UpdateWithStatus(fromStatus string) (bool, error) {
	result := DB.Model(midjourney).Where("status = ?", fromStatus).Select("*").
		Omit("quota", "token_id", "billing_channel_id", "billing_source", "subscription_id").
		Updates(midjourney)
	if result.Error != nil {
		return false, result.Error
	}
	return result.RowsAffected > 0, nil
}

func MjBulkUpdate(mjIds []string, params map[string]any) error {
	return DB.Model(&Midjourney{}).
		Where("mj_id in (?)", mjIds).
		Updates(params).Error
}

func MjBulkUpdateByTaskIds(taskIDs []int, params map[string]any) error {
	return DB.Model(&Midjourney{}).
		Where("id in (?)", taskIDs).
		Updates(params).Error
}

// CountAllTasks returns total midjourney tasks for admin query
func CountAllTasks(queryParams TaskQueryParams) int64 {
	var total int64
	query := DB.Model(&Midjourney{})
	if queryParams.ChannelID != "" {
		query = query.Where("channel_id = ?", queryParams.ChannelID)
	}
	if queryParams.MjID != "" {
		query = query.Where("mj_id = ?", queryParams.MjID)
	}
	if queryParams.StartTimestamp != "" {
		query = query.Where("submit_time >= ?", queryParams.StartTimestamp)
	}
	if queryParams.EndTimestamp != "" {
		query = query.Where("submit_time <= ?", queryParams.EndTimestamp)
	}
	_ = query.Count(&total).Error
	return total
}

// CountAllUserTask returns total midjourney tasks for user
func CountAllUserTask(userId int, queryParams TaskQueryParams) int64 {
	var total int64
	query := DB.Model(&Midjourney{}).Where("user_id = ?", userId)
	if queryParams.MjID != "" {
		query = query.Where("mj_id = ?", queryParams.MjID)
	}
	if queryParams.StartTimestamp != "" {
		query = query.Where("submit_time >= ?", queryParams.StartTimestamp)
	}
	if queryParams.EndTimestamp != "" {
		query = query.Where("submit_time <= ?", queryParams.EndTimestamp)
	}
	_ = query.Count(&total).Error
	return total
}
