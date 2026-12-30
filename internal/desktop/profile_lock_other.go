//go:build !windows && !unix

package desktop

import (
	"os"
	"sync"
)

var (
	otherProfileLocksMu sync.Mutex
	otherProfileLocks   = map[string]struct{}{}
)

func acquireProfileLockFile(lockPath string) (*ProfileLock, error) {
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, WrapAppError(ErrCodeConfigWrite, "打开配置锁文件失败", "", nil, err)
	}
	key := filepathClean(lockPath)
	otherProfileLocksMu.Lock()
	if _, held := otherProfileLocks[key]; held {
		otherProfileLocksMu.Unlock()
		_ = f.Close()
		return nil, ErrProfileLocked
	}
	otherProfileLocks[key] = struct{}{}
	otherProfileLocksMu.Unlock()
	return &ProfileLock{path: lockPath, file: f}, nil
}

func releaseProfileLockFile(l *ProfileLock) error {
	key := filepathClean(l.path)
	otherProfileLocksMu.Lock()
	delete(otherProfileLocks, key)
	otherProfileLocksMu.Unlock()
	if l.file == nil {
		return nil
	}
	f := l.file
	l.file = nil
	return f.Close()
}
