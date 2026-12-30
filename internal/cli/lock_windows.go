//go:build windows

package cli

import (
	"context"
	"errors"
	"os"
	"time"

	"golang.org/x/sys/windows"
)

const fileLockPollInterval = 15 * time.Millisecond

func acquireFileLockContext(ctx context.Context, lockPath string) (func(), error) {
	if ctx != nil && ctx.Err() != nil {
		return nil, interruptedError(ctx.Err())
	}
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	const flags = windows.LOCKFILE_EXCLUSIVE_LOCK | windows.LOCKFILE_FAIL_IMMEDIATELY
	for {
		var ol windows.Overlapped
		err = windows.LockFileEx(windows.Handle(f.Fd()), flags, 0, 1, 0, &ol)
		if err == nil {
			return func() {
				var uol windows.Overlapped
				_ = windows.UnlockFileEx(windows.Handle(f.Fd()), 0, 1, 0, &uol)
				_ = f.Close()
			}, nil
		}
		if !errors.Is(err, windows.ERROR_LOCK_VIOLATION) && !errors.Is(err, windows.ERROR_IO_PENDING) {
			_ = f.Close()
			return nil, err
		}
		if ctx != nil && ctx.Err() != nil {
			_ = f.Close()
			return nil, interruptedError(ctx.Err())
		}
		timer := time.NewTimer(fileLockPollInterval)
		if ctx == nil {
			<-timer.C
			continue
		}
		select {
		case <-ctx.Done():
			timer.Stop()
			_ = f.Close()
			return nil, interruptedError(ctx.Err())
		case <-timer.C:
		}
	}
}
