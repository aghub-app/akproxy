//go:build unix

package desktop

import (
	"errors"
	"os"

	"golang.org/x/sys/unix"
)

func acquireProfileLockFile(lockPath string) (*ProfileLock, error) {
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, WrapAppError(ErrCodeConfigWrite, "打开配置锁文件失败", "", nil, err)
	}
	for {
		err = unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB)
		if err == nil {
			return &ProfileLock{path: lockPath, file: f}, nil
		}
		if errors.Is(err, unix.EINTR) {
			continue
		}
		_ = f.Close()
		if errors.Is(err, unix.EWOULDBLOCK) || errors.Is(err, unix.EAGAIN) {
			return nil, ErrProfileLocked
		}
		return nil, WrapAppError(ErrCodeConfigWrite, "获取配置独占锁失败", "", nil, err)
	}
}

func releaseProfileLockFile(l *ProfileLock) error {
	if l.file == nil {
		return nil
	}
	f := l.file
	l.file = nil
	var unlockErr error
	for {
		unlockErr = unix.Flock(int(f.Fd()), unix.LOCK_UN)
		if unlockErr == nil || !errors.Is(unlockErr, unix.EINTR) {
			break
		}
	}
	closeErr := f.Close()
	if unlockErr != nil {
		return unlockErr
	}
	return closeErr
}
