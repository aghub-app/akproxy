package desktop

import (
	"strings"

	"golang.org/x/sys/windows/registry"
)

// go-sysproxy v0.6.0 shells out to reg.exe for every value. Read the same
// static WinINet settings in process so background refreshes never open consoles.
func nativeProxy() staticProxy {
	key, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Internet Settings`, registry.QUERY_VALUE)
	if err != nil {
		return staticProxy{}
	}
	defer key.Close()
	return proxyFromRegistry(key)
}

func proxyFromRegistry(key registry.Key) staticProxy {
	enabled, _, err := key.GetIntegerValue("ProxyEnable")
	if err != nil || enabled != 1 {
		return staticProxy{}
	}
	server, _, err := key.GetStringValue("ProxyServer")
	if err != nil || strings.TrimSpace(server) == "" {
		return staticProxy{}
	}
	bypass, _, _ := key.GetStringValue("ProxyOverride")
	cfg := staticProxy{NoProxy: bypass}
	if !strings.Contains(server, "=") {
		cfg.HTTP = firstProxy(server)
		cfg.HTTPS = cfg.HTTP
		return cfg
	}
	for part := range strings.SplitSeq(server, ";") {
		protocol, endpoint, ok := strings.Cut(part, "=")
		endpoint = strings.TrimSpace(endpoint)
		if !ok || endpoint == "" {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(protocol)) {
		case "http":
			cfg.HTTP = firstProxy(endpoint)
		case "https":
			// The key names the destination protocol, not the proxy transport.
			cfg.HTTPS = firstProxy(endpoint)
		case "socks":
			if !strings.Contains(endpoint, "://") {
				endpoint = "socks5://" + endpoint
			}
			cfg.SOCKS = firstProxy(endpoint)
		}
	}
	return cfg
}
