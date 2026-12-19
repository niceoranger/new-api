package controller

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/model"
)

// The official Markdown catalog lists featured models a second time in the
// full catalog. The model ID is the link slug, not the marketing title.
func openAIModelCatalog(body []byte) (map[string]officialModel, error) {
	entries := make(map[string]officialModel)
	for line := range strings.SplitSeq(string(body), "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "- [") {
			continue
		}
		_, link, ok := strings.Cut(line, "](/api/docs/models/")
		if !ok {
			continue
		}
		name, description, ok := strings.Cut(link, ".md): ")
		if !ok || !officialID.MatchString(name) || strings.TrimSpace(description) == "" {
			continue
		}
		if old, exists := entries[name]; exists && old.Metadata.Description != description {
			return nil, fmt.Errorf("conflicting OpenAI descriptions for %s", name)
		}
		entries[name] = officialModel{Metadata: model.MetadataValues{Description: description}}
	}
	return entries, nil
}

var openAIContextRule = regexp.MustCompile(`use Short for requests with up to ([1-9][0-9]{0,2}(?:,[0-9]{3}){1,2}) input tokens, including cached input\. Above ([0-9,]+) input tokens, Long rates apply to all input and output tokens in that request\.`)

// Markdown includes the complete tables, even rows collapsed behind “All
// models” on the HTML page. A section ends at the first non-table paragraph;
// never search forward for replacement rows in Fast, Batch or fine-tuning.
func openAIStandardTables(section, heading string) ([][][]string, error) {
	before, data, found := strings.Cut(section, heading)
	if !found || !strings.HasSuffix(strings.TrimSpace(before), "\nStandard") || !strings.HasPrefix(data, "\n") {
		return nil, errors.New("missing OpenAI Standard pricing section")
	}
	var tables [][][]string
	var rows [][]string
	for line := range strings.SplitSeq(strings.TrimSpace(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			if len(rows) > 0 {
				tables = append(tables, rows)
				rows = nil
			}
			continue
		}
		if !strings.HasPrefix(line, "|") || !strings.HasSuffix(line, "|") {
			break
		}
		cells := strings.Split(strings.TrimSuffix(line[1:], "|"), "|")
		for i := range cells {
			cells[i] = strings.TrimSpace(cells[i])
		}
		if len(rows) > 0 && len(cells) != len(rows[0]) {
			return nil, errors.New("inconsistent OpenAI pricing columns")
		}
		rows = append(rows, cells)
	}
	if len(rows) > 0 {
		tables = append(tables, rows)
	}
	if len(tables) == 0 {
		return nil, errors.New("missing OpenAI Standard price table")
	}
	for _, table := range tables {
		if len(table) < 3 || slices.ContainsFunc(table[1], func(cell string) bool { return cell != "---" }) {
			return nil, errors.New("incomplete OpenAI pricing table")
		}
	}
	return tables, nil
}

func openAIPrices(body []byte) (map[string]officialModel, error) {
	markdown := strings.ReplaceAll(string(body), "\r\n", "\n")
	_, text, ok := strings.Cut(markdown, `<a id="text-tokens"></a>`)
	if !ok {
		return nil, errors.New("missing OpenAI text token pricing")
	}
	text, multimodal, _ := strings.Cut(text, `<a id="image-tokens"></a>`)
	intro, _, _ := strings.Cut(text, "### Standard pricing data")
	if !strings.Contains(intro, "Prices per 1M tokens.") {
		return nil, errors.New("unexpected OpenAI text pricing unit")
	}
	bounds := openAIContextRule.FindStringSubmatch(strings.ReplaceAll(intro, "**", ""))
	if bounds == nil || bounds[1] != bounds[2] {
		return nil, errors.New("unknown OpenAI long-context rule")
	}
	threshold, err := strconv.Atoi(strings.ReplaceAll(bounds[1], ",", ""))
	if err != nil || threshold > 10_000_000 {
		return nil, errors.New("invalid OpenAI context threshold")
	}
	tables, err := openAIStandardTables(text, "### Standard pricing data")
	if err != nil {
		return nil, err
	}
	entries := make(map[string]officialModel)
	tieredHeader := []string{"Model"}
	for _, band := range []string{"Short context ", "Long context "} {
		for _, field := range []string{"input", "output", "cached input", "30m write", "12h write"} {
			tieredHeader = append(tieredHeader, band+field)
		}
	}
	for _, table := range tables {
		tiered := slices.Equal(table[0], tieredHeader)
		if !tiered && !slices.Equal(table[0], []string{"Model", "Input", "Output", "Cached input"}) {
			return nil, errors.New("unknown OpenAI Standard price columns")
		}
		for _, row := range table[2:] {
			name := row[0]
			// Qualified marketing labels are not API names. In particular do
			// not strip a context qualifier from an older model's name.
			if !officialID.MatchString(name) || !strings.HasPrefix(name, "gpt-") || strings.HasPrefix(name, "gpt-image-") {
				continue
			}
			if _, duplicate := entries[name]; duplicate {
				return nil, fmt.Errorf("duplicate OpenAI price: %s", name)
			}
			rates := openAIAmounts(row[1:])
			var expression string
			switch {
			case len(rates) == 10:
				// The 12h write is twice the 30m write and the engine bills that
				// fixed multiple without a separate cc12h term, so only the 30m
				// write is listed. The 12h columns stay parsed for validation.
				expression = fmt.Sprintf(`len <= %d ? tier("standard", p * %s + c * %s + cr * %s + cc * %s) : tier("long_context", p * %s + c * %s + cr * %s + cc * %s)`, threshold, rates[0], rates[1], rates[2], rates[3], rates[5], rates[6], rates[7], rates[8])
			case len(rates) == 3 && !strings.Contains(name, "astra"):
				expression = fmt.Sprintf(`tier("standard", p * %s + c * %s + cr * %s)`, rates[0], rates[1], rates[2])
			}
			entries[name] = officialModel{Expression: expression}
		}
	}
	units, images, found := strings.Cut(multimodal, `<a id="image-generation"></a>`)
	if !found || !strings.Contains(units, "Prices per 1M tokens unless noted.") {
		return nil, errors.New("missing OpenAI image pricing unit")
	}
	tables, err = openAIStandardTables(images, "### Grouped Pricing Table data")
	if err != nil {
		return nil, err
	}
	if len(tables) != 1 || !slices.Equal(tables[0][0], []string{"Model", "Modality", "Input", "Output", "Cached input"}) {
		return nil, errors.New("unknown OpenAI image price columns")
	}
	groups := make(map[string]map[string][]string)
	for _, row := range tables[0][2:] {
		name, modality := row[0], row[1]
		if !officialID.MatchString(name) || !strings.HasPrefix(name, "gpt-image-") {
			continue
		}
		if groups[name] == nil {
			groups[name] = make(map[string][]string)
		}
		if _, exists := groups[name][modality]; exists {
			return nil, fmt.Errorf("duplicate OpenAI image modality: %s", name)
		}
		groups[name][modality] = row[2:]
	}
	for name, group := range groups {
		text, image := group["Text"], group["Image"]
		var expression string
		if len(group) == 2 && text != nil && image != nil && text[1] == "-" {
			rates := openAIAmounts([]string{text[0], text[2], image[0], image[2], image[1]})
			if len(rates) == 5 {
				expression = fmt.Sprintf(`tier("standard", p * %s + cr * %s + img * %s + img_cr * %s + c * %s)`, rates[0], rates[1], rates[2], rates[3], rates[4])
			}
		}
		entries[name] = officialModel{Expression: expression}
	}
	return entries, nil
}

// A missing or invalid rate makes the whole model ineligible, not free.
func openAIAmounts(cells []string) []string {
	amounts := make([]string, len(cells))
	for i, cell := range cells {
		amount, err := documentAmount(cell, model.PricingCurrencyUSD)
		if err != nil {
			return nil
		}
		amounts[i] = amount
	}
	return amounts
}
