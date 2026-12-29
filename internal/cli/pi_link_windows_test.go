//go:build windows

package cli

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCreateDirJunctionLiveAndSafeRemoveAll(t *testing.T) {
	target := t.TempDir()
	if err := os.WriteFile(filepath.Join(target, "existing.jsonl"), []byte("hello\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	parent := t.TempDir()
	link := filepath.Join(parent, "sessions")
	if err := createDirJunction(target, link); err != nil {
		t.Fatalf("createDirJunction: %v", err)
	}

	// Reading and writing through the junction must hit the real target directory.
	got, err := os.ReadFile(filepath.Join(link, "existing.jsonl"))
	if err != nil || string(got) != "hello\n" {
		t.Fatalf("read via junction = %q %v", got, err)
	}
	if err := os.WriteFile(filepath.Join(link, "new-session.jsonl"), []byte("saved\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Removing parent temp dir must delete only the junction, preserving target files.
	if err := os.RemoveAll(parent); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"existing.jsonl", "new-session.jsonl"} {
		if _, err := os.Stat(filepath.Join(target, name)); err != nil {
			t.Fatalf("target file %s lost after os.RemoveAll(junction parent): %v", name, err)
		}
	}
}
