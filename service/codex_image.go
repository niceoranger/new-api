package service

import (
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/MoeForge/moego/ojson"
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
	"github.com/samber/hot"
)

const (
	codexImageQuotaCode    = "codex_image_quota_exhausted"
	codexImageRetryChannel = "codex_image_retry_channel"
)

// Share the scheduler's account identity, never the Responses cooldown or key index.
var codexImageHealth = struct {
	sync.Mutex
	cooling *hot.HotCache[responseResource, time.Time]
}{cooling: hot.NewHotCache[responseResource, time.Time](hot.LRU, 100000).Build()}

// IsCodexImagePlugin recognizes the built-in Codex provider and copies that
// keep its ChatGPT origin and image relay routes.
func IsCodexImagePlugin(plugin *jsplugin.LoadedPlugin) bool {
	if plugin == nil || !plugin.Meta.HasProviderPart() {
		return false
	}
	if plugin.Meta.Key != "codex" && plugin.Meta.BaseURL != "https://chatgpt.com" {
		return false
	}
	for _, route := range plugin.Meta.Relay {
		if route.IncomingPath == "/v1/images/generations" || route.IncomingPath == "/v1/images/edits" {
			return true
		}
	}
	return false
}

// CodexImageProvider checks the executing provider, not a model name or a task
// plugin that also claims this path.
func CodexImageProvider(c *gin.Context) *jsplugin.LoadedPlugin {
	if c == nil || c.Request == nil || c.Request.URL == nil || c.Request.Method != http.MethodPost ||
		common.GetContextKeyInt(c, constant.ContextKeyChannelType) != constant.ChannelTypeTaskPlugin || c.GetString("expected_task_plugin_key") != "" {
		return nil
	}
	switch c.Request.URL.Path {
	case "/v1/images/generations", "/v1/images/edits":
		pinned, _ := common.GetContextKeyType[jsplugin.PinnedPlugin](c, constant.ContextKeyProviderPlugin)
		if IsCodexImagePlugin(pinned.Plugin) {
			return pinned.Plugin
		}
	}
	return nil
}

// SelectCodexImageKey narrows the enabled indexes without changing the channel's
// random or polling strategy. Decode credentials outside the polling lock.
func SelectCodexImageKey(c *gin.Context, ch *model.Channel, plugin *jsplugin.LoadedPlugin) (string, int, *types.NewAPIError) {
	keys := []string{ch.Key}
	if ch.ChannelInfo.IsMultiKey {
		keys = ch.GetKeys()
	}
	now := time.Now()
	until := make([]time.Time, len(keys))
	for i, line := range keys {
		id := responseResource{ch.Id, scheduledKeyIdentity(plugin, line)}
		until[i], _ = codexImageHealth.cooling.MustGet(id)
		if !strings.Contains(line, "image_quota_reset_at") {
			continue
		}
		credential, ok := jsplugin.ParseCredential(line)
		if !ok || credential.Plugin != plugin.Meta.Key {
			continue
		}
		reset := ojson.GetBytes(credential.Data, "image_quota_reset_at")
		if reset.Type == ojson.Number {
			until[i] = (upstreamLimit{ResetsAt: reset.Int()}).retryAt(now, until[i])
		}
	}
	var earliest time.Time
	if ch.ChannelInfo.IsMultiKey {
		key, index, err := ch.GetNextEligibleKey(func(enabled []int) []int {
			eligible := enabled[:0]
			for _, i := range enabled {
				if !until[i].After(now) {
					eligible = append(eligible, i)
				} else if earliest.IsZero() || until[i].Before(earliest) {
					earliest = until[i]
				}
			}
			return eligible
		})
		if err == nil || earliest.IsZero() || err.GetErrorCode() != types.ErrorCodeChannelNoAvailableKey {
			return key, index, err
		}
	} else {
		// GetNextEligibleKey does not invoke its filter for a single key.
		if !until[0].After(now) {
			return ch.GetNextEnabledKey()
		}
		earliest = until[0]
	}
	setRetryAfter(c, earliest)
	return "", 0, types.NewErrorWithStatusCode(errors.New(i18n.T(c, i18n.MsgRelayUpstreamQuotaExhausted)), codexImageQuotaCode, http.StatusTooManyRequests, types.ErrOptionWithSkipRetry())
}

// Only a host-classified error may suppress channel-wide health changes. An
// unrelated upstream returning the same public code must not get this exemption.
type codexImageRejection struct {
	error
	until time.Time
}

func imageQuotaSignal(signal string) bool {
	signal = strings.ToLower(strings.TrimSpace(signal))
	for _, prefix := range []string{"image_generation_", "image_gen_", "imagegen_", "image_"} {
		reason, ok := strings.CutPrefix(signal, prefix)
		if !ok {
			continue
		}
		switch reason {
		case "quota_exhausted", "quota_exceeded", "limit_reached", "limit_exceeded", "usage_limit_reached", "rate_limit_exceeded":
			return true
		}
	}
	return false
}

// ImageHTTPError inspects the original rejection before status remapping. Only
// a real HTTP refusal may be retried; converter failures follow accepted work.
func ImageHTTPError(c *gin.Context, resp *http.Response) *types.NewAPIError {
	plugin := CodexImageProvider(c)
	if plugin == nil {
		return RelayErrorHandler(c.Request.Context(), resp, false)
	}
	var limit upstreamLimit
	apiErr := parseRelayError(c.Request.Context(), resp, false, func(body, nested []byte) {
		if common.GetJsonType(nested) == "object" {
			body = nested
		}
		_ = common.Unmarshal(body, &limit)
		if limit.ResetsAt == 0 {
			limit.ResetsAt = ojson.GetBytes(body, "reset_at").Int()
		}
		if limit.ResetsIn == 0 {
			limit.ResetsIn = ojson.GetBytes(body, "reset_after_seconds").Int()
		}
	})
	code, _ := limit.Code.(string)
	switch resp.StatusCode {
	case http.StatusBadGateway:
		if code == "codex_image_generation_failed" {
			types.ErrOptionWithSkipRetry()(apiErr)
		}
		return apiErr
	case http.StatusBadRequest, http.StatusForbidden, http.StatusTooManyRequests:
		if code != codexImageQuotaCode && !imageQuotaSignal(code) && !imageQuotaSignal(limit.Type) {
			return apiErr
		}
	default:
		return apiErr
	}
	now := time.Now()
	until := limit.retryAt(now, upstreamRetryAfter(resp.Header, now))
	if !until.After(now) {
		until = now.Add(5 * time.Minute)
	}
	line := common.GetContextKeyString(c, constant.ContextKeyChannelKey)
	id := responseResource{common.GetContextKeyInt(c, constant.ContextKeyChannelId), scheduledKeyIdentity(plugin, line)}
	codexImageHealth.Lock()
	if prior, found := codexImageHealth.cooling.MustGet(id); found && prior.After(until) {
		until = prior
	} else {
		codexImageHealth.cooling.SetWithTTL(id, until, until.Sub(now))
	}
	codexImageHealth.Unlock()

	apiErr = types.WithOpenAIError(types.OpenAIError{Code: codexImageQuotaCode, Type: "rate_limit_error", Message: i18n.T(c, i18n.MsgRelayUpstreamQuotaExhausted)}, http.StatusTooManyRequests)
	apiErr.Err = &codexImageRejection{error: apiErr.Err, until: until}
	if code == codexImageQuotaCode {
		types.ErrOptionWithSkipRetry()(apiErr)
	}
	return apiErr
}
