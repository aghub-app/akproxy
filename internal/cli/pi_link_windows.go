//go:build windows

package cli

import (
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
)

// createDirJunction creates an NTFS directory junction at link pointing to target.
// Unlike symbolic links, directory junctions require neither Administrator rights
// nor Windows Developer Mode, and Go's os.RemoveAll deletes only the reparse point.
func createDirJunction(target, link string) error {
	absTarget, err := filepath.Abs(target)
	if err != nil {
		return err
	}
	buf, err := encodeMountPointReparseBuffer(absTarget)
	if err != nil {
		return err
	}
	if err := os.Mkdir(link, 0o700); err != nil {
		return err
	}
	linkPtr, err := windows.UTF16PtrFromString(link)
	if err != nil {
		_ = os.Remove(link)
		return err
	}
	handle, err := windows.CreateFile(
		linkPtr,
		windows.GENERIC_WRITE,
		0,
		nil,
		windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT,
		0,
	)
	if err != nil {
		_ = os.Remove(link)
		return err
	}
	var returned uint32
	ioErr := windows.DeviceIoControl(
		handle,
		windows.FSCTL_SET_REPARSE_POINT,
		&buf[0],
		uint32(len(buf)),
		nil,
		0,
		&returned,
		nil,
	)
	closeErr := windows.CloseHandle(handle)
	if ioErr != nil {
		_ = os.Remove(link)
		return ioErr
	}
	if closeErr != nil {
		_ = os.Remove(link)
		return closeErr
	}
	return nil
}
