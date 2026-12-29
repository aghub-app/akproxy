package cli

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCopyPiEntryCopiesTreeWithoutTouchingSource(t *testing.T) {
	userDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(userDir, "extensions", "nested"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(userDir, "auth.json"), []byte(`{"token":"user"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(userDir, "extensions", "demo.js"), []byte("// hi"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(userDir, "extensions", "nested", "more.js"), []byte("// more"), 0o600); err != nil {
		t.Fatal(err)
	}

	destDir := t.TempDir()
	if err := copyPiEntry(userDir, destDir); err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{"auth.json", filepath.Join("extensions", "demo.js"), filepath.Join("extensions", "nested", "more.js")} {
		got, err := os.ReadFile(filepath.Join(destDir, rel))
		if err != nil {
			t.Fatalf("copied %s: %v", rel, err)
		}
		want, err := os.ReadFile(filepath.Join(userDir, rel))
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != string(want) {
			t.Fatalf("copied %s = %q, want %q", rel, got, want)
		}
	}

	if err := os.WriteFile(filepath.Join(destDir, "extensions", "demo.js"), []byte("// changed"), 0o600); err != nil {
		t.Fatal(err)
	}
	original, err := os.ReadFile(filepath.Join(userDir, "extensions", "demo.js"))
	if err != nil {
		t.Fatal(err)
	}
	if string(original) != "// hi" {
		t.Fatalf("source entry changed: %q", original)
	}
}
