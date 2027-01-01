package control

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"akproxy/internal/desktop"
)

func startIPC(t *testing.T, root string) *Host {
	t.Helper()
	h, err := Acquire(root, "desktop")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { h.Close(); h.Release() })
	if err = h.Serve(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != Prefix+"ping" || r.Header.Get("Authorization") != "" {
			t.Errorf("unexpected request %s", r.URL.Path)
		}
		respond(w, 200, desktop.AppName())
	})); err != nil {
		t.Fatal(err)
	}
	return h
}

func checkIPC(t *testing.T, h *Host) {
	t.Helper()
	t.Setenv("HTTP_PROXY", "http://127.0.0.1:1")
	t.Setenv("AKPROXY_WEB_TOKEN", "unrelated")
	if other, err := Acquire(filepath.Dir(h.file), "server"); err == nil {
		other.Release()
		t.Fatal("second host acquired the same directory")
	}
	raw, err := os.ReadFile(h.file)
	var fields map[string]any
	if err != nil || json.Unmarshal(raw, &fields) != nil || len(fields) != 6 || !h.mine() {
		t.Fatal("wrong discovery record", err)
	}
	checkLocalPing(t, filepath.Dir(h.file))
}

func TestLocalAlias(t *testing.T) {
	t.Chdir(t.TempDir())
	if _, err := Local("missing"); err == nil {
		t.Fatal("connected without a host")
	}
	if _, err := os.Stat("missing"); !os.IsNotExist(err) {
		t.Fatalf("discovery created root: %v", err)
	}
	startIPC(t, "profile")
	checkLocalPing(t, "profile")
	t.Run("symlink", func(t *testing.T) {
		if err := os.Symlink("profile", "alias"); err != nil {
			t.Skipf("symlink unavailable: %v", err)
		}
		checkLocalPing(t, "alias")
		startIPC(t, filepath.Join("alias", "nested"))
		checkLocalPing(t, filepath.Join("profile", "nested"))
	})
}

func checkLocalPing(t *testing.T, root string) {
	t.Helper()
	c, err := Local(root)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	var name string
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	if err = c.Call(ctx, "ping", nil, &name); err != nil || name != desktop.AppName() {
		t.Fatal("IPC roundtrip", err)
	}
}

func TestHostOwnership(t *testing.T) {
	root := t.TempDir()
	h := startIPC(t, root)
	checkIPC(t, h)
	other := h.owner
	other.StartedAt = other.StartedAt.Add(time.Second)
	raw, _ := json.Marshal(other)
	if err := os.WriteFile(h.file, raw, 0600); err != nil {
		t.Fatal(err)
	}
	h.Close()
	if h.mine() {
		t.Fatal("stale owner recognized replacement")
	}
	if _, err := os.Stat(h.file); err != nil {
		t.Fatal("removed another instance's record", err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	c, err := Local(root)
	if err == nil {
		defer c.Close()
		err = c.Call(ctx, "ping", nil, nil)
	}
	if err == nil {
		t.Fatal("stale discovery still connected")
	}
}

func TestRemoteTransport(t *testing.T) {
	for _, s := range []string{"http://example.org", "http://127.0.0.1.example.org", "https://user:pass@example.org", "http://localhost?token=example", "http://[::1]:99999", "file:///etc/hosts"} {
		if _, err := Remote(s, "", false); err == nil {
			t.Errorf("accepted %s", s)
		}
	}
	for _, s := range []string{"http://127.0.0.1", "http://localhost:8080", "http://[::1]", "https://server.example/subpath"} {
		if _, err := Remote(s, "", false); err != nil {
			t.Errorf("%s: %v", s, err)
		}
	}
	if _, err := Remote("http://example.org", "", true); err != nil {
		t.Fatal(err)
	}
	target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("followed redirect") }))
	defer target.Close()
	s := httptest.NewServer(RemoteAPI("secret", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/management/api/v1/ping" {
			t.Error(r.URL.Path)
		}
		http.Redirect(w, r, target.URL, 307)
	})))
	defer s.Close()
	c, err := Remote(s.URL+"/management/", "secret", false)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if err = c.Call(t.Context(), "ping", nil, nil); err == nil || strings.Contains(err.Error(), "secret") {
		t.Fatal("unsafe redirect result")
	}
}

func TestRemoteAuthPrecedesRouting(t *testing.T) {
	for _, tc := range []struct {
		token, password, header string
		want                    int
		code                    string
	}{
		{"", "", "", 403, "REMOTE_API_DISABLED"},
		{"   ", "abc", "Origin", 403, "REMOTE_API_DISABLED"},
		{"ok", "wrong", "", 401, "REMOTE_AUTH_FAILED"},
		{"ok", "ok", "Origin", 403, "REMOTE_FORBIDDEN"},
		{"ok", "ok", "Referer", 403, "REMOTE_FORBIDDEN"},
		{"ok", "ok", "Sec-Fetch-Mode", 403, "REMOTE_FORBIDDEN"},
		{"ok", "ok", "", 503, "APP_NOT_READY"},
	} {
		req := httptest.NewRequest("GET", Prefix+"status", nil)
		req.SetBasicAuth("ignored", tc.password)
		if tc.header != "" {
			req.Header.Set(tc.header, "x")
		}
		w := httptest.NewRecorder()
		RemoteAPI(tc.token, Handler{}).ServeHTTP(w, req)
		var appErr desktop.AppError
		if w.Code != tc.want || w.Header().Get("Content-Type") != "application/json" || json.Unmarshal(w.Body.Bytes(), &appErr) != nil || string(appErr.Code) != tc.code {
			t.Errorf("%s: %d %s", tc.code, w.Code, w.Body)
		}
	}
}
