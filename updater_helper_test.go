//go:build !server

package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestUpdaterHelperBeforeHostLock(t *testing.T) {
	if os.Getenv("AKPROXY_TEST_HELPER") == "1" {
		main()
		return
	}
	t.Setenv("AKPROXY_CONFIG_DIR", t.TempDir())
	app := NewApp()
	if err := app.acquireHostLock(); err != nil {
		t.Fatal(err)
	}
	defer app.host.Release()
	// Missing targets cause the real Wails helper to signal an error and exit
	// before it can perform a swap or relaunch anything.
	ready := filepath.Join(t.TempDir(), "ready")
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestUpdaterHelperBeforeHostLock$")
	cmd.Env = append(os.Environ(), "AKPROXY_TEST_HELPER=1", "WAILS_UPDATER_HELPER=1",
		"WAILS_UPDATER_HELPER_TARGET=", "WAILS_UPDATER_HELPER_NEW=", "WAILS_UPDATER_HELPER_READY="+ready)
	var exit *exec.ExitError
	out, err := cmd.CombinedOutput()
	status, readErr := os.ReadFile(ready)
	if !errors.As(err, &exit) || exit.ExitCode() != 2 || readErr != nil || !strings.Contains(string(status), "missing helper target") {
		t.Fatalf("helper did not reach readiness handshake: %v, %v, %s", err, readErr, out)
	}
}
