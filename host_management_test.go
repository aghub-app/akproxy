package main

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"akproxy/internal/control"
	"akproxy/internal/desktop"
)

// Run under both the desktop and server build tags, without a GUI or a live proxy.
func checkHostManagementIPC(t *testing.T, newRuntime func() (*desktop.Runtime, error)) {
	t.Helper()
	root := t.TempDir()
	t.Setenv("AKPROXY_CONFIG_DIR", root)
	t.Setenv("AKPROXY_PORT", "")
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:1")
	app := NewApp()
	if err := app.acquireHostLock(); err != nil {
		t.Fatal(err)
	}
	defer app.host.Release()
	var err error
	app.desktop, err = newRuntime()
	if err != nil {
		t.Fatal(err)
	}
	defer app.ServiceShutdown()
	state := filepath.Join(root, "plugins", "state.json")
	if err := os.MkdirAll(filepath.Dir(state), 0700); err != nil {
		t.Fatal(err)
	}
	// A disabled package can be configured without loading native code.
	data := []byte(`{"Version":1,"Salt":"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=","Prefer":{},"Entries":[{"Meta":{"package":"fixture","version":"1.0.0"},"Off":true,"Options":{"hidden":"private"},"Credentials":{"id":{"token":"private"}}},{"Removed":true,"Meta":{"package":"removed"}}]}`)
	if err := app.host.Serve(app.controller()); err != nil {
		t.Fatal(err)
	}
	local, err := control.Local(root)
	if err != nil {
		t.Fatal(err)
	}
	defer local.Close()
	web := httptest.NewServer(control.RemoteAPI("test-only", app.controller()))
	defer web.Close()
	remote, err := control.Remote(web.URL, "test-only", false)
	if err != nil {
		t.Fatal(err)
	}
	defer remote.Close()
	read := func(path string) []byte {
		t.Helper()
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	checkSummary := func(want string) {
		t.Helper()
		for _, client := range []*control.Client{local, remote} {
			var raw json.RawMessage
			if err := client.Call(t.Context(), "plugins", nil, &raw); err != nil || string(raw) != want {
				t.Fatalf("unexpected plugin summary %s, err %v", raw, err)
			}
		}
	}
	checkSummary("[]")
	if _, err := os.Stat(state); !os.IsNotExist(err) {
		t.Fatal("empty query wrote plugin state")
	}
	if err := os.WriteFile(state, []byte("broken"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, client := range []*control.Client{local, remote} {
		if err := client.Call(t.Context(), "plugins", nil, nil); err == nil || desktop.ClassifyError(err).Code != desktop.ErrCodePlugin {
			t.Fatal("expected plugin storage error", err)
		}
	}
	if string(read(state)) != "broken" {
		t.Fatal("query repaired corrupt state")
	}
	if err := os.WriteFile(state, data, 0600); err != nil {
		t.Fatal(err)
	}
	const summary = `[{"package":"fixture","version":"1.0.0","enabled":false,"loaded":false}]`
	checkSummary(summary)
	bad, err := control.Remote(web.URL, "invalid", false)
	if err != nil {
		t.Fatal(err)
	}
	defer bad.Close()
	if err := bad.Call(t.Context(), "plugins", nil, nil); err == nil || desktop.ClassifyError(err).Code != "REMOTE_AUTH_FAILED" {
		t.Fatal("expected authentication failure", err)
	}
	config := app.desktop.Paths().Config
	before := read(config)
	settings := control.Settings{Values: map[string]string{"service.port": "18765"}}
	if err := local.Call(t.Context(), "settings/apply", settings, nil); err != nil {
		t.Fatal(err)
	}
	var values map[string]string
	if err := local.Call(t.Context(), "settings", nil, &values); err != nil || values["service.port"] != "18765" || bytes.Equal(before, read(config)) {
		t.Fatal("host did not persist settings", err)
	}
	before = read(config)
	change := map[string]any{"package": "fixture", "auto": false, "options": `{"flag":true}`}
	for _, tc := range []struct {
		client *control.Client
		path   string
		body   any
		code   desktop.ErrorCode
	}{
		{local, "settings/apply", control.Settings{Values: map[string]string{"service.debug": "invalid"}}, "INVALID_SETTING"},
		{local, "keys/add", json.RawMessage(`null`), "CLI_USAGE"},
		{local, "plugins/enable", map[string]string{"package": "fixture"}, "CLI_USAGE"},
		{local, "plugins/configure", map[string]any{"package": "fixture", "auto": false, "options": "[]"}, desktop.ErrCodePlugin},
		{local, "plugins/enable", map[string]any{"package": "absent", "enabled": false}, desktop.ErrCodePlugin},
		{remote, "plugins/configure", change, desktop.ErrCodeNotFound},
	} {
		err := tc.client.Call(t.Context(), tc.path, tc.body, nil)
		if err == nil || desktop.ClassifyError(err).Code != tc.code {
			t.Fatalf("%s: want %s, got %v", tc.path, tc.code, err)
		}
		if !bytes.Equal(data, read(state)) || !bytes.Equal(before, read(config)) {
			t.Fatalf("%s changed state after rejection", tc.path)
		}
	}
	if err := local.Call(t.Context(), "plugins/configure", change, nil); err != nil {
		t.Fatal(err)
	}
	checkSummary(summary)
	var disk struct {
		Entries []struct {
			Options struct{ Flag bool }
			Off     bool
		}
	}
	if json.Unmarshal(read(state), &disk) != nil || len(disk.Entries) != 2 || !disk.Entries[0].Off || !disk.Entries[0].Options.Flag {
		t.Fatal("plugin preferences not committed")
	}
}
