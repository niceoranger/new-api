package service

import (
	"crypto/sha256"
	"net/http"
	"strings"

	"github.com/MoeForge/moego/ojson"
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"golang.org/x/net/http/httpguts"
)

// Only the fingerprint leaves the request. Null token counts mean the upstream
// did not report a number, which is different from an explicit cache miss.
type codexCacheDiagnostics struct {
	SessionPresent bool   `json:"session_id_present"`
	SessionSource  string `json:"session_source"`
	SessionFP      string `json:"session_fp,omitempty"`
	ThreadPresent  bool   `json:"thread_id_present"`
	CachedTokens   *int64 `json:"cached_tokens"`
	WriteTokens    *int64 `json:"cache_write_tokens"`
}

// ChatGPT routes prompt caches by session-id, independently of the JSON
// prompt_cache_key. Resolve the effective headers after overrides, before signing.
func (r *ResponsesRouting) ApplyCodexCacheHeaders(c *gin.Context, info *relaycommon.RelayInfo, header http.Header) {
	r.codexCache = nil
	if info.GetChannelType() != constant.ChannelTypeCodex &&
		!(info.GetChannelType() == constant.ChannelTypeTaskPlugin && info.ChannelSetting.TaskPluginKey == "codex") {
		return
	}
	if info.IsChannelTest || !operation_setting.GetChannelAffinitySetting().Enabled || RequestPolicy(c).SessionMode == "off" {
		return
	}

	session, source := codexAffinityHeader(c, info, header, "Session-Id", "Session_id")
	if source == "missing" && r.cacheBinding != [32]byte{} {
		// responseBinding already scopes this digest by user, token and model.
		session = uuid.NewHash(sha256.New(), uuid.NameSpaceURL, r.cacheBinding[:], 8).String()
		source = "prompt_cache_key"
	}
	if session != "" {
		header.Set("Session-Id", session)
	}
	thread, threadSource := codexAffinityHeader(c, info, header, "Thread-Id", "Thread_id")
	if threadSource == "missing" {
		thread = session
	}
	if thread != "" {
		header.Set("Thread-Id", thread)
	}
	r.codexCache = &codexCacheDiagnostics{
		SessionPresent: session != "", SessionSource: source,
		SessionFP: affinityFingerprint(session), ThreadPresent: thread != "",
	}
}

func codexAffinityHeader(c *gin.Context, info *relaycommon.RelayInfo, header http.Header, name, legacy string) (string, string) {
	for _, key := range []string{name, legacy} {
		if value := strings.TrimSpace(header.Get(key)); value != "" {
			if value != strings.TrimSpace(c.GetHeader(key)) {
				return value, "override"
			}
			return value, "client"
		}
	}
	// Never restore a header removed by an outbound request plugin.
	for _, effect := range info.RequestPluginHeaders {
		for _, removed := range effect.Remove {
			if strings.EqualFold(removed, name) || strings.EqualFold(removed, legacy) {
				return "", "removed"
			}
		}
	}
	// Clients without a cache key do not match the pass_headers template.
	for _, key := range []string{name, legacy} {
		value := strings.TrimSpace(c.GetHeader(key))
		if value != "" && len(value) <= 8192 && httpguts.ValidHeaderFieldValue(value) {
			return value, "client"
		}
	}
	return "", "missing"
}

// ObserveCodexCacheUsage inspects the native wire fields for diagnostics only;
// normalized usage cannot distinguish omitted counters from explicit zeroes.
func (r *ResponsesRouting) ObserveCodexCacheUsage(raw []byte, detailsPath string) {
	if r == nil || r.codexCache == nil {
		return
	}
	details := ojson.GetBytesNoCopy(raw, detailsPath)
	if cached := details.Get("cached_tokens"); cached.Type == ojson.Number {
		r.codexCache.CachedTokens = common.GetPointer(cached.Int())
	}
	if written := details.Get("cache_write_tokens"); written.Type == ojson.Number {
		r.codexCache.WriteTokens = common.GetPointer(written.Int())
	}
}
