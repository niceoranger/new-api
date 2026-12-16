package plugins_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	builtinplugins "github.com/QuantumNous/new-api/plugins"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func compileBuiltinTestPlugin(t *testing.T, key string, replacements ...string) *jsplugin.LoadedPlugin {
	t.Helper()
	source, err := builtinplugins.Source(key)
	require.NoError(t, err)
	for index := 0; index+1 < len(replacements); index += 2 {
		source = strings.ReplaceAll(source, replacements[index], replacements[index+1])
	}
	plugin, err := jsplugin.CompilePlugin(source, jsplugin.Options{Key: key})
	require.NoError(t, err)
	return plugin
}

func TestCopilotProviderPluginDeclaresLoginAndBalance(t *testing.T) {
	source, err := builtinplugins.Source("copilot")
	require.NoError(t, err)
	plugin, err := jsplugin.CompilePlugin(source, jsplugin.Options{})
	require.NoError(t, err)

	assert.True(t, plugin.Meta.HasProviderPart())
	assert.False(t, plugin.Meta.HasTaskPart())
	assert.Equal(t, "https://api.githubcopilot.com", plugin.Meta.BaseURL)
	assert.Contains(t, plugin.Meta.AllowedHosts, "github.com")
	assert.Contains(t, plugin.Meta.AllowedHosts, "api.github.com")
	upstreams := map[string]string{}
	for _, route := range plugin.Meta.Relay {
		upstreams[route.IncomingPath] = route.UpstreamPath
	}
	assert.Equal(t, map[string]string{
		"/v1/chat/completions": "/chat/completions",
		"/v1/responses":        "/responses",
		"/v1/embeddings":       "/embeddings",
		"/v1/models":           "/models",
	}, upstreams)
	for _, hook := range []string{"login", "refresh", "importCredential", "signRequest", "buildBalanceRequest", "parseBalance", "scheduled"} {
		assert.True(t, plugin.HasProviderHook(hook), hook)
	}
}

type copilotTestServers struct {
	auth *httptest.Server
	api  *httptest.Server

	mu               sync.Mutex
	devicePending    int
	devicePolls      int
	tokenExchanges   int
	refreshStatus    int
	sessionToken     string
	sessionExpiresAt int64
	quota            map[string]any
}

func newCopilotTestServers(t *testing.T) *copilotTestServers {
	t.Helper()
	servers := &copilotTestServers{
		tokenExchanges:   0,
		refreshStatus:    http.StatusOK,
		sessionToken:     "copilot-token-1",
		sessionExpiresAt: 1900000000,
		quota: map[string]any{
			"copilot_plan": "pro",
			"quota_snapshots": map[string]any{
				"premium_interactions": map[string]any{
					"entitlement":       300,
					"quota_remaining":   225,
					"percent_remaining": 75,
					"quota_reset_at":    "2026-12-16T00:00:00Z",
				},
				"chat": map[string]any{
					"entitlement":       1000,
					"remaining":         500,
					"percent_remaining": 50,
				},
			},
		},
	}
	servers.auth = httptest.NewServer(http.HandlerFunc(servers.handleAuth))
	t.Cleanup(servers.auth.Close)
	servers.api = httptest.NewServer(http.HandlerFunc(servers.handleAPI))
	t.Cleanup(servers.api.Close)
	return servers
}

func (s *copilotTestServers) handleAuth(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	switch r.URL.Path {
	case "/login/device/code":
		if r.Form.Get("client_id") != "Iv1.b507a08c87ecfe98" || r.Form.Get("scope") != "read:user" {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		writeTestJSON(w, http.StatusOK, map[string]any{
			"device_code":      "device-1",
			"user_code":        "ABCD-EFGH",
			"verification_uri": s.auth.URL + "/login/device",
			"expires_in":       900,
			"interval":         1,
		})
	case "/login/oauth/access_token":
		if r.Form.Get("client_id") != "Iv1.b507a08c87ecfe98" ||
			r.Form.Get("device_code") != "device-1" ||
			r.Form.Get("grant_type") != "urn:ietf:params:oauth:grant-type:device_code" {
			http.Error(w, "bad grant", http.StatusBadRequest)
			return
		}
		s.mu.Lock()
		pending := s.devicePending > 0
		if pending {
			s.devicePending--
		}
		s.devicePolls++
		s.mu.Unlock()
		if pending {
			writeTestJSON(w, http.StatusOK, map[string]any{"error": "authorization_pending"})
			return
		}
		writeTestJSON(w, http.StatusOK, map[string]any{"access_token": "gho-copilot-test", "token_type": "bearer"})
	default:
		http.NotFound(w, r)
	}
}

func (s *copilotTestServers) handleAPI(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") != "token gho-copilot-test" {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	switch r.URL.Path {
	case "/user":
		writeTestJSON(w, http.StatusOK, map[string]any{"login": "octocat", "email": "octo@example.com"})
	case "/copilot_internal/v2/token":
		if r.Header.Get("Editor-Version") == "" || r.Header.Get("Copilot-Integration-Id") != "vscode-chat" {
			http.Error(w, "missing editor headers", http.StatusBadRequest)
			return
		}
		s.mu.Lock()
		status := s.refreshStatus
		token := s.sessionToken
		expires := s.sessionExpiresAt
		s.tokenExchanges++
		s.mu.Unlock()
		if status != http.StatusOK {
			http.Error(w, "failed", status)
			return
		}
		writeTestJSON(w, http.StatusOK, map[string]any{"token": token, "expires_at": expires})
	case "/copilot_internal/user":
		if r.Header.Get("Copilot-Integration-Id") != "vscode-chat" {
			http.Error(w, "missing integration id", http.StatusBadRequest)
			return
		}
		s.mu.Lock()
		quota := s.quota
		s.mu.Unlock()
		writeTestJSON(w, http.StatusOK, quota)
	default:
		http.NotFound(w, r)
	}
}

func writeTestJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	encoded, _ := common.Marshal(value)
	_, _ = w.Write(encoded)
}

func (s *copilotTestServers) compilePlugin(t *testing.T) *jsplugin.LoadedPlugin {
	t.Helper()
	return compileBuiltinTestPlugin(t, "copilot",
		"https://github.com", s.auth.URL,
		"https://api.github.com", s.api.URL,
	)
}

func TestCopilotProviderPluginLoginRefreshAndSign(t *testing.T) {
	servers := newCopilotTestServers(t)
	servers.devicePending = 1
	plugin := servers.compilePlugin(t)
	ctx := jsplugin.WithFetcher(context.Background(), codexHTTPFetcher())

	login := jsplugin.LoginContext{State: "state-ignored"}
	started, err := plugin.CallLogin(ctx, "https://api.githubcopilot.com", login, nil, nil)
	require.NoError(t, err)
	require.Equal(t, jsplugin.LoginStepDevice, started.Type)
	assert.Equal(t, "ABCD-EFGH", started.UserCode)
	assert.Equal(t, servers.auth.URL+"/login/device", started.VerificationURI)
	assert.Equal(t, 1, started.Interval)
	assert.Equal(t, 900, started.ExpiresIn)
	require.NotEmpty(t, started.Session)

	login.Session = started.Session
	pending, err := plugin.CallLogin(ctx, "https://api.githubcopilot.com", login, nil, map[string]any{"poll": true})
	require.NoError(t, err)
	assert.Equal(t, jsplugin.LoginStepPending, pending.Type)
	assert.Equal(t, 1, pending.Interval)

	done, err := plugin.CallLogin(ctx, "https://api.githubcopilot.com", login, nil, map[string]any{"poll": true})
	require.NoError(t, err)
	require.Equal(t, jsplugin.LoginStepDone, done.Type)
	require.NotNil(t, done.Result)
	assert.Equal(t, "octocat", done.Result.AccountID)
	assert.Equal(t, "octo@example.com", done.Result.Label)
	assert.EqualValues(t, 1900000000, done.Result.ExpiresAt)
	var credential map[string]any
	require.NoError(t, common.Unmarshal(done.Result.Credential, &credential))
	assert.Equal(t, "copilot-token-1", credential["access_token"])
	assert.Equal(t, "gho-copilot-test", credential["refresh_token"])
	assert.Equal(t, "octocat", credential["login"])
	assert.Equal(t, "octo@example.com", credential["email"])
	assert.Equal(t, "pro", credential["plan"])
	assert.EqualValues(t, 1900000000, credential["expires_at"])
	assert.Equal(t, 2, servers.devicePolls)
	assert.Equal(t, 1, servers.tokenExchanges)

	imported, err := plugin.CallImportCredential(ctx, "https://api.githubcopilot.com", nil, "gho-copilot-test")
	require.NoError(t, err)
	assert.Equal(t, "octocat", imported.AccountID)
	assert.Equal(t, "octo@example.com", imported.Label)
	assert.EqualValues(t, 1900000000, imported.ExpiresAt)
	var importedCredential map[string]any
	require.NoError(t, common.Unmarshal(imported.Credential, &importedCredential))
	assert.Equal(t, servers.sessionToken, importedCredential["access_token"])
	assert.Equal(t, "gho-copilot-test", importedCredential["refresh_token"])

	servers.mu.Lock()
	servers.sessionToken = "copilot-token-2"
	servers.sessionExpiresAt = 1900003600
	servers.mu.Unlock()
	refreshed, err := plugin.CallRefresh(ctx, jsplugin.CredentialContext{Credential: done.Result.Credential})
	require.NoError(t, err)
	assert.False(t, refreshed.Relogin)
	assert.EqualValues(t, 1900003600, refreshed.ExpiresAt)
	assert.Equal(t, "octo@example.com", refreshed.Label)
	var updated map[string]any
	require.NoError(t, common.Unmarshal(refreshed.Credential, &updated))
	assert.Equal(t, "copilot-token-2", updated["access_token"])
	assert.Equal(t, "gho-copilot-test", updated["refresh_token"])

	servers.mu.Lock()
	servers.refreshStatus = http.StatusUnauthorized
	servers.mu.Unlock()
	relogin, err := plugin.CallRefresh(ctx, jsplugin.CredentialContext{Credential: refreshed.Credential})
	require.NoError(t, err)
	assert.True(t, relogin.Relogin)

	servers.mu.Lock()
	servers.refreshStatus = http.StatusBadGateway
	servers.mu.Unlock()
	_, err = plugin.CallRefresh(ctx, jsplugin.CredentialContext{Credential: refreshed.Credential})
	require.ErrorContains(t, err, "status 502")

	signed, err := plugin.CallSignRequest(ctx, jsplugin.CredentialContext{Credential: refreshed.Credential}, "POST", "https://api.githubcopilot.com/chat/completions", map[string]string{}, "")
	require.NoError(t, err)
	assert.Equal(t, "Bearer copilot-token-2", signed.Headers["Authorization"])
	assert.Equal(t, "vscode/1.140.0", signed.Headers["Editor-Version"])
	assert.Equal(t, "vscode-chat", signed.Headers["Copilot-Integration-Id"])
	assert.Equal(t, "conversation-edits", signed.Headers["Openai-Intent"])

	signed, err = plugin.CallSignRequest(ctx, jsplugin.CredentialContext{Credential: refreshed.Credential}, "GET", "https://api.github.com/copilot_internal/user", map[string]string{}, "")
	require.NoError(t, err)
	assert.Equal(t, "token gho-copilot-test", signed.Headers["Authorization"])

	signed, err = plugin.CallSignRequest(ctx, jsplugin.CredentialContext{Credential: refreshed.Credential}, "POST", "https://api.githubcopilot.com/chat/completions", map[string]string{
		"Authorization":  "Bearer custom",
		"Editor-Version": "custom-editor/1",
	}, "")
	require.NoError(t, err)
	assert.Empty(t, signed.Headers["Authorization"])
	assert.Empty(t, signed.Headers["Editor-Version"])
}

func TestCopilotProviderPluginBalanceAndScheduled(t *testing.T) {
	servers := newCopilotTestServers(t)
	plugin := servers.compilePlugin(t)
	ctx := jsplugin.WithFetcher(context.Background(), codexHTTPFetcher())
	credential, err := common.Marshal(map[string]any{
		"access_token":  "copilot-token-1",
		"refresh_token": "gho-copilot-test",
		"expires_at":    1900000000,
		"login":         "octocat",
		"plan":          "pro",
	})
	require.NoError(t, err)
	hookCtx := jsplugin.CredentialContext{BaseURL: "https://api.githubcopilot.com", Credential: credential}

	request, err := plugin.CallBuildBalanceRequest(ctx, hookCtx)
	require.NoError(t, err)
	assert.Equal(t, "GET", request.Method)
	assert.Equal(t, servers.api.URL+"/copilot_internal/user", request.URL)

	body, err := common.Marshal(servers.quota)
	require.NoError(t, err)
	step, err := plugin.CallParseBalance(ctx, hookCtx, nil, jsplugin.UpstreamResponse{
		Status:  200,
		Headers: map[string]string{"Content-Type": "application/json"},
		Body:    body,
	})
	require.NoError(t, err)
	require.NotNil(t, step.Balance)
	require.Len(t, step.Balance.Windows, 2)
	assert.Equal(t, 25.0, step.Balance.Windows[0].Used)
	assert.Equal(t, 100.0, step.Balance.Windows[0].Limit)
	assert.Equal(t, "%", step.Balance.Windows[0].Unit)
	assert.Equal(t, "Premium requests", step.Balance.Windows[0].Name["en"])
	assert.Equal(t, 50.0, step.Balance.Windows[1].Used)
	resetAt, err := time.Parse(time.RFC3339, "2026-12-16T00:00:00Z")
	require.NoError(t, err)
	assert.Equal(t, resetAt.Unix(), step.Balance.Windows[0].ResetAt)

	_, err = plugin.CallParseBalance(ctx, hookCtx, nil, jsplugin.UpstreamResponse{Status: 500, Body: []byte("oops")})
	require.ErrorContains(t, err, "status 500")
	_, err = plugin.CallParseBalance(ctx, hookCtx, nil, jsplugin.UpstreamResponse{Status: 200, Body: []byte(`{}`)})
	require.ErrorContains(t, err, "response is empty")

	reset := time.Now().Add(90 * time.Second).UTC().Format(time.RFC3339)
	servers.mu.Lock()
	servers.quota = map[string]any{
		"copilot_plan":     "pro",
		"quota_reset_date": reset,
		"quota_snapshots": map[string]any{
			"chat": map[string]any{"entitlement": 1000, "remaining": 0},
		},
	}
	servers.mu.Unlock()
	exhausted, err := plugin.CallScheduled(ctx, jsplugin.ScheduledContext{CredentialContext: hookCtx, Reason: "timer", KeyStatus: "enabled"})
	require.NoError(t, err)
	assert.Equal(t, "auto_disabled", exhausted.KeyStatus)
	assert.Equal(t, "GitHub Copilot account quota is used up", exhausted.Notify["en"])
	assert.Equal(t, "GitHub Copilot 账号额度已用尽", exhausted.Notify["zh"])
	assert.InDelta(t, 90, exhausted.Next.Seconds(), 5)
	require.NotNil(t, exhausted.Balance)

	servers.mu.Lock()
	servers.quota = map[string]any{
		"copilot_plan": "pro",
		"quota_snapshots": map[string]any{
			"chat": map[string]any{"entitlement": 1000, "remaining": 1000},
		},
	}
	servers.mu.Unlock()
	restored, err := plugin.CallScheduled(ctx, jsplugin.ScheduledContext{CredentialContext: hookCtx, Reason: "timer", KeyStatus: "auto_disabled"})
	require.NoError(t, err)
	assert.Equal(t, "enabled", restored.KeyStatus)
	kept, err := plugin.CallScheduled(ctx, jsplugin.ScheduledContext{CredentialContext: hookCtx, Reason: "disabled", KeyStatus: "auto_disabled"})
	require.NoError(t, err)
	assert.Empty(t, kept.KeyStatus)
}

func TestClaudeProviderPluginDeclaresLoginAndBalance(t *testing.T) {
	source, err := builtinplugins.Source("claude")
	require.NoError(t, err)
	plugin, err := jsplugin.CompilePlugin(source, jsplugin.Options{})
	require.NoError(t, err)

	assert.True(t, plugin.Meta.HasProviderPart())
	assert.False(t, plugin.Meta.HasTaskPart())
	assert.Equal(t, "https://api.anthropic.com", plugin.Meta.BaseURL)
	assert.Contains(t, plugin.Meta.AllowedHosts, "platform.claude.com")
	upstreams := map[string]string{}
	for _, route := range plugin.Meta.Relay {
		upstreams[route.IncomingPath] = route.UpstreamPath
	}
	assert.Equal(t, map[string]string{
		"/v1/messages":              "/v1/messages",
		"/v1/messages/count_tokens": "/v1/messages/count_tokens",
	}, upstreams)
	for _, hook := range []string{"login", "refresh", "importCredential", "signRequest", "buildBalanceRequest", "parseBalance", "scheduled"} {
		assert.True(t, plugin.HasProviderHook(hook), hook)
	}
}

type claudeTestServer struct {
	*httptest.Server

	mu             sync.Mutex
	tokenRequests  []map[string]any
	tokenStatus    int
	refreshAccess  string
	refreshToken   string
	refreshExpires int
	usage          map[string]any
}

func newClaudeTestServer(t *testing.T) *claudeTestServer {
	t.Helper()
	server := &claudeTestServer{
		tokenStatus:    http.StatusOK,
		refreshAccess:  "claude-access-2",
		refreshToken:   "claude-refresh-2",
		refreshExpires: 7200,
		usage: map[string]any{
			"five_hour": map[string]any{
				"utilization": 42.5,
				"resets_at":   "2026-12-15T22:00:00Z",
			},
			"seven_day": map[string]any{
				"utilization": 20.0,
				"resets_at":   "2026-12-22T00:00:00Z",
			},
		},
	}
	server.Server = httptest.NewServer(http.HandlerFunc(server.handle))
	t.Cleanup(server.Close)
	return server
}

func (s *claudeTestServer) handle(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/api/oauth/usage" && r.Method == http.MethodGet {
		s.mu.Lock()
		usage := s.usage
		s.mu.Unlock()
		writeTestJSON(w, http.StatusOK, usage)
		return
	}
	if r.URL.Path != "/v1/oauth/token" {
		http.NotFound(w, r)
		return
	}
	var payload map[string]any
	if err := common.DecodeJson(r.Body, &payload); err != nil {
		http.Error(w, "bad json", http.StatusBadRequest)
		return
	}
	s.mu.Lock()
	s.tokenRequests = append(s.tokenRequests, payload)
	status := s.tokenStatus
	access := s.refreshAccess
	refresh := s.refreshToken
	expires := s.refreshExpires
	s.mu.Unlock()
	if status != http.StatusOK {
		writeTestJSON(w, status, map[string]any{"error": "invalid_grant"})
		return
	}
	grant, _ := payload["grant_type"].(string)
	if grant == "authorization_code" {
		writeTestJSON(w, http.StatusOK, map[string]any{
			"access_token":  "claude-access-1",
			"refresh_token": "claude-refresh-1",
			"expires_in":    3600,
			"account":       map[string]any{"uuid": "acct-claude", "email_address": "max@example.com", "subscription_type": "max"},
			"organization":  map[string]any{"uuid": "org-claude"},
		})
		return
	}
	writeTestJSON(w, http.StatusOK, map[string]any{
		"access_token":  access,
		"refresh_token": refresh,
		"expires_in":    expires,
	})
}

func (s *claudeTestServer) compilePlugin(t *testing.T) *jsplugin.LoadedPlugin {
	t.Helper()
	return compileBuiltinTestPlugin(t, "claude",
		"https://platform.claude.com", s.URL,
		"https://console.anthropic.com", s.URL,
	)
}

func TestClaudeProviderPluginLoginRefreshAndSign(t *testing.T) {
	server := newClaudeTestServer(t)
	plugin := server.compilePlugin(t)
	ctx := jsplugin.WithFetcher(context.Background(), codexHTTPFetcher())

	login := jsplugin.LoginContext{
		State:         "state-claude",
		CodeVerifier:  "verifier-claude",
		CodeChallenge: "challenge-claude",
	}
	started, err := plugin.CallLogin(ctx, "https://api.anthropic.com", login, nil, nil)
	require.NoError(t, err)
	require.Equal(t, jsplugin.LoginStepPaste, started.Type)
	authorize, err := url.Parse(started.URL)
	require.NoError(t, err)
	assert.Equal(t, "https://claude.ai/oauth/authorize", authorize.Scheme+"://"+authorize.Host+authorize.Path)
	query := authorize.Query()
	assert.Equal(t, "9d1c250a-e61b-44d9-88ed-5944d1962f5e", query.Get("client_id"))
	assert.Equal(t, "state-claude", query.Get("state"))
	assert.Equal(t, "challenge-claude", query.Get("code_challenge"))
	assert.Equal(t, "S256", query.Get("code_challenge_method"))
	assert.Equal(t, server.URL+"/oauth/code/callback", query.Get("redirect_uri"))
	assert.Contains(t, query.Get("scope"), "user:inference")

	done, err := plugin.CallLogin(ctx, "https://api.anthropic.com", login, nil, map[string]any{
		"callback": map[string]any{"code": "code-claude"},
	})
	require.NoError(t, err)
	require.Equal(t, jsplugin.LoginStepDone, done.Type)
	require.NotNil(t, done.Result)
	assert.Equal(t, "acct-claude", done.Result.AccountID)
	assert.Equal(t, "max@example.com", done.Result.Label)
	assert.Greater(t, done.Result.ExpiresAt, time.Now().Unix()+3500)
	var credential map[string]any
	require.NoError(t, common.Unmarshal(done.Result.Credential, &credential))
	assert.Equal(t, "claude-access-1", credential["access_token"])
	assert.Equal(t, "claude-refresh-1", credential["refresh_token"])
	assert.Equal(t, "acct-claude", credential["account_id"])
	assert.Equal(t, "max@example.com", credential["email"])
	assert.Equal(t, "org-claude", credential["organization_id"])
	assert.Equal(t, "max", credential["subscription_type"])
	require.Len(t, server.tokenRequests, 1)
	grant := server.tokenRequests[0]
	assert.Equal(t, "authorization_code", grant["grant_type"])
	assert.Equal(t, "code-claude", grant["code"])
	assert.Equal(t, "state-claude", grant["state"])
	assert.Equal(t, "verifier-claude", grant["code_verifier"])
	assert.Equal(t, "9d1c250a-e61b-44d9-88ed-5944d1962f5e", grant["client_id"])
	assert.Equal(t, server.URL+"/oauth/code/callback", grant["redirect_uri"])

	refreshed, err := plugin.CallRefresh(ctx, jsplugin.CredentialContext{Credential: done.Result.Credential})
	require.NoError(t, err)
	assert.False(t, refreshed.Relogin)
	assert.Equal(t, "max@example.com", refreshed.Label)
	var updated map[string]any
	require.NoError(t, common.Unmarshal(refreshed.Credential, &updated))
	assert.Equal(t, "claude-access-2", updated["access_token"])
	assert.Equal(t, "claude-refresh-2", updated["refresh_token"])
	assert.Equal(t, "acct-claude", updated["account_id"])
	assert.Equal(t, "claude-refresh-1", server.tokenRequests[1]["refresh_token"])

	server.mu.Lock()
	server.tokenStatus = http.StatusBadRequest
	server.mu.Unlock()
	relogin, err := plugin.CallRefresh(ctx, jsplugin.CredentialContext{Credential: refreshed.Credential})
	require.NoError(t, err)
	assert.True(t, relogin.Relogin)

	server.mu.Lock()
	server.tokenStatus = http.StatusBadGateway
	server.mu.Unlock()
	_, err = plugin.CallRefresh(ctx, jsplugin.CredentialContext{Credential: refreshed.Credential})
	require.ErrorContains(t, err, "status 502")

	server.mu.Lock()
	server.tokenStatus = http.StatusOK
	server.mu.Unlock()
	imported, err := plugin.CallImportCredential(ctx, "https://api.anthropic.com", nil, "refresh-claude-import")
	require.NoError(t, err)
	assert.False(t, imported.Relogin)
	assert.Equal(t, "Claude", imported.Label)
	assert.Greater(t, imported.ExpiresAt, time.Now().Unix()+7000)
	var importedCredential map[string]any
	require.NoError(t, common.Unmarshal(imported.Credential, &importedCredential))
	assert.Equal(t, "claude-access-2", importedCredential["access_token"])
	assert.Equal(t, "claude-refresh-2", importedCredential["refresh_token"])
	server.mu.Lock()
	require.NotEmpty(t, server.tokenRequests)
	lastGrant := server.tokenRequests[len(server.tokenRequests)-1]
	server.mu.Unlock()
	assert.Equal(t, "refresh_token", lastGrant["grant_type"])
	assert.Equal(t, "refresh-claude-import", lastGrant["refresh_token"])

	importedObject, err := plugin.CallImportCredential(ctx, "https://api.anthropic.com", nil, map[string]any{
		"access_token": "claude-access-object", "refresh_token": "refresh-object",
		"expires_at": time.Now().Add(time.Hour).Unix(), "account_id": "acct-object", "email": "object@example.com",
	})
	require.NoError(t, err)
	assert.Equal(t, "acct-object", importedObject.AccountID)
	assert.Equal(t, "object@example.com", importedObject.Label)
	require.NoError(t, common.Unmarshal(importedObject.Credential, &importedCredential))
	assert.Equal(t, "claude-access-object", importedCredential["access_token"])
	assert.Equal(t, "refresh-object", importedCredential["refresh_token"])

	signed, err := plugin.CallSignRequest(ctx, jsplugin.CredentialContext{Credential: refreshed.Credential}, "POST", "https://api.anthropic.com/v1/messages", map[string]string{
		"anthropic-beta": "claude-code-20250219",
	}, "")
	require.NoError(t, err)
	assert.Equal(t, "Bearer claude-access-2", signed.Headers["Authorization"])
	assert.Equal(t, "claude-code-20250219,oauth-2025-04-20", signed.Headers["anthropic-beta"])
	assert.Equal(t, "2023-06-01", signed.Headers["anthropic-version"])
	assert.Equal(t, "cli", signed.Headers["x-app"])
	assert.NotEmpty(t, signed.Headers["User-Agent"])

	signed, err = plugin.CallSignRequest(ctx, jsplugin.CredentialContext{Credential: refreshed.Credential}, "POST", "https://other.example/v1/messages", map[string]string{}, "")
	require.NoError(t, err)
	assert.Empty(t, signed.Headers)
}

func TestClaudeProviderPluginBalanceAndScheduled(t *testing.T) {
	server := newClaudeTestServer(t)
	plugin := server.compilePlugin(t)
	ctx := jsplugin.WithFetcher(context.Background(), codexHTTPFetcher())
	credential, err := common.Marshal(map[string]any{
		"access_token":  "claude-access-1",
		"refresh_token": "claude-refresh-1",
		"expires_at":    time.Now().Add(time.Hour).Unix(),
		"account_id":    "acct-claude",
		"email":         "max@example.com",
	})
	require.NoError(t, err)
	hookCtx := jsplugin.CredentialContext{BaseURL: server.URL, Credential: credential}

	request, err := plugin.CallBuildBalanceRequest(ctx, hookCtx)
	require.NoError(t, err)
	assert.Equal(t, "GET", request.Method)
	assert.Equal(t, "/api/oauth/usage", request.Path)

	body, err := common.Marshal(server.usage)
	require.NoError(t, err)
	step, err := plugin.CallParseBalance(ctx, hookCtx, nil, jsplugin.UpstreamResponse{
		Status:  200,
		Headers: map[string]string{"Content-Type": "application/json"},
		Body:    body,
	})
	require.NoError(t, err)
	require.NotNil(t, step.Balance)
	require.Len(t, step.Balance.Windows, 2)
	assert.Equal(t, "5-hour window", step.Balance.Windows[0].Name["en"])
	assert.Equal(t, "5 小时窗口", step.Balance.Windows[0].Name["zh"])
	assert.Equal(t, 42.5, step.Balance.Windows[0].Used)
	assert.Equal(t, 100.0, step.Balance.Windows[0].Limit)
	assert.Equal(t, "%", step.Balance.Windows[0].Unit)
	resetAt, err := time.Parse(time.RFC3339, "2026-12-15T22:00:00Z")
	require.NoError(t, err)
	assert.Equal(t, resetAt.Unix(), step.Balance.Windows[0].ResetAt)
	assert.Equal(t, "Weekly window", step.Balance.Windows[1].Name["en"])

	_, err = plugin.CallParseBalance(ctx, hookCtx, nil, jsplugin.UpstreamResponse{Status: 429, Body: []byte("slow down")})
	require.ErrorContains(t, err, "status 429")
	_, err = plugin.CallParseBalance(ctx, hookCtx, nil, jsplugin.UpstreamResponse{Status: 200, Body: []byte(`{}`)})
	require.ErrorContains(t, err, "response is empty")

	server.mu.Lock()
	server.usage["five_hour"] = map[string]any{
		"utilization": 100.0,
		"resets_at":   time.Now().Add(90 * time.Second).UTC().Format(time.RFC3339),
	}
	server.mu.Unlock()
	exhausted, err := plugin.CallScheduled(ctx, jsplugin.ScheduledContext{CredentialContext: hookCtx, Reason: "timer", KeyStatus: "enabled"})
	require.NoError(t, err)
	assert.Equal(t, "auto_disabled", exhausted.KeyStatus)
	assert.Equal(t, "Claude account quota is used up", exhausted.Notify["en"])
	assert.Equal(t, "Claude 账号额度已用尽", exhausted.Notify["zh"])
	assert.InDelta(t, 90, exhausted.Next.Seconds(), 5)
	require.NotNil(t, exhausted.Balance)

	server.mu.Lock()
	server.usage["five_hour"] = map[string]any{
		"utilization": 0.0,
		"resets_at":   time.Now().Add(2 * time.Hour).UTC().Format(time.RFC3339),
	}
	server.mu.Unlock()
	restored, err := plugin.CallScheduled(ctx, jsplugin.ScheduledContext{CredentialContext: hookCtx, Reason: "timer", KeyStatus: "auto_disabled"})
	require.NoError(t, err)
	assert.Equal(t, "enabled", restored.KeyStatus)
	kept, err := plugin.CallScheduled(ctx, jsplugin.ScheduledContext{CredentialContext: hookCtx, Reason: "disabled", KeyStatus: "auto_disabled"})
	require.NoError(t, err)
	assert.Empty(t, kept.KeyStatus)
}

func TestAPIKeyProviderPluginsLoginAndSign(t *testing.T) {
	cases := []struct {
		key       string
		baseURL   string
		path      string
		upstreams map[string]string
		headers   map[string]string
	}{
		{
			key:     "opencode-go",
			baseURL: "https://opencode.ai",
			path:    "/inference/go/openai/v1/chat/completions",
			upstreams: map[string]string{
				"/v1/chat/completions": "/inference/go/openai/v1/chat/completions",
				"/v1/responses":        "/inference/go/openai/v1/responses",
				"/v1/messages":         "/inference/go/anthropic/v1/messages",
			},
		},
		{
			key:     "zhipu-glm",
			baseURL: "https://open.bigmodel.cn",
			path:    "/api/coding/paas/v4/chat/completions",
			upstreams: map[string]string{
				"/v1/chat/completions": "/api/coding/paas/v4/chat/completions",
				"/v1/responses":        "/api/v1/responses",
				"/v1/messages":         "/api/anthropic/v1/messages",
			},
		},
		{
			key:     "ollama-cloud",
			baseURL: "https://ollama.com",
			path:    "/v1/chat/completions",
			upstreams: map[string]string{
				"/v1/chat/completions": "/v1/chat/completions",
				"/v1/responses":        "/v1/responses",
				"/v1/messages":         "/v1/messages",
				"/v1/models":           "/v1/models",
			},
		},
		{
			key:     "xai-api",
			baseURL: "https://api.x.ai",
			path:    "/v1/chat/completions",
			upstreams: map[string]string{
				"/v1/chat/completions": "/v1/chat/completions",
				"/v1/responses":        "/v1/responses",
				"/v1/models":           "/v1/models",
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.key, func(t *testing.T) {
			source, err := builtinplugins.Source(tc.key)
			require.NoError(t, err)
			plugin, err := jsplugin.CompilePlugin(source, jsplugin.Options{})
			require.NoError(t, err)
			assert.True(t, plugin.Meta.HasProviderPart())
			assert.False(t, plugin.Meta.HasTaskPart())
			assert.Equal(t, tc.baseURL, plugin.Meta.BaseURL)
			upstreams := map[string]string{}
			for _, route := range plugin.Meta.Relay {
				upstreams[route.IncomingPath] = route.UpstreamPath
			}
			for path, upstream := range tc.upstreams {
				assert.Equal(t, upstream, upstreams[path], path)
			}
			for _, hook := range []string{"login", "importCredential", "signRequest"} {
				assert.True(t, plugin.HasProviderHook(hook), hook)
			}

			ctx := context.Background()
			started, err := plugin.CallLogin(ctx, tc.baseURL, jsplugin.LoginContext{State: "state"}, nil, nil)
			require.NoError(t, err)
			require.Equal(t, jsplugin.LoginStepFields, started.Type)
			require.Len(t, started.Fields, 1)
			assert.Equal(t, "api_key", started.Fields[0].Name)
			assert.True(t, started.Fields[0].Required)
			assert.Equal(t, "password", started.Fields[0].Type)

			_, err = plugin.CallLogin(ctx, tc.baseURL, jsplugin.LoginContext{State: "state"}, nil, map[string]any{"fields": map[string]any{"api_key": " "}})
			require.Error(t, err)
			done, err := plugin.CallLogin(ctx, tc.baseURL, jsplugin.LoginContext{State: "state"}, nil, map[string]any{"fields": map[string]any{"api_key": "sk-key-12345678"}})
			require.NoError(t, err)
			require.Equal(t, jsplugin.LoginStepDone, done.Type)
			require.NotNil(t, done.Result)
			assert.Contains(t, done.Result.AccountID, tc.key+"-")
			assert.Equal(t, "API key ••••5678", done.Result.Label)
			var credential map[string]any
			require.NoError(t, common.Unmarshal(done.Result.Credential, &credential))
			assert.Equal(t, "sk-key-12345678", credential["api_key"])

			imported, err := plugin.CallImportCredential(ctx, tc.baseURL, nil, "  imported-key-5678  ")
			require.NoError(t, err)
			assert.Contains(t, imported.AccountID, tc.key+"-")
			assert.Equal(t, "API key ••••5678", imported.Label)
			var importedCredential map[string]any
			require.NoError(t, common.Unmarshal(imported.Credential, &importedCredential))
			assert.Equal(t, "imported-key-5678", importedCredential["api_key"])
			importedObject, err := plugin.CallImportCredential(ctx, tc.baseURL, nil, map[string]any{"api_key": "object-key-9012"})
			require.NoError(t, err)
			assert.Equal(t, "API key ••••9012", importedObject.Label)
			_, err = plugin.CallImportCredential(ctx, tc.baseURL, nil, "bad key")
			require.Error(t, err)

			signed, err := plugin.CallSignRequest(ctx, jsplugin.CredentialContext{
				BaseURL:    tc.baseURL,
				Credential: done.Result.Credential,
			}, "POST", tc.baseURL+tc.path, map[string]string{"Authorization": "Bearer client"}, "")
			require.NoError(t, err)
			assert.Equal(t, "Bearer sk-key-12345678", signed.Headers["Authorization"])
			for name, value := range tc.headers {
				assert.Equal(t, value, signed.Headers[name], name)
			}
			other, err := plugin.CallSignRequest(ctx, jsplugin.CredentialContext{BaseURL: tc.baseURL, Credential: done.Result.Credential}, "POST", "https://other.example/v1/chat/completions", map[string]string{}, "")
			require.NoError(t, err)
			assert.Empty(t, other.Headers)
		})
	}
}

func TestOllamaCloudBalanceAndScheduled(t *testing.T) {
	source, err := builtinplugins.Source("ollama-cloud")
	require.NoError(t, err)
	plugin, err := jsplugin.CompilePlugin(source, jsplugin.Options{})
	require.NoError(t, err)
	ctx := context.Background()
	credential, err := common.Marshal(map[string]any{"api_key": "sk-key-12345678"})
	require.NoError(t, err)
	hookCtx := jsplugin.CredentialContext{BaseURL: "https://ollama.com", Credential: credential}

	request, err := plugin.CallBuildBalanceRequest(ctx, hookCtx)
	require.NoError(t, err)
	assert.Equal(t, "GET", request.Method)
	assert.Equal(t, "/api/balance", request.Path)

	body, err := common.Marshal(map[string]any{
		"included": map[string]any{
			"balance_usd":   72.5,
			"allowance_usd": 100.0,
			"period":        map[string]any{"from": "2026-12-01T00:00:00Z", "until": "2027-01-01T00:00:00Z"},
			"session":       map[string]any{"remaining_percent": 75, "resets_at": "2026-12-15T22:00:00Z"},
		},
		"purchased": map[string]any{"balance_usd": 10.0},
	})
	require.NoError(t, err)
	step, err := plugin.CallParseBalance(ctx, hookCtx, nil, jsplugin.UpstreamResponse{
		Status:  200,
		Headers: map[string]string{"Content-Type": "application/json"},
		Body:    body,
	})
	require.NoError(t, err)
	require.NotNil(t, step.Balance)
	require.Len(t, step.Balance.Windows, 2)
	assert.Equal(t, "Session limit", step.Balance.Windows[0].Name["en"])
	assert.Equal(t, 25.0, step.Balance.Windows[0].Used)
	assert.Equal(t, 27.5, step.Balance.Windows[1].Used)
	assert.Equal(t, 100.0, step.Balance.Windows[1].Limit)
	assert.Equal(t, "USD", step.Balance.Windows[1].Unit)

	_, err = plugin.CallParseBalance(ctx, hookCtx, nil, jsplugin.UpstreamResponse{Status: 500, Body: []byte("oops")})
	require.ErrorContains(t, err, "status 500")
	_, err = plugin.CallParseBalance(ctx, hookCtx, nil, jsplugin.UpstreamResponse{Status: 200, Body: []byte(`{}`)})
	require.ErrorContains(t, err, "is empty")

	exhaustedResp := jsplugin.UpstreamResponse{Status: 200, Body: []byte(`{"included":{"allowance_usd":100,"balance_usd":0,"period":{"until":"2000-01-01T00:00:00Z"}},"purchased":{"balance_usd":0}}`)}
	step, err = plugin.CallParseBalance(ctx, hookCtx, nil, exhaustedResp)
	require.NoError(t, err)
	require.NotNil(t, step.Balance)
	assert.Equal(t, 100.0, step.Balance.Windows[0].Used)

	restoredResp := jsplugin.UpstreamResponse{Status: 200, Body: []byte(`{"included":{"allowance_usd":100,"balance_usd":100}}`)}
	step, err = plugin.CallParseBalance(ctx, hookCtx, nil, restoredResp)
	require.NoError(t, err)
	require.NotNil(t, step.Balance)
	assert.Equal(t, 0.0, step.Balance.Windows[0].Used)
}

type workbuddyTestServer struct {
	*httptest.Server
	domain         string
	mu             sync.Mutex
	tokenPending   int
	accountPending int
	refreshStatus  int
	refreshCode    int
}

func newWorkBuddyTestServer(t *testing.T, domain string) *workbuddyTestServer {
	t.Helper()
	server := &workbuddyTestServer{domain: domain, refreshStatus: http.StatusOK}
	server.Server = httptest.NewServer(http.HandlerFunc(server.handle))
	t.Cleanup(server.Close)
	return server
}

func (s *workbuddyTestServer) handle(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/v2/plugin/auth/state":
		if r.Method != http.MethodPost || r.Header.Get("X-No-Authorization") != "true" ||
			(r.URL.Query().Get("platform") != "workbuddy" && r.URL.Query().Get("platform") != "workbuddy-ai") {
			http.Error(w, "bad state request", http.StatusBadRequest)
			return
		}
		writeTestJSON(w, http.StatusOK, map[string]any{
			"code": 0,
			"data": map[string]any{"state": "state-1", "authUrl": "https://workbuddy.test/login"},
		})
	case "/v2/plugin/auth/token":
		if r.Method != http.MethodGet || r.URL.Query().Get("state") != "state-1" {
			http.Error(w, "bad token request", http.StatusBadRequest)
			return
		}
		s.mu.Lock()
		pending := s.tokenPending > 0
		if pending {
			s.tokenPending--
		}
		s.mu.Unlock()
		if pending {
			writeTestJSON(w, http.StatusOK, map[string]any{"code": 11217, "msg": "pending"})
			return
		}
		writeTestJSON(w, http.StatusOK, map[string]any{
			"code": 0,
			"data": map[string]any{
				"accessToken":      "wb-access-1",
				"refreshToken":     "wb-refresh-1",
				"expiresAt":        1900000000000,
				"refreshExpiresAt": 1900000000000,
				"domain":           s.domain,
				"tokenType":        "Bearer",
			},
		})
	case "/v2/plugin/login/account":
		if r.Method != http.MethodGet || r.URL.Query().Get("state") != "state-1" ||
			r.Header.Get("Authorization") != "Bearer wb-access-1" || r.Header.Get("X-Domain") != s.domain {
			http.Error(w, "bad account request", http.StatusBadRequest)
			return
		}
		s.mu.Lock()
		pending := s.accountPending > 0
		if pending {
			s.accountPending--
		}
		s.mu.Unlock()
		if pending {
			writeTestJSON(w, http.StatusOK, map[string]any{"code": 12151, "msg": "pending"})
			return
		}
		writeTestJSON(w, http.StatusOK, map[string]any{
			"code": 0,
			"data": map[string]any{
				"uid":            "wb-uid",
				"nickname":       "tester",
				"phoneNumber":    "",
				"enterpriseId":   "ent-1",
				"enterpriseName": "Team",
				"type":           "enterprise",
			},
		})
	case "/v2/plugin/auth/token/refresh":
		refreshToken := r.Header.Get("X-Refresh-Token")
		if r.Method != http.MethodPost ||
			(refreshToken != "wb-refresh-1" && refreshToken != "wb-refresh-2") ||
			r.Header.Get("X-Auth-Refresh-Source") != "plugin" || r.Header.Get("X-Domain") != s.domain ||
			r.Header.Get("X-Enterprise-Id") != "ent-1" || r.Header.Get("X-Tenant-Id") != "ent-1" {
			http.Error(w, "bad refresh request", http.StatusBadRequest)
			return
		}
		s.mu.Lock()
		status, code := s.refreshStatus, s.refreshCode
		s.mu.Unlock()
		if status != http.StatusOK || code != 0 {
			writeTestJSON(w, status, map[string]any{"code": code, "msg": "refresh token revoked"})
			return
		}
		writeTestJSON(w, http.StatusOK, map[string]any{
			"code": 0,
			"data": map[string]any{
				"accessToken":  "wb-access-2",
				"refreshToken": "wb-refresh-2",
				"expiresIn":    3600,
				"domain":       s.domain,
				"tokenType":    "Bearer",
			},
		})
	default:
		http.NotFound(w, r)
	}
}

func TestWorkBuddyProviderPluginsBrowserLoginRefreshAndSign(t *testing.T) {
	for _, tc := range []struct {
		key           string
		platform      string
		domain        string
		version       string
		userAgentPart string
	}{
		{"workbuddy", "workbuddy", "copilot.tencent.com", "5.13.1", "WorkBuddy/5.13.1 WorkBuddy/5.13.1 CLI/2.185.0"},
		{"workbuddy-ai", "workbuddy-ai", "www.workbuddy.ai", "5.12.4", "WorkBuddy/5.12.4 workbuddy-ai/5.12.4 CLI/2.181.0"},
	} {
		t.Run(tc.key, func(t *testing.T) {
			server := newWorkBuddyTestServer(t, tc.domain)
			plugin, err := jsplugin.CompilePlugin(mustBuiltinSource(t, tc.key), jsplugin.Options{Key: tc.key})
			require.NoError(t, err)
			assert.True(t, plugin.HasProviderHook("login"))
			assert.True(t, plugin.HasProviderHook("refresh"))
			assert.True(t, plugin.HasProviderHook("signRequest"))
			ctx := jsplugin.WithFetcher(context.Background(), codexHTTPFetcher())

			login := jsplugin.LoginContext{State: "flow-state", Nonce: "nonce-value", CodeVerifier: "verifier"}
			started, err := plugin.CallLogin(ctx, server.URL, login, nil, nil)
			require.NoError(t, err)
			require.Equal(t, jsplugin.LoginStepBrowser, started.Type)
			authorize, err := url.Parse(started.URL)
			require.NoError(t, err)
			assert.Equal(t, "workbuddy.test", authorize.Hostname())
			assert.Equal(t, tc.version, authorize.Query().Get("version"))
			assert.Len(t, authorize.Query().Get("loginSessionId"), 32)
			assert.Equal(t, 2, started.Interval)
			assert.Equal(t, 300, started.ExpiresIn)
			assert.NotEmpty(t, started.Hint["en"])
			assert.NotEmpty(t, started.Hint["zh"])
			require.NotEmpty(t, started.Session)

			server.mu.Lock()
			server.tokenPending = 1
			server.accountPending = 1
			server.mu.Unlock()
			login.Session = started.Session
			pending, err := plugin.CallLogin(ctx, server.URL, login, nil, map[string]any{"poll": true})
			require.NoError(t, err)
			require.Equal(t, jsplugin.LoginStepPending, pending.Type)
			require.NotEmpty(t, pending.Session)
			login.Session = pending.Session

			pending, err = plugin.CallLogin(ctx, server.URL, login, nil, map[string]any{"poll": true})
			require.NoError(t, err)
			require.Equal(t, jsplugin.LoginStepPending, pending.Type, "the account request is still pending")
			require.NotEmpty(t, pending.Session)
			var session struct {
				Stage string `json:"stage"`
			}
			require.NoError(t, common.Unmarshal(pending.Session, &session))
			assert.Equal(t, "account", session.Stage)
			login.Session = pending.Session

			done, err := plugin.CallLogin(ctx, server.URL, login, nil, map[string]any{"poll": true})
			require.NoError(t, err)
			require.Equal(t, jsplugin.LoginStepDone, done.Type)
			require.NotNil(t, done.Result)
			assert.Equal(t, tc.key+":wb-uid:ent-1", done.Result.AccountID)
			assert.Equal(t, "tester · Team", done.Result.Label)
			assert.EqualValues(t, 1900000000, done.Result.ExpiresAt)
			var credential map[string]any
			require.NoError(t, common.Unmarshal(done.Result.Credential, &credential))
			assert.Equal(t, "wb-access-1", credential["access_token"])
			assert.Equal(t, "wb-refresh-1", credential["refresh_token"])
			assert.EqualValues(t, 1900000000, credential["expires_at"])
			assert.Equal(t, tc.domain, credential["domain"])
			assert.Equal(t, "wb-uid", credential["uid"])
			assert.Equal(t, "ent-1", credential["enterprise_id"])
			assert.Equal(t, "Team", credential["enterprise_name"])
			assert.Equal(t, "browser", credential["source"])

			refreshed, err := plugin.CallRefresh(ctx, jsplugin.CredentialContext{BaseURL: server.URL, Credential: done.Result.Credential})
			require.NoError(t, err)
			assert.False(t, refreshed.Relogin)
			assert.Equal(t, "tester · Team", refreshed.Label)
			assert.Equal(t, tc.key+":wb-uid:ent-1", refreshed.AccountID)
			assert.Greater(t, refreshed.ExpiresAt, time.Now().Unix()+3500)
			var updated map[string]any
			require.NoError(t, common.Unmarshal(refreshed.Credential, &updated))
			assert.Equal(t, "wb-access-2", updated["access_token"])
			assert.Equal(t, "wb-refresh-2", updated["refresh_token"])
			assert.Equal(t, "wb-uid", updated["uid"])
			assert.Equal(t, "ent-1", updated["enterprise_id"])
			assert.Equal(t, tc.domain, updated["domain"])

			server.mu.Lock()
			server.refreshStatus = http.StatusUnauthorized
			server.mu.Unlock()
			relogin, err := plugin.CallRefresh(ctx, jsplugin.CredentialContext{BaseURL: server.URL, Credential: refreshed.Credential})
			require.NoError(t, err)
			assert.True(t, relogin.Relogin)

			server.mu.Lock()
			server.refreshStatus = http.StatusOK
			server.refreshCode = 12153
			server.mu.Unlock()
			relogin, err = plugin.CallRefresh(ctx, jsplugin.CredentialContext{BaseURL: server.URL, Credential: refreshed.Credential})
			require.NoError(t, err)
			assert.True(t, relogin.Relogin)

			server.mu.Lock()
			server.refreshCode = 0
			server.refreshStatus = http.StatusBadGateway
			server.mu.Unlock()
			_, err = plugin.CallRefresh(ctx, jsplugin.CredentialContext{BaseURL: server.URL, Credential: refreshed.Credential})
			require.ErrorContains(t, err, "status 502")

			signed, err := plugin.CallSignRequest(ctx, jsplugin.CredentialContext{BaseURL: server.URL, Credential: refreshed.Credential}, "POST", server.URL+"/v2/chat/completions", map[string]string{}, "")
			require.NoError(t, err)
			assert.Equal(t, "Bearer wb-access-2", signed.Headers["Authorization"])
			assert.Equal(t, "wb-uid", signed.Headers["X-User-Id"])
			assert.Equal(t, tc.domain, signed.Headers["X-Domain"])
			assert.Equal(t, "ent-1", signed.Headers["X-Enterprise-Id"])
			assert.Equal(t, "ent-1", signed.Headers["X-Tenant-Id"])
			assert.Equal(t, tc.userAgentPart, signed.Headers["User-Agent"])
			assert.Equal(t, "SaaS", signed.Headers["X-Product"])
			assert.Equal(t, tc.version, signed.Headers["X-IDE-Version"])
			assert.Empty(t, signed.Headers["X-API-Key"])

			staticKey := "sk-test-workbuddy-key-12345678"
			keyCredential, err := common.Marshal(map[string]any{"api_key": staticKey})
			require.NoError(t, err)
			signed, err = plugin.CallSignRequest(ctx, jsplugin.CredentialContext{BaseURL: server.URL, Credential: keyCredential}, "POST", server.URL+"/v2/chat/completions", map[string]string{}, "")
			require.NoError(t, err)
			assert.Equal(t, "Bearer "+staticKey, signed.Headers["Authorization"])
			assert.Equal(t, staticKey, signed.Headers["X-API-Key"])
			assert.Equal(t, "anonymous_12345678", signed.Headers["X-User-Id"])

			other, err := plugin.CallSignRequest(ctx, jsplugin.CredentialContext{BaseURL: server.URL, Credential: refreshed.Credential}, "POST", "https://other.example/v2/chat/completions", map[string]string{}, "")
			require.NoError(t, err)
			assert.Empty(t, other.Headers)
		})
	}
}

func mustBuiltinSource(t *testing.T, key string) string {
	t.Helper()
	source, err := builtinplugins.Source(key)
	require.NoError(t, err)
	return source
}

func TestAPIKeyProviderPluginsBalanceAndScheduled(t *testing.T) {
	t.Run("opencode-go", func(t *testing.T) {
		plugin := compileBuiltinTestPlugin(t, "opencode-go")
		credential, err := common.Marshal(map[string]any{"api_key": "sk-key-12345678"})
		require.NoError(t, err)
		hookCtx := jsplugin.CredentialContext{BaseURL: "https://opencode.ai", Credential: credential}
		ctx := jsplugin.WithFetcher(context.Background(), codexHTTPFetcher())

		assert.True(t, plugin.HasProviderHook("buildBalanceRequest"))
		assert.True(t, plugin.HasProviderHook("parseBalance"))
		assert.True(t, plugin.HasProviderHook("scheduled"))
		request, err := plugin.CallBuildBalanceRequest(ctx, hookCtx)
		require.NoError(t, err)
		assert.Equal(t, "GET", request.Method)
		assert.Equal(t, "/zen/go/v1/usage", request.Path)

		reset := time.Now().Add(90 * time.Second).UTC().Format(time.RFC3339)
		body, err := common.Marshal(map[string]any{
			"usage": map[string]any{
				"rolling": map[string]any{"status": "ok", "percent": 12.5, "resetsAt": reset},
				"weekly":  map[string]any{"status": "ok", "percent": 40, "resetsAt": reset},
				"monthly": map[string]any{"status": "ok", "percent": 7, "resetsAt": reset},
			},
		})
		require.NoError(t, err)
		step, err := plugin.CallParseBalance(ctx, hookCtx, nil, jsplugin.UpstreamResponse{Status: 200, Body: body})
		require.NoError(t, err)
		require.NotNil(t, step.Balance)
		require.Len(t, step.Balance.Windows, 3)
		assert.Equal(t, 12.5, step.Balance.Windows[0].Used)
		assert.Equal(t, 100.0, step.Balance.Windows[0].Limit)
		assert.Equal(t, "%", step.Balance.Windows[0].Unit)
		assert.Equal(t, "Session (5 hours)", step.Balance.Windows[0].Name["en"])
		assert.Equal(t, "5 小时额度", step.Balance.Windows[0].Name["zh"])
		parsedReset, err := time.Parse(time.RFC3339, reset)
		require.NoError(t, err)
		assert.Equal(t, parsedReset.Unix(), step.Balance.Windows[0].ResetAt)
		_, err = plugin.CallParseBalance(ctx, hookCtx, nil, jsplugin.UpstreamResponse{Status: 500, Body: []byte("oops")})
		require.ErrorContains(t, err, "status 500")
		_, err = plugin.CallParseBalance(ctx, hookCtx, nil, jsplugin.UpstreamResponse{Status: 200, Body: []byte(`{}`)})
		require.ErrorContains(t, err, "is empty")

		mode := "exhausted"
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet || r.URL.Path != "/zen/go/v1/usage" ||
				r.Header.Get("Authorization") != "Bearer sk-key-12345678" {
				http.Error(w, "bad usage request", http.StatusBadRequest)
				return
			}
			switch mode {
			case "auth":
				http.Error(w, "unauthorized", http.StatusUnauthorized)
			case "exhausted":
				writeTestJSON(w, http.StatusOK, map[string]any{
					"usage": map[string]any{
						"rolling": map[string]any{"status": "rate-limited", "percent": 80, "resetsAt": time.Now().Add(90 * time.Second).UTC().Format(time.RFC3339)},
						"weekly":  map[string]any{"status": "ok", "percent": 10, "resetsAt": time.Now().Add(time.Hour).UTC().Format(time.RFC3339)},
					},
				})
			default:
				writeTestJSON(w, http.StatusOK, map[string]any{
					"usage": map[string]any{
						"rolling": map[string]any{"status": "ok", "percent": 0, "resetsAt": time.Now().Add(time.Hour).UTC().Format(time.RFC3339)},
						"weekly":  map[string]any{"status": "ok", "percent": 0, "resetsAt": time.Now().Add(time.Hour).UTC().Format(time.RFC3339)},
					},
				})
			}
		}))
		t.Cleanup(server.Close)
		hookCtx.BaseURL = server.URL

		exhausted, err := plugin.CallScheduled(ctx, jsplugin.ScheduledContext{CredentialContext: hookCtx, Reason: "timer", KeyStatus: "enabled"})
		require.NoError(t, err)
		assert.Equal(t, "auto_disabled", exhausted.KeyStatus)
		assert.Equal(t, "OpenCode Go quota is used up", exhausted.Notify["en"])
		assert.Equal(t, "OpenCode Go 额度已用尽", exhausted.Notify["zh"])
		assert.InDelta(t, 90, exhausted.Next.Seconds(), 5)
		require.NotNil(t, exhausted.Balance)

		mode = "ok"
		restored, err := plugin.CallScheduled(ctx, jsplugin.ScheduledContext{CredentialContext: hookCtx, Reason: "timer", KeyStatus: "auto_disabled"})
		require.NoError(t, err)
		assert.Equal(t, "enabled", restored.KeyStatus)
		assert.Equal(t, "OpenCode Go quota is available again", restored.Notify["en"])
		kept, err := plugin.CallScheduled(ctx, jsplugin.ScheduledContext{CredentialContext: hookCtx, Reason: "disabled", KeyStatus: "auto_disabled"})
		require.NoError(t, err)
		assert.Empty(t, kept.KeyStatus)

		mode = "auth"
		rejected, err := plugin.CallScheduled(ctx, jsplugin.ScheduledContext{CredentialContext: hookCtx, Reason: "timer", KeyStatus: "enabled"})
		require.NoError(t, err)
		assert.Equal(t, "auto_disabled", rejected.KeyStatus)
		assert.Equal(t, "OpenCode Go API key was rejected", rejected.Notify["en"])
	})

	t.Run("zhipu-glm", func(t *testing.T) {
		plugin := compileBuiltinTestPlugin(t, "zhipu-glm")
		credential, err := common.Marshal(map[string]any{"api_key": "sk-key-12345678"})
		require.NoError(t, err)
		hookCtx := jsplugin.CredentialContext{BaseURL: "https://open.bigmodel.cn", Credential: credential}
		ctx := jsplugin.WithFetcher(context.Background(), codexHTTPFetcher())

		assert.True(t, plugin.HasProviderHook("scheduled"))
		request, err := plugin.CallBuildBalanceRequest(ctx, hookCtx)
		require.NoError(t, err)
		assert.Equal(t, "GET", request.Method)
		assert.Equal(t, "/api/monitor/usage/quota/limit", request.Path)
		signed, err := plugin.CallSignRequest(ctx, hookCtx, "GET", "https://open.bigmodel.cn/api/monitor/usage/quota/limit", map[string]string{}, "")
		require.NoError(t, err)
		assert.Equal(t, "sk-key-12345678", signed.Headers["Authorization"])
		assert.Empty(t, signed.Headers["x-api-key"])

		resetMs := time.Now().Add(90 * time.Second).Truncate(time.Second).UnixMilli()
		body, err := common.Marshal(map[string]any{
			"code":    200,
			"success": true,
			"data": map[string]any{
				"level": "pro",
				"limits": []map[string]any{
					{"type": "TOKENS_LIMIT", "unit": 3, "number": 5, "percentage": 42.5, "nextResetTime": resetMs},
					{"type": "TOKENS_LIMIT", "unit": 6, "number": 1, "percentage": 10},
					{"type": "TIME_LIMIT", "unit": 5, "number": 1, "percentage": 0, "usage": 100, "remaining": 100},
					{"type": "UNKNOWN", "unit": 3, "number": 5, "percentage": 100},
				},
			},
		})
		require.NoError(t, err)
		step, err := plugin.CallParseBalance(ctx, hookCtx, nil, jsplugin.UpstreamResponse{Status: 200, Body: body})
		require.NoError(t, err)
		require.NotNil(t, step.Balance)
		require.Len(t, step.Balance.Windows, 3)
		assert.Equal(t, "5-hour prompt quota", step.Balance.Windows[0].Name["en"])
		assert.Equal(t, "5 小时提示词额度", step.Balance.Windows[0].Name["zh"])
		assert.Equal(t, 42.5, step.Balance.Windows[0].Used)
		assert.Equal(t, 100.0, step.Balance.Windows[0].Limit)
		assert.Equal(t, "%", step.Balance.Windows[0].Unit)
		assert.Equal(t, resetMs/1000, step.Balance.Windows[0].ResetAt)
		assert.Equal(t, "Weekly prompt quota", step.Balance.Windows[1].Name["en"])
		assert.Equal(t, "Monthly tool quota", step.Balance.Windows[2].Name["en"])
		_, err = plugin.CallParseBalance(ctx, hookCtx, nil, jsplugin.UpstreamResponse{Status: 200, Body: []byte(`{"code":401,"msg":"bad key","success":false}`)})
		require.ErrorContains(t, err, "bad key")
		_, err = plugin.CallParseBalance(ctx, hookCtx, nil, jsplugin.UpstreamResponse{Status: 200, Body: []byte(`{"code":200,"data":{"limits":[]}}`)})
		require.ErrorContains(t, err, "no readable limits")

		mode := "exhausted"
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet || r.URL.Path != "/api/monitor/usage/quota/limit" ||
				r.Header.Get("Authorization") != "sk-key-12345678" {
				http.Error(w, "bad quota request", http.StatusBadRequest)
				return
			}
			switch mode {
			case "auth":
				http.Error(w, "unauthorized", http.StatusUnauthorized)
			case "exhausted":
				writeTestJSON(w, http.StatusOK, map[string]any{
					"code": 200, "success": true,
					"data": map[string]any{"limits": []map[string]any{
						{"type": "TOKENS_LIMIT", "unit": 3, "number": 5, "percentage": 100, "nextResetTime": time.Now().Add(90 * time.Second).UnixMilli()},
					}},
				})
			default:
				writeTestJSON(w, http.StatusOK, map[string]any{
					"code": 200, "success": true,
					"data": map[string]any{"limits": []map[string]any{
						{"type": "TOKENS_LIMIT", "unit": 3, "number": 5, "percentage": 0, "nextResetTime": time.Now().Add(time.Hour).UnixMilli()},
					}},
				})
			}
		}))
		t.Cleanup(server.Close)
		hookCtx.BaseURL = server.URL

		exhausted, err := plugin.CallScheduled(ctx, jsplugin.ScheduledContext{CredentialContext: hookCtx, Reason: "timer", KeyStatus: "enabled"})
		require.NoError(t, err)
		assert.Equal(t, "auto_disabled", exhausted.KeyStatus)
		assert.Equal(t, "Zhipu GLM account quota is used up", exhausted.Notify["en"])
		assert.Equal(t, "智谱 GLM 账号额度已用尽", exhausted.Notify["zh"])
		assert.InDelta(t, 90, exhausted.Next.Seconds(), 5)

		mode = "ok"
		restored, err := plugin.CallScheduled(ctx, jsplugin.ScheduledContext{CredentialContext: hookCtx, Reason: "timer", KeyStatus: "auto_disabled"})
		require.NoError(t, err)
		assert.Equal(t, "enabled", restored.KeyStatus)
		assert.Equal(t, "Zhipu GLM account quota is available again", restored.Notify["en"])

		mode = "auth"
		rejected, err := plugin.CallScheduled(ctx, jsplugin.ScheduledContext{CredentialContext: hookCtx, Reason: "timer", KeyStatus: "enabled"})
		require.NoError(t, err)
		assert.Equal(t, "auto_disabled", rejected.KeyStatus)
		assert.Equal(t, "Zhipu GLM API key was rejected", rejected.Notify["en"])
	})

	t.Run("xai-api", func(t *testing.T) {
		plugin := compileBuiltinTestPlugin(t, "xai-api")
		credential, err := common.Marshal(map[string]any{"api_key": "sk-key-12345678"})
		require.NoError(t, err)
		hookCtx := jsplugin.CredentialContext{BaseURL: "https://api.x.ai", Credential: credential}
		ctx := jsplugin.WithFetcher(context.Background(), codexHTTPFetcher())

		assert.True(t, plugin.HasProviderHook("scheduled"))
		request, err := plugin.CallBuildBalanceRequest(ctx, hookCtx)
		require.NoError(t, err)
		assert.Equal(t, "GET", request.Method)
		assert.Equal(t, "/v1/api-key", request.Path)

		body, err := common.Marshal(map[string]any{
			"id":                "key-1",
			"name":              "test",
			"remaining_balance": 42.5,
			"spent_balance":     7.5,
			"total_granted":     50.0,
			"allowed_models":    []string{"grok-4"},
		})
		require.NoError(t, err)
		step, err := plugin.CallParseBalance(ctx, hookCtx, nil, jsplugin.UpstreamResponse{Status: 200, Body: body})
		require.NoError(t, err)
		require.NotNil(t, step.Balance)
		require.NotNil(t, step.Balance.Amount)
		assert.Equal(t, 42.5, *step.Balance.Amount)
		assert.Equal(t, "USD", step.Balance.Currency)
		require.Len(t, step.Balance.Windows, 1)
		assert.Equal(t, 7.5, step.Balance.Windows[0].Used)
		assert.Equal(t, 50.0, step.Balance.Windows[0].Limit)
		assert.Equal(t, "USD", step.Balance.Windows[0].Unit)
		assert.Equal(t, "Credits", step.Balance.Windows[0].Name["en"])
		_, err = plugin.CallParseBalance(ctx, hookCtx, nil, jsplugin.UpstreamResponse{Status: 500, Body: []byte("oops")})
		require.ErrorContains(t, err, "status 500")
		_, err = plugin.CallParseBalance(ctx, hookCtx, nil, jsplugin.UpstreamResponse{Status: 200, Body: []byte(`{}`)})
		require.ErrorContains(t, err, "is empty")

		mode := "exhausted"
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet || r.URL.Path != "/v1/api-key" ||
				r.Header.Get("Authorization") != "Bearer sk-key-12345678" {
				http.Error(w, "bad key request", http.StatusBadRequest)
				return
			}
			switch mode {
			case "auth":
				http.Error(w, "unauthorized", http.StatusUnauthorized)
			case "exhausted":
				writeTestJSON(w, http.StatusOK, map[string]any{"remaining_balance": 0, "spent_balance": 50, "total_granted": 50})
			default:
				writeTestJSON(w, http.StatusOK, map[string]any{"remaining_balance": 50, "spent_balance": 0, "total_granted": 50})
			}
		}))
		t.Cleanup(server.Close)
		hookCtx.BaseURL = server.URL

		exhausted, err := plugin.CallScheduled(ctx, jsplugin.ScheduledContext{CredentialContext: hookCtx, Reason: "timer", KeyStatus: "enabled"})
		require.NoError(t, err)
		assert.Equal(t, "auto_disabled", exhausted.KeyStatus)
		assert.Equal(t, "xAI account credits are used up", exhausted.Notify["en"])
		assert.Equal(t, "xAI 账号额度已用尽", exhausted.Notify["zh"])

		mode = "ok"
		restored, err := plugin.CallScheduled(ctx, jsplugin.ScheduledContext{CredentialContext: hookCtx, Reason: "timer", KeyStatus: "auto_disabled"})
		require.NoError(t, err)
		assert.Equal(t, "enabled", restored.KeyStatus)
		assert.Equal(t, "xAI account credits are available again", restored.Notify["en"])

		mode = "auth"
		rejected, err := plugin.CallScheduled(ctx, jsplugin.ScheduledContext{CredentialContext: hookCtx, Reason: "timer", KeyStatus: "enabled"})
		require.NoError(t, err)
		assert.Equal(t, "auto_disabled", rejected.KeyStatus)
		assert.Equal(t, "xAI API key was rejected", rejected.Notify["en"])
	})
}

func TestWorkBuddyProviderPluginsBalanceAndScheduled(t *testing.T) {
	for _, tc := range []struct {
		key            string
		domain         string
		useUpNotify    string
		rejectedNotify string
	}{
		{"workbuddy", "copilot.tencent.com", "WorkBuddy account credits are used up", "WorkBuddy account sign-in was rejected"},
		{"workbuddy-ai", "www.workbuddy.ai", "WorkBuddy AI account credits are used up", "WorkBuddy AI account sign-in was rejected"},
	} {
		t.Run(tc.key, func(t *testing.T) {
			plugin := compileBuiltinTestPlugin(t, tc.key)
			credential, err := common.Marshal(map[string]any{
				"access_token":  "wb-access-1",
				"refresh_token": "wb-refresh-1",
				"expires_at":    1900000000,
				"uid":           "wb-uid",
				"enterprise_id": "ent-1",
				"domain":        tc.domain,
				"account_id":    tc.key + ":wb-uid:ent-1",
				"label":         "tester · Team",
			})
			require.NoError(t, err)
			hookCtx := jsplugin.CredentialContext{BaseURL: "https://" + tc.domain, Credential: credential}
			ctx := jsplugin.WithFetcher(context.Background(), codexHTTPFetcher())

			assert.True(t, plugin.HasProviderHook("buildBalanceRequest"))
			assert.True(t, plugin.HasProviderHook("parseBalance"))
			assert.True(t, plugin.HasProviderHook("scheduled"))
			request, err := plugin.CallBuildBalanceRequest(ctx, hookCtx)
			require.NoError(t, err)
			assert.Equal(t, "POST", request.Method)
			assert.Equal(t, "/billing/meter/get-user-resource-summary", request.Path)
			assert.Equal(t, "{}", string(request.Body))
			assert.Equal(t, "wb-uid", request.Headers["X-Account-Uid"])

			body, err := common.Marshal(map[string]any{
				"code": 0,
				"data": map[string]any{
					"Packages": []map[string]any{
						{"CycleTotalCapacity": 1000, "CycleRemainCapacity": 250, "CycleUsedCapacity": 750, "CapacityUnit": "credits"},
					},
					"SubscriptionPackageName": "Pro",
					"IsPaidUser":              true,
				},
			})
			require.NoError(t, err)
			step, err := plugin.CallParseBalance(ctx, hookCtx, nil, jsplugin.UpstreamResponse{Status: 200, Body: body})
			require.NoError(t, err)
			require.NotNil(t, step.Balance)
			require.Len(t, step.Balance.Windows, 1)
			assert.Equal(t, "Credits", step.Balance.Windows[0].Name["en"])
			assert.Equal(t, "积分", step.Balance.Windows[0].Name["zh"])
			assert.Equal(t, 750.0, step.Balance.Windows[0].Used)
			assert.Equal(t, 1000.0, step.Balance.Windows[0].Limit)
			assert.Equal(t, "credits", step.Balance.Windows[0].Unit)

			fallbackBody, err := common.Marshal(map[string]any{
				"TotalCredits": "120",
				"CreditGroups": map[string]any{"plan_base": 100, "plan_bonus": 20},
			})
			require.NoError(t, err)
			step, err = plugin.CallParseBalance(ctx, hookCtx, nil, jsplugin.UpstreamResponse{Status: 200, Body: fallbackBody})
			require.NoError(t, err)
			require.NotNil(t, step.Balance)
			require.Len(t, step.Balance.Windows, 1)
			assert.Equal(t, "Remaining credits", step.Balance.Windows[0].Name["en"])
			assert.Equal(t, 120.0, step.Balance.Windows[0].Limit)
			_, err = plugin.CallParseBalance(ctx, hookCtx, nil, jsplugin.UpstreamResponse{Status: 500, Body: []byte("oops")})
			require.ErrorContains(t, err, "status 500")
			_, err = plugin.CallParseBalance(ctx, hookCtx, nil, jsplugin.UpstreamResponse{Status: 200, Body: []byte(`{}`)})
			require.ErrorContains(t, err, "is empty")

			mode := "exhausted"
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost || r.URL.Path != "/billing/meter/get-user-resource-summary" ||
					r.Header.Get("Authorization") != "Bearer wb-access-1" ||
					r.Header.Get("X-Domain") != tc.domain || r.Header.Get("X-User-Id") != "wb-uid" ||
					r.Header.Get("X-Account-Uid") != "wb-uid" || r.Header.Get("X-Enterprise-Id") != "ent-1" {
					http.Error(w, "bad billing request", http.StatusBadRequest)
					return
				}
				switch mode {
				case "auth":
					http.Error(w, "unauthorized", http.StatusUnauthorized)
				case "exhausted":
					writeTestJSON(w, http.StatusOK, map[string]any{
						"code": 0,
						"data": map[string]any{"Packages": []map[string]any{
							{"CycleTotalCapacity": 1000, "CycleRemainCapacity": 0, "CycleUsedCapacity": 1000},
						}},
					})
				default:
					writeTestJSON(w, http.StatusOK, map[string]any{
						"code": 0,
						"data": map[string]any{"Packages": []map[string]any{
							{"CycleTotalCapacity": 1000, "CycleRemainCapacity": 250, "CycleUsedCapacity": 750},
						}},
					})
				}
			}))
			t.Cleanup(server.Close)
			hookCtx.BaseURL = server.URL

			exhausted, err := plugin.CallScheduled(ctx, jsplugin.ScheduledContext{CredentialContext: hookCtx, Reason: "timer", KeyStatus: "enabled"})
			require.NoError(t, err)
			assert.Equal(t, "auto_disabled", exhausted.KeyStatus)
			assert.Equal(t, tc.useUpNotify, exhausted.Notify["en"])
			require.NotNil(t, exhausted.Balance)

			mode = "ok"
			restored, err := plugin.CallScheduled(ctx, jsplugin.ScheduledContext{CredentialContext: hookCtx, Reason: "timer", KeyStatus: "auto_disabled"})
			require.NoError(t, err)
			assert.Equal(t, "enabled", restored.KeyStatus)

			mode = "auth"
			rejected, err := plugin.CallScheduled(ctx, jsplugin.ScheduledContext{CredentialContext: hookCtx, Reason: "timer", KeyStatus: "enabled"})
			require.NoError(t, err)
			assert.Equal(t, "auto_disabled", rejected.KeyStatus)
			assert.Equal(t, tc.rejectedNotify, rejected.Notify["en"])
		})
	}
}
