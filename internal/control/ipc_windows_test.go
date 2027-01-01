package control

import (
	"strings"
	"testing"
	"unsafe"

	"akproxy/internal/desktop"
	"golang.org/x/sys/windows"
)

func TestNamedPipeAndDiscoveryDACL(t *testing.T) {
	root := t.TempDir()
	h := startIPC(t, root)
	want := `\\.\pipe\akproxy-` + desktop.AppName() + "-" + rootHash(root)
	if h.owner.Endpoint != want || pipeSecurity != "D:P(A;;GA;;;OW)" {
		t.Fatal("unexpected pipe or security descriptor")
	}
	checkIPC(t, h)
	info, err := windows.GetNamedSecurityInfo(h.file, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	owner, _, err := info.Owner()
	if err != nil || !owner.Equals(user.User.Sid) {
		t.Fatal("wrong discovery owner")
	}
	acl, _, err := info.DACL()
	if err != nil || acl == nil || acl.AceCount != 1 {
		t.Fatal("expected exactly one ACE", err)
	}
	var ace *windows.ACCESS_ALLOWED_ACE
	if err := windows.GetAce(acl, 0, &ace); err != nil {
		t.Fatal(err)
	}
	sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart))
	if !strings.Contains(info.String(), "D:P") || ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE || !sid.Equals(user.User.Sid) {
		t.Fatalf("unexpected DACL: %s", info.String())
	}
}
