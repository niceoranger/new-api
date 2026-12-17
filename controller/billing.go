package controller

import (
	"net/http"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
)

func GetSubscription(c *gin.Context) {
	var remainQuota int
	var usedQuota int
	var err error
	var token *model.Token
	var expiredTime int64
	var unlimited bool
	displayType := operation_setting.GetQuotaDisplayType()
	quotaPerUnit := common.QuotaPerUnit
	usdExchangeRate := operation_setting.USDExchangeRate
	if common.IsDataNode {
		summary, summaryErr := service.FetchRemoteBillingSummary(c)
		if summaryErr != nil {
			common.SysError(common.LogText("data node billing subscription query failed: %v", summaryErr))
			c.JSON(http.StatusServiceUnavailable, gin.H{
				"error": types.OpenAIError{
					Message: "Billing service is temporarily unavailable",
					Type:    "upstream_error",
				},
			})
			return
		}
		remainQuota = summary.RemainQuota
		usedQuota = summary.UsedQuota
		expiredTime = summary.ExpiredTime
		unlimited = summary.UnlimitedQuota
		if summary.QuotaDisplayType != "" {
			displayType = summary.QuotaDisplayType
		}
		if summary.QuotaPerUnit > 0 {
			quotaPerUnit = summary.QuotaPerUnit
		}
		if summary.USDExchangeRate > 0 {
			usdExchangeRate = summary.USDExchangeRate
		}
	} else if common.DisplayTokenStatEnabled {
		tokenId := c.GetInt("token_id")
		token, err = model.GetTokenById(tokenId)
		expiredTime = token.ExpiredTime
		remainQuota = token.RemainQuota
		usedQuota = token.UsedQuota
		unlimited = token.UnlimitedQuota
	} else {
		userId := c.GetInt("id")
		remainQuota, err = model.GetUserQuota(userId, false)
		usedQuota, err = model.GetUserUsedQuota(userId)
	}
	if expiredTime <= 0 {
		expiredTime = 0
	}
	if err != nil {
		openAIError := types.OpenAIError{
			Message: err.Error(),
			Type:    "upstream_error",
		}
		c.JSON(200, gin.H{
			"error": openAIError,
		})
		return
	}
	quota := remainQuota + usedQuota
	amount := float64(quota)
	// OpenAI 兼容接口中的 *_USD 字段含义保持“额度单位”对应值：
	// 我们将其解释为以“站点展示类型”为准：
	// - USD: 直接除以 QuotaPerUnit
	// - CNY: 先转 USD 再乘汇率
	// - TOKENS: 直接使用 tokens 数量
	switch displayType {
	case operation_setting.QuotaDisplayTypeCNY:
		amount = amount / quotaPerUnit * usdExchangeRate
	case operation_setting.QuotaDisplayTypeTokens:
		// amount 保持 tokens 数值
	default:
		amount = amount / quotaPerUnit
	}
	if unlimited {
		amount = 100000000
	}
	subscription := OpenAISubscriptionResponse{
		Object:             "billing_subscription",
		HasPaymentMethod:   true,
		SoftLimitUSD:       amount,
		HardLimitUSD:       amount,
		SystemHardLimitUSD: amount,
		AccessUntil:        expiredTime,
	}
	c.JSON(200, subscription)
	return
}

func GetUsage(c *gin.Context) {
	var quota int
	var err error
	var token *model.Token
	displayType := operation_setting.GetQuotaDisplayType()
	quotaPerUnit := common.QuotaPerUnit
	usdExchangeRate := operation_setting.USDExchangeRate
	if common.IsDataNode {
		summary, summaryErr := service.FetchRemoteBillingSummary(c)
		if summaryErr != nil {
			common.SysError(common.LogText("data node billing usage query failed: %v", summaryErr))
			c.JSON(http.StatusServiceUnavailable, gin.H{
				"error": types.OpenAIError{
					Message: "Billing service is temporarily unavailable",
					Type:    "upstream_error",
				},
			})
			return
		}
		quota = summary.UsedQuota
		if summary.QuotaDisplayType != "" {
			displayType = summary.QuotaDisplayType
		}
		if summary.QuotaPerUnit > 0 {
			quotaPerUnit = summary.QuotaPerUnit
		}
		if summary.USDExchangeRate > 0 {
			usdExchangeRate = summary.USDExchangeRate
		}
	} else if common.DisplayTokenStatEnabled {
		tokenId := c.GetInt("token_id")
		token, err = model.GetTokenById(tokenId)
		quota = token.UsedQuota
	} else {
		userId := c.GetInt("id")
		quota, err = model.GetUserUsedQuota(userId)
	}
	if err != nil {
		openAIError := types.OpenAIError{
			Message: err.Error(),
			Type:    "new_api_error",
		}
		c.JSON(200, gin.H{
			"error": openAIError,
		})
		return
	}
	amount := float64(quota)
	switch displayType {
	case operation_setting.QuotaDisplayTypeCNY:
		amount = amount / quotaPerUnit * usdExchangeRate
	case operation_setting.QuotaDisplayTypeTokens:
		// tokens 保持原值
	default:
		amount = amount / quotaPerUnit
	}
	usage := OpenAIUsageResponse{
		Object:     "list",
		TotalUsage: amount * 100,
	}
	c.JSON(200, usage)
	return
}
