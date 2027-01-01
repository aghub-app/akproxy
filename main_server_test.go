//go:build server

package main

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"akproxy/internal/cli"
	"akproxy/internal/control"
	"akproxy/internal/desktop"
)

func TestServerManagementAccess(t *testing.T) {
	t.Setenv("AKPROXY_WEB_NO_AUTH", "")
	t.Setenv("AKPROXY_WEB_TOKEN", "")
	for _, host := range []string{"", "localhost", "127.0.0.1", "::1", "[::1]"} {
		t.Setenv("WAILS_SERVER_HOST", host)
		if opts, err := serverOptions(); err != nil || opts.Assets.Middleware != nil {
			t.Fatalf("local host %q: %v", host, err)
		}
	}
	for _, host := range []string{"::", "0.0.0.0", "example.org", "192.0.2.1"} {
		t.Setenv("WAILS_SERVER_HOST", host)
		if _, err := serverOptions(); err == nil || !strings.Contains(err.Error(), "AKPROXY_WEB_TOKEN") {
			t.Fatalf("allowed %q", host)
		}
	}
	t.Setenv("AKPROXY_WEB_NO_AUTH", "1")
	if _, err := serverOptions(); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AKPROXY_WEB_TOKEN", "test-password")
	t.Setenv("AKPROXY_WEB_ORIGINS", " a.example.org, , b.example.org:443 ")
	opts, err := serverOptions()
	if err != nil || !reflect.DeepEqual(opts.Server.WebSocketOriginPatterns, []string{"a.example.org", "b.example.org:443"}) {
		t.Fatal("incorrect origin patterns", err)
	}
	h := opts.Assets.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) }))
	for _, password := range []string{"", "wrong", "test-password"} {
		req := httptest.NewRequest("POST", "/wails/runtime", nil)
		if password != "" {
			req.SetBasicAuth("any", password)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if password == "test-password" {
			if w.Code != 200 {
				t.Fatal("valid password refused")
			}
		} else if w.Code != 401 || w.Header().Get("WWW-Authenticate") != `Basic realm="akproxy"` {
			t.Fatal("incorrect challenge")
		}
	}
}

func TestServerCLIDispatch(t *testing.T) {
	prevVer := version
	prevCLIVer := cli.Version
	t.Cleanup(func() {
		version = prevVer
		cli.Version = prevCLIVer
	})
	version = "2.3.4"
	cli.Version = "dev"

	var stdout, stderr bytes.Buffer

	// Zero args falls through to Wails server mode.
	handled, code := dispatchServerArgs(nil, &stdout, &stderr, func(string) error {
		t.Fatal("device worker should not run on zero args")
		return nil
	})
	if handled || code != 0 {
		t.Fatalf("zero args = (%v, %d), want (false, 0)", handled, code)
	}

	// --device-login <provider> stays highest priority before CLI dispatch.
	var workerProvider string
	handled, code = dispatchServerArgs([]string{"--device-login", "codex"}, &stdout, &stderr, func(p string) error {
		workerProvider = p
		return nil
	})
	if !handled || code != 0 || workerProvider != "codex" {
		t.Fatalf("device-login ok = (%v, %d, %q)", handled, code, workerProvider)
	}
	handled, code = dispatchServerArgs([]string{"--device-login", "grok"}, &stdout, &stderr, func(string) error {
		return errors.New("worker boom")
	})
	if !handled || code != 1 {
		t.Fatalf("device-login fail = (%v, %d), want (true, 1)", handled, code)
	}

	// --version dispatches to CLI, syncs version, writes bare version to stdout.
	stdout.Reset()
	stderr.Reset()
	handled, code = dispatchServerArgs([]string{"--version"}, &stdout, &stderr, func(string) error {
		t.Fatal("device worker should not run for --version")
		return nil
	})
	if !handled || code != 0 || stdout.String() != "2.3.4\n" || stderr.Len() != 0 {
		t.Fatalf("--version = (%v, %d, out=%q, err=%q)", handled, code, stdout.String(), stderr.String())
	}

	// Unknown flag dispatches to CLI and returns exit code 2 on stderr.
	stdout.Reset()
	stderr.Reset()
	handled, code = dispatchServerArgs([]string{"--lang", "en", "--unknown-server-flag"}, &stdout, &stderr, func(string) error {
		t.Fatal("device worker should not run for unknown flag")
		return nil
	})
	if !handled || code != 2 || stdout.Len() != 0 || !strings.Contains(stderr.String(), "nothing was changed") {
		t.Fatalf("unknown flag = (%v, %d, out=%q, err=%q)", handled, code, stdout.String(), stderr.String())
	}

	// version --json dispatches to CLI and propagates buildRevision and server buildMode.
	prevRev := buildRevision
	prevCLICommit := cli.BuildCommit
	prevCLIMode := cli.BuildMode
	t.Cleanup(func() {
		buildRevision = prevRev
		cli.BuildCommit = prevCLICommit
		cli.BuildMode = prevCLIMode
	})
	buildRevision = "deadbeef1234"
	cli.BuildCommit = ""
	cli.BuildMode = "cli"
	stdout.Reset()
	stderr.Reset()
	handled, code = dispatchServerArgs([]string{"version", "--json"}, &stdout, &stderr, func(string) error {
		t.Fatal("device worker should not run for version")
		return nil
	})
	if !handled || code != 0 || stderr.Len() != 0 {
		t.Fatalf("version --json = (%v, %d, out=%q, err=%q)", handled, code, stdout.String(), stderr.String())
	}
	if !strings.Contains(stdout.String(), `"mode": "server"`) || !strings.Contains(stdout.String(), `"commit": "deadbeef1234"`) || !strings.Contains(stdout.String(), `"version": "2.3.4"`) {
		t.Fatalf("version --json unexpected output:\n%s", stdout.String())
	}
}

func TestServerHostLifecycleLockAndControlPlane(t *testing.T) {
	cfgBase := t.TempDir()
	for _, env := range []string{"HOME", "XDG_CONFIG_HOME", "AppData", "APPDATA"} {
		t.Setenv(env, cfgBase)
	}
	t.Setenv("AKPROXY_HOST", "127.0.0.1")
	t.Setenv("AKPROXY_PUBLIC_URL", "https://proxy.example.test/api/v1")

	app := NewApp()
	if err := app.prepareRuntime(); err != nil {
		t.Fatalf("prepareRuntime() error = %v", err)
	}
	t.Cleanup(func() { _ = app.ServiceShutdown() })

	paths := app.desktop.Paths()

	// profile.json must record ownershipProtocol: 1 while host holds .akproxy.lock.
	proto, err := desktop.ReadOwnershipProtocol(paths)
	if err != nil || proto != desktop.OwnershipProtocolVersion {
		t.Fatalf("ReadOwnershipProtocol() = (%d, %v), want (%d, nil)", proto, err, desktop.OwnershipProtocolVersion)
	}

	// Host must hold .akproxy.lock for its entire lifetime.
	if _, err := desktop.AcquireProfileLock(paths.Root); !errors.Is(err, desktop.ErrProfileLocked) {
		t.Fatalf("AcquireProfileLock while server running = %v, want ErrProfileLocked", err)
	}

	// A second server host must fail cleanly on lock acquisition.
	second := NewApp()
	if err := second.prepareRuntime(); err == nil {
		_ = second.ServiceShutdown()
		t.Fatal("expected second server host prepareRuntime() to fail while first holds .akproxy.lock")
	}

	// --device-login and CLI dispatch MUST still run unaffected while the host holds .akproxy.lock.
	var stdout, stderr bytes.Buffer
	handled, code := dispatchServerArgs([]string{"--device-login", "codex"}, &stdout, &stderr, func(p string) error {
		if p != "codex" {
			t.Fatalf("unexpected worker provider %q", p)
		}
		return nil
	})
	if !handled || code != 0 {
		t.Fatalf("dispatchServerArgs(--device-login) while locked = (%v, %d)", handled, code)
	}
	handled, code = dispatchServerArgs([]string{"--version"}, &stdout, &stderr, func(string) error { return nil })
	if !handled || code != 0 || strings.TrimSpace(stdout.String()) == "" {
		t.Fatalf("dispatchServerArgs(--version) while locked = (%v, %d, %q)", handled, code, stdout.String())
	}

	// Tier 1 control plane and runtime.json must be live and discoverable via ProbeLive.
	disc, exists, err := desktop.ReadRuntimeDiscovery(paths)
	if err != nil || !exists || disc.Mode != desktop.RuntimeModeServer {
		t.Fatalf("ReadRuntimeDiscovery() = (%+v, exists=%v, err=%v), want mode=server", disc, exists, err)
	}
	client, status, err := control.ProbeLive(context.Background(), paths)
	if err != nil {
		t.Fatalf("control.ProbeLive() error = %v", err)
	}
	defer client.CloseIdleConnections()
	if status.Mode != desktop.RuntimeModeServer || status.PublicURL != "https://proxy.example.test/api" || !status.Capabilities.SupportsRemoteLogin {
		t.Fatalf("unexpected server Tier 1 status: %+v", status)
	}

	// Graceful shutdown must stop control server, remove runtime.json, and release .akproxy.lock.
	if err := app.ServiceShutdown(); err != nil {
		t.Fatalf("ServiceShutdown() error = %v", err)
	}
	if _, exists, err := desktop.ReadRuntimeDiscovery(paths); err != nil || exists {
		t.Fatalf("runtime.json still present after shutdown: exists=%v err=%v", exists, err)
	}
	if _, _, err := control.ProbeLive(context.Background(), paths); !errors.Is(err, control.ErrControlUnavailable) {
		t.Fatalf("ProbeLive after shutdown = %v, want ErrControlUnavailable", err)
	}
	lock, err := desktop.AcquireProfileLock(paths.Root)
	if err != nil {
		t.Fatalf("AcquireProfileLock after shutdown failed: %v", err)
	}
	_ = lock.Release()
}
