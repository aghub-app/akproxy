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
	"regexp"
	"runtime"
	"strconv"
	"strings"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/config"
	"gopkg.in/yaml.v3"
)

var reYAMLBacktickScalar = regexp.MustCompile("`[^`]*`")

// sanitizeYAMLDecodeError strips backtick-quoted scalar values emitted by
// yaml.v3 (e.g. `cannot unmarshal !!str `myKey98765` into []string`) so raw
// config secrets never leak into CLI details or JSON diagnostic envelopes.
func sanitizeYAMLDecodeError(err error) error {
	if err == nil {
		return nil
	}
	return errors.New(reYAMLBacktickScalar.ReplaceAllString(err.Error(), "`<redacted>`"))
}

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

var flatCredentialWeightSections = map[string]bool{
	"gemini-api-key":       true,
	"interactions-api-key": true,
	"claude-api-key":       true,
	"vertex-api-key":       true,
	"codex-api-key":        true,
	"xai-api-key":          true,
	"meta-api-key":         true,
}

func derefYAMLAlias(node *yaml.Node) *yaml.Node {
	seen := map[*yaml.Node]bool{}
	for node != nil && node.Kind == yaml.AliasNode {
		if seen[node] || node.Alias == nil {
			return node
		}
		seen[node] = true
		node = node.Alias
	}
	return node
}

// validateConfigAnchors enforces single-document anchor scoping (rejecting
// cross-document aliases retained by yaml.v3's stream Decoder).
func validateConfigAnchors(node *yaml.Node, anchors map[string]*yaml.Node) error {
	if node == nil {
		return nil
	}
	if node.Kind == yaml.AliasNode {
		if target, ok := anchors[node.Value]; !ok || target != node.Alias {
			return errors.New("undefined or cross-document YAML alias")
		}
		return nil
	}
	if node.Anchor != "" {
		anchors[node.Anchor] = node
	}
	for _, child := range node.Content {
		if err := validateConfigAnchors(child, anchors); err != nil {
			return err
		}
	}
	return nil
}

// validateRawWeightNodes enforces SDK weight.go semantics: explicit `weight`
// keys on credential entries must be integer scalars (`!!int`, rejecting floats,
// strings, and `!!null`) without descending into unrelated nested maps such as
// `headers` or `models`.
func validateRawWeightNodes(root *yaml.Node) error {
	root = derefYAMLAlias(root)
	if root == nil || root.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(root.Content); i += 2 {
		keyNode := derefYAMLAlias(root.Content[i])
		if keyNode == nil || keyNode.Kind != yaml.ScalarNode {
			continue
		}
		valNode := derefYAMLAlias(root.Content[i+1])
		switch {
		case flatCredentialWeightSections[keyNode.Value]:
			if err := validateWeightSequence(valNode); err != nil {
				return err
			}
		case keyNode.Value == "openai-compatibility":
			if err := validateOpenAICompatWeights(valNode); err != nil {
				return err
			}
		case keyNode.Value == "api-keys":
			if err := validateV8APIKeysWeights(valNode); err != nil {
				return err
			}
		}
	}
	return nil
}

func validateWeightSequence(seq *yaml.Node) error {
	seq = derefYAMLAlias(seq)
	if seq == nil || seq.Kind != yaml.SequenceNode {
		return nil
	}
	for _, item := range seq.Content {
		if err := validateWeightMappingDirect(item); err != nil {
			return err
		}
	}
	return nil
}

func validateWeightMappingDirect(mapping *yaml.Node) error {
	mapping = derefYAMLAlias(mapping)
	if mapping == nil || mapping.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		keyNode := derefYAMLAlias(mapping.Content[i])
		if keyNode == nil || keyNode.Kind != yaml.ScalarNode || keyNode.Value != "weight" {
			continue
		}
		valNode := derefYAMLAlias(mapping.Content[i+1])
		if valNode == nil || valNode.Kind != yaml.ScalarNode || valNode.Tag != "!!int" {
			return errors.New("weight must be an integer")
		}
		var weight int64
		if err := valNode.Decode(&weight); err != nil {
			return errors.New("weight must be an integer")
		}
	}
	return nil
}

func validateOpenAICompatWeights(seq *yaml.Node) error {
	seq = derefYAMLAlias(seq)
	if seq == nil || seq.Kind != yaml.SequenceNode {
		return nil
	}
	for _, provider := range seq.Content {
		provider = derefYAMLAlias(provider)
		if provider == nil || provider.Kind != yaml.MappingNode {
			continue
		}
		for i := 0; i+1 < len(provider.Content); i += 2 {
			keyNode := derefYAMLAlias(provider.Content[i])
			if keyNode != nil && keyNode.Kind == yaml.ScalarNode && keyNode.Value == "api-key-entries" {
				if err := validateWeightSequence(provider.Content[i+1]); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func validateV8APIKeysWeights(node *yaml.Node) error {
	node = derefYAMLAlias(node)
	if node == nil || node.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(node.Content); i += 2 {
		provSeq := derefYAMLAlias(node.Content[i+1])
		if provSeq == nil || provSeq.Kind != yaml.SequenceNode {
			continue
		}
		for _, item := range provSeq.Content {
			item = derefYAMLAlias(item)
			if item == nil || item.Kind != yaml.MappingNode {
				continue
			}
			if err := validateWeightMappingDirect(item); err != nil {
				return err
			}
			for j := 0; j+1 < len(item.Content); j += 2 {
				subKey := derefYAMLAlias(item.Content[j])
				if subKey != nil && subKey.Kind == yaml.ScalarNode && (subKey.Value == "keys" || subKey.Value == "api-key-entries") {
					if err := validateWeightSequence(item.Content[j+1]); err != nil {
						return err
					}
				}
			}
		}
	}
	return nil
}

// validateYAMLDocumentShape rejects cross-document anchors, duplicate mapping
// keys, alias cycles, and invalid anchor references within a single YAML doc.
func validateYAMLDocumentShape(doc *yaml.Node) error {
	if err := validateConfigAnchors(doc, map[string]*yaml.Node{}); err != nil {
		return err
	}
	var shape any
	if err := doc.Decode(&shape); err != nil {
		return sanitizeYAMLDecodeError(err)
	}
	return nil
}

// ParseConfigBytesQuiet parses and validates config.yaml in a single pass using
// the SDK's multi-doc YAML and non-logging startup semantic checks, without
// invoking config.ParseConfigBytes (which logs warnings to stderr) and without
// mutating disk.
func ParseConfigBytesQuiet(raw []byte) (*config.Config, error) {
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	var doc yaml.Node
	if err := dec.Decode(&doc); err != nil {
		return nil, WrapAppError(ErrCodeConfigRead, "配置无法读取", "", nil, sanitizeYAMLDecodeError(err))
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, NewAppError(ErrCodeConfigRead, "配置无法读取", "", nil)
	}
	if err := validateYAMLDocumentShape(&doc); err != nil {
		return nil, WrapAppError(ErrCodeConfigRead, "配置无法读取", "", nil, err)
	}
	if err := validateRawWeightNodes(doc.Content[0]); err != nil {
		return nil, WrapAppError(ErrCodeConfigRead, "配置无法读取", "", nil, err)
	}
	for {
		var extra yaml.Node
		err := dec.Decode(&extra)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, WrapAppError(ErrCodeConfigRead, "配置无法读取", "", nil, sanitizeYAMLDecodeError(err))
		}
		if err := validateYAMLDocumentShape(&extra); err != nil {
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
		return nil, WrapAppError(ErrCodeConfigRead, "配置无法读取", "", nil, sanitizeYAMLDecodeError(err))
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

// validateListenHostSyntax checks the custom host syntax saved in config.yaml.
// Because the embedded SDK binds `fmt.Sprintf("%s:%d", cfg.Host, cfg.Port)`,
// IPv6 literals must be bracketed (e.g. "[::1]").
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
	if strings.Contains(host, ":") {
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

// FindBinaryOffline locates an executable across process PATH and common static
// user/system installation directories without spawning a login shell.
func FindBinaryOffline(name string) (string, bool) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", false
	}
	if path, err := exec.LookPath(name); err == nil {
		return path, true
	}
	return findExecutableInDirs(name, offlineAgentSearchDirs())
}

func offlineAgentSearchDirs() []string {
	seen := make(map[string]struct{})
	var dirs []string
	add := func(dir string) {
		dir = strings.TrimSpace(dir)
		if dir == "" {
			return
		}
		clean := filepath.Clean(dir)
		if !filepath.IsAbs(clean) {
			return
		}
		if _, ok := seen[clean]; ok {
			return
		}
		seen[clean] = struct{}{}
		dirs = append(dirs, clean)
	}

	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		add(dir)
	}

	home, _ := os.UserHomeDir()
	if runtime.GOOS == "windows" {
		if appData := os.Getenv("APPDATA"); appData != "" {
			add(filepath.Join(appData, "npm"))
		}
		if localAppData := os.Getenv("LOCALAPPDATA"); localAppData != "" {
			add(filepath.Join(localAppData, "pnpm"))
			add(filepath.Join(localAppData, "Programs", "GitHub CLI"))
		}
		if programFiles := os.Getenv("ProgramFiles"); programFiles != "" {
			add(filepath.Join(programFiles, "GitHub CLI"))
		}
		if home != "" {
			add(filepath.Join(home, ".bun", "bin"))
			add(filepath.Join(home, ".volta", "bin"))
			add(filepath.Join(home, ".local", "bin"))
			add(filepath.Join(home, ".claude", "local"))
			add(filepath.Join(home, ".opencode", "bin"))
		}
		return dirs
	}

	if home != "" {
		for _, rel := range []string{
			filepath.Join(".local", "bin"),
			filepath.Join(".opencode", "bin"),
			filepath.Join(".claude", "local"),
			filepath.Join(".bun", "bin"),
			filepath.Join(".volta", "bin"),
			filepath.Join(".npm-global", "bin"),
			filepath.Join("Library", "pnpm"),
			filepath.Join(".local", "share", "pnpm"),
			filepath.Join(".asdf", "shims"),
			filepath.Join(".local", "share", "mise", "shims"),
			filepath.Join(".nix-profile", "bin"),
		} {
			add(filepath.Join(home, rel))
		}
		if matches, err := filepath.Glob(filepath.Join(home, ".nvm", "versions", "node", "*", "bin")); err == nil {
			for _, m := range matches {
				add(m)
			}
		}
		if matches, err := filepath.Glob(filepath.Join(home, ".fnm", "node-versions", "*", "installation", "bin")); err == nil {
			for _, m := range matches {
				add(m)
			}
		}
	}
	if user := strings.TrimSpace(os.Getenv("USER")); user != "" {
		add(filepath.Join("/etc/profiles/per-user", user, "bin"))
	}
	for _, sysDir := range []string{
		"/run/current-system/sw/bin",
		"/opt/homebrew/bin",
		"/usr/local/bin",
		"/usr/bin",
		"/bin",
	} {
		add(sysDir)
	}
	return dirs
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

// ReadSourcesSnapshot decodes sources.json into its in-memory v2 view with a
// single file read and zero disk writes.
func ReadSourcesSnapshot(paths Paths) (SourcesReadOnlySnapshot, error) {
	sourcesPath := filepath.Join(paths.Root, "sources.json")
	raw, err := os.ReadFile(sourcesPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return SourcesReadOnlySnapshot{Present: false, RawVersion: 2}, nil
		}
		return SourcesReadOnlySnapshot{Present: true}, WrapAppError(ErrCodeConfigRead, "读取 API 上游列表失败", "", map[string]string{"resource": "sources"}, err)
	}

	var file apiSourcesFile
	if err := json.Unmarshal(raw, &file); err != nil || file.Sources == nil || file.Version < 0 || file.Version > 2 {
		return SourcesReadOnlySnapshot{Present: true}, NewAppError(ErrCodeConfigRead, "解析 API 上游列表失败，文件损坏或版本不支持", "", map[string]string{"resource": "sources"})
	}
	rawVersion := file.Version

	seen := map[string]bool{}
	for _, rec := range file.Sources {
		if rec.ID == "" || seen[rec.ID] || strings.TrimSpace(rec.APIKey) == "" || (file.Version == 2 && rec.Endpoints == nil) {
			return SourcesReadOnlySnapshot{Present: true, RawVersion: rawVersion}, NewAppError(ErrCodeConfigRead, "解析 API 上游列表失败，来源记录无效", "", map[string]string{"resource": "sources"})
		}
		for _, e := range rec.Endpoints {
			if !e.valid() {
				return SourcesReadOnlySnapshot{Present: true, RawVersion: rawVersion}, NewAppError(ErrCodeConfigRead, "解析 API 上游列表失败，来源端点无效", "", map[string]string{"resource": "sources"})
			}
		}
		seen[rec.ID] = true
	}

	upgraded := false
	if file.Version < 2 {
		base, baseErr := os.ReadFile(paths.Config)
		if baseErr != nil {
			return SourcesReadOnlySnapshot{Present: true, RawVersion: rawVersion}, WrapAppError(ErrCodeConfigRead, "配置无法读取", "", nil, baseErr)
		}
		if _, parseErr := ParseConfigBytesQuiet(base); parseErr != nil {
			return SourcesReadOnlySnapshot{Present: true, RawVersion: rawVersion}, parseErr
		}
		if upErr := file.upgrade(base); upErr != nil {
			return SourcesReadOnlySnapshot{Present: true, RawVersion: rawVersion}, upErr
		}
		upgraded = true
	}

	snap := SourcesReadOnlySnapshot{
		Present:    true,
		RawVersion: rawVersion,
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
	NotExecutable  bool
	BrokenSymlink  bool
	Shadowed       bool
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
			if runtime.GOOS != "windows" && info.Mode()&0o111 == 0 {
				snap.NotExecutable = true
			} else {
				snap.Installed = true
				if snap.ResolvedOnPATH != "" {
					if pathInfo, pathErr := os.Stat(snap.ResolvedOnPATH); pathErr == nil && !os.SameFile(info, pathInfo) {
						snap.Shadowed = true
					}
				}
			}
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
	if rawInterval, ok := obj["checkIntervalHours"]; ok && strings.TrimSpace(string(rawInterval)) == "null" {
		return true, DefaultAppPrefs(), NewAppError(ErrCodeInvalidCheckInterval, "检查间隔无效", "", map[string]string{"maxHours": strconv.Itoa(MaxCheckIntervalHours)})
	}
	parsed := DefaultAppPrefs()
	if jsonErr := json.Unmarshal(body, &parsed); jsonErr != nil {
		return true, DefaultAppPrefs(), WrapAppError(ErrCodeConfigRead, "配置无法读取", "", map[string]string{"resource": "app_prefs"}, jsonErr)
	}
	if parsed.CheckIntervalHours < 1 || parsed.CheckIntervalHours > MaxCheckIntervalHours {
		return true, DefaultAppPrefs(), NewAppError(ErrCodeInvalidCheckInterval, "检查间隔无效", "", map[string]string{"maxHours": strconv.Itoa(MaxCheckIntervalHours)})
	}
	if parsed.Language != "" && parsed.Language != "system" && parsed.Language != "zh-CN" && parsed.Language != "en" {
		return true, DefaultAppPrefs(), NewAppError(ErrCodeInvalidLanguage, "界面语言无效", "", nil)
	}
	return true, NormalizeAppPrefs(parsed), nil
}

func isLowerHexSHA256(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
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
	for hash := range store.Keys {
		if !isLowerHexSHA256(hash) {
			return true, 0, NewAppError(ErrCodeConfigRead, "配置无法读取", "", map[string]string{"resource": "client_keys"})
		}
	}
	return true, len(store.Keys), nil
}
