package accountlogin

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
)

const (
	CodexClientID       = "app_EMoamEEZ73f0CkXaXp7hrann"
	DefaultAuthBaseURL  = "https://auth.openai.com"
	DefaultRedirectURI  = "http://127.0.0.1:1455/auth/callback"
	codexScope          = "openid profile email offline_access api.connectors.read api.connectors.invoke"
	maxTokenResponseLen = 1 << 20
)

// Options configures the automated Codex login.
type Options struct {
	AuthBaseURL string
	TokenURL    string
	RedirectURI string
	ProxyURL    string
	ChromePath  string
	Headed      bool
	NoSandbox   bool
	// UserDataDir keeps and reuses a browser profile. Without it every login
	// gets a temporary profile and signs in from an incognito window.
	UserDataDir string
	Timeout     time.Duration
	// ChallengeGrace is how long a Cloudflare/CAPTCHA page may stay before the
	// login stops with an error. Manual challenges are never bypassed.
	ChallengeGrace time.Duration
	// Progress receives safe login progress messages without credentials.
	Progress func(string)
}

func (o Options) withDefaults() Options {
	if strings.TrimSpace(o.AuthBaseURL) == "" {
		o.AuthBaseURL = DefaultAuthBaseURL
	}
	o.AuthBaseURL = strings.TrimRight(strings.TrimSpace(o.AuthBaseURL), "/")
	if strings.TrimSpace(o.TokenURL) == "" {
		o.TokenURL = o.AuthBaseURL + "/oauth/token"
	}
	if strings.TrimSpace(o.RedirectURI) == "" {
		o.RedirectURI = DefaultRedirectURI
	}
	if o.Timeout <= 0 {
		o.Timeout = 2 * time.Minute
	}
	if o.ChallengeGrace <= 0 {
		o.ChallengeGrace = 15 * time.Second
	}
	return o
}

// CodexAuthTokens is the tokens object of a Codex auth.json file.
type CodexAuthTokens struct {
	IDToken      string `json:"id_token"`
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	AccountID    string `json:"account_id"`
}

// CodexAuthFile matches the auth.json format written by the Codex CLI and
// accepted by the Codex provider plugin's batch import.
type CodexAuthFile struct {
	OpenAIAPIKey *string         `json:"OPENAI_API_KEY"`
	Tokens       CodexAuthTokens `json:"tokens"`
	LastRefresh  string          `json:"last_refresh"`
}

// CodexLoginResult is one successful account login.
type CodexLoginResult struct {
	AuthFile  CodexAuthFile
	AuthJSON  []byte
	Email     string
	AccountID string
}

type codexTokenResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	IDToken      string `json:"id_token"`
	ExpiresIn    int    `json:"expires_in"`
	AccountID    string `json:"account_id"`
}

type codexJWTClaims struct {
	Email string `json:"email"`
	Sub   string `json:"sub"`
	Auth  struct {
		AccountID string `json:"chatgpt_account_id"`
		PlanType  string `json:"chatgpt_plan_type"`
	} `json:"https://api.openai.com/auth"`
}

func codexAuthorizeURL(opts Options, state, challenge string) string {
	query := url.Values{}
	query.Set("response_type", "code")
	query.Set("client_id", CodexClientID)
	query.Set("redirect_uri", opts.RedirectURI)
	query.Set("code_challenge", challenge)
	query.Set("code_challenge_method", "S256")
	query.Set("state", state)
	query.Set("scope", codexScope)
	query.Set("id_token_add_organizations", "true")
	query.Set("codex_cli_simplified_flow", "true")
	query.Set("originator", "codex_cli_rs")
	return opts.AuthBaseURL + "/oauth/authorize?" + query.Encode()
}

func generatePKCE() (verifier, challenge string, err error) {
	verifier, err = randomToken(64)
	if err != nil {
		return "", "", err
	}
	sum := sha256.Sum256([]byte(verifier))
	return verifier, base64.RawURLEncoding.EncodeToString(sum[:]), nil
}

func randomToken(size int) (string, error) {
	buf := make([]byte, size)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("generate random token: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

func exchangeCodexCode(ctx context.Context, opts Options, code, verifier string) (*CodexLoginResult, error) {
	form := url.Values{}
	form.Set("grant_type", "authorization_code")
	form.Set("client_id", CodexClientID)
	form.Set("code", code)
	form.Set("redirect_uri", opts.RedirectURI)
	form.Set("code_verifier", verifier)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, opts.TokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "codex-cli/0.0.0")

	client, err := newLoginHTTPClient(opts.ProxyURL)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, errors.New("token exchange request failed")
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxTokenResponseLen+1))
	if err != nil {
		return nil, errors.New("token exchange response could not be read")
	}
	if len(body) > maxTokenResponseLen {
		return nil, errors.New("token exchange response is too large")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("token exchange failed with status %d", resp.StatusCode)
	}
	var tokens codexTokenResponse
	if err := common.Unmarshal(body, &tokens); err != nil {
		return nil, errors.New("token exchange returned invalid JSON")
	}
	if strings.TrimSpace(tokens.AccessToken) == "" || strings.TrimSpace(tokens.RefreshToken) == "" {
		return nil, errors.New("token exchange response is missing tokens")
	}

	accountID := strings.TrimSpace(tokens.AccountID)
	email := ""
	if accountID == "" && tokens.IDToken != "" {
		claims, ok := parseCodexJWTClaims(tokens.IDToken)
		if ok {
			accountID = strings.TrimSpace(claims.Auth.AccountID)
			email = strings.TrimSpace(claims.Email)
		}
	}
	if accountID == "" && tokens.AccessToken != "" {
		if claims, ok := parseCodexJWTClaims(tokens.AccessToken); ok {
			accountID = strings.TrimSpace(claims.Auth.AccountID)
			if email == "" {
				email = strings.TrimSpace(claims.Email)
			}
		}
	}
	if accountID == "" {
		return nil, errors.New("token response has no ChatGPT account id")
	}
	if tokens.IDToken == "" {
		return nil, errors.New("token exchange response is missing id_token")
	}

	authFile := CodexAuthFile{
		OpenAIAPIKey: nil,
		Tokens: CodexAuthTokens{
			IDToken:      tokens.IDToken,
			AccessToken:  tokens.AccessToken,
			RefreshToken: tokens.RefreshToken,
			AccountID:    accountID,
		},
		LastRefresh: time.Now().UTC().Format(time.RFC3339),
	}
	authJSON, err := common.Marshal(authFile)
	if err != nil {
		return nil, err
	}
	return &CodexLoginResult{AuthFile: authFile, AuthJSON: authJSON, Email: email, AccountID: accountID}, nil
}

func parseCodexJWTClaims(token string) (codexJWTClaims, bool) {
	parts := strings.Split(token, ".")
	if len(parts) < 2 {
		return codexJWTClaims{}, false
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return codexJWTClaims{}, false
	}
	var claims codexJWTClaims
	if err := common.Unmarshal(raw, &claims); err != nil {
		return codexJWTClaims{}, false
	}
	return claims, true
}
