package cli

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestFindBinaryResolvesInstalledShim(t *testing.T) {
	dir := t.TempDir()
	file := "claude"
	content := []byte("#!/bin/sh\nexit 0\n")
	if runtime.GOOS == "windows" {
		// npm installs the CLI as a .cmd shim that PATH lookup should find.
		file += ".cmd"
		content = []byte("@echo off\r\n")
	}
	path := filepath.Join(dir, file)
	if err := os.WriteFile(path, content, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))

	got, err := findBinary("claude")
	if err != nil {
		t.Fatal(err)
	}
	if got != path {
		t.Fatalf("findBinary(claude) = %q, want %q", got, path)
	}
}
