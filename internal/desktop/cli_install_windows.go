//go:build windows

package desktop

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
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

func cliInstallLockPath(dest string) string {
	base := strings.TrimSuffix(filepath.Base(dest), ".exe")
	return filepath.Join(filepath.Dir(dest), "."+base+"-cli.lock")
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

func removeStaleCLIBackups(dest string) {
	_ = os.Remove(dest + ".old")
	entries, err := os.ReadDir(filepath.Dir(dest))
	if err != nil {
		return
	}
	prefix := filepath.Base(dest) + ".old-"
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), prefix) {
			_ = os.Remove(filepath.Join(filepath.Dir(dest), entry.Name()))
		}
	}
}

func hasStaleCLIBackups(dest string) bool {
	if _, err := os.Lstat(dest + ".old"); err == nil {
		return true
	}
	entries, err := os.ReadDir(filepath.Dir(dest))
	if err != nil {
		return false
	}
	prefix := filepath.Base(dest) + ".old-"
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), prefix) {
			return true
		}
	}
	return false
}

func cleanupStaleCLIInstall(dest string) {
	if !hasStaleCLIBackups(dest) {
		return
	}
	unlock, err := acquireCLIInstallLock(cliInstallLockPath(dest))
	if err != nil {
		return
	}
	defer unlock()
	removeStaleCLIBackups(dest)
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

func moveExistingCLIToBackup(dest string) (string, error) {
	primary := dest + ".old"
	err := cliInstallRename(dest, primary)
	if err == nil {
		return primary, nil
	}
	// If dest.old is still mapped by an earlier running CLI process, move dest
	// aside to a unique backup path so the new version can still be promoted.
	if _, statErr := os.Lstat(primary); statErr == nil {
		pid := os.Getpid()
		for i := 0; i < 64; i++ {
			candidate := fmt.Sprintf("%s.old-%d", dest, pid)
			if i > 0 {
				candidate = fmt.Sprintf("%s.old-%d-%d", dest, pid, i)
			}
			if _, existsErr := os.Lstat(candidate); existsErr == nil {
				continue
			}
			if fallbackErr := cliInstallRename(dest, candidate); fallbackErr == nil {
				return candidate, nil
			}
			break
		}
	}
	return "", err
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

	stage := dest + ".new-" + fmt.Sprintf("%d", os.Getpid())
	if err := stageCLIBinary(bundled, stage); err != nil {
		return err
	}

	removeStaleCLIBackups(dest)

	_, statErr := os.Lstat(dest)
	if statErr != nil && !os.IsNotExist(statErr) {
		_ = os.Remove(stage)
		return WrapAppError(ErrCodeCLIInstallFailed, "无法替换已有的 akproxy 命令", "", map[string]string{"reason": "replace"}, statErr)
	}
	hadDest := statErr == nil
	backup := ""
	if hadDest {
		backup, err = moveExistingCLIToBackup(dest)
		if err != nil {
			_ = os.Remove(stage)
			return WrapAppError(ErrCodeCLIInstallFailed, "无法替换已有的 akproxy 命令", "", map[string]string{"reason": "replace"}, err)
		}
	}

	if err := cliInstallRename(stage, dest); err != nil {
		if hadDest && backup != "" {
			_ = cliInstallRename(backup, dest)
		}
		_ = os.Remove(stage)
		return WrapAppError(ErrCodeCLIInstallFailed, "无法安装 akproxy 命令", "", map[string]string{"reason": "install"}, err)
	}

	if backup != "" {
		// Best-effort immediate removal; if a running CLI process still holds
		// backup open, subsequent startups clean it up via cleanupStaleCLIInstall.
		_ = os.Remove(backup)
	}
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
