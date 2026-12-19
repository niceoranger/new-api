package controller

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
)

// Use the system scheduler's master lease, history and cancellation rather
// than starting a crawler on every gateway process.
type officialModelDocsHandler struct{}

func (officialModelDocsHandler) Type() string    { return model.SystemTaskTypeOfficialModelDocs }
func (officialModelDocsHandler) NewPayload() any { return nil }
func (h officialModelDocsHandler) Enabled() bool { return h.Interval() > 0 }
func (officialModelDocsHandler) Interval() time.Duration {
	minutes := common.GetEnvOrDefault("OFFICIAL_MODEL_DOCS_INTERVAL_MINUTES", 360)
	if minutes <= 0 {
		return 0
	}
	return time.Duration(min(minutes, 365*24*60)) * time.Minute
}

type officialModelDocsResult struct {
	model.OfficialSyncReport
	AutoApply      bool               `json:"auto_apply"`
	Documents      []officialDocument `json:"documents"`
	ChangedSources []string           `json:"changed_sources,omitempty"`
}

func (h officialModelDocsHandler) Run(ctx context.Context, task *model.SystemTask, runnerID string) {
	result, err := h.check(ctx)
	finishSystemTaskHandler(ctx, task, runnerID, result, err)
}

func (h officialModelDocsHandler) check(ctx context.Context) (officialModelDocsResult, error) {
	var previous, result officialModelDocsResult
	history, _, err := model.ListSystemTasks(model.SystemTaskFilter{Scope: "history", Type: h.Type()}, 0, 1)
	if err != nil {
		return result, err
	}
	if len(history) > 0 && history[0].Result != "" {
		if err := common.UnmarshalJsonStr(history[0].Result, &previous); err != nil {
			return result, err
		}
	}
	result.Managed = previous.Managed
	result.AutoApply = common.GetEnvOrDefaultBool("OFFICIAL_MODEL_DOCS_AUTO_APPLY", false)
	result.Documents = readOfficialDocuments(ctx, officialSources)
	entries := make(map[string]model.OfficialModel)
	prices := make(map[string]map[string]officialModel)
	var failures []error
	for i, doc := range result.Documents {
		for _, old := range previous.Documents {
			if old.ID != doc.ID || old.Version == "" {
				continue
			}
			if doc.Error != "" {
				// Keep the last known digest for comparison after recovery, never the rates.
				result.Documents[i].Version = old.Version
			} else if old.Version != doc.Version && !slices.Contains(result.ChangedSources, doc.Name) {
				result.ChangedSources = append(result.ChangedSources, doc.Name)
			}
		}
		if doc.Error != "" {
			failures = append(failures, fmt.Errorf("%s: %s", doc.Name, doc.Error))
			continue
		}
		if doc.scope == officialPricesOnly {
			prices[doc.Name] = doc.models
			continue
		}
		for name, entry := range doc.models {
			if _, duplicate := entries[name]; duplicate {
				return result, fmt.Errorf("duplicate upstream model: %s", name)
			}
			entries[name] = entry
		}
	}
	// When catalog and prices are published separately, require a model to
	// appear in the same vendor's current catalog before automatically billing it.
	for name, entry := range entries {
		if quote, ok := prices[entry.Metadata.Vendor][name]; ok {
			entry.Expression = quote.Expression
			entries[name] = entry
		}
	}
	if len(entries) > 0 && ctx.Err() == nil {
		result.OfficialSyncReport, err = model.ReconcileOfficialModels(ctx, entries, previous.Managed, result.AutoApply)
		if err != nil {
			failures = append(failures, err)
		}
	}
	return result, errors.Join(append(failures, ctx.Err())...)
}
