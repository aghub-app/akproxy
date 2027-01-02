//go:build windows

package desktop

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// Test hooks for deterministic Windows install/rollback tests without touching HKCU.
var (
	// MoveFile refuses an occupied target, including a backup created after our check.
	cliInstallRename  = syscall.Rename
	winEnsureUserPath = func(home string) error { return updateUserPath(filepath.Join(home, ".local", "bin"), true) }
	winRemoveUserPath = func(home string) error { return updateUserPath(filepath.Join(home, ".local", "bin"), false) }
)

// A version probe executes the destination. Never probe an unowned command
// when starting from Setup's fixed installation directory.
func canInstallCLI(home, bundled string) bool {
	if !pathEqual(bundled, filepath.Join(os.Getenv("LOCALAPPDATA"), "Programs", "akproxy", "akproxy-cli.exe")) {
		return true
	}
	dest := cliCommandPath(home)
	info, err := os.Lstat(dest)
	if os.IsNotExist(err) {
		return true
	}
	if err != nil || !info.Mode().IsRegular() || !hasCLIMarker(home) {
		return false
	}
	owned, err := ownsInstalledCLI(dest, dest)
	return err == nil && owned
}

func hasCLIMarker(home string) bool {
	marker, err := os.ReadFile(cliMarkerPath(home))
	return err == nil && strings.TrimSpace(string(marker)) == cliCommandPath(home)
}

// A named stream travels with the staged file through rename and rollback.
// Bind it to this desktop and file ID: a user copy can inherit streams, too.
const cliOwnerStream = ":akproxy.cli-owner"

func cliFingerprint(path, dest string) ([]byte, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var id windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(windows.Handle(f.Fd()), &id); err != nil {
		return nil, err
	}
	h := sha256.New()
	fmt.Fprintf(h, "%s\x00%s\x00%d:%d:%d:", strings.ToLower(exe), strings.ToLower(dest), id.VolumeSerialNumber, id.FileIndexHigh, id.FileIndexLow)
	if _, err = io.Copy(h, f); err != nil {
		return nil, err
	}
	return h.Sum(nil), nil
}

func ownsInstalledCLI(path, dest string) (bool, error) {
	info, err := os.Lstat(path)
	if os.IsNotExist(err) || (err == nil && !info.Mode().IsRegular()) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	stream, err := os.Open(path + cliOwnerStream)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer stream.Close()
	want, err := io.ReadAll(io.LimitReader(stream, sha256.Size+1))
	if err != nil || len(want) != sha256.Size {
		return false, err
	}
	got, err := cliFingerprint(path, dest)
	return err == nil && bytes.Equal(got, want), err
}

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

func acquireCLIPathLock(home string) (func(), error) {
	return acquireCLIInstallLock(cliPathLockPath(home))
}

func acquireCLIRemovalLock(dest string) (func(), error) {
	return acquireCLIInstallLock(cliInstallLockPath(dest))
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

const cliBackupSlots = 64

// Match only the exact names pickBackupPath can produce for this command.
func cliBackupName(name, primary string) bool {
	if name == primary {
		return true
	}
	suffix, ok := strings.CutPrefix(name, primary+"-")
	if !ok {
		return false
	}
	pid, slot, ok := strings.Cut(suffix, "-")
	p, err := strconv.ParseUint(pid, 10, 32)
	i, slotErr := strconv.Atoi(slot)
	return ok && err == nil && p > 0 && slotErr == nil && i >= 0 && i < cliBackupSlots && suffix == fmt.Sprintf("%d-%d", p, i)
}

func cliBackups(dest string) []os.FileInfo {
	entries, err := os.ReadDir(filepath.Dir(dest))
	if err != nil {
		return nil
	}
	primary := filepath.Base(dest) + ".old"
	var backups []os.FileInfo
	for _, entry := range entries {
		if !cliBackupName(entry.Name(), primary) {
			continue
		}
		path := filepath.Join(filepath.Dir(dest), entry.Name())
		if owned, _ := ownsInstalledCLI(path, dest); !owned {
			continue
		}
		if info, err := entry.Info(); err == nil {
			backups = append(backups, info)
		}
	}
	// A running older version may still occupy .old during a later upgrade.
	sort.SliceStable(backups, func(i, j int) bool {
		return backups[i].ModTime().After(backups[j].ModTime())
	})
	return backups
}

func recoverInstalledCLI(home string) {
	dest := cliCommandPath(home)
	if _, err := os.Lstat(dest); !os.IsNotExist(err) {
		return
	}
	unlock, err := acquireCLIInstallLock(cliInstallLockPath(dest))
	if err != nil {
		return
	}
	defer unlock()
	if !hasCLIMarker(home) {
		return
	}
	for _, backup := range cliBackups(dest) {
		if _, err := os.Lstat(dest); !os.IsNotExist(err) {
			return
		}
		if cliInstallRename(filepath.Join(filepath.Dir(dest), backup.Name()), dest) == nil {
			return
		}
	}
}

func cleanupStaleCLIInstall(home string) {
	dest := cliCommandPath(home)
	if info, err := os.Lstat(dest); err != nil || !info.Mode().IsRegular() || !hasCLIMarker(home) {
		return
	}
	cleanupRemovedCLIInstall(dest)
}

func cleanupRemovedCLIInstall(dest string) {
	for _, backup := range cliBackups(dest) {
		_ = os.Remove(filepath.Join(filepath.Dir(dest), backup.Name()))
	}
}

func stageCLIBinary(bundled, stage, dest string) error {
	in, err := os.Open(bundled)
	if err != nil {
		return WrapAppError(ErrCodeCLIInstallFailed, "找不到随附的命令行程序", "", map[string]string{"reason": "missing_cli"}, err)
	}
	defer in.Close()

	out, err := os.OpenFile(stage, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o755)
	if err != nil {
		return WrapAppError(ErrCodeCLIInstallFailed, "无法安装 akproxy 命令", "", map[string]string{"reason": "install"}, err)
	}
	_, copyErr := io.Copy(out, in)
	var syncErr error
	if copyErr == nil {
		syncErr = out.Sync()
	}
	closeErr := out.Close()
	if err := errors.Join(copyErr, syncErr, closeErr); err != nil {
		_ = os.Remove(stage)
		return WrapAppError(ErrCodeCLIInstallFailed, "无法安装 akproxy 命令", "", map[string]string{"reason": "install"}, err)
	}
	proof, err := cliFingerprint(stage, dest)
	if err == nil {
		err = os.WriteFile(stage+cliOwnerStream, proof, 0600)
	}
	if err != nil {
		_ = os.Remove(stage)
		return WrapAppError(ErrCodeCLIInstallFailed, "无法标记 akproxy 命令", "", map[string]string{"reason": "install"}, err)
	}
	return nil
}

func pickBackupPath(dest string) (string, error) {
	primary := dest + ".old"
	if _, err := os.Lstat(primary); os.IsNotExist(err) {
		return primary, nil
	}
	pid := os.Getpid()
	for i := 0; i < cliBackupSlots; i++ {
		candidate := fmt.Sprintf("%s.old-%d-%d", dest, pid, i)
		if _, err := os.Lstat(candidate); os.IsNotExist(err) {
			return candidate, nil
		}
	}
	return "", fmt.Errorf("no available backup path for %s", filepath.Base(dest))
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

	stage := fmt.Sprintf("%s.new-%d", dest, os.Getpid())
	if err := stageCLIBinary(bundled, stage, dest); err != nil {
		return err
	}

	_, statErr := os.Lstat(dest)
	if statErr != nil && !os.IsNotExist(statErr) {
		_ = os.Remove(stage)
		return WrapAppError(ErrCodeCLIInstallFailed, "无法替换已有的 akproxy 命令", "", map[string]string{"reason": "replace"}, statErr)
	}
	var backup string
	if statErr == nil {
		backup, err = pickBackupPath(dest)
		if err != nil {
			_ = os.Remove(stage)
			return WrapAppError(ErrCodeCLIInstallFailed, "无法替换已有的 akproxy 命令", "", map[string]string{"reason": "replace"}, err)
		}
		if err := cliInstallRename(dest, backup); err != nil {
			_ = os.Remove(stage)
			return WrapAppError(ErrCodeCLIInstallFailed, "无法替换已有的 akproxy 命令", "", map[string]string{"reason": "replace"}, err)
		}
	}

	if err := cliInstallRename(stage, dest); err != nil {
		_ = os.Remove(stage)
		if backup != "" {
			if rbErr := cliInstallRename(backup, dest); rbErr != nil {
				return WrapAppError(ErrCodeCLIInstallFailed, "无法安装 akproxy 命令", "", map[string]string{"reason": "install"}, errors.Join(err, rbErr))
			}
		}
		return WrapAppError(ErrCodeCLIInstallFailed, "无法安装 akproxy 命令", "", map[string]string{"reason": "install"}, err)
	}

	if backup != "" {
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
	// .local/bin is shared with other tools. Only undo a PATH entry we added.
	marker := filepath.Join(dir, ".akproxy-path-added")
	if !add {
		body, err := os.ReadFile(marker)
		if err != nil || string(body) != dir {
			return nil
		}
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
	if add {
		return os.WriteFile(marker, []byte(dir), 0600)
	}
	return os.Remove(marker)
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
