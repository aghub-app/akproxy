package control

import (
	"context"
	"errors"
	"net"
	"os"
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

func dialLocal(ctx context.Context, path string) (net.Conn, error) {
	return winio.DialPipeContext(ctx, path)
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
