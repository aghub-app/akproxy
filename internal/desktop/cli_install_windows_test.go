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
	"sync"
	"testing"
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

	// Launch dest as a running child process so Windows locks the executing image.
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
	// Stale .old should still exist while v1 holds it open, and no staging file may remain.
	if _, err := os.Lstat(dest + ".old"); err != nil {
		t.Fatalf("expected running v1 backup at %s.old: %v", dest, err)
	}
	stage := dest + ".new-" + fmt.Sprintf("%d", os.Getpid())
	if _, err := os.Lstat(stage); !os.IsNotExist(err) {
		t.Fatalf("staging file should be promoted/removed, err=%v", err)
	}

	// Release child v1 so subsequent startup opportunistically removes dest.old.
	_ = stdin.Close()
	if err := child.Wait(); err != nil {
		t.Fatalf("child wait failed: %v", err)
	}
	childClosed = true

	// Subsequent startup with matching version must opportunistically clean up .old.
	if err := syncCLIInstall(home, v2Exe, true, "2.0.0"); err != nil {
		t.Fatalf("subsequent startup sync failed: %v", err)
	}
	if _, err := os.Lstat(dest + ".old"); !os.IsNotExist(err) {
		t.Fatalf("expected stale %s.old to be removed on subsequent startup, err=%v", dest, err)
	}

	// Removal must remain 100% compatible with plain-text marker format.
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

	stage := dest + ".new-" + fmt.Sprintf("%d", os.Getpid())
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
	bundled := filepath.Join(t.TempDir(), "akproxy-cli.exe")
	if err := os.WriteFile(bundled, []byte("dev-cli"), 0o755); err != nil {
		t.Fatal(err)
	}

	// Pre-place a release binary to prove akproxy-dev never touches it.
	releaseDest := filepath.Join(home, ".local", "bin", "akproxy.exe")
	if err := os.MkdirAll(filepath.Dir(releaseDest), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(releaseDest, []byte("release-cli"), 0o755); err != nil {
		t.Fatal(err)
	}

	appDirName = "akproxy-dev"
	if err := syncCLIInstall(home, bundled, true, "dev"); err != nil {
		t.Fatalf("install akproxy-dev failed: %v", err)
	}
	devDest := cliCommandPath(home)
	if filepath.Base(devDest) != "akproxy-dev.exe" {
		t.Fatalf("devDest = %q, want akproxy-dev.exe", devDest)
	}
	marker, err := os.ReadFile(cliMarkerPath(home))
	if err != nil || filepath.Base(cliMarkerPath(home)) != ".akproxy-dev-cli" || string(marker) != devDest+"\n" {
		t.Fatalf("dev marker = %q (%q, err=%v)", cliMarkerPath(home), string(marker), err)
	}

	if err := syncCLIInstall(home, "", false, "dev"); err != nil {
		t.Fatalf("remove akproxy-dev failed: %v", err)
	}
	if _, err := os.Lstat(devDest); !os.IsNotExist(err) {
		t.Fatalf("devDest should be removed, err=%v", err)
	}
	if got, err := os.ReadFile(releaseDest); err != nil || string(got) != "release-cli" {
		t.Fatalf("release binary should be untouched: %q (err=%v)", got, err)
	}
}

func TestWindowsCLIInstallConcurrentSerialization(t *testing.T) {
	home := t.TempDir()
	dest := cliCommandPath(home)
	bundled := filepath.Join(t.TempDir(), "akproxy-cli.exe")
	payload := []byte("concurrent-cli-payload")
	if err := os.WriteFile(bundled, payload, 0o755); err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for range 8 {
		wg.Go(func() {
			errs <- installCLIBinary(bundled, dest)
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent installCLIBinary failed: %v", err)
		}
	}
	got, err := os.ReadFile(dest)
	if err != nil || !bytes.Equal(got, payload) {
		t.Fatalf("dest content = %q (err=%v), want %q", got, err, payload)
	}
}
