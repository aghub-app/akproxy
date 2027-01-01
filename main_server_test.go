//go:build server

package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"akproxy/internal/cli"
	"akproxy/internal/control"
	"akproxy/internal/desktop"
)

func TestHostManagementIPC(t *testing.T) {
	t.Setenv("AKPROXY_HOST", "127.0.0.1")
	t.Setenv("AKPROXY_PUBLIC_URL", "")
	checkHostManagementIPC(t, func() (*desktop.Runtime, error) { return desktop.NewServerRuntime(nil) })
}

func TestServerManagementAccess(t *testing.T) {
	t.Setenv("AKPROXY_WEB_NO_AUTH", "")
	t.Setenv("AKPROXY_WEB_TOKEN", "")
	for _, host := range []string{"", "localhost", "127.0.0.1", "::1", "[::1]"} {
		t.Setenv("WAILS_SERVER_HOST", host)
		if opts, err := serverOptions(); err != nil || opts.Assets.Middleware == nil {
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

func TestServerArgumentDispatch(t *testing.T) {
	t.Setenv("AKPROXY_SERVER", "")
	t.Setenv("AKPROXY_CONFIG_DIR", filepath.Join(t.TempDir(), "absent"))
	oldMode, oldVersion, oldCommit := cli.BuildMode, cli.Version, cli.BuildCommit
	defer func() { cli.BuildMode, cli.Version, cli.BuildCommit = oldMode, oldVersion, oldCommit }()
	var out, diag bytes.Buffer
	var worker string
	dispatch := func(args ...string) (bool, int) {
		out.Reset()
		diag.Reset()
		return dispatchServerArgs(args, &out, &diag, func(id string) error {
			worker = id
			return nil
		})
	}
	if handled, code := dispatch(); handled || code != 0 {
		t.Fatal("no arguments must start the server")
	}
	if handled, code := dispatch("--device-login", "codex"); !handled || code != 0 || worker != "codex" || out.Len()+diag.Len() != 0 {
		t.Fatal("worker flag did not take priority over CLI dispatch")
	}
	if handled, code := dispatch("--version"); !handled || code != 0 || out.String() != cli.Version+"\n" {
		t.Fatal("bad server binary version")
	}
	if handled, code := dispatch("status", "--json"); !handled || code != 1 || !strings.Contains(diag.String(), "SERVICE_NOT_RUNNING") {
		t.Fatal("CLI dispatch must not start another host")
	}
	if _, err := os.Stat(os.Getenv("AKPROXY_CONFIG_DIR")); !os.IsNotExist(err) {
		t.Fatal("argument dispatch created state")
	}
}

func TestAPIPathsNeverFallThroughToSPA(t *testing.T) {
	t.Setenv("WAILS_SERVER_HOST", "0.0.0.0")
	t.Setenv("AKPROXY_WEB_NO_AUTH", "1")
	for _, token := range []string{"", "   ", "test-password"} {
		t.Setenv("AKPROXY_WEB_TOKEN", token)
		opts, err := serverOptions()
		if err != nil {
			t.Fatal(err)
		}
		handler := opts.Assets.Middleware(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
			t.Error("control request reached the SPA")
		}))
		want, code := 403, "REMOTE_API_DISABLED"
		if strings.TrimSpace(token) != "" {
			want, code = 401, "REMOTE_AUTH_FAILED"
		}
		for _, path := range []string{"/api/v1", "/api/v1/", "/api/v1/status", "/api/v1/unknown/nested", "/api/v1/keys/add"} {
			for _, method := range []string{"GET", "POST", "OPTIONS"} {
				req := httptest.NewRequest(method, path, nil)
				req.SetBasicAuth("test", "wrong")
				rec := httptest.NewRecorder()
				handler.ServeHTTP(rec, req)
				var e desktop.AppError
				if rec.Code != want || rec.Header().Get("Content-Type") != "application/json" || json.Unmarshal(rec.Body.Bytes(), &e) != nil || string(e.Code) != code {
					t.Errorf("%s %s: got %d %s", method, path, rec.Code, rec.Body.String())
				}
			}
		}
	}
}

// Exercise both transports against one running host, including the Wails
// preference callback. The data-plane proxy can be stopped throughout.
func TestControlClientsShareServerState(t *testing.T) {
	root := t.TempDir()
	t.Setenv("AKPROXY_CONFIG_DIR", root)
	t.Setenv("AKPROXY_HOST", "0.0.0.0")
	t.Setenv("AKPROXY_PUBLIC_URL", "https://proxy.example.test/external/v1")
	t.Setenv("AKPROXY_PORT", "")
	t.Setenv("AKPROXY_WEB_TOKEN", "test-password")
	t.Setenv("WAILS_SERVER_HOST", "127.0.0.1")
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:1")
	t.Setenv("NO_PROXY", "")
	app := NewApp()
	if err := app.acquireHostLock(); err != nil {
		t.Fatal(err)
	}
	defer app.host.Release()
	opts, err := serverOptionsForApp(app)
	if err != nil {
		t.Fatal(err)
	}
	app.desktop, err = desktop.NewServerRuntime(nil)
	if err != nil {
		t.Fatal(err)
	}
	defer app.ServiceShutdown()
	if err := app.host.Serve(app.controller()); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(opts.Assets.Middleware(http.NotFoundHandler()))
	defer server.Close()
	remote, err := control.Remote(server.URL, "test-password", false)
	if err != nil {
		t.Fatal(err)
	}
	defer remote.Close()
	local, err := control.Local(root)
	if err != nil {
		t.Fatal(err)
	}
	defer local.Close()
	call := func(c *control.Client, path string, input, result any) {
		t.Helper()
		if err := c.Call(t.Context(), path, input, result); err != nil {
			t.Fatal(path, err)
		}
	}
	var status control.Status
	call(local, "status", nil, &status)
	if status.Mode != "server" || status.Running || !strings.HasPrefix(status.Address, "http://127.0.0.1:") || status.PublicURL != "https://proxy.example.test/external" {
		t.Fatalf("incorrect host or client URL: %+v", status)
	}
	call(remote, "settings/apply", control.Settings{Values: map[string]string{"app.language": "en", "service.port": "18765"}}, nil)
	var settings map[string]string
	call(local, "settings", nil, &settings)
	if settings["service.port"] != "18765" || settings["app.language"] != "en" || desktop.ReadAppPrefs(root).Language != "en" {
		t.Fatal("remote settings not reflected in local state")
	}
	var key desktop.ClientKey
	call(local, "keys/add", control.Key{Label: "agent"}, &key)
	var access control.Access
	call(remote, "connect", control.Key{Ref: "agent", Reveal: true}, &access)
	if access.ClientKey != key.Value || key.Value == "" || access.BaseURL != "http://127.0.0.1:18765" || access.PublicURL != status.PublicURL {
		t.Fatal("connect did not use the host's key selection and new port")
	}
	var masked control.Access
	call(remote, "connect", control.Key{Ref: key.ID}, &masked)
	if masked.ClientKey != "" {
		t.Fatal("key returned without reveal")
	}
	call(remote, "keys/rm", control.Key{Ref: key.ID}, nil)
	var keys []desktop.ClientKey
	call(local, "keys/list", control.Key{}, &keys)
	if len(keys) != 1 || keys[0].Value != "" || keys[0].ID == key.ID {
		t.Fatal("key removal not visible over local IPC")
	}
	for _, c := range []*control.Client{local, remote} {
		var usage control.Usage
		call(c, "usage", "", &usage)
		if usage.Entries == nil || len(usage.Entries) != 0 {
			t.Fatal("empty usage must be an array")
		}
		if err := c.Call(t.Context(), "models", control.Key{}, nil); err == nil || desktop.ClassifyError(err).Code != desktop.ErrCodeServiceNotRunning {
			t.Fatal("stopped proxy returned a model catalog")
		}
		if err := c.Call(t.Context(), "keys/add", map[string]string{"typo": "unexpected"}, nil); err == nil {
			t.Fatal("unknown field silently generated a key")
		}
	}
	app.host.Close()
	if err := remote.Call(t.Context(), "keys/add", control.Key{}, nil); err == nil || desktop.ClassifyError(err).Code != desktop.ErrCodeAppNotReady {
		t.Fatal("authenticated write admitted after host shutdown", err)
	}
	if after, err := app.desktop.ClientKeys(false); err != nil || len(after) != 1 || after[0].ID != keys[0].ID {
		t.Fatal("rejected request changed client keys", err)
	}
}
