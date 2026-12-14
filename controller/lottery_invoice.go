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
	"math"
	"net/mail"
	"strconv"
	"strings"

	"github.com/bytedance/gopkg/util/gopool"
	"github.com/gin-gonic/gin"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/operation_setting"
)

const (
	lotteryHistoryLimit   = 20
	maxInvoiceTitleLen    = 200
	maxInvoiceTaxNoLen    = 64
	maxInvoiceAddressLen  = 256
	maxInvoicePhoneLen    = 64
	maxInvoiceBankNameLen = 128
	maxInvoiceBankAcctLen = 64
	maxInvoiceEmailLen    = 128
	maxInvoiceRemarkLen   = 1000
)

// GetLotteryStatus returns whether today's draw is available plus recent draws.
func GetLotteryStatus(c *gin.Context) {
	userId := c.GetInt("id")
	today, err := model.GetTodayLotteryRecord(userId)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	history, err := model.ListLotteryRecords(userId, lotteryHistoryLimit)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{
		"enabled":     operation_setting.IsLotteryEnabled(),
		"drawn_today": today != nil,
		"today":       today,
		"history":     history,
		"prizes":      model.GetLotteryPrizes(),
	})
}

// DrawLottery performs today's draw.
func DrawLottery(c *gin.Context) {
	if !operation_setting.IsLotteryEnabled() {
		common.ApiError(c, model.ErrLotteryDisabled)
		return
	}
	userId := c.GetInt("id")
	record, err := model.DrawLottery(userId)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, record)
}

type createInvoiceRequest struct {
	Amount         float64 `json:"amount"`
	Currency       string  `json:"currency"`
	InvoiceType    string  `json:"invoice_type"`
	Title          string  `json:"title"`
	TaxNo          string  `json:"tax_no"`
	CompanyAddress string  `json:"company_address"`
	CompanyPhone   string  `json:"company_phone"`
	BankName       string  `json:"bank_name"`
	BankAccount    string  `json:"bank_account"`
	Email          string  `json:"email"`
	Remark         string  `json:"remark"`
}

type invoiceStatusRequest struct {
	Status       string `json:"status"`
	InvoiceNo    string `json:"invoice_no"`
	FileUrl      string `json:"file_url"`
	RejectReason string `json:"reject_reason"`
}

// GetInvoiceSummary returns the caller's paid, already-claimed, and available
// invoiceable amounts for each payment currency.
func GetInvoiceSummary(c *gin.Context) {
	summaries, err := model.GetUserInvoiceSummary(c.GetInt("id"))
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, summaries)
}

// CreateInvoiceRequest records a user's invoice request.
func CreateInvoiceRequest(c *gin.Context) {
	var req createInvoiceRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	title := strings.TrimSpace(req.Title)
	taxNo := strings.TrimSpace(req.TaxNo)
	companyAddress := strings.TrimSpace(req.CompanyAddress)
	companyPhone := strings.TrimSpace(req.CompanyPhone)
	bankName := strings.TrimSpace(req.BankName)
	bankAccount := strings.TrimSpace(req.BankAccount)
	email := strings.TrimSpace(req.Email)
	remark := strings.TrimSpace(req.Remark)

	if math.IsNaN(req.Amount) || math.IsInf(req.Amount, 0) || req.Amount <= 0 || title == "" {
		common.ApiErrorT(c, "Amount and title are required")
		return
	}
	if len([]rune(title)) > maxInvoiceTitleLen {
		common.ApiErrorT(c, "Title is too long")
		return
	}
	if len([]rune(taxNo)) > maxInvoiceTaxNoLen ||
		len([]rune(companyAddress)) > maxInvoiceAddressLen ||
		len([]rune(companyPhone)) > maxInvoicePhoneLen ||
		len([]rune(bankName)) > maxInvoiceBankNameLen ||
		len([]rune(bankAccount)) > maxInvoiceBankAcctLen ||
		len([]rune(email)) > maxInvoiceEmailLen ||
		len([]rune(remark)) > maxInvoiceRemarkLen {
		common.ApiErrorT(c, "Input exceeds maximum allowed length")
		return
	}
	if email != "" {
		if addr, err := mail.ParseAddress(email); err != nil || addr.Address != email {
			common.ApiErrorT(c, "Invalid email address")
			return
		}
	}

	record := &model.InvoiceRequest{
		UserId:         c.GetInt("id"),
		Amount:         req.Amount,
		Currency:       strings.ToUpper(strings.TrimSpace(req.Currency)),
		InvoiceType:    strings.TrimSpace(req.InvoiceType),
		Title:          title,
		TaxNo:          taxNo,
		CompanyAddress: companyAddress,
		CompanyPhone:   companyPhone,
		BankName:       bankName,
		BankAccount:    bankAccount,
		Email:          email,
		Remark:         remark,
		Status:         model.InvoiceStatusPending,
	}
	if err := model.CreateInvoiceRequest(record); err != nil {
		common.ApiError(c, err)
		return
	}
	service.NotifyInvoiceAdmins(func(_ string) (string, string) {
		return "New invoice request", fmt.Sprintf(
			"User %d requested an invoice for %.2f %s (request #%d).",
			record.UserId, record.Amount, html.EscapeString(record.Currency), record.Id,
		)
	})
	common.ApiSuccess(c, record)
}

// CancelInvoiceRequest lets the caller cancel their own pending invoice request.
func CancelInvoiceRequest(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		common.ApiErrorT(c, "Invalid invoice ID")
		return
	}
	if err := model.CancelUserInvoiceRequest(id, c.GetInt("id")); err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, nil)
}

// ListInvoiceRequests returns the caller's invoice requests.
func ListInvoiceRequests(c *gin.Context) {
	pageInfo := common.GetPageQuery(c)
	records, total, err := model.ListUserInvoiceRequests(c.GetInt("id"), pageInfo)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	pageInfo.SetTotal(int(total))
	pageInfo.SetItems(records)
	common.ApiSuccess(c, pageInfo)
}

// ListAllInvoiceRequests returns every invoice request for operators.
func ListAllInvoiceRequests(c *gin.Context) {
	pageInfo := common.GetPageQuery(c)
	records, total, err := model.ListAllInvoiceRequests(pageInfo, strings.TrimSpace(c.Query("status")))
	if err != nil {
		common.ApiError(c, err)
		return
	}
	pageInfo.SetTotal(int(total))
	pageInfo.SetItems(records)
	common.ApiSuccess(c, pageInfo)
}

// UpdateInvoiceRequestStatus lets an operator mark a pending request issued or rejected.
func UpdateInvoiceRequestStatus(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		common.ApiErrorT(c, "Invalid invoice ID")
		return
	}
	var req invoiceStatusRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	record, err := model.SetInvoiceRequestStatus(
		id,
		strings.TrimSpace(req.Status),
		req.InvoiceNo,
		req.FileUrl,
		req.RejectReason,
		c.GetInt("id"),
	)
	if err != nil {
		common.ApiError(c, err)
		return
	}

	if user, err := model.GetUserById(record.UserId, false); err == nil && user != nil {
		userSetting, _ := model.GetUserSetting(user.Id, false)
		targetEmail := strings.TrimSpace(record.Email)
		if targetEmail == "" {
			targetEmail = strings.TrimSpace(user.Email)
		}
		if targetEmail != "" || strings.TrimSpace(userSetting.NotificationEmail) != "" || strings.TrimSpace(userSetting.WebhookUrl) != "" || strings.TrimSpace(userSetting.BarkUrl) != "" || strings.TrimSpace(userSetting.GotifyUrl) != "" {
			// When the user provided a dedicated invoice email (e.g. corporate
			// finance mailbox), always deliver by email regardless of their
			// general quota-warning NotifyType preference.
			if strings.TrimSpace(record.Email) != "" {
				userSetting.NotifyType = dto.NotifyTypeEmail
				userSetting.NotificationEmail = targetEmail
			}
			isEmailDelivery := userSetting.NotifyType == "" || userSetting.NotifyType == dto.NotifyTypeEmail
			content := fmt.Sprintf("Your invoice request #%d has been %s.", record.Id, html.EscapeString(record.Status))
			if record.InvoiceNo != "" {
				content += " Invoice No: " + html.EscapeString(record.InvoiceNo)
			}
			if (record.Status == model.InvoiceStatusRejected || record.Status == model.InvoiceStatusVoided) && record.RejectReason != "" {
				content += " Reason: " + html.EscapeString(record.RejectReason)
			}
			if record.FileUrl != "" {
				if isEmailDelivery {
					escapedURL := html.EscapeString(record.FileUrl)
					content += fmt.Sprintf(` File: <a href="%s">%s</a>`, escapedURL, escapedURL)
				} else {
					// Preserve query parameters (&) unescaped for plain-text channels.
					content += " File: " + record.FileUrl
				}
			}
			uid := user.Id
			gopool.Go(func() {
				if notifyErr := service.NotifyUserTransactional(uid, targetEmail, userSetting, dto.NewNotify(dto.NotifyTypeInvoiceUpdate, "Invoice request updated", content, nil)); notifyErr != nil {
					common.SysLog(common.LogText("failed to notify user %d about invoice update: %s", uid, notifyErr.Error()))
				}
			})
		}
	}

	recordManageAuditFor(c, record.UserId, "invoice."+record.Status, map[string]any{
		"invoice_id": record.Id,
		"currency":   record.Currency,
		"amount":     record.Amount,
		"status":     record.Status,
	})
	common.ApiSuccess(c, record)
}
