//go:build server

package main

import (
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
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
