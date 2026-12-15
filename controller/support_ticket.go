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
package controller

import (
	"fmt"
	"html"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/bytedance/gopkg/util/gopool"
	"github.com/gin-gonic/gin"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/service/authz"
)

const (
	maxTicketTitleLen    = 200
	maxTicketCategoryLen = 32
	maxTicketContentLen  = 10000
)

type createTicketRequest struct {
	Title    string `json:"title"`
	Category string `json:"category"`
	Content  string `json:"content"`
}

type ticketReplyRequest struct {
	Content string `json:"content"`
}

type ticketStatusRequest struct {
	Status string `json:"status"`
}

// CreateSupportTicket creates a ticket and its first message for the caller.
func CreateSupportTicket(c *gin.Context) {
	var req createTicketRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	title := strings.TrimSpace(req.Title)
	category := strings.TrimSpace(req.Category)
	content := strings.TrimSpace(req.Content)
	if title == "" || content == "" {
		common.ApiErrorT(c, "Title and content are required")
		return
	}
	if len([]rune(title)) > maxTicketTitleLen {
		common.ApiErrorT(c, "Title is too long")
		return
	}
	if len([]rune(category)) > maxTicketCategoryLen || len([]rune(content)) > maxTicketContentLen {
		common.ApiErrorT(c, "Input exceeds maximum allowed length")
		return
	}
	if category == "" {
		category = "general"
	}
	if !model.IsValidTicketCategory(category) {
		common.ApiErrorT(c, "Invalid ticket category")
		return
	}

	ticket := &model.SupportTicket{
		UserId:   c.GetInt("id"),
		Title:    title,
		Category: category,
		Status:   model.TicketStatusOpen,
	}
	if err := model.CreateSupportTicket(ticket, content); err != nil {
		common.ApiError(c, err)
		return
	}
	service.NotifyTicketAdmins(func(_ string) (string, string) {
		return "New support ticket", fmt.Sprintf(
			"User %d opened ticket #%d: %s", ticket.UserId, ticket.Id, html.EscapeString(ticket.Title),
		)
	})
	common.ApiSuccess(c, ticket)
}

// ListSupportTickets returns the caller's tickets.
func ListSupportTickets(c *gin.Context) {
	pageInfo := common.GetPageQuery(c)
	keyword := strings.TrimSpace(c.Query("keyword"))
	if len([]rune(keyword)) > 100 {
		keyword = string([]rune(keyword)[:100])
	}
	filter := model.SupportTicketFilter{
		Keyword:  keyword,
		Category: strings.TrimSpace(c.Query("category")),
		Status:   strings.TrimSpace(c.Query("status")),
	}
	tickets, total, err := model.ListUserSupportTickets(c.GetInt("id"), pageInfo, filter)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	pageInfo.SetTotal(int(total))
	pageInfo.SetItems(tickets)
	common.ApiSuccess(c, pageInfo)
}

// GetSupportTicket returns one ticket with its messages; users may only read
// their own tickets, administrators may read any.
func GetSupportTicket(c *gin.Context) {
	ticketId, err := strconv.Atoi(c.Param("id"))
	if err != nil || ticketId <= 0 {
		common.ApiErrorT(c, "Invalid ticket ID")
		return
	}
	ticket, err := model.GetSupportTicket(ticketId)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	userId := c.GetInt("id")
	// Operators need the ticket-read permission (and matching PAT scope when
	// authenticating with an access token) to open someone else's ticket;
	// being an administrator alone is not enough.
	if ticket.UserId != userId {
		hasAccess := isAdminContext(c) && authz.Can(userId, c.GetInt("role"), authz.SupportTicketRead)
		if hasAccess && c.GetBool("use_access_token") {
			hasAccess = slices.Contains(
				c.GetStringSlice("access_token_scopes"),
				service.AccessTokenScopeOf(authz.SupportTicketRead),
			)
		}
		if !hasAccess {
			common.ApiErrorStatus(c, http.StatusForbidden, common.NewMessage("Permission denied"))
			return
		}
	}
	var offset *int
	if raw, ok := c.GetQuery("offset"); ok {
		value, _ := strconv.Atoi(raw)
		offset = &value
	}
	beforeID, _ := strconv.Atoi(c.Query("before_id"))
	limit, _ := strconv.Atoi(c.Query("limit"))
	messages, hasMore, err := model.ListSupportTicketMessagePage(ticketId, beforeID, offset, limit)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	// Only reading another user's ticket is an operator read. An operator
	// reading their own ticket must clear the user unread marker instead.
	if len(messages) > 0 && beforeID == 0 && (offset == nil || !hasMore) {
		if err := model.MarkSupportTicketRead(messages[len(messages)-1], userId, ticket.UserId != userId); err != nil {
			common.SysLog(common.LogText("failed to mark ticket %d as read: %s", ticketId, err.Error()))
		}
	}
	common.ApiSuccess(c, gin.H{"ticket": ticket, "messages": messages, "has_more": hasMore})
}

// ReplySupportTicket appends a user reply.
func ReplySupportTicket(c *gin.Context) {
	handleTicketReply(c, false)
}

// AdminReplySupportTicket appends an operator reply.
func AdminReplySupportTicket(c *gin.Context) {
	handleTicketReply(c, true)
}

func handleTicketReply(c *gin.Context, isAdmin bool) {
	ticketId, err := strconv.Atoi(c.Param("id"))
	if err != nil || ticketId <= 0 {
		common.ApiErrorT(c, "Invalid ticket ID")
		return
	}
	var req ticketReplyRequest
	if err := c.ShouldBindJSON(&req); err != nil || strings.TrimSpace(req.Content) == "" {
		common.ApiErrorT(c, "Content is required")
		return
	}
	if len([]rune(strings.TrimSpace(req.Content))) > maxTicketContentLen {
		common.ApiErrorT(c, "Input exceeds maximum allowed length")
		return
	}
	ticket, err := model.GetSupportTicket(ticketId)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if !isAdmin && ticket.UserId != c.GetInt("id") {
		common.ApiErrorStatus(c, http.StatusForbidden, common.NewMessage("Permission denied"))
		return
	}
	if err := model.AddSupportTicketMessage(ticketId, c.GetInt("id"), isAdmin, req.Content); err != nil {
		common.ApiError(c, err)
		return
	}
	if isAdmin {
		notifyTicketOwner(ticket, "Support ticket updated", fmt.Sprintf(
			"Ticket #%d received a new operator reply.", ticket.Id,
		))
		recordManageAuditFor(c, ticket.UserId, "support_ticket.admin_reply", map[string]any{
			"ticket_id": ticket.Id,
			"title":     ticket.Title,
		})
	} else {
		service.NotifyTicketAdmins(func(_ string) (string, string) {
			return "New support ticket reply", fmt.Sprintf(
				"User %d replied to ticket #%d: %s", ticket.UserId, ticket.Id, html.EscapeString(ticket.Title),
			)
		})
	}
	common.ApiSuccess(c, nil)
}

// CloseSupportTicket lets the ticket owner close their own ticket.
func CloseSupportTicket(c *gin.Context) {
	ticketId, err := strconv.Atoi(c.Param("id"))
	if err != nil || ticketId <= 0 {
		common.ApiErrorT(c, "Invalid ticket ID")
		return
	}
	if err := model.CloseUserSupportTicket(ticketId, c.GetInt("id")); err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, nil)
}

// ListAllSupportTickets returns every ticket for operators.
func ListAllSupportTickets(c *gin.Context) {
	pageInfo := common.GetPageQuery(c)
	keyword := strings.TrimSpace(c.Query("keyword"))
	if len([]rune(keyword)) > 100 {
		keyword = string([]rune(keyword)[:100])
	}
	filter := model.SupportTicketFilter{
		Keyword:  keyword,
		Category: strings.TrimSpace(c.Query("category")),
		Status:   strings.TrimSpace(c.Query("status")),
	}
	tickets, total, err := model.ListAllSupportTickets(pageInfo, filter)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	pageInfo.SetTotal(int(total))
	pageInfo.SetItems(tickets)
	common.ApiSuccess(c, pageInfo)
}

// UpdateSupportTicketStatus lets an operator close or reopen a ticket.
func UpdateSupportTicketStatus(c *gin.Context) {
	ticketId, err := strconv.Atoi(c.Param("id"))
	if err != nil || ticketId <= 0 {
		common.ApiErrorT(c, "Invalid ticket ID")
		return
	}
	var req ticketStatusRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	if err := model.SetSupportTicketStatus(ticketId, strings.TrimSpace(req.Status)); err != nil {
		common.ApiError(c, err)
		return
	}
	if ticket, err := model.GetSupportTicket(ticketId); err == nil && ticket != nil {
		notifyTicketOwner(ticket, "Support ticket updated", fmt.Sprintf(
			"Ticket #%d status changed to %s.", ticket.Id, html.EscapeString(ticket.Status),
		))
		recordManageAuditFor(c, ticket.UserId, "support_ticket.admin_status", map[string]any{
			"ticket_id": ticket.Id,
			"status":    ticket.Status,
		})
	}
	common.ApiSuccess(c, nil)
}

func notifyTicketOwner(ticket *model.SupportTicket, title, content string) {
	if ticket == nil {
		return
	}
	user, err := model.GetUserById(ticket.UserId, false)
	if err != nil || user == nil {
		return
	}
	userSetting, _ := model.GetUserSetting(user.Id, false)
	if strings.TrimSpace(user.Email) == "" && strings.TrimSpace(userSetting.NotificationEmail) == "" && strings.TrimSpace(userSetting.WebhookUrl) == "" && strings.TrimSpace(userSetting.BarkUrl) == "" && strings.TrimSpace(userSetting.GotifyUrl) == "" {
		return
	}
	uid, email := user.Id, user.Email
	gopool.Go(func() {
		if notifyErr := service.NotifyUser(uid, email, userSetting, dto.NewNotify(dto.NotifyTypeTicketUpdate, title, content, nil)); notifyErr != nil {
			common.SysLog(common.LogText("failed to notify user %d about ticket update: %s", uid, notifyErr.Error()))
		}
	})
}

func isAdminContext(c *gin.Context) bool {
	role := c.GetInt("role")
	return role >= common.RoleAdminUser
}
