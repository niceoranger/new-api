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
	"github.com/QuantumNous/new-api/service"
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
	// Route is the channel proxy a document was read through, without its
	// credentials. It is empty for a direct connection.
	Route string `json:"route,omitempty"`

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

const maxOfficialProxyRoutes = 4

// A vendor can refuse the server's own address while accepting a proxy the
// site already routes traffic through. Per document, try the proxy that last
// worked, then the direct connection, then the proxies set on channels.
var officialDocsRoutes = struct {
	sync.Mutex
	byDocument map[int]string
}{byDocument: make(map[int]string)}

// officialDocsProxyClient is replaced by tests.
var officialDocsProxyClient = newOfficialDocsProxyClient

func newOfficialDocsProxyClient(rawProxyURL string) (*http.Client, error) {
	parsed, _, err := common.ParseProxyURLRuntime(rawProxyURL)
	if err != nil {
		return nil, err
	}
	// The same dialing the relay uses for a channel, with the certificate
	// verification and limits of the direct client above.
	transport := &http.Transport{ForceAttemptHTTP2: true, IdleConnTimeout: 30 * time.Second}
	if err := service.ConfigureProxyTransport(transport, parsed); err != nil {
		return nil, err
	}
	return &http.Client{Transport: transport, Timeout: officialDocsClient.Timeout, CheckRedirect: officialDocsClient.CheckRedirect}, nil
}

// A proxy address can carry credentials, so logs and reports name its endpoint.
func officialRouteLabel(proxyURL string) string {
	if proxyURL == "" {
		return "direct"
	}
	parsed, _, err := common.ParseProxyURLRuntime(proxyURL)
	if err != nil {
		return "proxy"
	}
	return parsed.Scheme + "://" + parsed.Host
}

func (doc *officialDocument) routes(proxies []string) []string {
	officialDocsRoutes.Lock()
	known := officialDocsRoutes.byDocument[doc.ID]
	officialDocsRoutes.Unlock()
	routes := make([]string, 0, len(proxies)+2)
	// A proxy the site no longer uses is not a route, remembered or not.
	if slices.Contains(proxies, known) {
		routes = append(routes, known)
	}
	routes = append(routes, "")
	for _, proxyURL := range proxies[:min(len(proxies), maxOfficialProxyRoutes)] {
		if proxyURL != known {
			routes = append(routes, proxyURL)
		}
	}
	return routes
}

func readOfficialDocuments(ctx context.Context, sources []officialDocument) []officialDocument {
	docs := slices.Clone(sources)
	proxies, err := model.ConfiguredChannelProxies()
	if err != nil {
		common.SysError(common.LogText("failed to list the channel proxies for official documents: %v", err))
	}
	var wg sync.WaitGroup
	for i := range docs {
		wg.Go(func() {
			if err := docs[i].read(ctx, proxies); err != nil {
				docs[i].Error = err.Error()
			}
		})
	}
	wg.Wait()
	return docs
}

func (doc *officialDocument) read(ctx context.Context, proxies []string) error {
	routes := doc.routes(proxies)
	var failures []string
	for _, proxyURL := range routes {
		client := officialDocsClient
		if proxyURL != "" {
			var err error
			if client, err = officialDocsProxyClient(proxyURL); err != nil {
				failures = append(failures, fmt.Sprintf("%s: %v", officialRouteLabel(proxyURL), err))
				continue
			}
		}
		body, err := doc.download(ctx, client)
		if err != nil {
			if len(routes) == 1 {
				return err
			}
			failures = append(failures, fmt.Sprintf("%s: %v", officialRouteLabel(proxyURL), err))
			continue
		}
		officialDocsRoutes.Lock()
		officialDocsRoutes.byDocument[doc.ID] = proxyURL
		officialDocsRoutes.Unlock()
		doc.Route = ""
		if proxyURL != "" {
			doc.Route = officialRouteLabel(proxyURL)
		}
		// Another route would return the same content, so a document that was
		// retrieved but cannot be interpreted is not retried.
		return doc.parse(body)
	}
	return errors.New(strings.Join(failures, "; "))
}

func (doc *officialDocument) download(ctx context.Context, client *http.Client) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, doc.URL, nil)
	if err != nil {
		return nil, err
	}
	if strings.HasSuffix(req.URL.Path, ".md") {
		req.Header.Set("Accept", "text/markdown")
	} else {
		req.Header.Set("Accept", "text/html")
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, errors.New(resp.Status)
	}
	const maxDocumentBytes = 8 << 20
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxDocumentBytes+1))
	if err != nil {
		return nil, err
	}
	if len(body) > maxDocumentBytes {
		return nil, errors.New("official documentation exceeds size limit")
	}
	return body, nil
}

func (doc *officialDocument) parse(body []byte) error {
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
