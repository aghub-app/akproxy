//go:build windows

package desktop

import (
	"crypto/sha256"
	"encoding/hex"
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

var errCLINotRegularFile = errors.New("CLI binary path is not a regular file")

type trackedBackup struct {
	hash string
	name string
}

type backupCheckStatus int

const (
	backupVerified backupCheckStatus = iota
	backupMissing
	backupUntrusted
	backupError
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

func acquireCLIPathLock(home string) (func(), error) {
	return acquireCLIInstallLock(cliPathLockPath(home))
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

func isASCIIDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func isValidSHA256Hex(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}

// isValidBackupBaseName accepts only "<Base>.old" or "<Base>.old-<digits>-<digits>"
// matching filepath.Base(dest), rejecting path separators, "..", or unrelated names.
func isValidBackupBaseName(dest, name string) bool {
	if name == "" || strings.ContainsAny(name, `/\`) || filepath.Base(name) != name || name == "." || name == ".." {
		return false
	}
	base := filepath.Base(dest)
	if strings.EqualFold(name, base+".old") {
		return true
	}
	prefix := strings.ToLower(base) + ".old-"
	lower := strings.ToLower(name)
	if !strings.HasPrefix(lower, prefix) {
		return false
	}
	pidStr, idxStr, ok := strings.Cut(name[len(prefix):], "-")
	return ok && isASCIIDigits(pidStr) && isASCIIDigits(idxStr)
}

func findTrackedBackup(list []trackedBackup, name string) int {
	for i, item := range list {
		if strings.EqualFold(item.name, name) {
			return i
		}
	}
	return -1
}

func untrackBackupName(backups []trackedBackup, name string) []trackedBackup {
	out := make([]trackedBackup, 0, len(backups))
	for _, b := range backups {
		if strings.EqualFold(b.name, name) {
			continue
		}
		out = append(out, b)
	}
	return out
}

func readTrackedBackups(dest string) ([]trackedBackup, error) {
	raw, err := os.ReadFile(cliInstallBackupsPath(dest))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var out []trackedBackup
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSuffix(line, "\r")
		if line == "" {
			continue
		}
		hash, name, ok := strings.Cut(line, " ")
		if !ok || !isValidSHA256Hex(hash) || !isValidBackupBaseName(dest, name) {
			continue
		}
		out = untrackBackupName(out, name)
		out = append(out, trackedBackup{hash: strings.ToLower(hash), name: name})
	}
	return out, nil
}

func writeTrackedBackups(dest string, entries []trackedBackup) error {
	ledger := cliInstallBackupsPath(dest)
	if len(entries) == 0 {
		if err := os.Remove(ledger); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	var b strings.Builder
	for _, entry := range entries {
		if !isValidSHA256Hex(entry.hash) || !isValidBackupBaseName(dest, entry.name) {
			continue
		}
		b.WriteString(strings.ToLower(entry.hash))
		b.WriteByte(' ')
		b.WriteString(entry.name)
		b.WriteByte('\n')
	}
	if b.Len() == 0 {
		if err := os.Remove(ledger); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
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
	_, writeErr := tmp.WriteString(b.String())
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

func regularFileSHA256(path string) (string, error) {
	linfo, err := os.Lstat(path)
	if err != nil {
		return "", err
	}
	if !linfo.Mode().IsRegular() {
		return "", errCLINotRegularFile
	}
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	finfo, err := f.Stat()
	if err != nil {
		return "", err
	}
	if !finfo.Mode().IsRegular() || !os.SameFile(linfo, finfo) {
		return "", errCLINotRegularFile
	}
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func verifyTrackedBackup(dest string, entry trackedBackup) (string, backupCheckStatus, error) {
	if !isValidSHA256Hex(entry.hash) || !isValidBackupBaseName(dest, entry.name) {
		return "", backupUntrusted, errors.New("invalid backup ledger entry")
	}
	fullPath := filepath.Join(filepath.Dir(dest), entry.name)
	info, err := os.Lstat(fullPath)
	if err != nil {
		if os.IsNotExist(err) {
			return fullPath, backupMissing, nil
		}
		return fullPath, backupError, err
	}
	if !info.Mode().IsRegular() {
		return fullPath, backupUntrusted, errCLINotRegularFile
	}
	gotHash, err := regularFileSHA256(fullPath)
	if err != nil {
		if os.IsNotExist(err) {
			return fullPath, backupMissing, nil
		}
		if errors.Is(err, errCLINotRegularFile) {
			return fullPath, backupUntrusted, err
		}
		return fullPath, backupError, err
	}
	if !strings.EqualFold(gotHash, entry.hash) {
		return fullPath, backupUntrusted, errors.New("backup checksum mismatch")
	}
	return fullPath, backupVerified, nil
}

// recoverMissingCLILocked restores dest from the newest existing tracked backup
// when a previous install crashed or failed rollback and left dest absent.
// If the newest existing candidate fails verification or rename, recovery stops
// immediately without falling back to an older generation or pruning it.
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
	for i := len(backups) - 1; i >= 0; i-- {
		entry := backups[i]
		fullPath, status, checkErr := verifyTrackedBackup(dest, entry)
		switch status {
		case backupMissing:
			backups = slices.Delete(backups, i, i+1)
			_ = writeTrackedBackups(dest, backups)
			continue
		case backupUntrusted, backupError:
			return checkErr
		case backupVerified:
			if renameErr := cliInstallRename(fullPath, dest); renameErr != nil {
				return renameErr
			}
			backups = slices.Delete(backups, i, i+1)
			_ = writeTrackedBackups(dest, backups)
			return nil
		}
	}
	return nil
}

// pruneTrackedBackupsLocked removes only regular files whose basename and
// SHA-256 match .<AppName>-cli.backups. Untrusted/modified files are never
// deleted. Callers must ensure dest is present (or intentionally removed).
func pruneTrackedBackupsLocked(dest string) {
	backups, err := readTrackedBackups(dest)
	if err != nil || len(backups) == 0 {
		return
	}
	var remaining []trackedBackup
	for _, entry := range backups {
		fullPath, status, _ := verifyTrackedBackup(dest, entry)
		switch status {
		case backupMissing:
			continue
		case backupUntrusted:
			// Never delete an untrusted/reparse/modified file; stop tracking it.
			continue
		case backupError:
			// Transient read/lock error; keep tracked for a subsequent retry.
			remaining = append(remaining, entry)
		case backupVerified:
			if rmErr := os.Remove(fullPath); rmErr != nil && !os.IsNotExist(rmErr) {
				remaining = append(remaining, entry)
			}
		}
	}
	_ = writeTrackedBackups(dest, remaining)
}

// recoverInstalledCLI runs before BundledCLI() so a missing dest is restored
// even when the bundled CLI executable cannot be found.
func recoverInstalledCLI(home string) {
	dest := cliCommandPath(home)
	if _, err := os.Lstat(cliInstallBackupsPath(dest)); err != nil {
		return
	}
	unlockPath, err := acquireCLIPathLock(home)
	if err != nil {
		return
	}
	defer unlockPath()
	unlock, err := acquireCLIInstallLock(cliInstallLockPath(dest))
	if err != nil {
		return
	}
	defer unlock()
	_ = recoverMissingCLILocked(dest)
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

func chooseBackupNameLocked(dest string, tracked []trackedBackup) (string, error) {
	base := filepath.Base(dest)
	primary := base + ".old"
	primaryFull := filepath.Join(filepath.Dir(dest), primary)
	_, statErr := os.Lstat(primaryFull)
	if os.IsNotExist(statErr) {
		return primary, nil
	}
	// Only reuse dest.old when it is already tracked AND passes regular-file
	// + SHA-256 verification; an untracked or modified dest.old belongs to the
	// user and must never be overwritten or deleted.
	if statErr == nil {
		if idx := findTrackedBackup(tracked, primary); idx >= 0 {
			fullPath, status, _ := verifyTrackedBackup(dest, tracked[idx])
			switch status {
			case backupMissing:
				return primary, nil
			case backupVerified:
				if rmErr := os.Remove(fullPath); rmErr == nil || os.IsNotExist(rmErr) {
					return primary, nil
				}
			}
		}
	}
	pid := os.Getpid()
	for i := 0; i < 1024; i++ {
		candidate := fmt.Sprintf("%s.old-%d-%d", base, pid, i)
		if _, err := os.Lstat(filepath.Join(filepath.Dir(dest), candidate)); os.IsNotExist(err) {
			return candidate, nil
		}
	}
	return "", fmt.Errorf("no available backup path for %s", base)
}

func moveExistingCLIToBackupLocked(dest string) (trackedBackup, []trackedBackup, error) {
	destHash, err := regularFileSHA256(dest)
	if err != nil {
		return trackedBackup{}, nil, err
	}
	backups, err := readTrackedBackups(dest)
	if err != nil {
		return trackedBackup{}, nil, err
	}
	name, err := chooseBackupNameLocked(dest, backups)
	if err != nil {
		return trackedBackup{}, backups, err
	}
	entry := trackedBackup{hash: destHash, name: name}
	// Always remove any prior entry for name and append the new generation at
	// the end so ledger tail order always reflects backup recency.
	nextBackups := append(untrackBackupName(backups, name), entry)
	// Record backup ownership BEFORE renaming dest -> backup so a crash between
	// renames remains recoverable on the next startup.
	if err := writeTrackedBackups(dest, nextBackups); err != nil {
		return trackedBackup{}, backups, err
	}
	fullBackup := filepath.Join(filepath.Dir(dest), name)
	if err := cliInstallRename(dest, fullBackup); err != nil {
		_ = writeTrackedBackups(dest, backups)
		return trackedBackup{}, backups, err
	}
	return entry, nextBackups, nil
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
	var backup trackedBackup
	var backups []trackedBackup
	if hadDest {
		backup, backups, err = moveExistingCLIToBackupLocked(dest)
		if err != nil {
			_ = os.Remove(stage)
			return WrapAppError(ErrCodeCLIInstallFailed, "无法替换已有的 akproxy 命令", "", map[string]string{"reason": "replace"}, err)
		}
	}

	if err := cliInstallRename(stage, dest); err != nil {
		_ = os.Remove(stage)
		if hadDest && backup.name != "" {
			fullBackup := filepath.Join(filepath.Dir(dest), backup.name)
			if rbErr := cliInstallRename(fullBackup, dest); rbErr != nil {
				// Keep backup tracked in .<AppName>-cli.backups for recovery on next start.
				return WrapAppError(ErrCodeCLIInstallFailed, "无法安装 akproxy 命令", "", map[string]string{"reason": "install"}, errors.Join(err, rbErr))
			}
			_ = writeTrackedBackups(dest, untrackBackupName(backups, backup.name))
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
