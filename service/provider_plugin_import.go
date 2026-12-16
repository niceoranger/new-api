package service

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
)

const (
	maxPluginImportContentBytes = 1 << 20
	maxPluginImportEntries      = 200
	pluginImportConcurrency     = 3
)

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
	err    string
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
			callCtx, cancel := context.WithTimeout(ctx, pluginCredentialHookTimeout)
			defer cancel()
			hookCtx := PluginCredentialHookContext(callCtx, plugin, baseURL, proxy)
			result, importErr := plugin.CallImportCredential(hookCtx, baseURL, config, entry)
			if importErr != nil {
				outcomes[index] = pluginImportOutcome{err: pluginImportErrorMessage(importErr)}
				return
			}
			outcomes[index] = pluginImportOutcome{result: result}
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
	for index := range outcomes {
		outcome := outcomes[index]
		item := PluginImportItem{Index: index + 1}
		if outcome.err != "" {
			item.Error = outcome.err
			result.Failed++
			result.Items = append(result.Items, item)
			continue
		}
		view, storeErr := StorePluginLoginCredential(channelID, plugin.Meta.Key, nil, true, outcome.result)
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
	}
	return result, nil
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
