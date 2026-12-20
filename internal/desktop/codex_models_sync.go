package desktop

import (
	"encoding/json"
	"strings"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy"
)

const codexProviderName = "codex"

func codexProviderSyncSpec() providerModelSyncSpec {
	return providerModelSyncSpec{
		provider:        codexProviderName,
		catalogProvider: catalogProviderOpenAI,
		isEligible:      isEligibleCodexSupplementalModel,
		toModelInfo:     codexSupplementalModelInfo,
	}
}

func newCodexModelsSync(registry cliproxy.ModelRegistry, catalog *ModelsCatalog) *modelsDevSync {
	return newProviderModelsSync(registry, catalog, codexProviderSyncSpec())
}

// isEligibleCodexSupplementalModel decides whether a models.dev OpenAI entry is
// an active text-output model suitable for supplementing Codex clients.
func isEligibleCodexSupplementalModel(m CatalogModel) bool {
	return isEligibleSupplementalChatModel(m)
}

func codexSupplementalModelInfo(m CatalogModel) *cliproxy.ModelInfo {
	id := strings.TrimSpace(m.ID)
	name := strings.TrimSpace(m.Name)
	if name == "" {
		name = id
	}
	info := &cliproxy.ModelInfo{
		ID:                        id,
		Object:                    "model",
		OwnedBy:                   "openai",
		Type:                      "openai",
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
		applyDefaultCodexThinking(info)
	}
	return info
}

func applyDefaultCodexThinking(info *cliproxy.ModelInfo) {
	if info == nil {
		return
	}
	var holder cliproxy.ModelInfo
	if err := json.Unmarshal([]byte(`{"thinking":{"levels":["low","medium","high"]}}`), &holder); err == nil {
		info.Thinking = holder.Thinking
	}
}
