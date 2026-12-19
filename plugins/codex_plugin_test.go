package plugins_test

import (
	"context"
	"encoding/base64"
	"io"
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

const codexTestClientID = "app_EMoamEEZ73f0CkXaXp7hrann"

type codexTestAuthServer struct {
	*httptest.Server

	mu               sync.Mutex
	deviceDisabled   bool
	devicePending    int
	devicePolls      int
	tokenGrants      []map[string]string
	expectedVerifier string
	expectedRedirect string
	refreshInvalid   bool
	refreshFail      bool
}

func newCodexTestAuthServer(t *testing.T) *codexTestAuthServer {
	t.Helper()
	server := &codexTestAuthServer{}
	server.Server = httptest.NewServer(http.HandlerFunc(server.handle))
	t.Cleanup(server.Close)
	return server
}

func codexTestJWT(t *testing.T, claims map[string]any) string {
	t.Helper()
	return codexJWT(claims)
}

func codexJWT(claims map[string]any) string {
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"none","typ":"JWT"}`))
	payload, err := common.Marshal(claims)
	if err != nil {
		panic(err)
	}
	return header + "." + base64.RawURLEncoding.EncodeToString(payload) + ".sig"
}

func codexTestTokens(accessExp int64, refresh string) map[string]any {
	idToken := codexJWT(map[string]any{
		"email": "dev@example.com",
		"https://api.openai.com/auth": map[string]any{
			"chatgpt_account_id": "acct-dev",
			"chatgpt_plan_type":  "plus",
		},
	})
	return map[string]any{
		"access_token":  codexJWT(map[string]any{"exp": accessExp}),
		"refresh_token": refresh,
		"id_token":      idToken,
	}
}

func (s *codexTestAuthServer) handle(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/api/accounts/deviceauth/usercode":
		s.mu.Lock()
		disabled := s.deviceDisabled
		s.mu.Unlock()
		if disabled {
			http.Error(w, "unsupported", http.StatusNotFound)
			return
		}
		writeCodexJSON(w, http.StatusOK, map[string]any{
			"device_auth_id": "dev-1",
			"user_code":      "ABCD-EFGH",
			"interval":       "1",
		})
	case "/api/accounts/deviceauth/token":
		s.mu.Lock()
		s.devicePolls++
		pending := s.devicePending > 0
		if pending {
			s.devicePending--
		}
		s.mu.Unlock()
		if pending {
			writeCodexJSON(w, http.StatusForbidden, map[string]any{"error": "authorization_pending"})
			return
		}
		writeCodexJSON(w, http.StatusOK, map[string]any{
			"authorization_code": "code-device",
			"code_challenge":     "challenge",
			"code_verifier":      "verifier-device",
		})
	case "/oauth/token":
		s.tokenEndpoint(w, r)
	default:
		http.NotFound(w, r)
	}
}

func (s *codexTestAuthServer) tokenEndpoint(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, "read failed", http.StatusBadRequest)
		return
	}
	grant := map[string]string{}
	if strings.HasPrefix(r.Header.Get("Content-Type"), "application/x-www-form-urlencoded") {
		values, parseErr := url.ParseQuery(string(body))
		if parseErr != nil {
			writeCodexJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_request"})
			return
		}
		for name := range values {
			grant[name] = values.Get(name)
		}
	} else if err := common.Unmarshal(body, &grant); err != nil {
		writeCodexJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_request"})
		return
	}
	s.mu.Lock()
	s.tokenGrants = append(s.tokenGrants, grant)
	invalid, fail := s.refreshInvalid, s.refreshFail
	verifier, redirect := s.expectedVerifier, s.expectedRedirect
	s.mu.Unlock()
	switch grant["grant_type"] {
	case "authorization_code":
		if grant["client_id"] != codexTestClientID || grant["code_verifier"] != verifier || grant["redirect_uri"] != redirect {
			writeCodexJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_grant"})
			return
		}
		writeCodexJSON(w, http.StatusOK, codexTestTokens(1900000000, "refresh-1"))
	case "refresh_token":
		if fail {
			writeCodexJSON(w, http.StatusBadGateway, map[string]any{"error": "temporarily_unavailable"})
			return
		}
		if invalid {
			writeCodexJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_grant"})
			return
		}
		if grant["client_id"] != codexTestClientID || grant["refresh_token"] == "" {
			writeCodexJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_request"})
			return
		}
		writeCodexJSON(w, http.StatusOK, codexTestTokens(1900003600, "refresh-2"))
	default:
		writeCodexJSON(w, http.StatusBadRequest, map[string]any{"error": "unsupported_grant_type"})
	}
}

func writeCodexJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	encoded, _ := common.Marshal(value)
	_, _ = w.Write(encoded)
}

// codexHTTPFetcher sends utils.fetch requests to the test servers over HTTP.
func codexHTTPFetcher() jsplugin.Fetcher {
	return func(ctx context.Context, request jsplugin.FetchRequest) (jsplugin.FetchResponse, error) {
		httpRequest, err := http.NewRequestWithContext(ctx, request.Method, request.URL, strings.NewReader(request.Body))
		if err != nil {
			return jsplugin.FetchResponse{}, err
		}
		for name, value := range request.Headers {
			httpRequest.Header.Set(name, value)
		}
		response, err := http.DefaultClient.Do(httpRequest)
		if err != nil {
			return jsplugin.FetchResponse{}, err
		}
		defer response.Body.Close()
		responseBody, err := io.ReadAll(response.Body)
		if err != nil {
			return jsplugin.FetchResponse{}, err
		}
		headers := make(map[string]string, len(response.Header))
		for name := range response.Header {
			headers[name] = response.Header.Get(name)
		}
		return jsplugin.FetchResponse{Status: response.StatusCode, Headers: headers, Body: responseBody}, nil
	}
}

// compileTestCodexPlugin compiles the built-in plugin with its fixed auth host
// pointed at the test server, since the real host is not reachable in tests.
func compileTestCodexPlugin(t *testing.T, authURL string) *jsplugin.LoadedPlugin {
	t.Helper()
	source, err := builtinplugins.Source("codex")
	require.NoError(t, err)
	if authURL != "" {
		source = strings.ReplaceAll(source, "https://auth.openai.com", authURL)
	}
	plugin, err := jsplugin.CompilePlugin(source, jsplugin.Options{})
	require.NoError(t, err)
	return plugin
}

func TestCodexPluginDeclaresProviderPart(t *testing.T) {
	source, err := builtinplugins.Source("codex")
	require.NoError(t, err)
	plugin, err := jsplugin.CompilePlugin(source, jsplugin.Options{})
	require.NoError(t, err)

	assert.Equal(t, "1.1.0", plugin.Meta.Version)
	assert.True(t, plugin.Meta.HasProviderPart())
	assert.False(t, plugin.Meta.HasTaskPart())
	assert.Equal(t, "https://chatgpt.com", plugin.Meta.BaseURL)
	assert.Contains(t, plugin.Meta.AllowedHosts, "auth.openai.com")
	require.Len(t, plugin.Meta.Relay, 6)
	upstreams := map[string]string{}
	for _, route := range plugin.Meta.Relay {
		upstreams[route.IncomingPath] = route.UpstreamPath
	}
	assert.Equal(t, map[string]string{
		"/v1/responses":          "/backend-api/codex/responses",
		"/v1/responses/compact":  "/backend-api/codex/responses/compact",
		"/v1/alpha/search":       "/backend-api/codex/alpha/search",
		"/v1/models":             "/backend-api/codex/models",
		"/v1/images/generations": "/backend-api/codex/responses",
		"/v1/images/edits":       "/backend-api/codex/responses",
	}, upstreams)
	for _, hook := range []string{"login", "refresh", "signRequest", "prepareRequest", "buildBalanceRequest", "parseBalance", "scheduled"} {
		assert.True(t, plugin.HasProviderHook(hook), hook)
	}
}

func TestCodexPluginDeviceLogin(t *testing.T) {
	server := newCodexTestAuthServer(t)
	server.devicePending = 1
	server.expectedVerifier = "verifier-device"
	// The plugin's fixed redirect URI is rewritten with the auth host, so the
	// test server sees the rewritten value; the verifier and form fields are
	// what this test asserts.
	server.expectedRedirect = server.URL + "/deviceauth/callback"
	plugin := compileTestCodexPlugin(t, server.URL)
	ctx := jsplugin.WithFetcher(context.Background(), codexHTTPFetcher())

	login := jsplugin.LoginContext{State: "state-1", Nonce: "nonce-1", CodeVerifier: "verifier-host", CodeChallenge: "challenge-host"}
	started, err := plugin.CallLogin(ctx, "https://chatgpt.com", login, nil, nil)
	require.NoError(t, err)
	require.Equal(t, jsplugin.LoginStepDevice, started.Type)
	assert.Equal(t, "ABCD-EFGH", started.UserCode)
	assert.Equal(t, server.URL+"/codex/device", started.VerificationURI)
	assert.Equal(t, 1, started.Interval)
	assert.Equal(t, 900, started.ExpiresIn)
	require.NotEmpty(t, started.Session)

	login.Session = started.Session
	pending, err := plugin.CallLogin(ctx, "https://chatgpt.com", login, nil, map[string]any{"poll": true})
	require.NoError(t, err)
	assert.Equal(t, jsplugin.LoginStepPending, pending.Type)

	done, err := plugin.CallLogin(ctx, "https://chatgpt.com", login, nil, map[string]any{"poll": true})
	require.NoError(t, err)
	require.Equal(t, jsplugin.LoginStepDone, done.Type)
	require.NotNil(t, done.Result)
	assert.Equal(t, "acct-dev", done.Result.AccountID)
	assert.Equal(t, "dev@example.com", done.Result.Label)
	assert.EqualValues(t, 1900000000, done.Result.ExpiresAt)
	assert.Equal(t, "Bearer "+codexTestJWT(t, map[string]any{"exp": 1900000000}), done.Result.Headers["Authorization"])
	assert.Equal(t, "acct-dev", done.Result.Headers["chatgpt-account-id"])
	var credential map[string]any
	require.NoError(t, common.Unmarshal(done.Result.Credential, &credential))
	assert.Equal(t, "acct-dev", credential["account_id"])
	assert.Equal(t, "dev@example.com", credential["email"])
	assert.Equal(t, "plus", credential["plan_type"])
	assert.Equal(t, "refresh-1", credential["refresh_token"])
	assert.NotEmpty(t, credential["id_token"])
	require.Len(t, server.tokenGrants, 1)
	grant := server.tokenGrants[0]
	assert.Equal(t, "authorization_code", grant["grant_type"])
	assert.Equal(t, codexTestClientID, grant["client_id"])
	assert.Equal(t, "code-device", grant["code"])
	assert.Equal(t, "verifier-device", grant["code_verifier"])
	assert.Equal(t, server.URL+"/deviceauth/callback", grant["redirect_uri"])
}

func TestCodexPluginLoginPasteFallback(t *testing.T) {
	server := newCodexTestAuthServer(t)
	server.deviceDisabled = true
	server.expectedVerifier = "verifier-host"
	server.expectedRedirect = "http://127.0.0.1:1455/auth/callback"
	plugin := compileTestCodexPlugin(t, server.URL)
	ctx := jsplugin.WithFetcher(context.Background(), codexHTTPFetcher())

	login := jsplugin.LoginContext{State: "state-1", Nonce: "nonce-1", CodeVerifier: "verifier-host", CodeChallenge: "challenge-host"}
	started, err := plugin.CallLogin(ctx, "https://chatgpt.com", login, nil, nil)
	require.NoError(t, err)
	require.Equal(t, jsplugin.LoginStepPaste, started.Type)
	authorize, err := url.Parse(started.URL)
	require.NoError(t, err)
	assert.Equal(t, server.URL+"/oauth/authorize", authorize.Scheme+"://"+authorize.Host+authorize.Path)
	query := authorize.Query()
	assert.Equal(t, "code", query.Get("response_type"))
	assert.Equal(t, codexTestClientID, query.Get("client_id"))
	assert.Equal(t, "http://127.0.0.1:1455/auth/callback", query.Get("redirect_uri"))
	assert.Equal(t, "state-1", query.Get("state"))
	assert.Equal(t, "challenge-host", query.Get("code_challenge"))
	assert.Equal(t, "S256", query.Get("code_challenge_method"))
	assert.Contains(t, query.Get("scope"), "offline_access")

	login.Session = started.Session
	done, err := plugin.CallLogin(ctx, "https://chatgpt.com", login, nil, map[string]any{
		"callback": map[string]any{"code": "code-paste", "state": "state-1"},
	})
	require.NoError(t, err)
	require.Equal(t, jsplugin.LoginStepDone, done.Type)
	require.NotNil(t, done.Result)
	assert.Equal(t, "acct-dev", done.Result.AccountID)
	require.Len(t, server.tokenGrants, 1)
	assert.Equal(t, "code-paste", server.tokenGrants[0]["code"])
	assert.Equal(t, "verifier-host", server.tokenGrants[0]["code_verifier"])
}

func TestCodexPluginRefresh(t *testing.T) {
	server := newCodexTestAuthServer(t)
	plugin := compileTestCodexPlugin(t, server.URL)
	ctx := jsplugin.WithFetcher(context.Background(), codexHTTPFetcher())
	credential, err := common.Marshal(map[string]any{
		"access_token":  "old-access",
		"refresh_token": "refresh-1",
		"account_id":    "acct-dev",
		"email":         "dev@example.com",
		"plan_type":     "plus",
	})
	require.NoError(t, err)

	refreshed, err := plugin.CallRefresh(ctx, jsplugin.CredentialContext{Credential: credential})
	require.NoError(t, err)
	assert.False(t, refreshed.Relogin)
	require.Len(t, server.tokenGrants, 1)
	assert.Equal(t, "refresh_token", server.tokenGrants[0]["grant_type"])
	assert.Equal(t, "refresh-1", server.tokenGrants[0]["refresh_token"])
	assert.Equal(t, codexTestClientID, server.tokenGrants[0]["client_id"])
	var data map[string]any
	require.NoError(t, common.Unmarshal(refreshed.Credential, &data))
	assert.Equal(t, "refresh-2", data["refresh_token"])
	assert.Equal(t, "acct-dev", data["account_id"])
	assert.Equal(t, "dev@example.com", data["email"])
	assert.EqualValues(t, 1900003600, refreshed.ExpiresAt)
	assert.Equal(t, "dev@example.com", refreshed.Label)
	assert.Equal(t, "Bearer "+codexTestJWT(t, map[string]any{"exp": 1900003600}), refreshed.Headers["Authorization"])
	assert.Equal(t, "acct-dev", refreshed.Headers["chatgpt-account-id"])

	server.refreshInvalid = true
	relogin, err := plugin.CallRefresh(ctx, jsplugin.CredentialContext{Credential: refreshed.Credential})
	require.NoError(t, err)
	assert.True(t, relogin.Relogin)

	server.refreshInvalid = false
	server.refreshFail = true
	_, err = plugin.CallRefresh(ctx, jsplugin.CredentialContext{Credential: refreshed.Credential})
	require.ErrorContains(t, err, "status 502")
}

func TestCodexPluginImportCredential(t *testing.T) {
	server := newCodexTestAuthServer(t)
	plugin := compileTestCodexPlugin(t, server.URL)
	ctx := jsplugin.WithFetcher(context.Background(), codexHTTPFetcher())

	tokens := codexTestTokens(1900000000, "refresh-import")
	authJSON := map[string]any{"tokens": map[string]any{
		"access_token":  tokens["access_token"],
		"refresh_token": tokens["refresh_token"],
		"id_token":      tokens["id_token"],
		"account_id":    "acct-dev",
	}}
	result, err := plugin.CallImportCredential(ctx, "https://chatgpt.com", nil, authJSON)
	require.NoError(t, err)
	assert.Equal(t, "acct-dev", result.AccountID)
	assert.Equal(t, "dev@example.com", result.Label)
	assert.EqualValues(t, 1900000000, result.ExpiresAt)
	assert.Equal(t, "Bearer "+tokens["access_token"].(string), result.Headers["Authorization"])
	assert.Equal(t, "acct-dev", result.Headers["chatgpt-account-id"])
	var credential map[string]any
	require.NoError(t, common.Unmarshal(result.Credential, &credential))
	assert.Equal(t, tokens["access_token"], credential["access_token"])
	assert.Equal(t, tokens["refresh_token"], credential["refresh_token"])
	assert.Equal(t, "acct-dev", credential["account_id"])
	assert.Equal(t, "dev@example.com", credential["email"])
	assert.Equal(t, "plus", credential["plan_type"])

	accessToken := codexJWT(map[string]any{
		"exp": 1900000000,
		"https://api.openai.com/auth": map[string]any{
			"chatgpt_account_id": "acct-access",
		},
	})
	accessOnly, err := plugin.CallImportCredential(ctx, "https://chatgpt.com", nil, accessToken)
	require.NoError(t, err)
	assert.Equal(t, "acct-access", accessOnly.AccountID)
	assert.EqualValues(t, 1900000000, accessOnly.ExpiresAt)
	require.NoError(t, common.Unmarshal(accessOnly.Credential, &credential))
	assert.Equal(t, accessToken, credential["access_token"])
	assert.Equal(t, "", credential["refresh_token"])

	refreshed, err := plugin.CallImportCredential(ctx, "https://chatgpt.com", nil, "refresh-import")
	require.NoError(t, err)
	assert.Equal(t, "acct-dev", refreshed.AccountID)
	assert.Equal(t, "dev@example.com", refreshed.Label)
	require.NoError(t, common.Unmarshal(refreshed.Credential, &credential))
	assert.Equal(t, "refresh-2", credential["refresh_token"])
	server.mu.Lock()
	require.NotEmpty(t, server.tokenGrants)
	grant := server.tokenGrants[len(server.tokenGrants)-1]
	server.mu.Unlock()
	assert.Equal(t, "refresh_token", grant["grant_type"])
	assert.Equal(t, "refresh-import", grant["refresh_token"])
	assert.Equal(t, codexTestClientID, grant["client_id"])

	onlyRefresh, err := plugin.CallImportCredential(ctx, "https://chatgpt.com", nil, map[string]any{"refresh_token": "refresh-only"})
	require.NoError(t, err)
	assert.Equal(t, "acct-dev", onlyRefresh.AccountID)

	_, err = plugin.CallImportCredential(ctx, "https://chatgpt.com", nil, map[string]any{"tokens": map[string]any{}})
	var hookErr *jsplugin.HookError
	require.ErrorAs(t, err, &hookErr)
	assert.Equal(t, "Codex credential is missing an access token or refresh token", hookErr.Message)

	expired := codexJWT(map[string]any{"exp": time.Now().Add(-time.Hour).Unix()})
	_, err = plugin.CallImportCredential(ctx, "https://chatgpt.com", nil, expired)
	require.ErrorAs(t, err, &hookErr)
	assert.Contains(t, hookErr.Message, "account id")
}

func TestCodexPluginPrepareAndSignRequest(t *testing.T) {
	plugin := compileTestCodexPlugin(t, "")
	ctx := context.Background()

	prepared, err := plugin.CallPrepareRequest(ctx, jsplugin.HookContext{BaseURL: "https://chatgpt.com", Path: "/v1/responses"}, jsplugin.PrepareInput{
		Path: "/v1/responses",
		Body: []byte(`{"model":"gpt-5-codex","instructions":"be brief","store":true,"temperature":0.2,"max_output_tokens":100,"presence_penalty":0,"frequency_penalty":0,"stream":true}`),
	})
	require.NoError(t, err)
	assert.JSONEq(t, `[{"type":"json.patch","ops":[
		{"op":"remove","path":"/max_output_tokens"},
		{"op":"remove","path":"/temperature"},
		{"op":"remove","path":"/frequency_penalty"},
		{"op":"remove","path":"/presence_penalty"},
		{"op":"add","path":"/store","value":false}
	]}]`, string(prepared.Effects))

	prepared, err = plugin.CallPrepareRequest(ctx, jsplugin.HookContext{BaseURL: "https://chatgpt.com", Path: "/v1/responses"}, jsplugin.PrepareInput{
		Path: "/v1/responses",
		Body: []byte(`{"model":"gpt-5-codex","store":false}`),
	})
	require.NoError(t, err)
	assert.JSONEq(t, `[{"type":"json.patch","ops":[{"op":"add","path":"/instructions","value":""}]}]`, string(prepared.Effects))

	prepared, err = plugin.CallPrepareRequest(ctx, jsplugin.HookContext{BaseURL: "https://chatgpt.com", Path: "/v1/responses"}, jsplugin.PrepareInput{
		Path: "/v1/responses",
		Body: []byte(`{"model":"gpt-5-codex","store":false,"instructions":""}`),
	})
	require.NoError(t, err)
	assert.Empty(t, prepared.Effects)

	for _, path := range []string{"/v1/responses/compact", "/v1/alpha/search"} {
		prepared, err = plugin.CallPrepareRequest(ctx, jsplugin.HookContext{BaseURL: "https://chatgpt.com", Path: path}, jsplugin.PrepareInput{
			Path: path,
			Body: []byte(`{"model":"gpt-5-codex","temperature":0.2,"max_output_tokens":100}`),
		})
		require.NoError(t, err)
		assert.Empty(t, prepared.Effects, path)
	}

	signed, err := plugin.CallSignRequest(ctx, jsplugin.CredentialContext{BaseURL: "https://chatgpt.com"}, "POST", "https://chatgpt.com/backend-api/codex/responses", map[string]string{}, "")
	require.NoError(t, err)
	assert.Equal(t, map[string]string{
		"originator":  "codex_cli_rs",
		"OpenAI-Beta": "responses=experimental",
	}, signed.Headers)

	signed, err = plugin.CallSignRequest(ctx, jsplugin.CredentialContext{BaseURL: "https://chatgpt.com"}, "POST", "https://chatgpt.com/backend-api/codex/responses",
		map[string]string{"Originator": "custom", "openai-beta": "responses=old"}, "")
	require.NoError(t, err)
	assert.Empty(t, signed.Headers, "channel and client headers win over the plugin defaults")
}

func codexUsagePayload(usedPrimary float64, resetAt int64, limitReached bool) map[string]any {
	return map[string]any{
		"plan_type": "plus",
		"email":     "dev@example.com",
		"rate_limit": map[string]any{
			"allowed":       !limitReached,
			"limit_reached": limitReached,
			"primary_window": map[string]any{
				"used_percent":         usedPrimary,
				"reset_at":             resetAt,
				"limit_window_seconds": 18000,
			},
			"secondary_window": map[string]any{
				"used_percent":         12.5,
				"reset_at":             resetAt + 86400,
				"limit_window_seconds": 604800,
			},
		},
		"additional_rate_limits": []any{
			map[string]any{
				"limit_name": "gpt-5-codex",
				"rate_limit": map[string]any{
					"primary_window": map[string]any{
						"used_percent":         40,
						"reset_at":             resetAt,
						"limit_window_seconds": 18000,
					},
				},
			},
		},
	}
}

func TestCodexPluginImageConverter(t *testing.T) {
	plugin := compileTestCodexPlugin(t, "")
	ctx := context.Background()

	converted, err := plugin.CallConvertRequest(ctx, jsplugin.HookContext{Path: "/v1/images/generations"}, jsplugin.ConvertInput{
		Path:  "/v1/images/generations",
		Body:  []byte(`{"model":"gpt-image-2.5","prompt":"a cat on the moon","n":1,"size":"1024x1024","quality":"high"}`),
		Model: "gpt-image-2.5",
	})
	require.NoError(t, err)
	require.NotNil(t, converted.Stream)
	assert.True(t, *converted.Stream)
	assert.Equal(t, "text/event-stream", converted.Headers["Accept"])
	var request map[string]any
	require.NoError(t, common.Unmarshal(converted.Body, &request))
	assert.Equal(t, "gpt-6.3-astra", request["model"])
	assert.Equal(t, true, request["stream"])
	assert.Equal(t, false, request["store"])
	assert.Contains(t, request["instructions"], "square 1:1")
	tools, ok := request["tools"].([]any)
	require.True(t, ok)
	require.Len(t, tools, 1)
	tool := tools[0].(map[string]any)
	assert.Equal(t, "image_generation", tool["type"])
	assert.Equal(t, "gpt-image-2.5", tool["model"])
	assert.Equal(t, "generate", tool["action"])
	assert.Equal(t, "1024x1024", tool["size"])
	assert.Equal(t, "high", tool["quality"])
	require.NotEmpty(t, converted.State)

	multipart, err := plugin.CallConvertRequest(ctx, jsplugin.HookContext{Path: "/v1/images/edits"}, jsplugin.ConvertInput{
		Path:  "/v1/images/edits",
		Model: "gpt-image-2",
		Form: &jsplugin.RequestForm{
			Fields: map[string][]string{"model": {"gpt-image-2"}, "prompt": {"add a moon"}},
			Files:  []jsplugin.RequestFile{{Field: "image", Filename: "cat.png", ContentType: "image/png", Size: 3}},
		},
	})
	require.NoError(t, err)
	var edit map[string]any
	require.NoError(t, common.Unmarshal(multipart.Body, &edit))
	editInput := edit["input"].([]any)[0].(map[string]any)
	content := editInput["content"].([]any)
	require.Len(t, content, 2)
	imagePart := content[1].(map[string]any)
	assert.Equal(t, "input_image", imagePart["type"])
	assert.Equal(t, map[string]any{"$file": "image", "encoding": "dataUrl"}, imagePart["image_url"])
	editTools := edit["tools"].([]any)
	require.Len(t, editTools, 1)
	assert.Equal(t, "edit", editTools[0].(map[string]any)["action"])

	hook := jsplugin.HookContext{Path: "/v1/images/generations", State: converted.State}
	_, state, upstreamErr, err := plugin.CallConvertStreamEvent(ctx, hook, &jsplugin.StreamEvent{Data: `{"type":"response.output_item.done","item":{"type":"image_generation_call","id":"ig_1","status":"completed","size":"1254x1254","quality":"medium","result":"QUFB","revised_prompt":"cat"}}`}, false)
	require.NoError(t, err)
	require.Nil(t, upstreamErr)
	hook.State = state
	response, _, upstreamErr, err := plugin.CallConvertStreamEvent(ctx, hook, &jsplugin.StreamEvent{Data: `{"type":"response.completed","response":{"created_at":123,"status":"completed","output":[],"usage":{"total_tokens":999},"tool_usage":{"image_gen":{"input_tokens":2,"output_tokens":3,"total_tokens":5}}}}`}, false)
	require.NoError(t, err)
	require.Nil(t, upstreamErr)
	assert.JSONEq(t, `{"created":123,"size":"1254x1254","quality":"medium","data":[{"b64_json":"QUFB","revised_prompt":"cat"}],"usage":{"input_tokens":2,"output_tokens":3,"total_tokens":5}}`, string(response.Body))

	models, upstreamErr, err := plugin.CallConvertResponse(ctx, jsplugin.HookContext{Path: "/v1/models"}, http.StatusOK, nil, []byte(`{"models":[{"slug":"gpt-6.3-astra"},{"slug":"gpt-image-2.5"},{"slug":"gpt-image-2-codex"},{"slug":"gpt-image-2"}]}`))
	require.NoError(t, err)
	require.Nil(t, upstreamErr)
	assert.JSONEq(t, `{"object":"list","data":[{"id":"gpt-6.3-astra","object":"model"},{"id":"gpt-image-2","object":"model"}]}`, string(models.Body))
}

func TestCodexImageValidation(t *testing.T) {
	plugin := compileTestCodexPlugin(t, "")
	for _, body := range []string{
		`{"prompt":"draw", "n":-1}`, `{"prompt":"draw", "n":129}`, `{"prompt":"draw", "n":1.5}`,
		`{"prompt":"draw", "n":"2"}`, `{"prompt":"draw", "size":"bad"}`, `{"prompt":"draw", "output_compression":101}`,
		`{"prompt":" "}`, `{"prompt":"draw", "mask":"https://example.com/mask.png"}`,
		`{"prompt":"draw", "images":[{"$file":"other"}]}`, `{"prompt":"draw", "image":"file:///tmp/cat"}`,
	} {
		_, err := plugin.CallConvertRequest(t.Context(), jsplugin.HookContext{Path: "/v1/images/generations"}, jsplugin.ConvertInput{Body: []byte(body)})
		require.Error(t, err, body)
	}
	_, err := plugin.CallConvertRequest(t.Context(), jsplugin.HookContext{Path: "/v1/images/edits"}, jsplugin.ConvertInput{Body: []byte(`{"prompt":"edit"}`)})
	require.ErrorContains(t, err, "input image")
}

func TestCodexPluginBalanceHooks(t *testing.T) {
	plugin := compileTestCodexPlugin(t, "")
	ctx := context.Background()
	credential, err := common.Marshal(map[string]any{"access_token": "a", "account_id": "acct-dev"})
	require.NoError(t, err)
	hookCtx := jsplugin.CredentialContext{BaseURL: "https://chatgpt.com", Credential: credential}

	request, err := plugin.CallBuildBalanceRequest(ctx, hookCtx)
	require.NoError(t, err)
	assert.Equal(t, "GET", request.Method)
	assert.Equal(t, "/backend-api/wham/usage", request.Path)
	assert.Equal(t, "application/json", request.Headers["Accept"])

	resetAt := time.Now().Add(2 * time.Hour).Unix()
	body, err := common.Marshal(codexUsagePayload(35.5, resetAt, false))
	require.NoError(t, err)
	step, err := plugin.CallParseBalance(ctx, hookCtx, nil, jsplugin.UpstreamResponse{
		Status:  200,
		Headers: map[string]string{"Content-Type": "application/json"},
		Body:    body,
	})
	require.NoError(t, err)
	require.NotNil(t, step.Balance)
	require.Len(t, step.Balance.Windows, 3)
	primary := step.Balance.Windows[0]
	assert.Equal(t, jsplugin.LocalizedText{"en": "5-hour window", "zh": "5 小时窗口"}, primary.Name)
	assert.Equal(t, 35.5, primary.Used)
	assert.Equal(t, 100.0, primary.Limit)
	assert.Equal(t, "%", primary.Unit)
	assert.Equal(t, resetAt, primary.ResetAt)
	weekly := step.Balance.Windows[1]
	assert.Equal(t, jsplugin.LocalizedText{"en": "Weekly window", "zh": "每周窗口"}, weekly.Name)
	additional := step.Balance.Windows[2]
	assert.Equal(t, "gpt-5-codex 5-hour window", additional.Name["en"])
	assert.Equal(t, "gpt-5-codex 5 小时窗口", additional.Name["zh"])

	_, err = plugin.CallParseBalance(ctx, hookCtx, nil, jsplugin.UpstreamResponse{Status: 500, Body: []byte("oops")})
	require.ErrorContains(t, err, "status 500")
	_, err = plugin.CallParseBalance(ctx, hookCtx, nil, jsplugin.UpstreamResponse{Status: 200, Body: []byte("not json")})
	require.ErrorContains(t, err, "not valid JSON")
}

func TestCodexPluginScheduledQuotaRotation(t *testing.T) {
	var responseBody []byte
	var status = http.StatusOK
	var mu sync.Mutex
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/backend-api/wham/usage" {
			http.NotFound(w, r)
			return
		}
		assert.Equal(t, "Bearer access-1", r.Header.Get("Authorization"))
		assert.Equal(t, "acct-dev", r.Header.Get("chatgpt-account-id"))
		mu.Lock()
		body, code := responseBody, status
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		_, _ = w.Write(body)
	}))
	t.Cleanup(server.Close)
	plugin := compileTestCodexPlugin(t, "")
	ctx := jsplugin.WithFetcher(context.Background(), codexHTTPFetcher())
	credential, err := common.Marshal(map[string]any{
		"access_token":  "access-1",
		"refresh_token": "refresh-1",
		"account_id":    "acct-dev",
		"email":         "dev@example.com",
		"plan_type":     "plus",
	})
	require.NoError(t, err)
	hookCtx := jsplugin.CredentialContext{BaseURL: server.URL, Credential: credential}

	setUsage := func(payload map[string]any) {
		mu.Lock()
		defer mu.Unlock()
		responseBody, err = common.Marshal(payload)
		require.NoError(t, err)
	}

	t.Run("healthy account keeps running", func(t *testing.T) {
		setUsage(codexUsagePayload(20, time.Now().Add(2*time.Hour).Unix(), false))
		result, err := plugin.CallScheduled(ctx, jsplugin.ScheduledContext{CredentialContext: hookCtx, Reason: "timer", KeyStatus: "enabled"})
		require.NoError(t, err)
		assert.Equal(t, 300*time.Second, result.Next)
		assert.Empty(t, result.KeyStatus)
		require.NotNil(t, result.Balance)
		assert.Empty(t, result.Notify)
	})

	t.Run("image-only window leaves conversation capacity intact", func(t *testing.T) {
		reset := time.Now().Add(time.Hour).Unix()
		payload := codexUsagePayload(15, reset, false)
		payload["additional_rate_limits"] = []any{map[string]any{
			"metered_feature": "image_generation", "limit_name": "GPT Image",
			"rate_limit": map[string]any{"primary_window": map[string]any{"used_percent": 100, "reset_at": reset}},
		}}
		setUsage(payload)
		input := jsplugin.ScheduledContext{CredentialContext: hookCtx, Reason: "timer", KeyStatus: "enabled"}
		result, err := plugin.CallScheduled(ctx, input)
		require.NoError(t, err)
		assert.Empty(t, result.KeyStatus)
		require.NotNil(t, result.Balance)
		require.Len(t, result.Balance.Windows, 2)
		var updated map[string]any
		require.NoError(t, common.Unmarshal(result.Credential, &updated))
		assert.EqualValues(t, reset, updated["image_quota_reset_at"])

		input.Credential = result.Credential
		setUsage(codexUsagePayload(15, reset, false))
		result, err = plugin.CallScheduled(ctx, input)
		require.NoError(t, err)
		updated = nil
		require.NoError(t, common.Unmarshal(result.Credential, &updated))
		assert.NotContains(t, updated, "image_quota_reset_at")
	})

	t.Run("exhausted account is disabled until its reset", func(t *testing.T) {
		resetAt := time.Now().Add(90 * time.Second).Unix()
		setUsage(codexUsagePayload(100, resetAt, true))
		result, err := plugin.CallScheduled(ctx, jsplugin.ScheduledContext{CredentialContext: hookCtx, Reason: "timer", KeyStatus: "enabled"})
		require.NoError(t, err)
		assert.Equal(t, "auto_disabled", result.KeyStatus)
		assert.Equal(t, "ChatGPT account quota is used up", result.Notify["en"])
		assert.Equal(t, "ChatGPT 账号额度已用尽", result.Notify["zh"])
		assert.InDelta(t, 90, result.Next.Seconds(), 5)
	})

	t.Run("auto-disabled account stays disabled on the disable trigger", func(t *testing.T) {
		setUsage(codexUsagePayload(0, time.Now().Add(2*time.Hour).Unix(), false))
		result, err := plugin.CallScheduled(ctx, jsplugin.ScheduledContext{CredentialContext: hookCtx, Reason: "disabled", KeyStatus: "auto_disabled", DisabledReason: "Rate limit"})
		require.NoError(t, err)
		assert.Empty(t, result.KeyStatus, "the next timer decides whether the account has room again")
		assert.Equal(t, 300*time.Second, result.Next)
	})

	t.Run("reset window enables the account again", func(t *testing.T) {
		setUsage(codexUsagePayload(0, time.Now().Add(2*time.Hour).Unix(), false))
		result, err := plugin.CallScheduled(ctx, jsplugin.ScheduledContext{CredentialContext: hookCtx, Reason: "timer", KeyStatus: "auto_disabled", DisabledReason: "Quota exhausted"})
		require.NoError(t, err)
		assert.Equal(t, "enabled", result.KeyStatus)
		assert.Equal(t, "ChatGPT account quota is available again", result.Notify["en"])
	})

	t.Run("usage query failure changes nothing", func(t *testing.T) {
		mu.Lock()
		status = http.StatusInternalServerError
		mu.Unlock()
		result, err := plugin.CallScheduled(ctx, jsplugin.ScheduledContext{CredentialContext: hookCtx, Reason: "timer", KeyStatus: "enabled"})
		require.NoError(t, err)
		assert.Empty(t, result.KeyStatus)
		assert.Nil(t, result.Balance)
		assert.Equal(t, 300*time.Second, result.Next)
		mu.Lock()
		status = http.StatusOK
		mu.Unlock()
	})
}

func TestCodexPluginScheduledReadsSubscriptionEnd(t *testing.T) {
	// The response carries microseconds after the seconds, and another
	// workspace's entry beside the account's own. The end is close enough that
	// it is read again an hour after it passes, sooner than the daily read.
	expiresAt := time.Now().Add(6 * time.Hour).UTC().Truncate(time.Second)
	var accountsStatus = http.StatusOK
	paidBody := `{"accounts":{"other":{"account":{"account_id":"acct-other"},"entitlement":{"expires_at":"2001-01-01T00:00:00+00:00"}},"default":{"account":{"account_id":"acct-dev","plan_type":"plus"},"entitlement":{"subscription_plan":"chatgptplusplan","renews_at":"2001-01-01T00:00:00+00:00","expires_at":"` + expiresAt.Format("2006-01-02T15:04:05.000000") + `+00:00"}}}}`
	accountsBody := paidBody
	var usageStatus = http.StatusOK
	var mu sync.Mutex
	accountsCalls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/backend-api/wham/usage":
			body, err := common.Marshal(codexUsagePayload(20, time.Now().Add(2*time.Hour).Unix(), false))
			assert.NoError(t, err)
			w.WriteHeader(usageStatus)
			_, _ = w.Write(body)
		case "/backend-api/accounts/check/v4-2023-04-27":
			accountsCalls++
			assert.Equal(t, "acct-dev", r.Header.Get("chatgpt-account-id"))
			assert.Equal(t, "Bearer access-1", r.Header.Get("Authorization"))
			w.WriteHeader(accountsStatus)
			_, _ = w.Write([]byte(accountsBody))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	plugin := compileTestCodexPlugin(t, "")
	ctx := jsplugin.WithFetcher(context.Background(), codexHTTPFetcher())
	// A credential whose last subscription read is long past is due for another.
	stored := func() []byte {
		credential, err := common.Marshal(map[string]any{
			"access_token":          "access-1",
			"refresh_token":         "refresh-1",
			"account_id":            "acct-dev",
			"email":                 "dev@example.com",
			"plan_type":             "plus",
			"subscription_check_at": 1,
		})
		require.NoError(t, err)
		return credential
	}
	call := func(credential []byte) (jsplugin.ScheduledResult, map[string]any) {
		result, err := plugin.CallScheduled(ctx, jsplugin.ScheduledContext{
			CredentialContext: jsplugin.CredentialContext{BaseURL: server.URL, Credential: credential},
			Reason:            "timer", KeyStatus: "enabled",
		})
		require.NoError(t, err)
		data := map[string]any{}
		if result.Credential != nil {
			require.NoError(t, common.Unmarshal(result.Credential, &data))
		}
		return result, data
	}

	t.Run("the account's own end is stored and read again an hour after it passes", func(t *testing.T) {
		result, data := call(stored())
		require.NotNil(t, result.SubscriptionExpiresAt)
		assert.EqualValues(t, expiresAt.Unix(), *result.SubscriptionExpiresAt)
		assert.InDelta(t, expiresAt.Add(time.Hour).Unix(), data["subscription_check_at"], 5)
		assert.Equal(t, "dev@example.com", data["email"], "the rest of the credential is kept")

		// A stored read that is not due costs no request.
		result, _ = call(result.Credential)
		assert.Nil(t, result.SubscriptionExpiresAt)
		assert.Nil(t, result.Credential)
		mu.Lock()
		assert.Equal(t, 1, accountsCalls)
		mu.Unlock()
	})

	t.Run("a failed read keeps the stored end and is retried in an hour", func(t *testing.T) {
		mu.Lock()
		accountsStatus = http.StatusForbidden
		mu.Unlock()
		t.Cleanup(func() {
			mu.Lock()
			accountsStatus = http.StatusOK
			mu.Unlock()
		})
		result, data := call(stored())
		assert.Nil(t, result.SubscriptionExpiresAt)
		assert.InDelta(t, time.Now().Add(time.Hour).Unix(), data["subscription_check_at"], 5)
	})

	t.Run("an account without a paid subscription clears the stored end", func(t *testing.T) {
		mu.Lock()
		accountsBody = `{"accounts":{"default":{"account":{"account_id":"acct-dev","plan_type":"free"}}}}`
		mu.Unlock()
		t.Cleanup(func() {
			mu.Lock()
			accountsBody = paidBody
			mu.Unlock()
		})
		result, data := call(stored())
		require.NotNil(t, result.SubscriptionExpiresAt)
		assert.Zero(t, *result.SubscriptionExpiresAt)
		assert.InDelta(t, time.Now().Add(24*time.Hour).Unix(), data["subscription_check_at"], 5)
	})

	t.Run("a failing usage query does not keep the end from being stored", func(t *testing.T) {
		mu.Lock()
		usageStatus = http.StatusInternalServerError
		mu.Unlock()
		t.Cleanup(func() {
			mu.Lock()
			usageStatus = http.StatusOK
			mu.Unlock()
		})
		result, _ := call(stored())
		assert.Nil(t, result.Balance)
		require.NotNil(t, result.SubscriptionExpiresAt)
		assert.EqualValues(t, expiresAt.Unix(), *result.SubscriptionExpiresAt)
	})
}
