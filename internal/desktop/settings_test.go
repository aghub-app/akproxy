package desktop

import (
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/config"
)

func TestApplyServiceKeepsUnrelatedFieldsAndRejectsEmptyKeys(t *testing.T) {
	cfg := mustParse(t, `
payload:
  default:
    - models:
        - name: "gemini-2.5-pro"
      params:
        temperature: 0.2
gemini-api-key:
  - api-key: gem
    base-url: https://example.test
    models:
      - name: gemini-2.5-flash
        alias: flash
routing:
  session-affinity: true
tls:
  enable: true
  cert: /tmp/cert.pem
  key: /tmp/key.pem
remote-management:
  allow-remote: true
  secret-key: keep-me
  disable-control-panel: true
`)

	secret := cfg.RemoteManagement.SecretKey
	allowRemote := cfg.RemoteManagement.AllowRemote
	disablePanel := cfg.RemoteManagement.DisableControlPanel
	err := ApplyService(cfg, ServiceSettings{
		ListenMode:      listenLocal,
		ProxyMode:       proxySystem,
		Port:            9000,
		ClientAPIKeys:   []string{"sk-a"},
		RoutingStrategy: strategyFillFirst,
	}, "/tmp/akproxy-auths")
	if err != nil {
		t.Fatalf("save service: %v", err)
	}
	if cfg.Port != 9000 || cfg.Host != "127.0.0.1" || cfg.Routing.Strategy != strategyFillFirst {
		t.Fatalf("service fields were not applied: %+v", cfg)
	}
	if !cfg.Routing.SessionAffinity {
		t.Fatal("session affinity was cleared")
	}
	if len(cfg.Payload.Default) != 1 {
		t.Fatal("payload was cleared")
	}
	if len(cfg.GeminiKey) != 1 || cfg.GeminiKey[0].Models[0].Name != "gemini-2.5-flash" {
		t.Fatal("gemini key was changed by the service page")
	}
	if cfg.AuthDir != "/tmp/akproxy-auths" {
		t.Fatalf("auth dir = %q", cfg.AuthDir)
	}
	if !cfg.TLS.Enable || cfg.TLS.Cert != "/tmp/cert.pem" || cfg.TLS.Key != "/tmp/key.pem" {
		t.Fatalf("tls was changed by the service page: %+v", cfg.TLS)
	}
	if cfg.RemoteManagement.SecretKey != secret || cfg.RemoteManagement.AllowRemote != allowRemote || cfg.RemoteManagement.DisableControlPanel != disablePanel {
		t.Fatalf("remote management was changed: %+v", cfg.RemoteManagement)
	}

	err = ApplyService(cfg, ServiceSettings{
		ListenMode:      listenLocal,
		ProxyMode:       proxySystem,
		Port:            9000,
		RoutingStrategy: strategyRoundRobin,
	}, "/tmp/akproxy-auths")
	if err == nil || !strings.Contains(err.Error(), "客户端密钥") {
		t.Fatalf("empty client keys err = %v", err)
	}
}

func TestSaveServicePreservesHandwrittenUpstreams(t *testing.T) {
	r := newTestRuntimeWithCatalog(t, nil)
	body := defaultConfig(r.paths.Auth, "client") + `
codex-api-key:
  - api-key: codex
    base-url: https://codex.example.test
    models:
      - name: gpt-5
        alias: g5
xai-api-key:
  - api-key: grok
    base-url: https://grok.example.test
claude-api-key:
  - api-key: claude
    base-url: https://claude.example.test
gemini-api-key:
  - api-key: gemini
    base-url: https://gemini.example.test
openai-compatibility:
  - name: kimi-ai
    base-url: https://kimi.example.test
    api-key-entries:
      - api-key: kimi
        proxy-url: socks5://127.0.0.1:1080
    models:
      - name: kimi-k2
        alias: k2
`
	if err := os.WriteFile(r.paths.Config, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	before, err := loadConfig(r.paths.Config)
	if err != nil {
		t.Fatal(err)
	}
	if len(before.CodexKey) != 1 || len(before.XAIKey) != 1 || len(before.ClaudeKey) != 1 ||
		len(before.GeminiKey) != 1 || len(before.OpenAICompatibility) != 1 {
		t.Fatal("expected all five upstream types in the test config")
	}
	svc, err := r.ServiceSettings()
	if err != nil {
		t.Fatal(err)
	}
	svc.Port = 9000
	if err := r.SaveService(svc); err != nil {
		t.Fatal(err)
	}
	after, err := loadConfig(r.paths.Config)
	if err != nil {
		t.Fatal(err)
	}
	if after.Port != 9000 || !reflect.DeepEqual(before.APIKeys, after.APIKeys) ||
		!reflect.DeepEqual(before.CodexKey, after.CodexKey) || !reflect.DeepEqual(before.XAIKey, after.XAIKey) ||
		!reflect.DeepEqual(before.ClaudeKey, after.ClaudeKey) || !reflect.DeepEqual(before.GeminiKey, after.GeminiKey) ||
		!reflect.DeepEqual(before.OpenAICompatibility, after.OpenAICompatibility) {
		t.Fatal("saving the port must preserve client keys and handwritten upstreams")
	}
}

func TestControlAction(t *testing.T) {
	bound := Listen{Host: "127.0.0.1", Port: 8317}
	if ControlAction(false, bound, bound) != "start" {
		t.Fatal("stopped")
	}
	if ControlAction(true, bound, bound) != "stop" {
		t.Fatal("running unchanged")
	}
	saved := bound
	saved.Port = 9000
	if ControlAction(true, bound, saved) != "restart" {
		t.Fatal("port change")
	}
	address, all := ClientURL(Listen{Host: "", Port: 8317})
	if address != "http://127.0.0.1:8317" || !all {
		t.Fatalf("url = %s all=%v", address, all)
	}
}

func TestEnvPortOverridesSavedConfig(t *testing.T) {
	cfg := mustParse(t, "host: \"127.0.0.1\"\nport: 8317\nauth-dir: \"/tmp/auth\"\napi-keys:\n  - \"sk-client\"\n")

	t.Setenv(EnvPortKey, "9421")
	got := SavedListen(cfg)
	if got.Port != 9421 {
		t.Fatalf("SavedListen port = %d, want 9421", got.Port)
	}
	if cfg.Port != 8317 {
		t.Fatalf("SavedListen must not mutate config port, got %d", cfg.Port)
	}
	if err := CheckRunnable(cfg, "/tmp/auth"); err != nil {
		t.Fatalf("CheckRunnable with valid AKPROXY_PORT failed: %v", err)
	}

	t.Setenv(EnvPortKey, "not-a-port")
	if err := CheckRunnable(cfg, "/tmp/auth"); err == nil {
		t.Fatal("CheckRunnable should reject invalid AKPROXY_PORT")
	}
}

func mustParse(t *testing.T, body string) *config.Config {
	t.Helper()
	cfg, err := config.ParseConfigBytes([]byte(body))
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func TestServiceProxyModeRoundTrip(t *testing.T) {
	cfg := mustParse(t, defaultConfig("/auth", "client"))
	service := ReadService(cfg)
	if service.ProxyMode != "system" || service.ProxyURL != "" || ReadService(nil).ProxyMode != "system" {
		t.Fatal("initial settings must follow the system")
	}

	for _, raw := range []string{"http://127.0.0.1:7890", "https://proxy.test/", "socks5://user:pass@proxy.test:1080", "socks5h://[::1]:1080"} {
		service.ProxyMode, service.ProxyURL = "custom", "  "+raw+" "
		if err := ApplyService(cfg, service, "/auth"); err != nil {
			t.Fatal(err)
		}
		if got := ReadService(cfg); got.ProxyMode != "custom" || got.ProxyURL != raw {
			t.Fatalf("custom setting = %q, %q", got.ProxyMode, got.ProxyURL)
		}
	}
	previous := cfg.ProxyURL
	for _, invalid := range []string{"", " ", "proxy.test:7890", "http://", "http:///host", "https://:443", "ftp://example.test",
		"http://a b", "socks5://example.test:0", "http://proxy:65536", "http://proxy:", "http://proxy/path"} {
		service.ProxyURL = invalid
		if err := ApplyService(cfg, service, "/auth"); err == nil || ClassifyError(err).Code != ErrCodeInvalidProxyURL || cfg.ProxyURL != previous {
			t.Fatalf("invalid custom proxy %q: %v", invalid, err)
		}
	}
	service.ProxyMode = "invalid"
	if err := ApplyService(cfg, service, "/auth"); err == nil || cfg.ProxyURL != previous {
		t.Fatal("unknown mode accepted")
	}
	service.ProxyMode = "system"
	if err := ApplyService(cfg, service, "/auth"); err != nil || cfg.ProxyURL != "" || ReadService(cfg).ProxyMode != "system" {
		t.Fatalf("return to system: %v", err)
	}
}

func TestSettingsUseDefaultPort(t *testing.T) {
	orig := appDirName
	t.Cleanup(func() { appDirName = orig })

	t.Setenv(EnvPortKey, "")
	appDirName = "akproxy-dev"

	if got := ReadService(nil); got.Port != 18317 {
		t.Fatalf("ReadService(nil).Port = %d, want 18317", got.Port)
	}
	if got := ReadService(&config.Config{}); got.Port != 18317 {
		t.Fatalf("ReadService(zero port).Port = %d, want 18317", got.Port)
	}
	if got := SavedListen(nil); got.Port != 18317 {
		t.Fatalf("SavedListen(nil).Port = %d, want 18317", got.Port)
	}

	// AKPROXY_PORT still overrides DefaultPort() when set.
	t.Setenv(EnvPortKey, "19421")
	if got := SavedListen(nil); got.Port != 19421 {
		t.Fatalf("SavedListen(nil) with AKPROXY_PORT = %d, want 19421", got.Port)
	}
}
