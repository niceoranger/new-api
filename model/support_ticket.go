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
	TicketStatusOpen       = "open"
	TicketStatusProcessing = "processing"
	TicketStatusClosed     = "closed"
)

// SupportTicket is a user-raised support thread with the operator.
type SupportTicket struct {
	Id          int    `json:"id" gorm:"primaryKey"`
	UserId      int    `json:"user_id" gorm:"index"`
	Title       string `json:"title" gorm:"type:varchar(200)"`
	Category    string `json:"category" gorm:"type:varchar(32)"`
	Status      string `json:"status" gorm:"type:varchar(16);index"`
	LastReplyAt int64  `json:"last_reply_at" gorm:"bigint;default:0"`
	CreatedAt   int64  `json:"created_at" gorm:"bigint"`
	UpdatedAt   int64  `json:"updated_at" gorm:"bigint"`
}

// SupportTicketMessage is one message inside a ticket; admin replies are
// attributed to the operator instead of the ticket owner.
type SupportTicketMessage struct {
	Id        int    `json:"id" gorm:"primaryKey"`
	TicketId  int    `json:"ticket_id" gorm:"index"`
	UserId    int    `json:"user_id"`
	IsAdmin   bool   `json:"is_admin"`
	Content   string `json:"content" gorm:"type:text"`
	CreatedAt int64  `json:"created_at" gorm:"bigint"`
}

func IsValidTicketStatus(status string) bool {
	switch status {
	case TicketStatusOpen, TicketStatusProcessing, TicketStatusClosed:
		return true
	default:
		return false
	}
}

func CreateSupportTicket(ticket *SupportTicket, firstMessage string) error {
	now := time.Now().Unix()
	ticket.CreatedAt = now
	ticket.UpdatedAt = now
	ticket.LastReplyAt = now
	if !IsValidTicketStatus(ticket.Status) {
		ticket.Status = TicketStatusOpen
	}
	if err := DB.Create(ticket).Error; err != nil {
		return err
	}
	return DB.Create(&SupportTicketMessage{
		TicketId:  ticket.Id,
		UserId:    ticket.UserId,
		IsAdmin:   false,
		Content:   strings.TrimSpace(firstMessage),
		CreatedAt: now,
	}).Error
}

func ListUserSupportTickets(userId int, pageInfo *common.PageInfo) ([]*SupportTicket, int64, error) {
	var tickets []*SupportTicket
	var total int64
	query := DB.Model(&SupportTicket{}).Where("user_id = ?", userId)
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	err := query.Order("last_reply_at desc, id desc").
		Limit(pageInfo.GetPageSize()).Offset(pageInfo.GetStartIdx()).
		Find(&tickets).Error
	return tickets, total, err
}

func ListAllSupportTickets(pageInfo *common.PageInfo, status string) ([]*SupportTicket, int64, error) {
	var tickets []*SupportTicket
	var total int64
	query := DB.Model(&SupportTicket{})
	if status != "" {
		query = query.Where("status = ?", status)
	}
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	err := query.Order("last_reply_at desc, id desc").
		Limit(pageInfo.GetPageSize()).Offset(pageInfo.GetStartIdx()).
		Find(&tickets).Error
	return tickets, total, err
}

func GetSupportTicket(id int) (*SupportTicket, error) {
	var ticket SupportTicket
	if err := DB.First(&ticket, "id = ?", id).Error; err != nil {
		return nil, err
	}
	return &ticket, nil
}

func ListSupportTicketMessages(ticketId int) ([]*SupportTicketMessage, error) {
	var messages []*SupportTicketMessage
	err := DB.Where("ticket_id = ?", ticketId).Order("id asc").Find(&messages).Error
	return messages, err
}

func AddSupportTicketMessage(ticketId, userId int, isAdmin bool, content string) error {
	content = strings.TrimSpace(content)
	if content == "" {
		return errors.New("message content is required")
	}
	now := time.Now().Unix()
	if err := DB.Create(&SupportTicketMessage{
		TicketId:  ticketId,
		UserId:    userId,
		IsAdmin:   isAdmin,
		Content:   content,
		CreatedAt: now,
	}).Error; err != nil {
		return err
	}
	updates := map[string]any{"last_reply_at": now, "updated_at": now}
	// An operator reply moves an untouched ticket into processing
	if isAdmin {
		updates["status"] = TicketStatusProcessing
	}
	query := DB.Model(&SupportTicket{}).Where("id = ?", ticketId)
	if isAdmin {
		query = query.Where("status = ?", TicketStatusOpen)
	}
	if err := query.Updates(updates).Error; err != nil {
		return err
	}
	return nil
}

func SetSupportTicketStatus(ticketId int, status string) error {
	if !IsValidTicketStatus(status) {
		return errors.New("invalid ticket status")
	}
	return DB.Model(&SupportTicket{}).
		Where("id = ?", ticketId).
		Updates(map[string]any{"status": status, "updated_at": time.Now().Unix()}).Error
}
