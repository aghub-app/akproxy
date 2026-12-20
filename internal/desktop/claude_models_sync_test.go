package desktop

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy"
)

func TestIsEligibleClaudeSupplementalModel(t *testing.T) {
	tests := []struct {
		name  string
		model CatalogModel
		want  bool
	}{
		{name: "claude-haiku-4-5", model: CatalogModel{ID: "claude-haiku-4-5", Reasoning: true, OutputModalities: []string{"text"}}, want: true},
		{name: "claude-sonnet-4-6", model: CatalogModel{ID: "claude-sonnet-4-6", Reasoning: true}, want: true},
		{name: "claude-opus-4-7", model: CatalogModel{ID: "claude-opus-4-7", Reasoning: true}, want: true},
		{name: "claude-opus-5", model: CatalogModel{ID: "claude-opus-5", Reasoning: true}, want: true},
		{name: "claude-sonnet-5-5", model: CatalogModel{ID: "claude-sonnet-5-5", Reasoning: true}, want: true},
		{name: "claude-fable-5-2", model: CatalogModel{ID: "claude-fable-5-2", Reasoning: true}, want: true},
		{name: "claude-opus-6", model: CatalogModel{ID: "claude-opus-6", Reasoning: true}, want: true},
		{name: "claude-sonnet-6-1 dated", model: CatalogModel{ID: "claude-sonnet-6-1-20270101", Reasoning: true}, want: true},
		{name: "claude-4-5-sonnet numeric first", model: CatalogModel{ID: "claude-4-5-sonnet", Reasoning: true}, want: true},
		{name: "claude-opus-4.6 dotted", model: CatalogModel{ID: "claude-opus-4.6", Reasoning: true}, want: true},
		{name: "claude-haiku-4-5 non-reasoning", model: CatalogModel{ID: "claude-haiku-4-5", Reasoning: false}, want: true},
		{name: "claude codename reasoning", model: CatalogModel{ID: "claude-aurora-preview", Reasoning: true}, want: true},

		{name: "empty id", model: CatalogModel{ID: "   "}, want: false},
		{name: "non-claude id", model: CatalogModel{ID: "anthropic-embed-1", Reasoning: true}, want: false},
		{name: "deprecated status", model: CatalogModel{ID: "claude-opus-4-5", Status: "deprecated", Reasoning: true}, want: false},
		{name: "deprecated uppercase status", model: CatalogModel{ID: "claude-opus-4-5-20251101", Status: "DEPRECATED", Reasoning: true}, want: false},
		{name: "claude-instant-1", model: CatalogModel{ID: "claude-instant-1"}, want: false},
		{name: "claude-instant-1.2", model: CatalogModel{ID: "claude-instant-1.2"}, want: false},
		{name: "claude-1.3", model: CatalogModel{ID: "claude-1.3"}, want: false},
		{name: "claude-2", model: CatalogModel{ID: "claude-2"}, want: false},
		{name: "claude-2.0", model: CatalogModel{ID: "claude-2.0"}, want: false},
		{name: "claude-2.1", model: CatalogModel{ID: "claude-2.1"}, want: false},
		{name: "claude-3-opus", model: CatalogModel{ID: "claude-3-opus-20240229"}, want: false},
		{name: "claude-3-sonnet", model: CatalogModel{ID: "claude-3-sonnet-20240229"}, want: false},
		{name: "claude-3-haiku", model: CatalogModel{ID: "claude-3-haiku-20240307"}, want: false},
		{name: "claude-3-5-sonnet", model: CatalogModel{ID: "claude-3-5-sonnet-20241022"}, want: false},
		{name: "claude-3-5-haiku", model: CatalogModel{ID: "claude-3-5-haiku-20241022"}, want: false},
		{name: "claude-3-7-sonnet", model: CatalogModel{ID: "claude-3-7-sonnet-20250219", Reasoning: true}, want: false},
		{name: "claude-opus-3", model: CatalogModel{ID: "claude-opus-3"}, want: false},
		{name: "claude codename non-reasoning", model: CatalogModel{ID: "claude-aurora-chat", Reasoning: false}, want: false},
		{name: "non-text output modality", model: CatalogModel{ID: "claude-opus-6-image", Reasoning: true, OutputModalities: []string{"image"}}, want: false},
		{name: "embedding keyword", model: CatalogModel{ID: "claude-embedding-5", Reasoning: true}, want: false},
		{name: "moderation keyword", model: CatalogModel{ID: "claude-moderation-5", Reasoning: true}, want: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := isEligibleClaudeSupplementalModel(tc.model); got != tc.want {
				t.Fatalf("isEligibleClaudeSupplementalModel(%+v) = %v, want %v", tc.model, got, tc.want)
			}
		})
	}
}

func TestClaudeSupplementalModelInfoMapping(t *testing.T) {
	info := claudeSupplementalModelInfo(CatalogModel{
		ID:               "claude-opus-6",
		Name:             "Claude Opus 6",
		ContextLimit:     1000000,
		OutputLimit:      128000,
		Reasoning:        true,
		InputModalities:  []string{"Text", "IMAGE", "pdf", "text"},
		OutputModalities: []string{"text"},
	})

	if info.ID != "claude-opus-6" || info.DisplayName != "Claude Opus 6" {
		t.Fatalf("unexpected identity: %+v", info)
	}
	if info.Object != "model" || info.OwnedBy != "anthropic" || info.Type != "claude" {
		t.Fatalf("unexpected metadata: object=%q ownedBy=%q type=%q", info.Object, info.OwnedBy, info.Type)
	}
	if info.ContextLength != 1000000 || info.InputTokenLimit != 1000000 {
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
	if info.Thinking == nil || !info.Thinking.ZeroAllowed || !info.Thinking.DynamicAllowed || !slices.Equal(info.Thinking.Levels, []string{"low", "medium", "high", "max"}) {
		t.Fatalf("expected default claude adaptive thinking, got %+v", info.Thinking)
	}

	nonReasoning := claudeSupplementalModelInfo(CatalogModel{
		ID:        "claude-haiku-6",
		Reasoning: false,
	})
	if nonReasoning.Thinking != nil {
		t.Fatalf("expected nil Thinking for non-reasoning model, got %+v", nonReasoning.Thinking)
	}
	if nonReasoning.DisplayName != "claude-haiku-6" {
		t.Fatalf("expected DisplayName fallback to ID, got %q", nonReasoning.DisplayName)
	}
}

func makeBuiltinClaudeModelWithThinking(t *testing.T, id, displayName string, ctxLen, outLen int, disableType string, levels []string) *cliproxy.ModelInfo {
	t.Helper()
	raw, err := json.Marshal(map[string]any{
		"id":                    id,
		"object":                "model",
		"owned_by":              "anthropic",
		"type":                  "claude",
		"display_name":          displayName,
		"context_length":        ctxLen,
		"max_completion_tokens": outLen,
		"thinking": map[string]any{
			"zero_allowed":    true,
			"dynamic_allowed": true,
			"disable_type":    disableType,
			"levels":          levels,
		},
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

func TestClaudeModelsSyncPreservesBuiltInAndSupplementsNew(t *testing.T) {
	const catalogJSON = `{
  "anthropic": {
    "id": "anthropic",
    "name": "Anthropic",
    "models": {
      "claude-sonnet-5-5": {
        "id": "claude-sonnet-5-5",
        "name": "models.dev Sonnet 5.5 (should NOT override CPA)",
        "reasoning": true,
        "modalities": { "input": ["text", "image"], "output": ["text"] },
        "limit": { "context": 500000, "output": 64000 }
      },
      "claude-opus-6": {
        "id": "claude-opus-6",
        "name": "Claude Opus 6",
        "reasoning": true,
        "modalities": { "input": ["text", "image", "pdf"], "output": ["text"] },
        "limit": { "context": 2000000, "output": 256000 }
      },
      "claude-haiku-4-5": {
        "id": "claude-haiku-4-5",
        "name": "Claude Haiku 4.5",
        "reasoning": true,
        "modalities": { "input": ["text", "image", "pdf"], "output": ["text"] },
        "limit": { "context": 200000, "output": 64000 }
      },
      "claude-opus-4-5": {
        "id": "claude-opus-4-5",
        "name": "Claude Opus 4.5 (deprecated)",
        "status": "deprecated",
        "reasoning": true,
        "limit": { "context": 200000, "output": 64000 }
      },
      "claude-2.1": { "id": "claude-2.1", "name": "Claude 2.1" },
      "claude-instant-1.2": { "id": "claude-instant-1.2", "name": "Claude Instant 1.2" },
      "claude-3-opus-20240229": { "id": "claude-3-opus-20240229", "name": "Claude 3 Opus" }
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
	syncer := newClaudeModelsSync(reg, cat)
	cliproxy.SetGlobalModelRegistryHook(syncer)
	t.Cleanup(func() {
		cliproxy.SetGlobalModelRegistryHook(nil)
	})

	claudeClientID := "test-claude-preserve-1"
	geminiClientID := "test-gemini-untouched-1"
	t.Cleanup(func() {
		reg.UnregisterClient(claudeClientID)
		reg.UnregisterClient(geminiClientID)
	})

	builtinSonnet := makeBuiltinClaudeModelWithThinking(t, "claude-sonnet-5-5", "CPA Builtin Sonnet 5.5", 1000000, 128000, "between_tools", []string{"low", "medium", "high", "xhigh", "max"})
	reg.RegisterClient(claudeClientID, "claude", []*cliproxy.ModelInfo{builtinSonnet})
	reg.RegisterClient(geminiClientID, "gemini", []*cliproxy.ModelInfo{{ID: "gemini-2.5-pro", Object: "model", OwnedBy: "google", Type: "gemini"}})

	waitForCondition(t, 2*time.Second, func() bool {
		return reg.ClientSupportsModel(claudeClientID, "claude-opus-6") && reg.ClientSupportsModel(claudeClientID, "claude-haiku-4-5")
	}, "expected supplemental models claude-opus-6 and claude-haiku-4-5 to be registered on claude client")

	// Verify CPA built-in model metadata was strictly preserved.
	var gotSonnet, gotOpus6 *cliproxy.ModelInfo
	for _, m := range reg.GetModelsForClient(claudeClientID) {
		switch m.ID {
		case "claude-sonnet-5-5":
			gotSonnet = m
		case "claude-opus-6":
			gotOpus6 = m
		}
	}
	if gotSonnet == nil {
		t.Fatal("missing CPA built-in claude-sonnet-5-5")
	}
	if gotSonnet.DisplayName != "CPA Builtin Sonnet 5.5" || gotSonnet.ContextLength != 1000000 || gotSonnet.MaxCompletionTokens != 128000 {
		t.Fatalf("CPA built-in metadata was overwritten: %+v", gotSonnet)
	}
	if gotSonnet.Thinking == nil || gotSonnet.Thinking.DisableType != "between_tools" || !slices.Equal(gotSonnet.Thinking.Levels, []string{"low", "medium", "high", "xhigh", "max"}) {
		t.Fatalf("CPA built-in thinking metadata was overwritten: %+v", gotSonnet.Thinking)
	}

	if gotOpus6 == nil || gotOpus6.ContextLength != 2000000 || gotOpus6.MaxCompletionTokens != 256000 || gotOpus6.OwnedBy != "anthropic" || gotOpus6.Type != "claude" {
		t.Fatalf("unexpected supplemental claude-opus-6 metadata: %+v", gotOpus6)
	}
	if gotOpus6.Thinking == nil || !slices.Equal(gotOpus6.Thinking.Levels, []string{"low", "medium", "high", "max"}) {
		t.Fatalf("unexpected supplemental claude-opus-6 thinking: %+v", gotOpus6.Thinking)
	}

	// Verify excluded/deprecated models were NOT registered.
	for _, excluded := range []string{"claude-opus-4-5", "claude-2.1", "claude-instant-1.2", "claude-3-opus-20240229"} {
		if reg.ClientSupportsModel(claudeClientID, excluded) {
			t.Fatalf("excluded model %q should not be registered on claude client", excluded)
		}
	}

	// Verify /v1/models exposes the supplemental model for both OpenAI and Claude handlers.
	for _, handlerType := range []string{"openai", "claude"} {
		avail := reg.GetAvailableModels(handlerType)
		foundOpus6 := false
		for _, entry := range avail {
			if entry["id"] == "claude-opus-6" {
				foundOpus6 = true
				break
			}
		}
		if !foundOpus6 {
			t.Fatalf("expected claude-opus-6 to appear in GetAvailableModels(%q)", handlerType)
		}
	}

	// Verify non-claude client was not modified.
	if reg.ClientSupportsModel(geminiClientID, "claude-opus-6") {
		t.Fatal("non-claude client should not receive Anthropic supplemental models")
	}
}

func TestClaudeModelsSyncSkipsCompatAPIKeyClient(t *testing.T) {
	cat := NewModelsCatalog(filepath.Join(t.TempDir(), modelsCatalogCacheFilename))
	cat.cache = ModelsCatalogCache{
		FetchedAt: time.Now().UTC().Format(time.RFC3339),
		Providers: map[string]CatalogProvider{
			catalogProviderAnthropic: {
				ID: catalogProviderAnthropic,
				Models: []CatalogModel{
					{ID: "claude-opus-6", Name: "Claude Opus 6", Reasoning: true, ContextLimit: 1000000, OutputLimit: 128000},
				},
			},
		},
	}
	cat.loaded = true

	reg := newSyncHookRegistry()
	syncer := newClaudeModelsSync(reg, cat)
	reg.hook = syncer

	// Third-party Anthropic-compatible client (e.g. OpenCode Go / Custom API with IsCompat=true).
	reg.RegisterClient("compat-claude-key-1", "claude", []*cliproxy.ModelInfo{
		{ID: "minimax-m2.5", Object: "model", OwnedBy: "anthropic", Type: "claude", IsCompat: true},
	})
	// Native Claude OAuth client (IsCompat=false).
	reg.RegisterClient("oauth-claude-1", "claude", []*cliproxy.ModelInfo{
		{ID: "claude-sonnet-5", Object: "model", OwnedBy: "anthropic", Type: "claude"},
	})

	if len(reg.models["compat-claude-key-1"]) != 1 || reg.models["compat-claude-key-1"][0].ID != "minimax-m2.5" {
		t.Fatalf("compat claude-api-key client should not be supplemented, got %d models", len(reg.models["compat-claude-key-1"]))
	}
	if len(reg.models["oauth-claude-1"]) != 2 {
		t.Fatalf("native claude client should be supplemented to 2 models, got %d", len(reg.models["oauth-claude-1"]))
	}
}

func TestModelsDevSyncCoexistsCodexAndClaude(t *testing.T) {
	cat := NewModelsCatalog(filepath.Join(t.TempDir(), modelsCatalogCacheFilename))
	cat.cache = ModelsCatalogCache{
		FetchedAt: time.Now().UTC().Format(time.RFC3339),
		Providers: map[string]CatalogProvider{
			catalogProviderOpenAI: {
				ID: catalogProviderOpenAI,
				Models: []CatalogModel{
					{ID: "gpt-7-preview", Name: "GPT-7 Preview", Reasoning: true},
				},
			},
			catalogProviderAnthropic: {
				ID: catalogProviderAnthropic,
				Models: []CatalogModel{
					{ID: "claude-opus-6", Name: "Claude Opus 6", Reasoning: true},
				},
			},
		},
	}
	cat.loaded = true

	reg := newSyncHookRegistry()
	syncer := newModelsDevSync(reg, cat)
	reg.hook = syncer

	reg.RegisterClient("codex-acct-1", "codex", []*cliproxy.ModelInfo{
		{ID: "gpt-5.4", Object: "model", OwnedBy: "openai", Type: "openai"},
	})
	reg.RegisterClient("claude-acct-1", "claude", []*cliproxy.ModelInfo{
		{ID: "claude-sonnet-5", Object: "model", OwnedBy: "anthropic", Type: "claude"},
	})

	codexIDs := extractModelIDs(reg.models["codex-acct-1"])
	claudeIDs := extractModelIDs(reg.models["claude-acct-1"])
	if !slices.Equal(codexIDs, []string{"gpt-5.4", "gpt-7-preview"}) {
		t.Fatalf("unexpected codex models: %v", codexIDs)
	}
	if !slices.Equal(claudeIDs, []string{"claude-opus-6", "claude-sonnet-5"}) {
		t.Fatalf("unexpected claude models: %v", claudeIDs)
	}
}

func TestClaudeModelsSyncReentrancyAndNoDeadlock(t *testing.T) {
	cat := NewModelsCatalog(filepath.Join(t.TempDir(), modelsCatalogCacheFilename))
	cat.cache = ModelsCatalogCache{
		FetchedAt: time.Now().UTC().Format(time.RFC3339),
		Providers: map[string]CatalogProvider{
			catalogProviderAnthropic: {
				ID: catalogProviderAnthropic,
				Models: []CatalogModel{
					{ID: "claude-opus-6", Name: "Claude Opus 6", Reasoning: true, ContextLimit: 1000000, OutputLimit: 128000},
				},
			},
		},
	}
	cat.loaded = true

	reg := newSyncHookRegistry()
	syncer := newClaudeModelsSync(reg, cat)
	reg.hook = syncer

	reg.RegisterClient("claude-sync-reentrant", "claude", []*cliproxy.ModelInfo{
		{ID: "claude-sonnet-5", Object: "model", OwnedBy: "anthropic", Type: "claude"},
	})

	if got := reg.registerCalls.Load(); got != 1 {
		t.Fatalf("expected exactly 1 supplemental write (no re-entrant loop), got %d", got)
	}
	if got := len(reg.models["claude-sync-reentrant"]); got != 2 {
		t.Fatalf("expected 2 models after supplement, got %d", got)
	}

	syncer.SyncAll()
	if got := reg.registerCalls.Load(); got != 1 {
		t.Fatalf("expected idempotent SyncAll with 0 extra writes, got %d total writes", got)
	}
}

func TestClaudeModelsSyncRefreshAndNetworkFallback(t *testing.T) {
	var stage atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch stage.Load() {
		case 0:
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
				"anthropic": {
					"id": "anthropic",
					"name": "Anthropic",
					"models": {
						"claude-opus-6": { "id": "claude-opus-6", "name": "Claude Opus 6", "reasoning": true }
					}
				}
			}`))
		case 1:
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
				"anthropic": {
					"id": "anthropic",
					"name": "Anthropic",
					"models": {
						"claude-opus-6": { "id": "claude-opus-6", "name": "Claude Opus 6", "reasoning": true },
						"claude-sonnet-6": { "id": "claude-sonnet-6", "name": "Claude Sonnet 6", "reasoning": true }
					}
				}
			}`))
		default:
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	}))
	defer srv.Close()

	cat := NewModelsCatalog(filepath.Join(t.TempDir(), modelsCatalogCacheFilename))
	cat.sourceURL = srv.URL
	cat.client = srv.Client()

	reg := newSyncHookRegistry()
	syncer := newModelsDevSync(reg, cat)
	reg.hook = syncer
	cat.OnRefresh(func(ModelsCatalogCache) {
		syncer.SyncAll()
	})

	// Register Claude client BEFORE initial catalog fetch completes.
	reg.RegisterClient("claude-live-1", "claude", []*cliproxy.ModelInfo{
		{ID: "claude-sonnet-5", Object: "model", OwnedBy: "anthropic", Type: "claude"},
	})
	if len(reg.models["claude-live-1"]) != 1 {
		t.Fatalf("expected only CPA built-in model before first refresh, got %d", len(reg.models["claude-live-1"]))
	}

	// Stage 0 refresh populates claude-opus-6.
	if _, err := cat.Refresh(context.Background()); err != nil {
		t.Fatalf("stage 0 refresh failed: %v", err)
	}
	if ids := extractModelIDs(reg.models["claude-live-1"]); !slices.Equal(ids, []string{"claude-opus-6", "claude-sonnet-5"}) {
		t.Fatalf("unexpected models after stage 0 refresh: %v", ids)
	}

	// Stage 1 refresh incrementally adds claude-sonnet-6.
	stage.Store(1)
	if _, err := cat.Refresh(context.Background()); err != nil {
		t.Fatalf("stage 1 refresh failed: %v", err)
	}
	if ids := extractModelIDs(reg.models["claude-live-1"]); !slices.Equal(ids, []string{"claude-opus-6", "claude-sonnet-5", "claude-sonnet-6"}) {
		t.Fatalf("unexpected models after stage 1 refresh: %v", ids)
	}

	// Stage 2 refresh fails with HTTP 503: local cache and existing Claude models must remain intact.
	stage.Store(2)
	if _, err := cat.Refresh(context.Background()); err == nil {
		t.Fatal("expected stage 2 refresh to fail with 503")
	}
	if ids := extractModelIDs(reg.models["claude-live-1"]); !slices.Equal(ids, []string{"claude-opus-6", "claude-sonnet-5", "claude-sonnet-6"}) {
		t.Fatalf("existing models changed after failed refresh: %v", ids)
	}

	// New Claude client registering while offline still gets supplemented from local cache.
	reg.RegisterClient("claude-live-2", "claude", []*cliproxy.ModelInfo{
		{ID: "claude-haiku-5-5", Object: "model", OwnedBy: "anthropic", Type: "claude"},
	})
	if ids := extractModelIDs(reg.models["claude-live-2"]); !slices.Equal(ids, []string{"claude-haiku-5-5", "claude-opus-6", "claude-sonnet-6"}) {
		t.Fatalf("offline claude client should use cached catalog, got %v", ids)
	}
}

func TestClaudeModelsSyncMultipleAccountsHotReloadAndUnregister(t *testing.T) {
	cat := NewModelsCatalog(filepath.Join(t.TempDir(), modelsCatalogCacheFilename))
	cat.cache = ModelsCatalogCache{
		FetchedAt: time.Now().UTC().Format(time.RFC3339),
		Providers: map[string]CatalogProvider{
			catalogProviderAnthropic: {
				ID: catalogProviderAnthropic,
				Models: []CatalogModel{
					{ID: "claude-opus-6", Name: "Claude Opus 6", Reasoning: true},
				},
			},
		},
	}
	cat.loaded = true

	reg := newSyncHookRegistry()
	syncer := newClaudeModelsSync(reg, cat)
	reg.hook = syncer

	reg.RegisterClient("claude-acct-a", "claude", []*cliproxy.ModelInfo{
		{ID: "claude-sonnet-5", Object: "model", OwnedBy: "anthropic", Type: "claude"},
	})
	reg.RegisterClient("claude-acct-b", "claude", []*cliproxy.ModelInfo{
		{ID: "claude-opus-5-5", Object: "model", OwnedBy: "anthropic", Type: "claude"},
	})

	if ids := extractModelIDs(reg.models["claude-acct-a"]); !slices.Equal(ids, []string{"claude-opus-6", "claude-sonnet-5"}) {
		t.Fatalf("unexpected acct-a models: %v", ids)
	}
	if ids := extractModelIDs(reg.models["claude-acct-b"]); !slices.Equal(ids, []string{"claude-opus-5-5", "claude-opus-6"}) {
		t.Fatalf("unexpected acct-b models: %v", ids)
	}

	// Simulate CPA hot-reload updating built-in models for acct-a.
	reg.RegisterClient("claude-acct-a", "claude", []*cliproxy.ModelInfo{
		{ID: "claude-sonnet-5", Object: "model", OwnedBy: "anthropic", Type: "claude"},
		{ID: "claude-haiku-5-5", Object: "model", OwnedBy: "anthropic", Type: "claude"},
	})
	if ids := extractModelIDs(reg.models["claude-acct-a"]); !slices.Equal(ids, []string{"claude-haiku-5-5", "claude-opus-6", "claude-sonnet-5"}) {
		t.Fatalf("unexpected acct-a models after hot reload: %v", ids)
	}

	// Unregister acct-b and verify tracking state is cleaned up.
	reg.UnregisterClient("claude-acct-b")
	syncer.mu.Lock()
	_, stillTracked := syncer.clients["claude-acct-b"]
	syncer.mu.Unlock()
	if stillTracked {
		t.Fatal("expected claude-acct-b to be removed from tracked clients on unregister")
	}
}
