package desktop

import (
	"slices"
	"strings"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/config"
)

// ServiceSettings returns the 服务 page.
func (r *Runtime) ServiceSettings() (ServiceSettings, error) {
	cfg, err := loadConfig(r.paths.Config)
	if err != nil {
		return ServiceSettings{}, err
	}
	svc := ReadService(cfg)
	svc.ClientKeyEntries = buildClientKeyEntries(r.paths.Root, svc.ClientAPIKeys)
	svc.BaseKeys = slices.Clone(svc.ClientKeyEntries)
	return svc, nil
}

// SaveService writes the 服务 page and automatically applies listen changes
// when the desktop runtime manages the embedded proxy lifecycle.
func (r *Runtime) SaveService(in ServiceSettings) error {
	if len(in.ClientAPIKeys) == 0 && len(in.ClientKeyEntries) > 0 {
		in.ClientAPIKeys = entryKeys(in.ClientKeyEntries)
	}
	r.editMu.Lock()
	err := r.saveServiceLocked(in)
	r.editMu.Unlock()
	if err != nil {
		return err
	}
	r.emit("server:status", mustStatus(r))
	r.mu.Lock()
	shouldSync := r.autoManage || r.running || r.runError != ""
	r.mu.Unlock()
	if shouldSync {
		go r.applyListenChange()
	}
	return nil
}

func keyEntriesByValue(entries []ClientKeyEntry) map[string]ClientKeyEntry {
	byKey := make(map[string]ClientKeyEntry, len(entries))
	for _, entry := range entries {
		byKey[strings.TrimSpace(entry.Key)] = entry
	}
	return byKey
}

// Merge by key identity, never by row number. A revoked key must stay revoked,
// and only keys present in the draft's baseline can be deleted by omission.
func (in *ServiceSettings) mergeKeys(current []ClientKeyEntry) error {
	keys, err := clientKeys(in.ClientAPIKeys)
	if err != nil {
		return err
	}
	if in.BaseKeys == nil {
		// Older callers can still update matching rows, but cannot safely replace a stale list.
		if !slices.Equal(keys, entryKeys(current)) {
			return invalidSetting()
		}
		in.BaseKeys = current
	}
	// Service-only saves must also keep the order of concurrent rotations.
	if slices.Equal(in.BaseKeys, in.ClientKeyEntries) && slices.Equal(keys, entryKeys(in.BaseKeys)) {
		in.ClientKeyEntries, in.ClientAPIKeys = current, entryKeys(current)
		return nil
	}
	base := keyEntriesByValue(in.BaseKeys)
	live := keyEntriesByValue(current)
	edits := keyEntriesByValue(in.ClientKeyEntries)
	entries := make([]ClientKeyEntry, 0, len(keys))
	for _, key := range keys {
		before, known := base[key]
		entry, exists := live[key]
		if known && !exists {
			continue
		}
		if !known && exists {
			// A failed reload or metadata write can leave only the YAML key on disk.
			// Keep rejecting collisions with keys already managed by another edit.
			if entry.CreatedAt != "" || entry.Label != "" {
				return NewAppError(ErrCodeDuplicateClientKey, "客户端密钥重复", FixOpenSettingsKeys, nil)
			}
			entry.CreatedAt = time.Now().UTC().Format(time.RFC3339)
			delete(live, key) // Do not append this retry as a concurrent addition.
		}
		entry.Key = key
		if edit, ok := edits[key]; ok && edit.Label != before.Label {
			entry.Label = edit.Label
		}
		entries = append(entries, entry)
	}
	for _, entry := range current {
		_, known := base[entry.Key]
		if _, remaining := live[entry.Key]; !known && remaining {
			entries = append(entries, entry)
		}
	}
	// Compare before dropping revoked keys: a draft insertion after a rotated
	// default must not become the new default. Never restore a deleted key.
	if len(in.BaseKeys) > 0 && len(current) > 0 && keys[0] == in.BaseKeys[0].Key {
		if i := slices.IndexFunc(entries, func(e ClientKeyEntry) bool { return e.Key == current[0].Key }); i > 0 {
			first := entries[i]
			copy(entries[1:i+1], entries[:i])
			entries[0] = first
		}
	}
	in.ClientKeyEntries, in.ClientAPIKeys = entries, entryKeys(entries)
	return nil
}

func entryKeys(entries []ClientKeyEntry) []string {
	keys := make([]string, len(entries))
	for i, entry := range entries {
		keys[i] = entry.Key
	}
	return keys
}

func (r *Runtime) saveServiceLocked(in ServiceSettings) error {
	var savedKeys []string
	var keysChanged bool
	if err := r.editLocked(func(cfg *config.Config) error {
		current := buildClientKeyEntries(r.paths.Root, cfg.APIKeys)
		if err := in.mergeKeys(current); err != nil {
			return err
		}
		keysChanged = !slices.Equal(current, in.ClientKeyEntries)
		if err := ApplyService(cfg, in, r.paths.Auth); err != nil {
			return err
		}
		savedKeys = append([]string(nil), cfg.APIKeys...)
		return nil
	}); err != nil {
		return err
	}
	if !keysChanged {
		return nil
	}
	return syncClientKeyMeta(r.paths.Root, savedKeys, in.ClientKeyEntries, time.Now())
}

func (r *Runtime) edit(apply func(*config.Config) error) error {
	r.editMu.Lock()
	err := r.editLocked(apply)
	r.editMu.Unlock()
	if err == nil {
		r.emit("server:status", mustStatus(r))
	}
	return err
}

func (r *Runtime) editLocked(apply func(*config.Config) error) error {
	cfg, err := loadConfig(r.paths.Config)
	if err != nil {
		return err
	}
	if err := apply(cfg); err != nil {
		return err
	}
	if err := CheckSavedFile(cfg, r.paths.Auth); err != nil {
		return err
	}
	if err := saveConfig(r.paths.Config, cfg); err != nil {
		return err
	}
	if r.effectivePath != "" {
		_, err = r.reloadLocked()
		return err
	}
	return nil
}
