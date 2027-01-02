//go:build windows

package desktop

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func buildTestCLIExecutable(t *testing.T, version string) string {
	t.Helper()
	dir := t.TempDir()
	goMod := "module clitesthelper\n\ngo 1.21\n"
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte(goMod), 0o600); err != nil {
		t.Fatal(err)
	}
	src := fmt.Sprintf(`package main

import (
	"fmt"
	"io"
	"os"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "--version" {
		fmt.Println(%q)
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "--hold" {
		fmt.Println("READY")
		_, _ = io.ReadAll(os.Stdin)
		return
	}
	fmt.Println("ok")
}
`, version)
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "akproxy-cli.exe")
	cmd := exec.Command("go", "build", "-o", out, ".")
	cmd.Dir = dir
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build helper cli %s: %v\n%s", version, err, output)
	}
	return out
}

func stubWindowsUserPath(t *testing.T) {
	t.Helper()
	origEnsure, origRemove := winEnsureUserPath, winRemoveUserPath
	winEnsureUserPath = func(string) error { return nil }
	winRemoveUserPath = func(string) error { return nil }
	t.Cleanup(func() {
		winEnsureUserPath = origEnsure
		winRemoveUserPath = origRemove
	})
}

// Exercise the same provenance and rename path as a real interrupted install.
func stageTestBackup(t *testing.T, home, backup, content string) {
	t.Helper()
	dest := cliCommandPath(home)
	if err := os.WriteFile(cliMarkerPath(home), []byte(dest+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(t.TempDir(), "source")
	if err := os.WriteFile(source, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	if err := stageCLIBinary(source, backup, dest); err != nil {
		t.Fatal(err)
	}
}

func TestWindowsCLIUninstallWaitsForRecovery(t *testing.T) {
	stubWindowsUserPath(t)
	home := t.TempDir()
	dest := cliCommandPath(home)
	if err := os.MkdirAll(filepath.Dir(dest), 0o700); err != nil {
		t.Fatal(err)
	}
	stageTestBackup(t, home, dest+".old", "backup")

	// Pause recovery under its command lock just before restoring the backup.
	origRename := cliInstallRename
	defer func() { cliInstallRename = origRename }()
	var removal chan error
	cliInstallRename = func(from, to string) error {
		removal = make(chan error, 1)
		go func() { removal <- syncCLIInstall(home, "", false, "dev") }()
		select {
		case err := <-removal:
			t.Fatalf("uninstall completed during recovery: %v", err)
		case <-time.After(100 * time.Millisecond):
		}
		err := origRename(from, to)
		if err != nil {
			t.Error(err)
		}
		return err
	}
	recoverInstalledCLI(home)
	if removal == nil {
		t.Fatal("recovery did not attempt to restore the backup")
	}
	if err := <-removal; err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{dest, dest + ".old", cliMarkerPath(home)} {
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Errorf("uninstall left %s: %v", path, err)
		}
	}
}

func TestWindowsCLIBackupRecoveryAndCleanup(t *testing.T) {
	home := t.TempDir()
	dest := cliCommandPath(home)
	if err := os.MkdirAll(filepath.Dir(dest), 0o700); err != nil {
		t.Fatal(err)
	}
	write := func(path, text string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	primary := dest + ".old"
	stageTestBackup(t, home, primary, "v1")
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(primary, old, old); err != nil {
		t.Fatal(err)
	}
	held, err := os.Open(primary)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	backup, err := pickBackupPath(dest)
	if err != nil || backup != fmt.Sprintf("%s.old-%d-0", dest, os.Getpid()) {
		t.Fatalf("fallback path = %q, %v", backup, err)
	}
	stageTestBackup(t, home, backup, "v2")
	foreign := []string{primary + "-123-62", primary + "-notes", primary + "-1-0.txt", primary + "-0-0", primary + "-01-1", primary + "-2-64", dest + ".other.old-1-0"}
	for _, path := range foreign {
		write(path, "keep")
	}
	dir := primary + "-123-63"
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	cleanupStaleCLIInstall(home)
	recoverInstalledCLI(home)
	if data, err := os.ReadFile(dest); err != nil || string(data) != "v2" {
		t.Fatalf("recovered %q, %v", data, err)
	}
	held.Close()
	stageTestBackup(t, home, backup, "v3")
	recoverInstalledCLI(home)
	running, err := os.Open(backup)
	if err != nil {
		t.Fatal(err)
	}
	cleanupStaleCLIInstall(home)
	running.Close()
	if _, err := os.Stat(backup); err != nil {
		t.Fatalf("expected locked backup to survive: %v", err)
	}
	cleanupStaleCLIInstall(home)
	if data, err := os.ReadFile(dest); err != nil || string(data) != "v2" {
		t.Fatalf("replaced existing command %q, %v", data, err)
	}
	for _, path := range []string{primary, backup} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("stale backup %s: %v", path, err)
		}
	}
	stageTestBackup(t, home, backup, "v4")
	cleanupRemovedCLIInstall(dest)
	if _, err := os.Stat(backup); !os.IsNotExist(err) {
		t.Fatalf("uninstall left backup: %v", err)
	}
	for _, path := range append(foreign, dir) {
		if _, err := os.Lstat(path); err != nil {
			t.Errorf("unrelated entry removed: %v", err)
		}
	}
}

func TestWindowsCLIInstallReplaceWhileRunningAndCleanup(t *testing.T) {
	stubWindowsUserPath(t)
	home := t.TempDir()
	v1Exe := buildTestCLIExecutable(t, "1.0.0")
	v2Exe := buildTestCLIExecutable(t, "2.0.0")

	if err := syncCLIInstall(home, v1Exe, true, "1.0.0"); err != nil {
		t.Fatalf("initial install failed: %v", err)
	}
	dest := cliCommandPath(home)
	markerBody, err := os.ReadFile(cliMarkerPath(home))
	if err != nil || string(markerBody) != dest+"\n" {
		t.Fatalf("marker = %q (err=%v), want %q", string(markerBody), err, dest+"\n")
	}
	if got := installedCLIVersion(dest); got != "1.0.0" {
		t.Fatalf("installed v1 version = %q, want 1.0.0", got)
	}

	child := exec.Command(dest, "--hold")
	stdin, err := child.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := child.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := child.Start(); err != nil {
		t.Fatalf("start child cli: %v", err)
	}
	childClosed := false
	t.Cleanup(func() {
		if !childClosed {
			_ = stdin.Close()
			_ = child.Wait()
		}
	})
	line, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil || strings.TrimSpace(line) != "READY" {
		t.Fatalf("child handshake = %q (err=%v), want READY", line, err)
	}

	// Replace dest with v2 while v1 is actively running.
	if err := syncCLIInstall(home, v2Exe, true, "2.0.0"); err != nil {
		t.Fatalf("replace while running failed: %v", err)
	}
	if got := installedCLIVersion(dest); got != "2.0.0" {
		t.Fatalf("installed v2 version = %q, want 2.0.0", got)
	}
	if _, err := os.Lstat(dest + ".old"); err != nil {
		t.Fatalf("expected running v1 backup at %s.old: %v", dest, err)
	}

	_ = stdin.Close()
	if err := child.Wait(); err != nil {
		t.Fatalf("child wait failed: %v", err)
	}
	childClosed = true

	if err := syncCLIInstall(home, v2Exe, true, "2.0.0"); err != nil {
		t.Fatalf("subsequent startup sync failed: %v", err)
	}
	if _, err := os.Lstat(dest + ".old"); !os.IsNotExist(err) {
		t.Fatalf("expected stale %s.old to be removed on subsequent startup, err=%v", dest, err)
	}

	if err := syncCLIInstall(home, "", false, "2.0.0"); err != nil {
		t.Fatalf("removeInstalledCLI failed: %v", err)
	}
	if _, err := os.Lstat(dest); !os.IsNotExist(err) {
		t.Fatalf("dest should be removed, err=%v", err)
	}
	if _, err := os.Lstat(cliMarkerPath(home)); !os.IsNotExist(err) {
		t.Fatalf("marker should be removed, err=%v", err)
	}
}

func TestWindowsCLIInstallRollbackOnPromoteFailure(t *testing.T) {
	home := t.TempDir()
	dest := cliCommandPath(home)
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		t.Fatal(err)
	}
	v1Bytes := []byte("original-cli-v1-binary")
	v2Bytes := []byte("replacement-cli-v2-binary")
	if err := os.WriteFile(dest, v1Bytes, 0o755); err != nil {
		t.Fatal(err)
	}
	bundled := filepath.Join(t.TempDir(), "akproxy-cli.exe")
	if err := os.WriteFile(bundled, v2Bytes, 0o755); err != nil {
		t.Fatal(err)
	}

	stage := fmt.Sprintf("%s.new-%d", dest, os.Getpid())
	origRename := cliInstallRename
	t.Cleanup(func() { cliInstallRename = origRename })
	cliInstallRename = func(oldpath, newpath string) error {
		if oldpath == stage && newpath == dest {
			return errors.New("simulated promote failure")
		}
		return origRename(oldpath, newpath)
	}

	err := installCLIBinary(bundled, dest)
	if err == nil || ClassifyError(err).Code != ErrCodeCLIInstallFailed {
		t.Fatalf("installCLIBinary err = %v, want CLI_INSTALL_FAILED", err)
	}
	got, readErr := os.ReadFile(dest)
	if readErr != nil || !bytes.Equal(got, v1Bytes) {
		t.Fatalf("dest after rollback = %q (err=%v), want original %q", got, readErr, v1Bytes)
	}
	if _, statErr := os.Lstat(dest + ".old"); !os.IsNotExist(statErr) {
		t.Fatalf("backup .old should be rolled back to dest, err=%v", statErr)
	}
	if _, statErr := os.Lstat(stage); !os.IsNotExist(statErr) {
		t.Fatalf("staging file should be cleaned up on rollback, err=%v", statErr)
	}
}

func TestWindowsCLIInstallAppNameDevIsolation(t *testing.T) {
	stubWindowsUserPath(t)
	origApp := appDirName
	t.Cleanup(func() { appDirName = origApp })

	home := t.TempDir()
	prodExe := buildTestCLIExecutable(t, "1.0.0")
	devExe := buildTestCLIExecutable(t, "dev")

	appDirName = "akproxy"
	if err := syncCLIInstall(home, prodExe, true, "1.0.0"); err != nil {
		t.Fatalf("prod install: %v", err)
	}
	appDirName = "akproxy-dev"
	if err := syncCLIInstall(home, devExe, true, "dev"); err != nil {
		t.Fatalf("dev install: %v", err)
	}
	if err := syncCLIInstall(home, "", false, "dev"); err != nil {
		t.Fatalf("dev uninstall: %v", err)
	}
	appDirName = "akproxy"
	if got := installedCLIVersion(cliCommandPath(home)); got != "1.0.0" {
		t.Fatalf("prod CLI version after dev uninstall = %q, want 1.0.0", got)
	}
	appDirName = "akproxy-dev"
	if err := syncCLIInstall(home, devExe, true, "dev"); err != nil {
		t.Fatal(err)
	}
	appDirName = "akproxy"
	winRemoveUserPath = func(string) error { return errors.New("removed shared PATH") }
	if err := applyCLIInstallAtHome(home, false, "2.0.0", func() (string, error) {
		t.Fatal("uninstall must not require a bundled CLI")
		return "", nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(cliCommandPath(home)); !os.IsNotExist(err) {
		t.Fatalf("prod CLI still present: %v", err)
	}
	appDirName = "akproxy-dev"
	if !hasCLIMarker(home) || installedCLIVersion(cliCommandPath(home)) != "dev" {
		t.Fatal("prod uninstall touched dev CLI")
	}
}

func TestWindowsCLIBackupRequiresOwnership(t *testing.T) {
	home := t.TempDir()
	dest := cliCommandPath(home)
	if err := os.MkdirAll(filepath.Dir(dest), 0700); err != nil {
		t.Fatal(err)
	}
	primary := dest + ".old"
	stageTestBackup(t, home, primary, "ours")
	proof, err := os.ReadFile(primary + cliOwnerStream)
	if err != nil {
		t.Fatal(err)
	}
	// A copy can have the same bytes and stream, but a different file ID.
	copyPath := primary + "-123-1"
	for path, data := range map[string][]byte{copyPath: []byte("ours"), primary: []byte("user")} {
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path+cliOwnerStream, proof, 0600); err != nil {
			t.Fatal(err)
		}
	}
	recoverInstalledCLI(home)
	cleanupRemovedCLIInstall(dest)
	if _, err := os.Stat(dest); !os.IsNotExist(err) {
		t.Fatal("recovered an unrelated file")
	}
	for path, want := range map[string]string{primary: "user", copyPath: "ours"} {
		if got, err := os.ReadFile(path); err != nil || string(got) != want {
			t.Fatalf("modified %s: %q, %v", path, got, err)
		}
	}
}

func TestSetupProtectsOtherCommands(t *testing.T) {
	stubWindowsUserPath(t)
	home := t.TempDir()
	t.Setenv("LOCALAPPDATA", home)
	bundled := filepath.Join(home, "Programs", "akproxy", "akproxy-cli.exe")
	dest := cliCommandPath(home)
	for path, body := range map[string]string{dest: "unrelated", bundled: "ours"} {
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, marked := range []bool{false, true} {
		if marked {
			if err := os.WriteFile(cliMarkerPath(home), []byte(dest+"\n"), 0600); err != nil {
				t.Fatal(err)
			}
		}
		if err := syncCLIInstall(home, bundled, true, "1.0.5"); err == nil {
			t.Fatal("accepted a foreign executable")
		}
		if err := syncCLIInstall(home, bundled, false, "1.0.5"); err != nil {
			t.Fatal(err)
		}
		if body, err := os.ReadFile(dest); err != nil || string(body) != "unrelated" {
			t.Fatalf("changed foreign command with marker=%t: %q (%v)", marked, body, err)
		}
	}
}
