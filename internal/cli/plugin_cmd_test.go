package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"akproxy/internal/control"
	"akproxy/internal/desktop"
)

func TestPluginListLocalSnapshot(t *testing.T) {
	t.Setenv("AKPROXY_PORT", "")
	t.Setenv("AKPROXY_LANG", "en")
	paths := setupIsolatedProfile(t, pickFreePort(t), []string{"sk-test-plugin-list"}, nil)
	var out, stderr bytes.Buffer
	run := func(args ...string) error {
		out.Reset()
		stderr.Reset()
		return Execute(&out, &stderr, args, WithPaths(paths))
	}
	if err := run("plugin", "list", "--json"); err == nil || !strings.Contains(stderr.String(), "SERVICE_NOT_RUNNING") {
		t.Fatalf("offline: %v %s", err, stderr.String())
	}
	dir := filepath.Join(paths.Root, "plugins")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	const state = `{"Version":1,"Salt":"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=","Prefer":{},"Entries":[
		{"Meta":{"package":"example","version":"1.2.3\u001b[31m"},"Off":true,"Options":{"key":"private"}},
		{"Meta":{"package":"removed"},"Removed":true}]}`
	if err := os.WriteFile(filepath.Join(dir, "state.json"), []byte(state), 0600); err != nil {
		t.Fatal(err)
	}
	rt, err := desktop.NewRuntimeWithOptions(desktop.RuntimeOptions{Paths: paths, SkipEnsure: true, DisableAgentDetect: true})
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Shutdown()
	if err := rt.Start(); err != nil {
		t.Fatal(err)
	}
	srv, err := control.NewServer(control.ServerConfig{Runtime: rt, Version: "test", Mode: desktop.RuntimeModeHeadless})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close(context.Background())
	disc, err := srv.Discovery()
	if err != nil {
		t.Fatal(err)
	}
	if err := desktop.WriteRuntimeDiscovery(paths, disc); err != nil {
		t.Fatal(err)
	}
	unauthorized, err := control.NewClient(disc.ControlAddr, strings.Repeat("x", len(disc.ControlToken)))
	if err != nil {
		t.Fatal(err)
	}
	defer unauthorized.CloseIdleConnections()
	if err := unauthorized.DoJSON(context.Background(), http.MethodGet, control.PathPlugins, nil, nil); err == nil {
		t.Fatal("plugin list accepted an invalid token")
	}
	client, err := control.NewClient(disc.ControlAddr, disc.ControlToken)
	if err != nil {
		t.Fatal(err)
	}
	defer client.CloseIdleConnections()
	var raw []map[string]any
	if err := client.DoJSON(context.Background(), http.MethodGet, control.PathPlugins, nil, &raw); err != nil || len(raw) != 1 || len(raw[0]) != 4 {
		t.Fatalf("unexpected IPC fields: %v %v", raw, err)
	}
	for _, args := range [][]string{{"plugin", "list", "--json"}, {"plugins", "--json"}} {
		if err := run(args...); err != nil {
			t.Fatalf("%v: %v %s", args, err, stderr.String())
		}
		var got PluginListDTO
		if err := json.Unmarshal(out.Bytes(), &got); err != nil || got.SchemaVersion != 1 || len(got.Plugins) != 1 || got.Plugins[0].Package != "example" || got.Plugins[0].Enabled || got.Plugins[0].Loaded {
			t.Fatalf("unexpected JSON: %s", out.String())
		}
	}
	if err := run("plugin"); err != nil || !strings.Contains(out.String(), "disabled") || strings.ContainsAny(out.String(), "\x1b") {
		t.Fatalf("human output: %v %q", err, out.String())
	}
}
