package controller

import (
	"bytes"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/billing_setting"
	"golang.org/x/net/html"
)

// The Chinese pricing page publishes model names and version IDs in separate
// rows of the same table. A version is not an instruction to rewrite routing.
func deepSeekDocument(body []byte) (map[string]officialModel, error) {
	root, err := html.Parse(bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	var rows [][]string
	for n := range root.Descendants() {
		if n.Type != html.ElementNode || n.Data != "table" {
			continue
		}
		table := documentRows(n)
		if len(table) > 0 && table[0][0] == "模型" {
			if rows != nil {
				return nil, errors.New("ambiguous DeepSeek model tables")
			}
			rows = table
		}
	}
	if len(rows) == 0 || len(rows[0]) < 2 {
		return nil, errors.New("missing DeepSeek model table")
	}
	names := rows[0][1:]
	var versions, windows, outputs []string
	capabilities := make([][]string, len(names))
	var prices [6][]string
	for i, row := range rows {
		switch row[0] {
		case "模型版本":
			versions = row[1:]
		case "上下文长度":
			windows = row[1:]
		case "输出长度":
			outputs = row[1:]
		case "功能", "Tool Calls", "Responses API", "Anthropic API", "图像理解":
			if row[0] == "功能" {
				row = row[1:]
			}
			if len(row) == len(names)+1 {
				for col, value := range row[1:] {
					if value == "支持" {
						capabilities[col] = append(capabilities[col], row[0])
					}
				}
			}
		case "价格":
			if prices[0] != nil || i+len(prices) > len(rows) {
				return nil, errors.New("incomplete or duplicate DeepSeek pricing table")
			}
			// The category cell spans two rows. Check all six labels and widths
			// rather than relying on the order of numbers in the whole page.
			for j, labels := range [][]string{
				{"价格", "百万tokens输入（缓存命中）", "空闲时段"}, {"高峰时段"},
				{"百万tokens输入（缓存未命中）", "空闲时段"}, {"高峰时段"},
				{"百万tokens输出", "空闲时段"}, {"高峰时段"},
			} {
				cells := rows[i+j]
				if len(cells) != len(labels)+len(names) {
					return nil, errors.New("unexpected DeepSeek pricing columns")
				}
				for k, label := range labels {
					if strings.ReplaceAll(cells[k], " ", "") != label {
						return nil, errors.New("unexpected DeepSeek price category or unit")
					}
				}
				prices[j] = cells[len(labels):]
			}
		}
	}
	if len(versions) != len(names) || prices[0] == nil ||
		(len(windows) != 1 && len(windows) != len(names)) || (len(outputs) != 1 && len(outputs) != len(names)) {
		return nil, errors.New("incomplete DeepSeek model data")
	}
	notes := strings.ReplaceAll(documentText(root), " ", "")
	if !strings.Contains(notes, "北京时间周一至周五（不含中国法定节假日）9:00-12:00、14:00-18:00为高峰时段") {
		return nil, errors.New("DeepSeek peak window requires review")
	}
	entries := make(map[string]officialModel)
	seen := make(map[string]bool)
	for col, name := range names {
		version := versions[col]
		var rates [6]string
		for j, cells := range prices {
			amount, err := documentAmount(cells[col], model.PricingCurrencyCNY)
			if err != nil {
				return nil, fmt.Errorf("DeepSeek price column %d: %w", col+1, err)
			}
			rates[j] = amount
		}
		desc := fmt.Sprintf("%s · %s · 上下文 %s · 输出 %s", name, version, windows[min(col, len(windows)-1)], outputs[min(col, len(outputs)-1)])
		item := officialModel{
			Metadata:   model.MetadataValues{Description: desc, Tags: strings.Join(capabilities[col], ",")},
			Expression: fmt.Sprintf(billing_setting.DeepSeekPeak+` ? tier("peak", p * %s + cr * %s + c * %s) : tier("off_peak", p * %s + cr * %s + c * %s)`, rates[3], rates[1], rates[5], rates[2], rates[0], rates[4]),
		}
		ids := []string{name, version}
		if name == "deepseek-flash" && strings.Contains(notes, "旧模型名deepseek-v4-flash、deepseek-v4-flash-vision-exp仍可调用") && strings.Contains(notes, "由"+version+"模型提供服务，并按Flash价格计费") {
			ids = append(ids, "deepseek-v4-flash", "deepseek-v4-flash-vision-exp")
		}
		for _, id := range slices.Compact(ids) {
			if !officialID.MatchString(id) || !strings.HasPrefix(strings.ToLower(id), "deepseek-") {
				return nil, errors.New("invalid DeepSeek model ID")
			}
			if seen[strings.ToLower(id)] {
				return nil, fmt.Errorf("ambiguous DeepSeek model ID: %s", id)
			}
			seen[strings.ToLower(id)] = true
			item.VersionLabel = id == version && id != name
			entries[id] = item
		}
	}
	return entries, nil
}
