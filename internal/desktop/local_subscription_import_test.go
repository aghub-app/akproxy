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
		t.Fatalf("expected Found=false when no local tools exist")
	}
	if len(res.Origins) != 0 {
		t.Fatalf("expected 0 origins, got %+v", res.Origins)
	}
	if len(res.Candidates) != 0 {
		t.Fatalf("expected 0 candidates, got %d", len(res.Candidates))
	}
}

func TestScanLocalSubscriptions_EmptyOrApiKeyOnlyToolsOmittedFromOrigins(t *testing.T) {
	root := t.TempDir()
	authDir := filepath.Join(root, "auths")
	magpieDir := filepath.Join(root, "magpie")
	if err := os.MkdirAll(authDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(magpieDir, 0o700); err != nil {
		t.Fatal(err)
	}

	// Magpie has only an unsupported plugin entry.
	writeJSONFixture(t, filepath.Join(magpieDir, "logins.json"), []map[string]any{
		{"id": "m1", "agent": "plugin:raccoon", "user": "raccoon@example.com"},
	})
	// Codex CLI has only an API key, no OAuth tokens.
	codexAuth := filepath.Join(root, "codex-auth.json")
	writeJSONFixture(t, codexAuth, map[string]any{
		"OPENAI_API_KEY": "sk-api-key-only",
	})

	rt := &Runtime{
		paths: Paths{Root: root, Auth: authDir},
		localSubImportPaths: func() localSubscriptionImportLocations {
			return localSubscriptionImportLocations{
				MagpieDir: magpieDir,
				CodexAuth: codexAuth,
			}
		},
	}

	res, err := rt.ScanLocalSubscriptions()
	if err != nil {
		t.Fatalf("ScanLocalSubscriptions: %v", err)
	}
	if res.Found || len(res.Origins) != 0 || len(res.Candidates) != 0 {
		t.Fatalf("expected empty scan when no valid OAuth subscriptions exist, got %+v", res)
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
	if len(scan1.Origins) != 1 || scan1.Origins[0] != (LocalImportOrigin{ID: importOriginMagpie, Label: "Magpie", Count: 3, ImportableCount: 2}) {
		t.Fatalf("unexpected origins: %+v", scan1.Origins)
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
		if c.Source != importOriginMagpie || c.SourceLabel != "Magpie" {
			t.Fatalf("unexpected source metadata: %+v", c)
		}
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

func TestScanAndImportLocalSubscriptions_MultiSource(t *testing.T) {
	root := t.TempDir()
	authDir := filepath.Join(root, "auths")
	ccSwitchDir := filepath.Join(root, "cc-switch")
	if err := os.MkdirAll(authDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(ccSwitchDir, 0o700); err != nil {
		t.Fatal(err)
	}

	expUnix := time.Date(2027, 2, 1, 0, 0, 0, 0, time.UTC).Unix()

	// 1. CC-Switch: codex_oauth_auth.json + xai_oauth_auth.json + copilot_auth.json
	ccsCodexIDToken := makeTestJWT(t, map[string]any{
		"email": "ccs-codex@example.com",
		"exp":   expUnix,
		"https://api.openai.com/auth": map[string]any{
			"chatgpt_account_id": "ccs-acct-1",
			"chatgpt_plan_type":  "team",
		},
	})
	writeJSONFixture(t, filepath.Join(ccSwitchDir, "codex_oauth_auth.json"), map[string]any{
		"version":            2,
		"default_account_id": "local-1",
		"accounts": map[string]any{
			"local-1": map[string]any{
				"account_id":                "local-1",
				"chatgpt_account_id":        "ccs-acct-1",
				"email":                     "ccs-codex@example.com",
				"refresh_token":             "secret-ccs-codex-refresh",
				"id_token":                  ccsCodexIDToken,
				"authenticated_at":          1700000000,
				"token_updated_at_ms":       1700000000000,
				"access_token":              "secret-ccs-codex-access",
				"access_token_expires_at_ms": expUnix * 1000,
			},
		},
	})
	writeJSONFixture(t, filepath.Join(ccSwitchDir, "xai_oauth_auth.json"), map[string]any{
		"version":            1,
		"default_account_id": "xai-1",
		"accounts": map[string]any{
			"xai-1": map[string]any{
				"account_id":       "xai-ccs-sub-1",
				"login":            "ccs-grok@example.com",
				"refresh_token":    "secret-ccs-xai-refresh",
				"authenticated_at": 1700000000,
				"requires_reauth":  false,
			},
			"xai-reauth": map[string]any{
				"account_id":      "xai-ccs-sub-2",
				"login":           "expired@example.com",
				"refresh_token":   "secret-ccs-xai-skip",
				"requires_reauth": true,
			},
		},
	})
	writeJSONFixture(t, filepath.Join(ccSwitchDir, "copilot_auth.json"), map[string]any{
		"version":            3,
		"default_account_id": "12345",
		"accounts": map[string]any{
			"12345": map[string]any{
				"github_token":     "gho_secret_ccs_copilot_token",
				"authenticated_at": 1700000000,
				"github_domain":    "github.com",
				"user": map[string]any{
					"login": "octocat",
					"id":    12345,
				},
			},
			"99999": map[string]any{
				"github_token":  "gho_enterprise_skip",
				"github_domain": "ghe.corp.example.com",
				"user": map[string]any{
					"login": "corpuser",
					"id":    99999,
				},
			},
		},
	})

	// 2. Codex CLI ~/.codex/auth.json
	codexAuthPath := filepath.Join(root, "codex-auth.json")
	codexCLIIDToken := makeTestJWT(t, map[string]any{
		"email": "cli-codex@example.com",
		"exp":   expUnix,
		"https://api.openai.com/auth": map[string]any{
			"chatgpt_account_id": "cli-acct-1",
			"chatgpt_plan_type":  "plus",
		},
	})
	writeJSONFixture(t, codexAuthPath, map[string]any{
		"auth_mode":    "chatgpt",
		"last_refresh": "2026-12-28T00:00:00Z",
		"tokens": map[string]any{
			"id_token":      codexCLIIDToken,
			"access_token":  "secret-cli-codex-access",
			"refresh_token": "secret-cli-codex-refresh",
			"account_id":    "cli-acct-1",
		},
	})

	// 3. Claude Code ~/.claude/.credentials.json
	claudeCredsPath := filepath.Join(root, "claude-creds.json")
	writeJSONFixture(t, claudeCredsPath, map[string]any{
		"organizationUuid": "org-uuid-1234",
		"claudeAiOauth": map[string]any{
			"accessToken":      "secret-claude-code-access",
			"refreshToken":     "secret-claude-code-refresh",
			"expiresAt":        expUnix * 1000,
			"subscriptionType": "max",
			"rateLimitTier":    "default_claude_max_20x",
		},
	})

	// 4. OpenCode ~/.local/share/opencode/auth.json
	openCodeAuthPath := filepath.Join(root, "opencode-auth.json")
	ocGrokAccess := makeTestJWT(t, map[string]any{
		"iss":   "https://auth.x.ai",
		"sub":   "oc-xai-sub-1",
		"email": "oc-grok@example.com",
		"exp":   expUnix,
	})
	writeJSONFixture(t, openCodeAuthPath, map[string]any{
		"api-only": map[string]any{
			"type": "api",
			"key":  "sk-should-ignore",
		},
		"xai": map[string]any{
			"type":    "oauth",
			"access":  ocGrokAccess,
			"refresh": "secret-oc-xai-refresh",
			"expires": expUnix * 1000,
		},
	})

	rt := &Runtime{
		paths: Paths{Root: root, Auth: authDir},
		localSubImportPaths: func() localSubscriptionImportLocations {
			return localSubscriptionImportLocations{
				MagpieDir:    filepath.Join(root, "missing-magpie"),
				CCSwitchDir:  ccSwitchDir,
				CodexAuth:    codexAuthPath,
				ClaudeCreds:  claudeCredsPath,
				OpenCodeAuth: openCodeAuthPath,
			}
		},
	}

	scan, err := rt.ScanLocalSubscriptions()
	if err != nil {
		t.Fatalf("ScanLocalSubscriptions: %v", err)
	}
	if !scan.Found {
		t.Fatal("expected Found=true")
	}

	wantOrigins := []LocalImportOrigin{
		{ID: importOriginCCSwitch, Label: "CC-Switch", Count: 3, ImportableCount: 3},
		{ID: importOriginCodexCLI, Label: "Codex CLI", Count: 1, ImportableCount: 1},
		{ID: importOriginClaudeCode, Label: "Claude Code", Count: 1, ImportableCount: 1},
		{ID: importOriginOpenCode, Label: "OpenCode", Count: 1, ImportableCount: 1},
	}
	if len(scan.Origins) != len(wantOrigins) {
		t.Fatalf("expected %d origins, got %+v", len(wantOrigins), scan.Origins)
	}
	for i, want := range wantOrigins {
		if scan.Origins[i] != want {
			t.Fatalf("origin[%d] = %+v, want %+v", i, scan.Origins[i], want)
		}
	}

	// Ensure zero secrets leak into wire JSON.
	wire, err := json.Marshal(scan)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{
		"secret-ccs-codex-refresh",
		"secret-ccs-codex-access",
		"secret-ccs-xai-refresh",
		"gho_secret_ccs_copilot_token",
		"secret-cli-codex-access",
		"secret-cli-codex-refresh",
		"secret-claude-code-access",
		"secret-claude-code-refresh",
		"secret-oc-xai-refresh",
	} {
		if strings.Contains(string(wire), secret) {
			t.Fatalf("scan JSON leaked secret %q", secret)
		}
	}

	// Import all 6 candidates.
	allIDs := make([]string, 0, len(scan.Candidates))
	for _, c := range scan.Candidates {
		allIDs = append(allIDs, c.ID)
	}
	imported, err := rt.ImportLocalSubscriptions(allIDs)
	if err != nil {
		t.Fatalf("ImportLocalSubscriptions: %v", err)
	}
	if len(imported.Imported) != 6 || len(imported.Skipped) != 0 {
		t.Fatalf("expected 6 imported and 0 skipped, got %+v", imported)
	}

	// Verify SubscriptionAccounts recognizes all 4 services (codex, grok, copilot, claude).
	grouped, err := rt.SubscriptionAccounts()
	if err != nil {
		t.Fatalf("SubscriptionAccounts: %v", err)
	}
	if len(grouped["codex"]) != 2 {
		t.Fatalf("expected 2 codex accounts, got %+v", grouped["codex"])
	}
	if len(grouped["grok"]) != 2 {
		t.Fatalf("expected 2 grok accounts, got %+v", grouped["grok"])
	}
	if len(grouped["copilot"]) != 1 || grouped["copilot"][0].Label != "octocat" {
		t.Fatalf("expected 1 copilot account (octocat), got %+v", grouped["copilot"])
	}
	if len(grouped["claude"]) != 1 {
		t.Fatalf("expected 1 claude account, got %+v", grouped["claude"])
	}

	// Rescanning must mark all 6 as alreadyAdded and set ImportableCount=0 on all origins.
	rescan, err := rt.ScanLocalSubscriptions()
	if err != nil {
		t.Fatalf("rescan: %v", err)
	}
	for _, origin := range rescan.Origins {
		if origin.ImportableCount != 0 {
			t.Fatalf("expected ImportableCount=0 after full import for %+v", origin)
		}
	}
	for _, c := range rescan.Candidates {
		if !c.AlreadyAdded {
			t.Fatalf("expected AlreadyAdded=true after import for %+v", c)
		}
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
