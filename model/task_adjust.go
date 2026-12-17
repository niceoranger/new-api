package model

import (
	"errors"
	"fmt"
	"strconv"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

// AdjustTaskQuota commits the task marker, balances, usage, ledger and fallback
// together. Only the worker that moved the marker publishes the detailed log.
func AdjustTaskQuota(task *Task, actual int, params RecordTaskBillingLogParams) error {
	if task.ID <= 0 || task.UserId <= 0 || task.PrivateData.TokenId < 0 || task.Quota < 0 || task.Quota > common.MaxQuota || actual < 0 || actual > common.MaxQuota {
		return errors.New("invalid task quota adjustment")
	}
	delta := int64(actual - task.Quota)
	if delta == 0 {
		return nil
	}
	kind := "settle"
	if actual == 0 {
		kind = "refund"
	}
	// Public task IDs need not be unique. Use the persisted primary key.
	requestID := strconv.FormatInt(task.ID, 10)
	params.EventID = "@task:" + requestID + ":" + kind
	params.UserId, params.TokenId, params.ChannelId = task.UserId, task.PrivateData.TokenId, task.ChannelId
	params.LogType, params.Quota = LogTypeConsume, actual-task.Quota
	if delta < 0 {
		params.LogType, params.Quota = LogTypeRefund, task.Quota-actual
	}
	var err error
	for range 3 {
		a := taskAdjustment{task: task, actual: actual, kind: kind, requestID: requestID, params: params}
		err = a.commit()
		if IsRetryableSettlementError(err) {
			continue
		}
		return err
	}
	return err
}

type taskAdjustment struct {
	task            *Task
	actual          int
	kind, requestID string
	params          RecordTaskBillingLogParams
	applied         bool
	token           Token
}

func (a *taskAdjustment) commit() error {
	tx := DB.Begin()
	if tx.Error != nil {
		return tx.Error
	}
	defer func() {
		if v := recover(); v != nil {
			tx.Rollback()
			panic(v)
		}
	}()
	if err := a.post(tx); err != nil {
		if rb := tx.Rollback().Error; rb != nil {
			return fmt.Errorf("%w: rollback failed: %v: %w", ErrSettlementOutcomeUncertain, rb, err)
		}
		return fmt.Errorf("%w: %w", ErrSettlementRolledBack, err)
	}
	err := tx.Commit().Error
	if a.applied {
		// Evict even if the commit acknowledgement was lost.
		invalidateWalletBalance(a.task.UserId)
		if a.token.Key != "" {
			invalidateTokenBalance(a.token.Key)
		}
	}
	if err != nil {
		return fmt.Errorf("%w: commit failed: %w", ErrSettlementOutcomeUncertain, err)
	}
	a.task.Quota = a.actual
	if a.applied {
		RecordTaskBillingLog(a.params)
	}
	return nil
}

func (a *taskAdjustment) post(tx *gorm.DB) error {
	task, actual, params, token := a.task, a.actual, a.params, &a.token
	delta := int64(actual - task.Quota)
	// Write first so SQLite also serializes competing workers before reading.
	claim := tx.Model(&Task{}).Where("id = ? AND user_id = ? AND quota = ?", task.ID, task.UserId, task.Quota).Update("quota", actual)
	if claim.Error != nil {
		return claim.Error
	}
	var persisted Task
	if err := lockForUpdate(tx).Select("task_id", "channel_id", "quota", "private_data").Where("user_id = ?", task.UserId).First(&persisted, task.ID).Error; err != nil {
		return err
	}
	pd := persisted.PrivateData
	if persisted.Quota != actual || persisted.TaskID != task.TaskID || persisted.ChannelId != task.ChannelId || pd.BillingEventID != task.PrivateData.BillingEventID || pd.TokenId != params.TokenId || pd.SubscriptionId != task.PrivateData.SubscriptionId || pd.BillingSource != task.PrivateData.BillingSource {
		return errors.New("stale task billing state")
	}
	if claim.RowsAffected == 0 {
		return nil // replay of the committed target
	}
	a.applied = true
	var user User
	if err := lockForUpdate(tx).Unscoped().Select("id", "username", "quota", "used_quota").First(&user, task.UserId).Error; err != nil {
		return err
	}
	target := int64(actual)
	event := BillingEvent{NodeID: "@task", RequestID: a.requestID, Kind: a.kind, UserID: user.Id, TokenID: pd.TokenId, HeldQuota: int64(task.Quota), ActualQuota: &target, CreatedAt: common.GetTimestamp()}
	if pd.Execution != nil {
		event.RelayRequestID = pd.Execution.RequestID
	}
	funds, err := a.chargedFunds(tx, pd)
	if err != nil {
		return err
	}
	if pd.TokenId > 0 {
		// A token deleted after submission still owns the original charge.
		if err := lockForUpdate(tx).Unscoped().Where("user_id = ?", user.Id).First(token, pd.TokenId).Error; err != nil {
			return err
		}
		remaining, err := dataNodeQuotaAfter(int64(token.RemainQuota), delta)
		if err != nil {
			return err
		}
		used, err := dataNodeQuotaAfter(int64(token.UsedQuota), -delta)
		if err != nil {
			return err
		}
		event.TokenDelta, event.TokenBalanceAfter = -delta, remaining
		if err := tx.Unscoped().Model(token).UpdateColumns(map[string]any{"remain_quota": remaining, "used_quota": used, "accessed_time": event.CreatedAt}).Error; err != nil {
			return err
		}
	}
	used, err := dataNodeQuotaAfter(int64(user.UsedQuota), -delta)
	if err != nil {
		return err
	}
	updates := map[string]any{"used_quota": used}
	switch pd.BillingSource {
	case "subscription":
		subDelta := delta
		if delta < 0 {
			// Remove waived units first, then reverse wallet overflow before
			// returning subscription units. Never refund another request's usage.
			refund := max(funds.subscription+funds.wallet-target, 0)
			event.DeltaQuota = min(refund, funds.wallet)
			subDelta = event.DeltaQuota - refund
		}
		result, err := settleUserSubscriptionDeltaTx(tx, pd.SubscriptionId, user.Id, subDelta, true)
		if err != nil {
			return err
		}
		event.SubscriptionID, event.SubscriptionDelta = pd.SubscriptionId, result.Applied
		event.DeltaQuota -= int64(result.WalletDeducted)
	case "", "wallet", "data_node":
		// A data node's task holds its quota in this same control plane
		// wallet, so the terminal adjustment applies here as well.
		event.DeltaQuota = -delta
	default:
		return fmt.Errorf("unknown task billing source %q", pd.BillingSource)
	}
	event.UserBalanceAfter, err = dataNodeQuotaAfter(int64(user.Quota), -event.DeltaQuota)
	if err != nil {
		return err
	}
	if event.DeltaQuota > 0 || pd.BillingSource != "subscription" {
		updates["quota"] = event.UserBalanceAfter
	}
	if err := tx.Unscoped().Model(&user).UpdateColumns(updates).Error; err != nil {
		return err
	}
	if err := recordDataNodeChannelUsage(tx, task.ChannelId, delta); err != nil {
		return err
	}
	if err := tx.Create(&event).Error; err != nil {
		return err
	}
	if ConsumeLogOutboxEnabled() && (params.LogType == LogTypeRefund || common.LogConsumeEnabled) {
		return EnqueuePendingConsumeLogTx(tx, params.EventID, &Log{
			UserId: user.Id, Username: user.Username, TokenId: pd.TokenId, TokenName: token.Name,
			CreatedAt: event.CreatedAt, Type: params.LogType, Quota: params.Quota,
			ChannelId: task.ChannelId, ModelName: params.ModelName, Group: params.Group,
			Content: params.Other.setContent(params.Content), Other: params.Other.JSONString(),
		})
	}
	return nil
}

// A subscription cap can leave part of the nominal task quota uncharged.
// Replay signed ledger deltas to recover the amounts actually paid.
type taskFunds struct{ subscription, wallet int64 }

func (a *taskAdjustment) chargedFunds(tx *gorm.DB, pd TaskPrivateData) (taskFunds, error) {
	var funds taskFunds
	var history []BillingEvent
	if err := tx.Where("node_id = ? AND request_id = ?", "@task", a.requestID).Find(&history).Error; err != nil {
		return funds, err
	}
	initial := int64(a.task.Quota)
	for _, e := range history {
		if a.actual != 0 || e.Kind != "settle" || e.UserID != a.task.UserId || e.TokenID != pd.TokenId || e.SubscriptionID != pd.SubscriptionId || e.ActualQuota == nil || *e.ActualQuota != initial || e.HeldQuota < 0 || e.HeldQuota > common.MaxQuota {
			return funds, errors.New("stale or closed task settlement")
		}
		initial = e.HeldQuota
	}
	if pd.BillingEventID != "" {
		var local []BillingEvent
		if err := tx.Where("node_id = ? AND request_id = ?", "@local", pd.BillingEventID).Order("id").Find(&local).Error; err != nil {
			return funds, err
		}
		if len(local) < 2 || local[0].Kind != "reserve" {
			return funds, errors.New("task reservation is missing")
		}
		last := local[len(local)-1]
		if last.Kind != "settle" || last.ActualQuota == nil || *last.ActualQuota != initial {
			return funds, errors.New("task submission has not settled at the expected quota")
		}
		for _, e := range local {
			if e.RequestID != pd.BillingEventID || e.UserID != a.task.UserId || e.TokenID != pd.TokenId || e.SubscriptionID != pd.SubscriptionId || e.Kind == "release" {
				return funds, errors.New("task reservation identity mismatch")
			}
			if err := funds.apply(e); err != nil {
				return funds, err
			}
		}
	} else if pd.BillingSource == "subscription" {
		funds.subscription = initial // pre-ledger task
	} else {
		funds.wallet = initial
	}
	for _, e := range history {
		if err := funds.apply(e); err != nil {
			return funds, err
		}
	}
	if funds.wallet+funds.subscription > int64(a.task.Quota) || (pd.BillingSource != "subscription" && funds.wallet != int64(a.task.Quota)) {
		return funds, errors.New("inconsistent task funding totals")
	}
	return funds, nil
}

func (f *taskFunds) apply(e BillingEvent) error {
	f.wallet -= e.DeltaQuota
	f.subscription += e.SubscriptionDelta
	if f.wallet < 0 || f.wallet > common.MaxQuota || f.subscription < 0 || f.subscription > common.MaxQuota {
		return errors.New("invalid task funding balance")
	}
	return nil
}
