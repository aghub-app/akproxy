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
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || strings.ContainsAny(raw, "?#\\") || !validHTTPAuthority(u) {
		return "", invalid
	}
	for segment := range strings.SplitSeq(u.Path, "/") {
		if segment == "." || segment == ".." {
			return "", invalid
		}
	}
	prefix := strings.TrimSuffix(strings.TrimRight(u.EscapedPath(), "/"), "/v1")
	return u.Scheme + "://" + u.Host + strings.TrimRight(prefix, "/"), nil
}

// Both callers reuse the authority in a new URL. Reject residual escapes and
// delimiters that could be interpreted differently on the next parse.
func validHTTPAuthority(u *url.URL) bool {
	host := u.Hostname()
	if u.User != nil || host == "" || strings.ContainsAny(u.Host, "%@/?#\\") || strings.HasSuffix(u.Host, ":") {
		return false
	}
	if strings.Contains(host, ":") || strings.ContainsAny(u.Host, "[]") {
		if !strings.HasPrefix(u.Host, "[") || !strings.Contains(host, ":") || net.ParseIP(host) == nil {
			return false
		}
	}
	if port := u.Port(); port != "" {
		n, err := strconv.ParseUint(port, 10, 16)
		return err == nil && n > 0
	}
	return true
}
