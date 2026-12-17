package model

import (
	"database/sql/driver"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/pkg/cachex"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/samber/hot"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Subscription duration units
const (
	SubscriptionDurationYear   = "year"
	SubscriptionDurationMonth  = "month"
	SubscriptionDurationDay    = "day"
	SubscriptionDurationHour   = "hour"
	SubscriptionDurationCustom = "custom"
)

// Subscription quota reset period
const (
	SubscriptionResetNever   = "never"
	SubscriptionResetDaily   = "daily"
	SubscriptionResetWeekly  = "weekly"
	SubscriptionResetMonthly = "monthly"
	SubscriptionResetCustom  = "custom"
)

const SubscriptionOrderPaidPendingReview = "paid_pending_review"

var (
	ErrSubscriptionOrderNotFound      = errors.New("subscription order not found")
	ErrSubscriptionOrderStatusInvalid = errors.New("subscription order status invalid")
	ErrSubscriptionPurchaseLimit      = common.NewMessage("Purchase limit for this plan has been reached")
)

const (
	subscriptionPlanCacheNamespace     = "new-api:subscription_plan:v1"
	subscriptionPlanInfoCacheNamespace = "new-api:subscription_plan_info:v1"
)

var (
	subscriptionPlanCacheOnce     sync.Once
	subscriptionPlanInfoCacheOnce sync.Once

	subscriptionPlanCache     *cachex.HybridCache[SubscriptionPlan]
	subscriptionPlanInfoCache *cachex.HybridCache[SubscriptionPlanInfo]
)

func subscriptionPlanCacheTTL() time.Duration {
	ttlSeconds := common.GetEnvOrDefault("SUBSCRIPTION_PLAN_CACHE_TTL", 300)
	if ttlSeconds <= 0 {
		ttlSeconds = 300
	}
	return time.Duration(ttlSeconds) * time.Second
}

func subscriptionPlanInfoCacheTTL() time.Duration {
	ttlSeconds := common.GetEnvOrDefault("SUBSCRIPTION_PLAN_INFO_CACHE_TTL", 120)
	if ttlSeconds <= 0 {
		ttlSeconds = 120
	}
	return time.Duration(ttlSeconds) * time.Second
}

func subscriptionPlanCacheCapacity() int {
	capacity := common.GetEnvOrDefault("SUBSCRIPTION_PLAN_CACHE_CAP", 5000)
	if capacity <= 0 {
		capacity = 5000
	}
	return capacity
}

func subscriptionPlanInfoCacheCapacity() int {
	capacity := common.GetEnvOrDefault("SUBSCRIPTION_PLAN_INFO_CACHE_CAP", 10000)
	if capacity <= 0 {
		capacity = 10000
	}
	return capacity
}

func getSubscriptionPlanCache() *cachex.HybridCache[SubscriptionPlan] {
	subscriptionPlanCacheOnce.Do(func() {
		ttl := subscriptionPlanCacheTTL()
		subscriptionPlanCache = cachex.NewHybridCache[SubscriptionPlan](cachex.HybridCacheConfig[SubscriptionPlan]{
			Namespace: cachex.Namespace(subscriptionPlanCacheNamespace),
			Redis:     common.RDB,
			RedisEnabled: func() bool {
				return common.RedisEnabled && common.RDB != nil
			},
			RedisCodec: cachex.JSONCodec[SubscriptionPlan]{},
			Memory: func() *hot.HotCache[string, SubscriptionPlan] {
				return hot.NewHotCache[string, SubscriptionPlan](hot.LRU, subscriptionPlanCacheCapacity()).
					WithTTL(ttl).
					WithJanitor().
					Build()
			},
		})
	})
	return subscriptionPlanCache
}

func getSubscriptionPlanInfoCache() *cachex.HybridCache[SubscriptionPlanInfo] {
	subscriptionPlanInfoCacheOnce.Do(func() {
		ttl := subscriptionPlanInfoCacheTTL()
		subscriptionPlanInfoCache = cachex.NewHybridCache[SubscriptionPlanInfo](cachex.HybridCacheConfig[SubscriptionPlanInfo]{
			Namespace: cachex.Namespace(subscriptionPlanInfoCacheNamespace),
			Redis:     common.RDB,
			RedisEnabled: func() bool {
				return common.RedisEnabled && common.RDB != nil
			},
			RedisCodec: cachex.JSONCodec[SubscriptionPlanInfo]{},
			Memory: func() *hot.HotCache[string, SubscriptionPlanInfo] {
				return hot.NewHotCache[string, SubscriptionPlanInfo](hot.LRU, subscriptionPlanInfoCacheCapacity()).
					WithTTL(ttl).
					WithJanitor().
					Build()
			},
		})
	})
	return subscriptionPlanInfoCache
}

func subscriptionPlanCacheKey(id int) string {
	if id <= 0 {
		return ""
	}
	return strconv.Itoa(id)
}

// InvalidateSubscriptionPlanCache drops a plan written on this node from the
// cache and tells the other nodes to drop their copies.
func InvalidateSubscriptionPlanCache(planId int) {
	if planId <= 0 {
		return
	}
	cache := getSubscriptionPlanCache()
	_, _ = cache.DeleteMany([]string{subscriptionPlanCacheKey(planId)})
	infoCache := getSubscriptionPlanInfoCache()
	_ = infoCache.Purge()
	BumpSyncTopic(SyncTopicSubscriptionPlans)
}

// PurgeSubscriptionPlanCache drops every cached plan, so the next reads load
// them from the database.
func PurgeSubscriptionPlanCache() error {
	if err := getSubscriptionPlanCache().Purge(); err != nil {
		return err
	}
	return getSubscriptionPlanInfoCache().Purge()
}

// Subscription plan
type SubscriptionPlan struct {
	Id int `json:"id"`

	Title    string `json:"title" gorm:"type:varchar(128);not null"`
	Subtitle string `json:"subtitle" gorm:"type:varchar(255);default:''"`

	// Display money amount (follow existing code style: float64 for money)
	PriceAmount float64 `json:"price_amount" gorm:"type:decimal(10,6);not null;default:0"`
	Currency    string  `json:"currency" gorm:"type:varchar(8);not null;default:'USD'"`

	DurationUnit  string `json:"duration_unit" gorm:"type:varchar(16);not null;default:'month'"`
	DurationValue int    `json:"duration_value" gorm:"type:int;not null;default:1"`
	CustomSeconds int64  `json:"custom_seconds" gorm:"type:bigint;not null;default:0"`

	Enabled   bool `json:"enabled" gorm:"default:true"`
	SortOrder int  `json:"sort_order" gorm:"type:int;default:0"`

	AllowBalancePay *bool `json:"allow_balance_pay"`

	// Allow falling back to wallet balance after subscription quota is exhausted (empty = true)
	AllowWalletOverflow *bool `json:"allow_wallet_overflow"`

	StripePriceId         string `json:"stripe_price_id" gorm:"type:varchar(128);default:''"`
	CreemProductId        string `json:"creem_product_id" gorm:"type:varchar(128);default:''"`
	WaffoPancakeProductId string `json:"waffo_pancake_product_id" gorm:"type:varchar(128);default:''"`

	// Max purchases per user (0 = unlimited)
	MaxPurchasePerUser int `json:"max_purchase_per_user" gorm:"type:int;default:0"`

	// Upgrade user group after purchase (empty = no change)
	UpgradeGroup string `json:"upgrade_group" gorm:"type:varchar(64);default:''"`

	// Downgrade user group on expiry (empty = revert to the group held before purchase)
	DowngradeGroup string `json:"downgrade_group" gorm:"type:varchar(64);default:''"`

	// Total quota (amount in quota units, 0 = unlimited)
	TotalAmount int64 `json:"total_amount" gorm:"type:bigint;not null;default:0"`

	// Quota reset period for plan
	QuotaResetPeriod        string `json:"quota_reset_period" gorm:"type:varchar(16);default:'never'"`
	QuotaResetCustomSeconds int64  `json:"quota_reset_custom_seconds" gorm:"type:bigint;default:0"`

	CreatedAt int64 `json:"created_at" gorm:"bigint"`
	UpdatedAt int64 `json:"updated_at" gorm:"bigint"`
}

func (p *SubscriptionPlan) BeforeCreate(tx *gorm.DB) error {
	now := common.GetTimestamp()
	p.CreatedAt = now
	p.UpdatedAt = now
	return nil
}

func (p *SubscriptionPlan) BeforeUpdate(tx *gorm.DB) error {
	p.UpdatedAt = common.GetTimestamp()
	return nil
}

func (p *SubscriptionPlan) NormalizeDefaults() {
	if p.AllowBalancePay == nil {
		p.AllowBalancePay = common.GetPointer(true)
	}
	if p.AllowWalletOverflow == nil {
		p.AllowWalletOverflow = common.GetPointer(true)
	}
}

// Subscription order (payment -> webhook -> create UserSubscription)
type SubscriptionOrder struct {
	Id       int     `json:"id"`
	UserId   int     `json:"user_id" gorm:"index"`
	PlanId   int     `json:"plan_id" gorm:"index"`
	Money    float64 `json:"money"`
	Currency string  `json:"currency" gorm:"type:varchar(8);not null;default:''"`

	TradeNo         string `json:"trade_no" gorm:"unique;type:varchar(255);index"`
	PaymentMethod   string `json:"payment_method" gorm:"type:varchar(50)"`
	PaymentProvider string `json:"payment_provider" gorm:"type:varchar(50);default:'';index:idx_sub_orders_reconcile,priority:2"`
	Status          string `json:"status" gorm:"type:varchar(32);index:idx_sub_orders_reconcile,priority:1"`
	CreateTime      int64  `json:"create_time" gorm:"index:idx_sub_orders_reconcile,priority:3"`
	CompleteTime    int64  `json:"complete_time"`

	ProviderPayload string `json:"-" gorm:"type:text"`
}

func (o *SubscriptionOrder) Insert() error {
	if o.CreateTime == 0 {
		o.CreateTime = common.GetTimestamp()
	}
	if o.Status != common.TopUpStatusPending {
		return DB.Create(o).Error
	}
	plan, err := GetSubscriptionPlanById(o.PlanId)
	if err != nil {
		return err
	}
	o.Currency = o.PaymentCurrency(plan)
	if plan.MaxPurchasePerUser <= 0 {
		return DB.Create(o).Error
	}
	// Reserve a slot across gateways before any checkout becomes payable.
	return DB.Transaction(func(tx *gorm.DB) error {
		var user User
		if err := lockForUpdate(tx).Select("id").Where("id = ?", o.UserId).First(&user).Error; err != nil {
			return err
		}
		if err := checkSubscriptionPurchaseLimitTx(tx, o.UserId, plan, true); err != nil {
			return err
		}
		return tx.Create(o).Error
	})
}

func (o *SubscriptionOrder) Update() error {
	return DB.Save(o).Error
}

func GetSubscriptionOrderByTradeNo(tradeNo string) *SubscriptionOrder {
	if tradeNo == "" {
		return nil
	}
	var order SubscriptionOrder
	if err := DB.Where("trade_no = ?", tradeNo).First(&order).Error; err != nil {
		return nil
	}
	return &order
}

// ListPendingDirectPaySubscriptionOrders returns pending Alipay/WeChat direct-pay
// subscription orders older than createdBefore with an id above afterId,
// oldest first.
func ListPendingDirectPaySubscriptionOrders(createdBefore int64, afterId int, limit int) ([]*SubscriptionOrder, error) {
	var orders []*SubscriptionOrder
	err := DB.Where("status = ? AND payment_provider IN ? AND create_time <= ? AND id > ?",
		common.TopUpStatusPending,
		[]string{PaymentProviderAlipay, PaymentProviderWechatPay},
		createdBefore,
		afterId,
	).Order("id asc").Limit(limit).Find(&orders).Error
	return orders, err
}

// User subscription instance
type UserSubscription struct {
	Id           int    `json:"id"`
	UserId       int    `json:"user_id" gorm:"index;index:idx_user_sub_active,priority:1"`
	PlanId       int    `json:"plan_id" gorm:"index"`
	OrderTradeNo string `json:"order_trade_no,omitempty" gorm:"type:varchar(191);index"`

	AmountTotal int64 `json:"amount_total" gorm:"type:bigint;not null;default:0"`
	AmountUsed  int64 `json:"amount_used" gorm:"type:bigint;not null;default:0"`

	StartTime int64  `json:"start_time" gorm:"bigint"`
	EndTime   int64  `json:"end_time" gorm:"bigint;index;index:idx_user_sub_active,priority:3"`
	Status    string `json:"status" gorm:"type:varchar(32);index;index:idx_user_sub_active,priority:2"` // active/expired/cancelled

	Source string `json:"source" gorm:"type:varchar(32);default:'order'"` // order/admin

	LastResetTime int64 `json:"last_reset_time" gorm:"type:bigint;default:0"`
	NextResetTime int64 `json:"next_reset_time" gorm:"type:bigint;default:0;index"`

	UpgradeGroup  string `json:"upgrade_group" gorm:"type:varchar(64);default:''"`
	PrevUserGroup string `json:"prev_user_group" gorm:"type:varchar(64);default:''"`

	// Downgrade target group on expiry (snapshot from plan; empty = revert to PrevUserGroup)
	DowngradeGroup string `json:"downgrade_group" gorm:"type:varchar(64);default:''"`

	// Whether wallet fallback is allowed after this subscription's quota is exhausted (snapshot from plan)
	AllowWalletOverflow bool `json:"allow_wallet_overflow"`

	CreatedAt int64 `json:"created_at" gorm:"bigint"`
	UpdatedAt int64 `json:"updated_at" gorm:"bigint"`
}

func (s *UserSubscription) BeforeCreate(tx *gorm.DB) error {
	now := common.GetTimestamp()
	s.CreatedAt = now
	s.UpdatedAt = now
	return nil
}

func (s *UserSubscription) BeforeUpdate(tx *gorm.DB) error {
	s.UpdatedAt = common.GetTimestamp()
	return nil
}

type SubscriptionSummary struct {
	Subscription *UserSubscription `json:"subscription"`
}

type SubscriptionResetResult struct {
	PlanId           int    `json:"plan_id"`
	MatchedCount     int    `json:"matched_count"`
	ResetCount       int    `json:"reset_count"`
	UserCount        int    `json:"user_count"`
	AdvanceResetTime bool   `json:"advance_reset_time"`
	PlanTitle        string `json:"-"`
	AffectedUserIds  []int  `json:"-"`
}

func calcPlanEndTime(start time.Time, plan *SubscriptionPlan) (int64, error) {
	if plan == nil {
		return 0, errors.New("plan is nil")
	}
	if plan.DurationValue <= 0 && plan.DurationUnit != SubscriptionDurationCustom {
		return 0, errors.New("duration_value must be > 0")
	}
	switch plan.DurationUnit {
	case SubscriptionDurationYear:
		return start.AddDate(plan.DurationValue, 0, 0).Unix(), nil
	case SubscriptionDurationMonth:
		return start.AddDate(0, plan.DurationValue, 0).Unix(), nil
	case SubscriptionDurationDay:
		return start.Add(time.Duration(plan.DurationValue) * 24 * time.Hour).Unix(), nil
	case SubscriptionDurationHour:
		return start.Add(time.Duration(plan.DurationValue) * time.Hour).Unix(), nil
	case SubscriptionDurationCustom:
		if plan.CustomSeconds <= 0 {
			return 0, errors.New("custom_seconds must be > 0")
		}
		return start.Add(time.Duration(plan.CustomSeconds) * time.Second).Unix(), nil
	default:
		return 0, fmt.Errorf("invalid duration_unit: %s", plan.DurationUnit)
	}
}

func NormalizeResetPeriod(period string) string {
	switch strings.TrimSpace(period) {
	case SubscriptionResetDaily, SubscriptionResetWeekly, SubscriptionResetMonthly, SubscriptionResetCustom:
		return strings.TrimSpace(period)
	default:
		return SubscriptionResetNever
	}
}

func calcNextResetTime(base time.Time, plan *SubscriptionPlan, endUnix int64) int64 {
	if plan == nil {
		return 0
	}
	period := NormalizeResetPeriod(plan.QuotaResetPeriod)
	if period == SubscriptionResetNever {
		return 0
	}
	var next time.Time
	switch period {
	case SubscriptionResetDaily:
		next = time.Date(base.Year(), base.Month(), base.Day(), 0, 0, 0, 0, base.Location()).
			AddDate(0, 0, 1)
	case SubscriptionResetWeekly:
		// Align to next Monday 00:00
		weekday := int(base.Weekday()) // Sunday=0
		// Convert to Monday=1..Sunday=7
		if weekday == 0 {
			weekday = 7
		}
		daysUntil := 8 - weekday
		next = time.Date(base.Year(), base.Month(), base.Day(), 0, 0, 0, 0, base.Location()).
			AddDate(0, 0, daysUntil)
	case SubscriptionResetMonthly:
		// Align to first day of next month 00:00
		next = time.Date(base.Year(), base.Month(), 1, 0, 0, 0, 0, base.Location()).
			AddDate(0, 1, 0)
	case SubscriptionResetCustom:
		if plan.QuotaResetCustomSeconds <= 0 {
			return 0
		}
		next = base.Add(time.Duration(plan.QuotaResetCustomSeconds) * time.Second)
	default:
		return 0
	}
	if endUnix > 0 && next.Unix() > endUnix {
		return 0
	}
	return next.Unix()
}

func GetSubscriptionPlanById(id int) (*SubscriptionPlan, error) {
	return getSubscriptionPlanByIdTx(nil, id)
}

func getSubscriptionPlanByIdTx(tx *gorm.DB, id int) (*SubscriptionPlan, error) {
	if id <= 0 {
		return nil, errors.New("invalid plan id")
	}
	key := subscriptionPlanCacheKey(id)
	if key != "" {
		if cached, found, err := getSubscriptionPlanCache().Get(key); err == nil && found {
			cached.NormalizeDefaults()
			return &cached, nil
		}
	}
	var plan SubscriptionPlan
	query := DB
	if tx != nil {
		query = tx
	}
	if err := query.Where("id = ?", id).First(&plan).Error; err != nil {
		return nil, err
	}
	plan.NormalizeDefaults()
	_ = getSubscriptionPlanCache().SetWithTTL(key, plan, subscriptionPlanCacheTTL())
	return &plan, nil
}

// A new purchase reserves capacity alongside other pending orders. A payment
// callback consumes its reservation and only competes with fulfilled orders.
func checkSubscriptionPurchaseLimitTx(tx *gorm.DB, userId int, plan *SubscriptionPlan, includePending bool) error {
	if plan.MaxPurchasePerUser <= 0 {
		return nil
	}
	var count int64
	if err := tx.Model(&UserSubscription{}).
		Where("user_id = ? AND plan_id = ?", userId, plan.Id).
		Count(&count).Error; err != nil {
		return err
	}
	if includePending {
		var pending int64
		if err := tx.Model(&SubscriptionOrder{}).
			Where("user_id = ? AND plan_id = ? AND status IN ?", userId, plan.Id, []string{common.TopUpStatusPending, SubscriptionOrderPaidPendingReview}).
			Count(&pending).Error; err != nil {
			return err
		}
		count += pending
	}
	if count >= int64(plan.MaxPurchasePerUser) {
		return ErrSubscriptionPurchaseLimit
	}
	return nil
}

func getUserGroupByIdTx(tx *gorm.DB, userId int) (string, error) {
	if userId <= 0 {
		return "", errors.New("invalid userId")
	}
	if tx == nil {
		tx = DB
	}
	var group string
	if err := lockForUpdate(tx).Model(&User{}).Where("id = ?", userId).Select(commonGroupCol).Find(&group).Error; err != nil {
		return "", err
	}
	return group, nil
}

func subscriptionGroupPriority(currentGroup string) clause.OrderBy {
	return clause.OrderBy{Expression: gorm.Expr("CASE WHEN upgrade_group = ? THEN 0 ELSE 1 END, end_time DESC, id DESC", currentGroup)}
}

func downgradeUserGroupForSubscriptionTx(tx *gorm.DB, sub *UserSubscription, now int64) (string, error) {
	if tx == nil || sub == nil {
		return "", errors.New("invalid downgrade args")
	}
	downgradeGroup := strings.TrimSpace(sub.DowngradeGroup)
	upgradeGroup := strings.TrimSpace(sub.UpgradeGroup)
	// Nothing to do if neither an explicit downgrade target nor an upgrade snapshot exists.
	if downgradeGroup == "" && upgradeGroup == "" {
		return "", nil
	}
	currentGroup, err := getUserGroupByIdTx(tx, sub.UserId)
	if err != nil {
		return "", err
	}
	// Keep the current group while any remaining subscription grants it.
	// Otherwise fall back to the longest remaining upgrade.
	var activeSub UserSubscription
	activeQuery := lockForUpdate(tx).Where("user_id = ? AND status = ? AND end_time > ? AND id <> ? AND upgrade_group <> ''",
		sub.UserId, "active", now, sub.Id).
		Order(subscriptionGroupPriority(currentGroup)).
		Limit(1).
		Find(&activeSub)
	if activeQuery.Error != nil {
		return "", activeQuery.Error
	}
	if activeQuery.RowsAffected > 0 {
		activeGroup := strings.TrimSpace(activeSub.UpgradeGroup)
		if activeGroup != "" && activeGroup != currentGroup {
			if err := tx.Model(&User{}).Where("id = ?", sub.UserId).
				Update("group", activeGroup).Error; err != nil {
				return "", err
			}
			return activeGroup, nil
		}
		return "", nil
	}
	// Determine the downgrade target: an explicit downgrade group takes precedence,
	// otherwise revert to the group held before purchase (legacy behavior).
	target := downgradeGroup
	if target == "" {
		// Legacy behavior: only revert when the subscription actually elevated the user.
		if currentGroup != upgradeGroup {
			return "", nil
		}
		target = strings.TrimSpace(sub.PrevUserGroup)
		// In a stack the previous group can itself be an expired upgrade.
		// Follow only earlier grants which overlapped the next purchase.
		// Strictly decreasing IDs also bound the walk for repeated groups.
		for target != "" && sub.StartTime > 0 {
			var prior UserSubscription
			q := tx.Where("user_id = ? AND id < ? AND upgrade_group = ? AND start_time <= ? AND end_time >= ?",
				sub.UserId, sub.Id, target, sub.StartTime, sub.StartTime).
				Order("id desc").Limit(1).Find(&prior)
			if q.Error != nil {
				return "", q.Error
			}
			if q.RowsAffected == 0 {
				break
			}
			if explicit := strings.TrimSpace(prior.DowngradeGroup); explicit != "" {
				target = explicit
				break
			}
			if strings.TrimSpace(prior.PrevUserGroup) == "" {
				break
			}
			target = strings.TrimSpace(prior.PrevUserGroup)
			sub = &prior
		}
	}
	if target == "" || target == currentGroup {
		return "", nil
	}
	if err := tx.Model(&User{}).Where("id = ?", sub.UserId).
		Update("group", target).Error; err != nil {
		return "", err
	}
	return target, nil
}

func CreateUserSubscriptionFromPlanTx(tx *gorm.DB, userId int, plan *SubscriptionPlan, source string) (*UserSubscription, error) {
	return createUserSubscriptionFromPlanTx(tx, userId, plan, source, "")
}

func createUserSubscriptionFromPlanTx(tx *gorm.DB, userId int, plan *SubscriptionPlan, source string, orderTradeNo string) (*UserSubscription, error) {
	if tx == nil {
		return nil, errors.New("tx is nil")
	}
	if plan == nil || plan.Id == 0 {
		return nil, errors.New("invalid plan")
	}
	if userId <= 0 {
		return nil, errors.New("invalid user id")
	}
	if err := checkSubscriptionPurchaseLimitTx(tx, userId, plan, source != "order"); err != nil {
		return nil, err
	}
	nowUnix := getDBTimestampTx(tx)
	now := time.Unix(nowUnix, 0)
	endUnix, err := calcPlanEndTime(now, plan)
	if err != nil {
		return nil, err
	}
	resetBase := now
	nextReset := calcNextResetTime(resetBase, plan, endUnix)
	lastReset := int64(0)
	if nextReset > 0 {
		lastReset = now.Unix()
	}
	upgradeGroup := strings.TrimSpace(plan.UpgradeGroup)
	prevGroup := ""
	if upgradeGroup != "" {
		currentGroup, err := getUserGroupByIdTx(tx, userId)
		if err != nil {
			return nil, err
		}
		if currentGroup != upgradeGroup {
			prevGroup = currentGroup
			if err := tx.Model(&User{}).Where("id = ?", userId).
				Update("group", upgradeGroup).Error; err != nil {
				return nil, err
			}
		} else {
			// When renewing while already in the upgraded group, inherit the
			// pre-upgrade group from an active subscription so expiry still
			// reverts to the user's original group instead of staying elevated.
			var existing UserSubscription
			if q := tx.Where("user_id = ? AND status = ? AND end_time > ? AND upgrade_group = ? AND prev_user_group <> ''",
				userId, "active", nowUnix, upgradeGroup).
				Order("end_time desc, id desc").
				Limit(1).
				Find(&existing); q.Error == nil && q.RowsAffected > 0 {
				prevGroup = strings.TrimSpace(existing.PrevUserGroup)
			}
		}
	}
	allowWalletOverflow := true
	if plan.AllowWalletOverflow != nil {
		allowWalletOverflow = *plan.AllowWalletOverflow
	}
	sub := &UserSubscription{
		UserId:              userId,
		PlanId:              plan.Id,
		OrderTradeNo:        strings.TrimSpace(orderTradeNo),
		AmountTotal:         plan.TotalAmount,
		AmountUsed:          0,
		StartTime:           now.Unix(),
		EndTime:             endUnix,
		Status:              "active",
		Source:              source,
		LastResetTime:       lastReset,
		NextResetTime:       nextReset,
		UpgradeGroup:        upgradeGroup,
		PrevUserGroup:       prevGroup,
		DowngradeGroup:      strings.TrimSpace(plan.DowngradeGroup),
		AllowWalletOverflow: allowWalletOverflow,
		CreatedAt:           common.GetTimestamp(),
		UpdatedAt:           common.GetTimestamp(),
	}
	if err := tx.Create(sub).Error; err != nil {
		return nil, err
	}
	return sub, nil
}

func refreshSubscriptionUserGroupCache(userId int, operation string) {
	if err := RefreshUserGroupCache(userId); err != nil {
		common.SysError(common.LogText("failed to refresh user group cache after %s for user %d: %v", operation, userId, err))
	}
}

// Complete a subscription order (idempotent). Creates a UserSubscription snapshot from the plan.
// expectedPaymentProvider guards against cross-gateway callback attacks (empty skips the check).
// actualPaymentMethod updates the order's PaymentMethod to reflect the real payment type used (empty skips update).
func CompleteSubscriptionOrder(tradeNo string, providerPayload string, expectedPaymentProvider string, actualPaymentMethod string) error {
	return completeSubscriptionOrder(tradeNo, providerPayload, expectedPaymentProvider, actualPaymentMethod, false)
}

// ApprovePaidSubscriptionOrder lets an operator fulfill a payment already
// recorded for review. Webhook retries cannot grant this exception.
func ApprovePaidSubscriptionOrder(tradeNo string) error {
	return completeSubscriptionOrder(tradeNo, "", "", "", true)
}

func completeSubscriptionOrder(tradeNo, providerPayload, expectedPaymentProvider, actualPaymentMethod string, approveReview bool) error {
	if tradeNo == "" {
		return errors.New("tradeNo is empty")
	}
	refCol := "`trade_no`"
	if common.UsingMainDatabase(common.DatabaseTypePostgreSQL) {
		refCol = `"trade_no"`
	}
	var ownerHint SubscriptionOrder
	_ = DB.Select("user_id").Where(refCol+" = ?", tradeNo).First(&ownerHint).Error

	var logUserId int
	var logPlanTitle string
	var logMoney float64
	var logPaymentMethod string
	var upgradeGroup string
	err := DB.Transaction(func(tx *gorm.DB) error {
		// 统一锁顺序（先 users 后 subscription_orders），避免与退款/开票事务死锁；
		// 同时使并发完成同一用户的不同订单按用户串行通过 MaxPurchasePerUser 检查。
		if ownerHint.UserId > 0 {
			var userRow User
			if err := lockForUpdate(tx).Unscoped().Select("id").Where("id = ?", ownerHint.UserId).First(&userRow).Error; err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
				return err
			}
		}
		var order SubscriptionOrder
		if err := lockForUpdate(tx).Where(refCol+" = ?", tradeNo).First(&order).Error; err != nil {
			return ErrSubscriptionOrderNotFound
		}
		if expectedPaymentProvider != "" && order.PaymentProvider != expectedPaymentProvider {
			return ErrPaymentMethodMismatch
		}
		if order.Status == common.TopUpStatusSuccess {
			return nil
		}
		if approveReview {
			if order.Status != SubscriptionOrderPaidPendingReview {
				return ErrSubscriptionOrderStatusInvalid
			}
		} else if order.Status == SubscriptionOrderPaidPendingReview {
			return nil
		} else if order.Status != common.TopUpStatusPending && order.Status != common.TopUpStatusExpired {
			return ErrSubscriptionOrderStatusInvalid
		}
		plan, err := getSubscriptionPlanByIdTx(tx, order.PlanId)
		if err != nil {
			return err
		}
		// A disabled plan can still have paid orders awaiting fulfillment.
		order.Currency = order.PaymentCurrency(plan)
		if ownerHint.UserId != order.UserId {
			var userRow User
			if err := lockForUpdate(tx).Select("id").Where("id = ?", order.UserId).First(&userRow).Error; err != nil {
				return err
			}
		}
		if approveReview {
			// Override the limit for this paid order only, keeping the original
			// payment time, provider receipt and invoice entry.
			approvedPlan := *plan
			approvedPlan.MaxPurchasePerUser = 0
			plan = &approvedPlan
		} else {
			order.CompleteTime = common.GetTimestamp()
			if providerPayload != "" {
				order.ProviderPayload = providerPayload
			}
			if actualPaymentMethod != "" {
				order.PaymentMethod = actualPaymentMethod
			}
			if err := upsertSubscriptionTopUpTx(tx, &order); err != nil {
				return err
			}
		}
		subscription, err := createUserSubscriptionFromPlanTx(tx, order.UserId, plan, "order", order.TradeNo)
		if errors.Is(err, ErrSubscriptionPurchaseLimit) {
			// A late payment is real even when another checkout has taken
			// the last slot. Keep it refundable and visible to operators.
			order.Status = SubscriptionOrderPaidPendingReview
			return tx.Save(&order).Error
		}
		if err != nil {
			return err
		}
		if subscription.PrevUserGroup != "" {
			upgradeGroup = strings.TrimSpace(subscription.UpgradeGroup)
		}
		order.Status = common.TopUpStatusSuccess
		if err := tx.Save(&order).Error; err != nil {
			return err
		}
		logUserId = order.UserId
		logPlanTitle = plan.Title
		logMoney = order.Money
		logPaymentMethod = order.PaymentMethod
		return nil
	})
	if err != nil {
		return err
	}
	if upgradeGroup != "" && logUserId > 0 {
		refreshSubscriptionUserGroupCache(logUserId, common.LogText("subscription payment completion"))
	}
	if logUserId > 0 {
		RecordLog(logUserId, LogTypeTopup, common.NewMessage("Subscription purchased, plan: {{plan}}, payment amount: {{amount}}, payment method: {{method}}", map[string]any{
			"plan":   logPlanTitle,
			"amount": fmt.Sprintf("%.2f", logMoney),
			"method": logPaymentMethod,
		}))
	}
	return nil
}

func upsertSubscriptionTopUpTx(tx *gorm.DB, order *SubscriptionOrder) error {
	if tx == nil || order == nil {
		return errors.New("invalid subscription order")
	}
	now := common.GetTimestamp()
	var topup TopUp
	if err := tx.Where("trade_no = ?", order.TradeNo).First(&topup).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			topup = TopUp{
				UserId:          order.UserId,
				Amount:          0,
				Money:           order.Money,
				Currency:        order.Currency,
				TradeNo:         order.TradeNo,
				PaymentMethod:   order.PaymentMethod,
				PaymentProvider: order.PaymentProvider,
				CreateTime:      order.CreateTime,
				CompleteTime:    now,
				Status:          common.TopUpStatusSuccess,
			}
			return tx.Create(&topup).Error
		}
		return err
	}
	topup.Money = order.Money
	// The mirror order keeps the real payment currency and channel so invoice
	// summaries group it with the balance top-ups paid through the same gateway.
	topup.Currency = order.Currency
	topup.PaymentProvider = order.PaymentProvider
	if topup.PaymentMethod == "" {
		topup.PaymentMethod = order.PaymentMethod
	} else if topup.PaymentMethod != order.PaymentMethod {
		return ErrPaymentMethodMismatch
	}
	if topup.CreateTime == 0 {
		topup.CreateTime = order.CreateTime
	}
	topup.CompleteTime = now
	topup.Status = common.TopUpStatusSuccess
	return tx.Save(&topup).Error
}

// PaymentCurrency uses the checkout snapshot. Only orders predating the
// currency column need the legacy plan or gateway fallback.
func (o *SubscriptionOrder) PaymentCurrency(legacyPlan *SubscriptionPlan) string {
	if currency := strings.ToUpper(strings.TrimSpace(o.Currency)); currency != "" {
		return currency
	}
	switch o.PaymentProvider {
	case PaymentProviderAlipay, PaymentProviderWechatPay, PaymentProviderEpay:
		return "CNY"
	case PaymentProviderStripe, PaymentProviderCreem:
		if legacyPlan != nil && strings.EqualFold(strings.TrimSpace(legacyPlan.Currency), "CNY") {
			return "CNY"
		}
	}
	return "USD"
}

// Resolve pre-snapshot orders in one read. The ledger keeps the currency of
// settled payments even if the plan has since changed or been removed.
func resolveLegacySubscriptionCurrencies(tx *gorm.DB, orders ...*SubscriptionOrder) error {
	legacy := make(map[int]*SubscriptionOrder)
	for _, order := range orders {
		if strings.TrimSpace(order.Currency) == "" {
			legacy[order.Id] = order
		}
	}
	if len(legacy) == 0 {
		return nil
	}
	var rows []struct {
		Id             int
		MirrorCurrency string
		PlanCurrency   string
	}
	if err := tx.Model(&SubscriptionOrder{}).
		Select("subscription_orders.id, top_ups.currency AS mirror_currency, subscription_plans.currency AS plan_currency").
		Joins("LEFT JOIN top_ups ON top_ups.trade_no = subscription_orders.trade_no AND top_ups.amount = 0").
		Joins("LEFT JOIN subscription_plans ON subscription_plans.id = subscription_orders.plan_id").
		Where("subscription_orders.id IN ?", slices.Collect(maps.Keys(legacy))).
		Find(&rows).Error; err != nil {
		return err
	}
	for _, row := range rows {
		order := legacy[row.Id]
		order.Currency = row.MirrorCurrency
		order.Currency = order.PaymentCurrency(&SubscriptionPlan{Currency: row.PlanCurrency})
	}
	return nil
}

func ExpireSubscriptionOrder(tradeNo string, expectedPaymentProvider string) error {
	if tradeNo == "" {
		return errors.New("tradeNo is empty")
	}
	refCol := "`trade_no`"
	if common.UsingMainDatabase(common.DatabaseTypePostgreSQL) {
		refCol = `"trade_no"`
	}
	return DB.Transaction(func(tx *gorm.DB) error {
		var order SubscriptionOrder
		if err := lockForUpdate(tx).Where(refCol+" = ?", tradeNo).First(&order).Error; err != nil {
			return ErrSubscriptionOrderNotFound
		}
		if expectedPaymentProvider != "" && order.PaymentProvider != expectedPaymentProvider {
			return ErrPaymentMethodMismatch
		}
		if order.Status != common.TopUpStatusPending {
			return nil
		}
		order.Status = common.TopUpStatusExpired
		order.CompleteTime = common.GetTimestamp()
		return tx.Save(&order).Error
	})
}

// Admin bind (no payment). Creates a UserSubscription from a plan.
func AdminBindSubscription(userId int, planId int, sourceNote string) (*common.Message, error) {
	if userId <= 0 || planId <= 0 {
		return nil, errors.New("invalid userId or planId")
	}
	plan, err := GetSubscriptionPlanById(planId)
	if err != nil {
		return nil, err
	}
	groupChanged := false
	err = DB.Transaction(func(tx *gorm.DB) error {
		// 与 CompleteSubscriptionOrder 一致：先锁用户行，再做购买次数检查。
		var userRow User
		if err := lockForUpdate(tx).Select("id").Where("id = ?", userId).First(&userRow).Error; err != nil {
			return err
		}
		subscription, err := CreateUserSubscriptionFromPlanTx(tx, userId, plan, "admin")
		if err == nil {
			groupChanged = subscription.PrevUserGroup != ""
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	if groupChanged {
		refreshSubscriptionUserGroupCache(userId, common.LogText("admin subscription creation"))
		return common.NewMessage("User group will be upgraded to {{group}}", map[string]any{"group": plan.UpgradeGroup}), nil
	}
	return nil, nil
}

// BalanceCost returns the same integer wallet quota used for checkout.
func (plan *SubscriptionPlan) BalanceCost() (int, error) {
	return calcSubscriptionBalanceQuota(plan.PriceAmount, plan.Currency)
}

func calcSubscriptionBalanceQuota(priceAmount float64, currency string) (int, error) {
	if priceAmount <= 0 {
		return 0, nil
	}
	common.OptionMapRWMutex.RLock()
	unit, rate := common.QuotaPerUnit, operation_setting.USDExchangeRate
	common.OptionMapRWMutex.RUnlock()
	if unit <= 0 || math.IsNaN(unit) || math.IsInf(unit, 0) {
		return 0, common.NewMessage("Quota unit is misconfigured")
	}
	if math.IsNaN(priceAmount) || math.IsInf(priceAmount, 0) {
		return 0, common.NewMessage("Invalid parameters")
	}
	quota := decimal.NewFromFloat(priceAmount).Mul(decimal.NewFromFloat(unit))
	if strings.EqualFold(strings.TrimSpace(currency), "CNY") {
		if rate <= 0 || math.IsNaN(rate) || math.IsInf(rate, 0) {
			return 0, common.NewMessage("Exchange rate is misconfigured")
		}
		// Match quoteCnyTopUp's exact floor division. A positive price must
		// still cost at least one unit of wallet quota.
		quota, _ = quota.QuoRem(decimal.NewFromFloat(rate), 0)
		if quota.IsZero() {
			return 1, nil
		}
	}
	return common.WalletQuotaFromDecimalStrict(quota.Ceil())
}

// PurchaseSubscriptionWithBalance creates a subscription by deducting the user's wallet quota.
func PurchaseSubscriptionWithBalance(userId int, planId int) error {
	if userId <= 0 || planId <= 0 {
		return errors.New("invalid userId or planId")
	}

	prePlan, err := GetSubscriptionPlanById(planId)
	if err != nil {
		return err
	}
	if !prePlan.Enabled {
		return common.NewMessage("Subscription plan is not enabled")
	}
	if prePlan.PriceAmount < 0 {
		return common.NewMessage("Price cannot be negative")
	}
	if prePlan.AllowBalancePay != nil && !*prePlan.AllowBalancePay {
		return common.NewMessage("This plan does not allow balance redemption")
	}
	preQuota, err := prePlan.BalanceCost()
	if err != nil {
		return err
	}

	var logPlanTitle string
	var logMoney float64
	var chargedQuota int
	var upgradeGroup string
	err = DB.Transaction(func(tx *gorm.DB) error {
		plan, err := getSubscriptionPlanByIdTx(tx, planId)
		if err != nil {
			return err
		}
		if !plan.Enabled {
			return common.NewMessage("Subscription plan is not enabled")
		}
		if plan.PriceAmount < 0 {
			return common.NewMessage("Price cannot be negative")
		}
		if plan.AllowBalancePay != nil && !*plan.AllowBalancePay {
			return common.NewMessage("This plan does not allow balance redemption")
		}

		requiredQuota, err := plan.BalanceCost()
		if err != nil {
			return err
		}
		if requiredQuota != preQuota {
			return common.NewMessage("Subscription plan price has changed, please try again")
		}

		var user User
		if err := lockForUpdate(tx).Where("id = ?", userId).First(&user).Error; err != nil {
			return err
		}
		if requiredQuota > 0 && user.Quota < requiredQuota {
			return common.NewMessage("Insufficient balance")
		}
		if requiredQuota > 0 {
			res := tx.Model(&User{}).Where("id = ? AND quota >= ?", userId, requiredQuota).
				Update("quota", gorm.Expr("quota - ?", requiredQuota))
			if res.Error != nil {
				return res.Error
			}
			if res.RowsAffected != 1 {
				return common.NewMessage("Insufficient balance")
			}
		}

		now := common.GetTimestamp()
		tradeNo := fmt.Sprintf("SUBBALUSR%dNO%s%d", userId, common.GetRandomString(6), time.Now().UnixNano())
		subscription, err := createUserSubscriptionFromPlanTx(tx, userId, plan, PaymentMethodBalance, tradeNo)
		if err != nil {
			return err
		}

		order := &SubscriptionOrder{
			UserId:          userId,
			PlanId:          plan.Id,
			Money:           plan.PriceAmount,
			Currency:        plan.Currency,
			TradeNo:         tradeNo,
			PaymentMethod:   PaymentMethodBalance,
			PaymentProvider: PaymentProviderBalance,
			Status:          common.TopUpStatusSuccess,
			CreateTime:      now,
			CompleteTime:    now,
			ProviderPayload: fmt.Sprintf("charged_quota=%d", requiredQuota),
		}
		if err := tx.Create(order).Error; err != nil {
			return err
		}

		logPlanTitle = plan.Title
		logMoney = plan.PriceAmount
		chargedQuota = requiredQuota
		if subscription.PrevUserGroup != "" {
			upgradeGroup = strings.TrimSpace(subscription.UpgradeGroup)
		}
		return nil
	})
	if err != nil {
		return err
	}

	if chargedQuota > 0 {
		if err := invalidateUserCache(userId); err != nil {
			common.SysLog(common.LogText("failed to invalidate user quota cache after subscription balance purchase: %s", err.Error()))
		}
	}
	if upgradeGroup != "" {
		refreshSubscriptionUserGroupCache(userId, common.LogText("subscription balance purchase"))
	}
	RecordLog(userId, LogTypeTopup, common.NewMessage("Subscription purchased with balance, plan: {{plan}}, payment amount: {{amount}}, quota deducted: {{quota}}", map[string]any{
		"plan":   logPlanTitle,
		"amount": fmt.Sprintf("%.2f", logMoney),
		"quota":  chargedQuota,
	}))
	return nil
}

// revokeSubscriptionByOrderTx cancels the active subscription tied to a
// refunded SubscriptionOrder and reverts the user's group when no other active
// upgraded subscription remains. Callers must already hold lockForUpdate on users.
func revokeSubscriptionByOrderTx(tx *gorm.DB, order *SubscriptionOrder) (revoked bool, groupChanged bool, err error) {
	if tx == nil || order == nil {
		return false, false, nil
	}
	now := getDBTimestampTx(tx)
	var sub UserSubscription
	q := lockForUpdate(tx).Where("order_trade_no = ?", order.TradeNo).Limit(1).Find(&sub)
	if q.Error != nil {
		return false, false, q.Error
	}
	if q.RowsAffected == 0 {
		// Fallback for orders created before order_trade_no existed.
		q = lockForUpdate(tx).
			Where("user_id = ? AND plan_id = ? AND status = ? AND source = ?", order.UserId, order.PlanId, "active", "order").
			Order("id desc").
			Limit(1).
			Find(&sub)
		if q.Error != nil {
			return false, false, q.Error
		}
		if q.RowsAffected == 0 {
			return false, false, nil
		}
	}
	if sub.Status != "active" {
		return false, false, nil
	}
	if err := tx.Model(&UserSubscription{}).
		Where("id = ?", sub.Id).
		Updates(map[string]any{
			"status":     "cancelled",
			"updated_at": common.GetTimestamp(),
		}).Error; err != nil {
		return false, false, err
	}
	target, err := downgradeUserGroupForSubscriptionTx(tx, &sub, now)
	if err != nil {
		return true, false, err
	}
	return true, target != "", nil
}

// GetAllActiveUserSubscriptions returns all active subscriptions for a user.
func GetAllActiveUserSubscriptions(userId int) ([]SubscriptionSummary, error) {
	if userId <= 0 {
		return nil, errors.New("invalid userId")
	}
	now := common.GetTimestamp()
	var subs []UserSubscription
	err := DB.Where("user_id = ? AND status = ? AND end_time > ?", userId, "active", now).
		Order("end_time desc, id desc").
		Find(&subs).Error
	if err != nil {
		return nil, err
	}
	return buildSubscriptionSummaries(subs), nil
}

// HasActiveUserSubscription returns whether the user has any active subscription.
// This is a lightweight existence check to avoid heavy pre-consume transactions.
func HasActiveUserSubscription(userId int) (bool, error) {
	if userId <= 0 {
		return false, errors.New("invalid userId")
	}
	now := common.GetTimestamp()
	var count int64
	if err := DB.Model(&UserSubscription{}).
		Where("user_id = ? AND status = ? AND end_time > ?", userId, "active", now).
		Count(&count).Error; err != nil {
		return false, err
	}
	return count > 0, nil
}

// UserActiveSubscriptionsAllowWalletOverflow returns whether wallet balance may be used
// after the user's subscription quota is exhausted. A single active subscription that
// disallows wallet overflow (allow_wallet_overflow = false) blocks the fallback.
func UserActiveSubscriptionsAllowWalletOverflow(userId int) (bool, error) {
	return userActiveSubscriptionsAllowWalletOverflowTx(DB, userId)
}

func userActiveSubscriptionsAllowWalletOverflowTx(tx *gorm.DB, userId int) (bool, error) {
	if userId <= 0 {
		return false, errors.New("invalid userId")
	}
	now := common.GetTimestamp()
	var strictCount int64
	if err := tx.Model(&UserSubscription{}).
		Where("user_id = ? AND status = ? AND end_time > ? AND allow_wallet_overflow = ?",
			userId, "active", now, false).
		Count(&strictCount).Error; err != nil {
		return false, err
	}
	return strictCount == 0, nil
}

// GetAllUserSubscriptions returns all subscriptions (active and expired) for a user.
func GetAllUserSubscriptions(userId int) ([]SubscriptionSummary, error) {
	if userId <= 0 {
		return nil, errors.New("invalid userId")
	}
	var subs []UserSubscription
	err := DB.Where("user_id = ?", userId).
		Order("end_time desc, id desc").
		Find(&subs).Error
	if err != nil {
		return nil, err
	}
	return buildSubscriptionSummaries(subs), nil
}

func buildSubscriptionSummaries(subs []UserSubscription) []SubscriptionSummary {
	if len(subs) == 0 {
		return []SubscriptionSummary{}
	}
	result := make([]SubscriptionSummary, 0, len(subs))
	for _, sub := range subs {
		subCopy := sub
		result = append(result, SubscriptionSummary{
			Subscription: &subCopy,
		})
	}
	return result
}

// AdminInvalidateUserSubscription marks a user subscription as cancelled and ends it immediately.
func AdminInvalidateUserSubscription(userSubscriptionId int) (*common.Message, error) {
	if userSubscriptionId <= 0 {
		return nil, errors.New("invalid userSubscriptionId")
	}
	now := common.GetTimestamp()
	cacheGroup := ""
	downgradeGroup := ""
	var userId int
	err := DB.Transaction(func(tx *gorm.DB) error {
		var sub UserSubscription
		if err := lockForUpdate(tx).
			Where("id = ?", userSubscriptionId).First(&sub).Error; err != nil {
			return err
		}
		userId = sub.UserId
		if err := tx.Model(&sub).Updates(map[string]any{
			"status":     "cancelled",
			"end_time":   now,
			"updated_at": now,
		}).Error; err != nil {
			return err
		}
		target, err := downgradeUserGroupForSubscriptionTx(tx, &sub, now)
		if err != nil {
			return err
		}
		if target != "" {
			cacheGroup = target
			downgradeGroup = target
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if cacheGroup != "" && userId > 0 {
		refreshSubscriptionUserGroupCache(userId, common.LogText("admin subscription update"))
	}
	if downgradeGroup != "" {
		return common.NewMessage("User group will be reverted to {{group}}", map[string]any{"group": downgradeGroup}), nil
	}
	return nil, nil
}

// AdminDeleteUserSubscription hard-deletes a user subscription.
func AdminDeleteUserSubscription(userSubscriptionId int) (*common.Message, error) {
	if userSubscriptionId <= 0 {
		return nil, errors.New("invalid userSubscriptionId")
	}
	now := common.GetTimestamp()
	cacheGroup := ""
	downgradeGroup := ""
	var userId int
	err := DB.Transaction(func(tx *gorm.DB) error {
		var sub UserSubscription
		if err := lockForUpdate(tx).
			Where("id = ?", userSubscriptionId).First(&sub).Error; err != nil {
			return err
		}
		userId = sub.UserId
		target, err := downgradeUserGroupForSubscriptionTx(tx, &sub, now)
		if err != nil {
			return err
		}
		if target != "" {
			cacheGroup = target
			downgradeGroup = target
		}
		if err := tx.Where("id = ?", userSubscriptionId).Delete(&UserSubscription{}).Error; err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if cacheGroup != "" && userId > 0 {
		refreshSubscriptionUserGroupCache(userId, common.LogText("admin subscription deletion"))
	}
	if downgradeGroup != "" {
		return common.NewMessage("User group will be reverted to {{group}}", map[string]any{"group": downgradeGroup}), nil
	}
	return nil, nil
}

func resetUserSubscriptionTx(tx *gorm.DB, sub *UserSubscription, plan *SubscriptionPlan, now int64, advanceResetTime bool) error {
	if tx == nil || sub == nil || plan == nil {
		return errors.New("invalid reset args")
	}
	sub.AmountUsed = 0
	if advanceResetTime {
		nextReset := calcNextResetTime(time.Unix(now, 0), plan, sub.EndTime)
		sub.NextResetTime = nextReset
		if nextReset > 0 {
			sub.LastResetTime = now
		} else {
			sub.LastResetTime = 0
		}
	}
	return tx.Save(sub).Error
}

func buildSubscriptionResetResult(plan *SubscriptionPlan, subs []UserSubscription, advanceResetTime bool) *SubscriptionResetResult {
	userIds := make([]int, 0, len(subs))
	seenUsers := make(map[int]struct{}, len(subs))
	for _, sub := range subs {
		if _, ok := seenUsers[sub.UserId]; ok {
			continue
		}
		seenUsers[sub.UserId] = struct{}{}
		userIds = append(userIds, sub.UserId)
	}
	return &SubscriptionResetResult{
		PlanId:           plan.Id,
		MatchedCount:     len(subs),
		ResetCount:       len(subs),
		UserCount:        len(userIds),
		AdvanceResetTime: advanceResetTime,
		PlanTitle:        plan.Title,
		AffectedUserIds:  userIds,
	}
}

func adminResetUserSubscriptionsByPlanTx(tx *gorm.DB, userId int, plan *SubscriptionPlan, now int64, advanceResetTime bool) (*SubscriptionResetResult, error) {
	if tx == nil || plan == nil {
		return nil, errors.New("invalid reset args")
	}
	var subs []UserSubscription
	if err := lockForUpdate(tx).
		Where("user_id = ? AND plan_id = ? AND status = ? AND end_time > ?", userId, plan.Id, "active", now).
		Order("end_time asc, id asc").
		Find(&subs).Error; err != nil {
		return nil, err
	}
	if len(subs) == 0 {
		return nil, common.NewMessage("This user has no active subscription to this plan")
	}
	for i := range subs {
		if err := resetUserSubscriptionTx(tx, &subs[i], plan, now, advanceResetTime); err != nil {
			return nil, err
		}
	}
	return buildSubscriptionResetResult(plan, subs, advanceResetTime), nil
}

func adminResetPlanSubscriptionsTx(tx *gorm.DB, plan *SubscriptionPlan, now int64, advanceResetTime bool) (*SubscriptionResetResult, error) {
	if tx == nil || plan == nil {
		return nil, errors.New("invalid reset args")
	}
	var subs []UserSubscription
	if err := lockForUpdate(tx).
		Where("plan_id = ? AND status = ? AND end_time > ?", plan.Id, "active", now).
		Order("user_id asc, end_time asc, id asc").
		Find(&subs).Error; err != nil {
		return nil, err
	}
	for i := range subs {
		if err := resetUserSubscriptionTx(tx, &subs[i], plan, now, advanceResetTime); err != nil {
			return nil, err
		}
	}
	return buildSubscriptionResetResult(plan, subs, advanceResetTime), nil
}

func AdminResetUserSubscriptionsByPlan(userId int, planId int, advanceResetTime bool) (*SubscriptionResetResult, error) {
	if userId <= 0 || planId <= 0 {
		return nil, errors.New("invalid userId or planId")
	}
	var result *SubscriptionResetResult
	now := GetDBTimestamp()
	err := DB.Transaction(func(tx *gorm.DB) error {
		plan, err := getSubscriptionPlanByIdTx(tx, planId)
		if err != nil {
			return err
		}
		result, err = adminResetUserSubscriptionsByPlanTx(tx, userId, plan, now, advanceResetTime)
		return err
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

func AdminResetPlanSubscriptions(planId int, advanceResetTime bool) (*SubscriptionResetResult, error) {
	if planId <= 0 {
		return nil, errors.New("invalid planId")
	}
	var result *SubscriptionResetResult
	now := GetDBTimestamp()
	err := DB.Transaction(func(tx *gorm.DB) error {
		plan, err := getSubscriptionPlanByIdTx(tx, planId)
		if err != nil {
			return err
		}
		result, err = adminResetPlanSubscriptionsTx(tx, plan, now, advanceResetTime)
		return err
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

type SubscriptionPreConsumeResult struct {
	UserSubscriptionId int
	PreConsumed        int64
	AmountTotal        int64
	AmountUsedBefore   int64
	AmountUsedAfter    int64
}

// ExpireDueSubscriptions marks expired subscriptions and handles group downgrade.
func ExpireDueSubscriptions(limit int) (int, error) {
	if limit <= 0 {
		limit = 200
	}
	now := GetDBTimestamp()
	var subs []UserSubscription
	if err := DB.Where("status = ? AND end_time > 0 AND end_time <= ?", "active", now).
		Order("end_time asc, id asc").
		Limit(limit).
		Find(&subs).Error; err != nil {
		return 0, err
	}
	if len(subs) == 0 {
		return 0, nil
	}
	expiredCount := 0
	userIds := make(map[int]struct{}, len(subs))
	for _, sub := range subs {
		if sub.UserId > 0 {
			userIds[sub.UserId] = struct{}{}
		}
	}
	for userId := range userIds {
		cacheGroup := ""
		userExpiredCount := 0
		err := DB.Transaction(func(tx *gorm.DB) error {
			// Lock the user row first so concurrent renewals cannot commit a
			// fresh active subscription that our snapshot misses before downgrade.
			currentGroup, err := getUserGroupByIdTx(tx, userId)
			if err != nil {
				return err
			}
			// Only a transition expiring in this pass can trigger a downgrade.
			// An unrelated expiry must not replay a historical downgrade.
			var lastExpired UserSubscription
			due := tx.Model(&UserSubscription{}).
				Where("user_id = ? AND status = ? AND end_time > 0 AND end_time <= ?", userId, "active", now)
			groupChange := lockForUpdate(due.Session(&gorm.Session{})).
				Where("downgrade_group <> '' OR upgrade_group <> ''").
				Order(subscriptionGroupPriority(currentGroup)).Limit(1).Find(&lastExpired)
			if groupChange.Error != nil {
				return groupChange.Error
			}
			res := due.Updates(map[string]any{
				"status":     "expired",
				"updated_at": common.GetTimestamp(),
			})
			if res.Error != nil {
				return res.Error
			}
			userExpiredCount = int(res.RowsAffected)
			if groupChange.RowsAffected == 0 || res.RowsAffected == 0 {
				return nil
			}
			cacheGroup, err = downgradeUserGroupForSubscriptionTx(tx, &lastExpired, now)
			return err
		})
		if err != nil {
			return expiredCount, err
		}
		expiredCount += userExpiredCount
		if cacheGroup != "" {
			refreshSubscriptionUserGroupCache(userId, common.LogText("subscription expiration"))
		}
	}
	return expiredCount, nil
}

// ExpireStaleNonDirectPaySubscriptionOrders expires abandoned pending
// subscription orders from gateways without active reconciliation (Epay, Creem,
// Waffo Pancake, Stripe) so they do not permanently block MaxPurchasePerUser.
func ExpireStaleNonDirectPaySubscriptionOrders(createdBefore int64) (int64, error) {
	res := DB.Model(&SubscriptionOrder{}).
		Where("status = ? AND create_time <= ? AND payment_provider NOT IN ?",
			common.TopUpStatusPending, createdBefore, []string{PaymentProviderAlipay, PaymentProviderWechatPay}).
		Update("status", common.TopUpStatusExpired)
	return res.RowsAffected, res.Error
}

// ListSubscriptionOrders returns paginated subscription orders for admin visibility
// and manual recovery of stuck or expired orders.
func ListSubscriptionOrders(pageInfo *common.PageInfo, status, provider string) ([]*SubscriptionOrder, int64, error) {
	query := DB.Model(&SubscriptionOrder{})
	if status = strings.TrimSpace(status); status != "" {
		query = query.Where("status = ?", status)
	}
	if provider = strings.TrimSpace(provider); provider != "" {
		query = query.Where("payment_provider = ?", provider)
	}
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var orders []*SubscriptionOrder
	if err := query.Omit("ProviderPayload").Order("id desc").Limit(pageInfo.GetPageSize()).Offset(pageInfo.GetStartIdx()).Find(&orders).Error; err != nil {
		return nil, 0, err
	}
	if err := resolveLegacySubscriptionCurrencies(DB, orders...); err != nil {
		return nil, 0, err
	}
	return orders, total, nil
}

// SubscriptionPreConsumeRecord stores idempotent pre-consume operations per request.
type SubscriptionPreConsumeRecord struct {
	Id                 int    `json:"id"`
	RequestId          string `json:"request_id" gorm:"type:varchar(64);uniqueIndex"`
	UserId             int    `json:"user_id" gorm:"index"`
	UserSubscriptionId int    `json:"user_subscription_id" gorm:"index"`
	PreConsumed        int64  `json:"pre_consumed" gorm:"type:bigint;not null;default:0"`
	Status             string `json:"status" gorm:"type:varchar(32);index"` // consumed/refunded
	CreatedAt          int64  `json:"created_at" gorm:"bigint"`
	UpdatedAt          int64  `json:"updated_at" gorm:"bigint;index"`
}

func (r *SubscriptionPreConsumeRecord) BeforeCreate(tx *gorm.DB) error {
	now := common.GetTimestamp()
	r.CreatedAt = now
	r.UpdatedAt = now
	return nil
}

func (r *SubscriptionPreConsumeRecord) BeforeUpdate(tx *gorm.DB) error {
	r.UpdatedAt = common.GetTimestamp()
	return nil
}

func maybeResetUserSubscriptionWithPlanTx(tx *gorm.DB, sub *UserSubscription, plan *SubscriptionPlan, now int64) error {
	if tx == nil || sub == nil || plan == nil {
		return errors.New("invalid reset args")
	}
	if sub.NextResetTime > 0 && sub.NextResetTime > now {
		return nil
	}
	if NormalizeResetPeriod(plan.QuotaResetPeriod) == SubscriptionResetNever {
		if sub.NextResetTime != 0 {
			sub.NextResetTime = 0
			return tx.Save(sub).Error
		}
		return nil
	}
	baseUnix := sub.LastResetTime
	if baseUnix <= 0 {
		baseUnix = sub.StartTime
	}
	base := time.Unix(baseUnix, 0)
	next := calcNextResetTime(base, plan, sub.EndTime)
	advanced := false
	for next > 0 && next <= now {
		advanced = true
		base = time.Unix(next, 0)
		next = calcNextResetTime(base, plan, sub.EndTime)
	}
	if !advanced {
		if sub.NextResetTime == 0 && next > 0 {
			sub.NextResetTime = next
			sub.LastResetTime = base.Unix()
			return tx.Save(sub).Error
		}
		return nil
	}
	sub.AmountUsed = 0
	sub.LastResetTime = base.Unix()
	sub.NextResetTime = next
	return tx.Save(sub).Error
}

func validateSubscriptionPreConsume(requestId string, userId int, amount int64) error {
	if userId <= 0 {
		return errors.New("invalid userId")
	}
	if strings.TrimSpace(requestId) == "" {
		return errors.New("requestId is empty")
	}
	if amount <= 0 {
		return errors.New("amount must be > 0")
	}
	return nil
}

// PreConsumeUserSubscription pre-consumes from any active subscription total quota.
func PreConsumeUserSubscription(requestId string, userId int, modelName string, quotaType int, amount int64) (*SubscriptionPreConsumeResult, error) {
	if err := validateSubscriptionPreConsume(requestId, userId, amount); err != nil {
		return nil, err
	}
	var result *SubscriptionPreConsumeResult
	err := DB.Transaction(func(tx *gorm.DB) error {
		var err error
		result, err = preConsumeUserSubscriptionTx(tx, requestId, userId, amount)
		return err
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

func preConsumeUserSubscriptionTx(tx *gorm.DB, requestId string, userId int, amount int64) (*SubscriptionPreConsumeResult, error) {
	if err := validateSubscriptionPreConsume(requestId, userId, amount); err != nil {
		return nil, err
	}
	now := getDBTimestampTx(tx)
	returnValue := &SubscriptionPreConsumeResult{}
	var existing SubscriptionPreConsumeRecord
	query := tx.Where("request_id = ?", requestId).Limit(1).Find(&existing)
	if query.Error != nil {
		return nil, query.Error
	}
	if query.RowsAffected > 0 {
		if existing.UserId != userId {
			return nil, gorm.ErrRecordNotFound
		}
		if existing.Status == "refunded" {
			return nil, errors.New("subscription pre-consume already refunded")
		}
		var sub UserSubscription
		if err := tx.Where("id = ? AND user_id = ?", existing.UserSubscriptionId, userId).First(&sub).Error; err != nil {
			return nil, err
		}
		returnValue.UserSubscriptionId = sub.Id
		returnValue.PreConsumed = existing.PreConsumed
		returnValue.AmountTotal = sub.AmountTotal
		returnValue.AmountUsedBefore = sub.AmountUsed
		returnValue.AmountUsedAfter = sub.AmountUsed
		return returnValue, nil
	}

	var subs []UserSubscription
	if err := lockForUpdate(tx).
		Where("user_id = ? AND status = ? AND end_time > ?", userId, "active", now).
		Order("end_time asc, id asc").
		Find(&subs).Error; err != nil {
		return nil, errors.New("no active subscription")
	}
	if len(subs) == 0 {
		return nil, errors.New("no active subscription")
	}
	for _, candidate := range subs {
		sub := candidate
		plan, err := getSubscriptionPlanByIdTx(tx, sub.PlanId)
		if err != nil {
			return nil, err
		}
		if err := maybeResetUserSubscriptionWithPlanTx(tx, &sub, plan, now); err != nil {
			return nil, err
		}
		usedBefore := sub.AmountUsed
		if sub.AmountTotal > 0 {
			remain := sub.AmountTotal - usedBefore
			if remain < amount {
				continue
			}
		}
		if usedBefore > math.MaxInt64-amount {
			return nil, errors.New("subscription usage overflow")
		}
		record := &SubscriptionPreConsumeRecord{
			RequestId:          requestId,
			UserId:             userId,
			UserSubscriptionId: sub.Id,
			PreConsumed:        amount,
			Status:             "consumed",
		}
		if err := tx.Create(record).Error; err != nil {
			var dup SubscriptionPreConsumeRecord
			if err2 := tx.Where("request_id = ?", requestId).First(&dup).Error; err2 == nil {
				if dup.UserId != userId || dup.UserSubscriptionId != sub.Id {
					return nil, err
				}
				if dup.Status == "refunded" {
					return nil, errors.New("subscription pre-consume already refunded")
				}
				returnValue.UserSubscriptionId = sub.Id
				returnValue.PreConsumed = dup.PreConsumed
				returnValue.AmountTotal = sub.AmountTotal
				returnValue.AmountUsedBefore = sub.AmountUsed
				returnValue.AmountUsedAfter = sub.AmountUsed
				return returnValue, nil
			}
			return nil, err
		}
		sub.AmountUsed += amount
		if err := tx.Save(&sub).Error; err != nil {
			return nil, err
		}
		returnValue.UserSubscriptionId = sub.Id
		returnValue.PreConsumed = amount
		returnValue.AmountTotal = sub.AmountTotal
		returnValue.AmountUsedBefore = usedBefore
		returnValue.AmountUsedAfter = sub.AmountUsed
		return returnValue, nil
	}
	return nil, fmt.Errorf("subscription quota insufficient, need=%d", amount)
}

// RefundSubscriptionPreConsume is idempotent and refunds pre-consumed subscription quota by requestId.
func RefundSubscriptionPreConsume(requestId string) error {
	if strings.TrimSpace(requestId) == "" {
		return errors.New("requestId is empty")
	}
	return DB.Transaction(func(tx *gorm.DB) error {
		return refundSubscriptionPreConsumeTx(tx, requestId)
	})
}

func refundSubscriptionPreConsumeTx(tx *gorm.DB, requestId string) error {
	if strings.TrimSpace(requestId) == "" {
		return errors.New("requestId is empty")
	}
	var record SubscriptionPreConsumeRecord
	if err := lockForUpdate(tx).
		Where("request_id = ?", requestId).First(&record).Error; err != nil {
		return err
	}
	if record.Status == "refunded" {
		return nil
	}
	if record.PreConsumed <= 0 {
		record.Status = "refunded"
		return tx.Save(&record).Error
	}
	if err := postConsumeUserSubscriptionDeltaTx(tx, record.UserSubscriptionId, -record.PreConsumed); err != nil {
		return err
	}
	record.Status = "refunded"
	return tx.Save(&record).Error
}

// ResetDueSubscriptions resets subscriptions whose next_reset_time has passed.
func ResetDueSubscriptions(limit int) (int, error) {
	if limit <= 0 {
		limit = 200
	}
	now := GetDBTimestamp()
	var subs []UserSubscription
	if err := DB.Where("next_reset_time > 0 AND next_reset_time <= ? AND status = ?", now, "active").
		Order("next_reset_time asc, id asc").
		Limit(limit).
		Find(&subs).Error; err != nil {
		return 0, err
	}
	if len(subs) == 0 {
		return 0, nil
	}
	resetCount := 0
	for _, sub := range subs {
		subCopy := sub
		plan, planErr := getSubscriptionPlanByIdTx(nil, sub.PlanId)
		err := DB.Transaction(func(tx *gorm.DB) error {
			var locked UserSubscription
			if err := lockForUpdate(tx).
				Where("id = ? AND next_reset_time > 0 AND next_reset_time <= ?", subCopy.Id, now).
				First(&locked).Error; err != nil {
				return nil
			}
			if planErr != nil || plan == nil {
				if errors.Is(planErr, gorm.ErrRecordNotFound) {
					// Plan was deleted; clear stale next_reset_time so it stops
					// blocking the batch for active subscriptions.
					locked.NextResetTime = 0
					return tx.Save(&locked).Error
				}
				return nil
			}
			beforeNext := locked.NextResetTime
			if err := maybeResetUserSubscriptionWithPlanTx(tx, &locked, plan, now); err != nil {
				return err
			}
			if locked.NextResetTime != beforeNext {
				resetCount++
			}
			return nil
		})
		if err != nil {
			return resetCount, err
		}
	}
	return resetCount, nil
}

// CleanupSubscriptionPreConsumeRecords removes old idempotency records to keep table small.
func CleanupSubscriptionPreConsumeRecords(olderThanSeconds int64) (int64, error) {
	if olderThanSeconds <= 0 {
		olderThanSeconds = 7 * 24 * 3600
	}
	cutoff := GetDBTimestamp() - olderThanSeconds
	res := DB.Where("updated_at < ?", cutoff).Delete(&SubscriptionPreConsumeRecord{})
	return res.RowsAffected, res.Error
}

type SubscriptionPlanInfo struct {
	PlanId    int
	PlanTitle string
}

func GetSubscriptionPlanInfoByUserSubscriptionId(userSubscriptionId int) (*SubscriptionPlanInfo, error) {
	if userSubscriptionId <= 0 {
		return nil, errors.New("invalid userSubscriptionId")
	}
	cacheKey := fmt.Sprintf("sub:%d", userSubscriptionId)
	if cached, found, err := getSubscriptionPlanInfoCache().Get(cacheKey); err == nil && found {
		return &cached, nil
	}
	var sub UserSubscription
	if err := DB.Where("id = ?", userSubscriptionId).First(&sub).Error; err != nil {
		return nil, err
	}
	plan, err := getSubscriptionPlanByIdTx(nil, sub.PlanId)
	if err != nil {
		return nil, err
	}
	info := &SubscriptionPlanInfo{
		PlanId:    sub.PlanId,
		PlanTitle: plan.Title,
	}
	_ = getSubscriptionPlanInfoCache().SetWithTTL(cacheKey, *info, subscriptionPlanInfoCacheTTL())
	return info, nil
}

// SubscriptionSettleResult reports how a post-consumption delta was applied to
// a subscription: Applied is the delta persisted onto AmountUsed, and Overflow
// is any positive remainder beyond AmountTotal that could not fit in the plan.
type SubscriptionSettleResult struct {
	UserId              int
	Applied             int64
	Overflow            int64
	AllowWalletOverflow bool
	WalletDeducted      int // Debit in this transaction, which may be zero despite positive Overflow.
}

var (
	// ErrSettlementRolledBack marks a transaction failure whose rollback was
	// confirmed. Only errors in this class may be automatically retried.
	ErrSettlementRolledBack = errors.New("subscription settlement rolled back")
	// ErrSettlementOutcomeUncertain marks a failed Begin/Commit/Rollback where
	// persisted state is unknown. It must never be replayed automatically.
	ErrSettlementOutcomeUncertain = errors.New("subscription settlement outcome uncertain")
)

// IsRetryableSettlementError reports whether err is a confirmed rollback for
// a recognized transient database failure.
func IsRetryableSettlementError(err error) bool {
	if err == nil || !errors.Is(err, ErrSettlementRolledBack) || errors.Is(err, ErrSettlementOutcomeUncertain) {
		return false
	}
	var classified interface{ Retryable() bool }
	if errors.As(err, &classified) {
		return classified.Retryable()
	}
	var temporary interface{ Temporary() bool }
	if errors.As(err, &temporary) && temporary.Temporary() {
		return true
	}
	var timeout interface{ Timeout() bool }
	if errors.As(err, &timeout) && timeout.Timeout() {
		return true
	}
	if errors.Is(err, driver.ErrBadConn) {
		return true
	}
	var mysqlErr *mysql.MySQLError
	if errors.As(err, &mysqlErr) {
		switch mysqlErr.Number {
		case 1040, 1205, 1213:
			return true
		}
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case "40001", "40P01":
			return true
		}
	}
	var sqliteErr interface{ Code() int }
	if errors.As(err, &sqliteErr) {
		switch sqliteErr.Code() & 0xff {
		case 5, 6: // SQLITE_BUSY, SQLITE_LOCKED
			return true
		}
	}
	return false
}

// SettleUserSubscriptionDelta caps AmountUsed at AmountTotal and reports the
// overflow without charging the wallet. Pre-submission reservations still use
// PostConsumeUserSubscriptionDelta, which rejects overruns.
func SettleUserSubscriptionDelta(userSubscriptionId int, delta int64) (SubscriptionSettleResult, error) {
	return settleUserSubscriptionDelta(userSubscriptionId, 0, delta, false)
}

// SettleUserSubscriptionDeltaWithWallet commits the subscription adjustment and
// any permitted wallet overrun together so a failed debit can be retried safely.
func SettleUserSubscriptionDeltaWithWallet(userSubscriptionId, userId int, delta int64) (SubscriptionSettleResult, error) {
	return settleUserSubscriptionDelta(userSubscriptionId, userId, delta, true)
}

func settleUserSubscriptionDelta(userSubscriptionId, userId int, delta int64, chargeOverflow bool) (result SubscriptionSettleResult, err error) {
	if userSubscriptionId <= 0 {
		return SubscriptionSettleResult{}, errors.New("invalid userSubscriptionId")
	}
	if delta == 0 {
		return SubscriptionSettleResult{}, nil
	}
	ownerId := userId
	if ownerId <= 0 {
		var owner UserSubscription
		if err := DB.Select("user_id").Where("id = ?", userSubscriptionId).First(&owner).Error; err != nil {
			return SubscriptionSettleResult{}, err
		}
		ownerId = owner.UserId
	}

	tx := DB.Begin()
	if tx.Error != nil {
		return SubscriptionSettleResult{}, tx.Error
	}
	commitAttempted := false
	defer func() {
		if recovered := recover(); recovered != nil {
			if !commitAttempted && tx.Statement != nil && tx.Statement.ConnPool != nil {
				_ = tx.Rollback().Error
			}
			panic(recovered)
		}
	}()

	var userRow User
	err = lockForUpdate(tx).Unscoped().Select("id").Where("id = ?", ownerId).First(&userRow).Error
	if err == nil || errors.Is(err, gorm.ErrRecordNotFound) {
		result, err = settleUserSubscriptionDeltaTx(tx, userSubscriptionId, ownerId, delta, chargeOverflow)
	}
	if err != nil {
		rollbackErr := tx.Rollback().Error
		if rollbackErr != nil {
			return SubscriptionSettleResult{}, fmt.Errorf("%w: rollback failed: %v: %w", ErrSettlementOutcomeUncertain, rollbackErr, err)
		}
		return SubscriptionSettleResult{}, fmt.Errorf("%w: %w", ErrSettlementRolledBack, err)
	}
	commitAttempted = true
	if err := tx.Commit().Error; err != nil {
		return SubscriptionSettleResult{}, fmt.Errorf("%w: commit failed: %w", ErrSettlementOutcomeUncertain, err)
	}
	if result.WalletDeducted > 0 {
		if err := invalidateUserCache(result.UserId); err != nil {
			common.SysLog(common.LogText("failed to invalidate user quota cache after subscription overrun: %s", err.Error()))
		}
	}
	return result, nil
}

// The caller locks the user before any token and invalidates the user cache
// after commit if WalletDeducted is positive. Only the caller may classify retries.
func settleUserSubscriptionDeltaTx(tx *gorm.DB, userSubscriptionId, userId int, delta int64, chargeOverflow bool) (SubscriptionSettleResult, error) {
	if userSubscriptionId <= 0 || userId <= 0 {
		return SubscriptionSettleResult{}, gorm.ErrRecordNotFound
	}
	if delta == 0 {
		return SubscriptionSettleResult{}, nil
	}
	var result SubscriptionSettleResult
	var sub UserSubscription
	if err := lockForUpdate(tx).Where("id = ?", userSubscriptionId).First(&sub).Error; err != nil {
		return SubscriptionSettleResult{}, err
	}
	if sub.UserId != userId {
		return SubscriptionSettleResult{}, gorm.ErrRecordNotFound
	}
	result.UserId = sub.UserId
	result.AllowWalletOverflow = sub.AllowWalletOverflow
	switch {
	case delta < 0:
		newUsed := max(sub.AmountUsed+delta, 0)
		result.Applied = newUsed - sub.AmountUsed
		sub.AmountUsed = newUsed
	case sub.AmountTotal > 0 && sub.AmountUsed > sub.AmountTotal-delta:
		result.Applied = max(sub.AmountTotal-sub.AmountUsed, 0)
		result.Overflow = delta - result.Applied
		sub.AmountUsed = sub.AmountTotal
	default:
		if sub.AmountUsed > math.MaxInt64-delta {
			return SubscriptionSettleResult{}, errors.New("subscription usage overflow")
		}
		result.Applied = delta
		sub.AmountUsed += delta
	}
	if err := tx.Save(&sub).Error; err != nil {
		return SubscriptionSettleResult{}, err
	}
	if !chargeOverflow || result.Overflow <= 0 || !sub.AllowWalletOverflow {
		return result, nil
	}
	allowed, err := userActiveSubscriptionsAllowWalletOverflowTx(tx, sub.UserId)
	if err != nil {
		return SubscriptionSettleResult{}, err
	}
	if !allowed {
		return result, nil
	}

	quota := common.QuotaFromDecimal(decimal.NewFromInt(result.Overflow))
	if quota <= 0 {
		return result, nil
	}
	// Usage has already occurred, so wallet balance may go into arrears.
	debit := tx.Unscoped().Model(&User{}).Where("id = ?", sub.UserId).Update("quota", gorm.Expr("quota - ?", quota))
	if debit.Error != nil {
		return SubscriptionSettleResult{}, fmt.Errorf("charge subscription overflow to wallet: %w", debit.Error)
	}
	if debit.RowsAffected != 1 {
		return SubscriptionSettleResult{}, gorm.ErrRecordNotFound
	}
	result.WalletDeducted = quota
	return result, nil
}

// Update subscription used amount by delta (positive consume more, negative refund).
func PostConsumeUserSubscriptionDelta(userSubscriptionId int, delta int64) error {
	if userSubscriptionId <= 0 {
		return errors.New("invalid userSubscriptionId")
	}
	if delta == 0 {
		return nil
	}
	return DB.Transaction(func(tx *gorm.DB) error {
		return postConsumeUserSubscriptionDeltaTx(tx, userSubscriptionId, delta)
	})
}

func postConsumeUserSubscriptionDeltaTx(tx *gorm.DB, userSubscriptionId int, delta int64) error {
	var sub UserSubscription
	if err := lockForUpdate(tx).
		Where("id = ?", userSubscriptionId).
		First(&sub).Error; err != nil {
		return err
	}
	return applySubscriptionDeltaTx(tx, &sub, delta)
}

// Additional reservations require an active subscription belonging to the locked user.
func postConsumeUserSubscriptionDeltaStrictTx(tx *gorm.DB, userSubscriptionId, userId int, delta int64) error {
	if userSubscriptionId <= 0 || userId <= 0 || delta <= 0 {
		return errors.New("invalid subscription reservation")
	}
	var sub UserSubscription
	if err := lockForUpdate(tx).Where("id = ? AND user_id = ? AND status = ? AND end_time > ?", userSubscriptionId, userId, "active", getDBTimestampTx(tx)).First(&sub).Error; err != nil {
		return err
	}
	return applySubscriptionDeltaTx(tx, &sub, delta)
}

func applySubscriptionDeltaTx(tx *gorm.DB, sub *UserSubscription, delta int64) error {
	if delta > 0 && sub.AmountUsed > math.MaxInt64-delta {
		return errors.New("subscription usage overflow")
	}
	newUsed := max(sub.AmountUsed+delta, 0)
	if sub.AmountTotal > 0 && newUsed > sub.AmountTotal {
		return fmt.Errorf("subscription used exceeds total, used=%d total=%d", newUsed, sub.AmountTotal)
	}
	sub.AmountUsed = newUsed
	return tx.Save(sub).Error
}
