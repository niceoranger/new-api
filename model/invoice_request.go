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
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
)

const (
	InvoiceStatusPending  = "pending"
	InvoiceStatusIssued   = "issued"
	InvoiceStatusRejected = "rejected"
)

var ErrInvoiceStatusInvalid = errors.New("invalid invoice status")

// InvoiceRequest is a user's request for a receipt/invoice covering a paid
// top-up amount.
type InvoiceRequest struct {
	Id        int     `json:"id" gorm:"primaryKey"`
	UserId    int     `json:"user_id" gorm:"index"`
	Amount    float64 `json:"amount"`
	Title     string  `json:"title" gorm:"type:varchar(200)"`
	TaxNo     string  `json:"tax_no" gorm:"type:varchar(64)"`
	Email     string  `json:"email" gorm:"type:varchar(128)"`
	Remark    string  `json:"remark" gorm:"type:text"`
	Status    string  `json:"status" gorm:"type:varchar(16);index"`
	CreatedAt int64   `json:"created_at" gorm:"bigint"`
	UpdatedAt int64   `json:"updated_at" gorm:"bigint"`
}

func IsValidInvoiceStatus(status string) bool {
	switch status {
	case InvoiceStatusPending, InvoiceStatusIssued, InvoiceStatusRejected:
		return true
	default:
		return false
	}
}

func CreateInvoiceRequest(record *InvoiceRequest) error {
	if strings.TrimSpace(record.Title) == "" || record.Amount <= 0 {
		return errors.New("amount and title are required")
	}
	now := time.Now().Unix()
	record.CreatedAt = now
	record.UpdatedAt = now
	if !IsValidInvoiceStatus(record.Status) {
		record.Status = InvoiceStatusPending
	}
	return DB.Create(record).Error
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
	return records, total, err
}

func SetInvoiceRequestStatus(id int, status string) error {
	if !IsValidInvoiceStatus(status) {
		return ErrInvoiceStatusInvalid
	}
	return DB.Model(&InvoiceRequest{}).
		Where("id = ?", id).
		Updates(map[string]any{"status": status, "updated_at": time.Now().Unix()}).Error
}
