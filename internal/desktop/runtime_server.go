//go:build server

package desktop

import (
	"fmt"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
)

func NewServerRuntime(emit Emit) (*Runtime, error) {
	host := strings.TrimSpace(os.Getenv("AKPROXY_HOST"))
	if host == "" {
		host = "127.0.0.1"
	}
	if host != "localhost" && net.ParseIP(host) == nil {
		return nil, fmt.Errorf("AKPROXY_HOST must be localhost or an IP address")
	}
	publicURL, err := parsePublicURL(os.Getenv("AKPROXY_PUBLIC_URL"))
	if err != nil {
		return nil, err
	}
	r, err := newRuntime(emit, host)
	if err != nil {
		return nil, err
	}
	r.publicURL = publicURL
	r.detectAgents = func() []string { return nil }
	return r, nil
}

// A pasted client Base URL and a reverse proxy root describe the same deployment.
func parsePublicURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	// Never echo the input or parser error: an invalid URL may contain credentials.
	invalid := fmt.Errorf("AKPROXY_PUBLIC_URL must be an absolute HTTP(S) URL without credentials, query or fragment")
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" ||
		u.User != nil || strings.ContainsAny(raw, "?#\\") || strings.HasSuffix(u.Host, ":") {
		return "", invalid
	}
	if host := u.Hostname(); strings.Contains(host, ":") || strings.ContainsAny(u.Host, "[]") {
		if !strings.HasPrefix(u.Host, "[") || !strings.Contains(host, ":") || net.ParseIP(host) == nil {
			return "", invalid
		}
	}
	if port := u.Port(); port != "" {
		if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 {
			return "", invalid
		}
	}
	for segment := range strings.SplitSeq(u.Path, "/") {
		if segment == "." || segment == ".." {
			return "", invalid
		}
	}
	prefix := strings.TrimSuffix(strings.TrimRight(u.EscapedPath(), "/"), "/v1")
	return u.Scheme + "://" + u.Host + strings.TrimRight(prefix, "/"), nil
}
