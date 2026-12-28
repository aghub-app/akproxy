package desktop

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy"
)

func TestSubscriptionAccountDetailReadsRegisteredModelsAndCatalogMetadata(t *testing.T) {
	root := t.TempDir()
	authDir := filepath.Join(root, "auth")
	if err := os.MkdirAll(authDir, 0o700); err != nil {
		t.Fatal(err)
	}
	credential := `{"type":"xai","email":"grok-user@example.test","access_token":"secret-token"}`
	if err := os.WriteFile(filepath.Join(authDir, "xai-test.json"), []byte(credential), 0o600); err != nil {
		t.Fatal(err)
	}

	cachePath := filepath.Join(root, modelsCatalogCacheFilename)
	catalog := NewModelsCatalog(cachePath)
	catalog.mu.Lock()
	catalog.cache = ModelsCatalogCache{
		Providers: map[string]CatalogProvider{
			"xai": {
				ID: "xai",
				Models: []CatalogModel{
					{
						ID:              "grok-4.7",
						Name:            "Grok 4.7",
						ContextLimit:    262144,
						OutputLimit:     65536,
						Reasoning:       true,
						InputModalities: []string{"text", "image"},
					},
				},
			},
		},
	}
	catalog.mu.Unlock()

	reg := cliproxy.GlobalModelRegistry()
	reg.RegisterClient("xai-test.json", "xai", []*cliproxy.ModelInfo{
		{ID: "grok-4.7", OwnedBy: "xai"},
	})
	t.Cleanup(func() { reg.UnregisterClient("xai-test.json") })

	rt := &Runtime{
		paths:   Paths{Root: root, Auth: authDir},
		catalog: catalog,
	}

	detail, err := rt.SubscriptionAccountDetail("grok", "xai-test.json")
	if err != nil {
		t.Fatalf("SubscriptionAccountDetail failed: %v", err)
	}
	if detail.Label != "grok-user@example.test" {
		t.Fatalf("label = %q, want grok-user@example.test", detail.Label)
	}
	if detail.AuthKind != "oauth" {
		t.Fatalf("authKind = %q, want oauth", detail.AuthKind)
	}
	if len(detail.ModelDetails) != 1 {
		t.Fatalf("modelDetails len = %d, want 1", len(detail.ModelDetails))
	}
	m := detail.ModelDetails[0]
	if m.ID != "grok-4.7" || m.Name != "Grok 4.7" || m.ContextLimit != 262144 || m.OutputLimit != 65536 || !m.Reasoning {
		t.Fatalf("unexpected model detail: %+v", m)
	}
}
