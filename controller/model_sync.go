package controller

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
)

// Retain the locale argument for clients of the original preview endpoint.
// Vendor pages are always read in their native price currency, not translated.
func normalizeLocale(locale string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(locale)) {
	case "", "zh", "zh-cn":
		return "zh", true
	case "en":
		return "en", true
	case "ja":
		return "ja", true
	default:
		return "", false
	}
}

type metadataSyncSource struct {
	Locale     string             `json:"locale"`
	Documents  []officialDocument `json:"documents"`
	Version    string             `json:"version"`
	configured map[string][]int
}

type metadataSyncField struct {
	Field    string `json:"field"`
	Local    any    `json:"local"`
	Upstream any    `json:"upstream"`
}

type metadataSyncCandidate struct {
	ModelName      string                `json:"model_name"`
	Kind           string                `json:"kind"`
	Scope          string                `json:"scope"`
	RecordVersion  string                `json:"record_version"`
	Fields         []metadataSyncField   `json:"fields"`
	Upstream       *model.MetadataValues `json:"upstream,omitempty"`
	VendorToCreate string                `json:"vendor_to_create,omitempty"`
}

func fetchMetadataCatalog(ctx context.Context, locale string) (metadataSyncSource, map[string]model.MetadataValues, map[string]model.Vendor, error) {
	resolved, valid := normalizeLocale(locale)
	if !valid {
		return metadataSyncSource{}, nil, nil, errors.New("unsupported metadata language")
	}
	configured, err := model.GetConfiguredModelChannels()
	if err != nil {
		return metadataSyncSource{}, nil, nil, err
	}
	var sources []officialDocument
	for _, doc := range officialSources {
		if doc.scope != officialPricesOnly {
			sources = append(sources, doc)
		}
	}
	source := metadataSyncSource{Locale: resolved, Documents: readOfficialDocuments(ctx, sources), configured: configured}
	models := make(map[string]model.MetadataValues)
	vendors := make(map[string]model.Vendor)
	for _, doc := range source.Documents {
		if doc.Error != "" {
			continue
		}
		vendors[doc.Name] = model.Vendor{Name: doc.Name, Icon: doc.icon, Status: 1}
		model.MatchOfficialVersionLabels(doc.models, configured)
		for name, item := range doc.models {
			if _, duplicate := models[name]; duplicate {
				return source, nil, nil, fmt.Errorf("duplicate upstream model: %s", name)
			}
			models[name] = item.Metadata
		}
	}
	if len(models) == 0 {
		return source, nil, nil, common.NewMessage("No official model documentation is available")
	}
	encoded, err := common.Marshal([]any{source.Locale, models, vendors})
	if err != nil {
		return source, nil, nil, err
	}
	source.Version = fmt.Sprintf("%x", sha256.Sum256(encoded))
	return source, models, vendors, nil
}

// Visibility, name rules and routing are site policy. Missing documentation
// fields must not be presented or accepted as instructions to clear them.
func publishedMetadata(values model.MetadataValues) map[string]string {
	return map[string]string{"description": values.Description, "icon": values.Icon, "tags": values.Tags, "vendor": values.Vendor, "endpoints": values.Endpoints}
}

func SyncUpstreamPreview(c *gin.Context) {
	source, upstream, _, err := fetchMetadataCatalog(c.Request.Context(), c.Query("locale"))
	if err != nil {
		common.ApiError(c, err)
		return
	}
	locals, vendors, err := model.GetMetadataSyncState(model.DB)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	missing, err := model.GetMissingModels()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	allNames := make(map[string]bool)
	for name := range locals {
		allNames[name] = true
	}
	for name := range source.configured {
		allNames[name] = true
	}
	for _, name := range missing {
		allNames[name] = true
	}
	for name := range upstream {
		if !allNames[name] {
			allNames[name] = false
		}
	}
	vendorByID := make(map[int]*model.Vendor)
	for _, vendor := range vendors {
		vendorByID[vendor.Id] = vendor
	}
	candidates := make([]metadataSyncCandidate, 0, len(allNames))
	for _, name := range slices.Sorted(maps.Keys(allNames)) {
		candidate := metadataSyncCandidate{ModelName: name, Scope: "catalog", Kind: "create", Fields: []metadataSyncField{}}
		if allNames[name] {
			candidate.Scope = "site"
		}
		local := locals[name]
		up, found := upstream[name]
		if !found {
			candidate.Kind = "missing_upstream"
			candidates = append(candidates, candidate)
			continue
		}
		candidate.Upstream = &up
		var localVendor *model.Vendor
		if local != nil {
			localVendor = vendorByID[local.VendorID]
		}
		upVendor := model.FindMetadataVendor(vendors, up.Vendor)
		candidate.RecordVersion = model.MetadataRecordVersion(local, localVendor, upVendor)
		if local != nil && (local.SyncOfficial == 0 || local.NameRule != model.NameRuleExact) {
			candidate.Kind = "blocked"
			candidates = append(candidates, candidate)
			continue
		}
		if upVendor == nil {
			candidate.VendorToCreate = up.Vendor
		}
		localValues := model.MetadataValues{}
		if local != nil {
			candidate.Kind = "update"
			localValues = model.MetadataValues{Description: local.Description, Icon: local.Icon, Tags: local.Tags, Endpoints: local.Endpoints}
			if localVendor != nil {
				localValues.Vendor = localVendor.Name
			}
		}
		localFields, upFields := publishedMetadata(localValues), publishedMetadata(up)
		for _, field := range model.MetadataSyncFields {
			if upFields[field] != "" && localFields[field] != upFields[field] {
				candidate.Fields = append(candidate.Fields, metadataSyncField{Field: field, Local: localFields[field], Upstream: upFields[field]})
			}
		}
		if local != nil && len(candidate.Fields) == 0 {
			candidate.Kind = "unchanged"
		}
		candidates = append(candidates, candidate)
	}
	common.ApiSuccess(c, gin.H{"source": source, "candidates": candidates})
}

func SyncUpstreamModels(c *gin.Context) {
	var request struct {
		Locale        string                        `json:"locale"`
		SourceVersion string                        `json:"source_version"`
		Selections    []model.MetadataSyncSelection `json:"selections"`
	}
	if err := common.DecodeJson(c.Request.Body, &request); err != nil || len(request.Selections) == 0 || request.SourceVersion == "" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "Preview and select metadata changes before applying"})
		return
	}
	source, upstream, vendors, err := fetchMetadataCatalog(c.Request.Context(), request.Locale)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if source.Version != request.SourceVersion {
		c.JSON(http.StatusConflict, gin.H{"success": false, "message": "Upstream metadata changed; preview again"})
		return
	}
	updates := make([]model.MetadataSyncUpdate, 0, len(request.Selections))
	for _, selection := range request.Selections {
		values, exists := upstream[selection.ModelName]
		if !exists {
			c.JSON(http.StatusConflict, gin.H{"success": false, "message": "Selected upstream model is no longer available"})
			return
		}
		published := publishedMetadata(values)
		for _, field := range selection.Fields {
			if published[field] == "" {
				common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Selected fields are not published by the vendor"))
				return
			}
		}
		updates = append(updates, model.MetadataSyncUpdate{MetadataSyncSelection: selection, Values: values})
	}
	result, err := model.ApplyMetadataSync(updates, vendors)
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, model.ErrMetadataSyncConflict) {
			status = http.StatusConflict
		}
		c.JSON(status, gin.H{"success": false, "message": err.Error()})
		return
	}
	recordManageAudit(c, "model.metadata.sync", map[string]any{"created_models": result.CreatedModels, "updated_models": result.UpdatedModels, "created_vendors": result.CreatedVendors})
	common.ApiSuccess(c, result)
}
