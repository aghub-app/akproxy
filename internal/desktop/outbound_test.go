package desktop

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	sysproxy "github.com/mar0ls/go-sysproxy"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/auth"
	coreauth "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/config"
)

func proxyEnv(t *testing.T, proxy string) {
	t.Helper()
	for _, name := range []string{"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "NO_PROXY"} {
		t.Setenv(name, "")
		t.Setenv(strings.ToLower(name), "")
	}
	t.Setenv("HTTPS_PROXY", proxy)
}

func TestSystemProxySelection(t *testing.T) {
	proxyEnv(t, "")
	native := sysproxy.ProxyConfig{}
	lookup := func() sysproxy.ProxyConfig { return native }
	check := func(plain, secure string) {
		t.Helper()
		cfg := systemProxyConfig(lookup)
		if cfg.HTTPProxy != plain || cfg.HTTPSProxy != secure {
			t.Fatalf("HTTP %q, HTTPS %q, want %q, %q", cfg.HTTPProxy, cfg.HTTPSProxy, plain, secure)
		}
	}
	check("", "")
	native.SOCKS = "socks5://proxy.test:1080"
	check(native.SOCKS, native.SOCKS)
	native.HTTP = "http://plain.test:7890"
	native.HTTPS = "http://secure.test:7891"
	native.NoProxy = "*.internal.test;10.0.0.0/8"
	check(native.HTTP, native.HTTPS)
	for _, host := range []string{"api.internal.test", "10.0.1.2"} {
		u, err := systemProxyConfig(lookup).ProxyFunc()(&url.URL{Scheme: "https", Host: host})
		if err != nil || u != nil {
			t.Fatalf("native exclusion for %s: %v %v", host, u, err)
		}
	}
	t.Setenv("HTTP_PROXY", "localhost:8888")
	check("http://localhost:8888", "http://localhost:8888")
	t.Setenv("all_proxy", "socks5h://proxy.test:1080")
	check("http://localhost:8888", "socks5h://proxy.test:1080")
	t.Setenv("HTTPS_PROXY", "https://tls.test:443")
	check("http://localhost:8888", "https://tls.test:443")
	t.Setenv("NO_PROXY", "*")
	check("", "")
}

type captureProxyAuth struct {
	auth.Authenticator
	got string
}

func (a *captureProxyAuth) Login(_ context.Context, cfg *config.Config, _ *auth.LoginOptions) (*coreauth.Auth, error) {
	a.got = cfg.ProxyURL
	return nil, errors.New("stop before exchange")
}

func TestSystemAndCustomProxyProjectionAndLogin(t *testing.T) {
	const system = "http://system.test:7890"
	proxyEnv(t, system)
	r := newTestRuntimeWithCatalog(t, nil)
	route := r.subscriptions().logins["codex"]
	for _, tc := range []struct{ saved, excluded, want, login string }{
		{"", "", system, system},
		{"socks5h://proxy.test:1080", "", "socks5h://proxy.test:1080", "socks5h://proxy.test:1080"},
		{"", "auth.openai.com", system, "direct"},
		{"", "*", "", ""},
	} {
		t.Setenv("NO_PROXY", tc.excluded)
		for _, field := range []string{`proxy-url: %q`, "requests:\n  proxy-url: %q"} {
			base := strings.Replace(defaultConfig(r.paths.Auth, "client"), `proxy-url: ""`, fmt.Sprintf(field, tc.saved), 1)
			sourceWrite(t, r.paths.Config, base)
			_, cfg, err := r.project(apiSourcesFile{})
			if err != nil || cfg.ProxyURL != tc.want {
				t.Fatalf("project %s: got %v, want %q (%v)", field, cfg, tc.want, err)
			}
			spy := &captureProxyAuth{Authenticator: route.Authenticator}
			login := route
			login.Authenticator = spy
			if _, err := r.loginWithSDK(t.Context(), login, nil); err == nil || spy.got != tc.login {
				t.Fatalf("login got %q, want %q (%v)", spy.got, tc.login, err)
			}
			if !bytes.Equal([]byte(base), sourceBytes(t, r.paths.Config)) {
				t.Fatal("login or projection changed config.yaml")
			}
		}
	}
}

func TestDeviceLoginsUseOutboundProxy(t *testing.T) {
	for _, tc := range []struct{ login, mode, host string }{
		{"copilot", "system", "github.com:443"},
		{"meta", "custom", "auth.meta.com:443"},
	} {
		t.Run(tc.login, func(t *testing.T) {
			// Reject CONNECT locally, before TLS, device polling or a token exchange.
			seen := make(chan string, 1)
			mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				select {
				case seen <- req.Method + " " + req.Host:
				default:
				}
				w.WriteHeader(http.StatusForbidden)
			}))
			defer mock.Close()
			r := newTestRuntimeWithCatalog(t, nil)
			proxyEnv(t, mock.URL)
			if tc.mode == "custom" {
				t.Setenv("HTTPS_PROXY", "http://127.0.0.1:1")
				svc, err := r.ServiceSettings()
				if err != nil {
					t.Fatal(err)
				}
				svc.ProxyMode, svc.ProxyURL = tc.mode, mock.URL
				if err := r.SaveService(svc); err != nil {
					t.Fatal(err)
				}
			}
			_, err := r.loginWithSDK(t.Context(), r.subscriptions().logins[tc.login], nil)
			select {
			case got := <-seen:
				if got != "CONNECT "+tc.host || err == nil {
					t.Fatalf("unexpected proxy request %q or missing rejection: %v", got, err)
				}
			default:
				t.Fatalf("no proxy connection: %v", err)
			}
		})
	}
}

func TestProxyEndpointOverrides(t *testing.T) {
	proxyEnv(t, "https://proxy.test")
	t.Setenv("NO_PROXY", ".internal.test")
	t.Setenv("HTTP_PROXY", "http://plain.test")
	data, err := projectEffectiveConfig([]byte(`
proxy-url: ""
openai-compatibility:
  - name: local
    base-url: http://127.0.0.1:7890/v1
    api-key-entries: [{api-key: fixture}, {api-key: other, proxy-url: "http://explicit.test"}]
claude-api-key:
  - {api-key: excluded, base-url: "https://service.internal.test"}
  - {api-key: plain, base-url: "http://upstream.test"}
`), apiSourcesFile{}, "/auth", 0)
	if err != nil {
		t.Fatal(err)
	}
	cfg := mustParse(t, string(data))
	keys := cfg.OpenAICompatibility[0].APIKeyEntries
	if keys[0].ProxyURL != "direct" || keys[1].ProxyURL != "http://explicit.test" ||
		cfg.ClaudeKey[0].ProxyURL != "direct" || cfg.ClaudeKey[1].ProxyURL != "http://plain.test" {
		t.Fatal("incorrect credential overrides")
	}
}

func TestOutboundClientFollowsSavedModeAndBypassesLoopback(t *testing.T) {
	server := func(label string) *httptest.Server {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			if (label == "direct") == req.URL.IsAbs() {
				t.Errorf("unexpected request target for %s: %s", label, req.URL)
			}
			fmt.Fprint(w, label)
		}))
		t.Cleanup(s.Close)
		return s
	}
	system, custom, direct := server("system"), server("custom"), server("direct")
	proxyEnv(t, system.URL)
	r := newTestRuntimeWithCatalog(t, nil)
	client := r.probeHTTPClient()
	defer client.CloseIdleConnections()
	check := func(target, want string) {
		t.Helper()
		resp, err := client.Get(target)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		if err != nil || string(body) != want {
			t.Fatalf("got %s, want %s (%v)", body, want, err)
		}
	}
	for _, mode := range []string{"system", "custom", "system"} {
		svc, err := r.ServiceSettings()
		if err != nil {
			t.Fatal(err)
		}
		svc.ProxyMode, svc.ProxyURL = mode, custom.URL
		if err := r.SaveService(svc); err != nil {
			t.Fatal(err)
		}
		check("http://upstream.invalid/models", mode)
		check(direct.URL, "direct")
		check(strings.Replace(direct.URL, "127.0.0.1", "localhost", 1), "direct")
		saved, err := r.ServiceSettings()
		if err != nil || saved.ProxyMode != mode || (mode == "system" && saved.ProxyURL != "") {
			t.Fatalf("mode %s did not round-trip: %v", mode, err)
		}
	}
}

func TestProxyCatalogValidationAndQuotas(t *testing.T) {
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Host != "upstream.invalid" {
			t.Errorf("bad proxy request: %v", req.URL)
		}
		switch req.URL.Path {
		case "/catalog":
			fmt.Fprint(w, sampleModelsDevJSON)
		case "/usage":
			fmt.Fprint(w, `{"plan":"proxy-fixture"}`)
		default:
			http.NotFound(w, req)
		}
	}))
	defer mock.Close()
	proxyEnv(t, "http://127.0.0.1:1")
	r := newTestRuntimeWithCatalog(t, nil)
	svc, err := r.ServiceSettings()
	if err != nil {
		t.Fatal(err)
	}
	svc.ProxyMode, svc.ProxyURL = "custom", mock.URL
	if err := r.SaveService(svc); err != nil {
		t.Fatal(err)
	}
	r.catalog.sourceURL = "http://upstream.invalid/catalog"
	defer r.catalog.Stop()
	stubKeyValidation(t, "http://upstream.invalid/usage")
	if _, err := r.AddCatalogSource(pageOpenCodeGo, "fixture"); err != nil {
		t.Fatal(err)
	}
	got, err := FetchAllSubscriptionUsage(t.Context(), r.paths, pageOpenCodeGo)
	if err != nil || len(got) != 1 || got[0].Usage.Plan != "proxy-fixture" {
		t.Fatalf("CLI quota via proxy: %v %v", got, err)
	}
}

func TestProxyHotReload(t *testing.T) {
	newProxy := func(label string) *httptest.Server {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			if req.Method == "CONNECT" || req.URL.Host != "upstream.invalid" {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(w, `{"id":"test","object":"chat.completion","model":"proxy-test","choices":[{"index":0,"message":{"role":"assistant","content":"%s"},"finish_reason":"stop"}]}`, label)
		}))
		t.Cleanup(s.Close)
		return s
	}
	system, custom := newProxy("system"), newProxy("custom")
	proxyEnv(t, system.URL)
	address := sourceTestAddress(t)
	r := newTestRuntimeWithCatalog(t, nil)
	sourceWrite(t, r.paths.Config, defaultConfig(r.paths.Auth, "client")+`
openai-compatibility:
  - name: test
    base-url: http://upstream.invalid/v1
    api-key-entries: [{api-key: fixture}]
    models: [{name: proxy-test, alias: proxy-test}]
`)
	if err := r.Start(); err != nil {
		t.Fatal(err)
	}
	defer r.Shutdown()
	done := r.done
	awaitSourceModels(t, address, "client", []string{"proxy-test"}, nil)
	client := &http.Client{Timeout: time.Second, Transport: &http.Transport{}}
	defer client.CloseIdleConnections()
	for _, want := range []string{"system", "custom", "system"} {
		svc, err := r.ServiceSettings()
		if err != nil {
			t.Fatal(err)
		}
		if svc.ProxyMode != want {
			svc.ProxyMode, svc.ProxyURL = want, custom.URL
			if err := r.SaveService(svc); err != nil {
				t.Fatal(err)
			}
		}
		waitForCondition(t, 5*time.Second, func() bool {
			req, _ := http.NewRequestWithContext(t.Context(), "POST", address+"/v1/chat/completions",
				strings.NewReader(`{"model":"proxy-test","messages":[{"role":"user","content":"ping"}]}`))
			req.Header.Set("Authorization", "Bearer client")
			req.Header.Set("Content-Type", "application/json")
			resp, err := client.Do(req)
			if err != nil {
				return false
			}
			defer resp.Body.Close()
			body, _ := io.ReadAll(resp.Body)
			return resp.StatusCode == http.StatusOK && bytes.Contains(body, []byte(`"content":"`+want+`"`))
		}, "expected live CPA traffic via "+want)
		if r.done != done || bytes.Contains(sourceBytes(t, r.paths.Config), []byte(system.URL)) {
			t.Fatal("proxy change restarted the service or persisted the system address")
		}
	}
}
