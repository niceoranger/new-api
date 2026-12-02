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
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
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
	common.ApiSuccess(c, ticket)
}

// ListSupportTickets returns the caller's tickets.
func ListSupportTickets(c *gin.Context) {
	pageInfo := common.GetPageQuery(c)
	tickets, total, err := model.ListUserSupportTickets(c.GetInt("id"), pageInfo)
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
	if !isAdminContext(c) && ticket.UserId != c.GetInt("id") {
		common.ApiErrorStatus(c, http.StatusForbidden, common.NewMessage("Permission denied"))
		return
	}
	messages, err := model.ListSupportTicketMessages(ticketId)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{"ticket": ticket, "messages": messages})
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
	tickets, total, err := model.ListAllSupportTickets(pageInfo, strings.TrimSpace(c.Query("status")))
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
	common.ApiSuccess(c, nil)
}

func isAdminContext(c *gin.Context) bool {
	role := c.GetInt("role")
	return role >= common.RoleAdminUser
}
