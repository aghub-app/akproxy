package desktop

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	sysproxy "github.com/mar0ls/go-sysproxy"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/proxyutil"
	"golang.org/x/net/http/httpproxy"
	"golang.org/x/sync/singleflight"
)

func invalidProxyError() error {
	// Never echo an invalid URL. It can contain proxy credentials.
	return NewAppError(ErrCodeInvalidProxyURL, "请填写有效的出站代理地址", FixOpenSettingsService, nil)
}

func validProxyURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && proxyutil.ValidRequestProxy(raw) && !strings.HasSuffix(u.Host, ":") &&
		(u.Path == "" || u.Path == "/") && !u.ForceQuery && u.RawQuery == "" && !strings.Contains(raw, "#")
}

// Concurrent quota queries should only run one set of OS lookups. Do not
// retain the result across logins or reloads, or modify the process environment.
var systemLookups singleflight.Group

func systemProxy() sysproxy.ProxyConfig {
	result, _, _ := systemLookups.Do("proxy", func() (any, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		cfg, _ := sysproxy.GetConfigContext(ctx)
		return cfg, nil
	})
	return result.(sysproxy.ProxyConfig)
}

func firstProxy(values ...string) string {
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		if !strings.Contains(value, "://") {
			value = "http://" + value
		}
		if validProxyURL(value) {
			return value
		}
	}
	return ""
}

func outboundConfig(custom string) (*httpproxy.Config, error) {
	if custom = strings.TrimSpace(custom); custom != "" {
		if !validProxyURL(custom) {
			return nil, invalidProxyError()
		}
		return &httpproxy.Config{HTTPProxy: custom, HTTPSProxy: custom}, nil
	}
	return systemProxyConfig(systemProxy), nil
}

func systemProxyConfig(lookup func() sysproxy.ProxyConfig) *httpproxy.Config {
	env := httpproxy.FromEnvironment()
	if env.CGI {
		env.HTTPProxy = ""
	}
	all := firstProxy(os.Getenv("ALL_PROXY"), os.Getenv("all_proxy"))
	plain, secure := env.HTTPProxy, env.HTTPSProxy
	if firstProxy(plain, secure, all) == "" {
		native := lookup()
		plain, secure, all = native.HTTP, native.HTTPS, native.SOCKS
		env.NoProxy += "," + strings.ReplaceAll(native.NoProxy, ";", ",")
	}
	env.HTTPProxy = firstProxy(plain, all, secure)
	env.HTTPSProxy = firstProxy(secure, all, plain)
	for _, rule := range strings.Split(env.NoProxy, ",") {
		if strings.TrimSpace(rule) == "*" {
			env.HTTPProxy, env.HTTPSProxy = "", ""
		}
	}
	return env
}

func loopback(target *url.URL) bool {
	host := strings.TrimSuffix(target.Hostname(), ".")
	return strings.EqualFold(host, "localhost") || net.ParseIP(host).IsLoopback()
}

// The updater and catalog outlive changes to config.yaml. Resolve the saved
// setting at request time, including when the embedded service is stopped.
func (p Paths) OutboundClient(timeout time.Duration) *http.Client {
	return outboundClient(timeout, func(target *url.URL) (*url.URL, error) {
		raw, err := p.savedProxy()
		if err != nil {
			return nil, err
		}
		cfg, err := outboundConfig(raw)
		if err != nil {
			return nil, err
		}
		return cfg.ProxyFunc()(target)
	})
}

func (p Paths) savedProxy() (string, error) {
	if p.Config == "" {
		return "", nil
	}
	cfg, err := loadConfig(p.Config)
	if errors.Is(err, os.ErrNotExist) { // Startup before the first config is created.
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return cfg.ProxyURL, nil
}

func outboundClient(timeout time.Duration, proxy func(*url.URL) (*url.URL, error)) *http.Client {
	transport := proxyutil.NewDirectTransport()
	transport.Proxy = func(req *http.Request) (*url.URL, error) {
		if loopback(req.URL) {
			return nil, nil
		}
		return proxy(req.URL)
	}
	return &http.Client{Timeout: timeout, Transport: transport}
}
