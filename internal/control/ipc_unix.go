//go:build !windows

package control

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"syscall"
)

func localEndpoint(root string) string {
	path := filepath.Join(root, "control.sock")
	if len(path) > 100 {
		return filepath.Join(os.TempDir(), "akproxy-"+rootHash(root)+".sock")
	}
	return path
}

// A stale record in a shared temporary directory must never send secrets
// to a replacement socket owned by another user.
func validEndpoint(root, path string) bool {
	if path != filepath.Join(root, "control.sock") && filepath.Base(path) != "akproxy-"+rootHash(root)+".sock" {
		return false
	}
	return ownedSocket(path)
}

func ownedSocket(path string) bool {
	info, err := os.Lstat(path)
	if err != nil || info.Mode()&os.ModeSocket == 0 || info.Mode().Perm() != 0600 {
		return false
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && int(stat.Uid) == os.Geteuid()
}

func listenLocal(path string) (net.Listener, error) {
	// The caller holds the profile lock. Never unlink a regular file or symlink.
	if info, err := os.Lstat(path); err == nil {
		if info.Mode()&os.ModeSocket == 0 {
			return nil, os.ErrExist
		}
		if err = os.Remove(path); err != nil {
			return nil, err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	l, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	if err = os.Chmod(path, 0600); err != nil {
		l.Close()
		return nil, err
	}
	return l, nil
}

func dialLocal(ctx context.Context, d discovery) (net.Conn, error) {
	if d.PID <= 0 || !ownedSocket(d.Endpoint) {
		return nil, unavailable()
	}
	conn, err := (&net.Dialer{}).DialContext(ctx, "unix", d.Endpoint)
	if err != nil {
		return nil, err
	}
	// File checks alone cannot authenticate a connection after a path swap.
	raw, err := conn.(*net.UnixConn).SyscallConn()
	verified := false
	if err == nil {
		err = raw.Control(func(fd uintptr) {
			verified = matchesUnixPeer(int(fd), d.PID, os.Geteuid())
		})
	}
	if err != nil || !verified {
		conn.Close()
		return nil, unavailable()
	}
	return conn, nil
}

func writePrivate(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	err = errors.Join(err, f.Close())
	if err != nil {
		os.Remove(path)
	}
	return err
}
