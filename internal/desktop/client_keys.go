package desktop

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const clientKeysMetaFile = "client_keys.json"

type clientKeyMeta struct {
	Label     string `json:"label,omitempty"`
	CreatedAt string `json:"createdAt,omitempty"`
}

type clientKeysStore struct {
	Keys map[string]clientKeyMeta `json:"keys"`
}

func clientKeyHash(key string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(key)))
	return hex.EncodeToString(sum[:])
}

func sanitizeKeyLabel(label string) string {
	label = strings.TrimSpace(label)
	runes := []rune(label)
	if len(runes) > 80 {
		return string(runes[:80])
	}
	return label
}

func readClientKeyMeta(root string) map[string]clientKeyMeta {
	if strings.TrimSpace(root) == "" {
		return map[string]clientKeyMeta{}
	}
	body, err := os.ReadFile(filepath.Join(root, clientKeysMetaFile))
	if err != nil {
		return map[string]clientKeyMeta{}
	}
	var store clientKeysStore
	if json.Unmarshal(body, &store) != nil || store.Keys == nil {
		return map[string]clientKeyMeta{}
	}
	return store.Keys
}

func writeClientKeyMeta(root string, meta map[string]clientKeyMeta) error {
	if strings.TrimSpace(root) == "" {
		return nil
	}
	body, err := json.MarshalIndent(clientKeysStore{Keys: meta}, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(root, clientKeysMetaFile), append(body, '\n'), 0o600)
}

// buildClientKeyEntries pairs raw config keys with their stored label and creation timestamp.
func buildClientKeyEntries(root string, keys []string) []ClientKeyEntry {
	meta := readClientKeyMeta(root)
	out := make([]ClientKeyEntry, 0, len(keys))
	for _, raw := range keys {
		key := strings.TrimSpace(raw)
		if key == "" {
			continue
		}
		info := meta[clientKeyHash(key)]
		out = append(out, ClientKeyEntry{
			Key:       key,
			Label:     sanitizeKeyLabel(info.Label),
			CreatedAt: strings.TrimSpace(info.CreatedAt),
		})
	}
	return out
}

// syncClientKeyMeta updates client_keys.json for the saved keys, preserving
// existing timestamps, stamping newly added keys, and pruning deleted entries.
func syncClientKeyMeta(root string, keys []string, entries []ClientKeyEntry, now time.Time) error {
	existing := readClientKeyMeta(root)
	byKey := make(map[string]ClientKeyEntry, len(entries))
	for _, entry := range entries {
		k := strings.TrimSpace(entry.Key)
		if k != "" {
			byKey[k] = entry
		}
	}
	next := make(map[string]clientKeyMeta, len(keys))
	stamp := now.UTC().Format(time.RFC3339)
	for _, raw := range keys {
		key := strings.TrimSpace(raw)
		if key == "" {
			continue
		}
		hash := clientKeyHash(key)
		prev, hadPrev := existing[hash]
		item := prev
		if entry, ok := byKey[key]; ok {
			item.Label = sanitizeKeyLabel(entry.Label)
			if item.CreatedAt == "" {
				if ts := strings.TrimSpace(entry.CreatedAt); ts != "" {
					item.CreatedAt = ts
				} else if !hadPrev {
					item.CreatedAt = stamp
				}
			}
		} else if !hadPrev {
			item.CreatedAt = stamp
		}
		if item.Label != "" || item.CreatedAt != "" {
			next[hash] = item
		}
	}
	return writeClientKeyMeta(root, next)
}
