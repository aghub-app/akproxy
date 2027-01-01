//go:build !windows && !unix

package desktop

import (
	"errors"
	"os"
	"path/filepath"
)

func writeOwnerOnlyAtomic(dest string, data []byte) error {
	dir := filepath.Dir(dest)
	base := filepath.Base(dest)

	var f *os.File
	var tmpPath string
	var err error
	for range 16 {
		suffix, randErr := randomTempSuffix()
		if randErr != nil {
			return randErr
		}
		tmpPath = filepath.Join(dir, "."+base+".tmp-"+suffix)
		f, err = os.OpenFile(tmpPath, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
		if err == nil {
			break
		}
		if !errors.Is(err, os.ErrExist) {
			return err
		}
	}
	if err != nil {
		return err
	}

	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	_, writeErr := f.Write(data)
	var syncErr error
	if writeErr == nil {
		syncErr = f.Sync()
	}
	closeErr := f.Close()
	if writeErr != nil {
		return writeErr
	}
	if syncErr != nil {
		return syncErr
	}
	if closeErr != nil {
		return closeErr
	}
	if err := os.Rename(tmpPath, dest); err != nil {
		return err
	}
	cleanup = false
	return nil
}
