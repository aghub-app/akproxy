package desktop

import (
	"strings"
	"testing"
)

func TestParsePublicURLValid(t *testing.T) {
	cases := map[string]string{
		"":                                   "",
		"  ":                                 "",
		"http://nas:18999":                   "http://nas:18999",
		" https://api.example.test/ ":        "https://api.example.test",
		"https://api.example.test/v1":        "https://api.example.test",
		"https://api.example.test/v1/":       "https://api.example.test",
		"https://api.example.test/relay/v1/": "https://api.example.test/relay",
		"http://[::1]:8317/prefix///":        "http://[::1]:8317/prefix",
		"https://example.test/a%20b/v1":      "https://example.test/a%20b",
		"http://v1/":                         "http://v1",
	}
	for input, want := range cases {
		got, err := ParsePublicURL(input)
		if err != nil || got != want {
			t.Errorf("ParsePublicURL(%q) = (%q, %v), want (%q, nil)", input, got, err, want)
		}
	}
}

func TestParsePublicURLRejectsInvalidWithoutEchoingInput(t *testing.T) {
	invalid := []string{
		"host:8317",
		"/prefix",
		"ftp://host",
		"https://",
		"http://:8317",
		"http://host:0",
		"http://host:65536",
		"http://host:",
		"https://host:secret",
		"http://[not-an-ip]",
		"http://[127.0.0.1]",
		"http://::1:8317",
		"https://host/../api",
		"https://host/./api",
		"https://host/%2e%2e",
		"https://user:secret@host",
		"https://host/?token=secret",
		"https://host/#secret",
		"https://host?",
		"https://host#",
		"https://host\\secret",
		"https://host/%xx",
	}
	for _, input := range invalid {
		got, err := ParsePublicURL(input)
		if err == nil {
			t.Errorf("ParsePublicURL(%q) = %q, nil; want error", input, got)
			continue
		}
		if strings.Contains(err.Error(), "secret") || strings.Contains(err.Error(), input) {
			t.Errorf("ParsePublicURL(%q) leaked raw input in error: %v", input, err)
		}
	}
}
