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
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
)

const (
	InvoiceStatusPending   = "pending"
	InvoiceStatusIssued    = "issued"
	InvoiceStatusRejected  = "rejected"
	InvoiceStatusCancelled = "cancelled"
	InvoiceStatusVoided    = "voided"
)

const (
	InvoiceTypePersonal       = "personal"
	InvoiceTypeCompanyNormal  = "company_normal"
	InvoiceTypeCompanySpecial = "company_special"
)

const (
	maxInvoiceNoLen           = 128
	maxInvoiceFileURLLen      = 512
	maxInvoiceRejectReasonLen = 500
	maxPendingInvoicesPerUser = 3
)

var (
	ErrInvoiceStatusInvalid      error = common.NewMessage("Invalid invoice status")
	ErrInvoiceNotFound           error = common.NewMessage("Invoice request not found")
	ErrInvoiceInsufficientAmount error = common.NewMessage("Requested amount exceeds available invoiceable balance")
	ErrInvoiceCannotModify       error = common.NewMessage("Invoice request status cannot be changed")
	ErrInvoiceCurrencyRequired   error = common.NewMessage("Invoice currency is required")
	ErrInvoiceTypeInvalid        error = common.NewMessage("Invalid invoice type")
	ErrInvoiceRejectReasonNeeded error = common.NewMessage("A rejection reason is required")
	ErrInvoiceVoidReasonNeeded   error = common.NewMessage("A void reason is required")
)

// InvoiceRequest is a user's request for a receipt/invoice covering a paid
// top-up amount. Currency scopes the request to one payment currency because
// top-up money is stored in the gateway's own currency.
type InvoiceRequest struct {
	Id             int     `json:"id" gorm:"primaryKey"`
	UserId         int     `json:"user_id" gorm:"index;index:idx_invoice_user_currency_status,priority:1"`
	Username       string  `json:"username,omitempty" gorm:"-"`
	Amount         float64 `json:"amount"`
	Currency       string  `json:"currency" gorm:"type:varchar(8);index;index:idx_invoice_user_currency_status,priority:2"`
	InvoiceType    string  `json:"invoice_type" gorm:"type:varchar(32)"`
	Title          string  `json:"title" gorm:"type:varchar(200)"`
	TaxNo          string  `json:"tax_no" gorm:"type:varchar(64)"`
	CompanyAddress string  `json:"company_address" gorm:"type:varchar(256)"`
	CompanyPhone   string  `json:"company_phone" gorm:"type:varchar(64)"`
	BankName       string  `json:"bank_name" gorm:"type:varchar(128)"`
	BankAccount    string  `json:"bank_account" gorm:"type:varchar(64)"`
	Email          string  `json:"email" gorm:"type:varchar(128)"`
	Remark         string  `json:"remark" gorm:"type:text"`
	Status         string  `json:"status" gorm:"type:varchar(16);index;index:idx_invoice_user_currency_status,priority:3"`
	InvoiceNo      string  `json:"invoice_no" gorm:"type:varchar(128)"`
	FileUrl        string  `json:"file_url" gorm:"type:varchar(512)"`
	RejectReason   string  `json:"reject_reason" gorm:"type:varchar(500)"`
	ReviewedBy     int     `json:"reviewed_by"`
	ReviewedAt     int64   `json:"reviewed_at" gorm:"bigint"`
	CreatedAt      int64   `json:"created_at" gorm:"bigint"`
	UpdatedAt      int64   `json:"updated_at" gorm:"bigint"`
}

// InvoiceSummary reports how much of a user's completed top-ups remains
// eligible for new invoice requests in one currency.
type InvoiceSummary struct {
	Currency        string  `json:"currency"`
	TotalPaid       float64 `json:"total_paid"`
	UsedAmount      float64 `json:"used_amount"`
	AvailableAmount float64 `json:"available_amount"`
}

func IsValidInvoiceStatus(status string) bool {
	switch status {
	case InvoiceStatusPending, InvoiceStatusIssued, InvoiceStatusRejected, InvoiceStatusCancelled, InvoiceStatusVoided:
		return true
	default:
		return false
	}
}

func IsValidInvoiceType(invoiceType string) bool {
	switch invoiceType {
	case InvoiceTypePersonal, InvoiceTypeCompanyNormal, InvoiceTypeCompanySpecial:
		return true
	default:
		return false
	}
}

// Top-up orders whose money is what the customer paid in the order currency.
// A Stripe wallet top-up is left out: it stores the credited quota in units,
// while the charge is the Stripe price, which is not recorded on the order.
const invoicePaidMoneyOrders = "(COALESCE(payment_provider, '') <> ? OR COALESCE(amount, 0) = 0)"

// topUpMoneyIsPaidAmount reports whether an order's money is the amount the
// customer paid, which is what invoice summaries and their refund guard add up.
func topUpMoneyIsPaidAmount(topUp *TopUp) bool {
	return topUp.PaymentProvider != PaymentProviderStripe || topUp.Amount == 0
}

const invoicePaidMoneyOrdersJoined = "(COALESCE(top_ups.payment_provider, '') <> ? OR COALESCE(top_ups.amount, 0) = 0)"

func computeInvoiceSummary(tx *gorm.DB, userId int, currency string) (*InvoiceSummary, error) {
	var totalPaid float64
	if err := tx.Model(&TopUp{}).
		Where("user_id = ? AND status = ? AND currency = ? AND COALESCE(payment_method, '') <> ? AND COALESCE(payment_provider, '') <> ?",
			userId, common.TopUpStatusSuccess, currency, PaymentMethodBalance, PaymentProviderBalance).
		Where(invoicePaidMoneyOrders, PaymentProviderStripe).
		Select("COALESCE(SUM(money), 0)").
		Scan(&totalPaid).Error; err != nil {
		return nil, err
	}

	// Subtract partial gateway refunds recorded against still-success orders so
	// partially refunded funds can never be invoiced.
	var partialRefunded float64
	if err := tx.Model(&TopUpRefund{}).
		Joins("JOIN top_ups ON top_ups.id = top_up_refunds.top_up_id").
		Where("top_ups.user_id = ? AND top_ups.status = ? AND top_ups.currency = ? AND COALESCE(top_ups.payment_method, '') <> ? AND COALESCE(top_ups.payment_provider, '') <> ?",
			userId, common.TopUpStatusSuccess, currency, PaymentMethodBalance, PaymentProviderBalance).
		Where(invoicePaidMoneyOrdersJoined, PaymentProviderStripe).
		Select("COALESCE(SUM(top_up_refunds.money), 0)").
		Scan(&partialRefunded).Error; err != nil {
		return nil, err
	}

	var usedAmount float64
	if err := tx.Model(&InvoiceRequest{}).
		Where("user_id = ? AND currency = ? AND status IN ?", userId, currency, []string{InvoiceStatusPending, InvoiceStatusIssued}).
		Select("COALESCE(SUM(amount), 0)").
		Scan(&usedAmount).Error; err != nil {
		return nil, err
	}

	dTotal := decimal.NewFromFloat(totalPaid).Round(2).Sub(decimal.NewFromFloat(partialRefunded).Round(2))
	if dTotal.IsNegative() {
		dTotal = decimal.Zero
	}
	dUsed := decimal.NewFromFloat(usedAmount).Round(2)
	dAvail := dTotal.Sub(dUsed)
	if dAvail.IsNegative() {
		dAvail = decimal.Zero
	}

	totalF, _ := dTotal.Float64()
	usedF, _ := dUsed.Float64()
	availF, _ := dAvail.Float64()
	return &InvoiceSummary{
		Currency:        currency,
		TotalPaid:       totalF,
		UsedAmount:      usedF,
		AvailableAmount: availF,
	}, nil
}

// GetUserInvoiceSummaries returns one summary per currency the user has paid
// in, so invoices never mix USD and CNY amounts.
func GetUserInvoiceSummaries(userId int) ([]*InvoiceSummary, error) {
	var paidRows []struct {
		Currency  string
		TotalPaid float64
	}
	if err := DB.Model(&TopUp{}).
		Where("user_id = ? AND status = ? AND currency <> '' AND COALESCE(payment_method, '') <> ? AND COALESCE(payment_provider, '') <> ?",
			userId, common.TopUpStatusSuccess, PaymentMethodBalance, PaymentProviderBalance).
		Where(invoicePaidMoneyOrders, PaymentProviderStripe).
		Select("currency, COALESCE(SUM(money), 0) AS total_paid").
		Group("currency").
		Scan(&paidRows).Error; err != nil {
		return nil, err
	}

	var partialRefundRows []struct {
		Currency string
		Refunded float64
	}
	if err := DB.Model(&TopUpRefund{}).
		Joins("JOIN top_ups ON top_ups.id = top_up_refunds.top_up_id").
		Where("top_ups.user_id = ? AND top_ups.status = ? AND top_ups.currency <> '' AND COALESCE(top_ups.payment_method, '') <> ? AND COALESCE(top_ups.payment_provider, '') <> ?",
			userId, common.TopUpStatusSuccess, PaymentMethodBalance, PaymentProviderBalance).
		Where(invoicePaidMoneyOrdersJoined, PaymentProviderStripe).
		Select("top_ups.currency AS currency, COALESCE(SUM(top_up_refunds.money), 0) AS refunded").
		Group("top_ups.currency").
		Scan(&partialRefundRows).Error; err != nil {
		return nil, err
	}
	refundedByCurrency := make(map[string]float64, len(partialRefundRows))
	for _, row := range partialRefundRows {
		refundedByCurrency[row.Currency] = row.Refunded
	}

	var usedRows []struct {
		Currency   string
		UsedAmount float64
	}
	if err := DB.Model(&InvoiceRequest{}).
		Where("user_id = ? AND status IN ?", userId, []string{InvoiceStatusPending, InvoiceStatusIssued}).
		Select("currency, COALESCE(SUM(amount), 0) AS used_amount").
		Group("currency").
		Scan(&usedRows).Error; err != nil {
		return nil, err
	}

	usedByCurrency := make(map[string]float64, len(usedRows))
	for _, row := range usedRows {
		usedByCurrency[row.Currency] = row.UsedAmount
	}

	summaries := make([]*InvoiceSummary, 0, len(paidRows))
	for _, row := range paidRows {
		currency := strings.TrimSpace(row.Currency)
		if currency == "" {
			continue
		}
		dTotal := decimal.NewFromFloat(row.TotalPaid).Round(2).Sub(decimal.NewFromFloat(refundedByCurrency[currency]).Round(2))
		if dTotal.IsNegative() {
			dTotal = decimal.Zero
		}
		dUsed := decimal.NewFromFloat(usedByCurrency[currency]).Round(2)
		dAvail := dTotal.Sub(dUsed)
		if dAvail.IsNegative() {
			dAvail = decimal.Zero
		}
		totalF, _ := dTotal.Float64()
		usedF, _ := dUsed.Float64()
		availF, _ := dAvail.Float64()
		summaries = append(summaries, &InvoiceSummary{
			Currency:        currency,
			TotalPaid:       totalF,
			UsedAmount:      usedF,
			AvailableAmount: availF,
		})
	}
	slices.SortFunc(summaries, func(a, b *InvoiceSummary) int {
		return strings.Compare(a.Currency, b.Currency)
	})
	return summaries, nil
}

// migrateInvoiceCurrency backfills historical requests, which were all treated
// as CNY before currency scoping existed.
func migrateInvoiceCurrency() error {
	if !DB.Migrator().HasTable(&InvoiceRequest{}) {
		return nil
	}
	return DB.Exec("UPDATE invoice_requests SET currency = 'CNY' WHERE currency IS NULL OR currency = ''").Error
}

// migrateInvoiceType backfills requests created before invoice types existed.
// They were all personal requests.
func migrateInvoiceType() error {
	if !DB.Migrator().HasTable(&InvoiceRequest{}) {
		return nil
	}
	return DB.Exec("UPDATE invoice_requests SET invoice_type = ? WHERE invoice_type IS NULL OR invoice_type = ''", InvoiceTypePersonal).Error
}

func GetUserInvoiceSummary(userId int) ([]*InvoiceSummary, error) {
	return GetUserInvoiceSummaries(userId)
}

func CreateInvoiceRequest(record *InvoiceRequest) error {
	record.Currency = strings.ToUpper(strings.TrimSpace(record.Currency))
	if record.Currency == "" {
		return ErrInvoiceCurrencyRequired
	}
	if len(record.Currency) > 8 {
		return common.NewMessage("Invoice currency is too long")
	}
	record.InvoiceType = strings.TrimSpace(record.InvoiceType)
	if record.InvoiceType == "" {
		record.InvoiceType = InvoiceTypePersonal
	}
	if !IsValidInvoiceType(record.InvoiceType) {
		return ErrInvoiceTypeInvalid
	}
	if record.InvoiceType != InvoiceTypePersonal {
		trimmedTaxNo := strings.TrimSpace(record.TaxNo)
		if trimmedTaxNo == "" {
			return common.NewMessage("Tax number is required for company invoices")
		}
		if !isValidTaxNo(trimmedTaxNo) {
			return common.NewMessage("Invalid tax number format")
		}
		record.TaxNo = trimmedTaxNo
		if record.InvoiceType == InvoiceTypeCompanySpecial {
			record.CompanyAddress = strings.TrimSpace(record.CompanyAddress)
			record.CompanyPhone = strings.TrimSpace(record.CompanyPhone)
			record.BankName = strings.TrimSpace(record.BankName)
			record.BankAccount = strings.TrimSpace(record.BankAccount)
			if record.CompanyAddress == "" || record.CompanyPhone == "" || record.BankName == "" || record.BankAccount == "" {
				return common.NewMessage("Company address, phone, bank name, and bank account are required for VAT special invoices")
			}
		}
	}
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
		var pendingCount int64
		if err := tx.Model(&InvoiceRequest{}).
			Where("user_id = ? AND status = ?", record.UserId, InvoiceStatusPending).
			Count(&pendingCount).Error; err != nil {
			return err
		}
		if pendingCount >= maxPendingInvoicesPerUser {
			return common.NewMessage("Too many pending invoice requests, please wait for review before submitting more")
		}
		summary, err := computeInvoiceSummary(tx, record.UserId, record.Currency)
		if err != nil {
			return err
		}
		if dAmount.GreaterThan(decimal.NewFromFloat(summary.AvailableAmount).Round(2)) {
			return ErrInvoiceInsufficientAmount
		}
		return tx.Create(record).Error
	})
}

func isValidTaxNo(taxNo string) bool {
	if len(taxNo) < 6 || len(taxNo) > 32 {
		return false
	}
	for _, r := range taxNo {
		if !((r >= '0' && r <= '9') || (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') || r == '-' || r == ' ') {
			return false
		}
	}
	return true
}

// HasUncoveredIssuedInvoices reports whether a user's issued invoices in
// currency now exceed net paid top-ups (e.g. after a gateway refund or
// chargeback) so finance operators can be alerted to void/red-flush them.
func HasUncoveredIssuedInvoices(userId int, currency string) (uncovered bool, totalPaid float64, issuedAmount float64, err error) {
	if userId <= 0 || !DB.Migrator().HasTable(&InvoiceRequest{}) {
		return false, 0, 0, nil
	}
	currency = strings.ToUpper(strings.TrimSpace(currency))
	if currency == "" {
		currency = "CNY"
	}
	summary, err := computeInvoiceSummary(DB, userId, currency)
	if err != nil {
		return false, 0, 0, err
	}
	var issued float64
	if err := DB.Model(&InvoiceRequest{}).
		Select("COALESCE(SUM(amount), 0)").
		Where("user_id = ? AND currency = ? AND status = ?", userId, currency, InvoiceStatusIssued).
		Scan(&issued).Error; err != nil {
		return false, 0, 0, err
	}
	dPaid := decimal.NewFromFloat(summary.TotalPaid).Round(2)
	dIssued := decimal.NewFromFloat(issued).Round(2)
	if dIssued.IsPositive() && dPaid.LessThan(dIssued) {
		return true, summary.TotalPaid, issued, nil
	}
	return false, summary.TotalPaid, issued, nil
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
	if err := DB.Unscoped().Model(&User{}).Select("id, username").Where("id IN ?", unique).Find(&users).Error; err != nil {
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

func SetInvoiceRequestStatus(id int, status string, invoiceNo string, fileUrl string, rejectReason string, reviewerId int) (*InvoiceRequest, error) {
	if status != InvoiceStatusIssued && status != InvoiceStatusRejected && status != InvoiceStatusVoided {
		return nil, ErrInvoiceStatusInvalid
	}
	invoiceNo = strings.TrimSpace(invoiceNo)
	fileUrl = strings.TrimSpace(fileUrl)
	rejectReason = strings.TrimSpace(rejectReason)
	if utf8.RuneCountInString(invoiceNo) > maxInvoiceNoLen ||
		utf8.RuneCountInString(fileUrl) > maxInvoiceFileURLLen ||
		utf8.RuneCountInString(rejectReason) > maxInvoiceRejectReasonLen {
		return nil, common.NewMessage("Input exceeds maximum allowed length")
	}
	if fileUrl != "" {
		// The console renders this value as a link, so only absolute HTTP(S)
		// addresses are accepted; anything else could inject javascript: or data:.
		parsed, err := url.Parse(fileUrl)
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
			return nil, common.NewMessage("The invoice file link must be an http(s) URL")
		}
	}

	var ownerHint InvoiceRequest
	if err := DB.Select("id, user_id").Where("id = ?", id).First(&ownerHint).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrInvoiceNotFound
		}
		return nil, err
	}

	var record InvoiceRequest
	err := DB.Transaction(func(tx *gorm.DB) error {
		// Lock users first so invoice approvals serialize cleanly against
		// concurrent refunds and new invoice requests without deadlocks.
		var lockUser User
		if err := lockForUpdate(tx.Unscoped()).Select("id").Where("id = ?", ownerHint.UserId).First(&lockUser).Error; err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if err := lockForUpdate(tx).Where("id = ?", id).First(&record).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrInvoiceNotFound
			}
			return err
		}

		now := time.Now().Unix()
		if status == InvoiceStatusVoided {
			// Operators may void/red-flush an already-issued invoice when the
			// customer returns it for a refund.
			if record.Status != InvoiceStatusIssued {
				return ErrInvoiceCannotModify
			}
			if rejectReason == "" {
				return ErrInvoiceVoidReasonNeeded
			}
			updates := map[string]any{
				"status":        InvoiceStatusVoided,
				"reject_reason": rejectReason,
				"reviewed_by":   reviewerId,
				"reviewed_at":   now,
				"updated_at":    now,
			}
			if err := tx.Model(&InvoiceRequest{}).Where("id = ?", id).Updates(updates).Error; err != nil {
				return err
			}
			record.Status = InvoiceStatusVoided
			record.RejectReason = rejectReason
			record.ReviewedBy = reviewerId
			record.ReviewedAt = now
			record.UpdatedAt = now
			return nil
		}

		if record.Status != InvoiceStatusPending {
			return ErrInvoiceCannotModify
		}
		if status == InvoiceStatusRejected && rejectReason == "" {
			return ErrInvoiceRejectReasonNeeded
		}
		if status == InvoiceStatusIssued {
			if invoiceNo == "" && fileUrl == "" {
				return common.NewMessage("An invoice number or file link is required to mark the request issued")
			}
			// Re-verify net paid balance under the user lock so a gateway refund
			// that arrived while this request was pending cannot be invoiced.
			summary, err := computeInvoiceSummary(tx, record.UserId, record.Currency)
			if err != nil {
				return err
			}
			if decimal.NewFromFloat(summary.TotalPaid).Round(2).LessThan(decimal.NewFromFloat(summary.UsedAmount).Round(2)) {
				return ErrInvoiceInsufficientAmount
			}
		}
		updates := map[string]any{
			"status":        status,
			"invoice_no":    invoiceNo,
			"file_url":      fileUrl,
			"reject_reason": rejectReason,
			"reviewed_by":   reviewerId,
			"reviewed_at":   now,
			"updated_at":    now,
		}
		if err := tx.Model(&InvoiceRequest{}).Where("id = ?", id).Updates(updates).Error; err != nil {
			return err
		}
		record.Status = status
		record.InvoiceNo = invoiceNo
		record.FileUrl = fileUrl
		record.RejectReason = rejectReason
		record.ReviewedBy = reviewerId
		record.ReviewedAt = now
		record.UpdatedAt = now
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &record, nil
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
		return tx.Model(&InvoiceRequest{}).
			Where("id = ?", id).
			Updates(map[string]any{"status": InvoiceStatusCancelled, "updated_at": time.Now().Unix()}).Error
	})
}
