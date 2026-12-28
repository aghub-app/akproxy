package desktop

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestDetectAgentsInDirs(t *testing.T) {
	binA := t.TempDir()
	binB := t.TempDir()

	// Executable binaries
	for _, path := range []string{
		filepath.Join(binA, "claude"),
		filepath.Join(binB, "pi"),
	} {
		if err := os.WriteFile(path, []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// Non-executable file should be ignored on Unix
	if err := os.WriteFile(filepath.Join(binA, "codex"), []byte("not executable"), 0o644); err != nil {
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
