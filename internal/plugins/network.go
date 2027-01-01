package plugins

import (
	"net/http"
	"net/url"
	"strings"
)

// Magpie retains credentials within the original origin, including a
// same-host HTTP to HTTPS upgrade on the default ports.
func sameOrigin(from, to *url.URL) bool {
	if !strings.EqualFold(from.Hostname(), to.Hostname()) {
		return false
	}
	port := func(u *url.URL) string {
		if u.Port() != "" {
			return u.Port()
		}
		if u.Scheme == "https" {
			return "443"
		}
		return "80"
	}
	if from.Scheme == to.Scheme {
		return port(from) == port(to)
	}
	return from.Scheme == "http" && to.Scheme == "https" && port(from) == "80" && port(to) == "443"
}

func redirectPolicy(mode string) func(*http.Request, []*http.Request) error {
	return func(next *http.Request, via []*http.Request) error {
		if mode == "manual" || (next.URL.Scheme != "https" && next.URL.Scheme != "http") {
			return http.ErrUseLastResponse
		}
		if mode == "error" || len(via) >= 10 {
			return Denied
		}
		if sameOrigin(via[0].URL, next.URL) {
			return nil
		}
		// Bare downloads can follow a redirect to a CDN. Hand credentialed
		// redirects back to the plugin without sending any headers to that host.
		prev := via[len(via)-1]
		if prev.Body != nil && prev.Body != http.NoBody {
			return http.ErrUseLastResponse
		}
		for h := range prev.Header {
			switch strings.ToLower(h) {
			case "accept", "accept-encoding", "accept-language", "user-agent", "cache-control", "pragma", "range", "if-range", "if-none-match", "if-modified-since":
			default:
				return http.ErrUseLastResponse
			}
		}
		next.Header.Del("Referer")
		return nil
	}
}
