//go:build windows

package desktop

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

func currentUserOwnerOnlySD() (*windows.SECURITY_DESCRIPTOR, error) {
	tu, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return nil, err
	}
	ownerSID := tu.User.Sid
	var pinner runtime.Pinner
	defer pinner.Unpin()
	pinner.Pin(ownerSID)

	acl, err := windows.ACLFromEntries([]windows.EXPLICIT_ACCESS{
		{
			AccessPermissions: windows.GENERIC_ALL,
			AccessMode:        windows.GRANT_ACCESS,
			Inheritance:       windows.NO_INHERITANCE,
			Trustee: windows.TRUSTEE{
				TrusteeForm:  windows.TRUSTEE_IS_SID,
				TrusteeType:  windows.TRUSTEE_IS_USER,
				TrusteeValue: windows.TrusteeValueFromSID(ownerSID),
			},
		},
	}, nil)
	if err != nil {
		return nil, err
	}
	absSD, err := windows.NewSecurityDescriptor()
	if err != nil {
		return nil, err
	}
	if err := absSD.SetOwner(ownerSID, false); err != nil {
		return nil, err
	}
	if err := absSD.SetDACL(acl, true, false); err != nil {
		return nil, err
	}
	if err := absSD.SetControl(windows.SE_DACL_PROTECTED, windows.SE_DACL_PROTECTED); err != nil {
		return nil, err
	}
	return absSD.ToSelfRelative()
}

func writeOwnerOnlyAtomic(dest string, data []byte) error {
	sd, err := currentUserOwnerOnlySD()
	if err != nil {
		return err
	}

	dir := filepath.Dir(dest)
	base := filepath.Base(dest)

	var handle windows.Handle
	var tmpPath string
	sa := windows.SecurityAttributes{
		Length:             uint32(unsafe.Sizeof(windows.SecurityAttributes{})),
		SecurityDescriptor: sd,
	}

	for range 16 {
		suffix, randErr := randomTempSuffix()
		if randErr != nil {
			return randErr
		}
		tmpPath = filepath.Join(dir, "."+base+".tmp-"+suffix)
		tmpUTF16, utfErr := windows.UTF16PtrFromString(tmpPath)
		if utfErr != nil {
			return utfErr
		}
		handle, err = windows.CreateFile(
			tmpUTF16,
			windows.GENERIC_READ|windows.GENERIC_WRITE,
			0,
			&sa,
			windows.CREATE_NEW,
			windows.FILE_ATTRIBUTE_NORMAL,
			0,
		)
		if err == nil {
			break
		}
		if !errors.Is(err, windows.ERROR_FILE_EXISTS) {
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

	f := os.NewFile(uintptr(handle), tmpPath)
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

	tmpUTF16, err := windows.UTF16PtrFromString(tmpPath)
	if err != nil {
		return err
	}
	destUTF16, err := windows.UTF16PtrFromString(dest)
	if err != nil {
		return err
	}
	if err := windows.MoveFileEx(tmpUTF16, destUTF16, windows.MOVEFILE_REPLACE_EXISTING|windows.MOVEFILE_WRITE_THROUGH); err != nil {
		return err
	}
	cleanup = false
	return nil
}
