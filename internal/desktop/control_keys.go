package desktop

import (
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/config"
)

type ClientKey struct {
	Index     int    `json:"index"`
	ID        string `json:"id"`
	Label     string `json:"label,omitempty"`
	CreatedAt string `json:"createdAt,omitempty"`
	Mask      string `json:"mask"`
	Value     string `json:"value,omitempty"`
}

func describeKey(e ClientKeyEntry, i int, reveal bool) ClientKey {
	k := ClientKey{Index: i + 1, ID: clientKeyHash(e.Key)[:12], Label: e.Label, CreatedAt: e.CreatedAt, Mask: MaskAPIKey(e.Key)}
	if utf8.RuneCountInString(strings.TrimSpace(e.Key)) < 16 {
		k.Mask = "••••••••"
	}
	if reveal {
		k.Value = e.Key
	}
	return k
}

func resolveKey(keys []ClientKeyEntry, ref string, allowIndex bool) (int, error) {
	if len(keys) == 0 {
		return -1, NewAppError(ErrCodeNoClientKeys, "没有客户端密钥", FixOpenSettingsKeys, nil)
	}
	ref = strings.TrimSpace(ref)
	if allowIndex && ref == "" {
		return 0, nil
	}
	invalid := NewAppError("INVALID_KEY_REF", "请使用唯一的密钥摘要或标签", "", nil)
	if ref == "" {
		return -1, invalid
	}
	found := -1
	if n, err := strconv.Atoi(ref); err == nil && n > 0 && n <= len(keys) {
		if !allowIndex {
			return -1, invalid
		}
		found = n - 1
	}
	digest, explicit := strings.CutPrefix(strings.ToLower(ref), "sha256:")
	for i, key := range keys {
		if (!explicit && key.Label == ref) || (len(digest) >= 6 && strings.HasPrefix(clientKeyHash(key.Key), digest)) {
			if found != -1 && found != i {
				return -1, invalid
			}
			found = i
		}
	}
	if found < 0 {
		return -1, invalid
	}
	return found, nil
}

func (r *Runtime) ClientKeys(reveal bool) ([]ClientKey, error) {
	r.editMu.Lock()
	defer r.editMu.Unlock()
	s, err := r.ServiceSettings()
	if err != nil {
		return nil, err
	}
	out := make([]ClientKey, len(s.ClientKeyEntries))
	for i, k := range s.ClientKeyEntries {
		out[i] = describeKey(k, i, reveal)
	}
	return out, nil
}

func (r *Runtime) SelectClientKey(ref string) (string, error) {
	r.editMu.Lock()
	defer r.editMu.Unlock()
	s, err := r.ServiceSettings()
	if err != nil {
		return "", err
	}
	i, err := resolveKey(s.ClientKeyEntries, ref, true)
	if err != nil {
		return "", err
	}
	return s.ClientKeyEntries[i].Key, nil
}

// Mutations resolve a stable reference against the same snapshot they edit.
// A label-only change never touches YAML or the running service.
func (r *Runtime) EditClientKey(action, ref, label, value string) (ClientKey, error) {
	r.editMu.Lock()
	key, err := r.editClientKeyLocked(action, ref, label, value)
	r.editMu.Unlock()
	if err == nil {
		r.emit("server:status", mustStatus(r))
	}
	return key, err
}

func (r *Runtime) editClientKeyLocked(action, ref, label, value string) (ClientKey, error) {
	if err := r.validateMetadata(); err != nil {
		return ClientKey{}, err
	}
	s, err := r.ServiceSettings()
	if err != nil {
		return ClientKey{}, err
	}
	entries := s.ClientKeyEntries
	i := len(entries)
	if action != "add" {
		i, err = resolveKey(entries, ref, false)
		if err != nil {
			return ClientKey{}, err
		}
	}
	now := time.Now().UTC()
	switch action {
	case "label":
		entries[i].Label = sanitizeKeyLabel(label)
		return describeKey(entries[i], i, false), syncClientKeyMeta(r.paths.Root, s.ClientAPIKeys, entries, now)
	case "rm":
		if len(entries) == 1 {
			return ClientKey{}, NewAppError(ErrCodeNoClientKeys, "至少保留一把客户端密钥", FixOpenSettingsKeys, nil)
		}
	case "rotate", "add":
		if strings.ContainsFunc(value, unicode.IsControl) {
			return ClientKey{}, NewAppError("CLI_USAGE", "密钥不能有控制字符", "", nil)
		}
		value = strings.TrimSpace(value)
		if action == "rotate" || value == "" {
			value, err = newClientKey()
			if err != nil {
				return ClientKey{}, err
			}
		}
		if action == "rotate" {
			label = entries[i].Label
		} else {
			entries = append(entries, ClientKeyEntry{})
		}
		entries[i] = ClientKeyEntry{Key: value, Label: sanitizeKeyLabel(label), CreatedAt: now.Format(time.RFC3339)}
	default:
		return ClientKey{}, NewAppError("CLI_USAGE", "无效操作", "", nil)
	}
	result := describeKey(entries[i], i, action != "rm")
	if action == "rm" {
		entries = slices.Delete(entries, i, i+1)
	}
	keys := make([]string, len(entries))
	for i, k := range entries {
		keys[i] = k.Key
	}
	if err = r.editLocked(func(cfg *config.Config) error {
		valid, err := clientKeys(keys)
		if err == nil {
			cfg.APIKeys = valid
		}
		return err
	}); err != nil {
		return ClientKey{}, err
	}
	err = syncClientKeyMeta(r.paths.Root, keys, entries, now)
	return result, err
}
