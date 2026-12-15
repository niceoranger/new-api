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
	"slices"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

const (
	TicketStatusOpen       = "open"
	TicketStatusProcessing = "processing"
	TicketStatusClosed     = "closed"

	MaxOpenTicketsPerUser = 5
	MaxMessagesPerTicket  = 200
)

var ValidTicketCategories = []string{"general", "billing", "technical", "account", "invoice", "other"}

func IsValidTicketCategory(category string) bool {
	for _, allowed := range ValidTicketCategories {
		if category == allowed {
			return true
		}
	}
	return false
}

var (
	ErrTicketNotFound      error = common.NewMessage("Ticket not found")
	ErrTicketClosed        error = common.NewMessage("Ticket is closed")
	ErrTicketStatusInvalid error = common.NewMessage("Invalid ticket status")
)

// SupportTicket is a user-raised support thread with the operator.
type SupportTicket struct {
	Id               int    `json:"id" gorm:"primaryKey"`
	UserId           int    `json:"user_id" gorm:"index;index:idx_support_tickets_user_reply,priority:1"`
	Username         string `json:"username,omitempty" gorm:"-"`
	Title            string `json:"title" gorm:"type:varchar(200)"`
	Category         string `json:"category" gorm:"type:varchar(32)"`
	Status           string `json:"status" gorm:"type:varchar(16);index"`
	LastReplyAt      int64  `json:"last_reply_at" gorm:"bigint;default:0;index:idx_support_tickets_reply;index:idx_support_tickets_user_reply,priority:2"`
	LastReplyByAdmin bool   `json:"last_reply_by_admin"`
	UserLastReadAt   int64  `json:"user_last_read_at" gorm:"bigint;default:0"`
	AdminLastReadAt  int64  `json:"admin_last_read_at" gorm:"bigint;default:0"`
	Unread           bool   `json:"unread" gorm:"-"`
	CreatedAt        int64  `json:"created_at" gorm:"bigint"`
	UpdatedAt        int64  `json:"updated_at" gorm:"bigint"`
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
	ticket.Category = strings.TrimSpace(ticket.Category)
	if ticket.Category == "" {
		ticket.Category = "general"
	} else if !IsValidTicketCategory(ticket.Category) {
		return common.NewMessage("Invalid ticket category")
	}
	now := time.Now().Unix()
	ticket.CreatedAt = now
	ticket.UpdatedAt = now
	ticket.LastReplyAt = now
	ticket.LastReplyByAdmin = false
	if !IsValidTicketStatus(ticket.Status) {
		ticket.Status = TicketStatusOpen
	}
	return DB.Transaction(func(tx *gorm.DB) error {
		// Serialize the count and insert on the same row even when no tickets exist yet.
		if err := lockForUpdate(tx).Select("id").First(&User{}, "id = ?", ticket.UserId).Error; err != nil {
			return err
		}
		var openCount int64
		if err := tx.Model(&SupportTicket{}).
			Where("user_id = ? AND status IN ?", ticket.UserId, []string{TicketStatusOpen, TicketStatusProcessing}).
			Count(&openCount).Error; err != nil {
			return err
		}
		if openCount >= MaxOpenTicketsPerUser {
			return common.NewMessage("Too many open support tickets, please close resolved tickets before opening a new one")
		}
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

type SupportTicketFilter struct {
	Keyword  string
	Category string
	Status   string
}

func applySupportTicketFilters(query *gorm.DB, filter SupportTicketFilter) (*gorm.DB, error) {
	if filter.Status != "" {
		query = query.Where("status = ?", filter.Status)
	}
	if filter.Category != "" {
		query = query.Where("category = ?", filter.Category)
	}
	if kw := strings.TrimSpace(filter.Keyword); kw != "" {
		escaped := strings.ReplaceAll(kw, "!", "!!")
		escaped = strings.ReplaceAll(escaped, "%", "!%")
		escaped = strings.ReplaceAll(escaped, "_", "!_")
		pattern := "%" + strings.ToLower(escaped) + "%"
		query = query.Where(
			"(LOWER(title) LIKE ? ESCAPE '!' OR EXISTS (SELECT 1 FROM support_ticket_messages m WHERE m.ticket_id = support_tickets.id AND LOWER(m.content) LIKE ? ESCAPE '!'))",
			pattern, pattern,
		)
	}
	return query, nil
}

func ListUserSupportTickets(userId int, pageInfo *common.PageInfo, filter SupportTicketFilter) ([]*SupportTicket, int64, error) {
	var tickets []*SupportTicket
	var total int64
	query, err := applySupportTicketFilters(DB.Model(&SupportTicket{}).Where("user_id = ?", userId), filter)
	if err != nil {
		return nil, 0, err
	}
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	if err := query.Order("last_reply_at desc, id desc").
		Limit(pageInfo.GetPageSize()).Offset(pageInfo.GetStartIdx()).
		Find(&tickets).Error; err != nil {
		return nil, 0, err
	}
	for _, ticket := range tickets {
		ticket.Unread = ticket.LastReplyByAdmin && ticket.LastReplyAt > ticket.UserLastReadAt
	}
	return tickets, total, nil
}

func ListAllSupportTickets(pageInfo *common.PageInfo, filter SupportTicketFilter) ([]*SupportTicket, int64, error) {
	var tickets []*SupportTicket
	var total int64
	query, err := applySupportTicketFilters(DB.Model(&SupportTicket{}), filter)
	if err != nil {
		return nil, 0, err
	}
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	if err := query.Order("last_reply_at desc, id desc").
		Limit(pageInfo.GetPageSize()).Offset(pageInfo.GetStartIdx()).
		Find(&tickets).Error; err != nil {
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
	for _, ticket := range tickets {
		ticket.Unread = !ticket.LastReplyByAdmin && ticket.LastReplyAt > ticket.AdminLastReadAt
	}
	return tickets, total, nil
}

// MarkSupportTicketRead advances only to a delivered message that is still
// the newest reply. An older page or a concurrent reply must stay unread.
func MarkSupportTicketRead(last *SupportTicketMessage, userID int, isAdmin bool) error {
	newer := DB.Model(&SupportTicketMessage{}).Select("1").Where("ticket_id = ? AND id > ?", last.TicketId, last.Id)
	query := DB.Model(&SupportTicket{}).Where("id = ? AND NOT EXISTS (?)", last.TicketId, newer)
	column := "admin_last_read_at"
	if !isAdmin {
		query = query.Where("user_id = ?", userID)
		column = "user_last_read_at"
	}
	return query.Where(column+" < ?", last.CreatedAt).UpdateColumn(column, last.CreatedAt).Error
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
	messages, _, err := ListSupportTicketMessagePage(ticketId, 0, nil, MaxMessagesPerTicket)
	return messages, err
}

// ListSupportTicketMessagePage returns messages in reading order. Explicit
// offsets retain the original oldest-first API. The default and before_id
// cursor fetch the newest remaining messages without shifting on new replies.
func ListSupportTicketMessagePage(ticketID, beforeID int, offset *int, limit int) ([]*SupportTicketMessage, bool, error) {
	if limit <= 0 || limit > MaxMessagesPerTicket {
		limit = MaxMessagesPerTicket
	}
	query := DB.Where("ticket_id = ?", ticketID)
	if offset != nil {
		query = query.Order("id asc").Offset(max(0, *offset))
	} else {
		query = query.Order("id desc")
		if beforeID > 0 {
			query = query.Where("id < ?", beforeID)
		}
	}
	var messages []*SupportTicketMessage
	if err := query.Limit(limit + 1).Find(&messages).Error; err != nil {
		return nil, false, err
	}
	hasMore := len(messages) > limit
	if hasMore {
		messages = messages[:limit]
	}
	if offset == nil {
		slices.Reverse(messages)
	}
	return messages, hasMore, nil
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
		var msgCount int64
		if err := tx.Model(&SupportTicketMessage{}).Where("ticket_id = ?", ticketId).Count(&msgCount).Error; err != nil {
			return err
		}
		if msgCount >= MaxMessagesPerTicket {
			return common.NewMessage("Maximum messages reached for this ticket; please open a new ticket")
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
		updates := map[string]any{
			"last_reply_at":       now,
			"last_reply_by_admin": isAdmin,
			"updated_at":          now,
		}
		// Reads and replies can share a Unix second. Keep the new reply unread.
		if isAdmin && ticket.UserLastReadAt >= now {
			updates["user_last_read_at"] = now - 1
		} else if !isAdmin && ticket.AdminLastReadAt >= now {
			updates["admin_last_read_at"] = now - 1
		}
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
