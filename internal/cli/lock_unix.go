//go:build unix

package cli

import (
	"context"
	"errors"
	"os"
	"time"

	"golang.org/x/sys/unix"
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
	for {
		err = unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB)
		if err == nil {
			return func() {
				for {
					if uErr := unix.Flock(int(f.Fd()), unix.LOCK_UN); uErr == nil || !errors.Is(uErr, unix.EINTR) {
						break
					}
				}
				_ = f.Close()
			}, nil
		}
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if !errors.Is(err, unix.EWOULDBLOCK) && !errors.Is(err, unix.EAGAIN) {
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
