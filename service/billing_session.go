package service

import (
	"errors"
	"fmt"
	"math"
	"net/http"
	"strings"
	"sync"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/nodebilling"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/setting/operation_setting"

	"github.com/gin-gonic/gin"
)

// ---------------------------------------------------------------------------
// BillingSession — 统一计费会话
// ---------------------------------------------------------------------------

// BillingSession 封装单次请求的预扣费/结算/退款生命周期。
// 实现 relaycommon.BillingSettler 接口。
// 钱包、令牌和订阅的每次变动都由 model.LocalBilling 在一个数据库事务里提交。
type BillingSession struct {
	ledger    model.LocalBilling
	relayInfo *relaycommon.RelayInfo
	// subscription 在请求改由订阅计费时非空。
	subscription      *SubscriptionFunding
	lang              string // 请求声明的语言，为空表示未声明
	preConsumedQuota  int    // 实际预扣额度（信任用户可能为 0）
	extraReserved     int    // 发送前补充预扣的额度
	trusted           bool   // 是否命中信任额度旁路
	actual            int    // 已提交结算的实际额度
	settled           bool   // Settle 已提交
	refunded          bool   // Refund 已提交
	settlementUnknown bool   // 提交结果不明，禁止重放或退款
	settlementErr     error  // 提交结果不明时锁存的错误
	mu                sync.Mutex
}

// SubscriptionFunding 是本次请求所用订阅的视图，首次预扣选定订阅后填充，
// 供 RelayInfo 和日志使用。额度变动本身记在账本里。
type SubscriptionFunding struct {
	subscriptionId  int
	preConsumed     int64 // 首次预扣占用的订阅额度
	AmountTotal     int64
	AmountUsedAfter int64
	PlanId          int
	PlanTitle       string
}

// Settle 根据实际消耗额度进行结算。资金、令牌和流水在同一事务中提交，
// 失败即全部回滚；提交结果不明时锁存错误，不重放也不退款。
func (s *BillingSession) Settle(actualQuota int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.settlementUnknown {
		return s.settlementErr
	}
	if s.refunded || (s.settled && actualQuota != s.actual) {
		return errors.New("conflicting billing outcome")
	}
	if s.settled {
		return nil
	}
	info := s.relayInfo
	res, err := s.ledger.Close(actualQuota, false, &model.Log{
		ModelName: info.GetBillingModelName(), ChannelId: info.GetChannelID(), RequestId: info.RequestId, Group: info.UsingGroup,
	})
	if err != nil {
		return s.rememberFailure(err)
	}
	info.BillingEventID = s.ledger.ID
	info.SubscriptionPostDelta += res.Settlement.Applied
	info.SubscriptionWalletDeducted += res.Settlement.WalletDeducted
	s.actual, s.settled = actualQuota, true
	return nil
}

// rememberFailure 记下结果不明的提交，之后同一会话的任何操作都返回该错误。
func (s *BillingSession) rememberFailure(err error) error {
	if errors.Is(err, model.ErrSettlementOutcomeUncertain) {
		s.settlementUnknown = true
		s.settlementErr = err
		common.SysError(common.LogText("local billing outcome uncertain: event=%s error=%v", s.ledger.ID, err))
	}
	return err
}

// Refund 释放全部预扣费。释放与流水在同一事务中同步提交，请求返回前
// 退款已经落库；提交失败时保留预扣状态，由账本对账发现。
func (s *BillingSession) Refund(c *gin.Context) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.needsRefundLocked() {
		return
	}
	logger.LogInfo(c, common.LogText("user %d request failed, refunding the pre-consumed quota (token_quota=%s, funding=%s)",
		s.relayInfo.UserId, logger.FormatQuota(s.preConsumedQuota), s.source()))
	if _, err := s.ledger.Close(0, true, nil); err != nil {
		s.rememberFailure(err)
		logger.LogError(c, common.LogText("error refunding the pre-consumed quota (event=%s): %v", s.ledger.ID, err))
		return
	}
	s.refunded = true
}

// NeedsRefund 返回是否存在需要退还的预扣状态。
func (s *BillingSession) NeedsRefund() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.needsRefundLocked()
}

func (s *BillingSession) needsRefundLocked() bool {
	if s.settled || s.refunded || s.settlementUnknown {
		// 已结算，或结果不明时，都不能再释放预扣。
		return false
	}
	// 信任旁路和免费模型的预扣额为 0，没有占用任何额度。
	return s.ledger.ID != "" && s.ledger.Held != 0
}

// EventID 是本次请求在账本中的事件标识，任务入库时保存，供后续结算和退款核对。
func (s *BillingSession) EventID() string { return s.ledger.ID }

// GetPreConsumedQuota 返回实际预扣的额度。
func (s *BillingSession) GetPreConsumedQuota() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.preConsumedQuota
}

// fundingChargedQuotaAfterFailure returns the funding amount confirmed charged
// when Settle returns an error. An uncertain commit has only the pre-consume
// confirmed, exactly like a confirmed rollback.
func (s *BillingSession) fundingChargedQuotaAfterFailure(requestedQuota int) (int, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.settled {
		return s.actual, true
	}
	return s.preConsumedQuota, false
}

func (s *BillingSession) Reserve(targetQuota int) error {
	return s.reserve(targetQuota, false)
}

// ReserveBeforeSubmit 在发起上游请求前补扣，钱包余额必须覆盖差额。
func (s *BillingSession) ReserveBeforeSubmit(targetQuota int) error {
	return s.reserve(targetQuota, true)
}

func (s *BillingSession) reserve(targetQuota int, requireAvailableQuota bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.relayInfo != nil {
		_, imageRequest := s.relayInfo.Request.(*dto.ImageRequest)
		requireAvailableQuota = requireAvailableQuota || imageRequest || s.relayInfo.ImageRequestCount > 0
	}
	if s.settlementUnknown {
		return s.settlementErr
	}
	if targetQuota < 0 || targetQuota > common.MaxQuota {
		return errors.New("invalid reservation quota")
	}
	if s.settled || s.refunded || s.trusted && !requireAvailableQuota || targetQuota <= s.preConsumedQuota {
		return nil
	}
	if _, err := s.ledger.Reserve(targetQuota, false, requireAvailableQuota, 0); err != nil {
		return s.reserveError(nil, s.rememberFailure(err), 0, false)
	}
	s.extraReserved += targetQuota - s.preConsumedQuota
	s.preConsumedQuota = targetQuota
	s.trusted = false
	s.syncRelayInfo()
	return nil
}

// reserveError 把预扣被拒的原因转成接口错误。首次预扣给出翻译后的说明；
// 补充预扣保留原始原因，与调用方随请求记录的诊断保持一致。
func (s *BillingSession) reserveError(c *gin.Context, err error, required int, initial bool) *types.NewAPIError {
	var code types.ErrorCode
	var message error
	switch {
	case errors.Is(err, model.ErrSettlementOutcomeUncertain):
		// 结果不明的原因要原样交给运维，不能包装成额度不足。
		return types.NewError(err, types.ErrorCodeUpdateDataError, types.ErrOptionWithSkipRetry())
	case errors.Is(err, model.ErrLocalTokenInsufficient):
		// 原因里带有令牌剩余额度，直接返回。
		code, message = types.ErrorCodePreConsumeTokenQuotaFailed, err
	case errors.Is(err, model.ErrLocalWalletInsufficient):
		code, message = types.ErrorCodeInsufficientUserQuota, err
		if initial {
			remaining := logger.FormatQuota(s.relayInfo.UserQuota)
			key, args := i18n.MsgQuotaPreConsumeInsufficient, map[string]any{"Remaining": remaining, "Required": logger.FormatQuota(required)}
			if s.relayInfo.UserQuota <= 0 {
				key, args = i18n.MsgQuotaUserInsufficient, map[string]any{"Remaining": remaining}
			}
			message = errors.New(i18n.T(c, key, args))
		}
	case strings.Contains(err.Error(), "no active subscription"),
		strings.Contains(err.Error(), "subscription quota insufficient"),
		strings.Contains(err.Error(), "subscription used exceeds total"):
		code = types.ErrorCodeInsufficientUserQuota
		message = errors.New(i18n.T(c, i18n.MsgQuotaSubscriptionInsufficient, map[string]any{"Error": err.Error()}))
	default:
		return types.NewError(err, types.ErrorCodeUpdateDataError, types.ErrOptionWithSkipRetry())
	}
	return types.NewErrorWithStatusCode(message, code, http.StatusForbidden, types.ErrOptionWithSkipRetry(), types.ErrOptionWithNoRecordErrorLog())
}

// preConsume 执行首次预扣。信任额度旁路和余额校验都在持有用户行的事务内
// 决定，缓存中的余额只用于提前排除不可能命中信任的请求。
func (s *BillingSession) preConsume(c *gin.Context, quota int) *types.NewAPIError {
	info := s.relayInfo
	s.ledger = model.LocalBilling{
		ID: nodebilling.NewRequestID(), RelayID: info.RequestId, UserID: info.UserId,
		TokenID: info.TokenId, Subscription: s.subscription != nil,
	}
	if info.IsPlayground {
		s.ledger.TokenID = 0
	} else if info.TokenId == 0 && !info.TokenUnlimited && quota > 0 {
		return s.reserveError(c, model.ErrLocalTokenInsufficient, quota, true)
	}
	threshold := operation_setting.GetQuotaSetting().TrustQuotaUSD * common.QuotaPerUnit
	if info.ForcePreConsume || math.IsNaN(threshold) || math.IsInf(threshold, 0) ||
		(!info.TokenUnlimited && float64(c.GetInt("token_quota")) <= threshold) {
		threshold = 0
	}
	res, err := s.ledger.Reserve(quota, true, true, threshold)
	if !s.ledger.Subscription {
		info.UserQuota = res.Balance
	}
	if err != nil {
		return s.reserveError(c, s.rememberFailure(err), quota, true)
	}
	if sub := s.subscription; sub != nil {
		sub.subscriptionId = res.Pre.UserSubscriptionId
		sub.preConsumed = res.Pre.PreConsumed
		sub.AmountTotal = res.Pre.AmountTotal
		sub.AmountUsedAfter = res.Pre.AmountUsedAfter
		if plan, err := model.GetSubscriptionPlanInfoByUserSubscriptionId(sub.subscriptionId); err == nil && plan != nil {
			sub.PlanId = plan.PlanId
			sub.PlanTitle = plan.PlanTitle
		}
	}
	s.trusted = res.Trusted
	s.preConsumedQuota = s.ledger.Held
	s.syncRelayInfo()
	return nil
}

// source 返回本次请求的资金来源名称。
func (s *BillingSession) source() string {
	if s.subscription != nil {
		return BillingSourceSubscription
	}
	return BillingSourceWallet
}

// syncRelayInfo 将 BillingSession 的状态同步到 RelayInfo 的兼容字段上。
func (s *BillingSession) syncRelayInfo() {
	info := s.relayInfo
	info.FinalPreConsumedQuota = s.preConsumedQuota
	info.BillingSource = s.source()

	if sub := s.subscription; sub != nil {
		info.SubscriptionId = sub.subscriptionId
		info.SubscriptionPreConsumed = sub.preConsumed + int64(s.extraReserved)
		info.SubscriptionPostDelta = 0
		info.SubscriptionWalletDeducted = 0
		info.SubscriptionAmountTotal = sub.AmountTotal
		info.SubscriptionAmountUsedAfterPreConsume = sub.AmountUsedAfter + int64(s.extraReserved)
		info.SubscriptionPlanId = sub.PlanId
		info.SubscriptionPlanTitle = sub.PlanTitle
	} else {
		info.SubscriptionId = 0
		info.SubscriptionPreConsumed = 0
	}
}

// ---------------------------------------------------------------------------
// NewBillingSession 工厂 — 根据计费偏好创建会话并处理回退
// ---------------------------------------------------------------------------

// NewBillingSession 根据用户计费偏好创建 BillingSession，处理 subscription_first / wallet_first 的回退。
func NewBillingSession(c *gin.Context, relayInfo *relaycommon.RelayInfo, preConsumedQuota int) (*BillingSession, *types.NewAPIError) {
	if relayInfo == nil {
		return nil, types.NewError(fmt.Errorf("relayInfo is nil"), types.ErrorCodeInvalidRequest, types.ErrOptionWithSkipRetry())
	}
	if preConsumedQuota < 0 || preConsumedQuota > common.MaxQuota {
		return nil, types.NewError(errors.New("invalid reservation quota"), types.ErrorCodeInvalidRequest, types.ErrOptionWithSkipRetry())
	}
	pref := common.NormalizeBillingPreference(relayInfo.UserSetting.BillingPreference)

	// 余额是否足够由预扣事务在锁定用户行后判定。
	tryWallet := func() (*BillingSession, *types.NewAPIError) {
		session := &BillingSession{relayInfo: relayInfo, lang: i18n.StatedLang(c)}
		if apiErr := session.preConsume(c, preConsumedQuota); apiErr != nil {
			return nil, apiErr
		}
		return session, nil
	}

	trySubscription := func() (*BillingSession, *types.NewAPIError) {
		// 订阅预扣至少占用 1 个额度，才能创建预扣记录并锁定订阅。
		subConsume := preConsumedQuota
		if subConsume <= 0 {
			subConsume = 1
		}
		session := &BillingSession{
			relayInfo:    relayInfo,
			lang:         i18n.StatedLang(c),
			subscription: &SubscriptionFunding{},
		}
		// 必须传 subConsume 而非 preConsumedQuota，保证预扣额度与
		// FinalPreConsumedQuota 一致，避免订阅多扣费。
		if apiErr := session.preConsume(c, subConsume); apiErr != nil {
			return nil, apiErr
		}
		return session, nil
	}

	if pref == "wallet_only" || pref == "wallet_first" {
		allowOverflow, overflowErr := model.UserActiveSubscriptionsAllowWalletOverflow(relayInfo.UserId)
		if overflowErr != nil {
			return nil, types.NewError(overflowErr, types.ErrorCodeQueryDataError, types.ErrOptionWithSkipRetry())
		}
		if !allowOverflow {
			// Active strict subscription disallows spending wallet balance under
			// its upgraded privileges; force subscription billing instead.
			return trySubscription()
		}
	}

	switch pref {
	case "subscription_only":
		return trySubscription()
	case "wallet_only":
		return tryWallet()
	case "wallet_first":
		session, err := tryWallet()
		if err != nil {
			if err.GetErrorCode() == types.ErrorCodeInsufficientUserQuota {
				return trySubscription()
			}
			return nil, err
		}
		return session, nil
	case "subscription_first":
		fallthrough
	default:
		hasSub, subCheckErr := model.HasActiveUserSubscription(relayInfo.UserId)
		if subCheckErr != nil {
			return nil, types.NewError(subCheckErr, types.ErrorCodeQueryDataError, types.ErrOptionWithSkipRetry())
		}
		if !hasSub {
			return tryWallet()
		}
		session, apiErr := trySubscription()
		if apiErr != nil {
			if apiErr.GetErrorCode() == types.ErrorCodeInsufficientUserQuota {
				// 仅当用户的活跃订阅允许钱包回退时才回退到钱包，否则返回订阅额度不足错误
				allowOverflow, overflowErr := model.UserActiveSubscriptionsAllowWalletOverflow(relayInfo.UserId)
				if overflowErr != nil {
					return nil, types.NewError(overflowErr, types.ErrorCodeQueryDataError, types.ErrOptionWithSkipRetry())
				}
				if allowOverflow {
					return tryWallet()
				}
				return nil, apiErr
			}
			return nil, apiErr
		}
		return session, nil
	}
}
