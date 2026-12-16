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
