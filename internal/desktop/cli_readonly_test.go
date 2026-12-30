package desktop

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"
)

func TestReadConfigQuietMatchesSDKValidation(t *testing.T) {
	dir := t.TempDir()
	paths := ResolveDir(dir)

	const wantKey = "sk-valid-key-123456"
	valid := "host: \"127.0.0.1\"\nport: 8317\nauth-dir: \"" + filepath.ToSlash(paths.Auth) + "\"\napi-keys:\n  - \"" + wantKey + "\"\n---\nextra: ignored\n"
	if err := os.WriteFile(paths.Config, []byte(valid), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := ReadConfigQuiet(paths.Config)
	if err != nil {
		t.Fatalf("ReadConfigQuiet valid failed: %v", err)
	}
	if cfg.Port != 8317 || len(cfg.APIKeys) != 1 || cfg.APIKeys[0] != wantKey {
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

	// YAML type mismatch MUST NOT leak raw scalar secret in error detail.
	scalarSecretYAML := "host: \"127.0.0.1\"\nport: 8317\napi-keys: 'myKey98765'\n"
	_, err = ParseConfigBytesQuiet([]byte(scalarSecretYAML))
	if err == nil {
		t.Fatal("expected scalar api-keys to fail")
	}
	appErr := ClassifyError(err)
	if strings.Contains(appErr.Detail, "myKey98765") || strings.Contains(err.Error(), "myKey98765") {
		t.Fatalf("YAML unmarshal error leaked raw scalar secret: err=%q detail=%q", err.Error(), appErr.Detail)
	}

	// Duplicate mapping keys in trailing document, cross-doc alias, and aliased float credential weight must fail;
	// non-credential payload parameter named `weight` must remain allowed.
	dupTrailing := "host: \"127.0.0.1\"\nport: 8317\napi-keys:\n  - \"sk-valid\"\n---\nextra: 1\nextra: 2\n"
	if _, err := ParseConfigBytesQuiet([]byte(dupTrailing)); err == nil {
		t.Fatal("expected duplicate mapping keys in trailing YAML doc to fail")
	}
	crossDocAlias := "host: &h \"127.0.0.1\"\nport: 8317\napi-keys:\n  - \"sk-valid\"\n---\nx: *h\n"
	if _, err := ParseConfigBytesQuiet([]byte(crossDocAlias)); err == nil {
		t.Fatal("expected cross-document YAML alias to fail")
	}
	floatWeight := "host: \"127.0.0.1\"\nport: 8317\napi-keys:\n  - \"sk-valid\"\ncodex-api-key:\n  - api-key: \"k1\"\n    weight: 1.5\n"
	if _, err := ParseConfigBytesQuiet([]byte(floatWeight)); err == nil {
		t.Fatal("expected float weight: 1.5 to fail")
	}
	nullWeight := "host: \"127.0.0.1\"\nport: 8317\napi-keys:\n  - \"sk-valid\"\ncodex-api-key:\n  - api-key: \"k1\"\n    weight: null\n"
	if _, err := ParseConfigBytesQuiet([]byte(nullWeight)); err == nil {
		t.Fatal("expected null weight: null to fail")
	}
	aliasedFloatWeight := "x-float: &fw 1.5\nhost: \"127.0.0.1\"\nport: 8317\napi-keys:\n  - \"sk-valid\"\ncodex-api-key:\n  - api-key: \"k1\"\n    weight: *fw\n"
	if _, err := ParseConfigBytesQuiet([]byte(aliasedFloatWeight)); err == nil {
		t.Fatal("expected aliased float credential weight to fail")
	}
	headerWeight := "host: \"127.0.0.1\"\nport: 8317\napi-keys:\n  - \"sk-valid\"\ncodex-api-key:\n  - api-key: \"k1\"\n    headers:\n      weight: \"1\"\n"
	if _, err := ParseConfigBytesQuiet([]byte(headerWeight)); err != nil {
		t.Fatalf("expected nested headers.weight string to pass, got %v", err)
	}
	openaiHeaderWeight := "host: \"127.0.0.1\"\nport: 8317\napi-keys:\n  - \"sk-valid\"\nopenai-compatibility:\n  - name: p1\n    base-url: https://example.com/v1\n    headers:\n      weight: \"1\"\n    api-key-entries:\n      - api-key: \"k1\"\n        weight: 2\n"
	if _, err := ParseConfigBytesQuiet([]byte(openaiHeaderWeight)); err != nil {
		t.Fatalf("expected openai-compatibility headers.weight + integer api-key-entries weight to pass, got %v", err)
	}
	openaiNullWeight := "host: \"127.0.0.1\"\nport: 8317\napi-keys:\n  - \"sk-valid\"\nopenai-compatibility:\n  - name: p1\n    base-url: https://example.com/v1\n    api-key-entries:\n      - api-key: \"k1\"\n        weight: null\n"
	if _, err := ParseConfigBytesQuiet([]byte(openaiNullWeight)); err == nil {
		t.Fatal("expected openai-compatibility api-key-entries weight: null to fail")
	}
	// v8 api-keys mapping: headers.weight passes, direct/keys weight null or float fails.
	for _, tc := range []struct {
		name    string
		raw     string
		wantErr bool
	}{
		{"v8 headers weight ok", "api-keys:\n  codex:\n    - api-key: \"k1\"\n      headers:\n        weight: \"1\"\n      keys:\n        - api-key: \"k2\"\n          weight: 3\n", false},
		{"v8 group null weight", "api-keys:\n  codex:\n    - api-key: \"k1\"\n      weight: null\n", true},
		{"v8 keys float weight", "api-keys:\n  codex:\n    - keys:\n        - api-key: \"k2\"\n          weight: 1.5\n", true},
	} {
		var n yaml.Node
		if err := yaml.Unmarshal([]byte(tc.raw), &n); err != nil {
			t.Fatalf("%s unmarshal: %v", tc.name, err)
		}
		err := validateRawWeightNodes(n.Content[0])
		if tc.wantErr && err == nil {
			t.Fatalf("%s expected error, got nil", tc.name)
		}
		if !tc.wantErr && err != nil {
			t.Fatalf("%s unexpected error: %v", tc.name, err)
		}
	}
	payloadWeight := "host: \"127.0.0.1\"\nport: 8317\napi-keys:\n  - \"sk-valid\"\npayload:\n  default:\n    - models:\n        - name: \"*\"\n      params:\n        weight: 1.5\n"
	if _, err := ParseConfigBytesQuiet([]byte(payloadWeight)); err != nil {
		t.Fatalf("expected non-credential payload param named weight to pass, got %v", err)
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
			name:     "valid bracketed ipv6 host",
			yaml:     "host: \"[::1]\"\nport: 8317\nauth-dir: \"" + filepath.ToSlash(paths.Auth) + "\"\napi-keys:\n  - \"sk-key-1\"\n",
			wantCode: "",
		},
		{
			name:     "bare ipv6 host rejected for SDK bind parity",
			yaml:     "host: \"::1\"\nport: 8317\nauth-dir: \"" + filepath.ToSlash(paths.Auth) + "\"\napi-keys:\n  - \"sk-key-1\"\n",
			wantCode: ErrCodeInvalidListenHost,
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

func TestFindBinaryOfflineNeverExecutesLoginShell(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "shell-executed")
	fakeShell := filepath.Join(t.TempDir(), "fake-shell.sh")
	if err := os.WriteFile(fakeShell, []byte("#!/bin/sh\necho ran > "+marker+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SHELL", fakeShell)
	t.Setenv("PATH", t.TempDir())

	if p, ok := FindBinaryOffline("definitely-nonexistent-agent-xyz-999"); ok || p != "" {
		t.Fatalf("expected not found, got (%q, %v)", p, ok)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("FindBinaryOffline invoked login shell! marker err=%v", err)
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

	// Corrupt JSON and out-of-range/null checkIntervalHours must fail.
	if err := os.WriteFile(filepath.Join(dir, "app.json"), []byte("{bad"), 0o600); err != nil {
		t.Fatal(err)
	}
	if present, _, err := ValidateAppPrefsFile(dir); err == nil || !present {
		t.Fatalf("corrupt app.json should fail: present=%v err=%v", present, err)
	}
	for _, badInterval := range []string{`{"checkIntervalHours":0}`, `{"checkIntervalHours":999}`, `{"checkIntervalHours":null}`} {
		if err := os.WriteFile(filepath.Join(dir, "app.json"), []byte(badInterval), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, _, err := ValidateAppPrefsFile(dir); err == nil || ClassifyError(err).Code != ErrCodeInvalidCheckInterval {
			t.Fatalf("bad interval %s expected %s, got %v", badInterval, ErrCodeInvalidCheckInterval, err)
		}
	}

	// Invalid client_keys.json (missing keys map or non-SHA-256 key) must fail.
	if err := os.WriteFile(filepath.Join(dir, "client_keys.json"), []byte(`{"wrong":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if present, _, err := ValidateClientKeysFile(dir); err == nil || !present {
		t.Fatalf("invalid client_keys.json without keys map should fail: present=%v err=%v", present, err)
	}
	if err := os.WriteFile(filepath.Join(dir, "client_keys.json"), []byte(`{"keys":{"not-a-sha256":{"label":"work"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if present, _, err := ValidateClientKeysFile(dir); err == nil || !present {
		t.Fatalf("client_keys.json with non-64-hex key should fail: present=%v err=%v", present, err)
	}

	// Valid files pass.
	if err := os.WriteFile(filepath.Join(dir, "app.json"), []byte(`{"language":"en"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if present, prefs, err := ValidateAppPrefsFile(dir); err != nil || !present || prefs.Language != "en" {
		t.Fatalf("valid app.json = (%v, %+v, %v)", present, prefs, err)
	}
	sum := sha256.Sum256([]byte("sk-valid-key"))
	validHash := hex.EncodeToString(sum[:])
	if err := os.WriteFile(filepath.Join(dir, "client_keys.json"), []byte(`{"keys":{"`+validHash+`":{"label":"work"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if present, count, err := ValidateClientKeysFile(dir); err != nil || !present || count != 1 {
		t.Fatalf("valid client_keys.json = (%v, %d, %v)", present, count, err)
	}
}

func TestInspectCLIInstallShadowedAndExecutable(t *testing.T) {
	home := t.TempDir()
	binDir := filepath.Join(home, ".local", "bin")
	shadowDir := filepath.Join(t.TempDir(), "shadow")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(shadowDir, 0o755); err != nil {
		t.Fatal(err)
	}
	binName := AppName()
	if runtime.GOOS == "windows" {
		binName += ".exe"
	}
	installedPath := filepath.Join(binDir, binName)
	shadowPath := filepath.Join(shadowDir, binName)
	if err := os.WriteFile(installedPath, []byte("installed"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(shadowPath, []byte("shadow"), 0o755); err != nil {
		t.Fatal(err)
	}

	// Shadowed earlier on PATH.
	t.Setenv("PATH", shadowDir+string(os.PathListSeparator)+binDir)
	snap := InspectCLIInstall(home)
	if !snap.Installed || !snap.Shadowed || !snap.InPATH {
		t.Fatalf("expected shadowed install snap, got %+v", snap)
	}

	// Non-shadowed when binDir is first on PATH.
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+shadowDir)
	snap = InspectCLIInstall(home)
	if !snap.Installed || snap.Shadowed || !snap.InPATH {
		t.Fatalf("expected clean install snap, got %+v", snap)
	}
}
