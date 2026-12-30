package cli

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"akproxy/internal/desktop"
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

type cliConfigTLS struct {
	Enable bool   `yaml:"enable"`
	Cert   string `yaml:"cert"`
	Key    string `yaml:"key"`
}

type cliConfigDoc struct {
	ConfigVersion int          `yaml:"config-version"`
	Host          string       `yaml:"host"`
	Port          int          `yaml:"port"`
	TLS           cliConfigTLS `yaml:"tls"`
	APIKeys       []string     `yaml:"api-keys"`
	Server        *struct {
		Host string       `yaml:"host"`
		Port int          `yaml:"port"`
		TLS  cliConfigTLS `yaml:"tls"`
	} `yaml:"server"`
	Access *struct {
		APIKeys []string `yaml:"api-keys"`
	} `yaml:"access"`
}

func parseClientConfig(raw []byte) (desktop.Listen, []string, error) {
	var root yaml.Node
	if err := yaml.Unmarshal(raw, &root); err != nil {
		return desktop.Listen{}, nil, wrapWithOutcome(
			desktop.WrapAppError(desktop.ErrCodeConfigRead, "", "", nil, err),
			OutcomeUnchanged,
		)
	}
	if root.Kind == 0 || len(root.Content) == 0 || root.Content[0].Kind != yaml.MappingNode {
		return desktop.Listen{}, nil, wrapWithOutcome(
			desktop.NewAppError(desktop.ErrCodeConfigRead, "", "", nil),
			OutcomeUnchanged,
		)
	}
	var doc cliConfigDoc
	if err := root.Content[0].Decode(&doc); err != nil {
		return desktop.Listen{}, nil, wrapWithOutcome(
			desktop.WrapAppError(desktop.ErrCodeConfigRead, "", "", nil, err),
			OutcomeUnchanged,
		)
	}
	host := doc.Host
	port := doc.Port
	tls := doc.TLS
	keys := doc.APIKeys
	if doc.ConfigVersion >= 8 || doc.Server != nil || doc.Access != nil {
		if doc.Server != nil {
			host = doc.Server.Host
			port = doc.Server.Port
			tls = doc.Server.TLS
		}
		if doc.Access != nil {
			keys = doc.Access.APIKeys
		}
	}
	return desktop.Listen{
		Host:       host,
		Port:       port,
		TLSEnabled: tls.Enable,
		TLSCert:    tls.Cert,
		TLSKey:     tls.Key,
	}, keys, nil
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
				"value": redactSecrets(os.Getenv(desktop.EnvPortKey)),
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
