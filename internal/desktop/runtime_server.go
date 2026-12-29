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
	r, err := newRuntime(emit, host)
	if err != nil {
		return nil, err
	}
	r.detectAgents = func() []string { return nil }
	return r, nil
}
