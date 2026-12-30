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
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/config"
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

func resolveProxyClient(paths desktop.Paths, portOverride int, portSet bool, keyRef string, keyRefSet bool) (string, string, error) {
	raw, err := os.ReadFile(paths.Config)
	if err != nil {
		return "", "", wrapWithOutcome(
			desktop.WrapAppError(desktop.ErrCodeConfigRead, "", "", nil, err),
			OutcomeUnchanged,
		)
	}
	cfg, err := config.ParseConfigBytes(raw)
	if err != nil {
		return "", "", wrapWithOutcome(
			desktop.WrapAppError(desktop.ErrCodeConfigRead, "", "", nil, err),
			OutcomeUnchanged,
		)
	}

	listen := desktop.SavedListen(cfg)
	if listen.Port == 0 {
		listen.Port = desktop.DefaultPort()
	}
	if portSet {
		listen.Port = portOverride
	} else if envPort, set, envErr := desktop.EnvPort(); set {
		if envErr != nil {
			return "", "", usageError("invalid_port", map[string]string{"value": os.Getenv(desktop.EnvPortKey)}, envErr)
		}
		listen.Port = envPort
	}

	baseURL, _ := desktop.ClientURL(listen)
	if baseURL == "" {
		return "", "", wrapWithOutcome(
			desktop.NewAppError(desktop.ErrCodeInvalidListenHost, "", desktop.FixOpenSettingsService, nil),
			OutcomeUnchanged,
		)
	}
	baseURL = normalizeBasePort(baseURL, listen.Port)

	entries := loadClientKeyEntries(paths.Root, cfg.APIKeys)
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

// selectClientKey resolves --client-key <ref> with deterministic precedence:
//  1. Plain 1-based positive index (1, 2, ...)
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
	if strings.HasPrefix(ref, "#") {
		return clientKeyEntry{}, usageError("client_key_hash_prefix", map[string]string{"ref": ref}, nil)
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
			return clientKeyEntry{}, usageError("client_key_short_sha256", map[string]string{"ref": ref}, nil)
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
			return clientKeyEntry{}, usageError("client_key_ambiguous", map[string]string{"ref": ref}, nil)
		}
		if explicitSHA {
			return clientKeyEntry{}, usageError("client_key_not_found", map[string]string{"ref": ref}, nil)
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
		return clientKeyEntry{}, usageError("client_key_ambiguous", map[string]string{"ref": ref}, nil)
	}

	return clientKeyEntry{}, usageError("client_key_not_found", map[string]string{"ref": ref}, nil)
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
