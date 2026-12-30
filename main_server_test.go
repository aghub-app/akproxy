//go:build server

package main

import (
	"bytes"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"akproxy/internal/cli"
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
