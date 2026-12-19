package service

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/MoeForge/moego/ojson"
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
	"github.com/samber/hot"
)

const responsesRouteKey = "responses_http_route"

// Only an actual HTTP rejection is eligible for failover. An error inside a
// successful stream or a transport failure may follow billable work.
type responsesFailure struct {
	status  int
	kind    string
	retryAt time.Time
}

type upstreamLimit struct {
	Type     string `json:"type"`
	Code     any    `json:"code"`
	ResetsAt int64  `json:"resets_at"`
	ResetsIn int64  `json:"resets_in_seconds"`
}

func (f *responsesFailure) parseLimit(_, raw []byte) {
	var limit upstreamLimit
	if f.status != http.StatusTooManyRequests || common.GetJsonType(raw) != "object" || common.Unmarshal(raw, &limit) != nil {
		return
	}
	code, _ := limit.Code.(string)
	switch {
	case limit.Type == "usage_limit_reached" || code == "usage_limit_reached":
		f.kind = "usage_limit_reached"
	case limit.Type == "rate_limit_exceeded" || code == "rate_limit_exceeded":
		f.kind = "rate_limit_exceeded"
	default:
		return
	}
	f.retryAt = limit.retryAt(time.Now(), f.retryAt)
}

func (limit upstreamLimit) retryAt(now, retryAfter time.Time) time.Time {
	if limit.ResetsIn > 0 && limit.ResetsIn <= 30*86400 {
		limit.ResetsAt = max(limit.ResetsAt, now.Unix()+limit.ResetsIn)
	}
	if limit.ResetsAt > max(now.Unix(), retryAfter.Unix()) && limit.ResetsAt <= now.Unix()+30*86400 {
		return time.Unix(limit.ResetsAt, 0)
	}
	return retryAfter
}

func upstreamRetryAfter(header http.Header, now time.Time) time.Time {
	raw := strings.TrimSpace(header.Get("Retry-After"))
	if raw != "" {
		if seconds, err := strconv.ParseInt(raw, 10, 32); err == nil && seconds > 0 && seconds <= 30*86400 {
			return now.Add(time.Duration(seconds) * time.Second)
		}
		if at, err := http.ParseTime(raw); err == nil && at.After(now) && at.Sub(now) <= 30*24*time.Hour {
			return at
		}
	}
	return time.Time{}
}

// ResponsesHTTPError keeps the original status and cooldown before channel
// status remapping. Never forward arbitrary upstream headers to the client.
func ResponsesHTTPError(c *gin.Context, resp *http.Response) *types.NewAPIError {
	route := ResponsesRoute(c)
	if route == nil {
		return RelayErrorHandler(c.Request.Context(), resp, false)
	}
	f := responsesFailure{status: resp.StatusCode, retryAt: upstreamRetryAfter(resp.Header, time.Now())}
	apiErr := parseRelayError(c.Request.Context(), resp, false, f.parseLimit)
	if f.status == http.StatusServiceUnavailable || f.status == http.StatusBadGateway {
		f.kind = "upstream_unavailable"
	}
	route.failure = f
	if f.kind != "" && f.status == http.StatusTooManyRequests {
		// Some providers set only error.type. Give SDKs a machine-readable code too.
		if e, ok := apiErr.RelayError.(types.OpenAIError); ok && (e.Code == nil || e.Code == "") {
			e.Code = f.kind
			apiErr = types.WithOpenAIError(e, resp.StatusCode)
		}
	}
	return apiErr
}

type responseResource struct {
	channel  int
	identity uint64
}

type responseCooldown struct {
	started, until time.Time
	kind           string
	explicitReset  bool
}

// An older check cannot clear a more recent rejection. A known reset time is
// a lower bound, even if the provider's balance endpoint lags behind a 429.
func (id responseResource) confirmCapacity(started time.Time, windows []jsplugin.BalanceWindow) {
	if len(windows) == 0 || slices.ContainsFunc(windows, func(w jsplugin.BalanceWindow) bool {
		return w.Limit <= 0 || w.Used >= w.Limit || w.ResetAt > 0 && w.ResetAt <= started.Unix()
	}) {
		return
	}
	responseHealth.Lock()
	defer responseHealth.Unlock()
	if cd, found := responseHealth.cooling.MustGet(id); found && !cd.explicitReset && cd.started.Before(started) {
		responseHealth.cooling.Delete(id)
	}
}

// The scheduler persists confirmed quota changes. This bounded local overlay
// closes the gap before a check finishes and never stores credential material.
var responseHealth = struct {
	sync.Mutex
	cooling *hot.HotCache[responseResource, responseCooldown]
	active  map[responseResource]int
}{cooling: hot.NewHotCache[responseResource, responseCooldown](hot.LRU, 100000).Build(), active: make(map[responseResource]int)}

var responseOwners = hot.NewHotCache[[32]byte, responseResource](hot.LRU, 100000).WithTTL(time.Hour).Build()

// ResponsesRouting is scoped to a single POST /v1/responses, not a WebSocket,
// task submission, or SDK probe. The initial channel owns the failover list.
type ResponsesRouting struct {
	primary      int
	backups      []int
	group        string
	model        string
	stateful     bool
	previous     bool
	owner        responseResource
	preference   [32]byte
	cacheBinding [32]byte
	codexCache   *codexCacheDiagnostics
	selected     responseResource
	failure      responsesFailure
	active       bool
}

func ResponsesRoute(c *gin.Context) *ResponsesRouting {
	if c == nil || c.GetString("expected_task_plugin_key") != "" {
		return nil
	}
	v, _ := c.Get(responsesRouteKey)
	route, _ := v.(*ResponsesRouting)
	return route
}

func responseBinding(c *gin.Context, modelName, kind, value string) [32]byte {
	return sha256.Sum256([]byte(fmt.Sprintf("%d:%d:%q:%s:%s", c.GetInt("id"), c.GetInt("token_id"), modelName, kind, value)))
}

// InitResponsesRouting resolves state before distribution. An owner is a routing
// constraint, never authorization: group, model, pins and filters still apply.
func InitResponsesRouting(c *gin.Context, modelName string) {
	if c.Request.Method != http.MethodPost || c.Request.URL.Path != "/v1/responses" || c.GetString("expected_task_plugin_key") != "" {
		return
	}
	if ResponsesRoute(c) != nil {
		return
	}
	storage, err := common.GetBodyStorage(c)
	if err != nil {
		return
	}
	fields, err := common.ReadBodyJSONFields(storage, "previous_response_id", "conversation", "conversation.id", "prompt_cache_key", "background")
	if err != nil || len(fields) != 5 {
		return
	}
	r := &ResponsesRouting{model: modelName, stateful: fields[4].Bool() || c.GetHeader("X-Codex-Turn-State") != ""}
	if id := fields[0].String(); id != "" {
		r.previous = true
		r.stateful = true
		r.owner, _ = responseOwners.MustGet(responseBinding(c, modelName, "response", id))
	}
	if cache := fields[3].String(); cache != "" {
		r.preference = responseBinding(c, modelName, "cache", cache)
		if fields[3].Type == ojson.String && strings.TrimSpace(cache) != "" {
			r.cacheBinding = r.preference
		}
	}
	if id := fields[1].String(); id != "" {
		r.stateful = true
		if fields[2].String() != "" {
			id = fields[2].String()
		}
		r.preference = responseBinding(c, modelName, "conversation", id)
		if r.owner.channel == 0 {
			r.owner, _ = responseOwners.MustGet(r.preference)
		}
	}
	c.Set(responsesRouteKey, r)
}

// ObserveOutbound also checks state inserted by channel overrides and provider
// preparation. This guard is monotonic: a later rewrite cannot undo it.
func (r *ResponsesRouting) ObserveOutbound(body []byte) {
	if r.stateful || r.selected.channel == 0 || len(r.backups) == 0 {
		return
	}
	fields := ojson.GetManyBytes(body, "previous_response_id", "conversation", "background")
	r.stateful = fields[0].String() != "" || fields[1].String() != "" || fields[2].Bool()
}

func RememberResponsesOwner(c *gin.Context, responseID string) {
	r := ResponsesRoute(c)
	if r == nil || r.selected.channel == 0 || responseID == "" {
		return
	}
	responseOwners.Set(responseBinding(c, r.model, "response", responseID), r.selected)
	if r.preference != [32]byte{} && RequestPolicy(c).SessionMode != "off" {
		responseOwners.Set(r.preference, r.selected)
	}
}

func (r *ResponsesRouting) Release() {
	if !r.active {
		return
	}
	responseHealth.Lock()
	defer responseHealth.Unlock()
	responseHealth.active[r.selected]--
	if responseHealth.active[r.selected] == 0 {
		delete(responseHealth.active, r.selected)
	}
	r.active = false
}

func (r *ResponsesRouting) SetRetryAfter(c *gin.Context) {
	setRetryAfter(c, r.failure.retryAt)
}

func setRetryAfter(c *gin.Context, at time.Time) {
	if wait := time.Until(at); wait > 0 && !c.Writer.Written() {
		c.Header("Retry-After", strconv.FormatInt(int64((wait+time.Second-1)/time.Second), 10))
	}
}

func (r *ResponsesRouting) blocked(c *gin.Context, cooldown responseCooldown) *types.NewAPIError {
	status, key := http.StatusTooManyRequests, i18n.MsgRelayGroupUpstreamSaturated
	switch cooldown.kind {
	case "usage_limit_reached":
		key = i18n.MsgRelayUpstreamQuotaExhausted
	case "upstream_unavailable":
		status = http.StatusServiceUnavailable
	case "session_unavailable":
		status, key = http.StatusServiceUnavailable, i18n.MsgRelayUpstreamSessionUnavailable
	}
	r.failure = responsesFailure{status: status, kind: cooldown.kind, retryAt: cooldown.until}
	return types.NewErrorWithStatusCode(errors.New(i18n.T(c, key)), types.ErrorCode(cooldown.kind), status, types.ErrOptionWithSkipRetry())
}

// SelectKey keeps polling semantics for polling channels. For random Codex
// pools, weight by the tightest fresh window and the current in-flight count.
func (r *ResponsesRouting) SelectKey(c *gin.Context, ch *model.Channel) (string, int, *types.NewAPIError) {
	r.Release()
	r.failure = responsesFailure{}
	r.codexCache = nil
	if r.primary == 0 {
		r.primary, r.backups = ch.Id, common.ResponsesFailoverRoutes[ch.Id]
		r.group = c.GetString("auto_group")
		if r.group == "" {
			r.group = common.GetContextKeyString(c, constant.ContextKeyUsingGroup)
		}
	}
	if r.owner.channel != 0 && r.owner.channel != ch.Id {
		return "", 0, r.blocked(c, responseCooldown{kind: "session_unavailable"})
	}
	plugin, ok := PluginOfChannel(ch)
	codex := ok && plugin.Meta.Key == "codex" && plugin.HasProviderHook("scheduled")
	r.selected = responseResource{}
	if !codex && !r.managedAPI(ch) {
		return ch.GetNextEnabledKey()
	}
	if codex && ch.ChannelInfo.IsMultiKey && r.previous && r.owner.channel == 0 {
		return "", 0, r.blocked(c, responseCooldown{kind: "session_unavailable"})
	}
	deployment := responseResource{channel: ch.Id}
	if cooldown, found := responseHealth.cooling.MustGet(deployment); found {
		return "", 0, r.blocked(c, cooldown)
	}
	if !codex || !ch.ChannelInfo.IsMultiKey {
		r.selected = deployment
		if codex {
			r.selected.identity = scheduledKeyIdentity(plugin, ch.Key)
			if cooldown, found := responseHealth.cooling.MustGet(r.selected); found {
				return "", 0, r.blocked(c, cooldown)
			}
		}
		if r.owner.channel != 0 && r.owner != r.selected {
			return "", 0, r.blocked(c, responseCooldown{kind: "session_unavailable"})
		}
		return ch.GetNextEnabledKey()
	}
	keys := ch.GetKeys()
	ids := make([]responseResource, len(keys))
	for i, key := range keys {
		ids[i] = responseResource{ch.Id, scheduledKeyIdentity(plugin, key)}
	}
	var preferred responseResource
	if r.preference != [32]byte{} && RequestPolicy(c).SessionMode != "off" {
		preferred, _ = responseOwners.MustGet(r.preference)
	}
	var balance *model.ChannelBalanceDetail
	now := time.Now()
	if now.Unix()-ch.BalanceUpdatedTime <= 600 {
		balance = ch.GetBalanceDetail()
	}
	var blocked responseCooldown
	key, index, err := ch.GetNextEligibleKey(func(enabled []int) []int {
		responseHealth.Lock()
		defer responseHealth.Unlock()
		eligible := enabled[:0]
		chosen, weight := -1, 0.0
		for _, i := range enabled {
			id := ids[i]
			if r.owner.channel != 0 && r.owner != id {
				continue
			}
			if cd, found := responseHealth.cooling.MustGet(id); found {
				if blocked.until.IsZero() || cd.until.Before(blocked.until) {
					blocked = cd
				}
				continue
			}
			capacity := 1.0
			if balance != nil {
				item := balance.Keys[strconv.Itoa(i)]
				if item.Error == "" {
					for _, window := range item.Windows {
						if window.Limit > 0 && (window.ResetAt == 0 || window.ResetAt > now.Unix()) {
							capacity = min(capacity, 1-window.Used/window.Limit)
						}
					}
				}
			}
			if capacity <= 0 {
				if blocked.kind == "" {
					blocked.kind = "usage_limit_reached"
				}
				continue
			}
			eligible = append(eligible, i)
			if ch.ChannelInfo.MultiKeyMode != constant.MultiKeyModeRandom {
				continue
			}
			w := capacity / float64(1+responseHealth.active[id])
			if preferred == id && capacity > 0.1 && responseHealth.active[id] == 0 {
				chosen = i
				break
			}
			weight += w
			if rand.Float64()*weight < w {
				chosen = i
			}
		}
		if chosen >= 0 {
			r.selected, r.active = ids[chosen], true
			responseHealth.active[r.selected]++
			return []int{chosen}
		}
		return eligible
	})
	if err != nil {
		if blocked.kind != "" {
			return "", 0, r.blocked(c, blocked)
		}
		if r.owner.channel != 0 {
			return "", 0, r.blocked(c, responseCooldown{kind: "session_unavailable"})
		}
		return "", 0, err
	}
	r.selected = ids[index]
	return key, index, nil
}

// DecideFailure gives explicitly provisioned deployments one shared budget,
// never a new global retry loop per backup. Ordinary relays retain their policy.
func (r *ResponsesRouting) DecideFailure(c *gin.Context, request *dto.OpenAIResponsesRequest, apiErr *types.NewAPIError, decision PolicyDecision) (PolicyDecision, *model.Channel) {
	r.ObserveRejection(c)
	// Validate the parsed request too: ingress can have changed the original body.
	if request == nil || request.PreviousResponseID != "" || len(request.Conversation) > 0 && string(request.Conversation) != "null" {
		r.stateful = true
	}
	if r.stateful && decision.Action == "retry" {
		decision = PolicyDecision{Action: "stop", Reason: "stateful_response", Source: "system"}
	}
	if r.selected.channel != 0 && r.failure.status == apiErr.StatusCode &&
		!types.IsSkipRetryError(apiErr) && !operation_setting.IsAlwaysSkipRetryCode(apiErr.GetErrorCode()) &&
		RequestPolicy(c).Attempts < 3 {
		if backup := r.NextBackup(c); backup != nil {
			return PolicyDecision{Action: "retry", Reason: "independent_deployment", Source: "responses"}, backup
		}
	}
	if decision.Action == "retry" && r.selected.channel != 0 {
		decision = PolicyDecision{Action: "stop", Reason: "no_safe_backup", Source: "responses"}
	}
	if decision.Action == "stop" {
		r.SetRetryAfter(c)
	}
	return decision, nil
}

func (r *ResponsesRouting) managedAPI(ch *model.Channel) bool {
	if ch.Type != constant.ChannelTypeOpenAI && ch.Type != constant.ChannelTypeAzure {
		return false
	}
	if _, ok := common.ResponsesFailoverRoutes[ch.Id]; ok {
		return true
	}
	for _, ids := range common.ResponsesFailoverRoutes {
		if slices.Contains(ids, ch.Id) {
			return true
		}
	}
	return false
}

// ObserveRejection isolates a rejected resource independently of whether this
// request can be replayed. An unscoped rate limit applies to the deployment.
func (r *ResponsesRouting) ObserveRejection(c *gin.Context) {
	f, id := r.failure, r.selected
	if f.kind == "" || id.channel == 0 {
		return
	}
	now := time.Now()
	delay := 30 * time.Second
	if f.kind == "usage_limit_reached" {
		delay = 5 * time.Minute
	} else {
		id.identity = 0
	}
	if f.retryAt.After(now) {
		delay = f.retryAt.Sub(now)
	}
	responseHealth.Lock()
	prior, exists := responseHealth.cooling.MustGet(id)
	cd := responseCooldown{started: now, until: now.Add(delay), kind: f.kind, explicitReset: f.retryAt.After(now)}
	if exists && prior.until.After(cd.until) {
		cd.until, cd.explicitReset = prior.until, prior.explicitReset
	}
	responseHealth.cooling.SetWithTTL(id, cd, cd.until.Sub(now))
	responseHealth.Unlock()
	if id.identity != 0 && !exists && common.IsMasterNode {
		index := common.GetContextKeyInt(c, constant.ContextKeyChannelMultiKeyIndex)
		scheduler := scheduledPlugins
		scheduler.workers.Go(func() { scheduler.checkIdentity(context.Background(), id.channel, index, id.identity) })
	}
}

func (r *ResponsesRouting) canSwitch(c *gin.Context) bool {
	_, pinned, _ := GetChannelConstraints(c).ResolvedPin()
	return !pinned && !r.stateful && !ShouldSkipRetryAfterChannelAffinityFailure(c) && !RelayResponseStarted(c) && c.Request.Context().Err() == nil
}

// BackupForCooldown applies the same mapping as an actual HTTP rejection.
// A cached failure cannot authorize replay before per-channel rewrites run.
func (r *ResponsesRouting) BackupForCooldown(c *gin.Context, apiErr *types.NewAPIError) *model.Channel {
	if r.failure.kind == "" || r.failure.kind == "session_unavailable" {
		return nil
	}
	ResetStatusCode(apiErr, common.GetContextKeyString(c, constant.ContextKeyChannelStatusCodeMapping))
	if apiErr.StatusCode != r.failure.status || len(common.GetContextKeyStringMap(c, constant.ContextKeyChannelParamOverride)) != 0 {
		return nil
	}
	return r.NextBackup(c)
}

// NextBackup never re-enters automatic group selection or follows a backup's
// own route. Failed candidates are removed before the next dispatch.
func (r *ResponsesRouting) NextBackup(c *gin.Context) *model.Channel {
	if r.failure.kind == "" || !r.canSwitch(c) || !operation_setting.ShouldRetryByStatusCode(r.failure.status) {
		return nil
	}
	for len(r.backups) > 0 {
		id := r.backups[0]
		r.backups = r.backups[1:]
		if id == r.primary || !model.IsChannelEnabledForGroupModel(r.group, r.model, id) {
			continue
		}
		ch, err := model.CacheGetChannel(id)
		if err != nil || ch == nil || ch.Status != common.ChannelStatusEnabled || ch.ChannelInfo.IsMultiKey || !r.managedAPI(ch) || strings.TrimSpace(ch.Key) == "" {
			continue
		}
		if ok, _ := model.ChannelSatisfiesFilters(ch, r.model, GetChannelConstraints(c).Filters); !ok {
			continue
		}
		if _, cooling := responseHealth.cooling.MustGet(responseResource{channel: id}); !cooling {
			return ch
		}
	}
	return nil
}
