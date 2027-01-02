package control

import (
	"context"
	"errors"
	"net"
	"os"
	"time"
	"unsafe"

	"akproxy/internal/desktop"
	"github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"
)

const pipeSecurity = "D:P(A;;GA;;;OW)"

func localEndpoint(root string) string {
	return `\\.\pipe\akproxy-` + desktop.AppName() + "-" + rootHash(root)
}

func validEndpoint(root, path string) bool { return path == localEndpoint(root) }

func listenLocal(path string) (net.Listener, error) {
	return winio.ListenPipe(path, &winio.PipeConfig{SecurityDescriptor: pipeSecurity})
}

func dialLocal(ctx context.Context, d discovery) (net.Conn, error) {
	conn, err := winio.DialPipeContext(ctx, d.Endpoint)
	if err != nil {
		return nil, err
	}
	// Verify this exact connection before net/http can write even the headers.
	pipe, ok := conn.(interface{ Fd() uintptr })
	if !ok || !matchesHost(windows.Handle(pipe.Fd()), d) {
		conn.Close()
		return nil, unavailable()
	}
	return conn, nil
}

func matchesHost(pipe windows.Handle, d discovery) bool {
	var pid uint32
	if windows.GetNamedPipeServerProcessId(pipe, &pid) != nil || pid == 0 || int(pid) != d.PID || d.StartedAt.IsZero() {
		return false
	}
	process, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE, false, pid)
	if err != nil {
		return false
	}
	defer windows.CloseHandle(process)
	// A recycled PID belongs to a process born after discovery was published.
	var created, exited, kernel, user windows.Filetime
	if windows.GetProcessTimes(process, &created, &exited, &kernel, &user) != nil || time.Unix(0, created.Nanoseconds()).After(d.StartedAt) {
		return false
	}
	var token windows.Token
	if windows.OpenProcessToken(process, windows.TOKEN_QUERY, &token) != nil {
		return false
	}
	defer token.Close()
	peer, err := token.GetTokenUser()
	if err != nil {
		return false
	}
	self, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil || !peer.User.Sid.Equals(self.User.Sid) {
		return false
	}
	state, err := windows.WaitForSingleObject(process, 0)
	return err == nil && state == uint32(windows.WAIT_TIMEOUT)
}

// Apply the user DACL at creation, before any discovery data is written.
func writePrivate(path string, data []byte) error {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return err
	}
	sid := user.User.Sid.String()
	sd, err := windows.SecurityDescriptorFromString("O:" + sid + "D:P(A;;GA;;;" + sid + ")")
	if err != nil {
		return err
	}
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	sa := windows.SecurityAttributes{SecurityDescriptor: sd}
	sa.Length = uint32(unsafe.Sizeof(sa))
	h, err := windows.CreateFile(name, windows.GENERIC_WRITE, 0, &sa, windows.CREATE_NEW, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return err
	}
	f := os.NewFile(uintptr(h), path)
	_, err = f.Write(data)
	err = errors.Join(err, f.Close())
	if err != nil {
		os.Remove(path)
	}
	return err
}
