package desktop

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy"
)

func TestIsEligibleCodexSupplementalModel(t *testing.T) {
	tests := []struct {
		name  string
		model CatalogModel
		want  bool
	}{
		{name: "gpt-5.4 reasoning", model: CatalogModel{ID: "gpt-5.4", Reasoning: true, OutputModalities: []string{"text"}}, want: true},
		{name: "gpt-6.3-astra multimodal text output", model: CatalogModel{ID: "gpt-6.3-astra", Reasoning: true, InputModalities: []string{"text", "image", "audio"}, OutputModalities: []string{"text"}}, want: true},
		{name: "codex-mini-latest", model: CatalogModel{ID: "codex-mini-latest", Reasoning: true}, want: true},
		{name: "o4-mini-high", model: CatalogModel{ID: "o4-mini-high", Reasoning: true}, want: true},
		{name: "non-reasoning codename active", model: CatalogModel{ID: "gpt-daybreak-chat", Reasoning: false}, want: true},
		{name: "future arbitrary naming without version or reasoning", model: CatalogModel{ID: "horizon-chat", Reasoning: false, OutputModalities: []string{"text"}}, want: true},
		{name: "future non-gpt naming with empty modalities", model: CatalogModel{ID: "nova-preview", Reasoning: false}, want: true},

		{name: "empty id", model: CatalogModel{ID: "   "}, want: false},
		{name: "deprecated status", model: CatalogModel{ID: "gpt-5.4", Status: "deprecated", Reasoning: true}, want: false},
		{name: "deprecated uppercase status", model: CatalogModel{ID: "horizon-chat", Status: "DEPRECATED", Reasoning: false}, want: false},
		{name: "non-text output modality image", model: CatalogModel{ID: "horizon-paint", Reasoning: true, OutputModalities: []string{"image"}}, want: false},
		{name: "non-text output modality audio", model: CatalogModel{ID: "horizon-voice", Reasoning: true, OutputModalities: []string{"audio"}}, want: false},
		{name: "embedding keyword", model: CatalogModel{ID: "text-embedding-3-large"}, want: false},
		{name: "embed keyword", model: CatalogModel{ID: "openai-embed-v2"}, want: false},
		{name: "whisper keyword", model: CatalogModel{ID: "whisper-1"}, want: false},
		{name: "tts keyword", model: CatalogModel{ID: "tts-1-hd"}, want: false},
		{name: "transcribe keyword", model: CatalogModel{ID: "gpt-5-transcribe", Reasoning: true}, want: false},
		{name: "realtime keyword", model: CatalogModel{ID: "gpt-5-realtime-preview", Reasoning: true}, want: false},
		{name: "audio keyword", model: CatalogModel{ID: "gpt-5-audio-preview", Reasoning: true}, want: false},
		{name: "image keyword", model: CatalogModel{ID: "gpt-image-2", OutputModalities: []string{"image"}}, want: false},
		{name: "dall-e keyword", model: CatalogModel{ID: "dall-e-3"}, want: false},
		{name: "dalle keyword", model: CatalogModel{ID: "dalle-next"}, want: false},
		{name: "sora keyword", model: CatalogModel{ID: "sora-2"}, want: false},
		{name: "video keyword", model: CatalogModel{ID: "openai-video-1"}, want: false},
		{name: "moderation keyword", model: CatalogModel{ID: "omni-moderation-latest"}, want: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := defaultRegistry.syncSpecs[codexProviderName].isEligible(tc.model); got != tc.want {
				t.Fatalf("isEligibleCodexSupplementalModel(%+v) = %v, want %v", tc.model, got, tc.want)
			}
		})
	}
}

func TestCodexSupplementalModelInfoMapping(t *testing.T) {
	info := defaultRegistry.syncSpecs[codexProviderName].toModelInfo(CatalogModel{
		ID:               "gpt-7-astra",
		Name:             "GPT-7 Astra",
		ContextLimit:     1050000,
		OutputLimit:      128000,
		Reasoning:        true,
		InputModalities:  []string{"Text", "IMAGE", "pdf", "text"},
		OutputModalities: []string{"text"},
	})

	if info.ID != "gpt-7-astra" || info.DisplayName != "GPT-7 Astra" {
		t.Fatalf("unexpected identity: %+v", info)
	}
	if info.Object != "model" || info.OwnedBy != "openai" || info.Type != "openai" {
		t.Fatalf("unexpected metadata: object=%q ownedBy=%q type=%q", info.Object, info.OwnedBy, info.Type)
	}
	if info.ContextLength != 1050000 || info.InputTokenLimit != 1050000 {
		t.Fatalf("unexpected context limits: ctx=%d input=%d", info.ContextLength, info.InputTokenLimit)
	}
	if info.MaxCompletionTokens != 128000 || info.OutputTokenLimit != 128000 {
		t.Fatalf("unexpected output limits: max=%d output=%d", info.MaxCompletionTokens, info.OutputTokenLimit)
	}
	if !slices.Equal(info.SupportedInputModalities, []string{"text", "image", "pdf"}) {
		t.Fatalf("unexpected input modalities: %v", info.SupportedInputModalities)
	}
	if !slices.Equal(info.SupportedOutputModalities, []string{"text"}) {
		t.Fatalf("unexpected output modalities: %v", info.SupportedOutputModalities)
	}
	if info.Thinking == nil || !slices.Equal(info.Thinking.Levels, []string{"low", "medium", "high"}) {
		t.Fatalf("expected default reasoning levels, got %+v", info.Thinking)
	}

	nonReasoning := defaultRegistry.syncSpecs[codexProviderName].toModelInfo(CatalogModel{
		ID:        "gpt-5-plain",
		Reasoning: false,
	})
	if nonReasoning.Thinking != nil {
		t.Fatalf("expected nil Thinking for non-reasoning model, got %+v", nonReasoning.Thinking)
	}
	if nonReasoning.DisplayName != "gpt-5-plain" {
		t.Fatalf("expected DisplayName fallback to ID, got %q", nonReasoning.DisplayName)
	}
}

func makeBuiltinModelWithThinking(t *testing.T, id, displayName string, ctxLen, outLen int, levels []string) *cliproxy.ModelInfo {
	t.Helper()
	raw, err := json.Marshal(map[string]any{
		"id":                    id,
		"object":                "model",
		"owned_by":              "openai",
		"type":                  "openai",
		"display_name":          displayName,
		"context_length":        ctxLen,
		"max_completion_tokens": outLen,
		"thinking":              map[string]any{"levels": levels},
	})
	if err != nil {
		t.Fatalf("marshal model: %v", err)
	}
	var m cliproxy.ModelInfo
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("unmarshal model: %v", err)
	}
	return &m
}

func TestCodexModelsSyncPreservesBuiltInAndSupplementsNew(t *testing.T) {
	const catalogJSON = `{
  "openai": {
    "id": "openai",
    "name": "OpenAI",
    "models": {
      "gpt-6.3-astra": {
        "id": "gpt-6.3-astra",
        "name": "models.dev Astra (should NOT override CPA)",
        "reasoning": true,
        "modalities": { "input": ["text", "image"], "output": ["text"] },
        "limit": { "context": 1050000, "output": 128000 }
      },
      "gpt-7-preview": {
        "id": "gpt-7-preview",
        "name": "GPT-7 Preview",
        "reasoning": true,
        "modalities": { "input": ["text", "image", "pdf"], "output": ["text"] },
        "limit": { "context": 2000000, "output": 256000 }
      },
      "o4-mini": {
        "id": "o4-mini",
        "name": "o4-mini",
        "reasoning": true,
        "modalities": { "input": ["text", "image"], "output": ["text"] },
        "limit": { "context": 200000, "output": 100000 }
      },
      "horizon-chat": {
        "id": "horizon-chat",
        "name": "Horizon Chat",
        "reasoning": false,
        "modalities": { "input": ["text"], "output": ["text"] },
        "limit": { "context": 256000, "output": 32000 }
      },
      "gpt-5-deprecated": {
        "id": "gpt-5-deprecated",
        "name": "GPT-5 Deprecated",
        "status": "deprecated",
        "reasoning": true,
        "modalities": { "input": ["text"], "output": ["text"] }
      },
      "text-embedding-3-large": {
        "id": "text-embedding-3-large",
        "name": "Text Embedding 3 Large",
        "limit": { "context": 8191, "output": 3072 }
      },
      "gpt-image-2": {
        "id": "gpt-image-2",
        "name": "GPT Image 2",
        "modalities": { "input": ["text", "image"], "output": ["image"] }
      },
      "whisper-1": { "id": "whisper-1", "name": "Whisper" },
      "tts-1": { "id": "tts-1", "name": "TTS" },
      "omni-moderation-latest": { "id": "omni-moderation-latest", "name": "Moderation" }
    }
  }
}`

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(catalogJSON))
	}))
	defer srv.Close()

	cat := NewModelsCatalog(filepath.Join(t.TempDir(), modelsCatalogCacheFilename))
	cat.sourceURL = srv.URL
	cat.client = srv.Client()
	if _, err := cat.Refresh(context.Background()); err != nil {
		t.Fatalf("Refresh failed: %v", err)
	}

	reg := cliproxy.GlobalModelRegistry()
	syncer := newModelsDevSync(reg, cat)
	cliproxy.SetGlobalModelRegistryHook(syncer)
	t.Cleanup(func() {
		cliproxy.SetGlobalModelRegistryHook(nil)
	})

	codexClientID := "test-codex-preserve-1"
	claudeClientID := "test-claude-untouched-1"
	t.Cleanup(func() {
		reg.UnregisterClient(codexClientID)
		reg.UnregisterClient(claudeClientID)
	})

	builtinAstra := makeBuiltinModelWithThinking(t, "gpt-6.3-astra", "CPA Builtin Astra", 272000, 128000, []string{"low", "medium", "high", "xhigh", "max"})
	reg.RegisterClient(codexClientID, "codex", []*cliproxy.ModelInfo{builtinAstra})
	reg.RegisterClient(claudeClientID, "claude", []*cliproxy.ModelInfo{{ID: "claude-opus-5-5", Object: "model", OwnedBy: "anthropic", Type: "claude"}})

	waitForCondition(t, 2*time.Second, func() bool {
		return reg.ClientSupportsModel(codexClientID, "gpt-7-preview") &&
			reg.ClientSupportsModel(codexClientID, "o4-mini") &&
			reg.ClientSupportsModel(codexClientID, "horizon-chat")
	}, "expected supplemental models gpt-7-preview, o4-mini, and horizon-chat to be registered on codex client")

	// Verify CPA built-in model metadata was strictly preserved.
	var gotAstra, gotGPT7 *cliproxy.ModelInfo
	for _, m := range reg.GetModelsForClient(codexClientID) {
		switch m.ID {
		case "gpt-6.3-astra":
			gotAstra = m
		case "gpt-7-preview":
			gotGPT7 = m
		}
	}
	if gotAstra == nil {
		t.Fatal("missing CPA built-in gpt-6.3-astra")
	}
	if gotAstra.DisplayName != "CPA Builtin Astra" || gotAstra.ContextLength != 272000 {
		t.Fatalf("CPA built-in metadata was overwritten: %+v", gotAstra)
	}
	if gotAstra.Thinking == nil || !slices.Equal(gotAstra.Thinking.Levels, []string{"low", "medium", "high", "xhigh", "max"}) {
		t.Fatalf("CPA built-in thinking levels were overwritten: %+v", gotAstra.Thinking)
	}

	if gotGPT7 == nil || gotGPT7.ContextLength != 2000000 || gotGPT7.MaxCompletionTokens != 256000 {
		t.Fatalf("unexpected supplemental gpt-7-preview metadata: %+v", gotGPT7)
	}
	if gotGPT7.Thinking == nil || !slices.Equal(gotGPT7.Thinking.Levels, []string{"low", "medium", "high"}) {
		t.Fatalf("unexpected supplemental gpt-7-preview thinking: %+v", gotGPT7.Thinking)
	}

	// Verify excluded/deprecated models were NOT registered.
	for _, excluded := range []string{"gpt-5-deprecated", "text-embedding-3-large", "gpt-image-2", "whisper-1", "tts-1", "omni-moderation-latest"} {
		if reg.ClientSupportsModel(codexClientID, excluded) {
			t.Fatalf("excluded model %q should not be registered on codex client", excluded)
		}
	}

	// Verify /v1/models (GetAvailableModels("openai")) exposes the supplemental model.
	avail := reg.GetAvailableModels("openai")
	foundGPT7 := false
	for _, entry := range avail {
		if entry["id"] == "gpt-7-preview" {
			foundGPT7 = true
			break
		}
	}
	if !foundGPT7 {
		t.Fatal("expected gpt-7-preview to appear in GetAvailableModels(\"openai\")")
	}

	// Verify non-codex client was not modified.
	if reg.ClientSupportsModel(claudeClientID, "gpt-7-preview") {
		t.Fatal("non-codex client should not receive OpenAI supplemental models")
	}
}

// syncHookRegistry is a test double that invokes OnModelsRegistered synchronously
// inside RegisterClientIfEpochCurrent to verify deadlock-freedom and anti-reentrancy.
type syncHookRegistry struct {
	cliproxy.ModelRegistry

	mu            sync.Mutex
	hook          cliproxy.ModelRegistryHook
	models        map[string][]*cliproxy.ModelInfo
	epochs        map[string]uint64
	registerCalls atomic.Int32
}

func newSyncHookRegistry() *syncHookRegistry {
	return &syncHookRegistry{
		models: make(map[string][]*cliproxy.ModelInfo),
		epochs: make(map[string]uint64),
	}
}

func (r *syncHookRegistry) RegisterClient(clientID, clientProvider string, models []*cliproxy.ModelInfo) {
	r.mu.Lock()
	r.models[clientID] = slices.Clone(models)
	r.epochs[clientID]++
	hook := r.hook
	r.mu.Unlock()
	if hook != nil {
		hook.OnModelsRegistered(context.Background(), clientProvider, clientID, slices.Clone(models))
	}
}

func (r *syncHookRegistry) RegisterClientIfEpochCurrent(clientID, clientProvider string, expectedEpoch uint64, models []*cliproxy.ModelInfo, publish func() bool) bool {
	r.mu.Lock()
	if r.epochs[clientID] != expectedEpoch || publish == nil || !publish() {
		r.mu.Unlock()
		return false
	}
	r.registerCalls.Add(1)
	r.models[clientID] = slices.Clone(models)
	r.epochs[clientID]++
	hook := r.hook
	r.mu.Unlock()
	// Invoke hook synchronously to stress re-entrancy and locking.
	if hook != nil {
		hook.OnModelsRegistered(context.Background(), clientProvider, clientID, slices.Clone(models))
	}
	return true
}

func (r *syncHookRegistry) GetModelsAndEpochForClient(clientID string) ([]*cliproxy.ModelInfo, uint64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.models[clientID]), r.epochs[clientID]
}

func (r *syncHookRegistry) ClientRegistrationEpoch(clientID string) uint64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.epochs[clientID]
}

func (r *syncHookRegistry) UnregisterClient(clientID string) {
	r.mu.Lock()
	delete(r.models, clientID)
	delete(r.epochs, clientID)
	hook := r.hook
	r.mu.Unlock()
	if hook != nil {
		hook.OnModelsUnregistered(context.Background(), "", clientID)
	}
}

func TestCodexModelsSyncHookAntiReentrancyAndNoDeadlock(t *testing.T) {
	cat := NewModelsCatalog(filepath.Join(t.TempDir(), modelsCatalogCacheFilename))
	cat.mu.Lock()
	cat.loaded = true
	cat.cache = ModelsCatalogCache{
		FetchedAt: time.Now().UTC().Format(time.RFC3339),
		Providers: map[string]CatalogProvider{
			catalogProviderOpenAI: {
				ID: catalogProviderOpenAI,
				Models: []CatalogModel{
					{ID: "gpt-7-sync", Name: "GPT-7 Sync", Reasoning: true, ContextLimit: 1000000, OutputLimit: 64000},
				},
			},
		},
	}
	cat.mu.Unlock()

	reg := newSyncHookRegistry()
	syncer := newModelsDevSync(reg, cat)
	reg.hook = syncer

	done := make(chan struct{})
	go func() {
		reg.RegisterClient("codex-sync-1", "codex", []*cliproxy.ModelInfo{
			{ID: "gpt-6-astra", Object: "model", OwnedBy: "openai", Type: "openai"},
		})
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("deadlock detected during synchronous OnModelsRegistered re-entry")
	}

	if got := reg.registerCalls.Load(); got != 1 {
		t.Fatalf("expected exactly 1 supplemental RegisterClientIfEpochCurrent call, got %d", got)
	}
	models, _ := reg.GetModelsAndEpochForClient("codex-sync-1")
	if len(models) != 2 {
		t.Fatalf("expected 2 models (1 builtin + 1 supplemental), got %d", len(models))
	}
}

func TestCodexModelsSyncCatalogRefreshHotReloadAndOfflineFallback(t *testing.T) {
	var body atomic.Value
	body.Store(`{
  "openai": {
    "id": "openai",
    "name": "OpenAI",
    "models": {
      "gpt-7-alpha": {
        "id": "gpt-7-alpha",
        "name": "GPT-7 Alpha",
        "reasoning": true,
        "limit": { "context": 1000000, "output": 128000 }
      }
    }
  }
}`)
	var failServer atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if failServer.Load() {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body.Load().(string)))
	}))
	defer srv.Close()

	cat := NewModelsCatalog(filepath.Join(t.TempDir(), modelsCatalogCacheFilename))
	cat.sourceURL = srv.URL
	cat.client = srv.Client()

	reg := cliproxy.GlobalModelRegistry()
	syncer := newModelsDevSync(reg, cat)
	cat.OnRefresh(func(ModelsCatalogCache) {
		syncer.SyncAll()
	})
	cliproxy.SetGlobalModelRegistryHook(syncer)
	t.Cleanup(func() {
		cliproxy.SetGlobalModelRegistryHook(nil)
	})

	proClient := "test-codex-pro-multi"
	freeClient := "test-codex-free-multi"
	t.Cleanup(func() {
		reg.UnregisterClient(proClient)
		reg.UnregisterClient(freeClient)
	})

	// Register two Codex clients BEFORE initial catalog refresh completes.
	reg.RegisterClient(proClient, "codex", []*cliproxy.ModelInfo{
		makeBuiltinModelWithThinking(t, "gpt-6.3-astra", "Pro Astra", 272000, 128000, []string{"low", "medium", "high", "xhigh", "max"}),
	})
	reg.RegisterClient(freeClient, "codex", []*cliproxy.ModelInfo{
		makeBuiltinModelWithThinking(t, "gpt-6-luna", "Free Luna", 272000, 128000, []string{"low", "medium", "high"}),
	})

	// Wait until hook has tracked both clients.
	waitForCondition(t, 2*time.Second, func() bool {
		syncer.mu.Lock()
		defer syncer.mu.Unlock()
		return syncer.clients[proClient] != nil && syncer.clients[freeClient] != nil
	}, "expected both codex clients to be tracked by hook")

	// Initial catalog refresh arrives -> both clients receive gpt-7-alpha.
	if _, err := cat.Refresh(context.Background()); err != nil {
		t.Fatalf("initial Refresh failed: %v", err)
	}
	waitForCondition(t, 2*time.Second, func() bool {
		return reg.ClientSupportsModel(proClient, "gpt-7-alpha") && reg.ClientSupportsModel(freeClient, "gpt-7-alpha")
	}, "expected both codex clients to receive gpt-7-alpha after initial refresh")

	// Subsequent catalog refresh adds gpt-7-beta -> incremental sync to both running clients.
	body.Store(`{
  "openai": {
    "id": "openai",
    "name": "OpenAI",
    "models": {
      "gpt-7-alpha": {
        "id": "gpt-7-alpha",
        "name": "GPT-7 Alpha",
        "reasoning": true,
        "limit": { "context": 1000000, "output": 128000 }
      },
      "gpt-7-beta": {
        "id": "gpt-7-beta",
        "name": "GPT-7 Beta",
        "reasoning": true,
        "limit": { "context": 1500000, "output": 128000 }
      }
    }
  }
}`)
	if _, err := cat.Refresh(context.Background()); err != nil {
		t.Fatalf("second Refresh failed: %v", err)
	}
	waitForCondition(t, 2*time.Second, func() bool {
		return reg.ClientSupportsModel(proClient, "gpt-7-beta") && reg.ClientSupportsModel(freeClient, "gpt-7-beta")
	}, "expected both codex clients to receive gpt-7-beta after catalog update")

	// Network failure during refresh does not disturb existing CPA or cached supplemental models.
	failServer.Store(true)
	if _, err := cat.Refresh(context.Background()); err == nil {
		t.Fatal("expected Refresh to fail when server returns 502")
	}
	if !reg.ClientSupportsModel(proClient, "gpt-6.3-astra") || !reg.ClientSupportsModel(proClient, "gpt-7-beta") {
		t.Fatal("network failure should preserve existing CPA and cached supplemental models")
	}

	// Simulate CPA hot reload on proClient (e.g., CPA updates built-in model set).
	reg.RegisterClient(proClient, "codex", []*cliproxy.ModelInfo{
		makeBuiltinModelWithThinking(t, "gpt-6.4-pro", "Hot Reload Pro", 272000, 128000, []string{"low", "medium", "high", "max"}),
	})
	waitForCondition(t, 2*time.Second, func() bool {
		return reg.ClientSupportsModel(proClient, "gpt-6.4-pro") &&
			reg.ClientSupportsModel(proClient, "gpt-7-alpha") &&
			reg.ClientSupportsModel(proClient, "gpt-7-beta")
	}, "expected hot-reloaded codex client to keep new built-in model and re-apply cached supplemental models")

	// Unregister freeClient -> removed from tracking and not resurrected on SyncAll.
	reg.UnregisterClient(freeClient)
	waitForCondition(t, 2*time.Second, func() bool {
		syncer.mu.Lock()
		defer syncer.mu.Unlock()
		return syncer.clients[freeClient] == nil
	}, "expected unregistered codex client to be removed from tracking")
	syncer.SyncAll()
	if reg.ClientSupportsModel(freeClient, "gpt-7-alpha") {
		t.Fatal("unregistered codex client must not be resurrected by SyncAll")
	}
}

func waitForCondition(t *testing.T, timeout time.Duration, cond func() bool, msg string) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal(msg)
}
