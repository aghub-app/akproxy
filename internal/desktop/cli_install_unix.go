//go:build !windows

package desktop

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
)

func canInstallCLI(home, bundled string) bool          { return true }
func ownsInstalledCLI(path, dest string) (bool, error) { return true, nil }

func acquireCLIPathLock(home string) (func(), error) {
	lockPath := cliPathLockPath(home)
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	for {
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX)
		if !errors.Is(err, syscall.EINTR) {
			break
		}
	}
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	return func() {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		_ = f.Close()
	}, nil
}

func installCLIBinary(bundled, dest string) error {
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return WrapAppError(ErrCodeCLIInstallFailed, "无法创建命令目录", "", map[string]string{"reason": "mkdir"}, err)
	}
	if err := os.Remove(dest); err != nil && !os.IsNotExist(err) {
		return WrapAppError(ErrCodeCLIInstallFailed, "无法替换已有的 akproxy 命令", "", map[string]string{"reason": "replace"}, err)
	}
	if err := os.Symlink(bundled, dest); err != nil {
		return WrapAppError(ErrCodeCLIInstallFailed, "无法安装 akproxy 命令", "", map[string]string{"reason": "install"}, err)
	}
	return nil
}

func ensureUserPath(home string) error {
	return ensureShellPath(home)
}

func removeUserPath(home string) error {
	return removeShellPath(home)
}

// Unix has no backup recovery outside the PATH lock.
func acquireCLIRemovalLock(string) (func(), error) { return func() {}, nil }

func recoverInstalledCLI(string) {}

func cleanupStaleCLIInstall(string) {}

func cleanupRemovedCLIInstall(string) {}
