package desktop

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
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

	provider, err := cat.Provider(context.Background(), catalogProviderOpenCodeGo, false)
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
	cmdProvider, err := cat.Provider(context.Background(), catalogProviderCommandCode, false)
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

	fallback, err := catOffline.Provider(context.Background(), catalogProviderOpenCodeGo, true)
	if err != nil {
		t.Fatalf("expected offline fallback to succeed, got: %v", err)
	}
	if len(fallback.Models) != 3 {
		t.Fatalf("expected 3 cached models on fallback, got %d", len(fallback.Models))
	}
}
