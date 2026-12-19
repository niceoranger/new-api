package service

import (
	"net/http"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/nodebilling"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/setting/operation_setting"

	"github.com/bytedance/gopkg/util/gopool"
	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
)

// RelayResponseStarted excludes the WebSocket handshake and SSE comments sent
// while waiting for an upstream. Neither delivers the result of an attempt.
func RelayResponseStarted(c *gin.Context) bool {
	if c == nil || c.Writer == nil || !c.Writer.Written() {
		return false
	}
	size := c.Writer.Size()
	if size == 0 && c.Request != nil && websocket.IsWebSocketUpgrade(c.Request) {
		return common.GetContextKeyBool(c, constant.ContextKeyWebSocketResponseWritten)
	}
	if count, ok := common.GetContextKeyType[*atomic.Int64](c, constant.ContextKeyStreamPingBytes); ok && size > 0 {
		return int64(size) > count.Load()
	}
	return true
}

// DecideRelayRetry is the single retry decision for relay attempts. The reason
// is recorded in the request policy decision events of the log details.
func DecideRelayRetry(c *gin.Context, err *types.NewAPIError, retryTimes int) (decision PolicyDecision) {
	if err == nil {
		return PolicyDecision{Action: "stop", Reason: "request_completed", Source: "system"}
	}
	if limit, ok := err.Err.(*codexImageRejection); ok && c != nil {
		// Only an approved retry may rotate within this pool. Do not leak the
		// rejection's Retry-After onto a successful subsequent attempt.
		defer func() {
			if decision.Action == "retry" {
				c.Set(codexImageRetryChannel, common.GetContextKeyInt(c, constant.ContextKeyChannelId))
			} else if err.StatusCode == http.StatusTooManyRequests {
				setRetryAfter(c, limit.until)
			}
		}()
	}
	if RelayResponseStarted(c) {
		return PolicyDecision{Action: "stop", Reason: "response_already_written", Source: "system"}
	}
	if c != nil && c.Request != nil && c.Request.Context().Err() != nil {
		return PolicyDecision{Action: "stop", Reason: "client_disconnected", Source: "system"}
	}
	if ShouldSkipRetryAfterChannelAffinityFailure(c) {
		source := RequestPolicy(c).SessionModeSource
		if source == "" {
			source = "session_rule"
		}
		return PolicyDecision{Action: "stop", Reason: "strict_session", Source: source}
	}
	if GetChannelConstraints(c).SuppressesRetry() {
		return PolicyDecision{Action: "stop", Reason: "pinned_channel", Source: "channel_constraint"}
	}
	if types.IsChannelError(err) {
		return PolicyDecision{Action: "retry", Reason: "channel_error", Source: "system"}
	}
	if types.IsSkipRetryError(err) {
		return PolicyDecision{Action: "stop", Reason: "non_retryable_error", Source: "system"}
	}
	if retryTimes <= 0 {
		return PolicyDecision{Action: "stop", Reason: "attempt_budget_exhausted", Source: "global"}
	}
	code := err.StatusCode
	if code >= 200 && code < 300 {
		return PolicyDecision{Action: "stop", Reason: "system_retry_exclusion", Source: "system"}
	}
	if code < 100 || code > 599 {
		return PolicyDecision{Action: "retry", Reason: "unrecognized_status", Source: "system"}
	}
	if operation_setting.IsAlwaysSkipRetryCode(err.GetErrorCode()) || operation_setting.IsAlwaysSkipRetryStatusCode(code) {
		return PolicyDecision{Action: "stop", Reason: "system_retry_exclusion", Source: "system"}
	}
	if operation_setting.ShouldRetryByStatusCode(code) {
		return PolicyDecision{Action: "retry", Reason: "retry_status_matched", Source: "global"}
	}
	return PolicyDecision{Action: "stop", Reason: "status_not_retryable", Source: "global"}
}

func ShouldRetryRelayError(c *gin.Context, openaiErr *types.NewAPIError, retryTimes int) bool {
	return DecideRelayRetry(c, openaiErr, retryTimes).Action == "retry"
}

func ProcessChannelError(c *gin.Context, channelError types.ChannelError, err *types.NewAPIError, relayInfo *relaycommon.RelayInfo) {
	if err == nil {
		return
	}
	upstreamURLs := common.UpstreamAddresses(c)
	logger.LogError(c, common.LogText("channel error (channel #%d, status code: %d): %s", channelError.ChannelId, err.StatusCode, common.LocalLogPreview(err.MaskSensitiveErrorWithStatusCode(upstreamURLs...))))
	if _, imageOnly := err.Err.(*codexImageRejection); RemoteBilling() && !imageOnly {
		// The snapshot is read-only. Apply an in-memory cooldown so subsequent
		// requests skip a failing channel/key without mutating the replica.
		var cooldown time.Duration
		source := RelayErrorSource(err)
		switch {
		case source == "channel" || (channelError.AutoBan && (ShouldDisableChannel(err) ||
			err.StatusCode == http.StatusUnauthorized ||
			err.StatusCode == http.StatusPaymentRequired ||
			err.StatusCode == http.StatusForbidden ||
			operation_setting.ShouldDisableByStatusCode(err.StatusCode))):
			cooldown = 60 * time.Second
		case err.StatusCode == http.StatusTooManyRequests:
			cooldown = 15 * time.Second
		case err.StatusCode >= http.StatusInternalServerError:
			cooldown = 10 * time.Second
		}
		if cooldown > 0 {
			contextID := common.GetContextKeyInt(c, constant.ContextKeyChannelId)
			sameChannel := contextID == 0 || contextID == channelError.ChannelId
			if channelError.IsMultiKey || (sameChannel && common.GetContextKeyBool(c, constant.ContextKeyChannelIsMultiKey)) {
				if index, ok := common.GetContextKeyType[int](c, constant.ContextKeyChannelMultiKeyIndex); ok && sameChannel {
					model.MarkDataNodeChannelKeyCooldown(channelError.ChannelId, index, cooldown)
				}
			} else {
				model.MarkDataNodeChannelCooldown(channelError.ChannelId, cooldown)
			}
		}
		RecordRelayErrorLog(c, channelError.ChannelId, err, relayInfo)
		return
	}
	if ShouldDisableChannel(err) && channelError.AutoBan {
		reason := err.MaskSensitiveErrorWithStatusCode(upstreamURLs...)
		gopool.Go(func() {
			DisableChannel(channelError, reason)
		})
	}

	RecordRelayErrorLog(c, channelError.ChannelId, err, relayInfo)
}

// RecordRelayErrorLog writes the error log of a failed relay request when
// error logs are on. channelId is 0 for a request that reached no channel.
func RecordRelayErrorLog(c *gin.Context, channelId int, err *types.NewAPIError, relayInfo *relaycommon.RelayInfo) {
	if !constant.ErrorLogEnabled || !types.IsRecordErrorLog(err) {
		return
	}
	userId := c.GetInt("id")
	tokenName := c.GetString("token_name")
	modelName := c.GetString("original_model")
	tokenId := c.GetInt("token_id")
	userGroup := c.GetString("group")
	other := model.NewLogOther()
	if c.Request != nil && c.Request.URL != nil {
		other.SetPublic("request_path", c.Request.URL.Path)
	}
	other.SetPublic("error_type", err.GetErrorType())
	other.SetPublic("error_code", err.GetErrorCode())
	other.SetPublic("status_code", err.StatusCode)
	AppendRelayLogAdminInfo(c, relayInfo, other)
	appendRequestPluginRecord(relayInfo, other)
	AppendResponseModelLogInfo(relayInfo, other)
	AppendTaskPluginContextAuditInfo(c, other)
	startTime := common.GetContextKeyTime(c, constant.ContextKeyRequestStartTime)
	if startTime.IsZero() {
		startTime = time.Now()
	}
	useTimeSeconds := int(time.Since(startTime).Seconds())
	content := err.MaskSensitiveErrorWithStatusCode(common.UpstreamAddresses(c)...)
	if RemoteBilling() {
		req := nodebilling.ErrorLogRequest{
			UserID:            userId,
			TokenID:           tokenId,
			Username:          c.GetString("username"),
			TokenName:         tokenName,
			ModelName:         modelName,
			ChannelID:         channelId,
			Group:             userGroup,
			Content:           content,
			UseTime:           max(useTimeSeconds, 0),
			IsStream:          common.GetContextKeyBool(c, constant.ContextKeyIsStream),
			IP:                c.ClientIP(),
			RequestID:         c.GetString(common.RequestIdKey),
			UpstreamRequestID: c.GetString(common.UpstreamRequestIdKey),
			Other:             other.JSONString(),
			CreatedAt:         common.GetTimestamp(),
		}
		if len(req.UpstreamRequestID) > 128 {
			req.UpstreamRequestID = ""
		}
		if len(req.Content)+len(req.Other) > nodebilling.MaxLogBytes {
			req.Other = ""
			if len(req.Content) > nodebilling.MaxLogBytes {
				req.Content = common.LocalLogPreview(req.Content)
			}
		}
		if req.Validate() == nil {
			ForwardRemoteErrorLog(req)
		}
		return
	}
	model.RecordErrorLog(c, userId, channelId, modelName, tokenName, content, tokenId, useTimeSeconds, common.GetContextKeyBool(c, constant.ContextKeyIsStream), userGroup, other)
}
