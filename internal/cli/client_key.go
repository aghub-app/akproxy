package cli

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"akproxy/internal/desktop"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/config"
	"gopkg.in/yaml.v3"
)

type clientKeyMeta struct {
	Label     string `json:"label,omitempty"`
	CreatedAt string `json:"createdAt,omitempty"`
}

type clientKeysStore struct {
	Keys map[string]clientKeyMeta `json:"keys"`
}

type clientKeyEntry struct {
	Index     int
	Key       string
	Hash      string
	Label     string
	CreatedAt string
}

func parseClientConfig(raw []byte) (desktop.Listen, []string, error) {
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	var doc yaml.Node
	if err := dec.Decode(&doc); err != nil {
		return desktop.Listen{}, nil, wrapWithOutcome(
			desktop.WrapAppError(desktop.ErrCodeConfigRead, "", "", nil, err),
			OutcomeUnchanged,
		)
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return desktop.Listen{}, nil, wrapWithOutcome(
			desktop.NewAppError(desktop.ErrCodeConfigRead, "", "", nil),
			OutcomeUnchanged,
		)
	}
	for {
		var extra yaml.Node
		err := dec.Decode(&extra)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return desktop.Listen{}, nil, wrapWithOutcome(
				desktop.WrapAppError(desktop.ErrCodeConfigRead, "", "", nil, err),
				OutcomeUnchanged,
			)
		}
	}
	var cfg config.Config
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
		return desktop.Listen{}, nil, wrapWithOutcome(
			desktop.WrapAppError(desktop.ErrCodeConfigRead, "", "", nil, err),
			OutcomeUnchanged,
		)
	}
	if err := validateSDKConfig(&cfg); err != nil {
		return desktop.Listen{}, nil, wrapWithOutcome(
			desktop.WrapAppError(desktop.ErrCodeConfigRead, "", "", nil, err),
			OutcomeUnchanged,
		)
	}
	return desktop.Listen{
		Host:       cfg.Host,
		Port:       cfg.Port,
		TLSEnabled: cfg.TLS.Enable,
		TLSCert:    cfg.TLS.Cert,
		TLSKey:     cfg.TLS.Key,
	}, cfg.APIKeys, nil
}

func validateSDKConfig(cfg *config.Config) error {
	for _, raw := range cfg.TrustedProxies {
		entry := strings.TrimSpace(raw)
		if entry == "" {
			return errors.New("empty trusted-proxies entry")
		}
		if net.ParseIP(entry) == nil {
			if _, _, err := net.ParseCIDR(entry); err != nil {
				return err
			}
		}
	}
	cfg.CredentialConcurrency = cfg.CredentialConcurrency.WithDefaults()
	if err := cfg.CredentialInFlight.Validate(); err != nil {
		return err
	}
	if err := cfg.ValidateCredentialWeights(); err != nil {
		return err
	}
	if err := cfg.Codex.LiveMediaRelay.Validate(); err != nil {
		return err
	}
	if err := cfg.Antigravity.Validate(); err != nil {
		return err
	}
	if err := cfg.Meta.Validate(); err != nil {
		return err
	}
	cfg.KVStore.ThoughtSignatureTTL = strings.TrimSpace(cfg.KVStore.ThoughtSignatureTTL)
	cfg.KVStore.SyncMode = strings.ToLower(strings.TrimSpace(cfg.KVStore.SyncMode))
	cfg.KVStore.SyncInterval = strings.TrimSpace(cfg.KVStore.SyncInterval)
	if err := cfg.KVStore.Validate(); err != nil {
		return err
	}
	secretKey := cfg.RemoteManagement.SecretKey
	if len(secretKey) > 72 && !strings.HasPrefix(secretKey, "$2") {
		return errors.New("remote-management secret-key exceeds bcrypt 72-byte limit")
	}
	return nil
}

func resolveProxyClient(paths desktop.Paths, portOverride int, portSet bool, keyRef string, keyRefSet bool) (string, string, error) {
	raw, err := os.ReadFile(paths.Config)
	if err != nil {
		return "", "", wrapWithOutcome(
			desktop.WrapAppError(desktop.ErrCodeConfigRead, "", "", nil, err),
			OutcomeUnchanged,
		)
	}
	listen, rawKeys, err := parseClientConfig(raw)
	if err != nil {
		return "", "", err
	}

	if portSet {
		listen.Port = portOverride
	} else if envPort, set, envErr := desktop.EnvPort(); set {
		if envErr != nil {
			return "", "", usageError("invalid_port", map[string]string{
				"env":   desktop.EnvPortKey,
				"value": safeScalarFlagValue(os.Getenv(desktop.EnvPortKey)),
			}, nil)
		}
		listen.Port = envPort
	}
	if listen.Port < 1 || listen.Port > 65535 {
		return "", "", wrapWithOutcome(
			desktop.NewAppError(desktop.ErrCodeInvalidPort, "", desktop.FixOpenSettingsService, nil),
			OutcomeUnchanged,
		)
	}

	baseURL, _ := desktop.ClientURL(listen)
	if baseURL == "" {
		return "", "", wrapWithOutcome(
			desktop.NewAppError(desktop.ErrCodeInvalidListenHost, "", desktop.FixOpenSettingsService, nil),
			OutcomeUnchanged,
		)
	}
	baseURL = normalizeBasePort(baseURL, listen.Port)

	entries := loadClientKeyEntries(paths.Root, rawKeys)
	if len(entries) == 0 {
		return "", "", wrapWithOutcome(
			desktop.NewAppError(desktop.ErrCodeNoClientKeys, "", desktop.FixOpenSettingsKeys, nil),
			OutcomeUnchanged,
		)
	}

	ref := ""
	if keyRefSet {
		ref = strings.TrimSpace(keyRef)
	} else {
		ref = strings.TrimSpace(os.Getenv("AKPROXY_CLIENT_KEY"))
	}

	selected, err := selectClientKey(entries, ref)
	if err != nil {
		return "", "", err
	}
	return baseURL, selected.Key, nil
}

func normalizeBasePort(baseURL string, port int) string {
	u, err := url.Parse(baseURL)
	if err != nil || u.Hostname() == "" || port <= 0 {
		return baseURL
	}
	u.Host = net.JoinHostPort(u.Hostname(), strconv.Itoa(port))
	return u.String()
}

func loadClientKeyEntries(root string, rawKeys []string) []clientKeyEntry {
	meta := readClientKeyMetaReadOnly(root)
	out := make([]clientKeyEntry, 0, len(rawKeys))
	idx := 0
	for _, raw := range rawKeys {
		key := strings.TrimSpace(raw)
		if key == "" {
			continue
		}
		idx++
		sum := sha256.Sum256([]byte(key))
		hash := hex.EncodeToString(sum[:])
		info := meta[hash]
		out = append(out, clientKeyEntry{
			Index:     idx,
			Key:       key,
			Hash:      hash,
			Label:     strings.TrimSpace(info.Label),
			CreatedAt: strings.TrimSpace(info.CreatedAt),
		})
	}
	return out
}

func readClientKeyMetaReadOnly(root string) map[string]clientKeyMeta {
	if strings.TrimSpace(root) == "" {
		return map[string]clientKeyMeta{}
	}
	body, err := os.ReadFile(filepath.Join(root, "client_keys.json"))
	if err != nil {
		return map[string]clientKeyMeta{}
	}
	var store clientKeysStore
	if json.Unmarshal(body, &store) != nil || store.Keys == nil {
		return map[string]clientKeyMeta{}
	}
	return store.Keys
}

func safeClientKeyRef(ref string, entries []clientKeyEntry) string {
	if ref == "" {
		return ""
	}
	lower := strings.ToLower(ref)
	if len(ref) > 24 || strings.HasPrefix(lower, "sk-") || strings.HasPrefix(lower, "pk-") || strings.HasPrefix(lower, "rk-") {
		return "[REDACTED]"
	}
	for _, entry := range entries {
		if entry.Key != "" && entry.Key == ref {
			return "[REDACTED]"
		}
	}
	if redactSecrets(ref) != ref {
		return "[REDACTED]"
	}
	return ref
}

// selectClientKey resolves --client-key <ref> with deterministic precedence:
//  1. Plain 1-based positive index (1, 2, ..., no leading zero)
//  2. sha256 hex prefix (>=6 hex chars, optional "sha256:" prefix; fails on ambiguity)
//  3. Unique label from client_keys.json (fails on duplicate label ambiguity)
//
// Empty ref defaults to index 1. Unquoted "#"-prefixed refs are rejected cleanly.
func selectClientKey(entries []clientKeyEntry, ref string) (clientKeyEntry, error) {
	if len(entries) == 0 {
		return clientKeyEntry{}, wrapWithOutcome(
			desktop.NewAppError(desktop.ErrCodeNoClientKeys, "", desktop.FixOpenSettingsKeys, nil),
			OutcomeUnchanged,
		)
	}
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return entries[0], nil
	}
	safeRef := safeClientKeyRef(ref, entries)
	if strings.HasPrefix(ref, "#") {
		return clientKeyEntry{}, usageError("client_key_hash_prefix", map[string]string{"ref": safeRef}, nil)
	}

	// 1. Plain 1-based index (all ASCII digits, no leading zero, 1..len(entries)).
	if isAllDigits(ref) && ref[0] != '0' {
		if idx, err := strconv.Atoi(ref); err == nil && idx >= 1 && idx <= len(entries) {
			return entries[idx-1], nil
		}
	}

	// 2. sha256 prefix (>=6 hex chars, optional "sha256:" prefix).
	lower := strings.ToLower(ref)
	explicitSHA := strings.HasPrefix(lower, "sha256:")
	hexRef := lower
	if explicitSHA {
		hexRef = strings.TrimPrefix(lower, "sha256:")
		if len(hexRef) < 6 || len(hexRef) > 64 || !isHexString(hexRef) {
			return clientKeyEntry{}, usageError("client_key_short_sha256", map[string]string{"ref": safeRef}, nil)
		}
	}
	if len(hexRef) >= 6 && len(hexRef) <= 64 && isHexString(hexRef) {
		var matches []clientKeyEntry
		for _, entry := range entries {
			if strings.HasPrefix(entry.Hash, hexRef) {
				matches = append(matches, entry)
			}
		}
		if len(matches) == 1 {
			return matches[0], nil
		}
		if len(matches) > 1 {
			return clientKeyEntry{}, usageError("client_key_ambiguous", map[string]string{"ref": safeRef}, nil)
		}
		if explicitSHA {
			return clientKeyEntry{}, usageError("client_key_not_found", map[string]string{"ref": safeRef}, nil)
		}
	}

	// 3. Unique label from client_keys.json.
	var labelMatches []clientKeyEntry
	for _, entry := range entries {
		if entry.Label != "" && entry.Label == ref {
			labelMatches = append(labelMatches, entry)
		}
	}
	if len(labelMatches) == 1 {
		return labelMatches[0], nil
	}
	if len(labelMatches) > 1 {
		return clientKeyEntry{}, usageError("client_key_ambiguous", map[string]string{"ref": safeRef}, nil)
	}

	return clientKeyEntry{}, usageError("client_key_not_found", map[string]string{"ref": safeRef}, nil)
}

func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func isHexString(s string) bool {
	if s == "" {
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
