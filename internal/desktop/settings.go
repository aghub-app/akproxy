package desktop

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/config"
)

// EnvPortKey overrides the saved listen port for this process without rewriting config.yaml.
const EnvPortKey = "AKPROXY_PORT"

// EnvPort parses AKPROXY_PORT when set. Empty means unset (0, false, nil).
func EnvPort() (int, bool, error) {
	raw := strings.TrimSpace(os.Getenv(EnvPortKey))
	if raw == "" {
		return 0, false, nil
	}
	port, err := strconv.Atoi(raw)
	if err != nil || port < 1 || port > 65535 {
		return 0, true, NewAppError(ErrCodeInvalidPort, fmt.Sprintf("%s 要填 1 到 65535 之间的端口", EnvPortKey), FixOpenSettingsService, map[string]string{"env": EnvPortKey})
	}
	return port, true, nil
}

const (
	proxySystem = "system"
	proxyCustom = "custom"

	listenLocal  = "local"
	listenAll    = "all"
	listenCustom = "custom"

	strategyRoundRobin         = "round-robin"
	strategyWeightedRoundRobin = "weighted-round-robin"
	strategyFillFirst          = "fill-first"

	defaultPort = 8317
)

// ReadService copies the 服务 page from a loaded config.
func ReadService(cfg *config.Config) ServiceSettings {
	if cfg == nil {
		return ServiceSettings{ProxyMode: proxySystem, ListenMode: listenLocal, Port: DefaultPort(), RoutingStrategy: strategyRoundRobin}
	}
	mode, custom := listenModeFromHost(cfg.Host)
	proxyURL := strings.TrimSpace(cfg.ProxyURL)
	proxyMode := proxySystem
	if proxyURL != "" {
		proxyMode = proxyCustom
	}
	strategy := cfg.Routing.Strategy
	if strategy == "" {
		strategy = strategyRoundRobin
	}
	port := cfg.Port
	if port == 0 {
		port = DefaultPort()
	}
	return ServiceSettings{
		ListenMode:      mode,
		CustomHost:      custom,
		Port:            port,
		ClientAPIKeys:   append([]string(nil), cfg.APIKeys...),
		ProxyMode:       proxyMode,
		ProxyURL:        proxyURL,
		RoutingStrategy: strategy,
		Debug:           cfg.Debug,
	}
}

// ApplyService writes the 服务 page onto cfg and pins the account directory.
func ApplyService(cfg *config.Config, in ServiceSettings, authDir string) error {
	if cfg == nil {
		return NewAppError(ErrCodeConfigRead, "没有配置", "", nil)
	}
	host, err := hostFromSettings(in)
	if err != nil {
		return err
	}
	if in.Port < 1 || in.Port > 65535 {
		return NewAppError(ErrCodeInvalidPort, "端口要在 1 到 65535 之间", FixOpenSettingsService, nil)
	}
	if !validStrategy(in.RoutingStrategy) {
		return NewAppError(ErrCodeInvalidRouting, "路由策略无效", "", nil)
	}
	keys, err := clientKeys(in.ClientAPIKeys)
	if err != nil {
		return err
	}
	proxyURL := strings.TrimSpace(in.ProxyURL)
	switch in.ProxyMode {
	case proxySystem:
		proxyURL = ""
	case proxyCustom:
		if !validProxyURL(proxyURL) {
			return invalidProxyError()
		}
	default:
		return invalidProxyError()
	}
	cfg.Host = host
	cfg.Port = in.Port
	cfg.APIKeys = keys
	cfg.ProxyURL = proxyURL
	cfg.Routing.Strategy = in.RoutingStrategy
	cfg.Debug = in.Debug
	cfg.AuthDir = authDir
	return nil
}

// CheckRunnable reports why a saved config must not be started.
func CheckRunnable(cfg *config.Config, authDir string) error {
	if err := CheckSavedFile(cfg, authDir); err != nil {
		return err
	}
	if _, set, err := EnvPort(); set && err != nil {
		return err
	}
	if cfg.Port < 1 || cfg.Port > 65535 {
		return NewAppError(ErrCodeInvalidPort, "端口要在 1 到 65535 之间", FixOpenSettingsService, nil)
	}
	if cfg.TLS.Enable && (strings.TrimSpace(cfg.TLS.Cert) == "" || strings.TrimSpace(cfg.TLS.Key) == "") {
		return NewAppError(ErrCodeTLSCertRequired, "打开 TLS 时要填写证书和私钥路径", FixOpenSettingsService, nil)
	}
	return nil
}

// CheckSavedFile rejects a config that must not be written or kept.
func CheckSavedFile(cfg *config.Config, authDir string) error {
	if cfg == nil {
		return NewAppError(ErrCodeConfigRead, "没有配置", "", nil)
	}
	if err := atLeastOneClientKey(cfg.APIKeys); err != nil {
		return err
	}
	if filepathClean(cfg.AuthDir) != filepathClean(authDir) {
		return NewAppError(ErrCodeInvalidAuthDir, "账号目录必须留在这个应用里", "", nil)
	}
	return nil
}

func atLeastOneClientKey(keys []string) error {
	for _, key := range keys {
		if strings.TrimSpace(key) != "" {
			return nil
		}
	}
	return NewAppError(ErrCodeNoClientKeys, "至少保留一把客户端密钥", FixOpenSettingsKeys, nil)
}

// SavedListen reads the listen tuple that a start would bind.
// AKPROXY_PORT takes precedence over the port stored in config.yaml.
func SavedListen(cfg *config.Config) Listen {
	listen := Listen{Port: DefaultPort()}
	if cfg != nil {
		listen = Listen{
			Host:       cfg.Host,
			Port:       cfg.Port,
			TLSEnabled: cfg.TLS.Enable,
			TLSCert:    cfg.TLS.Cert,
			TLSKey:     cfg.TLS.Key,
		}
	}
	if port, ok, err := EnvPort(); ok && err == nil {
		listen.Port = port
	}
	return listen
}

// ControlAction is the single navbar verb.
func ControlAction(running bool, bound, saved Listen) string {
	if !running {
		return "start"
	}
	if bound != saved {
		return "restart"
	}
	return "stop"
}

// ClientBaseURL is the proxy origin stored in the app config.
func ClientBaseURL(configPath string) (string, error) {
	cfg, err := loadConfig(configPath)
	if err != nil {
		return "", err
	}
	address, _ := ClientURL(SavedListen(cfg))
	if address == "" {
		return "", NewAppError(ErrCodeInvalidListenHost, "服务地址无效", FixOpenSettingsService, nil)
	}
	return address, nil
}

// ClientURL is the address a local client should call.
func ClientURL(listen Listen) (address string, allInterfaces bool) {
	scheme := "http"
	if listen.TLSEnabled {
		scheme = "https"
	}
	host := strings.TrimSpace(listen.Host)
	allInterfaces = host == "" || host == "0.0.0.0" || host == "::" || host == "[::]"
	if allInterfaces {
		host = "127.0.0.1"
	}
	return fmt.Sprintf("%s://%s:%d", scheme, host, listen.Port), allInterfaces
}

func listenModeFromHost(host string) (mode, custom string) {
	switch strings.TrimSpace(host) {
	case "", "0.0.0.0", "::", "[::]":
		return listenAll, ""
	case "127.0.0.1", "localhost":
		return listenLocal, ""
	default:
		return listenCustom, strings.TrimSpace(host)
	}
}

func hostFromSettings(in ServiceSettings) (string, error) {
	switch in.ListenMode {
	case listenLocal:
		return "127.0.0.1", nil
	case listenAll:
		return "", nil
	case listenCustom:
		host := strings.TrimSpace(in.CustomHost)
		if host == "" {
			return "", NewAppError(ErrCodeInvalidListenHost, "要填写自定义监听地址", FixOpenSettingsService, map[string]string{"reason": "empty"})
		}
		if strings.Contains(host, "://") || strings.ContainsAny(host, " /\\") {
			return "", NewAppError(ErrCodeInvalidListenHost, "监听地址无效", FixOpenSettingsService, nil)
		}
		return host, nil
	default:
		return "", NewAppError(ErrCodeInvalidListenScope, "监听范围无效", FixOpenSettingsService, nil)
	}
}

func validStrategy(value string) bool {
	switch value {
	case strategyRoundRobin, strategyWeightedRoundRobin, strategyFillFirst:
		return true
	default:
		return false
	}
}

func clientKeys(keys []string) ([]string, error) {
	out := make([]string, 0, len(keys))
	seen := map[string]struct{}{}
	for _, key := range keys {
		key = strings.TrimSpace(key)
		if key == "" {
			continue
		}
		if _, ok := seen[key]; ok {
			return nil, NewAppError(ErrCodeDuplicateClientKey, "客户端密钥不能重复", FixOpenSettingsKeys, nil)
		}
		seen[key] = struct{}{}
		out = append(out, key)
	}
	if len(out) == 0 {
		return nil, NewAppError(ErrCodeNoClientKeys, "至少保留一把客户端密钥", FixOpenSettingsKeys, nil)
	}
	return out, nil
}

func filepathClean(path string) string {
	path = strings.TrimSpace(path)
	if path == "" {
		return ""
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return path
	}
	return abs
}
