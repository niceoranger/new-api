package billingexpr

import (
	"fmt"
	"math"

	"github.com/QuantumNous/new-api/common"
	"github.com/shopspring/decimal"
)

// QuotaBeforeGroup converts expression output to the unrounded model charge.
// Keep the base stable for retries: dividing 7940 by 1M in binary floating
// point before multiplying by 500K and 0.15 would round 595.5 down to 595.
func (s *BillingSnapshot) QuotaBeforeGroup(cost float64) float64 {
	if s.TaskUsageBilling {
		return cost * s.QuotaPerUnit
	}
	if (len(s.ChannelRatios) > 0 || s.ChannelRatio > 0) && isFinite(cost) && isFinite(s.QuotaPerUnit) {
		return decimal.NewFromFloat(cost).Shift(-6).Mul(decimal.NewFromFloat(s.QuotaPerUnit)).InexactFloat64()
	}
	return cost / 1_000_000 * s.QuotaPerUnit
}

func isFinite(value float64) bool {
	return !math.IsInf(value, 0) && !math.IsNaN(value)
}

// ModelQuota applies only the selected route's rates. Leave invalid values
// for the strict/clamping quota helpers instead of converting them to Decimal.
func (s *BillingSnapshot) ModelQuota(base float64) float64 {
	if s.ChannelRatio > 0 && s.ChannelRatio < 1 && isFinite(base) && isFinite(s.GroupRatio) {
		return decimal.NewFromFloat(base).Mul(decimal.NewFromFloat(s.GroupRatio)).Mul(decimal.NewFromFloat(s.ChannelRatio)).InexactFloat64()
	}
	return base * s.GroupRatio
}

// SelectRoute always starts from the unrounded base, never a prior attempt.
func (s *BillingSnapshot) SelectRoute(groupRatio float64, channelID int) error {
	s.GroupRatio = groupRatio
	s.ChannelRatio = s.ChannelRatios[channelID]
	quota, err := QuotaRoundStrict(s.ModelQuota(s.EstimatedQuotaBeforeGroup))
	if err != nil {
		return err
	}
	s.EstimatedQuotaAfterGroup = quota
	return nil
}

// ComputeTieredQuota runs the Expr from a frozen BillingSnapshot against
// actual token counts and returns the settlement result.
func ComputeTieredQuota(snap *BillingSnapshot, params TokenParams) (TieredResult, error) {
	return ComputeTieredQuotaWithRequest(snap, params, RequestInput{})
}

func ComputeTieredQuotaWithRequest(snap *BillingSnapshot, params TokenParams, request RequestInput) (TieredResult, error) {
	if snap.TaskUsageBilling && UsesFixedPricingByHash(snap.ExprString, snap.ExprHash) {
		return TieredResult{}, fmt.Errorf("fixed pricing is not supported for task usage expressions")
	}
	cost, trace, err := RunExprByHashWithRequest(snap.ExprString, snap.ExprHash, params, request)
	if err != nil {
		return TieredResult{}, err
	}

	quotaBeforeGroup := snap.QuotaBeforeGroup(cost)
	afterGroup, clamp := common.QuotaRoundChecked(snap.ModelQuota(quotaBeforeGroup))
	crossed := trace.MatchedTier != snap.EstimatedTier

	result := TieredResult{
		ImageCount:             trace.ImageCount,
		BillingUnit:            trace.BillingUnit,
		FixedPrice:             trace.FixedPrice,
		ActualQuotaBeforeGroup: quotaBeforeGroup,
		ActualQuotaAfterGroup:  afterGroup,
		MatchedTier:            trace.MatchedTier,
		RequestRules:           trace.RequestRules,
		CrossedTier:            crossed,
		Clamp:                  clamp,
	}
	if trace.BillingUnit == BillingUnitToken && UsedVarsByHash(snap.ExprString, snap.ExprHash)["img_cr"] {
		result.BillingTokens = &params
	}
	return result, nil
}
