package desktop

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func makeTestJWT(t *testing.T, claims map[string]any) string {
	t.Helper()
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"RS256","typ":"JWT"}`))
	raw, err := json.Marshal(claims)
	if err != nil {
		t.Fatal(err)
	}
	payload := base64.RawURLEncoding.EncodeToString(raw)
	return header + "." + payload + ".signature"
}

func TestScanLocalSubscriptionsMissingFile(t *testing.T) {
	root := t.TempDir()
	rt := &Runtime{
		paths:     Paths{Root: root, Auth: filepath.Join(root, "auths")},
		magpieDir: filepath.Join(root, "missing-magpie"),
	}
	if err := os.MkdirAll(rt.paths.Auth, 0o700); err != nil {
		t.Fatal(err)
	}

	res, err := rt.ScanLocalSubscriptions()
	if err != nil {
		t.Fatalf("ScanLocalSubscriptions: %v", err)
	}
	if res.Found {
		t.Fatalf("expected Found=false when logins.json is absent")
	}
	if len(res.Candidates) != 0 {
		t.Fatalf("expected 0 candidates, got %d", len(res.Candidates))
	}
}

func TestScanAndImportLocalSubscriptions(t *testing.T) {
	root := t.TempDir()
	authDir := filepath.Join(root, "auths")
	magpieDir := filepath.Join(root, "magpie")
	if err := os.MkdirAll(authDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(magpieDir, 0o700); err != nil {
		t.Fatal(err)
	}

	// Sentinel config.yaml and sources.json that must remain untouched.
	configPath := filepath.Join(root, "config.yaml")
	sourcesPath := filepath.Join(root, "sources.json")
	if err := os.WriteFile(configPath, []byte("port: 8317\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sourcesPath, []byte(`{"version":1,"sources":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}

	// Pre-existing codex account that must be detected as alreadyAdded and never overwritten.
	existingPath := filepath.Join(authDir, "codex-existing.json")
	existingContent := `{"type":"codex","email":"existing@example.com","account_id":"acct-existing","access_token":"keep-old-token","refresh_token":"keep-old-refresh"}`
	if err := os.WriteFile(existingPath, []byte(existingContent), 0o600); err != nil {
		t.Fatal(err)
	}

	expUnix := time.Date(2027, 1, 15, 12, 0, 0, 0, time.UTC).Unix()
	codexIDToken := makeTestJWT(t, map[string]any{
		"email": "alice@example.com",
		"exp":   expUnix,
		"https://api.openai.com/auth": map[string]any{
			"chatgpt_account_id": "acct-alice-123",
			"chatgpt_plan_type":  "plus",
		},
	})
	codexAccessToken := makeTestJWT(t, map[string]any{
		"exp": expUnix,
	})
	existingIDToken := makeTestJWT(t, map[string]any{
		"email": "existing@example.com",
		"exp":   expUnix,
		"https://api.openai.com/auth": map[string]any{
			"chatgpt_account_id": "acct-existing",
			"chatgpt_plan_type":  "pro",
		},
	})
	grokAccessToken := makeTestJWT(t, map[string]any{
		"iss":   "https://auth.x.ai",
		"sub":   "xai-sub-999",
		"email": "grok@example.com",
		"exp":   expUnix,
	})
	badIssuerGrokToken := makeTestJWT(t, map[string]any{
		"iss": "https://evil.example.com",
		"sub": "xai-sub-evil",
	})

	logins := []map[string]any{
		{
			"id":    "m1",
			"agent": "codex",
			"user":  "alice@example.com",
			"plan":  "plus",
			"seen":  "2026-12-28T00:00:00Z",
			"auth": map[string]any{
				"auth_mode":    "chatgpt",
				"last_refresh": "2026-12-28T01:00:00Z",
				"tokens": map[string]any{
					"id_token":      codexIDToken,
					"access_token":  codexAccessToken,
					"refresh_token": "secret-codex-refresh-alice",
					"account_id":    "acct-alice-123",
				},
			},
		},
		{
			"id":    "m2",
			"agent": "codex",
			"user":  "existing@example.com",
			"plan":  "pro",
			"auth": map[string]any{
				"auth_mode": "chatgpt",
				"tokens": map[string]any{
					"id_token":      existingIDToken,
					"access_token":  "secret-codex-access-existing",
					"refresh_token": "secret-codex-refresh-existing",
					"account_id":    "acct-existing",
				},
			},
		},
		{
			// Missing refresh token -> must be skipped.
			"id":    "m3",
			"agent": "codex",
			"user":  "norefresh@example.com",
			"auth": map[string]any{
				"tokens": map[string]any{
					"access_token": "only-access",
				},
			},
		},
		{
			"id":    "m4",
			"agent": "plugin:grok",
			"user":  "grok@example.com",
			"home":  "grok",
			"seen":  "2026-12-28T02:00:00Z",
		},
		{
			"id":    "m5",
			"agent": "plugin:grok",
			"user":  "bad@example.com",
			"home":  "grok#bad",
		},
		{
			// Unsupported plugin -> must be skipped.
			"id":    "m6",
			"agent": "plugin:raccoon",
			"user":  "raccoon@example.com",
			"home":  "raccoon",
		},
	}
	pluginAuth := map[string]any{
		"grok": map[string]any{
			"type":      "oauth",
			"access":    grokAccessToken,
			"refresh":   "secret-grok-refresh-999",
			"expires":   expUnix * 1000,
			"accountId": "xai-sub-999",
		},
		"grok#bad": map[string]any{
			"type":    "oauth",
			"access":  badIssuerGrokToken,
			"refresh": "secret-bad-refresh",
		},
		"raccoon": map[string]any{
			"type":    "oauth",
			"access":  "raccoon-access",
			"refresh": "raccoon-refresh",
		},
	}

	writeJSONFixture(t, filepath.Join(magpieDir, "logins.json"), logins)
	writeJSONFixture(t, filepath.Join(magpieDir, "plugin-auth.json"), pluginAuth)

	rt := &Runtime{
		paths:     Paths{Root: root, Config: configPath, Auth: authDir},
		magpieDir: magpieDir,
	}

	scan1, err := rt.ScanLocalSubscriptions()
	if err != nil {
		t.Fatalf("ScanLocalSubscriptions: %v", err)
	}
	if !scan1.Found {
		t.Fatalf("expected Found=true")
	}
	if len(scan1.Candidates) != 3 {
		t.Fatalf("expected 3 candidates (alice codex, existing codex, grok), got %d: %+v", len(scan1.Candidates), scan1.Candidates)
	}

	// Verify zero secrets leak into serialized scan DTOs.
	wireBytes, err := json.Marshal(scan1)
	if err != nil {
		t.Fatal(err)
	}
	wire := string(wireBytes)
	for _, secret := range []string{
		"secret-codex-refresh-alice",
		"secret-codex-refresh-existing",
		"secret-grok-refresh-999",
		codexAccessToken,
		codexIDToken,
		grokAccessToken,
	} {
		if strings.Contains(wire, secret) {
			t.Fatalf("scan DTO leaked secret %q", secret)
		}
	}

	// Verify deterministic IDs across rescans.
	scan2, err := rt.ScanLocalSubscriptions()
	if err != nil {
		t.Fatalf("second scan: %v", err)
	}
	for i := range scan1.Candidates {
		if scan1.Candidates[i].ID != scan2.Candidates[i].ID {
			t.Fatalf("non-deterministic candidate ID at %d: %q vs %q", i, scan1.Candidates[i].ID, scan2.Candidates[i].ID)
		}
	}

	var aliceID, existingID, grokID string
	for _, c := range scan1.Candidates {
		switch c.Label {
		case "alice@example.com":
			aliceID = c.ID
			if c.ServiceID != "codex" || c.Provider != "codex" || c.Plan != "Plus" || c.AlreadyAdded {
				t.Fatalf("unexpected alice candidate: %+v", c)
			}
		case "existing@example.com":
			existingID = c.ID
			if !c.AlreadyAdded || c.Plan != "Pro 20x" {
				t.Fatalf("unexpected existing candidate: %+v", c)
			}
		case "grok@example.com":
			grokID = c.ID
			if c.ServiceID != "grok" || c.Provider != "xai" || c.AlreadyAdded {
				t.Fatalf("unexpected grok candidate: %+v", c)
			}
		default:
			t.Fatalf("unexpected candidate: %+v", c)
		}
	}

	// Import all three (existing must be skipped and untouched).
	res, err := rt.ImportLocalSubscriptions([]string{aliceID, existingID, grokID})
	if err != nil {
		t.Fatalf("ImportLocalSubscriptions: %v", err)
	}
	if len(res.Imported) != 2 {
		t.Fatalf("expected 2 imported accounts, got %d: %+v", len(res.Imported), res.Imported)
	}
	if len(res.Skipped) != 1 || res.Skipped[0] != existingID {
		t.Fatalf("expected existing account to be skipped, got %+v", res.Skipped)
	}

	// Verify existing file was not overwritten.
	afterExisting, err := os.ReadFile(existingPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(afterExisting) != existingContent {
		t.Fatalf("existing auth file was modified: %s", string(afterExisting))
	}

	// Verify config.yaml and sources.json were not touched.
	if got, _ := os.ReadFile(configPath); string(got) != "port: 8317\n" {
		t.Fatalf("config.yaml was modified")
	}
	if got, _ := os.ReadFile(sourcesPath); string(got) != `{"version":1,"sources":[]}` {
		t.Fatalf("sources.json was modified")
	}

	// Verify imported files are valid CLIProxyAPI auth records visible to SubscriptionAccounts.
	grouped, err := rt.SubscriptionAccounts()
	if err != nil {
		t.Fatalf("SubscriptionAccounts: %v", err)
	}
	if len(grouped["codex"]) != 2 {
		t.Fatalf("expected 2 codex accounts after import, got %d: %+v", len(grouped["codex"]), grouped["codex"])
	}
	if len(grouped["grok"]) != 1 {
		t.Fatalf("expected 1 grok account after import, got %d: %+v", len(grouped["grok"]), grouped["grok"])
	}

	// Re-importing the same IDs must skip all of them.
	res2, err := rt.ImportLocalSubscriptions([]string{aliceID, grokID})
	if err != nil {
		t.Fatalf("second ImportLocalSubscriptions: %v", err)
	}
	if len(res2.Imported) != 0 || len(res2.Skipped) != 2 {
		t.Fatalf("expected 0 imported and 2 skipped on repeat import, got %+v", res2)
	}

	// Importing an unknown ID must fail cleanly.
	if _, err := rt.ImportLocalSubscriptions([]string{"nonexistent-id"}); err == nil {
		t.Fatalf("expected error for unknown candidate ID")
	}
}

func writeJSONFixture(t *testing.T, path string, value any) {
	t.Helper()
	raw, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
}
