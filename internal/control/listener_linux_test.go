package control

import (
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// Run in an isolated Linux container with permission to drop the child UID.
// Queue one connection on our own fixture before the listener starts accepting.
func TestQueuedPeerMustBeOwner(t *testing.T) {
	if path := os.Getenv("AKPROXY_TEST_QUEUE"); path != "" {
		c, err := net.Dial("unix", path)
		if err != nil {
			t.Fatal(err)
		}
		c.Close()
		return
	}
	if os.Geteuid() != 0 {
		t.Skip("requires isolated root test runner")
	}
	dir, err := os.MkdirTemp("/tmp", "ipc-owner-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(dir)
	if err := os.Chmod(dir, 0711); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "control.sock")
	l, err := listenLocal(path)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if err := os.Chmod(path, 0666); err != nil {
		t.Fatal(err)
	}
	child := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestQueuedPeerMustBeOwner$")
	child.Env = []string{"AKPROXY_TEST_QUEUE=" + path}
	child.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: 65534, Gid: 65534}}
	if out, err := child.CombinedOutput(); err != nil {
		t.Fatalf("queue fixture: %v %s", err, out)
	}
	if err := os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	owner, err := net.Dial("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Close()
	if _, err := owner.Write([]byte{1}); err != nil {
		t.Fatal(err)
	}
	first, err := l.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	first.SetReadDeadline(time.Now().Add(time.Second))
	var b [1]byte
	if _, err := first.Read(b[:]); err != nil || b[0] != 1 {
		t.Fatal("non-owner reached the HTTP listener")
	}
}
