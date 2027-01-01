//go:build windows

package desktop

import (
	"fmt"
	"testing"

	"golang.org/x/sys/windows"
)

func TestRuntimeDiscoveryWindowsOwnerOnlyDACL(t *testing.T) {
	root := t.TempDir()
	paths := ResolveDir(root)

	tu, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatalf("GetTokenUser() error = %v", err)
	}
	ownerSID := tu.User.Sid.String()
	// Let Windows canonicalize both descriptors. A well-known account may
	// be rendered as an SDDL alias (e.g. LA) instead of its numeric SID.
	want, err := windows.SecurityDescriptorFromString(fmt.Sprintf("O:%sD:P(A;;FA;;;%s)", ownerSID, ownerSID))
	if err != nil {
		t.Fatalf("parse expected owner-only descriptor: %v", err)
	}

	// Snapshot parent directory DACL before writing runtime.json to prove we never mutate parent ACLs.
	parentBeforeSD, err := windows.GetNamedSecurityInfo(root, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatalf("GetNamedSecurityInfo(parent before) error = %v", err)
	}
	parentBefore := parentBeforeSD.String()

	disc, err := NewRuntimeDiscovery("1.0.4", RuntimeModeDesktop, "127.0.0.1:51234", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := WriteRuntimeDiscovery(paths, disc); err != nil {
		t.Fatalf("WriteRuntimeDiscovery() error = %v", err)
	}

	assertOwnerOnly := func(label string) {
		t.Helper()
		filePath := RuntimeDiscoveryPath(paths)
		sd, err := windows.GetNamedSecurityInfo(
			filePath,
			windows.SE_FILE_OBJECT,
			windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION,
		)
		if err != nil {
			t.Fatalf("%s: GetNamedSecurityInfo() error = %v", label, err)
		}
		ctrl, _, err := sd.Control()
		if err != nil {
			t.Fatalf("%s: sd.Control() error = %v", label, err)
		}
		if ctrl&windows.SE_DACL_PROTECTED == 0 {
			t.Fatalf("%s: expected SE_DACL_PROTECTED on runtime.json, SDDL=%s", label, sd.String())
		}
		dacl, _, err := sd.DACL()
		if err != nil {
			t.Fatalf("%s: sd.DACL() error = %v", label, err)
		}
		if dacl == nil || dacl.AceCount != 1 {
			var count uint16
			if dacl != nil {
				count = dacl.AceCount
			}
			t.Fatalf("%s: expected strictly 1 ACE in runtime.json DACL, got %d (SDDL=%s)", label, count, sd.String())
		}
		if got := sd.String(); got == "" || got != want.String() {
			t.Fatalf("%s: runtime.json SDDL = %q, want %q", label, got, want.String())
		}
	}

	assertOwnerOnly("initial write")

	// Atomic replace on an existing runtime.json must preserve strict owner-only protected DACL.
	disc.ControlAddr = "127.0.0.1:51235"
	if err := WriteRuntimeDiscovery(paths, disc); err != nil {
		t.Fatalf("second WriteRuntimeDiscovery() error = %v", err)
	}
	assertOwnerOnly("atomic overwrite")

	parentAfterSD, err := windows.GetNamedSecurityInfo(root, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatalf("GetNamedSecurityInfo(parent after) error = %v", err)
	}
	if parentAfterSD.String() != parentBefore {
		t.Fatalf("parent --config-dir ACL was modified!\nbefore: %s\nafter:  %s", parentBefore, parentAfterSD.String())
	}
}
