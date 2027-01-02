package desktop

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestLogPathHonorsAppName(t *testing.T) {
	prev := appDirName
	t.Cleanup(func() { appDirName = prev })

	root := filepath.Join(t.TempDir(), "profile")
	paths := ResolveDir(root)

	appDirName = "akproxy"
	if got := LogPath(paths); got != filepath.Join(root, "akproxy.log") {
		t.Fatalf("LogPath(akproxy) = %q", got)
	}

	appDirName = "akproxy-dev"
	if got := LogPath(paths); got != filepath.Join(root, "akproxy-dev.log") {
		t.Fatalf("LogPath(akproxy-dev) = %q", got)
	}
}

func TestLogPathPreservesSpaces(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, root := range []string{" spaced dir ", filepath.Join("profile", " ")} {
		if got := LogPath(ResolveDir(root)); got != filepath.Join(root, AppName()+".log") {
			t.Fatalf("LogPath(%q) = %q", root, got)
		}
	}
	// A non-breaking space is legal at the end of a Windows directory name.
	paths := ResolveDir(" profile\u00a0")
	if err := AppendLog(paths, "test line"); err != nil {
		t.Fatal(err)
	}
	lines, err := ReadLogTail(filepath.Join(paths.Root, AppName()+".log"), 1)
	if err != nil || len(lines) != 1 || !strings.HasSuffix(lines[0], "test line") {
		t.Fatalf("log roundtrip = %q, %v", lines, err)
	}
	if _, err := os.Stat("profile"); !os.IsNotExist(err) {
		t.Fatalf("unexpected trimmed directory: %v", err)
	}
}

func TestReadLogTailMissingAndSanitization(t *testing.T) {
	root := t.TempDir()
	paths := ResolveDir(root)
	logFile := LogPath(paths)

	// Missing file returns empty slice cleanly with zero disk writes.
	lines, err := ReadLogTail(logFile, 20)
	if err != nil || len(lines) != 0 {
		t.Fatalf("ReadLogTail(missing) = (%v, %v), want ([], nil)", lines, err)
	}
	if _, statErr := os.Stat(logFile); !os.IsNotExist(statErr) {
		t.Fatalf("ReadLogTail created missing log file")
	}

	content := strings.Join([]string{
		"line-1\x1b[31m red\x1b[0m",
		"line-2\x1b]52;c;cHdu\x07 safe",
		"line-3\r\x7f\x07trimmed",
		"line-4\u009b2Jcleared",
		"line-5 normal",
	}, "\r\n") + "\r\n"
	if err := os.WriteFile(logFile, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	got, err := ReadLogTail(logFile, 3)
	if err != nil {
		t.Fatalf("ReadLogTail(3) error = %v", err)
	}
	want := []string{"line-3trimmed", "line-4cleared", "line-5 normal"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ReadLogTail(3) = %#v, want %#v", got, want)
	}

	all, err := ReadLogTail(logFile, 100)
	if err != nil {
		t.Fatalf("ReadLogTail(100) error = %v", err)
	}
	wantAll := []string{"line-1 red", "line-2 safe", "line-3trimmed", "line-4cleared", "line-5 normal"}
	if !reflect.DeepEqual(all, wantAll) {
		t.Fatalf("ReadLogTail(100) = %#v, want %#v", all, wantAll)
	}
}

func TestReadLogTailMultiChunkAndAppendLog(t *testing.T) {
	root := t.TempDir()
	paths := ResolveDir(root)
	logFile := LogPath(paths)

	var b strings.Builder
	for i := 1; i <= 2500; i++ {
		fmt.Fprintf(&b, "2026-12-30T00:00:00Z entry-%04d padding-0123456789abcdef0123456789abcdef\n", i)
	}
	if err := os.WriteFile(logFile, []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}

	got, err := ReadLogTail(logFile, 3)
	if err != nil {
		t.Fatalf("ReadLogTail(large) error = %v", err)
	}
	if len(got) != 3 || !strings.Contains(got[0], "entry-2498") || !strings.Contains(got[2], "entry-2500") {
		t.Fatalf("ReadLogTail(large) = %#v", got)
	}

	// AppendLog sanitizes and appends a timestamped line.
	if err := AppendLog(paths, "started \x1b[32mok\x1b[0m\nwith newline"); err != nil {
		t.Fatalf("AppendLog() error = %v", err)
	}
	tail, err := ReadLogTail(logFile, 1)
	if err != nil || len(tail) != 1 || !strings.HasSuffix(tail[0], "started ok with newline") {
		t.Fatalf("after AppendLog ReadLogTail(1) = (%#v, %v)", tail, err)
	}
}
