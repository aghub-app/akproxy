package desktop

import (
	"encoding/json"
	"strconv"
	"strings"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy"
)

const claudeProviderName = "claude"

var claudeExcludedModelKeywords = []string{
	"embedding",
	"embed",
	"whisper",
	"tts",
	"transcribe",
	"realtime",
	"audio",
	"image",
	"video",
	"moderation",
}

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
// is a modern Claude chat/reasoning model suitable for supplementing Claude clients.
func isEligibleClaudeSupplementalModel(m CatalogModel) bool {
	id := strings.ToLower(strings.TrimSpace(m.ID))
	if id == "" {
		return false
	}
	if strings.EqualFold(strings.TrimSpace(m.Status), "deprecated") {
		return false
	}
	if len(m.OutputModalities) > 0 && !containsStringFold(m.OutputModalities, "text") {
		return false
	}
	for _, kw := range claudeExcludedModelKeywords {
		if strings.Contains(id, kw) {
			return false
		}
	}
	return isModernClaudeModel(id, m.Reasoning)
}

func isModernClaudeModel(id string, reasoning bool) bool {
	if !strings.HasPrefix(id, "claude-") {
		return false
	}
	rest := strings.TrimPrefix(id, "claude-")
	if rest == "" || strings.HasPrefix(rest, "instant") {
		return false
	}
	parts := strings.Split(rest, "-")
	if major, ok := parseLeadingInt(parts[0]); ok {
		return major >= 4
	}
	if len(parts) >= 2 {
		if major, ok := parseLeadingInt(parts[1]); ok {
			return major >= 4
		}
	}
	// Non-numeric Claude codenames (e.g. claude-next-preview) are accepted when reasoning-capable.
	return reasoning
}

func parseLeadingInt(s string) (int, bool) {
	if s == "" || s[0] < '0' || s[0] > '9' {
		return 0, false
	}
	end := 0
	for end < len(s) && s[end] >= '0' && s[end] <= '9' {
		end++
	}
	v, err := strconv.Atoi(s[:end])
	return v, err == nil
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
