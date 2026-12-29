package desktop

import (
	"crypto/sha256"
	"database/sql"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func jsonResponse(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func TestScanLocalProviders_MagpieAndCCSwitch(t *testing.T) {
	tmp := t.TempDir()

	// 1. Seed Magpie providers.json
	magpiePath := filepath.Join(tmp, "providers.json")
	magpieJSON := `{
		"providers": [
			{
				"id": "deepseek",
				"name": "DeepSeek",
				"preset": "deepseek",
				"chat": "https://api.deepseek.com/v1",
				"anthropic": "https://api.deepseek.com/anthropic",
				"key": "sk-magpie-deepseek-11112222",
				"keys": [
					{"key": "sk-magpie-deepseek-11112222"},
					{"name": "backup", "key": "sk-magpie-deepseek-33334444", "off": true}
				]
			},
			{
				"id": "local-loop",
				"name": "Local Proxy",
				"chat": "http://127.0.0.1:8317/v1",
				"key": "sk-loopback-should-skip"
			},
			{
				"id": "hidden-one",
				"name": "Hidden Provider",
				"chat": "https://hidden.example.com/v1",
				"key": "sk-hidden-should-skip",
				"hidden": true
			},
			{
				"id": "oauth-only",
				"name": "Codex OAuth",
				"key": ""
			}
		]
	}`
	if err := os.WriteFile(magpiePath, []byte(magpieJSON), 0o600); err != nil {
		t.Fatalf("write magpie json: %v", err)
	}

	// 2. Seed CC-Switch cc-switch.db (SQLite)
	ccsDBPath := filepath.Join(tmp, "cc-switch.db")
	db, err := sql.Open("sqlite", ccsDBPath)
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	_, err = db.Exec(`
		CREATE TABLE providers (
			id TEXT NOT NULL,
			app_type TEXT NOT NULL,
			name TEXT NOT NULL,
			settings_config TEXT NOT NULL,
			meta TEXT NOT NULL DEFAULT '{}',
			sort_index INTEGER DEFAULT 0,
			created_at INTEGER DEFAULT 0,
			PRIMARY KEY (id, app_type)
		);
	`)
	if err != nil {
		t.Fatalf("create providers table: %v", err)
	}

	rows := [][5]string{
		{
			"p-claude", "claude", "Relay Claude",
			`{"env":{"ANTHROPIC_BASE_URL":"https://claude-relay.example.com","ANTHROPIC_AUTH_TOKEN":"sk-ccs-claude-aaaa1111"}}`,
			`{}`,
		},
		{
			"p-codex", "codex", "Relay Codex",
			`{"auth":{"OPENAI_API_KEY":"sk-ccs-codex-bbbb2222"},"config":"model_provider = \"custom\"\n[model_providers.custom]\nbase_url = \"https://codex-relay.example.com/v1\"\n"}`,
			`{}`,
		},
		{
			"p-copilot", "claude", "GitHub Copilot",
			`{"env":{"ANTHROPIC_BASE_URL":"https://api.githubcopilot.com","ANTHROPIC_AUTH_TOKEN":"gho_oauth_token"}}`,
			`{"providerType":"github_copilot"}`,
		},
		{
			"p-local", "claude", "Local Relay",
			`{"env":{"ANTHROPIC_BASE_URL":"http://localhost:3425","ANTHROPIC_AUTH_TOKEN":"sk-local-skip"}}`,
			`{}`,
		},
	}
	for _, row := range rows {
		if _, err := db.Exec(
			`INSERT INTO providers (id, app_type, name, settings_config, meta) VALUES (?, ?, ?, ?, ?)`,
			row[0], row[1], row[2], row[3], row[4],
		); err != nil {
			t.Fatalf("insert row %s: %v", row[0], err)
		}
	}
	_ = db.Close()

	rt := newTestRuntimeWithCatalog(t, nil)
	rt.localImportPaths = func() localImportLocations {
		return localImportLocations{
			MagpieProviders: magpiePath,
			CCSwitchDB:      ccsDBPath,
		}
	}

	// Pre-seed one existing source so AlreadyAdded can be verified.
	rt.httpClient = &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			if req.URL.Host == "api.deepseek.com" && req.Header.Get("Authorization") == "Bearer sk-magpie-deepseek-11112222" {
				return jsonResponse(http.StatusOK, `{"data":[{"id":"deepseek-chat"}]}`), nil
			}
			return jsonResponse(http.StatusUnauthorized, `{}`), nil
		}),
	}
	if _, err := rt.AddCustomSource("sk-magpie-deepseek-11112222", "https://api.deepseek.com/v1"); err != nil {
		t.Fatalf("seed existing source: %v", err)
	}

	scan, err := rt.ScanLocalProviders()
	if err != nil {
		t.Fatalf("ScanLocalProviders failed: %v", err)
	}
	if len(scan.Sources) != 2 {
		t.Fatalf("expected 2 detected sources, got %v", scan.Sources)
	}
	if len(scan.Candidates) != 4 {
		t.Fatalf("expected 4 candidates (2 magpie + 2 cc-switch), got %d: %+v", len(scan.Candidates), scan.Candidates)
	}

	// Ensure plaintext secrets never leak into candidate DTOs.
	for _, c := range scan.Candidates {
		for _, secret := range []string{
			"sk-magpie-deepseek-11112222",
			"sk-magpie-deepseek-33334444",
			"sk-ccs-claude-aaaa1111",
			"sk-ccs-codex-bbbb2222",
		} {
			if strings.Contains(c.KeyMask, secret) || strings.Contains(c.ID, secret) || strings.Contains(c.BaseURL, secret) {
				t.Fatalf("candidate leaked plaintext key: %+v", c)
			}
		}
	}

	byName := map[string]LocalImportCandidate{}
	for _, c := range scan.Candidates {
		byName[c.Name] = c
	}
	if !byName["DeepSeek"].AlreadyAdded {
		t.Fatalf("expected DeepSeek primary key to be marked alreadyAdded: %+v", byName["DeepSeek"])
	}
	if byName["DeepSeek (backup)"].AlreadyAdded || !byName["DeepSeek (backup)"].Disabled {
		t.Fatalf("unexpected DeepSeek backup candidate: %+v", byName["DeepSeek (backup)"])
	}
	if byName["Relay Claude"].ProtocolHint != protocolAnthropic || byName["Relay Claude"].AppType != "claude" {
		t.Fatalf("unexpected Relay Claude candidate: %+v", byName["Relay Claude"])
	}
	if byName["Relay Codex"].ProtocolHint != protocolOpenAI || byName["Relay Codex"].AppType != "codex" {
		t.Fatalf("unexpected Relay Codex candidate: %+v", byName["Relay Codex"])
	}
}

func TestImportLocalProviders_BatchIsolationAndConfigPreservation(t *testing.T) {
	tmp := t.TempDir()
	magpiePath := filepath.Join(tmp, "providers.json")
	magpieJSON := `{
		"providers": [
			{
				"id": "good-openai",
				"name": "Good Relay",
				"chat": "https://good.example.com/v1",
				"key": "sk-good-openai-12345678"
			},
			{
				"id": "good-anthropic",
				"name": "Anthropic Relay",
				"baseAPI": "anthropic",
				"anthropic": "https://anth.example.com",
				"key": "sk-good-anth-87654321"
			},
			{
				"id": "bad-key",
				"name": "Expired Relay",
				"chat": "https://bad.example.com/v1",
				"key": "sk-bad-expired-00000000"
			}
		]
	}`
	if err := os.WriteFile(magpiePath, []byte(magpieJSON), 0o600); err != nil {
		t.Fatalf("write magpie json: %v", err)
	}

	rt := newTestRuntimeWithCatalog(t, nil)
	rt.localImportPaths = func() localImportLocations {
		return localImportLocations{MagpieProviders: magpiePath}
	}
	rt.httpClient = &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			switch req.URL.Host {
			case "good.example.com":
				if req.Header.Get("Authorization") == "Bearer sk-good-openai-12345678" {
					return jsonResponse(http.StatusOK, `{"data":[{"id":"gpt-5"},{"id":"deepseek-r1"}]}`), nil
				}
			case "anth.example.com":
				if req.Header.Get("x-api-key") == "sk-good-anth-87654321" {
					return jsonResponse(http.StatusOK, `{"data":[{"id":"claude-sonnet-4"}]}`), nil
				}
			case "bad.example.com":
				return jsonResponse(http.StatusUnauthorized, `{"error":"invalid_api_key"}`), nil
			}
			return jsonResponse(http.StatusNotFound, `{}`), nil
		}),
	}

	beforeYAML := sha256.Sum256(sourceBytes(t, rt.paths.Config))

	scan, err := rt.ScanLocalProviders()
	if err != nil {
		t.Fatalf("ScanLocalProviders: %v", err)
	}
	ids := make([]string, 0, len(scan.Candidates))
	for _, c := range scan.Candidates {
		ids = append(ids, c.ID)
	}

	batch, err := rt.ImportLocalProviders(ids)
	if err != nil {
		t.Fatalf("ImportLocalProviders: %v", err)
	}
	if batch.Imported != 2 || batch.Failed != 1 || batch.Skipped != 0 {
		t.Fatalf("unexpected batch counts: %+v", batch)
	}

	// Verify config.yaml bytes untouched.
	afterYAML := sha256.Sum256(sourceBytes(t, rt.paths.Config))
	if beforeYAML != afterYAML {
		t.Fatal("config.yaml changed during local provider import")
	}

	// Verify imported cards preserved human-readable names and protocols.
	sources, err := rt.APISources(pageCustom)
	if err != nil {
		t.Fatalf("APISources: %v", err)
	}
	if len(sources) != 2 {
		t.Fatalf("expected 2 saved sources, got %d", len(sources))
	}
	labels := map[string]APISource{}
	for _, s := range sources {
		labels[s.Label] = s
	}
	if labels["Good Relay"].Protocol != protocolOpenAI || labels["Good Relay"].ModelCount != 2 {
		t.Fatalf("unexpected Good Relay card: %+v", labels["Good Relay"])
	}
	if labels["Anthropic Relay"].Protocol != protocolAnthropic || labels["Anthropic Relay"].ModelCount != 1 {
		t.Fatalf("unexpected Anthropic Relay card: %+v", labels["Anthropic Relay"])
	}

	// Re-importing already added IDs reports skipped, not failed.
	secondBatch, err := rt.ImportLocalProviders([]string{scan.Candidates[0].ID})
	if err != nil {
		t.Fatalf("second ImportLocalProviders: %v", err)
	}
	if secondBatch.Skipped != 1 || secondBatch.Imported != 0 || secondBatch.Failed != 0 {
		t.Fatalf("expected skipped on duplicate re-import, got %+v", secondBatch)
	}
}

func TestScanLocalProviders_CCSwitchLegacyJSONFallback(t *testing.T) {
	tmp := t.TempDir()
	jsonPath := filepath.Join(tmp, "config.json")
	legacyJSON := `{
		"claude": {
			"providers": {
				"one": {
					"id": "one",
					"name": "Legacy Claude Relay",
					"settingsConfig": {
						"env": {
							"ANTHROPIC_BASE_URL": "https://legacy.example.com",
							"ANTHROPIC_API_KEY": "sk-legacy-1234567890"
						}
					}
				}
			}
		}
	}`
	if err := os.WriteFile(jsonPath, []byte(legacyJSON), 0o600); err != nil {
		t.Fatalf("write legacy json: %v", err)
	}

	rt := newTestRuntimeWithCatalog(t, nil)
	rt.localImportPaths = func() localImportLocations {
		return localImportLocations{
			CCSwitchDB:   filepath.Join(tmp, "missing.db"),
			CCSwitchJSON: jsonPath,
		}
	}

	scan, err := rt.ScanLocalProviders()
	if err != nil {
		t.Fatalf("ScanLocalProviders: %v", err)
	}
	if len(scan.Candidates) != 1 || scan.Candidates[0].Name != "Legacy Claude Relay" || scan.Candidates[0].Origin != importOriginCCSwitch {
		t.Fatalf("unexpected legacy scan result: %+v", scan)
	}
}
