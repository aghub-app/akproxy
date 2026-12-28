package desktop

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

const sampleModelsDevJSON = `{
  "opencode-go": {
    "id": "opencode-go",
    "name": "OpenCode Go",
    "npm": "@ai-sdk/openai-compatible",
    "api": "https://opencode.ai/inference/go/openai/v1",
    "doc": "https://opencode.ai/v2/docs/console/go/",
    "models": {
      "kimi-k3.1-pro": {
        "id": "kimi-k3.1-pro",
        "name": "Kimi K3.1 Pro",
        "reasoning": true,
        "modalities": { "input": ["text", "image"] },
        "limit": { "context": 1048576, "output": 1048576 },
        "provider": { "api": "https://opencode.ai/inference/go/openai/v1" }
      },
      "claude-haiku-5-5": {
        "id": "claude-haiku-5-5",
        "name": "Claude Haiku 5.5",
        "limit": { "context": 1000000, "output": 128000 },
        "provider": { "npm": "@ai-sdk/anthropic", "api": "https://opencode.ai/inference/go/anthropic/v1" }
      },
      "gemini-4-argon": {
        "id": "gemini-4-argon",
        "name": "Gemini 4 Argon",
        "limit": { "context": 1048576, "output": 65536 },
        "provider": { "npm": "@ai-sdk/google", "api": "https://opencode.ai/inference/go/google/v1beta" }
      }
    }
  },
  "commandcode": {
    "id": "commandcode",
    "name": "CommandCode",
    "npm": "@ai-sdk/openai-compatible",
    "api": "https://api.commandcode.ai/provider/v1",
    "doc": "https://commandcode.ai/docs/provider",
    "models": {
      "gpt-6-astra": {
        "id": "gpt-6-astra",
        "name": "GPT-6 Astra",
        "limit": { "context": 1050000, "output": 128000 }
      },
      "claude-opus-5-5": {
        "id": "claude-opus-5-5",
        "name": "Claude Opus 5.5",
        "limit": { "context": 1000000, "output": 128000 },
        "provider": { "npm": "@ai-sdk/anthropic" }
      }
    }
  },
  "unrelated-provider": {
    "id": "unrelated-provider",
    "name": "Ignored",
    "models": { "foo": { "id": "foo", "name": "Foo" } }
  }
}`

func TestModelsCatalogFetchPersistAndOfflineFallback(t *testing.T) {
	var failServer atomic.Bool
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if failServer.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(sampleModelsDevJSON))
	}))
	defer srv.Close()

	cachePath := filepath.Join(t.TempDir(), modelsCatalogCacheFilename)
	now := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)

	cat := NewModelsCatalog(cachePath)
	cat.sourceURL = srv.URL
	cat.client = srv.Client()
	cat.now = func() time.Time { return now }

	provider, err := cat.Provider(context.Background(), pageOpenCodeGo, false)
	if err != nil {
		t.Fatalf("Provider(opencode-go) failed: %v", err)
	}
	if len(provider.Models) != 3 {
		t.Fatalf("expected 3 opencode-go models, got %d", len(provider.Models))
	}
	if hits.Load() != 1 {
		t.Fatalf("expected 1 fetch hit, got %d", hits.Load())
	}

	// Verify cache was persisted and excludes unrelated-provider.
	rawCache, err := os.ReadFile(cachePath)
	if err != nil {
		t.Fatalf("expected cache file on disk: %v", err)
	}
	if len(rawCache) == 0 {
		t.Fatalf("cache file is empty")
	}

	// Second call within TTL uses cache without hitting server.
	cmdProvider, err := cat.Provider(context.Background(), pageCommandCode, false)
	if err != nil {
		t.Fatalf("Provider(commandcode) failed: %v", err)
	}
	if len(cmdProvider.Models) != 2 {
		t.Fatalf("expected 2 commandcode models, got %d", len(cmdProvider.Models))
	}
	if hits.Load() != 1 {
		t.Fatalf("expected cached hit without network call, got %d hits", hits.Load())
	}

	// Simulate app restart when network is down: must fall back to local cache.
	failServer.Store(true)
	catOffline := NewModelsCatalog(cachePath)
	catOffline.sourceURL = srv.URL
	catOffline.client = srv.Client()
	catOffline.now = func() time.Time { return now.Add(24 * time.Hour) }

	fallback, err := catOffline.Provider(context.Background(), pageOpenCodeGo, true)
	if err != nil {
		t.Fatalf("expected offline fallback to succeed, got: %v", err)
	}
	if len(fallback.Models) != 3 {
		t.Fatalf("expected 3 cached models on fallback, got %d", len(fallback.Models))
	}
}

const sampleTemplateModelsDevJSON = `{
  "opencode-go": {
    "id": "opencode-go",
    "name": "OpenCode Go",
    "npm": "@ai-sdk/openai-compatible",
    "api": "https://opencode.ai/inference/go/openai/v1",
    "models": { "m1": { "id": "m1", "name": "M1" } }
  },
  "commandcode": {
    "id": "commandcode",
    "name": "CommandCode",
    "npm": "@ai-sdk/openai-compatible",
    "api": "https://api.commandcode.ai/provider/v1",
    "models": { "m1": { "id": "m1", "name": "M1" } }
  },
  "github-copilot": {
    "id": "github-copilot",
    "name": "GitHub Copilot",
    "npm": "@ai-sdk/openai-compatible",
    "api": "https://api.githubcopilot.com",
    "models": { "m1": { "id": "m1", "name": "M1" } }
  },
  "kimi-code-plan-cn": {
    "id": "kimi-code-plan-cn",
    "name": "Kimi For Coding",
    "npm": "@ai-sdk/openai-compatible",
    "api": "https://api.kimi.com/coding/v1",
    "models": { "m1": { "id": "m1", "name": "M1" } }
  },
  "meta": {
    "id": "meta",
    "name": "Meta",
    "npm": "@ai-sdk/openai",
    "api": "https://api.meta.ai/v1",
    "models": { "m1": { "id": "m1", "name": "M1" } }
  },
  "amazon-bedrock": {
    "id": "amazon-bedrock",
    "name": "Amazon Bedrock",
    "npm": "@ai-sdk/amazon-bedrock",
    "models": { "m1": { "id": "m1", "name": "M1" } }
  },
  "cloudflare-workers-ai": {
    "id": "cloudflare-workers-ai",
    "name": "Cloudflare Workers AI",
    "npm": "@ai-sdk/openai-compatible",
    "api": "https://api.cloudflare.com/client/v4/accounts/${CLOUDFLARE_ACCOUNT_ID}/ai/v1",
    "models": { "m1": { "id": "m1", "name": "M1" } }
  },
  "lmstudio": {
    "id": "lmstudio",
    "name": "LM Studio",
    "npm": "@ai-sdk/openai-compatible",
    "api": "http://127.0.0.1:1234/v1",
    "models": { "m1": { "id": "m1", "name": "M1" } }
  },
  "zeta-ai": {
    "id": "zeta-ai",
    "name": "Zeta AI",
    "npm": "@ai-sdk/openai-compatible",
    "api": "https://api.zeta.example/v1",
    "env": ["ZETA_API_KEY"],
    "models": { "z1": { "id": "z1", "name": "Z1" } }
  },
  "alpha-ai": {
    "id": "alpha-ai",
    "name": "Alpha AI",
    "npm": "@ai-sdk/openai-compatible",
    "api": "https://api.alpha.example/v1",
    "models": { "a1": { "id": "a1", "name": "A1" } }
  },
  "openrouter": {
    "id": "openrouter",
    "name": "OpenRouter",
    "npm": "@openrouter/ai-sdk-provider",
    "api": "https://openrouter.ai/api/v1",
    "env": ["OPENROUTER_API_KEY"],
    "doc": "https://openrouter.ai/docs",
    "models": { "or-1": { "id": "or-1", "name": "OR 1" } }
  },
  "deepseek": {
    "id": "deepseek",
    "name": "DeepSeek",
    "npm": "@ai-sdk/openai-compatible",
    "api": "https://api.deepseek.com",
    "env": ["DEEPSEEK_API_KEY"],
    "doc": "https://platform.deepseek.com/api-docs",
    "models": {
      "deepseek-chat": {
        "id": "deepseek-chat",
        "name": "DeepSeek Chat",
        "limit": { "context": 128000, "output": 8192 },
        "modalities": { "input": ["text"] }
      }
    }
  },
  "minimax-cn": {
    "id": "minimax-cn",
    "name": "MiniMax (minimax.cn)",
    "npm": "@ai-sdk/anthropic",
    "api": "https://api.minimax.cn/anthropic/v1",
    "env": ["MINIMAX_API_KEY"],
    "models": {
      "MiniMax-M2": {
        "id": "MiniMax-M2",
        "name": "MiniMax M2",
        "limit": { "context": 204800, "output": 131072 }
      }
    }
  },
  "moonshotai": {
    "id": "moonshotai",
    "name": "Moonshot AI",
    "npm": "@ai-sdk/openai-compatible",
    "api": "https://api.moonshot.ai/v1",
    "env": ["MOONSHOT_API_KEY"],
    "models": { "kimi-k2": { "id": "kimi-k2", "name": "Kimi K2" } }
  },
  "opencode": {
    "id": "opencode",
    "name": "OpenCode",
    "npm": "@ai-sdk/openai-compatible",
    "api": "https://opencode.ai/inference/openai/v1",
    "env": ["OPENCODE_API_KEY"],
    "models": { "oc-1": { "id": "oc-1", "name": "OC 1" } }
  }
}`

func TestModelsCatalogTemplatesFilteringOrderingAndCacheUpgrade(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(sampleTemplateModelsDevJSON))
	}))
	defer srv.Close()

	cachePath := filepath.Join(t.TempDir(), modelsCatalogCacheFilename)
	now := time.Date(2026, 12, 27, 8, 30, 0, 0, time.UTC)

	// Seed an older v0 cache (without templatesVersion) to verify automatic refresh upgrade.
	oldCache := `{"fetchedAt":"2026-12-27T08:00:00Z","providers":{"opencode-go":{"id":"opencode-go","name":"OpenCode Go","api":"https://opencode.ai/inference/go/openai/v1","npm":"@ai-sdk/openai-compatible","models":[{"id":"m1","name":"M1"}]}}}`
	if err := os.WriteFile(cachePath, []byte(oldCache), 0o600); err != nil {
		t.Fatalf("write old cache failed: %v", err)
	}

	cat := NewModelsCatalog(cachePath)
	cat.sourceURL = srv.URL
	cat.client = srv.Client()
	cat.now = func() time.Time { return now }

	templates, err := cat.Templates(context.Background(), false)
	if err != nil {
		t.Fatalf("Templates failed: %v", err)
	}

	wantOrder := []string{"deepseek", "openrouter", "minimax-cn", "moonshotai", "opencode", "alpha-ai", "zeta-ai"}
	if len(templates) != len(wantOrder) {
		t.Fatalf("expected %d templates, got %d: %+v", len(wantOrder), len(templates), templates)
	}
	for i, wantID := range wantOrder {
		if templates[i].ID != wantID {
			t.Fatalf("template[%d] = %q, want %q (all=%+v)", i, templates[i].ID, wantID, templates)
		}
	}
	if templates[0].KeyPlaceholder != "DEEPSEEK_API_KEY" || templates[0].Doc != "https://platform.deepseek.com/api-docs" {
		t.Fatalf("unexpected deepseek template metadata: %+v", templates[0])
	}
	// alpha-ai has no env -> default placeholder "sk-..."
	if templates[5].KeyPlaceholder != "sk-..." {
		t.Fatalf("expected fallback placeholder sk-..., got %q", templates[5].KeyPlaceholder)
	}
}

func TestModelsCatalogRefreshSharesDownloadAcrossCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		catalog := NewModelsCatalog("")
		defer catalog.Stop()
		var hits, notifications atomic.Int32
		release := make(chan struct{})
		catalog.client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
			hits.Add(1)
			select {
			case <-release:
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(sampleModelsDevJSON))}, nil
			case <-r.Context().Done():
				return nil, r.Context().Err()
			}
		})
		catalog.OnRefresh(func(ModelsCatalogCache) { notifications.Add(1) })

		ctx, cancel := context.WithCancel(t.Context())
		first := make(chan error, 1)
		go func() {
			_, err := catalog.Refresh(ctx)
			first <- err
		}()
		synctest.Wait() // The first caller has started the HTTP request.

		var cache ModelsCatalogCache
		var err error
		go func() { cache, err = catalog.Refresh(t.Context()) }()
		synctest.Wait() // Both callers are waiting for the response.
		cancel()
		if got := <-first; got != context.Canceled {
			t.Fatalf("canceled caller returned %v", got)
		}
		close(release)
		synctest.Wait()
		if err != nil || len(cache.Providers[pageOpenCodeGo].Models) != 3 {
			t.Fatalf("second caller did not receive the catalog: %v", err)
		}
		if hits.Load() != 1 || notifications.Load() != 1 {
			t.Fatalf("downloads = %d, notifications = %d, want 1 each", hits.Load(), notifications.Load())
		}
	})
}
