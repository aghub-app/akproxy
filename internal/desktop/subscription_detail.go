package desktop

import (
	"strings"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy"
)

// SubscriptionAccountDetail is the read-only detail snapshot for one subscription account.
type SubscriptionAccountDetail struct {
	ID                   string           `json:"id"`
	Page                 string           `json:"page"`
	Provider             string           `json:"provider"`
	Label                string           `json:"label"`
	AuthKind             string           `json:"authKind"`
	NeedsReauthorization bool             `json:"needsReauthorization"`
	UpdatedAt            string           `json:"updatedAt,omitempty"`
	KeyMask              string           `json:"keyMask,omitempty"`
	ModelDetails         []APISourceModel `json:"modelDetails,omitempty"`
}

// SubscriptionAccountDetail returns local metadata and currently available models for one subscription account.
// It strictly reads local storage and in-memory registries without making network requests.
func (r *Runtime) SubscriptionAccountDetail(page, id string) (SubscriptionAccountDetail, error) {
	page = strings.TrimSpace(page)
	id = strings.TrimSpace(id)
	registry := r.subscriptions()
	service := registry.byID[page]
	if service == nil || id == "" {
		return SubscriptionAccountDetail{}, NewAppError(ErrCodeNotFound, "账号不存在", "", map[string]string{"resource": "account"})
	}

	if service.keyPlan != nil {
		records, err := r.sourceRecords()
		if err != nil {
			return SubscriptionAccountDetail{}, err
		}
		idx := findSourceIndex(records, id)
		if idx < 0 || records[idx].Page != page {
			return SubscriptionAccountDetail{}, NewAppError(ErrCodeNotFound, "账号不存在", "", map[string]string{"resource": "account"})
		}
		rec := records[idx]
		ids := rec.modelIDs()
		models := make([]APISourceModel, 0, len(ids))
		for _, modelID := range ids {
			cleaned := rec.displayText(modelID)
			if cleaned == "" {
				continue
			}
			models = append(models, r.enrichSubscriptionModel(service.catalogID, APISourceModel{ID: cleaned}))
		}
		dto := rec.toDTO()
		return SubscriptionAccountDetail{
			ID:           rec.ID,
			Page:         page,
			Provider:     page,
			Label:        dto.KeyMask,
			AuthKind:     service.kind,
			UpdatedAt:    rec.UpdatedAt,
			KeyMask:      dto.KeyMask,
			ModelDetails: models,
		}, nil
	}

	records, err := r.accountRecords()
	if err != nil {
		return SubscriptionAccountDetail{}, err
	}
	for _, record := range records {
		if record == nil || record.ID != id || registry.providers[record.Provider].service != service {
			continue
		}
		detail := SubscriptionAccountDetail{
			ID:       record.ID,
			Page:     page,
			Provider: record.Provider,
			Label:    accountLabel(record),
			AuthKind: service.kind,
		}
		updatedAt := record.UpdatedAt
		if current := r.activeAccount(record.ID); current != nil {
			detail.NeedsReauthorization = needsReauthorization(current)
			if current.UpdatedAt.After(updatedAt) {
				updatedAt = current.UpdatedAt
			}
		}
		if !updatedAt.IsZero() {
			detail.UpdatedAt = updatedAt.UTC().Format("2006-01-02T15:04:05Z")
		}

		reg := cliproxy.GlobalModelRegistry()
		var rawModels []*cliproxy.ModelInfo
		if reg != nil {
			rawModels = reg.GetModelsForClient(record.ID)
			if len(rawModels) == 0 && record.Provider != "" {
				rawModels = reg.GetAvailableModelsByProvider(record.Provider)
			}
		}
		detail.ModelDetails = r.buildSubscriptionModels(registry.providers[record.Provider].catalogID, rawModels)
		return detail, nil
	}

	return SubscriptionAccountDetail{}, NewAppError(ErrCodeNotFound, "账号不存在", "", map[string]string{"resource": "account"})
}

func (r *Runtime) buildSubscriptionModels(catProvider string, raw []*cliproxy.ModelInfo) []APISourceModel {
	if len(raw) == 0 {
		return []APISourceModel{}
	}
	seen := make(map[string]bool, len(raw))
	out := make([]APISourceModel, 0, len(raw))
	for _, info := range raw {
		if info == nil {
			continue
		}
		modelID := strings.TrimSpace(info.ID)
		if modelID == "" || seen[modelID] || strings.Contains(modelID, "://") {
			continue
		}
		seen[modelID] = true
		item := APISourceModel{ID: modelID}
		if display := strings.TrimSpace(info.DisplayName); display != "" && display != modelID {
			item.Name = display
		}
		if info.ContextLength > 0 {
			item.ContextLimit = info.ContextLength
		} else if info.InputTokenLimit > 0 {
			item.ContextLimit = info.InputTokenLimit
		}
		if info.MaxCompletionTokens > 0 {
			item.OutputLimit = info.MaxCompletionTokens
		} else if info.OutputTokenLimit > 0 {
			item.OutputLimit = info.OutputTokenLimit
		}
		if info.Thinking != nil {
			item.Reasoning = true
		}
		item.InputModalities = detailModalities(info.SupportedInputModalities)
		out = append(out, r.enrichSubscriptionModel(catProvider, item))
	}
	return out
}

func (r *Runtime) enrichSubscriptionModel(catProvider string, item APISourceModel) APISourceModel {
	if r.catalog == nil || catProvider == "" {
		return item
	}
	meta, ok := r.catalog.CachedModel(catProvider, item.ID)
	if !ok {
		return item
	}
	if item.Name == "" {
		if display := strings.TrimSpace(meta.Name); display != "" && display != item.ID && !strings.Contains(display, "://") {
			item.Name = display
		}
	}
	if item.ContextLimit == 0 && meta.ContextLimit > 0 {
		item.ContextLimit = meta.ContextLimit
	}
	if item.OutputLimit == 0 && meta.OutputLimit > 0 {
		item.OutputLimit = meta.OutputLimit
	}
	if !item.Reasoning && meta.Reasoning {
		item.Reasoning = true
	}
	if len(item.InputModalities) == 0 {
		item.InputModalities = detailModalities(meta.InputModalities)
	}
	return item
}

func detailModalities(values []string) []string {
	var modalities []string
	for _, value := range values {
		if cleaned := strings.ToLower(strings.TrimSpace(value)); cleaned != "" {
			modalities = append(modalities, cleaned)
		}
	}
	return modalities
}
