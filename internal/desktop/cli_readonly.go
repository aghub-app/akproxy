package desktop

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/config"
	"gopkg.in/yaml.v3"
)

// looksLikeBcrypt mirrors the SDK's bcrypt format check (60-char $2a$/$2b$/$2y$
// hash with cost 04..31 and valid bcrypt base64 alphabet) without adding an
// external dependency to go.mod.
func looksLikeBcrypt(s string) bool {
	if len(s) != 60 || (s[:4] != "$2a$" && s[:4] != "$2b$" && s[:4] != "$2y$") || s[6] != '$' {
		return false
	}
	cost, err := strconv.Atoi(s[4:6])
	if err != nil || cost < 4 || cost > 31 {
		return false
	}
	for _, c := range s[7:] {
		if (c < 'A' || c > 'Z') && (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '.' && c != '/' {
			return false
		}
	}
	return true
}

// ParseConfigBytesQuiet parses and validates config.yaml in a single pass using
// the SDK's multi-doc YAML and non-logging startup semantic checks, without
// invoking config.ParseConfigBytes (which logs warnings to stderr) and without
// mutating disk.
func ParseConfigBytesQuiet(raw []byte) (*config.Config, error) {
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	var doc yaml.Node
	if err := dec.Decode(&doc); err != nil {
		return nil, WrapAppError(ErrCodeConfigRead, "配置无法读取", "", nil, err)
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, NewAppError(ErrCodeConfigRead, "配置无法读取", "", nil)
	}
	for {
		var extra yaml.Node
		err := dec.Decode(&extra)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, WrapAppError(ErrCodeConfigRead, "配置无法读取", "", nil, err)
		}
	}

	var cfg config.Config
	// Mirror SDK validateStartupConfig defaults required by CredentialInFlight.Validate().
	cfg.CredentialInFlight.SnapshotInterval = "2s"
	cfg.CredentialInFlight.StaleAfter = "10s"
	cfg.CredentialInFlight.MaxPartBytes = 256 * 1024
	cfg.CredentialInFlight.MaxPartCount = 64
	cfg.CredentialInFlight.MaxRevisionBytes = 16 * 1024 * 1024
	cfg.CredentialInFlight.MaxAggregateGroups = 100000
	cfg.CredentialInFlight.MaxDetails = 10000
	cfg.CredentialInFlight.MaxStringBytes = 256
	cfg.CredentialInFlight.StagingRetention = "1m"

	if err := doc.Content[0].Decode(&cfg); err != nil {
		return nil, WrapAppError(ErrCodeConfigRead, "配置无法读取", "", nil, err)
	}
	for _, entry := range cfg.TrustedProxies {
		if entry == "" || strings.TrimSpace(entry) != entry {
			return nil, NewAppError(ErrCodeConfigRead, "配置无法读取", "", nil)
		}
		if net.ParseIP(entry) == nil {
			if _, _, err := net.ParseCIDR(entry); err != nil {
				return nil, WrapAppError(ErrCodeConfigRead, "配置无法读取", "", nil, err)
			}
		}
	}
	cfg.CredentialConcurrency = cfg.CredentialConcurrency.WithDefaults()
	if err := cfg.CredentialInFlight.Validate(); err != nil {
		return nil, WrapAppError(ErrCodeConfigRead, "配置无法读取", "", nil, err)
	}
	if err := cfg.ValidateCredentialWeights(); err != nil {
		return nil, WrapAppError(ErrCodeConfigRead, "配置无法读取", "", nil, err)
	}
	if err := cfg.Codex.LiveMediaRelay.Validate(); err != nil {
		return nil, WrapAppError(ErrCodeConfigRead, "配置无法读取", "", nil, err)
	}
	if err := cfg.Antigravity.Validate(); err != nil {
		return nil, WrapAppError(ErrCodeConfigRead, "配置无法读取", "", nil, err)
	}
	if err := cfg.Meta.Validate(); err != nil {
		return nil, WrapAppError(ErrCodeConfigRead, "配置无法读取", "", nil, err)
	}
	cfg.KVStore.ThoughtSignatureTTL = strings.TrimSpace(cfg.KVStore.ThoughtSignatureTTL)
	cfg.KVStore.SyncMode = strings.ToLower(strings.TrimSpace(cfg.KVStore.SyncMode))
	cfg.KVStore.SyncInterval = strings.TrimSpace(cfg.KVStore.SyncInterval)
	if err := cfg.KVStore.Validate(); err != nil {
		return nil, WrapAppError(ErrCodeConfigRead, "配置无法读取", "", nil, err)
	}
	if secret := cfg.RemoteManagement.SecretKey; len(secret) > 72 && !looksLikeBcrypt(secret) {
		return nil, NewAppError(ErrCodeConfigRead, "配置无法读取", "", nil)
	}
	cfg.NormalizePluginsConfig()
	cfg.NormalizeClaudeConfig()
	if err := cfg.ResolvePluginsDir(); err != nil && cfg.Plugins.Enabled {
		return nil, WrapAppError(ErrCodeConfigRead, "配置无法读取", "", nil, err)
	}
	return &cfg, nil
}

// ValidateSavedConfig runs pure read-only desktop service and startup invariant
// checks against a parsed config.yaml, reusing hostFromSettings, clientKeys,
// CheckSavedFile, validProxyURL, and validStrategy.
func ValidateSavedConfig(cfg *config.Config, authDir string) error {
	if cfg == nil {
		return NewAppError(ErrCodeConfigRead, "没有配置", "", nil)
	}
	svc := ReadService(cfg)
	host, err := hostFromSettings(svc)
	if err != nil {
		return err
	}
	if err := validateListenHostSyntax(host); err != nil {
		return err
	}
	if cfg.Port < 1 || cfg.Port > 65535 {
		return NewAppError(ErrCodeInvalidPort, "端口要在 1 到 65535 之间", FixOpenSettingsService, nil)
	}
	if cfg.TLS.Enable && (strings.TrimSpace(cfg.TLS.Cert) == "" || strings.TrimSpace(cfg.TLS.Key) == "") {
		return NewAppError(ErrCodeTLSCertRequired, "打开 TLS 时要填写证书和私钥路径", FixOpenSettingsService, nil)
	}
	if _, err := clientKeys(cfg.APIKeys); err != nil {
		return err
	}
	if err := CheckSavedFile(cfg, authDir); err != nil {
		return err
	}
	if rawProxy := strings.TrimSpace(cfg.ProxyURL); rawProxy != "" && !validProxyURL(rawProxy) {
		return invalidProxyError()
	}
	if strat := strings.TrimSpace(cfg.Routing.Strategy); strat != "" && !validStrategy(strat) {
		return NewAppError(ErrCodeInvalidRouting, "路由策略无效", "", nil)
	}
	return nil
}

func validateListenHostSyntax(raw string) error {
	host := strings.TrimSpace(raw)
	if host == "" {
		return nil
	}
	if strings.Contains(host, "://") || strings.ContainsAny(host, " \t\r\n/@?#\\") {
		return NewAppError(ErrCodeInvalidListenHost, "监听地址无效", FixOpenSettingsService, nil)
	}
	if strings.HasPrefix(host, "[") || strings.HasSuffix(host, "]") {
		if !strings.HasPrefix(host, "[") || !strings.HasSuffix(host, "]") {
			return NewAppError(ErrCodeInvalidListenHost, "监听地址无效", FixOpenSettingsService, nil)
		}
		inner := host[1 : len(host)-1]
		if !strings.Contains(inner, ":") || net.ParseIP(inner) == nil {
			return NewAppError(ErrCodeInvalidListenHost, "监听地址无效", FixOpenSettingsService, nil)
		}
		return nil
	}
	if strings.Contains(host, ":") && net.ParseIP(host) == nil {
		return NewAppError(ErrCodeInvalidListenHost, "监听地址无效", FixOpenSettingsService, nil)
	}
	return nil
}

// ReadConfigQuiet reads and validates config.yaml purely read-only.
func ReadConfigQuiet(configPath string) (*config.Config, error) {
	raw, err := os.ReadFile(configPath)
	if err != nil {
		return nil, WrapAppError(ErrCodeConfigRead, "配置无法读取", "", nil, err)
	}
	return ParseConfigBytesQuiet(raw)
}

// ValidProxyURL validates a custom outbound proxy URL using the desktop rule set.
func ValidProxyURL(raw string) bool {
	return validProxyURL(strings.TrimSpace(raw))
}

// ValidRoutingStrategy reports whether strategy is a supported routing mode.
func ValidRoutingStrategy(strategy string) bool {
	return validStrategy(strings.TrimSpace(strategy))
}

// SupportedCodingAgents returns the canonical ordered list of supported coding agents.
func SupportedCodingAgents() []string {
	out := make([]string, len(supportedCodingAgents))
	copy(out, supportedCodingAgents)
	return out
}

// SourcesReadOnlySnapshot describes sources.json without mutating disk (even on legacy v1).
type SourcesReadOnlySnapshot struct {
	Present      bool
	RawVersion   int
	LegacyV1     bool
	CustomCount  int
	KeyPlanCount int
	TotalCount   int
}

// ReadSourcesSnapshot decodes sources.json into its in-memory v2 view with zero writes.
func ReadSourcesSnapshot(paths Paths) (SourcesReadOnlySnapshot, error) {
	sourcesPath := filepath.Join(paths.Root, "sources.json")
	raw, err := os.ReadFile(sourcesPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return SourcesReadOnlySnapshot{Present: false, RawVersion: 2}, nil
		}
		return SourcesReadOnlySnapshot{Present: true}, WrapAppError(ErrCodeConfigRead, "读取 API 上游列表失败", "", map[string]string{"resource": "sources"}, err)
	}

	var header struct {
		Version int `json:"version"`
	}
	_ = json.Unmarshal(raw, &header)

	rt := &Runtime{paths: paths}
	file, upgraded, decErr := rt.decodeSourcesLocked()
	if decErr != nil {
		return SourcesReadOnlySnapshot{
			Present:    true,
			RawVersion: header.Version,
		}, decErr
	}

	snap := SourcesReadOnlySnapshot{
		Present:    true,
		RawVersion: header.Version,
		LegacyV1:   upgraded,
		TotalCount: len(file.Sources),
	}
	for _, rec := range file.Sources {
		if rec.Page == pageCustom {
			snap.CustomCount++
		} else if defaultRegistry.isAPISourcePage(rec.Page) {
			snap.KeyPlanCount++
		}
	}
	return snap, nil
}

// AccountReadOnlyItem is a sanitized read-only view of one OAuth/device account.
type AccountReadOnlyItem struct {
	Service string
	ID      string
	Label   string
}

// AccountsReadOnlySnapshot summarizes auths/ records without creating or mutating directories.
type AccountsReadOnlySnapshot struct {
	AuthDirExists bool
	OAuthCount    int
	ByService     map[string]int
	Accounts      []AccountReadOnlyItem
}

// ReadAccountsSnapshot lists saved OAuth/device accounts purely read-only.
func ReadAccountsSnapshot(paths Paths) (AccountsReadOnlySnapshot, error) {
	snap := AccountsReadOnlySnapshot{
		ByService: map[string]int{},
	}
	if strings.TrimSpace(paths.Auth) == "" {
		return snap, nil
	}
	info, err := os.Stat(paths.Auth)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return snap, nil
		}
		return snap, WrapAppError(ErrCodeAccountReadFailed, "读取账号失败", "", nil, err)
	}
	if !info.IsDir() {
		return snap, NewAppError(ErrCodeAccountReadFailed, "读取账号失败", "", nil)
	}
	snap.AuthDirExists = true

	rt := &Runtime{paths: paths}
	grouped, err := rt.SubscriptionAccounts()
	if err != nil {
		return snap, err
	}
	for _, svc := range defaultRegistry.ordered {
		list := grouped[svc.id]
		if len(list) == 0 {
			continue
		}
		snap.ByService[svc.id] = len(list)
		snap.OAuthCount += len(list)
		for _, acct := range list {
			snap.Accounts = append(snap.Accounts, AccountReadOnlyItem{
				Service: svc.id,
				ID:      acct.ID,
				Label:   acct.Label,
			})
		}
	}
	return snap, nil
}

// OutboundProxySnapshot summarizes the configured and effective outbound proxy without exposing credentials.
type OutboundProxySnapshot struct {
	Mode           string // "system" or "custom"
	Valid          bool
	ConfiguredURL  string // Redacted configured URL (empty for system or invalid URL)
	EffectiveHTTP  string // Redacted effective HTTP proxy (empty if direct)
	EffectiveHTTPS string // Redacted effective HTTPS proxy (empty if direct)
	Direct         bool
	LoopbackBypass bool
}

// RedactProxyURL removes userinfo credentials from a valid proxy URL.
// If the input is not a valid proxy URL, it returns empty string so raw credentials cannot leak.
func RedactProxyURL(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || !validProxyURL(trimmed) {
		return ""
	}
	u, err := url.Parse(trimmed)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return ""
	}
	if u.User != nil {
		return u.Scheme + "://[REDACTED]@" + u.Host + u.Path
	}
	return u.Scheme + "://" + u.Host + u.Path
}

// InspectOutboundProxy inspects outbound proxy configuration using desktop's exact rules.
// When includeSystem is true and rawProxyURL is empty, it resolves env/OS proxy settings
// without making network requests.
func InspectOutboundProxy(rawProxyURL string, includeSystem bool) OutboundProxySnapshot {
	trimmed := strings.TrimSpace(rawProxyURL)
	if trimmed != "" {
		if !validProxyURL(trimmed) {
			return OutboundProxySnapshot{
				Mode:           proxyCustom,
				Valid:          false,
				LoopbackBypass: true,
			}
		}
		redacted := RedactProxyURL(trimmed)
		return OutboundProxySnapshot{
			Mode:           proxyCustom,
			Valid:          true,
			ConfiguredURL:  redacted,
			EffectiveHTTP:  redacted,
			EffectiveHTTPS: redacted,
			Direct:         false,
			LoopbackBypass: true,
		}
	}

	snap := OutboundProxySnapshot{
		Mode:           proxySystem,
		Valid:          true,
		Direct:         true,
		LoopbackBypass: true,
	}
	if !includeSystem {
		return snap
	}
	cfg := systemProxyConfig(systemProxy)
	snap.EffectiveHTTP = RedactProxyURL(cfg.HTTPProxy)
	snap.EffectiveHTTPS = RedactProxyURL(cfg.HTTPSProxy)
	snap.Direct = snap.EffectiveHTTP == "" && snap.EffectiveHTTPS == ""
	return snap
}

// CLIInstallSnapshot reports read-only CLI installation and PATH visibility status.
type CLIInstallSnapshot struct {
	AppName        string
	BinDir         string
	CommandPath    string
	MarkerPath     string
	Installed      bool
	BrokenSymlink  bool
	MarkerPresent  bool
	InPATH         bool
	ResolvedOnPATH string
}

// InspectCLIInstall inspects ~/.local/bin/<AppName> and process PATH purely read-only.
func InspectCLIInstall(home string) CLIInstallSnapshot {
	appName := AppName()
	snap := CLIInstallSnapshot{
		AppName: appName,
	}
	if resolved, err := exec.LookPath(appName); err == nil {
		snap.ResolvedOnPATH = resolved
	}
	home = strings.TrimSpace(home)
	if home == "" {
		return snap
	}
	snap.BinDir = cliBinDir(home)
	snap.CommandPath = cliCommandPath(home)
	snap.MarkerPath = cliMarkerPath(home)
	snap.InPATH = pathHasDir(os.Getenv("PATH"), snap.BinDir)

	if linfo, err := os.Lstat(snap.CommandPath); err == nil {
		if info, statErr := os.Stat(snap.CommandPath); statErr == nil && !info.IsDir() {
			snap.Installed = true
		} else if linfo.Mode()&os.ModeSymlink != 0 {
			snap.BrokenSymlink = true
		}
	}
	if info, err := os.Stat(snap.MarkerPath); err == nil && !info.IsDir() {
		snap.MarkerPresent = true
	}
	return snap
}

// ValidateAppPrefsFile validates app.json read-only without silently swallowing corrupt JSON.
func ValidateAppPrefsFile(root string) (present bool, prefs AppPrefs, err error) {
	path := filepath.Join(root, "app.json")
	body, readErr := os.ReadFile(path)
	if readErr != nil {
		if errors.Is(readErr, os.ErrNotExist) {
			return false, DefaultAppPrefs(), nil
		}
		return true, DefaultAppPrefs(), WrapAppError(ErrCodeConfigRead, "配置无法读取", "", map[string]string{"resource": "app_prefs"}, readErr)
	}
	var obj map[string]json.RawMessage
	if jsonErr := json.Unmarshal(body, &obj); jsonErr != nil || obj == nil {
		return true, DefaultAppPrefs(), WrapAppError(ErrCodeConfigRead, "配置无法读取", "", map[string]string{"resource": "app_prefs"}, jsonErr)
	}
	parsed := DefaultAppPrefs()
	if jsonErr := json.Unmarshal(body, &parsed); jsonErr != nil {
		return true, DefaultAppPrefs(), WrapAppError(ErrCodeConfigRead, "配置无法读取", "", map[string]string{"resource": "app_prefs"}, jsonErr)
	}
	if parsed.Language != "" && parsed.Language != "system" && parsed.Language != "zh-CN" && parsed.Language != "en" {
		return true, DefaultAppPrefs(), NewAppError(ErrCodeInvalidLanguage, "界面语言无效", "", nil)
	}
	return true, NormalizeAppPrefs(parsed), nil
}

// ValidateClientKeysFile validates client_keys.json read-only without silently swallowing corrupt JSON.
func ValidateClientKeysFile(root string) (present bool, count int, err error) {
	path := filepath.Join(root, clientKeysMetaFile)
	body, readErr := os.ReadFile(path)
	if readErr != nil {
		if errors.Is(readErr, os.ErrNotExist) {
			return false, 0, nil
		}
		return true, 0, WrapAppError(ErrCodeConfigRead, "配置无法读取", "", map[string]string{"resource": "client_keys"}, readErr)
	}
	var store clientKeysStore
	if jsonErr := json.Unmarshal(body, &store); jsonErr != nil || store.Keys == nil {
		return true, 0, WrapAppError(ErrCodeConfigRead, "配置无法读取", "", map[string]string{"resource": "client_keys"}, jsonErr)
	}
	return true, len(store.Keys), nil
}
