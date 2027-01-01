package control

import (
	"encoding/json"
	"net/http"
	"net/http/httptrace"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

	"akproxy/internal/desktop"
	"golang.org/x/sys/windows"
)

func TestNamedPipeAndDiscoveryDACL(t *testing.T) {
	root := t.TempDir()
	h := startIPC(t, strings.ToLower(root))
	canonical, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	want := `\\.\pipe\akproxy-` + desktop.AppName() + "-" + rootHash(canonical)
	if h.owner.Endpoint != want || pipeSecurity != "D:P(A;;GA;;;OW)" {
		t.Fatal("unexpected pipe or security descriptor")
	}
	checkIPC(t, h)
	checkLocalPing(t, root)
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

func TestWindowsHostIdentity(t *testing.T) {
	const childRoot = "AKPROXY_TEST_PIPE_CHILD_ROOT"
	if root := os.Getenv(childRoot); root != "" {
		client, err := Local(root)
		if err != nil {
			t.Fatal(err)
		}
		defer client.Close()
		if err := client.Call(t.Context(), "ping", nil, nil); err != nil {
			t.Fatal(err)
		}
		return
	}
	root := t.TempDir()
	h, err := Acquire(root, "desktop")
	if err != nil {
		t.Fatal(err)
	}
	defer h.Release()
	var received atomic.Int32
	if err := h.Serve(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		received.Add(1)
		respond(w, 200, true)
	})); err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestWindowsHostIdentity$")
	cmd.Env = append(os.Environ(), childRoot+"="+root)
	if out, err := cmd.CombinedOutput(); err != nil || received.Load() != 1 {
		t.Fatalf("cross-process ping: %v %s", err, out)
	}
	original, err := os.ReadFile(h.file)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := os.WriteFile(h.file, original, 0600); err != nil {
			t.Error(err)
		}
	}()
	for _, tc := range []struct {
		name  string
		alter func(*discovery)
	}{
		{"wrong-pid", func(d *discovery) { d.PID++ }},
		{"stale", func(d *discovery) { d.StartedAt = time.Unix(1, 0).UTC() }},
		{"missing-time", func(d *discovery) { d.StartedAt = time.Time{} }},
		{"missing-pid", func(d *discovery) { d.PID = 0 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := h.owner
			tc.alter(&d)
			raw, err := json.Marshal(d)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(h.file, raw, 0600); err != nil {
				t.Fatal(err)
			}
			var sent atomic.Bool
			ctx := httptrace.WithClientTrace(t.Context(), &httptrace.ClientTrace{
				WroteHeaders: func() { sent.Store(true) },
				WroteRequest: func(httptrace.WroteRequestInfo) { sent.Store(true) },
			})
			client, err := Local(root)
			if err == nil {
				defer client.Close()
				err = client.Call(ctx, "keys/add", Key{Value: "fixture-only"}, nil)
			}
			if err == nil || desktop.ClassifyError(err).Code != desktop.ErrCodeServiceNotRunning || sent.Load() || received.Load() != 1 {
				t.Fatalf("expected rejection before HTTP, err=%v sent=%t requests=%d", err, sent.Load(), received.Load())
			}
			t.Logf("HTTP sent=%t, additional requests=%d", sent.Load(), received.Load()-1)
			if b, e := os.ReadFile(h.file); e != nil || string(b) != string(raw) {
				t.Fatal("client modified discovery")
			}
		})
	}
}
