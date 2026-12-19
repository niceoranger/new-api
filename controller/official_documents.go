package controller

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/billing_setting"
	"golang.org/x/net/html"
)

const (
	officialMetadataOnly = "metadata"
	officialPricesOnly   = "prices"
)

// Only the ID is selectable. Neither a channel, an environment override nor a
// link in a document can supply a URL or credentials to this client.
var officialSources = []officialDocument{
	{ID: -201, Name: "OpenAI", URL: "https://developers.openai.com/api/docs/pricing.md", scope: officialPricesOnly, currency: model.PricingCurrencyUSD, extract: openAIPrices},
	{ID: -203, Name: "OpenAI", URL: "https://developers.openai.com/api/docs/models.md", scope: officialMetadataOnly, icon: "OpenAI", currency: model.PricingCurrencyUSD, extract: openAIModelCatalog},
	{ID: -202, Name: "DeepSeek", URL: "https://api-docs.deepseek.com/zh-cn/quick_start/pricing/", icon: "DeepSeek.Color", currency: model.PricingCurrencyCNY, extract: deepSeekDocument},
}

type officialModel = model.OfficialModel

type officialDocument struct {
	ID      int    `json:"id"`
	Name    string `json:"name"`
	URL     string `json:"url"`
	Version string `json:"version,omitempty"`
	Error   string `json:"error,omitempty"`

	scope, icon, currency string
	extract               func([]byte) (map[string]officialModel, error)
	models                map[string]officialModel
}

// The global transport can be configured to skip TLS checks for relay
// channels. Always verify the publisher's certificate for billing documents.
var officialDocsClient = &http.Client{
	Transport:     &http.Transport{Proxy: http.ProxyFromEnvironment, ForceAttemptHTTP2: true, IdleConnTimeout: 30 * time.Second},
	Timeout:       15 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func readOfficialDocuments(ctx context.Context, sources []officialDocument) []officialDocument {
	docs := slices.Clone(sources)
	var wg sync.WaitGroup
	for i := range docs {
		wg.Go(func() {
			if err := docs[i].read(ctx); err != nil {
				docs[i].Error = err.Error()
			}
		})
	}
	wg.Wait()
	return docs
}

func (doc *officialDocument) read(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, doc.URL, nil)
	if err != nil {
		return err
	}
	if strings.HasSuffix(req.URL.Path, ".md") {
		req.Header.Set("Accept", "text/markdown")
	} else {
		req.Header.Set("Accept", "text/html")
	}
	resp, err := officialDocsClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return errors.New(resp.Status)
	}
	const maxDocumentBytes = 8 << 20
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxDocumentBytes+1))
	if err != nil {
		return err
	}
	if len(body) > maxDocumentBytes {
		return errors.New("official documentation exceeds size limit")
	}
	entries, err := doc.extract(body)
	if err != nil {
		return err
	}
	if len(entries) == 0 {
		return errors.New("no supported model tables in official documentation")
	}
	hasPrices := false
	for name, item := range entries {
		if model.ModelPricingCurrency(name) != doc.currency {
			return fmt.Errorf("unexpected currency for %s", name)
		}
		item.Metadata.Vendor = doc.Name
		item.Metadata.Icon = doc.icon
		item.Metadata.Status = 1
		if err := model.ValidateMetadataValues(item.Metadata); err != nil {
			return err
		}
		if item.Expression != "" {
			hasPrices = true
			if err := billing_setting.SmokeTestExpr(item.Expression); err != nil {
				return fmt.Errorf("invalid price for %s: %w", name, err)
			}
		}
		entries[name] = item
	}
	if doc.scope == officialPricesOnly && !hasPrices {
		return errors.New("no complete standard prices in official documentation")
	}
	// Hash extracted facts, not navigation, tracking or build IDs in the HTML.
	encoded, err := common.Marshal(entries)
	if err != nil {
		return err
	}
	doc.Version = fmt.Sprintf("%x", sha256.Sum256(encoded))
	doc.models = entries
	return nil
}

func documentText(n *html.Node) string {
	var text strings.Builder
	var walk func(*html.Node)
	walk = func(node *html.Node) {
		if node.Type == html.TextNode {
			text.WriteString(node.Data)
			return
		}
		switch node.Data {
		case "script", "style", "sup", "template", "noscript", "svg":
			return
		case "br":
			text.WriteByte(' ')
		}
		for child := range node.ChildNodes() {
			walk(child)
		}
	}
	walk(n)
	return strings.Join(strings.Fields(text.String()), " ")
}

// Keep cells in source order. Provider adapters explicitly check their merged
// headers and row lengths before associating a price with a model.
func documentRows(table *html.Node) [][]string {
	var rows [][]string
	for row := range table.Descendants() {
		if row.Type != html.ElementNode || row.Data != "tr" {
			continue
		}
		var cells []string
		for cell := range row.ChildNodes() {
			if cell.Type == html.ElementNode && (cell.Data == "td" || cell.Data == "th") {
				cells = append(cells, documentText(cell))
			}
		}
		if len(cells) != 0 {
			rows = append(rows, cells)
		}
	}
	return rows
}

var officialID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)
var officialAmount = regexp.MustCompile(`^(0|[1-9][0-9]{0,3})(\.[0-9]{1,8})?$`)

// Only decimal literals with an explicit currency can enter generated code.
// A dash, a missing cell or a promotion is never interpreted as a free model.
func documentAmount(cell, currency string) (string, error) {
	var amount string
	var ok bool
	switch currency {
	case model.PricingCurrencyCNY:
		amount, ok = strings.CutSuffix(cell, "元")
	case model.PricingCurrencyUSD:
		amount, ok = strings.CutPrefix(cell, "$")
	}
	amount = strings.TrimSpace(amount)
	if !ok || !officialAmount.MatchString(amount) {
		return "", errors.New("invalid unit price or currency")
	}
	if strings.Contains(amount, ".") {
		amount = strings.TrimSuffix(strings.TrimRight(amount, "0"), ".")
	}
	if amount == "0" {
		return "", errors.New("zero price requires manual review")
	}
	return amount, nil
}
