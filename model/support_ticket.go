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
	"gorm.io/gorm"
)

const (
	TicketStatusOpen       = "open"
	TicketStatusProcessing = "processing"
	TicketStatusClosed     = "closed"
)

var (
	ErrTicketNotFound      error = common.NewMessage("Ticket not found")
	ErrTicketClosed        error = common.NewMessage("Ticket is closed")
	ErrTicketStatusInvalid error = common.NewMessage("Invalid ticket status")
)

// SupportTicket is a user-raised support thread with the operator.
type SupportTicket struct {
	Id          int    `json:"id" gorm:"primaryKey"`
	UserId      int    `json:"user_id" gorm:"index"`
	Username    string `json:"username,omitempty" gorm:"-"`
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
	content := strings.TrimSpace(firstMessage)
	if content == "" {
		return common.NewMessage("Content is required")
	}
	now := time.Now().Unix()
	ticket.CreatedAt = now
	ticket.UpdatedAt = now
	ticket.LastReplyAt = now
	if !IsValidTicketStatus(ticket.Status) {
		ticket.Status = TicketStatusOpen
	}
	return DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(ticket).Error; err != nil {
			return err
		}
		return tx.Create(&SupportTicketMessage{
			TicketId:  ticket.Id,
			UserId:    ticket.UserId,
			IsAdmin:   false,
			Content:   content,
			CreatedAt: now,
		}).Error
	})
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
	if err != nil {
		return nil, 0, err
	}
	userIds := make([]int, 0, len(tickets))
	for _, t := range tickets {
		userIds = append(userIds, t.UserId)
	}
	if usernames := populateUsernamesForIds(userIds); len(usernames) > 0 {
		for _, t := range tickets {
			t.Username = usernames[t.UserId]
		}
	}
	return tickets, total, nil
}

func GetSupportTicket(id int) (*SupportTicket, error) {
	var ticket SupportTicket
	if err := DB.First(&ticket, "id = ?", id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrTicketNotFound
		}
		return nil, err
	}
	if usernames := populateUsernamesForIds([]int{ticket.UserId}); len(usernames) > 0 {
		ticket.Username = usernames[ticket.UserId]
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
		return common.NewMessage("Content is required")
	}
	now := time.Now().Unix()
	return DB.Transaction(func(tx *gorm.DB) error {
		var ticket SupportTicket
		if err := lockForUpdate(tx).Where("id = ?", ticketId).First(&ticket).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrTicketNotFound
			}
			return err
		}
		if ticket.Status == TicketStatusClosed {
			return ErrTicketClosed
		}
		if err := tx.Create(&SupportTicketMessage{
			TicketId:  ticketId,
			UserId:    userId,
			IsAdmin:   isAdmin,
			Content:   content,
			CreatedAt: now,
		}).Error; err != nil {
			return err
		}
		updates := map[string]any{"last_reply_at": now, "updated_at": now}
		// An operator reply moves an untouched ticket into processing, while still
		// updating timestamps for replies on already-processing tickets.
		if isAdmin && ticket.Status == TicketStatusOpen {
			updates["status"] = TicketStatusProcessing
		}
		return tx.Model(&SupportTicket{}).Where("id = ?", ticketId).Updates(updates).Error
	})
}

func SetSupportTicketStatus(ticketId int, status string) error {
	if !IsValidTicketStatus(status) {
		return ErrTicketStatusInvalid
	}
	res := DB.Model(&SupportTicket{}).
		Where("id = ?", ticketId).
		Updates(map[string]any{"status": status, "updated_at": time.Now().Unix()})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrTicketNotFound
	}
	return nil
}

func CloseUserSupportTicket(ticketId, userId int) error {
	res := DB.Model(&SupportTicket{}).
		Where("id = ? AND user_id = ?", ticketId, userId).
		Updates(map[string]any{"status": TicketStatusClosed, "updated_at": time.Now().Unix()})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrTicketNotFound
	}
	return nil
}
