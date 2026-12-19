package service

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/accountlogin"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
)

const (
	maxPluginImportContentBytes = 1 << 20
	maxPluginImportEntries      = 200
	pluginImportConcurrency     = 3
	pluginAccountLoginTimeout   = 2 * time.Minute
	pluginAccountProxyPoolFile  = "ACCOUNT_LOGIN_PROXY_POOL_FILE"
	pluginAccountProxyPoolEnv   = "ACCOUNT_LOGIN_PROXY_POOL"
	pluginAccountLoginHeadedEnv = "ACCOUNT_LOGIN_HEADED"
)

// loginPluginAccount is the account sign-in step of a Codex credential import.
// Tests replace it to avoid launching a browser.
var (
	loginPluginAccount             = accountlogin.LoginCodex
	pluginAccountLoginProxyCounter atomic.Uint64
)

// SupportsAccountLogin reports whether the gateway signs in to the accounts
// of the plugin itself, with an email and a password: the batch import does
// for an account line, and a pool line can log in again without a browser.
func SupportsAccountLogin(pluginKey string) bool {
	return pluginKey == "codex"
}

// PluginImportItem is one imported credential entry in the result. Error is a
// safe message for the administrator; it never contains credential data.
type PluginImportItem struct {
	Index     int    `json:"index"`
	Label     string `json:"label,omitempty"`
	AccountID string `json:"account_id,omitempty"`
	Error     string `json:"error,omitempty"`
}

// PluginImportResult is the outcome of importing a batch of credentials into
// a pool channel.
type PluginImportResult struct {
	ChannelID   int                `json:"-"`
	ChannelName string             `json:"-"`
	Plugin      string             `json:"-"`
	Total       int                `json:"total"`
	Created     int                `json:"created"`
	Failed      int                `json:"failed"`
	Items       []PluginImportItem `json:"items"`
}

type pluginImportOutcome struct {
	result jsplugin.CredentialResult
	label  string
	err    string
	// login is the account an account line was signed in with; it is stored
	// with the credential.
	login *jsplugin.AccountLogin
}

// ImportPluginCredentials splits content into credential entries, asks the
// channel's provider plugin to turn each entry into a credential, and stores
// the successful ones in input order like separate account logins.
func ImportPluginCredentials(ctx context.Context, channelID int, content string) (PluginImportResult, error) {
	channel, err := model.GetChannelById(channelID, true)
	if err != nil {
		return PluginImportResult{}, common.NewMessage("Channel does not exist")
	}
	plugin, ok := PluginOfChannel(channel)
	if !ok || !plugin.HasProviderHook("importCredential") {
		return PluginImportResult{}, common.NewMessage("This channel's plugin does not support batch import")
	}
	entries, err := parsePluginImportEntries(content)
	if err != nil {
		return PluginImportResult{}, err
	}

	baseURL := channel.GetBaseURL()
	proxy := channel.GetSetting().Proxy
	config := plugin.ChannelConfigFor(channel.GetOtherSettings().PluginConfig)
	outcomes := make([]pluginImportOutcome, len(entries))
	sem := make(chan struct{}, pluginImportConcurrency)
	var wg sync.WaitGroup
	for index, entry := range entries {
		wg.Add(1)
		go func(index int, entry any) {
			defer wg.Done()
			defer func() {
				if recover() != nil {
					outcomes[index] = pluginImportOutcome{err: "The plugin returned an invalid credential"}
				}
			}()
			sem <- struct{}{}
			defer func() { <-sem }()
			credential, isAccountLogin, credentialErr := pluginImportAccountCredential(plugin.Meta.Key, entry)
			if credentialErr != nil {
				outcomes[index] = pluginImportOutcome{err: credentialErr.Error()}
				return
			}
			loginLabel := ""
			var login *jsplugin.AccountLogin
			if isAccountLogin {
				loginLabel = credential.Email
				loginResult, loginErr := loginPluginAccount(ctx, credential, pluginAccountLoginOptions(channel))
				if loginErr != nil {
					outcomes[index] = pluginImportOutcome{label: loginLabel, err: pluginAccountLoginErrorMessage(loginErr)}
					return
				}
				entry, credentialErr = pluginAccountLoginEntry(loginResult)
				if credentialErr != nil {
					outcomes[index] = pluginImportOutcome{label: loginLabel, err: credentialErr.Error()}
					return
				}
				// The account stays with the credential, to sign in again from the gateway.
				login = &jsplugin.AccountLogin{Email: credential.Email, Password: credential.Password, TOTPSecret: credential.TOTPSecret}
			}
			callCtx, cancel := context.WithTimeout(ctx, pluginCredentialHookTimeout)
			defer cancel()
			hookCtx := PluginCredentialHookContext(callCtx, plugin, baseURL, proxy)
			result, importErr := plugin.CallImportCredential(hookCtx, baseURL, config, entry)
			if importErr != nil {
				outcomes[index] = pluginImportOutcome{label: loginLabel, err: pluginImportErrorMessage(importErr)}
				return
			}
			outcomes[index] = pluginImportOutcome{result: result, label: loginLabel, login: login}
		}(index, entry)
	}
	wg.Wait()

	result := PluginImportResult{
		ChannelID:   channel.Id,
		ChannelName: channel.Name,
		Plugin:      plugin.Meta.Key,
		Total:       len(entries),
		Items:       make([]PluginImportItem, 0, len(entries)),
	}
	var stored []int
	for index := range outcomes {
		outcome := outcomes[index]
		item := PluginImportItem{Index: index + 1, Label: outcome.label}
		if outcome.err != "" {
			item.Error = outcome.err
			result.Failed++
			result.Items = append(result.Items, item)
			continue
		}
		view, storeErr := StorePluginLoginCredential(channelID, plugin.Meta.Key, nil, true, outcome.result, outcome.login)
		if storeErr != nil {
			if outcome.result.AccountID == "" || !pluginAccountLoggedIn(plugin.Meta.Key, outcome.result.AccountID) {
				revokePluginCredentialData(plugin.Meta.Key, baseURL, proxy, channelID, config, []json.RawMessage{outcome.result.Credential})
			}
			item.Error = storeErr.Error()
			result.Failed++
			result.Items = append(result.Items, item)
			continue
		}
		item.Label = view.Label
		item.AccountID = view.AccountID
		result.Created++
		result.Items = append(result.Items, item)
		stored = append(stored, view.Index)
	}
	// A stored account has its quota before the response returns; the timer
	// covers what the budget leaves.
	checkCtx, cancel := context.WithTimeout(context.Background(), pluginImportCheckBudget)
	defer cancel()
	for _, index := range stored {
		if checkCtx.Err() != nil {
			break
		}
		scheduledPlugins.checkNow(checkCtx, channelID, index)
	}
	return result, nil
}

// pluginAccountLoginHeaded reports whether the sign-in browser should run
// headed. Deployments without a desktop use Xvfb for this, since Cloudflare
// challenges headless Chrome on the authorization page.
func pluginAccountLoginHeaded() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(pluginAccountLoginHeadedEnv))) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

// nextPluginAccountLoginProxy picks the next entry of the login proxy pool and
// falls back to the channel proxy when no pool is configured. A pool line is
// one proxy URL; when both sources are set, the file wins.
func nextPluginAccountLoginProxy(fallback string) string {
	pool := pluginAccountLoginProxyPool()
	if len(pool) == 0 {
		return fallback
	}
	index := pluginAccountLoginProxyCounter.Add(1) - 1
	return pool[index%uint64(len(pool))]
}

func pluginAccountLoginProxyPool() []string {
	var content string
	if path := strings.TrimSpace(os.Getenv(pluginAccountProxyPoolFile)); path != "" {
		data, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		content = string(data)
	}
	if strings.TrimSpace(content) == "" {
		content = os.Getenv(pluginAccountProxyPoolEnv)
	}
	if strings.TrimSpace(content) == "" {
		return nil
	}
	var pool []string
	for line := range strings.SplitSeq(content, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		for proxy := range strings.SplitSeq(line, ",") {
			if proxy = strings.TrimSpace(proxy); proxy != "" && !strings.HasPrefix(proxy, "#") {
				pool = append(pool, proxy)
			}
		}
	}
	return pool
}

// pluginAccountLoginOptions is how the gateway signs in to an account of the
// channel.
func pluginAccountLoginOptions(channel *model.Channel) accountlogin.Options {
	return accountlogin.Options{
		ProxyURL: nextPluginAccountLoginProxy(channel.GetSetting().Proxy),
		Headed:   pluginAccountLoginHeaded(),
		Timeout:  pluginAccountLoginTimeout,
	}
}

// signInPluginAccount signs in to an account from the gateway, as the batch
// import does for an account line, and has the plugin turn the sign-in's
// credential into its own, for a login on a line instead of an import.
func signInPluginAccount(ctx context.Context, channel *model.Channel, plugin *jsplugin.LoadedPlugin, credential accountlogin.Credential) (jsplugin.CredentialResult, error) {
	loginResult, err := loginPluginAccount(ctx, credential, pluginAccountLoginOptions(channel))
	if err != nil {
		return jsplugin.CredentialResult{}, err
	}
	entry, err := pluginAccountLoginEntry(loginResult)
	if err != nil {
		return jsplugin.CredentialResult{}, err
	}
	callCtx, cancel := context.WithTimeout(ctx, pluginCredentialHookTimeout)
	defer cancel()
	hookCtx := PluginCredentialHookContext(callCtx, plugin, channel.GetBaseURL(), channel.GetSetting().Proxy)
	result, err := plugin.CallImportCredential(hookCtx, channel.GetBaseURL(), plugin.ChannelConfigFor(channel.GetOtherSettings().PluginConfig), entry)
	if err != nil {
		return jsplugin.CredentialResult{}, errors.New(pluginImportErrorMessage(err))
	}
	return result, nil
}

// pluginImportAccountCredential recognizes an account-password-2FA line for
// a plugin the gateway signs in itself. Other strings stay raw plugin
// credentials, such as tokens or auth.json values.
func pluginImportAccountCredential(pluginKey string, entry any) (accountlogin.Credential, bool, error) {
	if !SupportsAccountLogin(pluginKey) {
		return accountlogin.Credential{}, false, nil
	}
	text, credentialObject := pluginImportAccountText(entry)
	if text == "" && !credentialObject {
		return accountlogin.Credential{}, false, nil
	}
	credential, err := accountlogin.ParseCredentialLine(text)
	if err == nil {
		return credential, true, nil
	}
	if credentialObject || strings.Contains(text, "----") || strings.ContainsAny(text, "—–") {
		return accountlogin.Credential{}, true, err
	}
	return accountlogin.Credential{}, false, nil
}

func pluginImportAccountText(entry any) (string, bool) {
	switch value := entry.(type) {
	case string:
		return strings.TrimSpace(value), false
	case map[string]any:
		if _, ok := value["email"]; !ok {
			return "", false
		}
		if _, ok := value["password"]; !ok {
			return "", false
		}
		encoded, err := common.Marshal(value)
		if err != nil {
			return "", false
		}
		return string(encoded), true
	default:
		return "", false
	}
}

func pluginAccountLoginEntry(result *accountlogin.CodexLoginResult) (any, error) {
	if result == nil || len(result.AuthJSON) == 0 {
		return nil, errors.New("Sign-in returned no credential")
	}
	var entry any
	if err := common.Unmarshal(result.AuthJSON, &entry); err != nil {
		return nil, errors.New("Sign-in returned an invalid credential")
	}
	return entry, nil
}

// pluginAccountLoginFailure is why a sign-in stopped, for the administrator:
// the message, which carries no credential, or that it timed out.
func pluginAccountLoginFailure(err error) string {
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return "timed out"
	}
	if message := strings.TrimSpace(err.Error()); message != "" {
		return message
	}
	return "failed"
}

func pluginAccountLoginErrorMessage(err error) string {
	failure := pluginAccountLoginFailure(err)
	switch failure {
	case "timed out":
		return "Sign-in timed out"
	case "failed":
		return "Sign-in failed"
	}
	return truncateText("Sign-in failed: "+failure, 512)
}

func pluginImportErrorMessage(err error) string {
	var hookErr *jsplugin.HookError
	if errors.As(err, &hookErr) && strings.TrimSpace(hookErr.Message) != "" {
		return truncateText(strings.TrimSpace(hookErr.Message), 512)
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return "Import timed out"
	}
	var message *common.Message
	if errors.As(err, &message) {
		return message.Error()
	}
	return "The plugin returned an invalid credential"
}

func parsePluginImportEntries(content string) ([]any, error) {
	content = strings.TrimSpace(content)
	if content == "" {
		return nil, common.NewMessage("Paste at least one credential")
	}
	if len(content) > maxPluginImportContentBytes {
		return nil, common.NewMessage("Import content is too large")
	}
	entries := make([]any, 0, 4)
	if strings.HasPrefix(content, "{") || strings.HasPrefix(content, "[") || strings.HasPrefix(content, "\"") {
		var value any
		if err := common.UnmarshalJsonStr(content, &value); err == nil {
			entries = appendPluginImportValues(entries, value)
			return limitPluginImportEntries(entries)
		}
		if values, err := decodePluginImportJSONValues(content); err == nil {
			entries = append(entries, values...)
			return limitPluginImportEntries(entries)
		}
		if !strings.Contains(content, "\n") {
			return nil, common.NewMessage("Import content contains invalid JSON")
		}
	}
	for line := range strings.SplitSeq(content, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "{") || strings.HasPrefix(line, "[") || strings.HasPrefix(line, "\"") {
			var value any
			if err := common.UnmarshalJsonStr(line, &value); err != nil {
				return nil, common.NewMessage("Import content contains invalid JSON")
			}
			entries = appendPluginImportValues(entries, value)
			continue
		}
		entries = append(entries, line)
	}
	if len(entries) == 0 {
		return nil, common.NewMessage("Paste at least one credential")
	}
	return limitPluginImportEntries(entries)
}

// decodePluginImportJSONValues reads whitespace-separated JSON values, so a
// batch may hold pretty-printed objects pasted one after another.
func decodePluginImportJSONValues(content string) ([]any, error) {
	values := make([]any, 0, 4)
	for index := 0; index < len(content); {
		for index < len(content) && isPluginImportJSONSpace(content[index]) {
			index++
		}
		if index >= len(content) {
			break
		}
		start := index
		switch content[index] {
		case '"':
			closed := false
			for index++; index < len(content); index++ {
				if content[index] == '\\' {
					index++
					continue
				}
				if content[index] == '"' {
					index++
					closed = true
					break
				}
			}
			if !closed {
				return nil, errors.New("unterminated JSON string")
			}
		case '{', '[':
			depth, inString, escaped, closed := 0, false, false, false
			for ; index < len(content); index++ {
				ch := content[index]
				if inString {
					if escaped {
						escaped = false
						continue
					}
					if ch == '\\' {
						escaped = true
						continue
					}
					if ch == '"' {
						inString = false
					}
					continue
				}
				if ch == '"' {
					inString = true
					continue
				}
				if ch == '{' || ch == '[' {
					depth++
					continue
				}
				if ch == '}' || ch == ']' {
					depth--
					if depth == 0 {
						index++
						closed = true
						break
					}
				}
			}
			if !closed || depth != 0 {
				return nil, errors.New("unterminated JSON value")
			}
		default:
			for index < len(content) && !isPluginImportJSONSpace(content[index]) {
				index++
			}
		}
		var value any
		if err := common.UnmarshalJsonStr(content[start:index], &value); err != nil {
			return nil, err
		}
		values = appendPluginImportValues(values, value)
	}
	if len(values) == 0 {
		return nil, errors.New("empty JSON content")
	}
	return values, nil
}

func isPluginImportJSONSpace(ch byte) bool {
	return ch == ' ' || ch == '\n' || ch == '\r' || ch == '\t'
}

func appendPluginImportValues(entries []any, value any) []any {
	if items, ok := value.([]any); ok {
		for _, item := range items {
			entries = appendPluginImportValues(entries, item)
		}
		return entries
	}
	if value == nil {
		return entries
	}
	return append(entries, value)
}

func limitPluginImportEntries(entries []any) ([]any, error) {
	if len(entries) == 0 {
		return nil, common.NewMessage("Paste at least one credential")
	}
	if len(entries) > maxPluginImportEntries {
		return nil, common.NewMessage("Import supports at most {{max}} credentials", map[string]any{"max": maxPluginImportEntries})
	}
	return entries, nil
}
