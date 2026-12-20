package desktop

import (
	"encoding/json"
	"strings"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy"
)

const claudeProviderName = "claude"

func claudeProviderSyncSpec() providerModelSyncSpec {
	return providerModelSyncSpec{
		provider:        claudeProviderName,
		catalogProvider: catalogProviderAnthropic,
		shouldSync:      isNativeClaudeClient,
		isEligible:      isEligibleClaudeSupplementalModel,
		toModelInfo:     claudeSupplementalModelInfo,
	}
}

func newClaudeModelsSync(registry cliproxy.ModelRegistry, catalog *ModelsCatalog) *modelsDevSync {
	return newProviderModelsSync(registry, catalog, claudeProviderSyncSpec())
}

// isNativeClaudeClient excludes Anthropic-compatible third-party API key clients
// (such as OpenCode Go, Command Code Goat, or custom compat endpoints whose
// configured models carry IsCompat=true) so official Anthropic models are only
// supplemented onto native Claude clients.
func isNativeClaudeClient(baseModels []*cliproxy.ModelInfo) bool {
	hasModel := false
	for _, m := range baseModels {
		if m == nil {
			continue
		}
		hasModel = true
		if m.IsCompat {
			return false
		}
	}
	return hasModel
}

// isEligibleClaudeSupplementalModel decides whether a models.dev Anthropic entry
// is an active text-output model suitable for supplementing Claude clients.
func isEligibleClaudeSupplementalModel(m CatalogModel) bool {
	return isEligibleSupplementalChatModel(m)
}

func claudeSupplementalModelInfo(m CatalogModel) *cliproxy.ModelInfo {
	id := strings.TrimSpace(m.ID)
	name := strings.TrimSpace(m.Name)
	if name == "" {
		name = id
	}
	info := &cliproxy.ModelInfo{
		ID:                        id,
		Object:                    "model",
		OwnedBy:                   "anthropic",
		Type:                      claudeProviderName,
		DisplayName:               name,
		ContextLength:             m.ContextLimit,
		InputTokenLimit:           m.ContextLimit,
		MaxCompletionTokens:       m.OutputLimit,
		OutputTokenLimit:          m.OutputLimit,
		SupportedParameters:       []string{"tools"},
		SupportedInputModalities:  normalizeModalities(m.InputModalities),
		SupportedOutputModalities: normalizeModalities(m.OutputModalities),
	}
	if m.Reasoning {
		applyDefaultClaudeThinking(info)
	}
	return info
}

func applyDefaultClaudeThinking(info *cliproxy.ModelInfo) {
	if info == nil {
		return
	}
	var holder cliproxy.ModelInfo
	if err := json.Unmarshal([]byte(`{"thinking":{"zero_allowed":true,"dynamic_allowed":true,"levels":["low","medium","high","max"]}}`), &holder); err == nil {
		info.Thinking = holder.Thinking
	}
}
