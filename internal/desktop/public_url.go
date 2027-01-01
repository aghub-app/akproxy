package desktop

import (
	"errors"
	"net"
	"net/url"
	"strconv"
	"strings"
)

// ParsePublicURL validates and normalizes an advertised external HTTP(S) root URL.
// A pasted client Base URL (ending in /v1) and a reverse proxy root describe the
// same deployment. On error, neither the raw input nor the url.Parse error is
// echoed so embedded credentials cannot leak into logs or stderr.
func ParsePublicURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	// Never echo the input or parser error: an invalid URL may contain credentials.
	invalid := errors.New("public URL must be an absolute HTTP(S) URL without credentials, query or fragment")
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

func parsePublicURL(raw string) (string, error) {
	return ParsePublicURL(raw)
}
