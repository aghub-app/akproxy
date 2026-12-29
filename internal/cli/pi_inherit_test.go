package cli

import (
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"unicode/utf16"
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
	if err := copyPiEntry(userDir, destDir, map[string]bool{}); err != nil {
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

func TestCopyPiEntrySkipsCyclesAndBrokenSymlinks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX symlink cycle setup")
	}
	srcDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(srcDir, "sub"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "sub", "ok.js"), []byte("ok"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(srcDir, filepath.Join(srcDir, "sub", "loop")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(srcDir, "does-not-exist"), filepath.Join(srcDir, "broken")); err != nil {
		t.Fatal(err)
	}

	dstDir := t.TempDir()
	if err := copyPiEntry(srcDir, dstDir, map[string]bool{}); err != nil {
		t.Fatalf("copyPiEntry failed on cycle/broken symlink: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(dstDir, "sub", "ok.js"))
	if err != nil || string(got) != "ok" {
		t.Fatalf("ok.js = %q %v", got, err)
	}
}

func TestPiInheritanceUsesJunctionAndHardLinkWhenSymlinkFails(t *testing.T) {
	fakeHome := t.TempDir()
	if err := os.MkdirAll(filepath.Join(fakeHome, "sessions"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(fakeHome, "extensions"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fakeHome, "auth.json"), []byte(`{"k":"v"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	prevUserDir, prevSym, prevJunc, prevHard := piUserDir, piSymlink, piDirJunction, piHardLink
	t.Cleanup(func() {
		piUserDir, piSymlink, piDirJunction, piHardLink = prevUserDir, prevSym, prevJunc, prevHard
	})

	var junctionTargets []string
	var hardLinkTargets []string
	piUserDir = func() string { return fakeHome }
	piSymlink = func(string, string) error { return errors.New("privilege not held") }
	piDirJunction = func(src, dst string) error {
		junctionTargets = append(junctionTargets, filepath.Base(src))
		return os.Mkdir(dst, 0o700)
	}
	piHardLink = func(src, dst string) error {
		hardLinkTargets = append(hardLinkTargets, filepath.Base(src))
		return os.Link(src, dst)
	}

	launch, err := BuildLaunch("pi", "http://127.0.0.1:8317", "sk-test", "m1", []string{"m1"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(launch.Dir) })

	// Junction succeeded for sessions -> no --session-dir flag needed.
	if strings.Join(launch.Argv, " ") != "pi" {
		t.Fatalf("argv = %#v, want [pi]", launch.Argv)
	}
	if len(junctionTargets) != 2 {
		t.Fatalf("junctionTargets = %v, want [extensions sessions]", junctionTargets)
	}
	if len(hardLinkTargets) != 1 || hardLinkTargets[0] != "auth.json" {
		t.Fatalf("hardLinkTargets = %v, want [auth.json]", hardLinkTargets)
	}
}

func TestPiInheritancePreservesSessionsViaSessionDirWhenLinksUnavailable(t *testing.T) {
	fakeHome := t.TempDir()
	sessionsDir := filepath.Join(fakeHome, "sessions")
	if err := os.MkdirAll(sessionsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sessionsDir, "chat.jsonl"), []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(fakeHome, "extensions"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fakeHome, "extensions", "demo.js"), []byte("// demo"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fakeHome, "auth.json"), []byte(`{"token":"ok"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	prevUserDir, prevSym, prevJunc, prevHard := piUserDir, piSymlink, piDirJunction, piHardLink
	t.Cleanup(func() {
		piUserDir, piSymlink, piDirJunction, piHardLink = prevUserDir, prevSym, prevJunc, prevHard
	})

	piUserDir = func() string { return fakeHome }
	piSymlink = func(string, string) error { return errors.New("no symlink") }
	piDirJunction = func(string, string) error { return errors.New("no junction") }
	piHardLink = func(string, string) error { return errors.New("cross-device link") }

	launch, err := BuildLaunch("pi", "http://127.0.0.1:8317", "sk-test", "m1", []string{"m1"}, []string{"--continue"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(launch.Dir) })

	wantArgv := "pi --session-dir " + sessionsDir + " --continue"
	if strings.Join(launch.Argv, " ") != wantArgv {
		t.Fatalf("argv = %q, want %q", strings.Join(launch.Argv, " "), wantArgv)
	}
	// sessions must NOT be copied into tempDir.
	if _, err := os.Stat(filepath.Join(launch.Dir, "sessions")); !os.IsNotExist(err) {
		t.Fatalf("sessions should not be copied into tempDir, stat err = %v", err)
	}
	// extensions and auth.json still fall back to copy cleanly.
	if got, err := os.ReadFile(filepath.Join(launch.Dir, "extensions", "demo.js")); err != nil || string(got) != "// demo" {
		t.Fatalf("copied extension = %q %v", got, err)
	}
	if got, err := os.ReadFile(filepath.Join(launch.Dir, "auth.json")); err != nil || string(got) != `{"token":"ok"}` {
		t.Fatalf("copied auth.json = %q %v", got, err)
	}

	// Explicit --no-session or Pi subcommands must not receive --session-dir.
	noSess, err := BuildLaunch("pi", "http://127.0.0.1:8317", "sk-test", "m1", []string{"m1"}, []string{"--no-session"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(noSess.Dir) })
	if strings.Join(noSess.Argv, " ") != "pi --no-session" {
		t.Fatalf("no-session argv = %#v", noSess.Argv)
	}

	subcmd, err := BuildLaunch("pi", "http://127.0.0.1:8317", "sk-test", "m1", []string{"m1"}, []string{"list"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(subcmd.Dir) })
	if strings.Join(subcmd.Argv, " ") != "pi list" {
		t.Fatalf("subcommand argv = %#v", subcmd.Argv)
	}
}

func TestEncodeMountPointReparseBuffer(t *testing.T) {
	decodeUTF16 := func(raw []byte) string {
		units := make([]uint16, len(raw)/2)
		for i := range units {
			units[i] = binary.LittleEndian.Uint16(raw[i*2 : i*2+2])
		}
		return string(utf16.Decode(units))
	}

	cases := []struct {
		input     string
		wantSub   string
		wantPrint string
	}{
		{
			input:     `C:\Users\alice\.pi\agent\sessions`,
			wantSub:   `\??\C:\Users\alice\.pi\agent\sessions`,
			wantPrint: `C:\Users\alice\.pi\agent\sessions`,
		},
		{
			input:     `\\?\C:\Users\alice\.pi\agent\sessions`,
			wantSub:   `\??\C:\Users\alice\.pi\agent\sessions`,
			wantPrint: `C:\Users\alice\.pi\agent\sessions`,
		},
		{
			input:     `\\server\share\sessions`,
			wantSub:   `\??\UNC\server\share\sessions`,
			wantPrint: `\\server\share\sessions`,
		},
	}

	for _, tc := range cases {
		buf, err := encodeMountPointReparseBuffer(tc.input)
		if err != nil {
			t.Fatalf("encode(%q): %v", tc.input, err)
		}
		if tag := binary.LittleEndian.Uint32(buf[0:4]); tag != ioReparseTagMountPoint {
			t.Fatalf("tag = 0x%x, want 0x%x", tag, ioReparseTagMountPoint)
		}
		if dataLen := int(binary.LittleEndian.Uint16(buf[4:6])); dataLen != len(buf)-8 {
			t.Fatalf("dataLen = %d, want %d", dataLen, len(buf)-8)
		}
		subOff := int(binary.LittleEndian.Uint16(buf[8:10]))
		subLen := int(binary.LittleEndian.Uint16(buf[10:12]))
		printOff := int(binary.LittleEndian.Uint16(buf[12:14]))
		printLen := int(binary.LittleEndian.Uint16(buf[14:16]))

		if subOff != 0 || printOff != subLen+2 {
			t.Fatalf("offsets = (%d, %d) for subLen=%d", subOff, printOff, subLen)
		}
		pathBuf := buf[16:]
		if got := decodeUTF16(pathBuf[subOff : subOff+subLen]); got != tc.wantSub {
			t.Fatalf("substitute = %q, want %q", got, tc.wantSub)
		}
		if got := decodeUTF16(pathBuf[printOff : printOff+printLen]); got != tc.wantPrint {
			t.Fatalf("print = %q, want %q", got, tc.wantPrint)
		}
		// Both strings must be NUL-terminated.
		if binary.LittleEndian.Uint16(pathBuf[subLen:subLen+2]) != 0 || binary.LittleEndian.Uint16(pathBuf[printOff+printLen:printOff+printLen+2]) != 0 {
			t.Fatalf("missing UTF-16 NUL terminator in buffer for %q", tc.input)
		}
	}

	if _, err := encodeMountPointReparseBuffer(`C:\` + strings.Repeat("a", 9000)); err == nil {
		t.Fatal("expected oversized junction path to fail")
	}
}
