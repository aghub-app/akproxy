//go:build windows

package desktop

import (
	"errors"
	"os"

	"golang.org/x/sys/windows"
)

func acquireProfileLockFile(lockPath string) (*ProfileLock, error) {
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, WrapAppError(ErrCodeConfigWrite, "打开配置锁文件失败", "", nil, err)
	}
	const flags = windows.LOCKFILE_EXCLUSIVE_LOCK | windows.LOCKFILE_FAIL_IMMEDIATELY
	var ol windows.Overlapped
	if err := windows.LockFileEx(windows.Handle(f.Fd()), flags, 0, 1, 0, &ol); err != nil {
		_ = f.Close()
		if errors.Is(err, windows.ERROR_LOCK_VIOLATION) || errors.Is(err, windows.ERROR_IO_PENDING) {
			return nil, ErrProfileLocked
		}
		return nil, WrapAppError(ErrCodeConfigWrite, "获取配置独占锁失败", "", nil, err)
	}
	return &ProfileLock{path: lockPath, file: f}, nil
}

func releaseProfileLockFile(l *ProfileLock) error {
	if l.file == nil {
		return nil
	}
	f := l.file
	l.file = nil
	var ol windows.Overlapped
	unlockErr := windows.UnlockFileEx(windows.Handle(f.Fd()), 0, 1, 0, &ol)
	closeErr := f.Close()
	if unlockErr != nil {
		return unlockErr
	}
	return closeErr
}
