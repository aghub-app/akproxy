//go:build server

package desktop

import (
	"fmt"
	"net"
	"os"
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
	publicURL, err := ParsePublicURL(os.Getenv("AKPROXY_PUBLIC_URL"))
	if err != nil {
		return nil, fmt.Errorf("AKPROXY_PUBLIC_URL must be an absolute HTTP(S) URL without credentials, query or fragment")
	}
	r, err := newRuntime(emit, host)
	if err != nil {
		return nil, err
	}
	r.publicURL = publicURL
	r.detectAgents = func() []string { return nil }
	return r, nil
}
