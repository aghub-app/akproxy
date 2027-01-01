package desktop

import (
	"os"
	"slices"
	"strings"
	"testing"
)

func TestReadLogTailBlankLines(t *testing.T) {
	path := LogPath(ResolveDir(t.TempDir()))
	for input, want := range map[string][]string{"": {}, "\n": {""}, "\r\n": {""}, "a\n\n": {"a", ""}} {
		if err := os.WriteFile(path, []byte(input), 0o600); err != nil {
			t.Fatal(err)
		}
		if got, err := ReadLogTail(path, 2); err != nil || !slices.Equal(got, want) {
			t.Errorf("tail(%q) = %q, %v, want %q", input, got, err, want)
		}
	}
}

func TestReadLogTailWindowBoundary(t *testing.T) {
	path := LogPath(ResolveDir(t.TempDir()))
	line := strings.Repeat("x", MaxLogTailBytes-1)
	for prefix, want := range map[string][]string{"prefix\n": {line}, "prefix": {}} {
		if err := os.WriteFile(path, []byte(prefix+line+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if got, err := ReadLogTail(path, 1); err != nil || !slices.Equal(got, want) {
			t.Errorf("prefix %q: got %d lines, %v, want %d", prefix, len(got), err, len(want))
		}
	}
}

func TestAppendLogRotation(t *testing.T) {
	paths := ResolveDir(t.TempDir())
	path := LogPath(paths)
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(path, maxAppendLogBytes); err != nil {
		t.Fatal(err)
	}
	backup := path + ".1"
	if err := os.Mkdir(backup, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := AppendLog(paths, "blocked"); err == nil {
		t.Fatal("rotation into a directory succeeded")
	}
	if info, err := os.Stat(path); err != nil || info.Size() != maxAppendLogBytes {
		t.Fatalf("log changed after failed rotation: %v, %v", info, err)
	}
	if err := os.Remove(backup); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(backup, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := AppendLog(paths, "rotated"); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(backup); err != nil || info.Size() != maxAppendLogBytes {
		t.Fatalf("unexpected backup: %v, %v", info, err)
	}
	if got, err := os.ReadFile(path); err != nil || !strings.HasSuffix(string(got), " rotated\n") {
		t.Fatalf("new log size = %d, %v", len(got), err)
	}
}
