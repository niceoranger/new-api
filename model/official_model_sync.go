package model

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/setting/billing_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"gorm.io/gorm"
)

// OfficialModel is a validated, exact model ID's documentation entry. An
// empty expression means the page did not publish a complete supported price.
type OfficialModel struct {
	Metadata     MetadataValues
	Expression   string
	VersionLabel bool
}

// A vendor's human-readable version label can use different capitalization
// than the channel (e.g. V4.1-Flash vs v4.1-flash). Only bind a unique ASCII
// spelling. API IDs, punctuation, release suffixes and routing stay untouched.
func MatchOfficialVersionLabels(entries map[string]OfficialModel, configured map[string][]int) {
	spellings := make(map[string]string)
	for name := range configured {
		key := strings.ToLower(name)
		if _, exists := spellings[key]; exists {
			spellings[key] = ""
		} else {
			spellings[key] = name
		}
	}
	for name, item := range entries {
		if !item.VersionLabel {
			continue
		}
		local := spellings[strings.ToLower(name)]
		if local == "" || len(local) != len(name) || !strings.EqualFold(local, name) {
			continue
		}
		if _, exists := entries[local]; !exists {
			entries[local] = item
			delete(entries, name)
		}
	}
}

type OfficialModelVersions struct {
	Metadata string `json:"metadata,omitempty"`
	Pricing  string `json:"pricing,omitempty"`
}

type OfficialSyncReport struct {
	MetadataChanges []string                         `json:"metadata_changes,omitempty"`
	PriceChanges    []string                         `json:"price_changes,omitempty"`
	Unpriced        []string                         `json:"incomplete_prices,omitempty"`
	Unmatched       []string                         `json:"unmatched,omitempty"`
	Protected       []string                         `json:"protected,omitempty"`
	Applied         bool                             `json:"applied"`
	Managed         map[string]OfficialModelVersions `json:"managed,omitempty"`
}

func officialMetadataVersion(values MetadataValues) string {
	encoded, _ := common.Marshal(values)
	return fmt.Sprintf("%x", sha256.Sum256(encoded))
}

// ReconcileOfficialModels only takes ownership of newly written values. A
// missing history entry is never permission to overwrite an existing record.
// Hold the same locks in the same order as DeleteModelMetadata, so a price
// cannot be installed after a concurrent opt-out or a failed metadata write.
func ReconcileOfficialModels(ctx context.Context, entries map[string]OfficialModel, previous map[string]OfficialModelVersions, apply bool) (OfficialSyncReport, error) {
	report := OfficialSyncReport{Managed: maps.Clone(previous)}
	if report.Managed == nil {
		report.Managed = make(map[string]OfficialModelVersions)
	}
	if !apply {
		db := DB.WithContext(ctx)
		values, _, _, err := readModelPricingMaps(db)
		if err != nil {
			return report, err
		}
		err = report.compare(db, values, entries, false)
		return report, err
	}
	metadataMutationMu.Lock()
	defer metadataMutationMu.Unlock()
	unchanged := errors.New("no managed model changes")
	err := mutateModelPricingOptions(func(tx *gorm.DB, values map[string]map[string]any) error {
		tx = tx.WithContext(ctx)
		if err := lockMetadataMutation(tx); err != nil {
			return err
		}
		if err := report.compare(tx, values, entries, true); err != nil {
			return err
		}
		if len(report.MetadataChanges) == 0 && len(report.PriceChanges) == 0 {
			return unchanged // roll back any first-run option anchors, don't publish
		}
		return ctx.Err()
	})
	if errors.Is(err, unchanged) {
		return report, nil
	}
	if err != nil {
		report.Managed = previous
		return report, err
	}
	if len(report.MetadataChanges) > 0 {
		BumpSyncTopic(SyncTopicModels)
	}
	report.Applied = true
	return report, nil
}

func (r *OfficialSyncReport) compare(tx *gorm.DB, prices map[string]map[string]any, entries map[string]OfficialModel, apply bool) error {
	db := tx
	if apply {
		db = lockForUpdate(tx)
	}
	locals, vendors, err := GetMetadataSyncState(db)
	if err != nil {
		return err
	}
	configured, err := getConfiguredModelChannels(db.Session(&gorm.Session{}))
	if err != nil {
		return err
	}
	MatchOfficialVersionLabels(entries, configured)
	byID := make(map[int]*Vendor)
	for _, vendor := range vendors {
		byID[vendor.Id] = vendor
	}
	sources := make(map[string]Vendor)
	var updates []MetadataSyncUpdate
	generation := jsplugin.DefaultRegistry.Generation()
	for _, name := range slices.Sorted(maps.Keys(configured)) {
		entry, found := entries[name]
		if !found {
			r.Unmatched = append(r.Unmatched, name)
			continue
		}
		local := locals[name]
		versions := r.Managed[name]
		// A manual deletion after an import is an opt-out, not a missing row.
		deleted := local == nil && versions.Metadata != ""
		disabled := local != nil && (local.SyncOfficial == 0 || local.NameRule != NameRuleExact)
		if deleted || disabled {
			r.Protected = append(r.Protected, name)
			continue
		}
		// A synthetic exact record would otherwise override a site's rule,
		// including a rule that intentionally hides this model.
		if local == nil {
			matched := false
			for _, rule := range locals {
				if rule.MatchesName(name) || strings.EqualFold(rule.ModelName, name) {
					matched = true
					break
				}
			}
			if matched {
				r.Protected = append(r.Protected, name)
				continue
			}
		}
		up := entry.Metadata
		vendor := FindMetadataVendor(vendors, up.Vendor)
		selection := MetadataSyncSelection{ModelName: name, Create: local == nil}
		var current *Vendor
		if local != nil {
			current = byID[local.VendorID]
		}
		if current != nil && !strings.EqualFold(strings.TrimSpace(current.Name), up.Vendor) {
			r.Protected = append(r.Protected, name)
			continue
		}
		selection.RecordVersion = MetadataRecordVersion(local, current, vendor)
		canEdit := local == nil
		if local != nil && current != nil {
			before := MetadataValues{Description: local.Description, Icon: local.Icon, Tags: local.Tags, Vendor: up.Vendor, Endpoints: local.Endpoints, NameRule: local.NameRule, Status: local.Status}
			canEdit = versions.Metadata == officialMetadataVersion(before)
			if up.Description != "" && up.Description != before.Description {
				selection.Fields = append(selection.Fields, "description")
				before.Description = up.Description
			}
			if up.Tags != "" && up.Tags != before.Tags {
				selection.Fields = append(selection.Fields, "tags")
				before.Tags = up.Tags
			}
			up = before
		}
		protected := !canEdit
		if !canEdit && versions.Metadata != "" {
			versions.Metadata = "manual"
		}
		if canEdit && (selection.Create || len(selection.Fields) > 0) {
			if err := ValidateMetadataValues(up); err != nil {
				return err
			}
			r.MetadataChanges = append(r.MetadataChanges, name)
			if apply {
				sources[up.Vendor] = Vendor{Name: up.Vendor, Icon: up.Icon, Status: 1}
				updates = append(updates, MetadataSyncUpdate{MetadataSyncSelection: selection, Values: up})
				versions.Metadata = officialMetadataVersion(up)
			}
		}
		configuredPrice := modelPricingValues(prices, name)
		effective := effectiveModelPricing(prices, name)
		_, pluginAlias := ResolveTaskModelAlias(generation, name)
		switch {
		case entry.Expression == "":
			r.Unpriced = append(r.Unpriced, name)
		case (len(configuredPrice) > 0 || versions.Pricing != "") && versions.Pricing != ModelPricingVersion(configuredPrice):
			// Don't import over an administrator's reset, even on later runs.
			if versions.Pricing != "" {
				versions.Pricing = "manual"
			}
			protected = true
		case ratio_setting.FormatMatchingModelName(name) != name, len(generation.PluginsByModel(name)) > 0, pluginAlias:
			protected = true
		case effective["billing_setting.billing_expr"] != entry.Expression:
			r.PriceChanges = append(r.PriceChanges, name)
			if apply {
				price := PricingValues{"billing_setting.billing_mode": billing_setting.BillingModeTieredExpr, "billing_setting.billing_expr": entry.Expression}
				if err := validateModelPricing(name, price, configuredPrice); err != nil {
					return err
				}
				replaceModelPricing(prices, name, price)
				versions.Pricing = ModelPricingVersion(price)
			}
		}
		if protected {
			r.Protected = append(r.Protected, name)
		}
		if versions == (OfficialModelVersions{}) {
			delete(r.Managed, name)
		} else {
			r.Managed[name] = versions
		}
	}
	if len(updates) == 0 {
		return nil
	}
	return applyMetadataSyncTx(tx, updates, sources, locals, vendors, &MetadataSyncResult{})
}

// ConfiguredChannelProxies lists the proxies already set on channels, enabled
// channels first and each address once. Official documents are read through
// them when a vendor refuses the direct connection. Channel settings are only
// read here; a malformed row is skipped instead of being rewritten.
func ConfiguredChannelProxies() ([]string, error) {
	var channels []Channel
	if err := DB.Select("id", "status", "setting").Order("id").Find(&channels).Error; err != nil {
		return nil, err
	}
	proxies := make([]string, 0, 2)
	for _, enabled := range []bool{true, false} {
		for _, channel := range channels {
			if channel.Setting == nil || (channel.Status == common.ChannelStatusEnabled) != enabled {
				continue
			}
			var settings dto.ChannelSettings
			if common.UnmarshalJsonStr(*channel.Setting, &settings) != nil {
				continue
			}
			if proxyURL := strings.TrimSpace(settings.Proxy); proxyURL != "" && !slices.Contains(proxies, proxyURL) {
				proxies = append(proxies, proxyURL)
			}
		}
	}
	return proxies, nil
}
