package model

import (
	"errors"
	"fmt"
	"maps"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"

	"github.com/shopspring/decimal"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type TopUp struct {
	Id              int     `json:"id"`
	UserId          int     `json:"user_id" gorm:"index;index:idx_topups_user_create,priority:1"`
	Amount          int64   `json:"amount"`
	Money           float64 `json:"money"`
	Currency        string  `json:"currency" gorm:"type:varchar(8);index"`
	TradeNo         string  `json:"trade_no" gorm:"unique;type:varchar(255);index"`
	PaymentMethod   string  `json:"payment_method" gorm:"type:varchar(50)"`
	PaymentProvider string  `json:"payment_provider" gorm:"type:varchar(50);default:'';index:idx_topups_reconcile,priority:2"`
	CreateTime      int64   `json:"create_time" gorm:"index:idx_topups_user_create,priority:2;index:idx_topups_reconcile,priority:3"`
	CompleteTime    int64   `json:"complete_time"`
	Status          string  `json:"status" gorm:"type:varchar(32);index:idx_topups_reconcile,priority:1"`
	RefundTime      int64   `json:"refund_time"`
	RefundReason    string  `json:"refund_reason" gorm:"type:varchar(255)"`
	RefundOperator  int     `json:"refund_operator"`
	// ExactQuota is the quota an order priced in CNY credits, which is not a
	// whole number of units. It is NULL for orders priced per unit, whose
	// quota is Amount × QuotaPerUnit.
	ExactQuota    *int `json:"-" gorm:"column:exact_quota"`
	CreditedQuota int  `json:"credited_quota" gorm:"-"`
}

// AfterFind fills the derived quota the order credits, so the console can show
// one consistent "credited" value across gateways with different Amount
// semantics (Creem stores quota, the others store display units or, for
// CNY-priced orders, the exact quota separately).
func (topUp *TopUp) AfterFind(_ *gorm.DB) error {
	if topUp == nil {
		return nil
	}
	if quota, err := topUpCreditedQuota(topUp); err == nil {
		topUp.CreditedQuota = quota
	}
	return nil
}

const (
	PaymentMethodStripe       = "stripe"
	PaymentMethodCreem        = "creem"
	PaymentMethodWaffo        = "waffo"
	PaymentMethodWaffoPancake = "waffo_pancake"
	// alipay / wxpay belong to the Epay channel; the official gateways get
	// their own method names so orders and checkout flows stay distinguishable.
	PaymentMethodAlipayDirect = "alipay_direct"
	PaymentMethodWxpayDirect  = "wxpay_direct"
	PaymentMethodBalance      = "balance"
)

const (
	PaymentProviderEpay         = "epay"
	PaymentProviderStripe       = "stripe"
	PaymentProviderCreem        = "creem"
	PaymentProviderWaffo        = "waffo"
	PaymentProviderWaffoPancake = "waffo_pancake"
	PaymentProviderAlipay       = "alipay"
	PaymentProviderWechatPay    = "wechatpay"
	PaymentProviderBalance      = "balance"
)

var (
	ErrPaymentMethodMismatch = errors.New("payment method mismatch")
	ErrTopUpNotFound         = errors.New("topup not found")
	ErrTopUpStatusInvalid    = errors.New("topup status invalid")
	// The quota errors reach the web console, so they carry message keys.
	ErrInvalidTopUpQuota        error = common.NewMessage("Invalid top-up quota")
	ErrTopUpQuotaLimitExceeded  error = common.NewMessage("Top-up quota limit exceeded")
	ErrWalletQuotaLimitExceeded error = common.NewMessage("Wallet quota limit exceeded")
	ErrTopUpNotRefundable       error = common.NewMessage("Only a successful top-up can be refunded")
)

func (topUp *TopUp) Insert() error {
	var err error
	err = DB.Create(topUp).Error
	return err
}

func topUpQuotaMaxCurrent(creditedQuota int) (int, error) {
	if creditedQuota <= 0 || creditedQuota > common.MaxWalletQuota {
		return 0, ErrInvalidTopUpQuota
	}
	return common.MaxWalletQuota - creditedQuota, nil
}

// ValidateTopUpQuotaCapacity performs the user-facing pre-payment check. The
// settlement path repeats the same invariant with an atomic conditional
// update, because the wallet balance can change after checkout creation.
func ValidateTopUpQuotaCapacity(userId int, creditedQuota int) error {
	maxCurrentQuota, err := topUpQuotaMaxCurrent(creditedQuota)
	if err != nil {
		return err
	}

	var user User
	if err := DB.Select("quota").Where("id = ?", userId).First(&user).Error; err != nil {
		return err
	}
	if user.Quota > maxCurrentQuota {
		return ErrTopUpQuotaLimitExceeded
	}
	return nil
}

func (topUp *TopUp) creditWalletTx(tx *gorm.DB, quota int, updates map[string]any) error {
	if err := creditTopUpQuota(tx, topUp.UserId, quota, updates); err != nil {
		return err
	}
	return recordWalletCreditTx(tx, "topup", topUp.TradeNo, topUp.UserId, quota)
}

// creditTopUpQuota atomically enforces the wallet ceiling while adding quota.
// Keeping the predicate and increment in one UPDATE prevents two
// concurrent callbacks from both passing a separate read/check.
func creditTopUpQuota(tx *gorm.DB, userId int, creditedQuota int, updates map[string]any) error {
	maxCurrentQuota, err := topUpQuotaMaxCurrent(creditedQuota)
	if err != nil {
		return err
	}

	updateFields := make(map[string]any, len(updates)+1)
	maps.Copy(updateFields, updates)
	updateFields["quota"] = gorm.Expr("quota + ?", creditedQuota)

	result := tx.Model(&User{}).
		Where("id = ? AND quota <= ?", userId, maxCurrentQuota).
		Updates(updateFields)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 1 {
		return nil
	}

	var count int64
	if err := tx.Model(&User{}).Where("id = ?", userId).Count(&count).Error; err != nil {
		return err
	}
	if count == 0 {
		return gorm.ErrRecordNotFound
	}
	return ErrTopUpQuotaLimitExceeded
}

func (topUp *TopUp) Update() error {
	var err error
	err = DB.Save(topUp).Error
	return err
}

// migrateTopUpCurrency backfills the currency of orders created before the
// column existed. Epay and direct-pay orders store CNY; the other gateways
// store their configured USD amount.
func migrateTopUpCurrency() error {
	if !DB.Migrator().HasTable(&TopUp{}) {
		return nil
	}
	return DB.Exec("UPDATE top_ups SET currency = CASE WHEN payment_provider IN ('stripe','waffo','waffo_pancake','creem') THEN 'USD' ELSE 'CNY' END WHERE currency IS NULL OR currency = ''").Error
}

func GetTopUpById(id int) *TopUp {
	var topUp *TopUp
	var err error
	err = DB.Where("id = ?", id).First(&topUp).Error
	if err != nil {
		return nil
	}
	return topUp
}

func GetTopUpByTradeNo(tradeNo string) *TopUp {
	var topUp *TopUp
	var err error
	err = DB.Where("trade_no = ?", tradeNo).First(&topUp).Error
	if err != nil {
		return nil
	}
	return topUp
}

// ListPendingDirectPayTopUps returns pending Alipay/WeChat direct-pay orders
// older than createdBefore with an id above afterId, oldest first. The cursor
// lets one reconciliation run walk past orders whose query keeps failing.
func ListPendingDirectPayTopUps(createdBefore int64, afterId int, limit int) ([]*TopUp, error) {
	var topUps []*TopUp
	err := DB.Where("status = ? AND payment_provider IN ? AND create_time <= ? AND id > ?",
		common.TopUpStatusPending,
		[]string{PaymentProviderAlipay, PaymentProviderWechatPay},
		createdBefore,
		afterId,
	).Order("id asc").Limit(limit).Find(&topUps).Error
	return topUps, err
}

func UpdatePendingTopUpStatus(tradeNo string, expectedPaymentProvider string, targetStatus string) error {
	if tradeNo == "" {
		return errors.New("payment order number not provided")
	}

	refCol := "`trade_no`"
	if common.UsingMainDatabase(common.DatabaseTypePostgreSQL) {
		refCol = `"trade_no"`
	}

	return DB.Transaction(func(tx *gorm.DB) error {
		topUp := &TopUp{}
		if err := lockForUpdate(tx).Where(refCol+" = ?", tradeNo).First(topUp).Error; err != nil {
			return ErrTopUpNotFound
		}
		if expectedPaymentProvider != "" && topUp.PaymentProvider != expectedPaymentProvider {
			return ErrPaymentMethodMismatch
		}
		if topUp.Status != common.TopUpStatusPending {
			return ErrTopUpStatusInvalid
		}

		topUp.Status = targetStatus
		return tx.Save(topUp).Error
	})
}

// lockTopUpUserBeforeOrderTx acquires the owner's users row lock before locking
// top_ups so payment settlements share one lock order with RefundTopUp,
// ApplyGatewayRefund, and invoice requests, preventing AB-BA deadlocks on
// MySQL/PostgreSQL.
func lookupTopUpOwnerUserId(refCol, tradeNo string) int {
	var ownerHint TopUp
	if err := DB.Select("user_id").Where(refCol+" = ?", tradeNo).First(&ownerHint).Error; err != nil {
		return 0
	}
	return ownerHint.UserId
}

func lockTopUpOwnerUserTx(tx *gorm.DB, userId int) error {
	if userId <= 0 {
		return nil
	}
	var lockUser User
	if err := lockForUpdate(tx).Select("id").Where("id = ?", userId).First(&lockUser).Error; err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	return nil
}

// RechargeEpay 原子完成易支付订单：订单行锁、状态校验、成功更新与用户额度增加
// 在同一个事务内完成，因此同一订单的并发/重复回调（包括多实例部署下）最多充值一次。
// alreadyDone=true 表示订单此前已完成，本次为幂等重复回调。
// 进程内的 LockOrder 只是优化，正确性由本函数的数据库行锁保证。
func RechargeEpay(tradeNo string, actualPaymentMethod string, callerIp string) (alreadyDone bool, err error) {
	if tradeNo == "" {
		return false, errors.New("payment order number not provided")
	}

	refCol := "`trade_no`"
	if common.UsingMainDatabase(common.DatabaseTypePostgreSQL) {
		refCol = `"trade_no"`
	}

	ownerHintUserId := lookupTopUpOwnerUserId(refCol, tradeNo)

	var quotaToAdd int
	topUp := &TopUp{}
	err = DB.Transaction(func(tx *gorm.DB) error {
		if err := lockTopUpOwnerUserTx(tx, ownerHintUserId); err != nil {
			return err
		}
		if err := lockForUpdate(tx).Where(refCol+" = ?", tradeNo).First(topUp).Error; err != nil {
			return ErrTopUpNotFound
		}
		if topUp.PaymentProvider != PaymentProviderEpay {
			return ErrPaymentMethodMismatch
		}
		if topUp.Status == common.TopUpStatusSuccess {
			alreadyDone = true
			return nil
		}
		if topUp.Status != common.TopUpStatusPending {
			return ErrTopUpStatusInvalid
		}
		if actualPaymentMethod != "" && topUp.PaymentMethod != actualPaymentMethod {
			topUp.PaymentMethod = actualPaymentMethod
		}
		var quotaErr error
		quotaToAdd, quotaErr = topUpCreditedQuota(topUp)
		if quotaErr != nil || quotaToAdd <= 0 {
			return ErrInvalidTopUpQuota
		}
		topUp.CompleteTime = common.GetTimestamp()
		topUp.Status = common.TopUpStatusSuccess
		if err := tx.Save(topUp).Error; err != nil {
			return err
		}
		return topUp.creditWalletTx(tx, quotaToAdd, nil)
	})
	if err != nil {
		if !errors.Is(err, ErrTopUpNotFound) && !errors.Is(err, ErrPaymentMethodMismatch) && !errors.Is(err, ErrTopUpStatusInvalid) {
			common.SysError(common.LogText("epay topup failed: %s", err.Error()))
		}
		return false, err
	}
	if alreadyDone {
		return true, nil
	}
	syncCreditUserQuotaCache(topUp.UserId, quotaToAdd, common.LogText("epay topup"))

	common.SysLog(common.LogText("Epay top-up succeeded trade_no=%s user_id=%d quota_to_add=%d money=%.2f", topUp.TradeNo, topUp.UserId, quotaToAdd, topUp.Money))
	RecordTopupLog(topUp.UserId, common.NewMessage("Online top-up succeeded, amount added: {{quota}}, payment amount: {{amount}}", map[string]any{"quota": logger.FormatQuota(quotaToAdd), "amount": fmt.Sprintf("%f", topUp.Money)}), callerIp, topUp.PaymentMethod, PaymentProviderEpay)
	return false, nil
}

// RechargeDirectPay atomically fulfills an Alipay / WeChat Pay direct order
// inside a row-locked transaction so concurrent webhooks and status polling
// never credit a user more than once. The order must belong to expectedProvider,
// so a callback from one gateway can never settle the other gateway's order.
func RechargeDirectPay(tradeNo string, expectedPaymentProvider string, callerIp string) (alreadyDone bool, err error) {
	if tradeNo == "" {
		return false, errors.New("payment order number not provided")
	}
	if expectedPaymentProvider != PaymentProviderAlipay && expectedPaymentProvider != PaymentProviderWechatPay {
		return false, ErrPaymentMethodMismatch
	}

	refCol := "`trade_no`"
	if common.UsingMainDatabase(common.DatabaseTypePostgreSQL) {
		refCol = `"trade_no"`
	}

	ownerHintUserId := lookupTopUpOwnerUserId(refCol, tradeNo)

	var quotaToAdd int
	topUp := &TopUp{}
	err = DB.Transaction(func(tx *gorm.DB) error {
		if err := lockTopUpOwnerUserTx(tx, ownerHintUserId); err != nil {
			return err
		}
		if err := lockForUpdate(tx).Where(refCol+" = ?", tradeNo).First(topUp).Error; err != nil {
			return ErrTopUpNotFound
		}
		if topUp.PaymentProvider != expectedPaymentProvider {
			return ErrPaymentMethodMismatch
		}
		if topUp.Status == common.TopUpStatusSuccess {
			alreadyDone = true
			return nil
		}
		if topUp.Status != common.TopUpStatusPending && topUp.Status != common.TopUpStatusExpired {
			return ErrTopUpStatusInvalid
		}
		var quotaErr error
		quotaToAdd, quotaErr = topUpCreditedQuota(topUp)
		if quotaErr != nil || quotaToAdd <= 0 {
			return ErrInvalidTopUpQuota
		}
		topUp.CompleteTime = common.GetTimestamp()
		topUp.Status = common.TopUpStatusSuccess
		if err := tx.Save(topUp).Error; err != nil {
			return err
		}
		return topUp.creditWalletTx(tx, quotaToAdd, nil)
	})
	if err != nil {
		if !errors.Is(err, ErrTopUpNotFound) && !errors.Is(err, ErrPaymentMethodMismatch) && !errors.Is(err, ErrTopUpStatusInvalid) {
			common.SysError(common.LogText("direct pay topup failed provider=%s: %s", expectedPaymentProvider, err.Error()))
		}
		return false, err
	}
	if alreadyDone {
		return true, nil
	}
	syncCreditUserQuotaCache(topUp.UserId, quotaToAdd, common.LogText("direct pay topup"))

	common.SysLog(common.LogText("Direct pay top-up succeeded provider=%s trade_no=%s user_id=%d quota_to_add=%d money=%.2f", expectedPaymentProvider, topUp.TradeNo, topUp.UserId, quotaToAdd, topUp.Money))
	RecordTopupLog(topUp.UserId, common.NewMessage("Online top-up succeeded, amount added: {{quota}}, payment amount: {{amount}}", map[string]any{"quota": logger.FormatQuota(quotaToAdd), "amount": fmt.Sprintf("%f", topUp.Money)}), callerIp, topUp.PaymentMethod, expectedPaymentProvider)
	return false, nil
}

// Recharge atomically fulfils a Stripe wallet top-up. alreadyDone=true means
// the order was already credited and this notification has nothing left to do,
// so a repeated event for the same Checkout Session is acknowledged.
func Recharge(referenceId string, customerId string, callerIp string) (alreadyDone bool, err error) {
	if referenceId == "" {
		return false, errors.New("payment order number not provided")
	}

	var quota int
	topUp := &TopUp{}

	refCol := "`trade_no`"
	if common.UsingMainDatabase(common.DatabaseTypePostgreSQL) {
		refCol = `"trade_no"`
	}

	ownerHintUserId := lookupTopUpOwnerUserId(refCol, referenceId)

	err = DB.Transaction(func(tx *gorm.DB) error {
		if err := lockTopUpOwnerUserTx(tx, ownerHintUserId); err != nil {
			return err
		}
		if err := lockForUpdate(tx).Where(refCol+" = ?", referenceId).First(topUp).Error; err != nil {
			return ErrTopUpNotFound
		}

		if topUp.PaymentProvider != PaymentProviderStripe {
			return ErrPaymentMethodMismatch
		}

		if topUp.Status == common.TopUpStatusSuccess {
			alreadyDone = true
			return nil
		}
		if topUp.Status != common.TopUpStatusPending && topUp.Status != common.TopUpStatusExpired {
			return ErrTopUpStatusInvalid
		}

		topUp.CompleteTime = common.GetTimestamp()
		topUp.Status = common.TopUpStatusSuccess
		err = tx.Save(topUp).Error
		if err != nil {
			return err
		}

		quota, err = common.WalletQuotaFromDecimalStrict(
			decimal.NewFromFloat(topUp.Money).Mul(decimal.NewFromFloat(common.QuotaPerUnit)),
		)
		if err != nil || quota <= 0 {
			return ErrInvalidTopUpQuota
		}
		return topUp.creditWalletTx(tx, quota, map[string]any{
			"stripe_customer": customerId,
		})
	})

	if err != nil {
		if !errors.Is(err, ErrTopUpNotFound) && !errors.Is(err, ErrPaymentMethodMismatch) && !errors.Is(err, ErrTopUpStatusInvalid) {
			common.SysError(common.LogText("stripe topup failed: %s", err.Error()))
		}
		return false, err
	}
	if alreadyDone {
		return true, nil
	}
	syncCreditUserQuotaCache(topUp.UserId, quota, common.LogText("stripe topup"))

	RecordTopupLog(topUp.UserId, common.NewMessage("Online top-up succeeded, amount added: {{quota}}, payment amount: {{amount}}", map[string]any{"quota": logger.FormatQuota(quota), "amount": topUp.Amount}), callerIp, topUp.PaymentMethod, PaymentMethodStripe)

	return false, nil
}

// GetUserTopUps returns the user's full order history. The console shows every
// order so its totals match the invoice summary, which also covers all history.
func GetUserTopUps(userId int, pageInfo *common.PageInfo) (topups []*TopUp, total int64, err error) {
	// Start transaction
	tx := DB.Begin()
	if tx.Error != nil {
		return nil, 0, tx.Error
	}
	defer func() {
		if r := recover(); r != nil {
			tx.Rollback()
		}
	}()

	// Get total count within transaction
	err = tx.Model(&TopUp{}).Where("user_id = ?", userId).Count(&total).Error
	if err != nil {
		tx.Rollback()
		return nil, 0, err
	}

	// Get paginated topups within same transaction
	err = tx.Where("user_id = ?", userId).Order("id desc").Limit(pageInfo.GetPageSize()).Offset(pageInfo.GetStartIdx()).Find(&topups).Error
	if err != nil {
		tx.Rollback()
		return nil, 0, err
	}

	// Commit transaction
	if err = tx.Commit().Error; err != nil {
		return nil, 0, err
	}

	return topups, total, nil
}

// GetAllTopUps 获取全平台的充值记录（管理员使用，不限制时间窗口）
func GetAllTopUps(pageInfo *common.PageInfo) (topups []*TopUp, total int64, err error) {
	tx := DB.Begin()
	if tx.Error != nil {
		return nil, 0, tx.Error
	}
	defer func() {
		if r := recover(); r != nil {
			tx.Rollback()
		}
	}()

	if err = tx.Model(&TopUp{}).Count(&total).Error; err != nil {
		tx.Rollback()
		return nil, 0, err
	}

	if err = tx.Order("id desc").Limit(pageInfo.GetPageSize()).Offset(pageInfo.GetStartIdx()).Find(&topups).Error; err != nil {
		tx.Rollback()
		return nil, 0, err
	}

	if err = tx.Commit().Error; err != nil {
		return nil, 0, err
	}

	return topups, total, nil
}

// searchTopUpCountHardLimit 搜索充值记录时 COUNT 的安全上限，
// 防止对超大表执行无界 COUNT 触发 DoS。
const searchTopUpCountHardLimit = 10000

// SearchUserTopUps 按订单号搜索某用户的充值记录
func SearchUserTopUps(userId int, keyword string, pageInfo *common.PageInfo) (topups []*TopUp, total int64, err error) {
	tx := DB.Begin()
	if tx.Error != nil {
		return nil, 0, tx.Error
	}
	defer func() {
		if r := recover(); r != nil {
			tx.Rollback()
		}
	}()

	query := tx.Model(&TopUp{}).Where("user_id = ?", userId)
	if keyword != "" {
		pattern, perr := sanitizeLikePattern(keyword)
		if perr != nil {
			tx.Rollback()
			return nil, 0, perr
		}
		query = query.Where("trade_no LIKE ? ESCAPE '!'", pattern)
	}

	if err = query.Limit(searchTopUpCountHardLimit).Count(&total).Error; err != nil {
		tx.Rollback()
		common.SysError(common.LogText("failed to count search topups: %s", err.Error()))
		return nil, 0, common.NewMessage("Failed to search top-up records")
	}

	if err = query.Order("id desc").Limit(pageInfo.GetPageSize()).Offset(pageInfo.GetStartIdx()).Find(&topups).Error; err != nil {
		tx.Rollback()
		common.SysError(common.LogText("failed to search topups: %s", err.Error()))
		return nil, 0, common.NewMessage("Failed to search top-up records")
	}

	if err = tx.Commit().Error; err != nil {
		return nil, 0, err
	}
	return topups, total, nil
}

// SearchAllTopUps 按订单号搜索全平台充值记录（管理员使用，不限制时间窗口）
func SearchAllTopUps(keyword string, pageInfo *common.PageInfo) (topups []*TopUp, total int64, err error) {
	tx := DB.Begin()
	if tx.Error != nil {
		return nil, 0, tx.Error
	}
	defer func() {
		if r := recover(); r != nil {
			tx.Rollback()
		}
	}()

	query := tx.Model(&TopUp{})
	if keyword != "" {
		pattern, perr := sanitizeLikePattern(keyword)
		if perr != nil {
			tx.Rollback()
			return nil, 0, perr
		}
		query = query.Where("trade_no LIKE ? ESCAPE '!'", pattern)
	}

	if err = query.Limit(searchTopUpCountHardLimit).Count(&total).Error; err != nil {
		tx.Rollback()
		common.SysError(common.LogText("failed to count search topups: %s", err.Error()))
		return nil, 0, common.NewMessage("Failed to search top-up records")
	}

	if err = query.Order("id desc").Limit(pageInfo.GetPageSize()).Offset(pageInfo.GetStartIdx()).Find(&topups).Error; err != nil {
		tx.Rollback()
		common.SysError(common.LogText("failed to search topups: %s", err.Error()))
		return nil, 0, common.NewMessage("Failed to search top-up records")
	}

	if err = tx.Commit().Error; err != nil {
		return nil, 0, err
	}
	return topups, total, nil
}

// ManualCompleteTopUp 管理员手动完成订单并给用户充值
func ManualCompleteTopUp(tradeNo string, callerIp string) error {
	if tradeNo == "" {
		return common.NewMessage("Order number not provided")
	}

	refCol := "`trade_no`"
	if common.UsingMainDatabase(common.DatabaseTypePostgreSQL) {
		refCol = `"trade_no"`
	}

	ownerHintUserId := lookupTopUpOwnerUserId(refCol, tradeNo)

	var userId int
	var quotaToAdd int
	var payMoney float64
	var paymentMethod string
	var alreadyDone bool

	err := DB.Transaction(func(tx *gorm.DB) error {
		if err := lockTopUpOwnerUserTx(tx, ownerHintUserId); err != nil {
			return err
		}
		topUp := &TopUp{}
		// 行级锁，避免并发补单
		if err := lockForUpdate(tx).Where(refCol+" = ?", tradeNo).First(topUp).Error; err != nil {
			return common.NewMessage("Top-up order does not exist")
		}

		// 幂等处理：已成功直接返回
		if topUp.Status == common.TopUpStatusSuccess {
			alreadyDone = true
			return nil
		}

		if topUp.Status != common.TopUpStatusPending && topUp.Status != common.TopUpStatusExpired {
			return common.NewMessage("Order is not pending payment and cannot be completed")
		}

		// Compute the credited quota with the same rule as the order's normal
		// recharge path (Creem stores quota in Amount, the other gateways store
		// display units or money).
		var quotaErr error
		quotaToAdd, quotaErr = topUpCreditedQuota(topUp)
		if quotaErr != nil || quotaToAdd <= 0 {
			return ErrInvalidTopUpQuota
		}

		// 标记完成
		topUp.CompleteTime = common.GetTimestamp()
		topUp.Status = common.TopUpStatusSuccess
		if err := tx.Save(topUp).Error; err != nil {
			return err
		}

		// 增加用户额度（立即写库，保持一致性）
		if err := topUp.creditWalletTx(tx, quotaToAdd, nil); err != nil {
			return err
		}

		userId = topUp.UserId
		payMoney = topUp.Money
		paymentMethod = topUp.PaymentMethod
		return nil
	})

	if err != nil || alreadyDone {
		return err
	}

	// 事务外记录日志，避免阻塞
	syncCreditUserQuotaCache(userId, quotaToAdd, common.LogText("manual topup"))
	RecordTopupLog(userId, common.NewMessage("Administrator completed the order, amount added: {{quota}}, payment amount: {{amount}}", map[string]any{"quota": logger.FormatQuota(quotaToAdd), "amount": fmt.Sprintf("%f", payMoney)}), callerIp, paymentMethod, "admin")
	return nil
}

// topUpCreditedQuota returns the quota a completed order added to the wallet,
// using the same rule as its original recharge path.
func topUpCreditedQuota(topUp *TopUp) (int, error) {
	if topUp == nil {
		return 0, ErrTopUpNotFound
	}
	switch topUp.PaymentProvider {
	case PaymentProviderCreem:
		return common.WalletQuotaFromDecimalStrict(decimal.NewFromInt(topUp.Amount))
	case PaymentProviderStripe:
		return common.WalletQuotaFromDecimalStrict(
			decimal.NewFromFloat(topUp.Money).Mul(decimal.NewFromFloat(common.QuotaPerUnit)),
		)
	default:
		if topUp.ExactQuota != nil {
			return *topUp.ExactQuota, nil
		}
		return common.WalletQuotaFromDecimalStrict(
			decimal.NewFromInt(topUp.Amount).Mul(decimal.NewFromFloat(common.QuotaPerUnit)),
		)
	}
}

// RefundTopUp marks a successful order as refunded and claws back the remaining
// unrefunded quota (or revokes the linked subscription for mirrored subscription
// orders). The deduction is capped at the current balance so a spent wallet
// never goes negative; the shortfall is reported for the operator log. It is
// idempotent: refunding an already refunded order is a no-op.
func RefundTopUp(tradeNo string, reason string, operatorId int, callerIp string) (userId int, deducted int, shortfall int, err error) {
	if tradeNo == "" {
		return 0, 0, 0, common.NewMessage("Order number not provided")
	}
	refCol := "`trade_no`"
	if common.UsingMainDatabase(common.DatabaseTypePostgreSQL) {
		refCol = `"trade_no"`
	}

	var ownerHint TopUp
	if err := DB.Select("user_id").Where(refCol+" = ?", tradeNo).First(&ownerHint).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return 0, 0, 0, ErrTopUpNotFound
		}
		return 0, 0, 0, err
	}

	var alreadyRefunded bool
	var groupChanged bool
	var isSubscriptionOrder bool
	err = DB.Transaction(func(tx *gorm.DB) error {
		// Lock the user row before reading invoice totals or locking top_ups so
		// concurrent CreateInvoiceRequest / SetInvoiceRequestStatus transactions
		// serialize cleanly without TOCTOU gaps or deadlocks. Include soft-deleted
		// users so operator refunds still succeed after account self-deletion.
		var user User
		userFound := true
		if err := lockForUpdate(tx).Unscoped().Select("id", "quota", "deleted_at").Where("id = ?", ownerHint.UserId).First(&user).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				userFound = false
			} else {
				return err
			}
		}
		userActive := userFound && !user.DeletedAt.Valid

		topUp := &TopUp{}
		if err := lockForUpdate(tx).Where(refCol+" = ?", tradeNo).First(topUp).Error; err != nil {
			return ErrTopUpNotFound
		}
		userId = topUp.UserId
		if topUp.Status == common.TopUpStatusRefunded {
			alreadyRefunded = true
			return nil
		}
		if topUp.Status != common.TopUpStatusSuccess {
			return ErrTopUpNotRefundable
		}
		if hasOpenHolds, err := HasOpenBillingHoldsTx(tx, topUp.UserId); err != nil {
			return err
		} else if hasOpenHolds {
			return common.NewMessage("Cannot refund while the user has active in-flight requests")
		}

		alreadyRefundedMoney, alreadyDeducted, alreadyShortfall, err := sumTopUpRefundsTx(tx, topUp.TradeNo)
		if err != nil {
			return err
		}
		orderMoney := decimal.NewFromFloat(topUp.Money).Round(2)
		remainingMoney := orderMoney.Sub(alreadyRefundedMoney)
		if remainingMoney.IsNegative() {
			remainingMoney = decimal.Zero
		}

		// A refund lowers the currency total that issued and pending invoices may
		// claim. Refuse one that would leave the user's invoices uncovered.
		// An order that is not part of the invoiceable total does not lower it.
		if topUpMoneyIsPaidAmount(topUp) && remainingMoney.IsPositive() {
			summary, err := computeInvoiceSummary(tx, topUp.UserId, topUp.Currency)
			if err != nil {
				return err
			}
			netAfterRefund := decimal.NewFromFloat(summary.TotalPaid).Round(2).Sub(remainingMoney)
			if netAfterRefund.LessThan(decimal.NewFromFloat(summary.UsedAmount).Round(2)) {
				return common.NewMessage("The refund would invalidate invoice requests already submitted for this currency")
			}
		}

		if topUp.Amount == 0 {
			var subOrder SubscriptionOrder
			if err := lockForUpdate(tx).Where(refCol+" = ?", topUp.TradeNo).First(&subOrder).Error; err != nil {
				if errors.Is(err, gorm.ErrRecordNotFound) {
					return common.NewMessage("Subscription orders cannot be refunded from the top-up list")
				}
				return err
			}
			isSubscriptionOrder = true
			awaitingReview := subOrder.Status == SubscriptionOrderPaidPendingReview
			subOrder.Status = common.TopUpStatusRefunded
			if err := tx.Save(&subOrder).Error; err != nil {
				return err
			}
			if !awaitingReview {
				_, changed, err := revokeSubscriptionByOrderTx(tx, &subOrder)
				if err != nil {
					return err
				}
				groupChanged = changed
			}
		} else {
			creditedQuota, quotaErr := topUpCreditedQuota(topUp)
			if quotaErr != nil || creditedQuota <= 0 {
				return ErrInvalidTopUpQuota
			}
			remainingQuota := max(creditedQuota-alreadyDeducted-alreadyShortfall, 0)
			if userActive && remainingQuota > 0 {
				deducted = min(max(user.Quota, 0), remainingQuota)
				if deducted > 0 {
					res := tx.Model(&User{}).
						Where("id = ? AND quota >= ?", user.Id, deducted).
						Update("quota", gorm.Expr("quota - ?", deducted))
					if res.Error != nil {
						return res.Error
					}
					if res.RowsAffected == 0 {
						// Concurrent spend (e.g. SQLite without FOR UPDATE) lowered quota;
						// re-read and deduct whatever remains so no ghost deduction is logged.
						var fresh User
						if err := tx.Select("id", "quota").Where("id = ?", user.Id).First(&fresh).Error; err != nil {
							deducted = 0
						} else {
							deducted = min(max(fresh.Quota, 0), remainingQuota)
							if deducted > 0 {
								retryRes := tx.Model(&User{}).
									Where("id = ? AND quota >= ?", user.Id, deducted).
									Update("quota", gorm.Expr("quota - ?", deducted))
								if retryRes.Error != nil {
									return retryRes.Error
								}
								if retryRes.RowsAffected == 0 {
									deducted = 0
								}
							}
						}
					}
				}
			} else {
				deducted = 0
			}
			shortfall = remainingQuota - deducted
		}

		refundNo := operatorRefundNo(topUp.TradeNo)
		if deducted > 0 {
			if err := recordWalletCreditTx(tx, "topup_refund", refundNo, topUp.UserId, -deducted); err != nil {
				return err
			}
		}

		// Record the operator refund using OnConflict DoNothing (safe on
		// PostgreSQL without aborting the transaction) so a later gateway refund
		// notification cannot claw the same funds back a second time.
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&TopUpRefund{
			TopUpId:       topUp.Id,
			TradeNo:       topUp.TradeNo,
			RefundNo:      refundNo,
			Provider:      topUp.PaymentProvider,
			Money:         remainingMoney.InexactFloat64(),
			QuotaDeducted: deducted,
			Shortfall:     shortfall,
			Reason:        reason,
			CreatedAt:     common.GetTimestamp(),
		}).Error; err != nil {
			return err
		}

		topUp.Status = common.TopUpStatusRefunded
		topUp.RefundTime = common.GetTimestamp()
		topUp.RefundReason = reason
		topUp.RefundOperator = operatorId
		return tx.Save(topUp).Error
	})
	if err != nil {
		return 0, 0, 0, err
	}
	if alreadyRefunded {
		return userId, 0, 0, nil
	}
	if deducted > 0 {
		if cacheErr := cacheDecrUserQuota(userId, int64(deducted)); cacheErr != nil {
			common.SysLog(common.LogText("failed to sync top-up refund to user quota cache: %s", cacheErr.Error()))
		}
	}
	if groupChanged {
		refreshSubscriptionUserGroupCache(userId, common.LogText("operator subscription refund"))
	}
	if isSubscriptionOrder {
		RecordLog(userId, LogTypeRefund, common.NewMessage("Subscription refunded, order: {{trade_no}}, reason: {{reason}}", map[string]any{
			"trade_no": tradeNo,
			"reason":   reason,
		}))
	} else {
		RecordLog(userId, LogTypeRefund, common.NewMessage("Top-up refunded: {{quota}}, shortfall: {{shortfall}}, reason: {{reason}}", map[string]any{
			"quota":     logger.FormatQuota(deducted),
			"shortfall": logger.FormatQuota(shortfall),
			"reason":    reason,
		}))
	}
	common.SysLog(common.LogText("top-up refunded trade_no=%s user_id=%d deducted=%d shortfall=%d operator_id=%d reason=%q caller_ip=%s", tradeNo, userId, deducted, shortfall, operatorId, reason, callerIp))
	return userId, deducted, shortfall, nil
}
func RechargeCreem(referenceId string, customerEmail string, customerName string, callerIp string) (err error) {
	if referenceId == "" {
		return errors.New("payment order number not provided")
	}

	var quota int
	topUp := &TopUp{}

	refCol := "`trade_no`"
	if common.UsingMainDatabase(common.DatabaseTypePostgreSQL) {
		refCol = `"trade_no"`
	}

	ownerHintUserId := lookupTopUpOwnerUserId(refCol, referenceId)

	err = DB.Transaction(func(tx *gorm.DB) error {
		if err := lockTopUpOwnerUserTx(tx, ownerHintUserId); err != nil {
			return err
		}
		err := lockForUpdate(tx).Where(refCol+" = ?", referenceId).First(topUp).Error
		if err != nil {
			return errors.New("top-up order not found")
		}

		if topUp.PaymentProvider != PaymentProviderCreem {
			return ErrPaymentMethodMismatch
		}

		if topUp.Status != common.TopUpStatusPending {
			return errors.New("invalid top-up order status")
		}

		topUp.CompleteTime = common.GetTimestamp()
		topUp.Status = common.TopUpStatusSuccess
		err = tx.Save(topUp).Error
		if err != nil {
			return err
		}

		// Creem 直接使用 Amount 作为充值额度（整数）
		quota, err = common.WalletQuotaFromDecimalStrict(decimal.NewFromInt(topUp.Amount))
		if err != nil || quota <= 0 {
			return ErrInvalidTopUpQuota
		}

		// 构建更新字段，优先使用邮箱，如果邮箱为空则使用用户名
		updateFields := map[string]any{}

		// 如果有客户邮箱，尝试更新用户邮箱（仅当用户邮箱为空时）
		if customerEmail != "" {
			// 先检查用户当前邮箱是否为空
			var user User
			err = tx.Where("id = ?", topUp.UserId).First(&user).Error
			if err != nil {
				return err
			}

			// 如果用户邮箱为空，则更新为支付时使用的邮箱
			if user.Email == "" {
				updateFields["email"] = customerEmail
			}
		}

		return topUp.creditWalletTx(tx, quota, updateFields)
	})

	if err != nil {
		common.SysError(common.LogText("creem topup failed: %s", err.Error()))
		return errors.New("top-up failed")
	}
	syncCreditUserQuotaCache(topUp.UserId, quota, common.LogText("creem topup"))

	RecordTopupLog(topUp.UserId, common.NewMessage("{{provider}} top-up succeeded, amount added: {{quota}}, payment amount: {{amount}}", map[string]any{"provider": "Creem", "quota": quota, "amount": fmt.Sprintf("%.2f", topUp.Money)}), callerIp, topUp.PaymentMethod, PaymentMethodCreem)

	return nil
}

func RechargeWaffo(tradeNo string, callerIp string) (err error) {
	if tradeNo == "" {
		return errors.New("payment order number not provided")
	}

	var quotaToAdd int
	topUp := &TopUp{}

	refCol := "`trade_no`"
	if common.UsingMainDatabase(common.DatabaseTypePostgreSQL) {
		refCol = `"trade_no"`
	}

	ownerHintUserId := lookupTopUpOwnerUserId(refCol, tradeNo)

	err = DB.Transaction(func(tx *gorm.DB) error {
		if err := lockTopUpOwnerUserTx(tx, ownerHintUserId); err != nil {
			return err
		}
		err := lockForUpdate(tx).Where(refCol+" = ?", tradeNo).First(topUp).Error
		if err != nil {
			return errors.New("top-up order not found")
		}

		if topUp.PaymentProvider != PaymentProviderWaffo {
			return ErrPaymentMethodMismatch
		}

		if topUp.Status == common.TopUpStatusSuccess {
			return nil // 幂等：已成功直接返回
		}

		if topUp.Status != common.TopUpStatusPending {
			return errors.New("invalid top-up order status")
		}

		quotaToAdd, err = common.WalletQuotaFromDecimalStrict(
			decimal.NewFromInt(topUp.Amount).Mul(decimal.NewFromFloat(common.QuotaPerUnit)),
		)
		if err != nil || quotaToAdd <= 0 {
			return ErrInvalidTopUpQuota
		}

		topUp.CompleteTime = common.GetTimestamp()
		topUp.Status = common.TopUpStatusSuccess
		if err := tx.Save(topUp).Error; err != nil {
			return err
		}

		return topUp.creditWalletTx(tx, quotaToAdd, nil)
	})

	if err != nil {
		common.SysError(common.LogText("waffo topup failed: %s", err.Error()))
		return errors.New("top-up failed")
	}
	syncCreditUserQuotaCache(topUp.UserId, quotaToAdd, common.LogText("waffo topup"))

	if quotaToAdd > 0 {
		RecordTopupLog(topUp.UserId, common.NewMessage("{{provider}} top-up succeeded, amount added: {{quota}}, payment amount: {{amount}}", map[string]any{"provider": "Waffo", "quota": logger.FormatQuota(quotaToAdd), "amount": fmt.Sprintf("%.2f", topUp.Money)}), callerIp, topUp.PaymentMethod, PaymentMethodWaffo)
	}

	return nil
}

func RechargeWaffoPancake(tradeNo string) (err error) {
	if tradeNo == "" {
		return errors.New("payment order number not provided")
	}

	var quotaToAdd int
	topUp := &TopUp{}

	refCol := "`trade_no`"
	if common.UsingMainDatabase(common.DatabaseTypePostgreSQL) {
		refCol = `"trade_no"`
	}

	ownerHintUserId := lookupTopUpOwnerUserId(refCol, tradeNo)

	err = DB.Transaction(func(tx *gorm.DB) error {
		if err := lockTopUpOwnerUserTx(tx, ownerHintUserId); err != nil {
			return err
		}
		err := lockForUpdate(tx).Where(refCol+" = ?", tradeNo).First(topUp).Error
		if err != nil {
			return errors.New("top-up order not found")
		}

		if topUp.PaymentProvider != PaymentProviderWaffoPancake {
			return ErrPaymentMethodMismatch
		}

		if topUp.Status == common.TopUpStatusSuccess {
			return nil
		}

		if topUp.Status != common.TopUpStatusPending {
			return errors.New("invalid top-up order status")
		}

		quotaToAdd, err = common.WalletQuotaFromDecimalStrict(
			decimal.NewFromInt(topUp.Amount).Mul(decimal.NewFromFloat(common.QuotaPerUnit)),
		)
		if err != nil || quotaToAdd <= 0 {
			return ErrInvalidTopUpQuota
		}

		topUp.CompleteTime = common.GetTimestamp()
		topUp.Status = common.TopUpStatusSuccess
		if err := tx.Save(topUp).Error; err != nil {
			return err
		}

		return topUp.creditWalletTx(tx, quotaToAdd, nil)
	})

	if err != nil {
		common.SysError(common.LogText("waffo pancake topup failed: %s", err.Error()))
		return errors.New("top-up failed")
	}
	syncCreditUserQuotaCache(topUp.UserId, quotaToAdd, common.LogText("waffo pancake topup"))

	if quotaToAdd > 0 {
		RecordLog(topUp.UserId, LogTypeTopup, common.NewMessage("{{provider}} top-up succeeded, amount added: {{quota}}, payment amount: {{amount}}", map[string]any{"provider": "Waffo Pancake", "quota": logger.FormatQuota(quotaToAdd), "amount": fmt.Sprintf("%.2f", topUp.Money)}))
	}

	return nil
}
