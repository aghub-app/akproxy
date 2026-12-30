package desktop

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestReadConfigQuietMatchesSDKValidation(t *testing.T) {
	dir := t.TempDir()
	paths := ResolveDir(dir)

	valid := "host: \"127.0.0.1\"\nport: 8317\nauth-dir: \"" + filepath.ToSlash(paths.Auth) + "\"\napi-keys:\n  - \"sk-valid-key-123456\"\n---\nextra: ignored\n"
	if err := os.WriteFile(paths.Config, []byte(valid), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := ReadConfigQuiet(paths.Config)
	if err != nil {
		t.Fatalf("ReadConfigQuiet valid failed: %v", err)
	}
	if cfg.Port != 8317 || len(cfg.APIKeys) != 1 || cfg.APIKeys[0] != "sk-valid-key-123456" {
		t.Fatalf("unexpected cfg: port=%d keys=%v", cfg.Port, cfg.APIKeys)
	}

	// Semantically invalid trusted-proxies must fail.
	bad := "host: \"127.0.0.1\"\nport: 8317\ntrusted-proxies:\n  - \"not-a-cidr\"\napi-keys:\n  - \"sk-valid\"\n"
	if err := os.WriteFile(paths.Config, []byte(bad), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadConfigQuiet(paths.Config); err == nil {
		t.Fatal("expected ReadConfigQuiet to reject invalid trusted-proxies")
	}

	// Over-72-byte remote-management.secret-key MUST fail even if prefixed with "$2".
	fakeLongBcrypt := "$2a$10$" + strings.Repeat("a", 70)
	badSecret := "host: \"127.0.0.1\"\nport: 8317\nremote-management:\n  secret-key: \"" + fakeLongBcrypt + "\"\napi-keys:\n  - \"sk-valid\"\n"
	if _, err := ParseConfigBytesQuiet([]byte(badSecret)); err == nil {
		t.Fatal("expected ParseConfigBytesQuiet to reject >72-byte secret-key starting with $2")
	}

	// Valid 60-char bcrypt hash passes.
	validBcrypt := "$2a$10$" + strings.Repeat("a", 53)
	goodSecret := "host: \"127.0.0.1\"\nport: 8317\nremote-management:\n  secret-key: \"" + validBcrypt + "\"\napi-keys:\n  - \"sk-valid\"\n"
	if _, err := ParseConfigBytesQuiet([]byte(goodSecret)); err != nil {
		t.Fatalf("expected valid 60-char bcrypt secret-key to pass, got %v", err)
	}
}

func TestValidateSavedConfigInvariants(t *testing.T) {
	dir := t.TempDir()
	paths := ResolveDir(dir)

	cases := []struct {
		name     string
		yaml     string
		wantCode ErrorCode
	}{
		{
			name:     "valid ipv6 bare host",
			yaml:     "host: \"::1\"\nport: 8317\nauth-dir: \"" + filepath.ToSlash(paths.Auth) + "\"\napi-keys:\n  - \"sk-key-1\"\n",
			wantCode: "",
		},
		{
			name:     "missing auth-dir",
			yaml:     "host: \"127.0.0.1\"\nport: 8317\napi-keys:\n  - \"sk-key-1\"\n",
			wantCode: ErrCodeInvalidAuthDir,
		},
		{
			name:     "duplicate client keys",
			yaml:     "host: \"127.0.0.1\"\nport: 8317\nauth-dir: \"" + filepath.ToSlash(paths.Auth) + "\"\napi-keys:\n  - \"sk-dup\"\n  - \"sk-dup\"\n",
			wantCode: ErrCodeDuplicateClientKey,
		},
		{
			name:     "zero client keys",
			yaml:     "host: \"127.0.0.1\"\nport: 8317\nauth-dir: \"" + filepath.ToSlash(paths.Auth) + "\"\napi-keys: []\n",
			wantCode: ErrCodeNoClientKeys,
		},
		{
			name:     "malformed scheme in host",
			yaml:     "host: \"http://127.0.0.1\"\nport: 8317\nauth-dir: \"" + filepath.ToSlash(paths.Auth) + "\"\napi-keys:\n  - \"sk-key-1\"\n",
			wantCode: ErrCodeInvalidListenHost,
		},
		{
			name:     "userinfo in host",
			yaml:     "host: \"user@127.0.0.1\"\nport: 8317\nauth-dir: \"" + filepath.ToSlash(paths.Auth) + "\"\napi-keys:\n  - \"sk-key-1\"\n",
			wantCode: ErrCodeInvalidListenHost,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := ParseConfigBytesQuiet([]byte(tc.yaml))
			if err != nil {
				t.Fatalf("ParseConfigBytesQuiet: %v", err)
			}
			gotErr := ValidateSavedConfig(cfg, paths.Auth)
			if tc.wantCode == "" {
				if gotErr != nil {
					t.Fatalf("expected valid config, got %v", gotErr)
				}
				return
			}
			appErr := ClassifyError(gotErr)
			if appErr == nil || appErr.Code != tc.wantCode {
				t.Fatalf("expected code %s, got %v", tc.wantCode, gotErr)
			}
		})
	}
}

func TestReadSourcesAndAccountsSnapshotZeroWrites(t *testing.T) {
	// 1. Uninitialized directory must perform zero writes and report empty snapshots.
	emptyDir := t.TempDir()
	emptyPaths := ResolveDir(emptyDir)

	sourcesSnap, err := ReadSourcesSnapshot(emptyPaths)
	if err != nil || sourcesSnap.Present || sourcesSnap.TotalCount != 0 {
		t.Fatalf("empty ReadSourcesSnapshot = (%+v, %v)", sourcesSnap, err)
	}
	accountsSnap, err := ReadAccountsSnapshot(emptyPaths)
	if err != nil || accountsSnap.AuthDirExists || accountsSnap.OAuthCount != 0 {
		t.Fatalf("empty ReadAccountsSnapshot = (%+v, %v)", accountsSnap, err)
	}
	if entries, err := os.ReadDir(emptyDir); err != nil || len(entries) != 0 {
		t.Fatalf("read-only snapshots mutated empty dir: %v (err=%v)", entries, err)
	}

	// 2. Legacy v1 sources.json must decode cleanly with zero writes.
	dir := t.TempDir()
	paths := ResolveDir(dir)
	cfg := "host: \"127.0.0.1\"\nport: 8317\napi-keys:\n  - \"sk-client-12345678\"\n" +
		"openai-compatibility:\n" +
		"  - name: akproxy-custom-1\n" +
		"    base-url: https://custom.example/v1\n" +
		"    api-key-entries: [{api-key: upstream-custom-key}]\n" +
		"    models: [{name: m1, alias: m1}]\n" +
		"  - name: akproxy-plan-1\n" +
		"    base-url: https://plan.example/v1\n" +
		"    api-key-entries: [{api-key: upstream-plan-key}]\n" +
		"    models: [{name: p1, alias: p1}]\n"
	if err := os.WriteFile(paths.Config, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	legacyV1 := `{"version":1,"sources":[{"id":"c1","page":"custom","apiKey":"upstream-custom-key","label":"Custom","bindings":{"openaiNames":["akproxy-custom-1"]}},{"id":"p1","page":"opencode-go","apiKey":"upstream-plan-key","label":"Plan","bindings":{"openaiNames":["akproxy-plan-1"]}}]}`
	sourcesPath := filepath.Join(dir, "sources.json")
	if err := os.WriteFile(sourcesPath, []byte(legacyV1), 0o600); err != nil {
		t.Fatal(err)
	}
	past := time.Now().Add(-2 * time.Hour).Truncate(time.Second)
	if err := os.Chtimes(sourcesPath, past, past); err != nil {
		t.Fatal(err)
	}
	beforeInfo, err := os.Stat(sourcesPath)
	if err != nil {
		t.Fatal(err)
	}

	snap, err := ReadSourcesSnapshot(paths)
	if err != nil {
		t.Fatalf("ReadSourcesSnapshot legacy v1 failed: %v", err)
	}
	if !snap.Present || !snap.LegacyV1 || snap.RawVersion != 1 || snap.CustomCount != 1 || snap.KeyPlanCount != 1 || snap.TotalCount != 2 {
		t.Fatalf("unexpected legacy v1 snap: %+v", snap)
	}
	afterRaw, err := os.ReadFile(sourcesPath)
	if err != nil || string(afterRaw) != legacyV1 {
		t.Fatalf("legacy v1 sources.json was mutated! got=%s err=%v", afterRaw, err)
	}
	afterInfo, err := os.Stat(sourcesPath)
	if err != nil || !afterInfo.ModTime().Equal(beforeInfo.ModTime()) {
		t.Fatalf("legacy v1 mtime changed: before=%v after=%v", beforeInfo.ModTime(), afterInfo.ModTime())
	}
}

func TestInspectOutboundProxyRedactsCredentials(t *testing.T) {
	// Custom valid proxy with user:pass must redact credentials completely.
	snap := InspectOutboundProxy("socks5h://alice:s3cr3tpass@127.0.0.1:7890", false)
	if snap.Mode != "custom" || !snap.Valid || !snap.LoopbackBypass || snap.Direct {
		t.Fatalf("custom valid snap = %+v", snap)
	}
	if strings.Contains(snap.ConfiguredURL, "alice") || strings.Contains(snap.ConfiguredURL, "s3cr3tpass") {
		t.Fatalf("credentials leaked in ConfiguredURL: %q", snap.ConfiguredURL)
	}
	if snap.ConfiguredURL != "socks5h://[REDACTED]@127.0.0.1:7890" {
		t.Fatalf("ConfiguredURL = %q", snap.ConfiguredURL)
	}

	// Custom invalid proxy with credentials must NOT echo URL.
	badSnap := InspectOutboundProxy("ftp://bob:topsecret@bad.proxy:9999", false)
	if badSnap.Mode != "custom" || badSnap.Valid || badSnap.ConfiguredURL != "" || badSnap.EffectiveHTTPS != "" {
		t.Fatalf("invalid custom snap = %+v", badSnap)
	}

	// System mode reads env and redacts userinfo.
	t.Setenv("HTTPS_PROXY", "http://carol:pw123@proxy.example:8080")
	t.Setenv("HTTP_PROXY", "")
	t.Setenv("ALL_PROXY", "")
	t.Setenv("NO_PROXY", "")
	sysSnap := InspectOutboundProxy("", true)
	if sysSnap.Mode != "system" || !sysSnap.Valid || sysSnap.Direct {
		t.Fatalf("system env snap = %+v", sysSnap)
	}
	if strings.Contains(sysSnap.EffectiveHTTPS, "carol") || strings.Contains(sysSnap.EffectiveHTTPS, "pw123") {
		t.Fatalf("system proxy leaked credentials: %q", sysSnap.EffectiveHTTPS)
	}
	if sysSnap.EffectiveHTTPS != "http://[REDACTED]@proxy.example:8080" {
		t.Fatalf("EffectiveHTTPS = %q", sysSnap.EffectiveHTTPS)
	}
}

func TestValidateAppPrefsAndClientKeysFiles(t *testing.T) {
	dir := t.TempDir()

	// Missing files are valid and optional.
	present, _, err := ValidateAppPrefsFile(dir)
	if err != nil || present {
		t.Fatalf("missing app.json = (%v, %v)", present, err)
	}
	present, _, err = ValidateClientKeysFile(dir)
	if err != nil || present {
		t.Fatalf("missing client_keys.json = (%v, %v)", present, err)
	}

	// Corrupt JSON must fail.
	if err := os.WriteFile(filepath.Join(dir, "app.json"), []byte("{bad"), 0o600); err != nil {
		t.Fatal(err)
	}
	if present, _, err := ValidateAppPrefsFile(dir); err == nil || !present {
		t.Fatalf("corrupt app.json should fail: present=%v err=%v", present, err)
	}

	if err := os.WriteFile(filepath.Join(dir, "client_keys.json"), []byte(`{"wrong":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if present, _, err := ValidateClientKeysFile(dir); err == nil || !present {
		t.Fatalf("invalid client_keys.json without keys map should fail: present=%v err=%v", present, err)
	}

	// Valid files pass.
	if err := os.WriteFile(filepath.Join(dir, "app.json"), []byte(`{"language":"en"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if present, prefs, err := ValidateAppPrefsFile(dir); err != nil || !present || prefs.Language != "en" {
		t.Fatalf("valid app.json = (%v, %+v, %v)", present, prefs, err)
	}
	if err := os.WriteFile(filepath.Join(dir, "client_keys.json"), []byte(`{"keys":{"abc":{"label":"work"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if present, count, err := ValidateClientKeysFile(dir); err != nil || !present || count != 1 {
		t.Fatalf("valid client_keys.json = (%v, %d, %v)", present, count, err)
	}
}
