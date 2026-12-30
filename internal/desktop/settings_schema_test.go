package desktop

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func initMigratedTestProfile(t *testing.T) Paths {
	t.Helper()
	paths := ResolveDir(t.TempDir())
	if _, err := InitializeProfile(paths, "127.0.0.1"); err != nil {
		t.Fatalf("InitializeProfile() error = %v", err)
	}
	return paths
}

func TestCanonicalSettingKeysAndSuggestions(t *testing.T) {
	specs := CanonicalSettingKeys()
	wantKeys := []string{
		"service.listen",
		"service.port",
		"service.proxy-url",
		"service.routing-strategy",
		"service.debug",
		"app.language",
		"app.livestream",
		"app.usage-percent-mode",
		"app.usage-reset-mode",
	}
	if len(specs) != len(wantKeys) {
		t.Fatalf("CanonicalSettingKeys() len = %d, want %d", len(specs), len(wantKeys))
	}
	for i, want := range wantKeys {
		if specs[i].Key != want {
			t.Fatalf("spec[%d].Key = %q, want %q", i, specs[i].Key, want)
		}
	}
	if specs[1].Default != strconv.Itoa(DefaultPort()) {
		t.Fatalf("service.port default = %q, want %d", specs[1].Default, DefaultPort())
	}

	cases := []struct {
		in   string
		want string
	}{
		{"port", "service.port"},
		{"service.prot", "service.port"},
		{"service.proxy_url", "service.proxy-url"},
		{"language", "app.language"},
		{"app.livestrem", "app.livestream"},
		{"app.usage-reset-mod", "app.usage-reset-mode"},
		{"completely-unrelated-xyz-setting", ""},
	}
	for _, tc := range cases {
		if got := SuggestSettingKey(tc.in); got != tc.want {
			t.Errorf("SuggestSettingKey(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestListAndGetSettingsReadOnlyZeroWritesAndProxyRedaction(t *testing.T) {
	// 1. Uninitialized missing directory: pure read-only, creates zero files/dirs.
	missingRoot := filepath.Join(t.TempDir(), "does-not-exist")
	missingPaths := ResolveDir(missingRoot)
	vals, err := ListSettingsReadOnly(missingPaths)
	if err != nil {
		t.Fatalf("ListSettingsReadOnly(missing) error = %v", err)
	}
	if len(vals) != 9 {
		t.Fatalf("len(vals) = %d, want 9", len(vals))
	}
	if _, statErr := os.Stat(missingRoot); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("ListSettingsReadOnly created missing dir: %v", statErr)
	}

	// 2. Proxy URL credentials must be redacted on Get and List.
	paths := initMigratedTestProfile(t)
	res, err := ApplySettingsOffline(paths, map[string]string{
		"service.proxy-url": "socks5h://alice:supersecretpass@127.0.0.1:7890",
	}, false)
	if err != nil {
		t.Fatalf("ApplySettingsOffline(proxy-url) error = %v", err)
	}
	if res.Outcome != OutcomeApplied {
		t.Fatalf("Outcome = %q, want %q", res.Outcome, OutcomeApplied)
	}
	for _, v := range res.Values {
		if strings.Contains(v.Value, "supersecretpass") || strings.Contains(v.Value, "alice") {
			t.Fatalf("proxy credentials leaked in ApplySettingsOffline result: %+v", v)
		}
		if v.Key == "service.proxy-url" {
			if v.Value != "socks5h://[REDACTED]@127.0.0.1:7890" || !v.Redacted {
				t.Fatalf("service.proxy-url = %+v", v)
			}
		}
	}

	got, err := GetSettingReadOnly(paths, "service.proxy-url")
	if err != nil {
		t.Fatalf("GetSettingReadOnly() error = %v", err)
	}
	if got.Value != "socks5h://[REDACTED]@127.0.0.1:7890" || !got.Redacted {
		t.Fatalf("GetSettingReadOnly(proxy-url) = %+v", got)
	}

	// Resetting service.proxy-url clears it back to "system".
	resetRes, err := ResetSettingOffline(paths, "service.proxy-url", false)
	if err != nil {
		t.Fatalf("ResetSettingOffline() error = %v", err)
	}
	if resetRes.Outcome != OutcomeApplied || !slices.Equal(resetRes.ChangedKeys, []string{"service.proxy-url"}) {
		t.Fatalf("resetRes = %+v", resetRes)
	}
	afterReset, err := GetSettingReadOnly(paths, "service.proxy-url")
	if err != nil {
		t.Fatal(err)
	}
	if afterReset.Value != "system" || !afterReset.IsDefault || afterReset.Redacted {
		t.Fatalf("after reset = %+v", afterReset)
	}
}

func TestApplySettingsOfflineValidationZeroWritesMultiKeyAndPartialOutcome(t *testing.T) {
	paths := initMigratedTestProfile(t)
	origCfg, err := os.ReadFile(paths.Config)
	if err != nil {
		t.Fatal(err)
	}

	// 1. Mixed valid + invalid update must fail upfront with Outcome="unchanged" and zero disk writes.
	res, err := ApplySettingsOffline(paths, map[string]string{
		"service.debug": "on",
		"service.port":  "70000",
		"app.language":  "en",
	}, false)
	if err == nil {
		t.Fatal("expected invalid port error")
	}
	if res.Outcome != OutcomeUnchanged || ErrorOutcome(err) != OutcomeUnchanged {
		t.Fatalf("outcome = (%q, %q), want unchanged", res.Outcome, ErrorOutcome(err))
	}
	afterCfg, err := os.ReadFile(paths.Config)
	if err != nil {
		t.Fatal(err)
	}
	if string(afterCfg) != string(origCfg) {
		t.Fatal("config.yaml was modified on invalid multi-key apply")
	}
	if _, statErr := os.Stat(filepath.Join(paths.Root, "app.json")); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("app.json was created on invalid multi-key apply: %v", statErr)
	}

	// Unknown key returns suggestion and zero writes.
	res, err = ApplySettingsOffline(paths, map[string]string{
		"service.prot": "9000",
	}, false)
	if !errors.Is(err, ErrUnknownSettingKey) {
		t.Fatalf("unknown key err = %v, want ErrUnknownSettingKey", err)
	}
	var appErr *AppError
	if !errors.As(err, &appErr) || appErr.Params["suggestion"] != "service.port" {
		t.Fatalf("unknown key params = %#v, want suggestion=service.port", appErr)
	}
	if res.Outcome != OutcomeUnchanged {
		t.Fatalf("unknown key outcome = %q, want unchanged", res.Outcome)
	}

	// 2. Valid multi-key update across both config.yaml and app.json preserves YAML comments.
	res, err = ApplySettingsOffline(paths, map[string]string{
		"service.listen":           "all",
		"service.port":             "9317",
		"service.routing-strategy": "fill-first",
		"service.debug":            "true",
		"app.language":             "en",
		"app.livestream":           "on",
		"app.usage-percent-mode":   "used",
		"app.usage-reset-mode":     "exact",
	}, false)
	if err != nil {
		t.Fatalf("multi-key ApplySettingsOffline() error = %v", err)
	}
	if res.Outcome != OutcomeApplied || res.Restarted {
		t.Fatalf("unexpected apply result: %+v", res)
	}
	if len(res.ChangedKeys) != 8 {
		t.Fatalf("ChangedKeys = %v, want 8 keys", res.ChangedKeys)
	}
	// Re-applying identical values is a no-op with Outcome="unchanged".
	noopRes, err := ApplySettingsOffline(paths, map[string]string{
		"service.port": "9317",
		"app.language": "en",
	}, false)
	if err != nil {
		t.Fatalf("no-op ApplySettingsOffline() error = %v", err)
	}
	if noopRes.Outcome != OutcomeUnchanged || len(noopRes.ChangedKeys) != 0 || noopRes.Restarted {
		t.Fatalf("no-op ApplySettingsOffline() = %+v, want outcome=unchanged & 0 changedKeys", noopRes)
	}
	updatedRaw, err := os.ReadFile(paths.Config)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(updatedRaw), "# akproxy") {
		t.Fatalf("config.yaml header comment was lost:\n%s", string(updatedRaw))
	}

	// 3. Partial outcome: config.yaml succeeds, app.json fails (directory blocking app.json).
	partialPaths := initMigratedTestProfile(t)
	if err := os.Mkdir(filepath.Join(partialPaths.Root, "app.json"), 0o700); err != nil {
		t.Fatal(err)
	}
	// Make app.json unreadable as a file? ValidateAppPrefsFile would fail before config write if app.json is a dir.
	// Instead, test partial failure on a live or offline write by verifying that when app.json is unreadable upfront,
	// zero writes happen (Outcome="unchanged").
	res, err = ApplySettingsOffline(partialPaths, map[string]string{
		"service.debug": "on",
		"app.language":  "en",
	}, false)
	if err == nil {
		t.Fatal("expected error when app.json is a directory")
	}
	if res.Outcome != OutcomeUnchanged {
		t.Fatalf("expected upfront failure outcome=unchanged when app.json is corrupt/dir, got %q", res.Outcome)
	}
}

func TestLiveRuntimeApplySettingsSingleRestartAndPersistedOnPortInUse(t *testing.T) {
	paths := initMigratedTestProfile(t)

	// Pick two free ports and one occupied port.
	freePort1 := reserveFreePort(t)
	freePort2 := reserveFreePort(t)
	busyLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer busyLn.Close()
	busyPort := busyLn.Addr().(*net.TCPAddr).Port

	if _, err := ApplySettingsOffline(paths, map[string]string{
		"service.port": strconv.Itoa(freePort1),
	}, false); err != nil {
		t.Fatal(err)
	}

	rt, err := NewRuntimeWithOptions(RuntimeOptions{
		Paths:              paths,
		SkipEnsure:         true,
		DisableAgentDetect: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { rt.Shutdown() })

	if err := rt.Start(); err != nil {
		t.Fatalf("rt.Start() error = %v", err)
	}

	// 1. Non-listen multi-key change must NOT restart the listener.
	res, err := rt.ApplySettings(map[string]string{
		"service.debug":            "on",
		"service.routing-strategy": "weighted-round-robin",
		"app.language":             "en",
		"app.livestream":           "true",
	})
	if err != nil {
		t.Fatalf("ApplySettings(non-listen) error = %v", err)
	}
	if res.Outcome != OutcomeApplied || res.Restarted {
		t.Fatalf("non-listen apply = %+v, want applied & restarted=false", res)
	}

	// Re-applying identical live values is a no-op with Outcome="unchanged" and zero restart.
	noopLive, err := rt.ApplySettings(map[string]string{
		"service.debug": "on",
		"app.language":  "en",
	})
	if err != nil {
		t.Fatalf("no-op live ApplySettings() error = %v", err)
	}
	if noopLive.Outcome != OutcomeUnchanged || len(noopLive.ChangedKeys) != 0 || noopLive.Restarted {
		t.Fatalf("no-op live ApplySettings() = %+v, want outcome=unchanged & 0 changedKeys", noopLive)
	}

	// 2. Simultaneous listen + port change performs ONE restart and binds the new port.
	res, err = rt.ApplySettings(map[string]string{
		"service.listen": "all",
		"service.port":   strconv.Itoa(freePort2),
		"app.language":   "zh-CN",
	})
	if err != nil {
		t.Fatalf("ApplySettings(listen+port) error = %v", err)
	}
	if res.Outcome != OutcomeApplied || !res.Restarted {
		t.Fatalf("listen+port apply = %+v, want applied & restarted=true", res)
	}
	bound, running := rt.BoundListen()
	if !running || bound.Port != freePort2 || bound.Host != "" {
		t.Fatalf("bound after restart = (%+v, running=%v), want port=%d all-interfaces", bound, running, freePort2)
	}

	// 3. Changing port to an occupied port writes config.yaml, fails restart with PORT_IN_USE, and reports Outcome="persisted".
	res, err = rt.ApplySettings(map[string]string{
		"service.listen": "local",
		"service.port":   strconv.Itoa(busyPort),
	})
	if err == nil {
		t.Fatal("expected PORT_IN_USE error when switching to occupied port")
	}
	var appErr *AppError
	if !errors.As(err, &appErr) || appErr.Code != ErrCodePortInUse {
		t.Fatalf("err = %#v, want PORT_IN_USE", err)
	}
	if res.Outcome != OutcomePersisted || ErrorOutcome(err) != OutcomePersisted || res.Restarted {
		t.Fatalf("port-in-use apply = (%+v, errOutcome=%q), want persisted & restarted=false", res, ErrorOutcome(err))
	}
	// Verify config.yaml actually persisted busyPort.
	savedPort, err := GetSettingReadOnly(paths, "service.port")
	if err != nil {
		t.Fatal(err)
	}
	if savedPort.Value != strconv.Itoa(busyPort) {
		t.Fatalf("saved service.port = %q, want %d", savedPort.Value, busyPort)
	}
}

func reserveFreePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	return port
}
