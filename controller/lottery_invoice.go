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
	"errors"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
)

const lotteryHistoryLimit = 20

// GetLotteryStatus returns whether today's draw is available plus recent draws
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
		"drawn_today": today != nil,
		"today":       today,
		"history":     history,
		"prizes":      model.DefaultLotteryPrizes,
	})
}

// DrawLottery performs today's draw
func DrawLottery(c *gin.Context) {
	userId := c.GetInt("id")
	record, err := model.DrawLottery(userId)
	if err != nil {
		common.ApiErrorMsg(c, err.Error())
		return
	}
	common.ApiSuccess(c, record)
}

type createInvoiceRequest struct {
	Amount float64 `json:"amount"`
	Title  string  `json:"title"`
	TaxNo  string  `json:"tax_no"`
	Email  string  `json:"email"`
	Remark string  `json:"remark"`
}

type invoiceStatusRequest struct {
	Status string `json:"status"`
}

// CreateInvoiceRequest records a user's invoice request
func CreateInvoiceRequest(c *gin.Context) {
	var req createInvoiceRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		common.ApiErrorMsg(c, "invalid request")
		return
	}
	title := strings.TrimSpace(req.Title)
	if req.Amount <= 0 || title == "" {
		common.ApiErrorMsg(c, "amount and title are required")
		return
	}
	record := &model.InvoiceRequest{
		UserId: c.GetInt("id"),
		Amount: req.Amount,
		Title:  title,
		TaxNo:  strings.TrimSpace(req.TaxNo),
		Email:  strings.TrimSpace(req.Email),
		Remark: strings.TrimSpace(req.Remark),
		Status: model.InvoiceStatusPending,
	}
	if err := model.CreateInvoiceRequest(record); err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, record)
}

// ListInvoiceRequests returns the caller's invoice requests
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

// ListAllInvoiceRequests returns every invoice request for operators
func ListAllInvoiceRequests(c *gin.Context) {
	pageInfo := common.GetPageQuery(c)
	records, total, err := model.ListAllInvoiceRequests(pageInfo, c.Query("status"))
	if err != nil {
		common.ApiError(c, err)
		return
	}
	pageInfo.SetTotal(int(total))
	pageInfo.SetItems(records)
	common.ApiSuccess(c, pageInfo)
}

// UpdateInvoiceRequestStatus lets an operator mark a request issued or rejected
func UpdateInvoiceRequestStatus(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		common.ApiErrorMsg(c, "invalid invoice id")
		return
	}
	var req invoiceStatusRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		common.ApiErrorMsg(c, "invalid request")
		return
	}
	if err := model.SetInvoiceRequestStatus(id, req.Status); err != nil {
		if errors.Is(err, model.ErrInvoiceStatusInvalid) {
			common.ApiErrorMsg(c, err.Error())
			return
		}
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, nil)
}
