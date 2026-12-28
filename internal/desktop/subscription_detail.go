package desktop

import (
	"errors"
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

func catalogProviderForSubscription(page, provider string) string {
	switch page {
	case "codex":
		return "openai"
	case "claude":
		return "anthropic"
	case "grok":
		return "xai"
	case "gemini":
		return "google"
	case "kimi":
		if provider == "kimi-ai" || provider == "kimi.ai" {
			return "moonshotai"
		}
		return "moonshotai-cn"
	case "opencode-go":
		return "opencode-go"
	case "commandcode":
		return "commandcode"
	default:
		return ""
	}
}

func authKindForSubscription(page string) string {
	switch page {
	case pageOpenCodeGo, pageCommandCode:
		return "api-key"
	case "meta", "copilot":
		return "device"
	default:
		return "oauth"
	}
}

// SubscriptionAccountDetail returns local metadata and currently available models for one subscription account.
// It strictly reads local storage and in-memory registries without making network requests.
func (r *Runtime) SubscriptionAccountDetail(page, id string) (SubscriptionAccountDetail, error) {
	page = strings.TrimSpace(page)
	id = strings.TrimSpace(id)
	if page == "" || id == "" {
		return SubscriptionAccountDetail{}, errors.New("账号不存在")
	}

	if page == pageOpenCodeGo || page == pageCommandCode {
		r.sourcesMu.Lock()
		records, err := r.loadSourcesLocked()
		r.sourcesMu.Unlock()
		if err != nil {
			return SubscriptionAccountDetail{}, err
		}
		idx := findSourceIndex(records, id)
		if idx < 0 || records[idx].Page != page {
			return SubscriptionAccountDetail{}, errors.New("账号不存在")
		}
		rec := records[idx]
		models := make([]APISourceModel, 0, len(rec.Models))
		for _, modelID := range rec.Models {
			cleaned := rec.displayText(modelID)
			if cleaned == "" {
				continue
			}
			models = append(models, r.enrichSubscriptionModel(page, page, APISourceModel{ID: cleaned}))
		}
		dto := rec.toDTO()
		return SubscriptionAccountDetail{
			ID:           rec.ID,
			Page:         page,
			Provider:     page,
			Label:        dto.KeyMask,
			AuthKind:     "api-key",
			UpdatedAt:    rec.UpdatedAt,
			KeyMask:      dto.KeyMask,
			ModelDetails: models,
		}, nil
	}

	records, err := r.accountsForPage(page)
	if err != nil {
		return SubscriptionAccountDetail{}, err
	}
	for _, record := range records {
		if record == nil || record.ID != id {
			continue
		}
		detail := SubscriptionAccountDetail{
			ID:       record.ID,
			Page:     page,
			Provider: record.Provider,
			Label:    accountLabel(record),
			AuthKind: authKindForSubscription(page),
		}
		updatedAt := record.UpdatedAt
		r.mu.Lock()
		manager := r.coreAuth
		if !r.running {
			manager = nil
		}
		r.mu.Unlock()
		if manager != nil {
			if current, ok := manager.GetByID(record.ID); ok && current != nil {
				detail.NeedsReauthorization = needsReauthorization(current)
				if current.UpdatedAt.After(updatedAt) {
					updatedAt = current.UpdatedAt
				}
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
		detail.ModelDetails = r.buildSubscriptionModels(page, record.Provider, rawModels)
		return detail, nil
	}

	return SubscriptionAccountDetail{}, errors.New("账号不存在")
}

func (r *Runtime) buildSubscriptionModels(page, provider string, raw []*cliproxy.ModelInfo) []APISourceModel {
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
		if len(info.SupportedInputModalities) > 0 {
			mods := make([]string, 0, len(info.SupportedInputModalities))
			for _, mod := range info.SupportedInputModalities {
				if cleaned := strings.ToLower(strings.TrimSpace(mod)); cleaned != "" {
					mods = append(mods, cleaned)
				}
			}
			if len(mods) > 0 {
				item.InputModalities = mods
			}
		}
		out = append(out, r.enrichSubscriptionModel(page, provider, item))
	}
	return out
}

func (r *Runtime) enrichSubscriptionModel(page, provider string, item APISourceModel) APISourceModel {
	if r.catalog == nil {
		return item
	}
	catProvider := catalogProviderForSubscription(page, provider)
	if catProvider == "" {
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
	if len(item.InputModalities) == 0 && len(meta.InputModalities) > 0 {
		mods := make([]string, 0, len(meta.InputModalities))
		for _, mod := range meta.InputModalities {
			if cleaned := strings.ToLower(strings.TrimSpace(mod)); cleaned != "" {
				mods = append(mods, cleaned)
			}
		}
		if len(mods) > 0 {
			item.InputModalities = mods
		}
	}
	return item
}
