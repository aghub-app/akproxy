package desktop

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"sync"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy"
)

type providerModelSyncSpec struct {
	provider        string
	catalogProvider string
	shouldSync      func(baseModels []*cliproxy.ModelInfo) bool
	isEligible      func(m CatalogModel) bool
	toModelInfo     func(m CatalogModel) *cliproxy.ModelInfo
}

type trackedSyncedClient struct {
	provider     string
	baseModels   []*cliproxy.ModelInfo
	appliedEpoch uint64
	writing      bool
	pendingIDs   []string
	needsResync  bool
}

// modelsDevSync listens for provider client registrations in CLIProxyAPI's global
// model registry and supplements them with eligible models from the local
// models.dev catalog without overriding any CPA built-in model definitions.
type modelsDevSync struct {
	registry cliproxy.ModelRegistry
	catalog  *ModelsCatalog
	specs    map[string]providerModelSyncSpec

	mu      sync.Mutex
	clients map[string]*trackedSyncedClient
}

func newModelsDevSync(registry cliproxy.ModelRegistry, catalog *ModelsCatalog) *modelsDevSync {
	return &modelsDevSync{
		registry: registry,
		catalog:  catalog,
		specs:    catalog.subscriptions.syncSpecs,
		clients:  make(map[string]*trackedSyncedClient),
	}
}

// OnModelsRegistered implements cliproxy.ModelRegistryHook.
func (s *modelsDevSync) OnModelsRegistered(_ context.Context, provider, clientID string, models []*cliproxy.ModelInfo) {
	if s == nil {
		return
	}
	normalizedProvider := strings.ToLower(strings.TrimSpace(provider))
	clientID = strings.TrimSpace(clientID)
	if clientID == "" {
		return
	}
	if _, ok := s.specs[normalizedProvider]; !ok {
		return
	}
	s.syncClient(clientID, normalizedProvider, true, models)
}

// OnModelsUnregistered implements cliproxy.ModelRegistryHook.
func (s *modelsDevSync) OnModelsUnregistered(_ context.Context, _ string, clientID string) {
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

// SyncAll incrementally reconciles every active tracked client with the latest cached models.dev catalogs.
func (s *modelsDevSync) SyncAll() {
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
		if tracked == nil || tracked.provider == "" {
			continue
		}
		targets = append(targets, target{clientID: clientID, provider: tracked.provider})
	}
	s.mu.Unlock()

	for _, t := range targets {
		s.syncClient(t.clientID, t.provider, false, nil)
	}
}

func (s *modelsDevSync) cachedCatalog(catalogProvider string) (CatalogProvider, bool) {
	if s.catalog == nil {
		return CatalogProvider{}, false
	}
	return s.catalog.CachedProvider(catalogProvider)
}

func (s *modelsDevSync) syncClient(clientID, provider string, fromHook bool, hookModels []*cliproxy.ModelInfo) {
	if s.registry == nil {
		return
	}
	spec, ok := s.specs[provider]
	if !ok {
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

		providerCatalog, hasCatalog := s.cachedCatalog(spec.catalogProvider)

		s.mu.Lock()
		tracked := s.clients[clientID]
		if tracked != nil && tracked.writing {
			if !fromHook || !sameModelIDs(hookModels, tracked.pendingIDs) {
				tracked.needsResync = true
			}
			s.mu.Unlock()
			return
		}
		if fromHook && tracked != nil && tracked.appliedEpoch != 0 && currentEpoch == tracked.appliedEpoch {
			s.mu.Unlock()
			return
		}

		var baseModels []*cliproxy.ModelInfo
		if tracked != nil && tracked.appliedEpoch != 0 && currentEpoch == tracked.appliedEpoch {
			baseModels = tracked.baseModels
		} else {
			baseModels = slices.Clone(currentModels)
			if spec.shouldSync != nil && !spec.shouldSync(baseModels) {
				delete(s.clients, clientID)
				s.mu.Unlock()
				return
			}
			if tracked == nil {
				tracked = &trackedSyncedClient{provider: provider}
				s.clients[clientID] = tracked
			}
			tracked.baseModels = baseModels
			tracked.appliedEpoch = 0
		}
		tracked.provider = provider

		if !hasCatalog || len(providerCatalog.Models) == 0 {
			s.mu.Unlock()
			return
		}

		merged, changed := buildMergedSupplementalModels(baseModels, providerCatalog, currentModels, spec)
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

func buildMergedSupplementalModels(baseModels []*cliproxy.ModelInfo, catalog CatalogProvider, currentModels []*cliproxy.ModelInfo, spec providerModelSyncSpec) ([]*cliproxy.ModelInfo, bool) {
	merged := make([]*cliproxy.ModelInfo, 0, len(baseModels)+len(catalog.Models))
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

	for _, cm := range catalog.Models {
		if !spec.isEligible(cm) {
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
		merged = append(merged, spec.toModelInfo(cm))
	}

	if sameModelInfoList(merged, currentModels) {
		return nil, false
	}
	return merged, true
}

var nonChatModelKeywords = []string{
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
}

// isEligibleSupplementalChatModel decides whether a models.dev catalog entry is
// an active text-output chat model suitable for supplementing a provider client
// without relying on hardcoded model-name or version whitelists.
func isEligibleSupplementalChatModel(m CatalogModel) bool {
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
	for _, kw := range nonChatModelKeywords {
		if strings.Contains(id, kw) {
			return false
		}
	}
	return true
}

func supplementalModelMapper(owner, kind, thinking string) func(CatalogModel) *cliproxy.ModelInfo {
	return func(model CatalogModel) *cliproxy.ModelInfo {
		id := strings.TrimSpace(model.ID)
		name := strings.TrimSpace(model.Name)
		if name == "" {
			name = id
		}
		info := &cliproxy.ModelInfo{
			ID: id, Object: "model", OwnedBy: owner, Type: kind, DisplayName: name,
			ContextLength: model.ContextLimit, InputTokenLimit: model.ContextLimit,
			MaxCompletionTokens: model.OutputLimit, OutputTokenLimit: model.OutputLimit,
			SupportedParameters:       []string{"tools"},
			SupportedInputModalities:  normalizeModalities(model.InputModalities),
			SupportedOutputModalities: normalizeModalities(model.OutputModalities),
		}
		if model.Reasoning {
			_ = json.Unmarshal([]byte(thinking), &info.Thinking)
		}
		return info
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
		if ma.Thinking != nil && (ma.Thinking.Min != mb.Thinking.Min ||
			ma.Thinking.Max != mb.Thinking.Max ||
			ma.Thinking.ZeroAllowed != mb.Thinking.ZeroAllowed ||
			ma.Thinking.DynamicAllowed != mb.Thinking.DynamicAllowed ||
			ma.Thinking.DisableType != mb.Thinking.DisableType ||
			!slices.Equal(ma.Thinking.Levels, mb.Thinking.Levels)) {
			return false
		}
	}
	return true
}
