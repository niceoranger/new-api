package model

import (
	"errors"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

type Midjourney struct {
	Id          int    `json:"id"`
	Code        int    `json:"code"`
	UserId      int    `json:"user_id" gorm:"index"`
	Action      string `json:"action" gorm:"type:varchar(40);index"`
	MjId        string `json:"mj_id" gorm:"index"`
	Prompt      string `json:"prompt"`
	PromptEn    string `json:"prompt_en"`
	Description string `json:"description"`
	State       string `json:"state"`
	SubmitTime  int64  `json:"submit_time" gorm:"index"`
	StartTime   int64  `json:"start_time" gorm:"index"`
	FinishTime  int64  `json:"finish_time" gorm:"index"`
	ImageUrl    string `json:"image_url"`
	VideoUrl    string `json:"video_url"`
	VideoUrls   string `json:"video_urls"`
	Status      string `json:"status" gorm:"type:varchar(20);index"`
	Progress    string `json:"progress" gorm:"type:varchar(30);index"`
	FailReason  string `json:"fail_reason"`
	ChannelId   int    `json:"channel_id"`
	Quota       int    `json:"quota"`
	Buttons     string `json:"buttons"`
	Properties  string `json:"properties"`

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
	var err error
	err = DB.Create(midjourney).Error
	return err
}

func (midjourney *Midjourney) Update() error {
	return DB.Model(midjourney).Select("*").
		Omit("quota", "token_id", "billing_channel_id", "billing_source", "subscription_id").
		Updates(midjourney).Error
}

func (midjourney *Midjourney) UpdateBillingState() error {
	return DB.Model(midjourney).
		Select("quota", "token_id", "billing_channel_id").
		Updates(midjourney).Error
}

func (midjourney *Midjourney) GetBillingChannelId() int {
	if midjourney.BillingChannelId > 0 {
		return midjourney.BillingChannelId
	}
	return midjourney.ChannelId
}

// RefundMidjourneyBilling clears the charge and reverses its accounting in
// one transaction. Only the caller that claims the charge gets a log entry.
func RefundMidjourneyBilling(id int) (*Midjourney, error) {
	var task Midjourney
	var tokenKey string
	err := DB.Transaction(func(tx *gorm.DB) error {
		if err := lockForUpdate(tx).First(&task, id).Error; err != nil {
			return err
		}
		if task.Quota <= 0 {
			return nil
		}
		claim := tx.Model(&Midjourney{}).Where("id = ? AND quota = ?", id, task.Quota).Update("quota", 0)
		if claim.Error != nil {
			return claim.Error
		}
		if claim.RowsAffected == 0 {
			task.Quota = 0
			return nil
		}
		used := gorm.Expr("used_quota - ?", task.Quota)
		switch task.BillingSource {
		case "subscription":
			if task.SubscriptionId <= 0 {
				return errors.New("subscription id is missing")
			}
			if err := postConsumeUserSubscriptionDeltaTx(tx, task.SubscriptionId, -int64(task.Quota)); err != nil {
				return err
			}
			if err := tx.Model(&User{}).Where("id = ?", task.UserId).Update("used_quota", used).Error; err != nil {
				return err
			}
		case "", "wallet": // Older wallet tasks have no funding metadata.
			if err := creditTopUpQuota(tx, task.UserId, task.Quota, map[string]any{"used_quota": used}); err != nil {
				return err
			}
		default:
			return errors.New("unknown Midjourney billing source")
		}
		if task.TokenId > 0 {
			if err := increaseTokenQuotaTx(tx, task.TokenId, task.Quota); err != nil {
				return err
			}
			if common.RedisEnabled {
				if err := tx.Model(&Token{}).Where("id = ?", task.TokenId).Pluck("key", &tokenKey).Error; err != nil {
					return err
				}
			}
		}
		return tx.Model(&Channel{}).Where("id = ?", task.GetBillingChannelId()).Update("used_quota", used).Error
	})
	if err != nil || task.Quota <= 0 {
		return nil, err
	}
	if task.BillingSource != "subscription" {
		syncCreditUserQuotaCache(task.UserId, task.Quota, "Midjourney refund")
	}
	if tokenKey != "" {
		if _, err := cacheApplyTokenQuotaDelta(task.TokenId, tokenKey, int64(task.Quota)); err != nil {
			common.SysLog(common.LogText("failed to increase token quota: %s", err.Error()))
		}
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
