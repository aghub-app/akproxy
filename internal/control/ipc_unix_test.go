//go:build !windows

package control

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSocketLocationAndPermissions(t *testing.T) {
	// macOS test roots themselves can exceed sun_path.
	tmp, err := os.MkdirTemp("/tmp", "ak-ipc-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(tmp) })
	t.Setenv("TMPDIR", tmp)
	for _, root := range []string{filepath.Join(tmp, "short"), filepath.Join(tmp, strings.Repeat("根", 40))} {
		t.Run(filepath.Base(root), func(t *testing.T) {
			h := startIPC(t, root)
			root, err := filepath.EvalSymlinks(root)
			if err != nil {
				t.Fatal(err)
			}
			expected := filepath.Join(root, "control.sock")
			var privateDir string
			if len(expected) > 100 {
				privateDir = filepath.Dir(h.owner.Endpoint)
				info, err := os.Lstat(privateDir)
				if err != nil || !info.IsDir() || info.Mode().Perm() != 0700 || filepath.Dir(privateDir) != tmp {
					t.Fatalf("expected isolated socket directory, got %s: %v", privateDir, err)
				}
				expected = filepath.Join(privateDir, rootHash(root)+".sock")
			}
			if h.owner.Endpoint != expected {
				t.Fatalf("endpoint %s", h.owner.Endpoint)
			}
			for _, path := range []string{expected, h.file} {
				info, err := os.Lstat(path)
				if err != nil || info.Mode().Perm() != 0600 {
					t.Fatalf("owner permissions on %s: %v %v", path, info, err)
				}
			}
			checkIPC(t, h)
			h.Close()
			if privateDir != "" {
				if _, err := os.Stat(privateDir); !os.IsNotExist(err) {
					t.Fatal("private socket directory not cleaned up")
				}
				listener, err := listenLocal(localEndpoint(root))
				if err != nil {
					t.Fatal(err)
				}
				defer listener.Close()
				if filepath.Dir(listener.Addr().String()) == privateDir {
					t.Fatal("reused a predictable temporary directory")
				}
			}
			for _, path := range []string{expected, h.file} {
				if _, err := os.Stat(path); !os.IsNotExist(err) {
					t.Errorf("left %s", path)
				}
			}
		})
	}
}

func TestDoNotReplaceUnexpectedSocketFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "control.sock")
	if err := os.WriteFile(path, []byte("unrelated"), 0600); err != nil {
		t.Fatal(err)
	}
	if l, err := bindSocket(path); err == nil {
		l.Close()
		t.Fatal("replaced regular file")
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != "unrelated" {
		t.Fatal("changed unrelated file")
	}
}
