package accountlogin

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/gorilla/websocket"
	"github.com/pquerna/otp/totp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	testLoginEmail    = "login-test@example.com"
	testLoginPassword = "correct-horse-battery"
	testTOTPSecret    = "JBSWY3DPEHPK3PXP"
)

type mockCodexAuthServer struct {
	*httptest.Server
	mu            sync.Mutex
	challenge     string
	redirectURI   string
	state         string
	authCode      string
	challengeMode bool
	pkceVerified  bool
	tokenCalls    int
	expectedEmail string
	expectedPass  string
	email         string
	password      string
	accountID     string
}

func newMockCodexAuthServer(t *testing.T) *mockCodexAuthServer {
	t.Helper()
	server := &mockCodexAuthServer{
		expectedEmail: testLoginEmail,
		expectedPass:  testLoginPassword,
		email:         testLoginEmail,
		accountID:     "acct-login-1",
	}
	server.Server = httptest.NewServer(http.HandlerFunc(server.handle))
	t.Cleanup(server.Close)
	return server
}

func (s *mockCodexAuthServer) handle(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	switch r.URL.Path {
	case "/oauth/authorize":
		s.mu.Lock()
		s.challengeMode = false
		s.challenge = r.URL.Query().Get("code_challenge")
		s.redirectURI = r.URL.Query().Get("redirect_uri")
		s.state = r.URL.Query().Get("state")
		s.mu.Unlock()
		s.writeEmailPage(w, r)
	case "/password":
		query := r.URL.Query()
		if query.Get("email") != s.expectedEmail {
			http.Error(w, "unknown email", http.StatusUnauthorized)
			return
		}
		s.writePasswordPage(w, query)
	case "/mfa":
		query := r.URL.Query()
		if query.Get("password") != s.expectedPass {
			http.Error(w, "wrong password", http.StatusUnauthorized)
			return
		}
		s.writeMFAMethodPage(w, query)
	case "/mfa/authenticator":
		query := r.URL.Query()
		if query.Get("password") != s.expectedPass {
			http.Error(w, "wrong password", http.StatusUnauthorized)
			return
		}
		s.writeTOTPPage(w, query, "")
	case "/approve":
		query := r.URL.Query()
		code := query.Get("code")
		if _, err := totp.ValidateCustom(code, testTOTPSecret, time.Now(), totp.ValidateOpts{Period: 30, Skew: 1, Digits: 6, Algorithm: 0}); err != nil {
			// A different code can be in the previous/next window only; fail simply.
			if !totp.Validate(code, testTOTPSecret) {
				s.writeTOTPPage(w, query, "Incorrect code")
				return
			}
		}
		s.mu.Lock()
		s.authCode = "auth-code-1"
		challenge, redirectURI, state := s.challenge, s.redirectURI, s.state
		s.mu.Unlock()
		if challenge == "" || redirectURI == "" || state == "" {
			http.Error(w, "login flow is incomplete", http.StatusBadRequest)
			return
		}
		target, _ := url.Parse(redirectURI)
		values := target.Query()
		values.Set("code", s.authCode)
		values.Set("state", state)
		target.RawQuery = values.Encode()
		http.Redirect(w, r, target.String(), http.StatusFound)
	case "/auth/callback":
		_, _ = w.Write([]byte("ok"))
	case "/oauth/token":
		s.handleToken(w, r)
	default:
		http.NotFound(w, r)
	}
}

func (s *mockCodexAuthServer) hiddenParams(query url.Values) string {
	var builder strings.Builder
	for _, name := range []string{"state", "redirect_uri", "code_challenge"} {
		builder.WriteString(fmt.Sprintf(`<input type="hidden" name="%s" value="%s">`, name, html.EscapeString(query.Get(name))))
	}
	return builder.String()
}

func (s *mockCodexAuthServer) writeEmailPage(w http.ResponseWriter, r *http.Request) {
	_, _ = fmt.Fprintf(w, `<!doctype html><html><head><title>Log in - OpenAI</title></head><body>
<h1>Log in or sign up</h1>
<form method="get" action="/password">
  %s
  <input type="email" name="email" placeholder="Email address" autocomplete="email" required>
  <button type="submit">Continue</button>
  <button type="button">Continue with Google</button>
</form></body></html>`, s.hiddenParams(r.URL.Query()))
}

func (s *mockCodexAuthServer) writePasswordPage(w http.ResponseWriter, query url.Values) {
	_, _ = fmt.Fprintf(w, `<!doctype html><html><head><title>Enter your password</title></head><body>
<h1>Enter your password</h1>
<form method="get" action="/mfa">
  %s
  <input type="hidden" name="email" value="%s">
  <input type="password" name="password" autocomplete="current-password" required>
  <button type="submit">Continue</button>
</form></body></html>`, s.hiddenParams(query), html.EscapeString(query.Get("email")))
}

func (s *mockCodexAuthServer) linkWithParams(path string, query url.Values) string {
	copied := url.Values{}
	for _, name := range []string{"state", "redirect_uri", "code_challenge", "email"} {
		if value := query.Get(name); value != "" {
			copied.Set(name, value)
		}
	}
	copied.Set("password", s.expectedPass)
	return path + "?" + copied.Encode()
}

func (s *mockCodexAuthServer) writeMFAMethodPage(w http.ResponseWriter, query url.Values) {
	_, _ = fmt.Fprintf(w, `<!doctype html><html><head><title>Verify your identity</title></head><body>
<h1>Verify your identity</h1>
<p>Choose a verification method</p>
<button type="button">Use passkey</button>
<a href="%s">Try another way</a>
</body></html>`, html.EscapeString(s.linkWithParams("/mfa/authenticator", query)))
}

func (s *mockCodexAuthServer) writeTOTPPage(w http.ResponseWriter, query url.Values, errorText string) {
	values := url.Values{}
	for _, name := range []string{"state", "redirect_uri", "code_challenge", "email", "password"} {
		if value := query.Get(name); value != "" {
			values.Set(name, value)
		}
	}
	hidden := strings.Builder{}
	for name, items := range values {
		if len(items) > 0 {
			fmt.Fprintf(&hidden, `<input type="hidden" name="%s" value="%s">`, name, html.EscapeString(items[0]))
		}
	}
	errLine := ""
	if errorText != "" {
		errLine = "<p>" + html.EscapeString(errorText) + "</p>"
	}
	_, _ = fmt.Fprintf(w, `<!doctype html><html><head><title>Check your authenticator app</title></head><body>
<h1>Enter the code from your authenticator app</h1>
%s
<form method="get" action="/approve">
  %s
  <input type="text" name="code" inputmode="numeric" maxlength="6" autocomplete="one-time-code" required>
  <button type="submit">Verify</button>
</form></body></html>`, errLine, hidden.String())
}

func (s *mockCodexAuthServer) handleToken(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	s.mu.Lock()
	s.tokenCalls++
	challenge := s.challenge
	redirectURI := s.redirectURI
	authCode := s.authCode
	s.mu.Unlock()
	if r.Form.Get("grant_type") != "authorization_code" || r.Form.Get("client_id") != CodexClientID ||
		r.Form.Get("redirect_uri") != redirectURI || r.Form.Get("code") != authCode {
		http.Error(w, "invalid grant", http.StatusBadRequest)
		return
	}
	verifier := r.Form.Get("code_verifier")
	sum := sha256.Sum256([]byte(verifier))
	if base64.RawURLEncoding.EncodeToString(sum[:]) != challenge {
		http.Error(w, "pkce mismatch", http.StatusBadRequest)
		return
	}
	s.mu.Lock()
	s.pkceVerified = true
	email, accountID := s.email, s.accountID
	s.mu.Unlock()
	idToken := testCodexJWT(map[string]any{
		"email": email,
		"https://api.openai.com/auth": map[string]any{
			"chatgpt_account_id": accountID,
			"chatgpt_plan_type":  "plus",
		},
	})
	accessToken := testCodexJWT(map[string]any{
		"exp": time.Now().Add(time.Hour).Unix(),
		"https://api.openai.com/auth": map[string]any{
			"chatgpt_account_id": accountID,
		},
	})
	_, _ = w.Write([]byte(fmt.Sprintf(`{"access_token":%q,"refresh_token":"refresh-1","id_token":%q,"expires_in":3600}`,
		accessToken, idToken)))
}

func testCodexJWT(claims map[string]any) string {
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"none","typ":"JWT"}`))
	payload, _ := common.Marshal(claims)
	return header + "." + base64.RawURLEncoding.EncodeToString(payload) + ".sig"
}

func TestLoginCodexBrowserFlow(t *testing.T) {
	if _, err := findChrome(""); err != nil {
		t.Skip("Chrome/Chromium is not available")
	}
	server := newMockCodexAuthServer(t)
	opts := Options{
		AuthBaseURL:    server.URL,
		TokenURL:       server.URL + "/oauth/token",
		RedirectURI:    server.URL + "/auth/callback",
		Timeout:        30 * time.Second,
		ChallengeGrace: 500 * time.Millisecond,
	}
	result, err := LoginCodex(context.Background(), Credential{
		Email:      testLoginEmail,
		Password:   testLoginPassword,
		TOTPSecret: testTOTPSecret,
	}, opts)
	require.NoError(t, err)
	assert.Equal(t, "acct-login-1", result.AccountID)
	assert.Equal(t, testLoginEmail, result.Email)
	assert.Equal(t, "acct-login-1", result.AuthFile.Tokens.AccountID)
	assert.NotEmpty(t, result.AuthFile.Tokens.AccessToken)
	assert.Equal(t, "refresh-1", result.AuthFile.Tokens.RefreshToken)
	assert.NotEmpty(t, result.AuthFile.Tokens.IDToken)
	assert.NotEmpty(t, result.AuthFile.LastRefresh)
	assert.Nil(t, result.AuthFile.OpenAIAPIKey)
	server.mu.Lock()
	defer server.mu.Unlock()
	assert.True(t, server.pkceVerified)
	assert.Equal(t, 1, server.tokenCalls)
}

func TestLoginCodexRejectsChallengePage(t *testing.T) {
	if _, err := findChrome(""); err != nil {
		t.Skip("Chrome/Chromium is not available")
	}
	challenge := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<!doctype html><html><head><title>Just a moment...</title></head><body>Checking your browser before accessing. Cloudflare.</body></html>`))
	}))
	defer challenge.Close()
	started := time.Now()
	_, err := LoginCodex(context.Background(), Credential{
		Email:      testLoginEmail,
		Password:   testLoginPassword,
		TOTPSecret: testTOTPSecret,
	}, Options{
		AuthBaseURL:    challenge.URL,
		TokenURL:       challenge.URL + "/oauth/token",
		RedirectURI:    challenge.URL + "/auth/callback",
		Timeout:        30 * time.Second,
		ChallengeGrace: 300 * time.Millisecond,
	})
	require.ErrorContains(t, err, "manual verification is required")
	assert.Less(t, time.Since(started), 20*time.Second)
}

func TestIsDeviceLimitPage(t *testing.T) {
	for _, tc := range []struct {
		name   string
		snap   pageSnapshot
		expect bool
	}{
		{
			name:   "route in an unlisted language",
			snap:   pageSnapshot{URL: "https://auth.openai.com/device-limit", Title: "OpenAI", BodyText: "このデバイスで利用できる有料アカウントの数が上限に達しました。"},
			expect: true,
		},
		{
			name: "chinese copy",
			snap: pageSnapshot{URL: "https://auth.openai.com/oauth/authorize?client_id=app_1", Title: "OpenAI", BodyText: `设备数量已达上限
此设备的付费账户数量已达上限。请使用曾在此设备上使用过的账户登录，或在下方管理这项订阅。
取消订阅并提交退款申请
或
登录其他账户`},
			expect: true,
		},
		{
			name:   "sign-in page",
			snap:   pageSnapshot{URL: "https://auth.openai.com/log-in", Title: "Log in - OpenAI", BodyText: "Welcome to ChatGPT\nEmail address\nContinue\nUse another account"},
			expect: false,
		},
		{
			name:   "usage limit",
			snap:   pageSnapshot{URL: "https://chatgpt.com/", Title: "ChatGPT", BodyText: "You've reached your usage limit. Upgrade to a paid account to keep going."},
			expect: false,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.expect, isDeviceLimitPage(tc.snap))
		})
	}
}

func TestLoginCodexStopsOnDeviceLimitPage(t *testing.T) {
	if _, err := findChrome(""); err != nil {
		t.Skip("Chrome/Chromium is not available")
	}
	limit := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<!doctype html><html lang="en-US"><head><title>Device limit reached</title></head><body>
<h1>Device limit reached</h1>
<p>This device has reached its paid account limit. Log in with an account already used on this device or manage this subscription below.</p>
<button>Cancel subscription and request refund</button>
<p>or</p>
<button>Log into another account</button>
<p>Logging into another account won’t cancel this subscription or stop its renewal.</p>
</body></html>`))
	}))
	defer limit.Close()
	started := time.Now()
	_, err := LoginCodex(context.Background(), Credential{
		Email:    testLoginEmail,
		Password: testLoginPassword,
	}, Options{
		AuthBaseURL: limit.URL,
		TokenURL:    limit.URL + "/oauth/token",
		RedirectURI: limit.URL + "/auth/callback",
		Timeout:     30 * time.Second,
	})
	require.ErrorContains(t, err, "device limit reached")
	assert.Less(t, time.Since(started), 20*time.Second)
}

// OpenAI counts paid accounts per device, the oai-did cookie of a browser
// context, so a sign-in must never leave one where another login finds it.
func TestLaunchBrowserContextIsolation(t *testing.T) {
	if _, err := findChrome(""); err != nil {
		t.Skip("Chrome/Chromium is not available")
	}
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte("<!doctype html><title>probe</title><body>probe</body>"))
	}))
	defer origin.Close()
	type cookieList struct {
		Cookies []struct {
			Name string `json:"name"`
		} `json:"cookies"`
	}
	for _, reuseProfile := range []bool{false, true} {
		name := "temporary profile signs in off the record"
		if reuseProfile {
			name = "reused profile keeps its state"
		}
		t.Run(name, func(t *testing.T) {
			var profileDir string
			if reuseProfile {
				profileDir = t.TempDir()
			}
			ctx := context.Background()
			session, err := launchBrowser(ctx, Options{UserDataDir: profileDir})
			require.NoError(t, err)
			t.Cleanup(session.Close)
			_, err = session.call(ctx, "Network.setCookie", map[string]any{"name": "oai-did", "value": "device-1", "url": origin.URL})
			require.NoError(t, err)
			result, err := session.call(ctx, "Network.getCookies", map[string]any{"urls": []string{origin.URL}})
			require.NoError(t, err)
			var pageCookies cookieList
			require.NoError(t, common.Unmarshal(result, &pageCookies))
			require.Len(t, pageCookies.Cookies, 1, "the sign-in page holds the device cookie")

			// The browser target of the same Chrome answers for the profile's
			// default context, which a reused profile reads.
			resp, err := http.Get("http://" + session.conn.RemoteAddr().String() + "/json/version")
			require.NoError(t, err)
			defer resp.Body.Close()
			var version struct {
				BrowserWS string `json:"webSocketDebuggerUrl"`
			}
			require.NoError(t, common.DecodeJson(resp.Body, &version))
			conn, _, err := websocket.DefaultDialer.Dial(version.BrowserWS, nil)
			require.NoError(t, err)
			browser := &browserSession{conn: conn, pending: make(map[int64]chan cdpMessage), closed: make(chan struct{})}
			go browser.readLoop()
			t.Cleanup(browser.Close)
			result, err = browser.call(ctx, "Storage.getCookies", nil)
			require.NoError(t, err)
			var profileCookies cookieList
			require.NoError(t, common.Unmarshal(result, &profileCookies))
			if reuseProfile {
				assert.Equal(t, "oai-did", profileCookies.Cookies[0].Name)
			} else {
				assert.Empty(t, profileCookies.Cookies)
			}
		})
	}
}
