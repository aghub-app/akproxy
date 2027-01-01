//go:build unix

package desktop

import (
	"os"
	"testing"
)

func TestRuntimeDiscoveryUnixOwnerOnlyMode(t *testing.T) {
	root := t.TempDir()
	paths := ResolveDir(root)

	disc, err := NewRuntimeDiscovery("1.0.4", RuntimeModeDesktop, "127.0.0.1:51234", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := WriteRuntimeDiscovery(paths, disc); err != nil {
		t.Fatalf("WriteRuntimeDiscovery() error = %v", err)
	}
	info, err := os.Stat(RuntimeDiscoveryPath(paths))
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Fatalf("runtime.json mode = %#o, want 0600", got)
	}

	// Overwrite atomically and verify permissions remain 0600.
	disc.ControlAddr = "127.0.0.1:51235"
	if err := WriteRuntimeDiscovery(paths, disc); err != nil {
		t.Fatalf("second WriteRuntimeDiscovery() error = %v", err)
	}
	info, err = os.Stat(RuntimeDiscoveryPath(paths))
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Fatalf("overwritten runtime.json mode = %#o, want 0600", got)
	}
}
