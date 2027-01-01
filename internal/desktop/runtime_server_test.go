//go:build server

package desktop

import (
	"strings"
	"testing"
)

func TestPublicURL(t *testing.T) {
	for input, want := range map[string]string{
		"":                                   "",
		"  ":                                 "",
		"http://nas:18999":                   "http://nas:18999",
		" https://api.example.test/ ":        "https://api.example.test",
		"https://api.example.test/relay/v1/": "https://api.example.test/relay",
		"http://[::1]:8317/prefix///":        "http://[::1]:8317/prefix",
		"https://example.test/a%20b/v1":      "https://example.test/a%20b",
		"http://v1/":                         "http://v1",
	} {
		if got, err := ParsePublicURL(input); err != nil || got != want {
			t.Errorf("ParsePublicURL(%q) = %q, %v, want %q", input, got, err, want)
		}
	}
}

func TestServerRejectsInvalidPublicURLBeforeInitialization(t *testing.T) {
	for _, name := range []string{"HOME", "XDG_CONFIG_HOME", "AppData"} {
		t.Setenv(name, t.TempDir())
	}
	t.Setenv("AKPROXY_HOST", "127.0.0.1")
	for _, input := range []string{
		"host:8317", "/prefix", "ftp://host", "https://", "http://:8317",
		"http://host:0", "http://host:65536", "http://host:", "https://host:secret",
		"http://[not-an-ip]", "http://[127.0.0.1]", "http://::1:8317", "https://host/../api", "https://host/%2e%2e",
		"https://user:secret@host", "https://host/?token=secret", "https://host/#secret",
		"https://host?", "https://host#", "https://host/%xx",
	} {
		t.Setenv("AKPROXY_PUBLIC_URL", input)
		if r, err := NewServerRuntime(nil); err == nil {
			r.Shutdown()
			t.Errorf("accepted %q", input)
		} else if !strings.Contains(err.Error(), "AKPROXY_PUBLIC_URL") || strings.Contains(err.Error(), "secret") {
			t.Errorf("expected a sanitized configuration error, got %v", err)
		}
	}
}
