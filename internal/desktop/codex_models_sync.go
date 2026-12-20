package desktop

import (
	"encoding/json"
	"strconv"
	"strings"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy"
)

const codexProviderName = "codex"

var codexExcludedModelKeywords = []string{
	"embedding",
	"embed",
	"whisper",
	"tts",
	"transcribe",
	"realtime",
	"audio",
	"image",
	"dall-e",
	"dalle",
	"sora",
	"video",
	"moderation",
	"davinci",
	"babbage",
	"curie",
	"ada",
	"instruct",
	"search",
	"computer-use",
}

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
// a modern chat/reasoning model suitable for supplementing Codex clients.
func isEligibleCodexSupplementalModel(m CatalogModel) bool {
	id := strings.ToLower(strings.TrimSpace(m.ID))
	if id == "" {
		return false
	}
	if len(m.OutputModalities) > 0 && !containsStringFold(m.OutputModalities, "text") {
		return false
	}
	for _, kw := range codexExcludedModelKeywords {
		if strings.Contains(id, kw) {
			return false
		}
	}
	return isModernGPTModel(id, m.Reasoning) || isCodexNamedModel(id) || isOpenAIReasoningOModel(id)
}

func isModernGPTModel(id string, reasoning bool) bool {
	if !strings.HasPrefix(id, "gpt-") {
		return false
	}
	rest := strings.TrimPrefix(id, "gpt-")
	if rest == "" {
		return false
	}
	if rest[0] >= '0' && rest[0] <= '9' {
		end := 0
		for end < len(rest) && rest[end] >= '0' && rest[end] <= '9' {
			end++
		}
		major, err := strconv.Atoi(rest[:end])
		return err == nil && major >= 5
	}
	// Non-numeric GPT codenames (e.g. gpt-daybreak-*-latest) are accepted when reasoning-capable.
	return reasoning
}

func isCodexNamedModel(id string) bool {
	return strings.HasPrefix(id, "codex") || strings.Contains(id, "-codex")
}

func isOpenAIReasoningOModel(id string) bool {
	if len(id) < 2 || id[0] != 'o' || id[1] < '1' || id[1] > '9' {
		return false
	}
	end := 1
	for end < len(id) && id[end] >= '0' && id[end] <= '9' {
		end++
	}
	if end == len(id) {
		return true
	}
	return id[end] == '-' || id[end] == '.'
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
