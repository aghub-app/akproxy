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

func TestWindowsCLIInstallPreservesUserBackups(t *testing.T) {
	stubWindowsUserPath(t)
	home := t.TempDir()
	dest := cliCommandPath(home)
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		t.Fatal(err)
	}

	userOld := dest + ".old"
	userNamed := dest + ".old-before-upgrade"
	userOldData := []byte("user-saved-dot-old")
	userNamedData := []byte("user-saved-before-upgrade")
	if err := os.WriteFile(userOld, userOldData, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(userNamed, userNamedData, 0o644); err != nil {
		t.Fatal(err)
	}

	v1 := filepath.Join(t.TempDir(), "v1.exe")
	v2 := filepath.Join(t.TempDir(), "v2.exe")
	if err := os.WriteFile(v1, []byte("cli-v1"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(v2, []byte("cli-v2"), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := syncCLIInstall(home, v1, true, "dev"); err != nil {
		t.Fatalf("v1 install failed: %v", err)
	}
	if err := syncCLIInstall(home, v2, true, "dev"); err != nil {
		t.Fatalf("v2 upgrade failed: %v", err)
	}

	if got, err := os.ReadFile(dest); err != nil || string(got) != "cli-v2" {
		t.Fatalf("dest = %q (err=%v), want cli-v2", got, err)
	}
	if got, err := os.ReadFile(userOld); err != nil || !bytes.Equal(got, userOldData) {
		t.Fatalf("user-owned %s was modified or deleted: %q (err=%v)", userOld, got, err)
	}
	if got, err := os.ReadFile(userNamed); err != nil || !bytes.Equal(got, userNamedData) {
		t.Fatalf("user-owned %s was modified or deleted: %q (err=%v)", userNamed, got, err)
	}
	if _, err := os.Lstat(cliInstallBackupsPath(dest)); !os.IsNotExist(err) {
		t.Fatalf("backups ledger should be unlinked once installer backups are cleaned, err=%v", err)
	}
}

func TestWindowsCLIInstallRecoversAfterPromoteAndRollbackFailure(t *testing.T) {
	stubWindowsUserPath(t)
	home := t.TempDir()
	dest := cliCommandPath(home)
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		t.Fatal(err)
	}
	v1Bytes := []byte("original-v1-must-recover")
	v2Bytes := []byte("failing-v2-payload")
	if err := os.WriteFile(dest, v1Bytes, 0o755); err != nil {
		t.Fatal(err)
	}
	bundledV2 := filepath.Join(t.TempDir(), "akproxy-cli.exe")
	if err := os.WriteFile(bundledV2, v2Bytes, 0o755); err != nil {
		t.Fatal(err)
	}

	stage := dest + ".new-" + fmt.Sprintf("%d", os.Getpid())
	origRename := cliInstallRename
	restoreRename := func() { cliInstallRename = origRename }
	t.Cleanup(restoreRename)

	promoteErr := errors.New("simulated promote failure")
	rollbackErr := errors.New("simulated rollback failure")
	cliInstallRename = func(oldpath, newpath string) error {
		if oldpath == stage && newpath == dest {
			return promoteErr
		}
		if newpath == dest && strings.HasPrefix(oldpath, dest+".old") {
			return rollbackErr
		}
		return origRename(oldpath, newpath)
	}

	err := installCLIBinary(bundledV2, dest)
	if err == nil || ClassifyError(err).Code != ErrCodeCLIInstallFailed {
		t.Fatalf("installCLIBinary err = %v, want CLI_INSTALL_FAILED", err)
	}
	if !errors.Is(err, promoteErr) || !errors.Is(err, rollbackErr) {
		t.Fatalf("expected joined promote and rollback errors, got %v", err)
	}
	if _, statErr := os.Lstat(dest); !os.IsNotExist(statErr) {
		t.Fatalf("dest should be absent after double failure, err=%v", statErr)
	}
	tracked, readErr := readTrackedBackups(dest)
	if readErr != nil || len(tracked) != 1 {
		t.Fatalf("tracked backups = %v (err=%v), want 1 tracked backup", tracked, readErr)
	}

	// Restore normal rename; next startup/install with a broken/missing bundled
	// binary must STILL recover dest first instead of wiping the tracked backup.
	restoreRename()
	missingBundled := filepath.Join(t.TempDir(), "missing-akproxy-cli.exe")
	if err := syncCLIInstall(home, missingBundled, true, "dev"); err == nil {
		t.Fatal("expected syncCLIInstall with missing bundled binary to fail staging")
	}

	got, readDestErr := os.ReadFile(dest)
	if readDestErr != nil || !bytes.Equal(got, v1Bytes) {
		t.Fatalf("dest after recovery = %q (err=%v), want %q", got, readDestErr, v1Bytes)
	}
	if _, statErr := os.Lstat(filepath.Join(filepath.Dir(dest), tracked[0].name)); !os.IsNotExist(statErr) {
		t.Fatalf("recovered backup %s should have been moved back to dest, err=%v", tracked[0].name, statErr)
	}
	if _, statErr := os.Lstat(cliInstallBackupsPath(dest)); !os.IsNotExist(statErr) {
		t.Fatalf("backups ledger should be removed after recovery, err=%v", statErr)
	}
}

func TestWindowsCLIApplyRecoversBeforeBundledCLIFails(t *testing.T) {
	stubWindowsUserPath(t)
	home := t.TempDir()
	dest := cliCommandPath(home)
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		t.Fatal(err)
	}
	v1Bytes := []byte("v1-before-missing-bundle")
	backupName := filepath.Base(dest) + ".old"
	backupPath := filepath.Join(filepath.Dir(dest), backupName)
	if err := os.WriteFile(backupPath, v1Bytes, 0o755); err != nil {
		t.Fatal(err)
	}
	hash, err := regularFileSHA256(backupPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeTrackedBackups(dest, []trackedBackup{{hash: hash, name: backupName}}); err != nil {
		t.Fatal(err)
	}

	missingErr := NewAppError(ErrCodeCLIInstallFailed, "找不到随附的命令行程序", "", map[string]string{"reason": "missing_cli"})
	err = applyCLIInstallAtHome(home, true, "2.0.0", func() (string, error) {
		return "", missingErr
	})
	if !errors.Is(err, missingErr) {
		t.Fatalf("applyCLIInstallAtHome err = %v, want %v", err, missingErr)
	}
	got, readErr := os.ReadFile(dest)
	if readErr != nil || !bytes.Equal(got, v1Bytes) {
		t.Fatalf("dest after ApplyCLIInstall recovery = %q (err=%v), want %q", got, readErr, v1Bytes)
	}
	if _, statErr := os.Lstat(cliInstallBackupsPath(dest)); !os.IsNotExist(statErr) {
		t.Fatalf("backups ledger should be cleaned after recovery, err=%v", statErr)
	}
}

func TestWindowsCLIBackupLedgerSecurityAndVerification(t *testing.T) {
	home := t.TempDir()
	dest := cliCommandPath(home)
	base := filepath.Base(dest)
	dir := filepath.Dir(dest)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}

	validNames := []string{
		base + ".old",
		strings.ToUpper(base + ".old"),
		base + ".old-1234-0",
		base + ".old-99-42",
	}
	for _, name := range validNames {
		if !isValidBackupBaseName(dest, name) {
			t.Errorf("isValidBackupBaseName(%q) = false, want true", name)
		}
	}
	invalidNames := []string{
		"",
		".",
		"..",
		base,
		"other.exe.old",
		base + ".old-before-upgrade",
		base + ".old-123",
		base + ".old-abc-0",
		`..\` + base + ".old",
		`sub\` + base + ".old",
		"sub/" + base + ".old",
	}
	for _, name := range invalidNames {
		if isValidBackupBaseName(dest, name) {
			t.Errorf("isValidBackupBaseName(%q) = true, want false", name)
		}
	}

	// Place an unrelated file, a checksum-mismatched .old file, and a directory named .old-1-0.
	victim := filepath.Join(dir, "important.txt")
	if err := os.WriteFile(victim, []byte("do-not-touch"), 0o644); err != nil {
		t.Fatal(err)
	}
	mismatchedName := base + ".old"
	mismatchedPath := filepath.Join(dir, mismatchedName)
	if err := os.WriteFile(mismatchedPath, []byte("user-modified-content"), 0o644); err != nil {
		t.Fatal(err)
	}
	dirBackupName := base + ".old-1-0"
	dirBackup := filepath.Join(dir, dirBackupName)
	if err := os.Mkdir(dirBackup, 0o755); err != nil {
		t.Fatal(err)
	}
	wrongHash := strings.Repeat("a", 64)
	tamperedLedger := strings.Join([]string{
		wrongHash + " important.txt",
		wrongHash + ` ..\important.txt`,
		wrongHash + " " + mismatchedName,
		wrongHash + " " + dirBackupName,
	}, "\n") + "\n"
	if err := os.WriteFile(cliInstallBackupsPath(dest), []byte(tamperedLedger), 0o600); err != nil {
		t.Fatal(err)
	}

	// Missing dest recovery must refuse checksum-mismatched / non-regular entries.
	if err := recoverMissingCLILocked(dest); err == nil {
		t.Fatal("recoverMissingCLILocked succeeded on untrusted directory/mismatched backup")
	}
	if _, err := os.Lstat(dest); !os.IsNotExist(err) {
		t.Fatalf("dest should remain absent when backup is untrusted, err=%v", err)
	}

	// Pruning must NEVER delete unrelated files, directories, or checksum-mismatched files.
	if err := os.WriteFile(dest, []byte("current-cli"), 0o755); err != nil {
		t.Fatal(err)
	}
	pruneTrackedBackupsLocked(dest)
	if got, err := os.ReadFile(victim); err != nil || string(got) != "do-not-touch" {
		t.Fatalf("unrelated file harmed: %q (err=%v)", got, err)
	}
	if got, err := os.ReadFile(mismatchedPath); err != nil || string(got) != "user-modified-content" {
		t.Fatalf("checksum-mismatched file harmed: %q (err=%v)", got, err)
	}
	if info, err := os.Lstat(dirBackup); err != nil || !info.IsDir() {
		t.Fatalf("directory backup entry harmed: %v (err=%v)", info, err)
	}
}

func TestWindowsCLIRecoveryRecencyAndTransientFailure(t *testing.T) {
	home := t.TempDir()
	dest := cliCommandPath(home)
	base := filepath.Base(dest)
	dir := filepath.Dir(dest)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}

	// 1. Verify recency ordering when dest.old is reused ahead of an older tracked fallback.
	olderName := base + ".old-999-0"
	olderPath := filepath.Join(dir, olderName)
	if err := os.WriteFile(olderPath, []byte("older-v1"), 0o755); err != nil {
		t.Fatal(err)
	}
	olderHash, err := regularFileSHA256(olderPath)
	if err != nil {
		t.Fatal(err)
	}
	primaryName := base + ".old"
	primaryPath := filepath.Join(dir, primaryName)
	if err := os.WriteFile(primaryPath, []byte("mid-v2"), 0o755); err != nil {
		t.Fatal(err)
	}
	midHash, err := regularFileSHA256(primaryPath)
	if err != nil {
		t.Fatal(err)
	}
	// Primary appears BEFORE olderName initially.
	if err := writeTrackedBackups(dest, []trackedBackup{
		{hash: midHash, name: primaryName},
		{hash: olderHash, name: olderName},
	}); err != nil {
		t.Fatal(err)
	}
	v3Bytes := []byte("newest-v3")
	if err := os.WriteFile(dest, v3Bytes, 0o755); err != nil {
		t.Fatal(err)
	}
	chosen, nextBackups, err := moveExistingCLIToBackupLocked(dest)
	if err != nil {
		t.Fatalf("moveExistingCLIToBackupLocked failed: %v", err)
	}
	if chosen.name != primaryName {
		t.Fatalf("chosen = %q, want %q", chosen.name, primaryName)
	}
	if len(nextBackups) != 2 || nextBackups[0].name != olderName || nextBackups[1].name != primaryName {
		t.Fatalf("recency order = %+v, want [%s, %s]", nextBackups, olderName, primaryName)
	}

	// 2. Transient rename failure on newest backup (primaryName / v3) must stop
	// immediately without falling back to olderName (v1) or pruning primaryName.
	origRename := cliInstallRename
	restoreRename := func() { cliInstallRename = origRename }
	t.Cleanup(restoreRename)

	transientErr := errors.New("transient sharing error")
	cliInstallRename = func(oldpath, newpath string) error {
		if pathEqual(oldpath, primaryPath) && pathEqual(newpath, dest) {
			return transientErr
		}
		return origRename(oldpath, newpath)
	}
	if err := recoverMissingCLILocked(dest); !errors.Is(err, transientErr) {
		t.Fatalf("recoverMissingCLILocked err = %v, want %v", err, transientErr)
	}
	if _, err := os.Lstat(dest); !os.IsNotExist(err) {
		t.Fatalf("dest must not be overwritten with older backup on transient failure, err=%v", err)
	}
	stillTracked, err := readTrackedBackups(dest)
	if err != nil || len(stillTracked) != 2 || stillTracked[1].name != primaryName {
		t.Fatalf("newest backup must stay tracked after transient failure: %+v (err=%v)", stillTracked, err)
	}

	// 3. Once the transient error clears, recovery restores the newest backup (v3).
	restoreRename()
	if err := recoverMissingCLILocked(dest); err != nil {
		t.Fatalf("recoverMissingCLILocked after clear failed: %v", err)
	}
	if got, err := os.ReadFile(dest); err != nil || !bytes.Equal(got, v3Bytes) {
		t.Fatalf("recovered dest = %q (err=%v), want %q", got, err, v3Bytes)
	}
}

func TestWindowsCLIInstallRetainsPathWhileOtherAppInstanceInstalled(t *testing.T) {
	origEnsure, origRemove := winEnsureUserPath, winRemoveUserPath
	origApp := appDirName
	t.Cleanup(func() {
		winEnsureUserPath = origEnsure
		winRemoveUserPath = origRemove
		appDirName = origApp
	})

	removePathCalls := 0
	winEnsureUserPath = func(string) error { return nil }
	winRemoveUserPath = func(string) error {
		removePathCalls++
		return nil
	}

	home := t.TempDir()
	bundled := filepath.Join(t.TempDir(), "akproxy-cli.exe")
	if err := os.WriteFile(bundled, []byte("cli-bin"), 0o755); err != nil {
		t.Fatal(err)
	}

	appDirName = "akproxy"
	if err := syncCLIInstall(home, bundled, true, "dev"); err != nil {
		t.Fatalf("install akproxy failed: %v", err)
	}
	appDirName = "akproxy-dev"
	if err := syncCLIInstall(home, bundled, true, "dev"); err != nil {
		t.Fatalf("install akproxy-dev failed: %v", err)
	}

	// Removing akproxy-dev must retain shared ~/.local/bin PATH while akproxy remains installed.
	if err := syncCLIInstall(home, "", false, "dev"); err != nil {
		t.Fatalf("remove akproxy-dev failed: %v", err)
	}
	if removePathCalls != 0 {
		t.Fatalf("removeUserPath called %d times while akproxy still installed, want 0", removePathCalls)
	}

	// Unrelated third-party .* -cli markers must NOT prevent PATH cleanup.
	foreignBin := filepath.Join(home, ".local", "bin", "othertool.exe")
	if err := os.WriteFile(foreignBin, []byte("other"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".local", "bin", ".othertool-cli"), []byte(foreignBin+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Removing the last remaining instance must now drop ~/.local/bin from PATH.
	appDirName = "akproxy"
	if err := syncCLIInstall(home, "", false, "dev"); err != nil {
		t.Fatalf("remove akproxy failed: %v", err)
	}
	if removePathCalls != 1 {
		t.Fatalf("removeUserPath called %d times after last instance removed, want 1", removePathCalls)
	}
}
