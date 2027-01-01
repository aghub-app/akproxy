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

	"akproxy/internal/control"
	"akproxy/internal/desktop"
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

type resolvedProxyClient struct {
	BaseURL      string
	ProxySource  string // "--port", "AKPROXY_PORT", "config.yaml"
	Listen       desktop.Listen
	Key          clientKeyEntry
	AllEntries   []clientKeyEntry
	KeyRefSource string // "--client-key", "AKPROXY_CLIENT_KEY", "default"
	KeyRefSafe   string
}

func (e clientKeyEntry) shortID() string {
	if len(e.Hash) >= 8 {
		return e.Hash[:8]
	}
	return e.Hash
}

// maskClientKeyForCLI masks short custom keys (<16 runes) opaquely without
// revealing any prefix/suffix characters; longer keys delegate to desktop.MaskAPIKey.
func maskClientKeyForCLI(key string) string {
	if len([]rune(strings.TrimSpace(key))) < 16 {
		return "••••••••"
	}
	return desktop.MaskAPIKey(key)
}

func (e clientKeyEntry) toDTO(reveal bool, source, safeRef string, allEntries []clientKeyEntry) ClientKeyDTO {
	label := e.Label
	if !reveal && label != "" && safeClientKeyRef(label, allEntries) == "[REDACTED]" {
		label = "[REDACTED]"
	}
	dto := ClientKeyDTO{
		Index:     e.Index,
		ID:        e.shortID(),
		Label:     label,
		KeyMask:   maskClientKeyForCLI(e.Key),
		Source:    source,
		Ref:       safeRef,
		CreatedAt: e.CreatedAt,
	}
	if reveal {
		dto.APIKey = e.Key
	}
	return dto
}

func parseClientConfig(raw []byte) (desktop.Listen, []string, error) {
	cfg, err := desktop.ParseConfigBytesQuiet(raw)
	if err != nil {
		return desktop.Listen{}, nil, wrapWithOutcome(err, OutcomeUnchanged)
	}
	return desktop.Listen{
		Host:       cfg.Host,
		Port:       cfg.Port,
		TLSEnabled: cfg.TLS.Enable,
		TLSCert:    cfg.TLS.Cert,
		TLSKey:     cfg.TLS.Key,
	}, cfg.APIKeys, nil
}

func resolveProxyClient(paths desktop.Paths, portOverride int, portSet bool, keyRef string, keyRefSet bool) (string, string, error) {
	resolved, err := resolveProxyClientDetailed(paths, portOverride, portSet, keyRef, keyRefSet)
	if err != nil {
		return "", "", err
	}
	return resolved.BaseURL, resolved.Key.Key, nil
}

func resolveProxyClientDetailed(paths desktop.Paths, portOverride int, portSet bool, keyRef string, keyRefSet bool) (resolvedProxyClient, error) {
	return resolveProxyClientWithLive(paths, nil, portOverride, portSet, keyRef, keyRefSet)
}

func resolveProxyClientWithLive(paths desktop.Paths, live *control.StatusPayload, portOverride int, portSet bool, keyRef string, keyRefSet bool) (resolvedProxyClient, error) {
	raw, err := os.ReadFile(paths.Config)
	if err != nil {
		return resolvedProxyClient{}, wrapWithOutcome(
			desktop.WrapAppError(desktop.ErrCodeConfigRead, "", "", nil, err),
			OutcomeUnchanged,
		)
	}
	listen, rawKeys, err := parseClientConfig(raw)
	if err != nil {
		return resolvedProxyClient{}, err
	}

	var baseURL string
	proxySource := "config.yaml"
	if portSet {
		if live != nil && live.ProxyRunning {
			listen.TLSEnabled = live.ProxyTLS
		}
		listen.Port = portOverride
		proxySource = "--port"
		baseURL, err = clientOriginURL(listen)
		if err != nil {
			return resolvedProxyClient{}, err
		}
	} else if envPort, set, envErr := desktop.EnvPort(); set {
		if envErr != nil {
			return resolvedProxyClient{}, usageError("invalid_port", map[string]string{
				"env":   desktop.EnvPortKey,
				"value": safeScalarFlagValue(os.Getenv(desktop.EnvPortKey)),
			}, nil)
		}
		if live != nil && live.ProxyRunning {
			listen.TLSEnabled = live.ProxyTLS
		}
		listen.Port = envPort
		proxySource = desktop.EnvPortKey
		baseURL, err = clientOriginURL(listen)
		if err != nil {
			return resolvedProxyClient{}, err
		}
	} else if live != nil && live.ProxyRunning && strings.TrimSpace(live.ProxyAddr) != "" {
		normOrigin, normListen, normErr := normalizeLiveProxyOrigin(live.ProxyAddr, live.ProxyTLS)
		if normErr == nil && normOrigin != "" {
			baseURL = normOrigin
			listen.Host = normListen.Host
			listen.Port = normListen.Port
			listen.TLSEnabled = normListen.TLSEnabled
			proxySource = "local-ipc"
		}
	}

	if baseURL == "" {
		if listen.Port < 1 || listen.Port > 65535 {
			return resolvedProxyClient{}, wrapWithOutcome(
				desktop.NewAppError(desktop.ErrCodeInvalidPort, "", desktop.FixOpenSettingsService, nil),
				OutcomeUnchanged,
			)
		}
		baseURL, err = clientOriginURL(listen)
		if err != nil {
			return resolvedProxyClient{}, err
		}
	}

	entries := loadClientKeyEntries(paths.Root, rawKeys)
	if len(entries) == 0 {
		return resolvedProxyClient{}, wrapWithOutcome(
			desktop.NewAppError(desktop.ErrCodeNoClientKeys, "", desktop.FixOpenSettingsKeys, nil),
			OutcomeUnchanged,
		)
	}

	ref := ""
	keySource := "default"
	if keyRefSet {
		ref = strings.TrimSpace(keyRef)
		keySource = "--client-key"
	} else if envRef := strings.TrimSpace(os.Getenv("AKPROXY_CLIENT_KEY")); envRef != "" {
		ref = envRef
		keySource = "AKPROXY_CLIENT_KEY"
	}

	selected, err := selectClientKey(entries, ref)
	if err != nil {
		return resolvedProxyClient{}, err
	}
	return resolvedProxyClient{
		BaseURL:      baseURL,
		ProxySource:  proxySource,
		Listen:       listen,
		Key:          selected,
		AllEntries:   entries,
		KeyRefSource: keySource,
		KeyRefSafe:   safeClientKeyRef(ref, entries),
	}, nil
}

// normalizeLiveProxyOrigin validates and normalizes a live proxy origin reported
// over Tier 1 IPC, mapping wildcard hosts (0.0.0.0 / :: / empty) to 127.0.0.1.
func normalizeLiveProxyOrigin(raw string, tlsHint bool) (string, desktop.Listen, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", desktop.Listen{}, desktop.NewAppError(desktop.ErrCodeInvalidListenHost, "", desktop.FixOpenSettingsService, nil)
	}
	u, err := url.Parse(trimmed)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil {
		return "", desktop.Listen{}, desktop.NewAppError(desktop.ErrCodeInvalidListenHost, "", desktop.FixOpenSettingsService, nil)
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil || port < 1 || port > 65535 {
		return "", desktop.Listen{}, desktop.NewAppError(desktop.ErrCodeInvalidPort, "", desktop.FixOpenSettingsService, nil)
	}
	listen := desktop.Listen{
		Host:       u.Hostname(),
		Port:       port,
		TLSEnabled: u.Scheme == "https" || tlsHint,
	}
	origin, err := clientOriginURL(listen)
	if err != nil {
		return "", desktop.Listen{}, err
	}
	return origin, listen, nil
}

// clientOriginURL converts a Listen tuple into a validated HTTP(S) client origin,
// mapping wildcard bind addresses to 127.0.0.1, bracketing bare IPv6 hosts
// (e.g. ::1 -> http://[::1]:8317), and rejecting malformed host values.
func clientOriginURL(listen desktop.Listen) (string, error) {
	if listen.Port < 1 || listen.Port > 65535 {
		return "", wrapWithOutcome(
			desktop.NewAppError(desktop.ErrCodeInvalidPort, "", desktop.FixOpenSettingsService, nil),
			OutcomeUnchanged,
		)
	}
	invalidHost := func() error {
		return wrapWithOutcome(
			desktop.NewAppError(desktop.ErrCodeInvalidListenHost, "", desktop.FixOpenSettingsService, nil),
			OutcomeUnchanged,
		)
	}
	host := strings.TrimSpace(listen.Host)
	if strings.Contains(host, "://") || strings.ContainsAny(host, " \t\r\n/@?#\\") {
		return "", invalidHost()
	}
	switch host {
	case "", "0.0.0.0", "::", "[::]":
		host = "127.0.0.1"
	default:
		if strings.HasPrefix(host, "[") || strings.HasSuffix(host, "]") {
			if !strings.HasPrefix(host, "[") || !strings.HasSuffix(host, "]") {
				return "", invalidHost()
			}
			inner := host[1 : len(host)-1]
			if !strings.Contains(inner, ":") || net.ParseIP(inner) == nil {
				return "", invalidHost()
			}
			host = inner
		} else if strings.Contains(host, ":") && net.ParseIP(host) == nil {
			return "", invalidHost()
		}
	}
	scheme := "http"
	if listen.TLSEnabled {
		scheme = "https"
	}
	origin := scheme + "://" + net.JoinHostPort(host, strconv.Itoa(listen.Port))
	u, err := url.Parse(origin)
	if err != nil || u.Hostname() == "" || u.User != nil {
		return "", invalidHost()
	}
	return origin, nil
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
