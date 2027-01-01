package desktop

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
)

func TestDetectAgentsInDirs(t *testing.T) {
	binA := t.TempDir()
	binB := t.TempDir()

	// Windows recognizes command extensions instead of Unix execute bits.
	claude, pi, nonCommand := "claude", "pi", "codex"
	if runtime.GOOS == "windows" {
		claude, pi, nonCommand = "claude.exe", "pi.cmd", "codex.txt"
	}
	for _, path := range []string{
		filepath.Join(binA, claude),
		filepath.Join(binB, pi),
	} {
		if err := os.WriteFile(path, []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(binA, nonCommand), []byte("not executable"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Directory with matching name should be ignored
	if err := os.Mkdir(filepath.Join(binA, "opencode"), 0o755); err != nil {
		t.Fatal(err)
	}

	got := detectAgentsInDirs(supportedCodingAgents, []string{binA, binB})
	want := []string{"claude", "pi"}
	if !slices.Equal(got, want) {
		t.Fatalf("detectAgentsInDirs = %v, want %v", got, want)
	}
}

func TestExecutableCandidatesWindowsPathExt(t *testing.T) {
	got := executableCandidates("claude", "windows", ".COM;.EXE;.BAT;.CMD")
	want := []string{"claude.com", "claude.exe", "claude.bat", "claude.cmd"}
	if !slices.Equal(got, want) {
		t.Fatalf("executableCandidates(PATHEXT) = %v, want %v", got, want)
	}

	fallback := executableCandidates("claude", "windows", "")
	wantFallback := []string{"claude.exe", "claude.cmd", "claude.bat", "claude.com"}
	if !slices.Equal(fallback, wantFallback) {
		t.Fatalf("executableCandidates(empty PATHEXT) = %v, want %v", fallback, wantFallback)
	}

	explicit := executableCandidates("claude.cmd", "windows", ".EXE;.CMD")
	if !slices.Equal(explicit, []string{"claude.cmd"}) {
		t.Fatalf("executableCandidates(explicit ext) = %v", explicit)
	}

	unix := executableCandidates("claude", "darwin", ".EXE;.CMD")
	if !slices.Equal(unix, []string{"claude"}) {
		t.Fatalf("executableCandidates(darwin) = %v", unix)
	}
}

func TestFindBinaryFallsBackToUserInstallDirs(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("PATH", t.TempDir())

	binDir := filepath.Join(home, ".opencode", "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	name := "akproxy-test-opencode"
	file := name
	if runtime.GOOS == "windows" {
		file += ".cmd"
	}
	want := filepath.Join(binDir, file)
	if err := os.WriteFile(want, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	got, ok := FindBinary(name)
	if !ok || got != want {
		t.Fatalf("FindBinary(%q) = (%q, %v), want (%q, true)", name, got, ok, want)
	}
	if _, ok := FindBinary("   "); ok {
		t.Fatal("expected blank binary name to return false")
	}
}

func TestScrubbedLoginShellEnv(t *testing.T) {
	in := []string{
		"PATH=/usr/bin:/bin",
		"AKPROXY_WEB_TOKEN=secret-web",
		"HOME=/Users/test",
		"akproxy_web_token=lower-secret",
		"AKPROXY_CONTROL_TOKEN=secret-ctrl",
		"Akproxy_Control_Token=mixed-secret",
		"akproxy_cli_key=old-client",
		"Custom_Token=custom",
		"AKPROXY_PORT=8317",
		"AKPROXY_LANG=en",
	}
	snapshot := slices.Clone(in)
	got := scrubbedLoginShellEnv(in, "CUSTOM_TOKEN")
	want := []string{
		"PATH=/usr/bin:/bin",
		"HOME=/Users/test",
		"AKPROXY_PORT=8317",
		"AKPROXY_LANG=en",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("scrubbedLoginShellEnv = %v, want %v", got, want)
	}
	if !slices.Equal(in, snapshot) {
		t.Fatalf("scrubbedLoginShellEnv mutated input slice: %v", in)
	}
}
