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
