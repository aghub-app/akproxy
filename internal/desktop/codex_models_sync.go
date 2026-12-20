package desktop

import (
	"context"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"sync"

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

type trackedCodexClient struct {
	provider     string
	baseModels   []*cliproxy.ModelInfo
	appliedEpoch uint64
	writing      bool
	pendingIDs   []string
	needsResync  bool
}

// codexModelsSync listens for Codex client registrations in CLIProxyAPI's global
// model registry and supplements them with eligible OpenAI models from the local
// models.dev catalog without overriding any CPA built-in model definitions.
type codexModelsSync struct {
	registry cliproxy.ModelRegistry
	catalog  *ModelsCatalog

	mu      sync.Mutex
	clients map[string]*trackedCodexClient
}

func newCodexModelsSync(registry cliproxy.ModelRegistry, catalog *ModelsCatalog) *codexModelsSync {
	return &codexModelsSync{
		registry: registry,
		catalog:  catalog,
		clients:  make(map[string]*trackedCodexClient),
	}
}

// OnModelsRegistered implements cliproxy.ModelRegistryHook.
func (s *codexModelsSync) OnModelsRegistered(_ context.Context, provider, clientID string, models []*cliproxy.ModelInfo) {
	if s == nil {
		return
	}
	normalizedProvider := strings.ToLower(strings.TrimSpace(provider))
	clientID = strings.TrimSpace(clientID)
	if normalizedProvider != codexProviderName || clientID == "" {
		return
	}
	s.syncClient(clientID, normalizedProvider, true, models)
}

// OnModelsUnregistered implements cliproxy.ModelRegistryHook.
func (s *codexModelsSync) OnModelsUnregistered(_ context.Context, _ string, clientID string) {
	if s == nil {
		return
	}
	clientID = strings.TrimSpace(clientID)
	if clientID == "" {
		return
	}
	s.mu.Lock()
	delete(s.clients, clientID)
	s.mu.Unlock()
}

// SyncAll incrementally reconciles every active Codex client with the latest cached models.dev OpenAI catalog.
func (s *codexModelsSync) SyncAll() {
	if s == nil {
		return
	}
	type target struct {
		clientID string
		provider string
	}
	s.mu.Lock()
	targets := make([]target, 0, len(s.clients))
	for clientID, tracked := range s.clients {
		if tracked == nil {
			continue
		}
		provider := tracked.provider
		if provider == "" {
			provider = codexProviderName
		}
		targets = append(targets, target{clientID: clientID, provider: provider})
	}
	s.mu.Unlock()

	for _, t := range targets {
		s.syncClient(t.clientID, t.provider, false, nil)
	}
}

func (s *codexModelsSync) cachedOpenAICatalog() (CatalogProvider, bool) {
	if s.catalog == nil {
		return CatalogProvider{}, false
	}
	return s.catalog.CachedProvider(catalogProviderOpenAI)
}

func (s *codexModelsSync) syncClient(clientID, provider string, fromHook bool, hookModels []*cliproxy.ModelInfo) {
	if s.registry == nil {
		return
	}

	const maxResyncAttempts = 4
	for attempt := 0; attempt < maxResyncAttempts; attempt++ {
		if fromHook {
			s.mu.Lock()
			if tracked := s.clients[clientID]; tracked != nil && tracked.writing {
				if !sameModelIDs(hookModels, tracked.pendingIDs) {
					tracked.needsResync = true
				}
				s.mu.Unlock()
				return
			}
			s.mu.Unlock()
		}

		currentModels, currentEpoch := s.registry.GetModelsAndEpochForClient(clientID)
		if currentEpoch == 0 || len(currentModels) == 0 {
			s.mu.Lock()
			if tracked := s.clients[clientID]; tracked != nil && !tracked.writing {
				delete(s.clients, clientID)
			}
			s.mu.Unlock()
			return
		}

		openaiCatalog, hasCatalog := s.cachedOpenAICatalog()

		s.mu.Lock()
		tracked := s.clients[clientID]
		if tracked == nil {
			tracked = &trackedCodexClient{provider: provider}
			s.clients[clientID] = tracked
		}
		if tracked.writing {
			if !fromHook || !sameModelIDs(hookModels, tracked.pendingIDs) {
				tracked.needsResync = true
			}
			s.mu.Unlock()
			return
		}
		if fromHook && tracked.appliedEpoch != 0 && currentEpoch == tracked.appliedEpoch {
			s.mu.Unlock()
			return
		}

		var baseModels []*cliproxy.ModelInfo
		if tracked.appliedEpoch != 0 && currentEpoch == tracked.appliedEpoch {
			baseModels = tracked.baseModels
		} else {
			tracked.baseModels = slices.Clone(currentModels)
			tracked.appliedEpoch = 0
			baseModels = tracked.baseModels
		}
		tracked.provider = provider

		if !hasCatalog || len(openaiCatalog.Models) == 0 {
			s.mu.Unlock()
			return
		}

		merged, changed := buildMergedCodexModels(baseModels, openaiCatalog, currentModels)
		if !changed {
			s.mu.Unlock()
			return
		}

		tracked.writing = true
		tracked.pendingIDs = extractModelIDs(merged)
		tracked.needsResync = false
		s.mu.Unlock()

		applied := s.registry.RegisterClientIfEpochCurrent(clientID, provider, currentEpoch, merged, func() bool {
			return true
		})
		var newEpoch uint64
		if applied {
			newEpoch = s.registry.ClientRegistrationEpoch(clientID)
		}

		s.mu.Lock()
		resync := false
		if tracked := s.clients[clientID]; tracked != nil {
			tracked.writing = false
			tracked.pendingIDs = nil
			if applied {
				tracked.appliedEpoch = newEpoch
			}
			if tracked.needsResync {
				tracked.needsResync = false
				resync = true
			}
		}
		s.mu.Unlock()

		if !resync {
			return
		}
		fromHook = false
		hookModels = nil
	}
}

func buildMergedCodexModels(baseModels []*cliproxy.ModelInfo, openai CatalogProvider, currentModels []*cliproxy.ModelInfo) ([]*cliproxy.ModelInfo, bool) {
	merged := make([]*cliproxy.ModelInfo, 0, len(baseModels)+len(openai.Models))
	existing := make(map[string]struct{}, len(baseModels))

	for _, m := range baseModels {
		if m == nil {
			continue
		}
		id := strings.ToLower(strings.TrimSpace(m.ID))
		if id == "" {
			continue
		}
		if _, dup := existing[id]; dup {
			continue
		}
		existing[id] = struct{}{}
		merged = append(merged, m)
	}

	for _, cm := range openai.Models {
		if !isEligibleCodexSupplementalModel(cm) {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(cm.ID))
		if key == "" {
			continue
		}
		if _, exists := existing[key]; exists {
			continue
		}
		existing[key] = struct{}{}
		merged = append(merged, codexSupplementalModelInfo(cm))
	}

	if sameModelInfoList(merged, currentModels) {
		return nil, false
	}
	return merged, true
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

func normalizeModalities(modalities []string) []string {
	out := make([]string, 0, len(modalities))
	for _, raw := range modalities {
		m := strings.ToLower(strings.TrimSpace(raw))
		if m == "" || slices.Contains(out, m) {
			continue
		}
		out = append(out, m)
	}
	if len(out) == 0 {
		return []string{"text"}
	}
	return out
}

func containsStringFold(items []string, target string) bool {
	for _, item := range items {
		if strings.EqualFold(strings.TrimSpace(item), target) {
			return true
		}
	}
	return false
}

func extractModelIDs(models []*cliproxy.ModelInfo) []string {
	ids := make([]string, 0, len(models))
	for _, m := range models {
		if m == nil {
			continue
		}
		id := strings.ToLower(strings.TrimSpace(m.ID))
		if id != "" {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	return ids
}

func sameModelIDs(models []*cliproxy.ModelInfo, expectedSorted []string) bool {
	return slices.Equal(extractModelIDs(models), expectedSorted)
}

func sameModelInfoList(a, b []*cliproxy.ModelInfo) bool {
	if len(a) != len(b) {
		return false
	}
	byID := make(map[string]*cliproxy.ModelInfo, len(b))
	for _, m := range b {
		if m == nil {
			continue
		}
		byID[strings.ToLower(strings.TrimSpace(m.ID))] = m
	}
	for _, ma := range a {
		if ma == nil {
			return false
		}
		mb, ok := byID[strings.ToLower(strings.TrimSpace(ma.ID))]
		if !ok || mb == nil {
			return false
		}
		if ma.DisplayName != mb.DisplayName ||
			ma.ContextLength != mb.ContextLength ||
			ma.MaxCompletionTokens != mb.MaxCompletionTokens ||
			!slices.Equal(ma.SupportedInputModalities, mb.SupportedInputModalities) ||
			!slices.Equal(ma.SupportedOutputModalities, mb.SupportedOutputModalities) {
			return false
		}
		if (ma.Thinking == nil) != (mb.Thinking == nil) {
			return false
		}
		if ma.Thinking != nil && !slices.Equal(ma.Thinking.Levels, mb.Thinking.Levels) {
			return false
		}
	}
	return true
}
