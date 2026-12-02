/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
package model

import (
	"errors"
	"math"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
)

const (
	InvoiceStatusPending  = "pending"
	InvoiceStatusIssued   = "issued"
	InvoiceStatusRejected = "rejected"
)

var (
	ErrInvoiceStatusInvalid      error = common.NewMessage("Invalid invoice status")
	ErrInvoiceNotFound           error = common.NewMessage("Invoice request not found")
	ErrInvoiceInsufficientAmount error = common.NewMessage("Requested amount exceeds available invoiceable balance")
	ErrInvoiceCannotModify       error = common.NewMessage("Invoice request status cannot be changed")
)

// InvoiceRequest is a user's request for a receipt/invoice covering a paid
// top-up amount.
type InvoiceRequest struct {
	Id        int     `json:"id" gorm:"primaryKey"`
	UserId    int     `json:"user_id" gorm:"index"`
	Username  string  `json:"username,omitempty" gorm:"-"`
	Amount    float64 `json:"amount"`
	Title     string  `json:"title" gorm:"type:varchar(200)"`
	TaxNo     string  `json:"tax_no" gorm:"type:varchar(64)"`
	Email     string  `json:"email" gorm:"type:varchar(128)"`
	Remark    string  `json:"remark" gorm:"type:text"`
	Status    string  `json:"status" gorm:"type:varchar(16);index"`
	CreatedAt int64   `json:"created_at" gorm:"bigint"`
	UpdatedAt int64   `json:"updated_at" gorm:"bigint"`
}

// InvoiceSummary reports how much of a user's completed top-ups remains
// eligible for new invoice requests.
type InvoiceSummary struct {
	TotalPaid       float64 `json:"total_paid"`
	UsedAmount      float64 `json:"used_amount"`
	AvailableAmount float64 `json:"available_amount"`
}

func IsValidInvoiceStatus(status string) bool {
	switch status {
	case InvoiceStatusPending, InvoiceStatusIssued, InvoiceStatusRejected:
		return true
	default:
		return false
	}
}

func computeInvoiceSummary(tx *gorm.DB, userId int) (*InvoiceSummary, error) {
	var totalPaid float64
	if err := tx.Model(&TopUp{}).
		Where("user_id = ? AND status = ?", userId, common.TopUpStatusSuccess).
		Select("COALESCE(SUM(money), 0)").
		Scan(&totalPaid).Error; err != nil {
		return nil, err
	}

	var usedAmount float64
	if err := tx.Model(&InvoiceRequest{}).
		Where("user_id = ? AND status IN ?", userId, []string{InvoiceStatusPending, InvoiceStatusIssued}).
		Select("COALESCE(SUM(amount), 0)").
		Scan(&usedAmount).Error; err != nil {
		return nil, err
	}

	dTotal := decimal.NewFromFloat(totalPaid).Round(2)
	dUsed := decimal.NewFromFloat(usedAmount).Round(2)
	dAvail := dTotal.Sub(dUsed)
	if dAvail.IsNegative() {
		dAvail = decimal.Zero
	}

	totalF, _ := dTotal.Float64()
	usedF, _ := dUsed.Float64()
	availF, _ := dAvail.Float64()
	return &InvoiceSummary{
		TotalPaid:       totalF,
		UsedAmount:      usedF,
		AvailableAmount: availF,
	}, nil
}

func GetUserInvoiceSummary(userId int) (*InvoiceSummary, error) {
	return computeInvoiceSummary(DB, userId)
}

func CreateInvoiceRequest(record *InvoiceRequest) error {
	if strings.TrimSpace(record.Title) == "" ||
		math.IsNaN(record.Amount) || math.IsInf(record.Amount, 0) || record.Amount <= 0 {
		return common.NewMessage("Amount and title are required")
	}
	dAmount := decimal.NewFromFloat(record.Amount).Round(2)
	if !dAmount.IsPositive() {
		return common.NewMessage("Amount and title are required")
	}
	roundedAmount, _ := dAmount.Float64()
	record.Amount = roundedAmount

	now := time.Now().Unix()
	record.CreatedAt = now
	record.UpdatedAt = now
	record.Status = InvoiceStatusPending

	return DB.Transaction(func(tx *gorm.DB) error {
		// Serialize concurrent invoice requests for the same user on MySQL/PostgreSQL.
		var user User
		if err := lockForUpdate(tx).Select("id").Where("id = ?", record.UserId).First(&user).Error; err != nil {
			return err
		}
		summary, err := computeInvoiceSummary(tx, record.UserId)
		if err != nil {
			return err
		}
		if dAmount.GreaterThan(decimal.NewFromFloat(summary.AvailableAmount).Round(2)) {
			return ErrInvoiceInsufficientAmount
		}
		return tx.Create(record).Error
	})
}

func populateUsernamesForIds(userIds []int) map[int]string {
	if len(userIds) == 0 {
		return nil
	}
	unique := make([]int, 0, len(userIds))
	seen := make(map[int]struct{}, len(userIds))
	for _, id := range userIds {
		if _, ok := seen[id]; !ok {
			seen[id] = struct{}{}
			unique = append(unique, id)
		}
	}
	var users []struct {
		Id       int
		Username string
	}
	if err := DB.Model(&User{}).Select("id, username").Where("id IN ?", unique).Find(&users).Error; err != nil {
		return nil
	}
	byId := make(map[int]string, len(users))
	for _, u := range users {
		byId[u.Id] = u.Username
	}
	return byId
}

func ListUserInvoiceRequests(userId int, pageInfo *common.PageInfo) ([]*InvoiceRequest, int64, error) {
	var records []*InvoiceRequest
	var total int64
	query := DB.Model(&InvoiceRequest{}).Where("user_id = ?", userId)
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	err := query.Order("id desc").
		Limit(pageInfo.GetPageSize()).Offset(pageInfo.GetStartIdx()).
		Find(&records).Error
	return records, total, err
}

func ListAllInvoiceRequests(pageInfo *common.PageInfo, status string) ([]*InvoiceRequest, int64, error) {
	var records []*InvoiceRequest
	var total int64
	query := DB.Model(&InvoiceRequest{})
	if status != "" {
		query = query.Where("status = ?", status)
	}
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	err := query.Order("id desc").
		Limit(pageInfo.GetPageSize()).Offset(pageInfo.GetStartIdx()).
		Find(&records).Error
	if err != nil {
		return nil, 0, err
	}
	userIds := make([]int, 0, len(records))
	for _, r := range records {
		userIds = append(userIds, r.UserId)
	}
	if usernames := populateUsernamesForIds(userIds); len(usernames) > 0 {
		for _, r := range records {
			r.Username = usernames[r.UserId]
		}
	}
	return records, total, nil
}

func SetInvoiceRequestStatus(id int, status string) error {
	if status != InvoiceStatusIssued && status != InvoiceStatusRejected {
		return ErrInvoiceStatusInvalid
	}
	return DB.Transaction(func(tx *gorm.DB) error {
		var record InvoiceRequest
		if err := lockForUpdate(tx).Where("id = ?", id).First(&record).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrInvoiceNotFound
			}
			return err
		}
		if record.Status != InvoiceStatusPending {
			return ErrInvoiceCannotModify
		}
		return tx.Model(&InvoiceRequest{}).
			Where("id = ?", id).
			Updates(map[string]any{"status": status, "updated_at": time.Now().Unix()}).Error
	})
}

func CancelUserInvoiceRequest(id, userId int) error {
	return DB.Transaction(func(tx *gorm.DB) error {
		var record InvoiceRequest
		if err := lockForUpdate(tx).Where("id = ? AND user_id = ?", id, userId).First(&record).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrInvoiceNotFound
			}
			return err
		}
		if record.Status != InvoiceStatusPending {
			return ErrInvoiceCannotModify
		}
		return tx.Delete(&record).Error
	})
}
