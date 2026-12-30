//go:build windows

package desktop

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// Test hooks for deterministic Windows install/rollback tests without touching HKCU.
var (
	cliInstallRename  = os.Rename
	winEnsureUserPath = func(home string) error { return updateUserPath(filepath.Join(home, ".local", "bin"), true) }
	winRemoveUserPath = func(home string) error { return updateUserPath(filepath.Join(home, ".local", "bin"), false) }
)

func cliInstallBaseName(dest string) string {
	base := filepath.Base(dest)
	if strings.EqualFold(filepath.Ext(base), ".exe") {
		base = base[:len(base)-4]
	}
	return base
}

func cliInstallLockPath(dest string) string {
	return filepath.Join(filepath.Dir(dest), "."+cliInstallBaseName(dest)+"-cli.lock")
}

func cliInstallBackupsPath(dest string) string {
	return filepath.Join(filepath.Dir(dest), "."+cliInstallBaseName(dest)+"-cli.backups")
}

func acquireCLIInstallLock(lockPath string) (func(), error) {
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	var ol windows.Overlapped
	if err := windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK, 0, 1, 0, &ol); err != nil {
		_ = f.Close()
		return nil, err
	}
	return func() {
		var unlockOL windows.Overlapped
		_ = windows.UnlockFileEx(windows.Handle(f.Fd()), 0, 1, 0, &unlockOL)
		_ = f.Close()
	}, nil
}

func containsTrackedPath(list []string, target string) bool {
	for _, item := range list {
		if pathEqual(item, target) {
			return true
		}
	}
	return false
}

func readTrackedBackups(dest string) ([]string, error) {
	raw, err := os.ReadFile(cliInstallBackupsPath(dest))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	destDir := filepath.Dir(dest)
	var out []string
	for _, line := range strings.Split(string(raw), "\n") {
		p := strings.TrimSuffix(line, "\r")
		if strings.TrimSpace(p) == "" {
			continue
		}
		if !pathEqual(filepath.Dir(p), destDir) || pathEqual(p, dest) {
			continue
		}
		if !containsTrackedPath(out, p) {
			out = append(out, p)
		}
	}
	return out, nil
}

func writeTrackedBackups(dest string, paths []string) error {
	ledger := cliInstallBackupsPath(dest)
	if len(paths) == 0 {
		if err := os.Remove(ledger); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	body := strings.Join(paths, "\n") + "\n"
	tmp, err := os.CreateTemp(filepath.Dir(ledger), ".akproxy-backups-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanupTmp := true
	defer func() {
		if cleanupTmp {
			_ = os.Remove(tmpPath)
		}
	}()
	_, writeErr := tmp.WriteString(body)
	var syncErr error
	if writeErr == nil {
		syncErr = tmp.Sync()
	}
	closeErr := tmp.Close()
	if writeErr != nil {
		return writeErr
	}
	if syncErr != nil {
		return syncErr
	}
	if closeErr != nil {
		return closeErr
	}
	if err := os.Rename(tmpPath, ledger); err != nil {
		return err
	}
	cleanupTmp = false
	return nil
}

// recoverMissingCLILocked restores dest from the newest existing tracked backup
// when a previous install crashed or failed rollback and left dest absent.
func recoverMissingCLILocked(dest string) error {
	if _, err := os.Lstat(dest); err == nil {
		return nil
	} else if !os.IsNotExist(err) {
		return err
	}
	backups, err := readTrackedBackups(dest)
	if err != nil || len(backups) == 0 {
		return err
	}
	var lastErr error
	for i := len(backups) - 1; i >= 0; i-- {
		candidate := backups[i]
		if _, statErr := os.Lstat(candidate); statErr != nil {
			continue
		}
		if renameErr := cliInstallRename(candidate, dest); renameErr != nil {
			lastErr = renameErr
			continue
		}
		backups = slices.Delete(backups, i, i+1)
		_ = writeTrackedBackups(dest, backups)
		return nil
	}
	return lastErr
}

// pruneTrackedBackupsLocked removes only installer-owned backups explicitly
// recorded in .<AppName>-cli.backups. Callers must ensure dest is present
// (or intentionally removed) before pruning.
func pruneTrackedBackupsLocked(dest string) {
	backups, err := readTrackedBackups(dest)
	if err != nil || len(backups) == 0 {
		return
	}
	var remaining []string
	for _, b := range backups {
		if rmErr := os.Remove(b); rmErr != nil && !os.IsNotExist(rmErr) {
			remaining = append(remaining, b)
		}
	}
	_ = writeTrackedBackups(dest, remaining)
}

func cleanupStaleCLIInstall(dest string) {
	if _, err := os.Lstat(cliInstallBackupsPath(dest)); err != nil {
		return
	}
	unlock, err := acquireCLIInstallLock(cliInstallLockPath(dest))
	if err != nil {
		return
	}
	defer unlock()

	// Restore missing dest first so a failed prior rollback is never wiped out.
	_ = recoverMissingCLILocked(dest)
	if _, err := os.Lstat(dest); err != nil {
		return
	}
	pruneTrackedBackupsLocked(dest)
}

func cleanupRemovedCLIInstall(dest string) {
	if _, err := os.Lstat(cliInstallBackupsPath(dest)); err != nil {
		return
	}
	unlock, err := acquireCLIInstallLock(cliInstallLockPath(dest))
	if err != nil {
		return
	}
	defer unlock()
	pruneTrackedBackupsLocked(dest)
}

func stageCLIBinary(bundled, stage string) error {
	in, err := os.Open(bundled)
	if err != nil {
		return WrapAppError(ErrCodeCLIInstallFailed, "找不到随附的命令行程序", "", map[string]string{"reason": "missing_cli"}, err)
	}
	defer in.Close()

	out, err := os.OpenFile(stage, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
	if err != nil {
		return WrapAppError(ErrCodeCLIInstallFailed, "无法安装 akproxy 命令", "", map[string]string{"reason": "install"}, err)
	}
	_, copyErr := io.Copy(out, in)
	var syncErr error
	if copyErr == nil {
		syncErr = out.Sync()
	}
	closeErr := out.Close()
	if copyErr != nil {
		_ = os.Remove(stage)
		return WrapAppError(ErrCodeCLIInstallFailed, "无法安装 akproxy 命令", "", map[string]string{"reason": "install"}, copyErr)
	}
	if syncErr != nil {
		_ = os.Remove(stage)
		return WrapAppError(ErrCodeCLIInstallFailed, "无法安装 akproxy 命令", "", map[string]string{"reason": "install"}, syncErr)
	}
	if closeErr != nil {
		_ = os.Remove(stage)
		return WrapAppError(ErrCodeCLIInstallFailed, "无法安装 akproxy 命令", "", map[string]string{"reason": "install"}, closeErr)
	}
	return nil
}

func chooseBackupPathLocked(dest string, tracked []string) (string, error) {
	primary := dest + ".old"
	_, statErr := os.Lstat(primary)
	if os.IsNotExist(statErr) {
		return primary, nil
	}
	// Only reuse dest.old when it is already tracked by this installer; an
	// untracked dest.old belongs to the user and must never be overwritten.
	if statErr == nil && containsTrackedPath(tracked, primary) {
		if rmErr := os.Remove(primary); rmErr == nil || os.IsNotExist(rmErr) {
			return primary, nil
		}
	}
	pid := os.Getpid()
	for i := 0; i < 1024; i++ {
		candidate := fmt.Sprintf("%s.old-%d-%d", dest, pid, i)
		if _, err := os.Lstat(candidate); os.IsNotExist(err) {
			return candidate, nil
		}
	}
	return "", fmt.Errorf("no available backup path for %s", filepath.Base(dest))
}

func moveExistingCLIToBackupLocked(dest string) (string, []string, error) {
	backups, err := readTrackedBackups(dest)
	if err != nil {
		return "", nil, err
	}
	backup, err := chooseBackupPathLocked(dest, backups)
	if err != nil {
		return "", backups, err
	}
	alreadyTracked := containsTrackedPath(backups, backup)
	nextBackups := backups
	if !alreadyTracked {
		nextBackups = append(append([]string(nil), backups...), backup)
	}
	// Record backup ownership BEFORE renaming dest -> backup so a crash between
	// renames remains recoverable on the next startup.
	if err := writeTrackedBackups(dest, nextBackups); err != nil {
		return "", backups, err
	}
	if err := cliInstallRename(dest, backup); err != nil {
		if !alreadyTracked {
			_ = writeTrackedBackups(dest, backups)
		}
		return "", backups, err
	}
	return backup, nextBackups, nil
}

func untrackBackup(backups []string, target string) []string {
	out := make([]string, 0, len(backups))
	for _, b := range backups {
		if pathEqual(b, target) {
			continue
		}
		out = append(out, b)
	}
	return out
}

func installCLIBinary(bundled, dest string) error {
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return WrapAppError(ErrCodeCLIInstallFailed, "无法创建命令目录", "", map[string]string{"reason": "mkdir"}, err)
	}
	unlock, err := acquireCLIInstallLock(cliInstallLockPath(dest))
	if err != nil {
		return WrapAppError(ErrCodeCLIInstallFailed, "无法替换已有的 akproxy 命令", "", map[string]string{"reason": "lock"}, err)
	}
	defer unlock()

	// Recover missing dest before staging so a failed stage cannot leave dest gone.
	_ = recoverMissingCLILocked(dest)

	stage := dest + ".new-" + fmt.Sprintf("%d", os.Getpid())
	if err := stageCLIBinary(bundled, stage); err != nil {
		return err
	}

	_, statErr := os.Lstat(dest)
	if statErr != nil && !os.IsNotExist(statErr) {
		_ = os.Remove(stage)
		return WrapAppError(ErrCodeCLIInstallFailed, "无法替换已有的 akproxy 命令", "", map[string]string{"reason": "replace"}, statErr)
	}
	hadDest := statErr == nil
	backup := ""
	var backups []string
	if hadDest {
		backup, backups, err = moveExistingCLIToBackupLocked(dest)
		if err != nil {
			_ = os.Remove(stage)
			return WrapAppError(ErrCodeCLIInstallFailed, "无法替换已有的 akproxy 命令", "", map[string]string{"reason": "replace"}, err)
		}
	}

	if err := cliInstallRename(stage, dest); err != nil {
		_ = os.Remove(stage)
		if hadDest && backup != "" {
			if rbErr := cliInstallRename(backup, dest); rbErr != nil {
				// Keep backup tracked in .<AppName>-cli.backups for recovery on next start.
				return WrapAppError(ErrCodeCLIInstallFailed, "无法安装 akproxy 命令", "", map[string]string{"reason": "install"}, errors.Join(err, rbErr))
			}
			_ = writeTrackedBackups(dest, untrackBackup(backups, backup))
		}
		return WrapAppError(ErrCodeCLIInstallFailed, "无法安装 akproxy 命令", "", map[string]string{"reason": "install"}, err)
	}

	// Only delete tracked backups AFTER dest has been promoted successfully.
	pruneTrackedBackupsLocked(dest)
	return nil
}

func ensureUserPath(home string) error {
	return winEnsureUserPath(home)
}

func removeUserPath(home string) error {
	return winRemoveUserPath(home)
}

func updateUserPath(dir string, add bool) error {
	key, err := registry.OpenKey(registry.CURRENT_USER, `Environment`, registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		return WrapAppError(ErrCodeCLIInstallFailed, "无法写入终端 PATH", "", map[string]string{"reason": "path"}, err)
	}
	defer key.Close()
	existing, _, err := key.GetStringValue("Path")
	if err != nil && err != registry.ErrNotExist {
		return WrapAppError(ErrCodeCLIInstallFailed, "无法写入终端 PATH", "", map[string]string{"reason": "path"}, err)
	}
	var next string
	var changed bool
	if add {
		next, changed = MergePathDir(existing, dir)
	} else {
		next, changed = DropPathDir(existing, dir)
	}
	if !changed {
		return nil
	}
	if err := key.SetExpandStringValue("Path", next); err != nil {
		return WrapAppError(ErrCodeCLIInstallFailed, "无法写入终端 PATH", "", map[string]string{"reason": "path"}, err)
	}
	notifyPathChange()
	return nil
}

func notifyPathChange() {
	env, err := windows.UTF16PtrFromString("Environment")
	if err != nil {
		return
	}
	user32 := windows.NewLazySystemDLL("user32.dll")
	send := user32.NewProc("SendMessageTimeoutW")
	const hwndBroadcast = 0xffff
	const wmSettingChange = 0x001a
	const smtoAbortIfHung = 0x0002
	_, _, _ = send.Call(uintptr(hwndBroadcast), uintptr(wmSettingChange), 0, uintptr(unsafe.Pointer(env)), uintptr(smtoAbortIfHung), 1000, 0)
}
