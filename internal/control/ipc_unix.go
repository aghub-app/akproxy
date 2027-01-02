//go:build !windows

package control

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

const maxSocketPath = 100

func localEndpoint(root string) string {
	return filepath.Join(root, "control.sock")
}

func validEndpoint(root, path string) bool {
	if len(localEndpoint(root)) <= maxSocketPath {
		return path == localEndpoint(root) && ownedSocket(path)
	}
	// The host and CLI may have different TMPDIR values. The private directory
	// and the profile-specific socket name are both recorded in discovery.
	dir := filepath.Dir(path)
	if !filepath.IsAbs(path) || !strings.HasPrefix(filepath.Base(dir), "akp-") || filepath.Base(path) != rootHash(root)+".sock" {
		return false
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode().Perm() != 0700 {
		return false
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && int(stat.Uid) == os.Geteuid() && ownedSocket(path)
}

func ownedSocket(path string) bool {
	info, err := os.Lstat(path)
	if err != nil || info.Mode()&os.ModeSocket == 0 || info.Mode().Perm() != 0600 {
		return false
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && int(stat.Uid) == os.Geteuid()
}

type ownerListener struct {
	net.Listener
	privateDir string
}

func (l *ownerListener) Close() error {
	err := l.Listener.Close()
	if l.privateDir != "" && err == nil {
		return os.Remove(l.privateDir)
	}
	return err
}

// A connection can be queued before chmod. Check every accepted peer before
// handing the stream to HTTP, including connections on short profile paths.
func (l *ownerListener) Accept() (net.Conn, error) {
	for {
		conn, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		if verifiedUnixConn(conn, 0) {
			return conn, nil
		}
		conn.Close()
	}
}

func listenLocal(path string) (net.Listener, error) {
	var dir string
	if len(path) > maxSocketPath {
		tmp := os.TempDir()
		// Reserve space for the random directory, separators and socket name.
		if !filepath.IsAbs(tmp) || len(tmp) > maxSocketPath-36 {
			tmp = "/tmp"
		}
		var err error
		dir, err = os.MkdirTemp(tmp, "akp-")
		if err != nil {
			return nil, err
		}
		path = filepath.Join(dir, rootHash(filepath.Dir(path))+".sock")
	}
	l, err := bindSocket(path)
	if err != nil {
		if dir != "" {
			_ = os.Remove(dir)
		}
		return nil, err
	}
	return &ownerListener{Listener: l, privateDir: dir}, nil
}

func bindSocket(path string) (net.Listener, error) {
	// The caller holds the profile lock. Never unlink a regular file or symlink.
	if _, err := os.Lstat(path); err == nil {
		if !ownedSocket(path) {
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
	if !verifiedUnixConn(conn, d.PID) {
		conn.Close()
		return nil, unavailable()
	}
	return conn, nil
}

// A server accepts any process of the same user. Clients additionally pin the
// host PID from runtime.json before sending credentials.
func verifiedUnixConn(conn net.Conn, pid int) bool {
	raw, err := conn.(*net.UnixConn).SyscallConn()
	verified := false
	if err == nil {
		err = raw.Control(func(fd uintptr) {
			verified = matchesUnixPeer(int(fd), pid, os.Geteuid())
		})
	}
	return err == nil && verified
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
