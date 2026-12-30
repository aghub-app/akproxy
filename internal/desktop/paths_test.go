package desktop

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAppNameAndDefaultPort(t *testing.T) {
	orig := appDirName
	t.Cleanup(func() { appDirName = orig })

	appDirName = "akproxy"
	if got := AppName(); got != "akproxy" {
		t.Fatalf("AppName() = %q, want akproxy", got)
	}
	if got := DefaultPort(); got != 8317 {
		t.Fatalf("DefaultPort() = %d, want 8317", got)
	}
	if body := defaultConfig("/auth", "sk-test"); !strings.Contains(body, "port: 8317\n") {
		t.Fatalf("defaultConfig missing port 8317: %s", body)
	}

	appDirName = "akproxy-dev"
	if got := AppName(); got != "akproxy-dev" {
		t.Fatalf("AppName() = %q, want akproxy-dev", got)
	}
	if got := DefaultPort(); got != 18317 {
		t.Fatalf("DefaultPort() = %d, want 18317", got)
	}
	if body := defaultConfig("/auth", "sk-test"); !strings.Contains(body, "port: 18317\n") {
		t.Fatalf("defaultConfig missing port 18317 for akproxy-dev: %s", body)
	}

	appDirName = "   "
	if got := AppName(); got != "akproxy" {
		t.Fatalf("AppName() blank fallback = %q, want akproxy", got)
	}
	if got := DefaultPort(); got != 8317 {
		t.Fatalf("DefaultPort() blank fallback = %d, want 8317", got)
	}
}

func TestResolveDirAndResolve(t *testing.T) {
	orig := appDirName
	t.Cleanup(func() { appDirName = orig })

	if got := ResolveDir("   "); got != (Paths{}) {
		t.Fatalf("ResolveDir(blank) = %+v, want zero Paths", got)
	}

	// ResolveDir must not consult os.UserConfigDir() or require env vars.
	t.Setenv("HOME", "")
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("AppData", "")

	explicit := filepath.Join(t.TempDir(), "custom-root")
	got := ResolveDir(explicit + string(os.PathSeparator))
	want := Paths{
		Root:   explicit,
		Config: filepath.Join(explicit, "config.yaml"),
		Auth:   filepath.Join(explicit, "auths"),
	}
	if got != want {
		t.Fatalf("ResolveDir() = %+v, want %+v", got, want)
	}

	// Preserve valid leading/trailing spaces in explicit directory names.
	spaced := filepath.Join(t.TempDir(), " spaced dir ")
	gotSpaced := ResolveDir(spaced)
	wantSpaced := Paths{
		Root:   spaced,
		Config: filepath.Join(spaced, "config.yaml"),
		Auth:   filepath.Join(spaced, "auths"),
	}
	if gotSpaced != wantSpaced {
		t.Fatalf("ResolveDir(spaced) = %+v, want %+v", gotSpaced, wantSpaced)
	}

	base := t.TempDir()
	t.Setenv("HOME", base)
	t.Setenv("XDG_CONFIG_HOME", base)
	t.Setenv("AppData", base)

	appDirName = "akproxy-dev"
	resolved, err := Resolve()
	if err != nil {
		t.Fatalf("Resolve() failed: %v", err)
	}
	if filepath.Base(resolved.Root) != "akproxy-dev" {
		t.Fatalf("Resolve().Root = %q, want suffix akproxy-dev", resolved.Root)
	}
	if resolved != ResolveDir(resolved.Root) {
		t.Fatalf("Resolve() = %+v, want identical to ResolveDir(%q) = %+v", resolved, resolved.Root, ResolveDir(resolved.Root))
	}
}
