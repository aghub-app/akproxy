package desktop

import (
	"context"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/auth"
	coreauth "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/config"
)

const offlineWriteLockTimeout = 250 * time.Millisecond

var (
	// ErrAmbiguousClientKeyRef indicates a client key prefix or label matched multiple keys.
	ErrAmbiguousClientKeyRef = errors.New("ambiguous client key reference")

	// ErrNumericClientKeyRef indicates a mutating key command received a mutable numeric index.
	ErrNumericClientKeyRef = errors.New("numeric index is not allowed for mutating key operations")

	reLegacyKimiTimestampFile = regexp.MustCompile(`(?i)^kimi(?:[-.]ai)?-\d{10,}\.json$`)

	// test-only override for offline ModelsCatalog source URL.
	offlineCatalogSourceURL string
)

// maskClientKeyOpaque completely hides short (<16 rune) client keys so custom
// short keys never leak half their characters in masked outputs.
func maskClientKeyOpaque(key string) string {
	trimmed := strings.TrimSpace(key)
	if trimmed == "" {
		return ""
	}
	if len([]rune(trimmed)) < 16 {
		return "••••••••"
	}
	return MaskAPIKey(trimmed)
}

// ClientKeyMeta is the per-key metadata persisted in client_keys.json.
type ClientKeyMeta = clientKeyMeta

// ClientKeyRecord is the safe representation of one client API key.
// PlainKey is populated ONLY when explicitly requested via reveal or returned once from Add/Rotate.
type ClientKeyRecord struct {
	Index     int    `json:"index"`
	ID        string `json:"id"`
	Label     string `json:"label,omitempty"`
	KeyMask   string `json:"keyMask"`
	PlainKey  string `json:"plainKey,omitempty"`
	CreatedAt string `json:"createdAt,omitempty"`
}

// AccountCapabilities describes which management actions an account supports.
type AccountCapabilities struct {
	CanReauth  bool `json:"canReauth"`
	CanRefresh bool `json:"canRefresh"`
	CanDelete  bool `json:"canDelete"`
}

// AccountRecord is the unified representation of an OAuth/device or key-plan subscription account.
type AccountRecord struct {
	ID                   string              `json:"id"`
	Service              string              `json:"service"`
	ServiceName          string              `json:"serviceName"`
	Provider             string              `json:"provider"`
	Label                string              `json:"label"`
	AuthKind             string              `json:"authKind"`
	NeedsReauthorization bool                `json:"needsReauthorization,omitempty"`
	KeyMask              string              `json:"keyMask,omitempty"`
	UpdatedAt            string              `json:"updatedAt,omitempty"`
	ModelCount           int                 `json:"modelCount,omitempty"`
	Capabilities         AccountCapabilities `json:"capabilities"`
}

// AccountDetailRecord is a pure read-only snapshot of one subscription account and its local models.
type AccountDetailRecord struct {
	Account      AccountRecord    `json:"account"`
	Models       []string         `json:"models"`
	ModelDetails []APISourceModel `json:"modelDetails,omitempty"`
}

// LoginRequest configures a built-in subscription login or reauthorization.
type LoginRequest struct {
	Service      string                `json:"service"`
	Site         string                `json:"site,omitempty"`
	APIKey       string                `json:"apiKey,omitempty"`
	NoOpen       bool                  `json:"noOpen,omitempty"`
	Timeout      time.Duration         `json:"timeout,omitempty"`
	OnDeviceCode func(DeviceLoginCode) `json:"-"`
}

// LoginResult is returned when a subscription login or reauthorization succeeds.
type LoginResult struct {
	Account AccountRecord `json:"account"`
}

// WithOfflineWriteLock guards offline CLI mutations with the exclusive profile lock,
// profile initialization gate, and legacy ownership protocol migration check.
func WithOfflineWriteLock(ctx context.Context, paths Paths, allowDefaultAutoInit bool, fn func() error) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if strings.TrimSpace(paths.Root) == "" || strings.TrimSpace(paths.Config) == "" || strings.TrimSpace(paths.Auth) == "" {
		return WrapOutcomeError(OutcomeUnchanged, NewAppError(ErrCodeConfigRead, "配置路径无效", "", nil))
	}

	// Pre-flight check when no lock file exists yet so rejected offline writes
	// (uninitialized custom dir, corrupt config, or legacy unmigrated profile)
	// create zero files on disk — not even .akproxy.lock.
	lockPath := ProfileLockPath(paths.Root)
	_, lockStatErr := os.Stat(lockPath)
	lockFileExists := lockStatErr == nil
	if !lockFileExists {
		if rootInfo, err := os.Stat(paths.Root); err == nil && !rootInfo.IsDir() {
			return WrapOutcomeError(OutcomeUnchanged, NewAppError(ErrCodeConfigRead, "配置目录不是文件夹", "", nil))
		}
		initialized, initErr := IsProfileInitialized(paths)
		if initErr != nil {
			return WrapOutcomeError(OutcomeUnchanged, initErr)
		}
		if !initialized {
			if !allowDefaultAutoInit {
				return WrapOutcomeError(OutcomeUnchanged, ErrProfileNotInitialized)
			}
		} else {
			proto, protoErr := ReadOwnershipProtocol(paths)
			if protoErr != nil {
				return WrapOutcomeError(OutcomeUnchanged, protoErr)
			}
			if proto < OwnershipProtocolVersion {
				return WrapOutcomeError(OutcomeUnchanged, ErrProfileMigrationRequired)
			}
		}
	}

	lockCtx, cancel := context.WithTimeout(ctx, offlineWriteLockTimeout)
	defer cancel()
	lock, err := AcquireProfileLockContext(lockCtx, paths.Root)
	if err != nil {
		return WrapOutcomeError(OutcomeUnchanged, err)
	}
	defer func() {
		_ = lock.Release()
	}()

	// Re-verify profile state and ownership protocol while holding the exclusive lock.
	initialized, err := IsProfileInitialized(paths)
	if err != nil {
		return WrapOutcomeError(OutcomeUnchanged, err)
	}
	if !initialized {
		if !allowDefaultAutoInit {
			return WrapOutcomeError(OutcomeUnchanged, ErrProfileNotInitialized)
		}
		if _, err := InitializeProfileLocked(lock, paths, "127.0.0.1"); err != nil {
			return WrapOutcomeError(OutcomeUnchanged, err)
		}
	} else {
		proto, err := ReadOwnershipProtocol(paths)
		if err != nil {
			return WrapOutcomeError(OutcomeUnchanged, err)
		}
		if proto < OwnershipProtocolVersion {
			return WrapOutcomeError(OutcomeUnchanged, ErrProfileMigrationRequired)
		}
	}

	if fn == nil {
		return nil
	}
	return fn()
}

// --- Client API Keys ---

// ClientKeyID returns the canonical 8-character lowercase sha256 prefix for key.
func ClientKeyID(key string) string {
	trimmed := strings.TrimSpace(key)
	if trimmed == "" {
		return ""
	}
	return clientKeyHash(trimmed)[:8]
}

// ResolveStableClientKey resolves a mutating client key reference strictly by:
//   - a >=6-character sha256 hex prefix (with optional "sha256:" prefix), OR
//   - a unique non-empty label.
//
// Mutable numeric indices ("1", "2", ...) are strictly rejected.
// Returns the 0-based index into keys and the 8-character sha256 ID.
func ResolveStableClientKey(keys []string, meta map[string]ClientKeyMeta, stableRef string) (index int, id string, err error) {
	ref := strings.TrimSpace(stableRef)
	if ref == "" {
		return -1, "", WrapOutcomeError(OutcomeUnchanged, NewAppError(ErrCodeNotFound, "请指定客户端密钥标识", "", map[string]string{"resource": "client_key", "reason": "invalid_ref"}))
	}

	type keyItem struct {
		idx   int
		hash  string
		id    string
		label string
	}
	items := make([]keyItem, 0, len(keys))
	for i, raw := range keys {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			continue
		}
		h := clientKeyHash(trimmed)
		var lbl string
		if meta != nil {
			lbl = sanitizeKeyLabel(meta[h].Label)
		}
		items = append(items, keyItem{
			idx:   i,
			hash:  h,
			id:    h[:8],
			label: lbl,
		})
	}

	lowerRef := strings.ToLower(ref)
	if strings.HasPrefix(lowerRef, "sha256:") {
		prefix := strings.TrimSpace(lowerRef[len("sha256:"):])
		if len(prefix) < 6 || len(prefix) > 64 || !isHexString(prefix) {
			return -1, "", WrapOutcomeError(OutcomeUnchanged, NewAppError(ErrCodeNotFound, "密钥 sha256 前缀至少需要 6 位十六进制字符", "", map[string]string{"resource": "client_key", "reason": "invalid_ref"}))
		}
		var matches []keyItem
		for _, item := range items {
			if strings.HasPrefix(item.hash, prefix) {
				matches = append(matches, item)
			}
		}
		switch len(matches) {
		case 0:
			return -1, "", WrapOutcomeError(OutcomeUnchanged, NewAppError(ErrCodeNotFound, "未找到匹配的客户端密钥", "", map[string]string{"resource": "client_key"}))
		case 1:
			return matches[0].idx, matches[0].id, nil
		default:
			return -1, "", WrapOutcomeError(OutcomeUnchanged, WrapAppError(ErrCodeDuplicateClientKey, "密钥前缀匹配到多个密钥，请提供更长前缀", "", map[string]string{"resource": "client_key", "reason": "ambiguous"}, ErrAmbiguousClientKeyRef))
		}
	}

	var hexMatches []keyItem
	if len(lowerRef) >= 6 && len(lowerRef) <= 64 && isHexString(lowerRef) {
		for _, item := range items {
			if strings.HasPrefix(item.hash, lowerRef) {
				hexMatches = append(hexMatches, item)
			}
		}
	}

	if len(hexMatches) > 1 {
		return -1, "", WrapOutcomeError(OutcomeUnchanged, WrapAppError(ErrCodeDuplicateClientKey, "密钥前缀匹配到多个密钥，请提供更长前缀", "", map[string]string{"resource": "client_key", "reason": "ambiguous"}, ErrAmbiguousClientKeyRef))
	}

	// Reject bare numeric indices ("1", "2", ...) unless matched as a >=6-char sha256 prefix above.
	if len(hexMatches) == 0 && isDigitsOnly(ref) {
		return -1, "", WrapOutcomeError(OutcomeUnchanged, WrapAppError(ErrCodeNotFound, "修改或删除密钥必须使用 sha256 前缀或唯一标签，不能使用数字序号", "", map[string]string{"resource": "client_key", "reason": "numeric_index_rejected"}, ErrNumericClientKeyRef))
	}

	var labelMatches []keyItem
	for _, item := range items {
		if item.label != "" && item.label == ref {
			labelMatches = append(labelMatches, item)
		}
	}

	if len(hexMatches) == 1 {
		for _, lm := range labelMatches {
			if lm.idx != hexMatches[0].idx {
				return -1, "", WrapOutcomeError(OutcomeUnchanged, WrapAppError(ErrCodeDuplicateClientKey, "密钥标识同时匹配了不同密钥，请使用 sha256: 前缀", "", map[string]string{"resource": "client_key", "reason": "ambiguous"}, ErrAmbiguousClientKeyRef))
			}
		}
		return hexMatches[0].idx, hexMatches[0].id, nil
	}

	switch len(labelMatches) {
	case 0:
		return -1, "", WrapOutcomeError(OutcomeUnchanged, NewAppError(ErrCodeNotFound, "未找到匹配的客户端密钥", "", map[string]string{"resource": "client_key"}))
	case 1:
		return labelMatches[0].idx, labelMatches[0].id, nil
	default:
		return -1, "", WrapOutcomeError(OutcomeUnchanged, WrapAppError(ErrCodeDuplicateClientKey, "密钥标签不唯一，请使用 sha256 前缀", "", map[string]string{"resource": "client_key", "reason": "ambiguous"}, ErrAmbiguousClientKeyRef))
	}
}

func isHexString(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}

func isDigitsOnly(s string) bool {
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

func buildClientKeyRecords(root string, keys []string, reveal bool) []ClientKeyRecord {
	meta := readClientKeyMeta(root)
	out := make([]ClientKeyRecord, 0, len(keys))
	idx := 0
	for _, raw := range keys {
		key := strings.TrimSpace(raw)
		if key == "" {
			continue
		}
		idx++
		h := clientKeyHash(key)
		info := meta[h]
		rec := ClientKeyRecord{
			Index:     idx,
			ID:        h[:8],
			Label:     sanitizeKeyLabel(info.Label),
			KeyMask:   maskClientKeyOpaque(key),
			CreatedAt: strings.TrimSpace(info.CreatedAt),
		}
		if reveal {
			rec.PlainKey = key
		}
		out = append(out, rec)
	}
	return out
}

// ListClientKeysReadOnly reads client API keys purely read-only (zero disk writes).
// PlainKey is omitted unless reveal is true.
func ListClientKeysReadOnly(paths Paths, reveal bool) ([]ClientKeyRecord, error) {
	if strings.TrimSpace(paths.Config) == "" {
		return []ClientKeyRecord{}, nil
	}
	if _, err := os.Stat(paths.Config); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return []ClientKeyRecord{}, nil
		}
		return nil, WrapAppError(ErrCodeConfigRead, "配置无法读取", "", nil, err)
	}
	cfg, err := ReadConfigQuiet(paths.Config)
	if err != nil {
		return nil, err
	}
	return buildClientKeyRecords(paths.Root, cfg.APIKeys, reveal), nil
}

// ListClientKeys returns the live profile's client API keys. PlainKey is omitted unless reveal is true.
func (r *Runtime) ListClientKeys(reveal bool) ([]ClientKeyRecord, error) {
	if r == nil {
		return nil, NewAppError(ErrCodeAppNotReady, "应用还没有准备好", "", nil)
	}
	return ListClientKeysReadOnly(r.paths, reveal)
}

type clientKeyMetaSnapshot struct {
	path    string
	existed bool
	data    []byte
}

func snapshotClientKeyMeta(root string) (clientKeyMetaSnapshot, error) {
	if strings.TrimSpace(root) == "" {
		return clientKeyMetaSnapshot{}, nil
	}
	p := filepath.Join(root, clientKeysMetaFile)
	data, err := os.ReadFile(p)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return clientKeyMetaSnapshot{path: p, existed: false}, nil
		}
		return clientKeyMetaSnapshot{}, err
	}
	return clientKeyMetaSnapshot{path: p, existed: true, data: data}, nil
}

func (s clientKeyMetaSnapshot) restore() {
	if s.path == "" {
		return
	}
	if !s.existed {
		_ = os.Remove(s.path)
		return
	}
	_ = writeAtomic(s.path, s.data)
}

func addClientKeyCore(paths Paths, cfg *config.Config, value, label string, persistConfig func(*config.Config) error) (ClientKeyRecord, error) {
	key := strings.TrimSpace(value)
	if key == "" {
		var err error
		key, err = newClientKey()
		if err != nil {
			return ClientKeyRecord{}, WrapOutcomeError(OutcomeUnchanged, err)
		}
	}
	snap, err := snapshotClientKeyMeta(paths.Root)
	if err != nil {
		return ClientKeyRecord{}, WrapOutcomeError(OutcomeUnchanged, WrapAppError(ErrCodeConfigWrite, "保存密钥元数据失败", "", map[string]string{"resource": "client_keys"}, err))
	}
	existingEntries := buildClientKeyEntries(paths.Root, cfg.APIKeys)
	nextKeys := make([]string, 0, len(existingEntries)+1)
	for _, entry := range existingEntries {
		nextKeys = append(nextKeys, entry.Key)
	}
	nextKeys = append(nextKeys, key)
	cleanedKeys, err := clientKeys(nextKeys)
	if err != nil {
		return ClientKeyRecord{}, WrapOutcomeError(OutcomeUnchanged, err)
	}

	now := time.Now().UTC()
	cleanLabel := sanitizeKeyLabel(label)
	nextEntries := append(existingEntries, ClientKeyEntry{
		Key:       key,
		Label:     cleanLabel,
		CreatedAt: now.Format(time.RFC3339),
	})
	if err := syncClientKeyMeta(paths.Root, cleanedKeys, nextEntries, now); err != nil {
		return ClientKeyRecord{}, WrapOutcomeError(OutcomeUnchanged, WrapAppError(ErrCodeConfigWrite, "保存密钥元数据失败", "", map[string]string{"resource": "client_keys"}, err))
	}

	cfg.APIKeys = cleanedKeys
	if err := persistConfig(cfg); err != nil {
		if outcome := ErrorOutcome(err); outcome == "" || outcome == OutcomeUnchanged {
			snap.restore()
		}
		return ClientKeyRecord{}, err
	}

	return ClientKeyRecord{
		Index:     len(cleanedKeys),
		ID:        ClientKeyID(key),
		Label:     cleanLabel,
		KeyMask:   maskClientKeyOpaque(key),
		PlainKey:  key,
		CreatedAt: now.Format(time.RFC3339),
	}, nil
}

// AddClientKey adds a client API key (auto-generating sk-<48hex> if value is empty) on a live Runtime.
func (r *Runtime) AddClientKey(value, label string) (ClientKeyRecord, error) {
	if r == nil {
		return ClientKeyRecord{}, WrapOutcomeError(OutcomeUnchanged, NewAppError(ErrCodeAppNotReady, "应用还没有准备好", "", nil))
	}
	r.editMu.Lock()
	cfg, err := ReadConfigQuiet(r.paths.Config)
	if err != nil {
		r.editMu.Unlock()
		return ClientKeyRecord{}, WrapOutcomeError(OutcomeUnchanged, err)
	}
	rec, err := addClientKeyCore(r.paths, cfg, value, label, func(c *config.Config) error {
		return r.persistEditedConfigLocked(c)
	})
	r.editMu.Unlock()
	if err == nil && r.emit != nil {
		r.emit("server:status", mustStatus(r))
	}
	return rec, err
}

// AddClientKeyOffline adds a client API key under the exclusive offline profile lock.
func AddClientKeyOffline(ctx context.Context, paths Paths, allowDefaultAutoInit bool, value, label string) (ClientKeyRecord, error) {
	var rec ClientKeyRecord
	err := WithOfflineWriteLock(ctx, paths, allowDefaultAutoInit, func() error {
		cfg, err := ReadConfigQuiet(paths.Config)
		if err != nil {
			return WrapOutcomeError(OutcomeUnchanged, err)
		}
		rec, err = addClientKeyCore(paths, cfg, value, label, func(c *config.Config) error {
			if err := saveConfig(paths.Config, c); err != nil {
				return WrapOutcomeError(OutcomeUnchanged, err)
			}
			return nil
		})
		return err
	})
	return rec, err
}

func labelClientKeyCore(paths Paths, cfg *config.Config, stableRef, label string, clear bool) (ClientKeyRecord, error) {
	cleanLabel := sanitizeKeyLabel(label)
	if !clear && cleanLabel == "" {
		return ClientKeyRecord{}, WrapOutcomeError(OutcomeUnchanged, NewAppError(ErrCodeConfigWrite, "标签不能为空", "", map[string]string{"resource": "client_key", "reason": "invalid_value"}))
	}
	if clear {
		cleanLabel = ""
	}
	meta := readClientKeyMeta(paths.Root)
	idx, id, err := ResolveStableClientKey(cfg.APIKeys, meta, stableRef)
	if err != nil {
		return ClientKeyRecord{}, err
	}
	targetKey := strings.TrimSpace(cfg.APIKeys[idx])
	entries := buildClientKeyEntries(paths.Root, cfg.APIKeys)
	var updated ClientKeyRecord
	for i := range entries {
		if entries[i].Key == targetKey {
			entries[i].Label = cleanLabel
			updated = ClientKeyRecord{
				Index:     i + 1,
				ID:        id,
				Label:     cleanLabel,
				KeyMask:   maskClientKeyOpaque(targetKey),
				CreatedAt: entries[i].CreatedAt,
			}
			break
		}
	}
	cleanedKeys := make([]string, 0, len(entries))
	for _, entry := range entries {
		cleanedKeys = append(cleanedKeys, entry.Key)
	}
	if err := syncClientKeyMeta(paths.Root, cleanedKeys, entries, time.Now().UTC()); err != nil {
		return ClientKeyRecord{}, WrapOutcomeError(OutcomeUnchanged, WrapAppError(ErrCodeConfigWrite, "保存密钥元数据失败", "", map[string]string{"resource": "client_keys"}, err))
	}
	return updated, nil
}

// LabelClientKey sets or clears a client key's label using a stable sha256 prefix or unique label.
func (r *Runtime) LabelClientKey(stableRef, label string, clear bool) (ClientKeyRecord, error) {
	if r == nil {
		return ClientKeyRecord{}, WrapOutcomeError(OutcomeUnchanged, NewAppError(ErrCodeAppNotReady, "应用还没有准备好", "", nil))
	}
	r.editMu.Lock()
	defer r.editMu.Unlock()
	cfg, err := ReadConfigQuiet(r.paths.Config)
	if err != nil {
		return ClientKeyRecord{}, WrapOutcomeError(OutcomeUnchanged, err)
	}
	return labelClientKeyCore(r.paths, cfg, stableRef, label, clear)
}

// LabelClientKeyOffline sets or clears a client key's label under the exclusive offline profile lock.
func LabelClientKeyOffline(ctx context.Context, paths Paths, allowDefaultAutoInit bool, stableRef, label string, clear bool) (ClientKeyRecord, error) {
	if strings.TrimSpace(stableRef) == "" {
		return ClientKeyRecord{}, WrapOutcomeError(OutcomeUnchanged, NewAppError(ErrCodeNotFound, "请指定客户端密钥标识", "", map[string]string{"resource": "client_key", "reason": "invalid_ref"}))
	}
	if !clear && sanitizeKeyLabel(label) == "" {
		return ClientKeyRecord{}, WrapOutcomeError(OutcomeUnchanged, NewAppError(ErrCodeConfigWrite, "标签不能为空", "", map[string]string{"resource": "client_key", "reason": "invalid_value"}))
	}
	var rec ClientKeyRecord
	err := WithOfflineWriteLock(ctx, paths, allowDefaultAutoInit, func() error {
		cfg, err := ReadConfigQuiet(paths.Config)
		if err != nil {
			return WrapOutcomeError(OutcomeUnchanged, err)
		}
		rec, err = labelClientKeyCore(paths, cfg, stableRef, label, clear)
		return err
	})
	return rec, err
}

func rotateClientKeyCore(paths Paths, cfg *config.Config, stableRef string, persistConfig func(*config.Config) error) (ClientKeyRecord, error) {
	snap, err := snapshotClientKeyMeta(paths.Root)
	if err != nil {
		return ClientKeyRecord{}, WrapOutcomeError(OutcomeUnchanged, WrapAppError(ErrCodeConfigWrite, "保存密钥元数据失败", "", map[string]string{"resource": "client_keys"}, err))
	}
	meta := readClientKeyMeta(paths.Root)
	idx, _, err := ResolveStableClientKey(cfg.APIKeys, meta, stableRef)
	if err != nil {
		return ClientKeyRecord{}, err
	}
	oldKey := strings.TrimSpace(cfg.APIKeys[idx])
	oldMeta := meta[clientKeyHash(oldKey)]
	preservedLabel := sanitizeKeyLabel(oldMeta.Label)

	newKey, err := newClientKey()
	if err != nil {
		return ClientKeyRecord{}, WrapOutcomeError(OutcomeUnchanged, err)
	}

	entries := buildClientKeyEntries(paths.Root, cfg.APIKeys)
	now := time.Now().UTC()
	nowStr := now.Format(time.RFC3339)

	nextKeys := make([]string, 0, len(entries))
	recordIndex := 0
	for i := range entries {
		if entries[i].Key == oldKey {
			entries[i] = ClientKeyEntry{
				Key:       newKey,
				Label:     preservedLabel,
				CreatedAt: nowStr,
			}
			recordIndex = i + 1
		}
		nextKeys = append(nextKeys, entries[i].Key)
	}

	cleanedKeys, err := clientKeys(nextKeys)
	if err != nil {
		return ClientKeyRecord{}, WrapOutcomeError(OutcomeUnchanged, err)
	}
	if err := syncClientKeyMeta(paths.Root, cleanedKeys, entries, now); err != nil {
		return ClientKeyRecord{}, WrapOutcomeError(OutcomeUnchanged, WrapAppError(ErrCodeConfigWrite, "保存密钥元数据失败", "", map[string]string{"resource": "client_keys"}, err))
	}

	cfg.APIKeys = cleanedKeys
	if err := persistConfig(cfg); err != nil {
		if outcome := ErrorOutcome(err); outcome == "" || outcome == OutcomeUnchanged {
			snap.restore()
		}
		return ClientKeyRecord{}, err
	}

	return ClientKeyRecord{
		Index:     recordIndex,
		ID:        ClientKeyID(newKey),
		Label:     preservedLabel,
		KeyMask:   maskClientKeyOpaque(newKey),
		PlainKey:  newKey,
		CreatedAt: nowStr,
	}, nil
}

// RotateClientKey replaces a client API key with a freshly generated sk-<48hex>, preserving its label.
func (r *Runtime) RotateClientKey(stableRef string) (ClientKeyRecord, error) {
	if r == nil {
		return ClientKeyRecord{}, WrapOutcomeError(OutcomeUnchanged, NewAppError(ErrCodeAppNotReady, "应用还没有准备好", "", nil))
	}
	r.editMu.Lock()
	cfg, err := ReadConfigQuiet(r.paths.Config)
	if err != nil {
		r.editMu.Unlock()
		return ClientKeyRecord{}, WrapOutcomeError(OutcomeUnchanged, err)
	}
	rec, err := rotateClientKeyCore(r.paths, cfg, stableRef, func(c *config.Config) error {
		return r.persistEditedConfigLocked(c)
	})
	r.editMu.Unlock()
	if err == nil && r.emit != nil {
		r.emit("server:status", mustStatus(r))
	}
	return rec, err
}

// RotateClientKeyOffline rotates a client API key under the exclusive offline profile lock.
func RotateClientKeyOffline(ctx context.Context, paths Paths, allowDefaultAutoInit bool, stableRef string) (ClientKeyRecord, error) {
	if strings.TrimSpace(stableRef) == "" {
		return ClientKeyRecord{}, WrapOutcomeError(OutcomeUnchanged, NewAppError(ErrCodeNotFound, "请指定客户端密钥标识", "", map[string]string{"resource": "client_key", "reason": "invalid_ref"}))
	}
	var rec ClientKeyRecord
	err := WithOfflineWriteLock(ctx, paths, allowDefaultAutoInit, func() error {
		cfg, err := ReadConfigQuiet(paths.Config)
		if err != nil {
			return WrapOutcomeError(OutcomeUnchanged, err)
		}
		rec, err = rotateClientKeyCore(paths, cfg, stableRef, func(c *config.Config) error {
			if err := saveConfig(paths.Config, c); err != nil {
				return WrapOutcomeError(OutcomeUnchanged, err)
			}
			return nil
		})
		return err
	})
	return rec, err
}

func deleteClientKeyCore(paths Paths, cfg *config.Config, stableRef string, persistConfig func(*config.Config) error) (ClientKeyRecord, error) {
	snap, err := snapshotClientKeyMeta(paths.Root)
	if err != nil {
		return ClientKeyRecord{}, WrapOutcomeError(OutcomeUnchanged, WrapAppError(ErrCodeConfigWrite, "保存密钥元数据失败", "", map[string]string{"resource": "client_keys"}, err))
	}
	meta := readClientKeyMeta(paths.Root)
	idx, id, err := ResolveStableClientKey(cfg.APIKeys, meta, stableRef)
	if err != nil {
		return ClientKeyRecord{}, err
	}
	targetKey := strings.TrimSpace(cfg.APIKeys[idx])
	entries := buildClientKeyEntries(paths.Root, cfg.APIKeys)
	if len(entries) <= 1 {
		return ClientKeyRecord{}, WrapOutcomeError(OutcomeUnchanged, NewAppError(ErrCodeNoClientKeys, "至少保留一把客户端密钥", FixOpenSettingsKeys, nil))
	}

	var deleted ClientKeyRecord
	nextEntries := make([]ClientKeyEntry, 0, len(entries)-1)
	nextKeys := make([]string, 0, len(entries)-1)
	for i, entry := range entries {
		if entry.Key == targetKey {
			deleted = ClientKeyRecord{
				Index:     i + 1,
				ID:        id,
				Label:     entry.Label,
				KeyMask:   maskClientKeyOpaque(entry.Key),
				CreatedAt: entry.CreatedAt,
			}
			continue
		}
		nextEntries = append(nextEntries, entry)
		nextKeys = append(nextKeys, entry.Key)
	}

	cleanedKeys, err := clientKeys(nextKeys)
	if err != nil {
		return ClientKeyRecord{}, WrapOutcomeError(OutcomeUnchanged, err)
	}
	if err := syncClientKeyMeta(paths.Root, cleanedKeys, nextEntries, time.Now().UTC()); err != nil {
		return ClientKeyRecord{}, WrapOutcomeError(OutcomeUnchanged, WrapAppError(ErrCodeConfigWrite, "保存密钥元数据失败", "", map[string]string{"resource": "client_keys"}, err))
	}

	cfg.APIKeys = cleanedKeys
	if err := persistConfig(cfg); err != nil {
		if outcome := ErrorOutcome(err); outcome == "" || outcome == OutcomeUnchanged {
			snap.restore()
		}
		return ClientKeyRecord{}, err
	}
	return deleted, nil
}

// DeleteClientKey removes a client API key using a stable reference, refusing to delete the last key.
func (r *Runtime) DeleteClientKey(stableRef string) (ClientKeyRecord, error) {
	if r == nil {
		return ClientKeyRecord{}, WrapOutcomeError(OutcomeUnchanged, NewAppError(ErrCodeAppNotReady, "应用还没有准备好", "", nil))
	}
	r.editMu.Lock()
	cfg, err := ReadConfigQuiet(r.paths.Config)
	if err != nil {
		r.editMu.Unlock()
		return ClientKeyRecord{}, WrapOutcomeError(OutcomeUnchanged, err)
	}
	rec, err := deleteClientKeyCore(r.paths, cfg, stableRef, func(c *config.Config) error {
		return r.persistEditedConfigLocked(c)
	})
	r.editMu.Unlock()
	if err == nil && r.emit != nil {
		r.emit("server:status", mustStatus(r))
	}
	return rec, err
}

// DeleteClientKeyOffline removes a client API key under the exclusive offline profile lock.
func DeleteClientKeyOffline(ctx context.Context, paths Paths, allowDefaultAutoInit bool, stableRef string) (ClientKeyRecord, error) {
	if strings.TrimSpace(stableRef) == "" {
		return ClientKeyRecord{}, WrapOutcomeError(OutcomeUnchanged, NewAppError(ErrCodeNotFound, "请指定客户端密钥标识", "", map[string]string{"resource": "client_key", "reason": "invalid_ref"}))
	}
	var rec ClientKeyRecord
	err := WithOfflineWriteLock(ctx, paths, allowDefaultAutoInit, func() error {
		cfg, err := ReadConfigQuiet(paths.Config)
		if err != nil {
			return WrapOutcomeError(OutcomeUnchanged, err)
		}
		rec, err = deleteClientKeyCore(paths, cfg, stableRef, func(c *config.Config) error {
			if err := saveConfig(paths.Config, c); err != nil {
				return WrapOutcomeError(OutcomeUnchanged, err)
			}
			return nil
		})
		return err
	})
	return rec, err
}

func (r *Runtime) persistEditedConfigLocked(cfg *config.Config) error {
	if err := atLeastOneClientKey(cfg.APIKeys); err != nil {
		return WrapOutcomeError(OutcomeUnchanged, err)
	}
	if err := saveConfig(r.paths.Config, cfg); err != nil {
		return WrapOutcomeError(OutcomeUnchanged, err)
	}
	if r.effectivePath != "" {
		if _, err := r.reloadLocked(); err != nil {
			return WrapOutcomeError(OutcomePersisted, err)
		}
	}
	return nil
}

// --- API Sources (Custom & models.dev Templates) ---

func newOfflineRuntime(paths Paths) *Runtime {
	catalog := paths.newModelsCatalog(filepath.Join(paths.Root, modelsCatalogCacheFilename))
	if offlineCatalogSourceURL != "" {
		catalog.sourceURL = offlineCatalogSourceURL
	}
	return &Runtime{
		paths:   paths,
		catalog: catalog,
		emit:    func(string, any) {},
	}
}

func closeOfflineRuntime(rt *Runtime) {
	if rt != nil && rt.catalog != nil {
		rt.catalog.Stop()
	}
}

func filterCustomSources(sources []APISource, search string) []APISource {
	q := strings.ToLower(strings.TrimSpace(search))
	if q == "" {
		if sources == nil {
			return []APISource{}
		}
		return sources
	}
	out := make([]APISource, 0, len(sources))
	for _, s := range sources {
		if strings.Contains(strings.ToLower(s.ID), q) ||
			strings.Contains(strings.ToLower(s.Label), q) ||
			strings.Contains(strings.ToLower(s.TemplateID), q) ||
			strings.Contains(strings.ToLower(s.BaseURL), q) ||
			strings.Contains(strings.ToLower(s.Protocol), q) {
			out = append(out, s)
		}
	}
	return out
}

func filterProviderTemplates(templates []ProviderTemplate, search string) []ProviderTemplate {
	q := strings.ToLower(strings.TrimSpace(search))
	if q == "" {
		if templates == nil {
			return []ProviderTemplate{}
		}
		return templates
	}
	out := make([]ProviderTemplate, 0, len(templates))
	for _, tpl := range templates {
		if strings.Contains(strings.ToLower(tpl.ID), q) ||
			strings.Contains(strings.ToLower(tpl.Name), q) ||
			strings.Contains(strings.ToLower(tpl.BaseURL), q) {
			out = append(out, tpl)
		}
	}
	return out
}

// ListCustomSourcesReadOnly lists custom API sources purely read-only (zero writes, even on legacy v1).
func ListCustomSourcesReadOnly(paths Paths, search string) ([]APISource, error) {
	rt := &Runtime{paths: paths}
	sources, err := rt.APISources(pageCustom)
	if err != nil {
		return nil, err
	}
	return filterCustomSources(sources, search), nil
}

// ListCustomSources lists custom API sources on a live Runtime.
func (r *Runtime) ListCustomSources(search string) ([]APISource, error) {
	if r == nil {
		return nil, NewAppError(ErrCodeAppNotReady, "应用还没有准备好", "", nil)
	}
	sources, err := r.APISources(pageCustom)
	if err != nil {
		return nil, err
	}
	return filterCustomSources(sources, search), nil
}

// ShowCustomSourceReadOnly returns the local read-only snapshot of one custom API source (zero probe).
func ShowCustomSourceReadOnly(paths Paths, id string) (APISourceDetail, error) {
	rt := newOfflineRuntime(paths)
	defer closeOfflineRuntime(rt)
	return rt.APISourceDetail(strings.TrimSpace(id))
}

// ShowCustomSource returns the local read-only snapshot of one custom API source (zero probe).
func (r *Runtime) ShowCustomSource(id string) (APISourceDetail, error) {
	if r == nil {
		return APISourceDetail{}, NewAppError(ErrCodeAppNotReady, "应用还没有准备好", "", nil)
	}
	return r.APISourceDetail(strings.TrimSpace(id))
}

// ListProviderTemplatesReadOnly lists proxyable models.dev templates purely read-only
// (zero disk writes): any warm on-disk cache is loaded first, and cold or refresh fetches
// remain strictly in memory without creating directories or writing models-dev-cache.json.
func ListProviderTemplatesReadOnly(ctx context.Context, paths Paths, refresh bool, search string) ([]ProviderTemplate, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	rt := newOfflineRuntime(paths)
	defer closeOfflineRuntime(rt)
	rt.catalog.loadFromDisk()
	rt.catalog.cachePath = ""
	templates, err := rt.catalog.Templates(ctx, refresh)
	if err != nil {
		return nil, err
	}
	return filterProviderTemplates(templates, search), nil
}

// ListProviderTemplates lists proxyable models.dev templates on a live Runtime.
func (r *Runtime) ListProviderTemplates(ctx context.Context, refresh bool, search string) ([]ProviderTemplate, error) {
	if r == nil {
		return nil, NewAppError(ErrCodeAppNotReady, "应用还没有准备好", "", nil)
	}
	if ctx == nil {
		ctx = context.Background()
	}
	templates, err := r.catalog.Templates(ctx, refresh)
	if err != nil {
		return nil, err
	}
	return filterProviderTemplates(templates, search), nil
}

// AddTemplateSourceOffline validates inputs, acquires the exclusive offline lock,
// probes the template endpoint, and persists the new custom source.
func AddTemplateSourceOffline(ctx context.Context, paths Paths, allowDefaultAutoInit bool, templateID, apiKey string) (APISource, error) {
	templateID = strings.TrimSpace(templateID)
	apiKey = strings.TrimSpace(apiKey)
	if templateID == "" {
		return APISource{}, WrapOutcomeError(OutcomeUnchanged, NewAppError(ErrCodeTemplateNotSelected, "未选择提供商模板", "", nil))
	}
	if apiKey == "" {
		return APISource{}, WrapOutcomeError(OutcomeUnchanged, NewAppError(ErrCodeEmptyAPIKey, "API Key 不能为空", "", nil))
	}
	var out APISource
	err := WithOfflineWriteLock(ctx, paths, allowDefaultAutoInit, func() error {
		rt := newOfflineRuntime(paths)
		defer closeOfflineRuntime(rt)
		var addErr error
		out, addErr = rt.AddTemplateSource(templateID, apiKey)
		if addErr != nil {
			return WrapOutcomeError(OutcomeUnchanged, addErr)
		}
		return nil
	})
	return out, err
}

// AddCustomSourceOffline validates URL and API key upfront, acquires the exclusive offline lock,
// probes upstream models before committing, and persists the new custom source.
func AddCustomSourceOffline(ctx context.Context, paths Paths, allowDefaultAutoInit bool, apiKey, rawBaseURL string) (APISource, error) {
	apiKey = strings.TrimSpace(apiKey)
	if apiKey == "" {
		return APISource{}, WrapOutcomeError(OutcomeUnchanged, NewAppError(ErrCodeEmptyAPIKey, "API Key 不能为空", "", nil))
	}
	if _, err := NormalizeCustomBaseURL(rawBaseURL); err != nil {
		return APISource{}, WrapOutcomeError(OutcomeUnchanged, err)
	}
	var out APISource
	err := WithOfflineWriteLock(ctx, paths, allowDefaultAutoInit, func() error {
		rt := newOfflineRuntime(paths)
		defer closeOfflineRuntime(rt)
		var addErr error
		out, addErr = rt.AddCustomSource(apiKey, rawBaseURL)
		if addErr != nil {
			return WrapOutcomeError(OutcomeUnchanged, addErr)
		}
		return nil
	})
	return out, err
}

// RefreshCustomSource re-probes one custom API source and hot-reloads on a live Runtime.
func (r *Runtime) RefreshCustomSource(id string) (APISource, error) {
	if r == nil {
		return APISource{}, WrapOutcomeError(OutcomeUnchanged, NewAppError(ErrCodeAppNotReady, "应用还没有准备好", "", nil))
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return APISource{}, WrapOutcomeError(OutcomeUnchanged, NewAppError(ErrCodeNotFound, "没有指定来源", "", map[string]string{"resource": "source"}))
	}
	records, err := r.sourceRecords()
	if err != nil {
		return APISource{}, WrapOutcomeError(OutcomeUnchanged, err)
	}
	idx := findSourceIndex(records, id)
	if idx < 0 || records[idx].Page != pageCustom {
		return APISource{}, WrapOutcomeError(OutcomeUnchanged, NewAppError(ErrCodeNotFound, "来源不存在", "", map[string]string{"resource": "source"}))
	}
	out, err := r.RefreshAPISource(id)
	if err != nil {
		return APISource{}, WrapOutcomeError(OutcomeUnchanged, err)
	}
	return out, nil
}

// RefreshCustomSourceOffline re-probes one custom API source under the exclusive offline lock.
func RefreshCustomSourceOffline(ctx context.Context, paths Paths, allowDefaultAutoInit bool, id string) (APISource, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return APISource{}, WrapOutcomeError(OutcomeUnchanged, NewAppError(ErrCodeNotFound, "没有指定来源", "", map[string]string{"resource": "source"}))
	}
	var out APISource
	err := WithOfflineWriteLock(ctx, paths, allowDefaultAutoInit, func() error {
		rt := newOfflineRuntime(paths)
		defer closeOfflineRuntime(rt)
		var refreshErr error
		out, refreshErr = rt.RefreshCustomSource(id)
		return refreshErr
	})
	return out, err
}

// DeleteCustomSource deletes one custom API source on a live Runtime.
func (r *Runtime) DeleteCustomSource(id string) error {
	if r == nil {
		return WrapOutcomeError(OutcomeUnchanged, NewAppError(ErrCodeAppNotReady, "应用还没有准备好", "", nil))
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return WrapOutcomeError(OutcomeUnchanged, NewAppError(ErrCodeNotFound, "没有指定来源", "", map[string]string{"resource": "source"}))
	}
	records, err := r.sourceRecords()
	if err != nil {
		return WrapOutcomeError(OutcomeUnchanged, err)
	}
	idx := findSourceIndex(records, id)
	if idx < 0 || records[idx].Page != pageCustom {
		return WrapOutcomeError(OutcomeUnchanged, NewAppError(ErrCodeNotFound, "来源不存在", "", map[string]string{"resource": "source"}))
	}
	if err := r.DeleteAPISource(id); err != nil {
		return WrapOutcomeError(OutcomeUnchanged, err)
	}
	return nil
}

// DeleteCustomSourceOffline deletes one custom API source under the exclusive offline lock.
func DeleteCustomSourceOffline(ctx context.Context, paths Paths, allowDefaultAutoInit bool, id string) error {
	id = strings.TrimSpace(id)
	if id == "" {
		return WrapOutcomeError(OutcomeUnchanged, NewAppError(ErrCodeNotFound, "没有指定来源", "", map[string]string{"resource": "source"}))
	}
	return WithOfflineWriteLock(ctx, paths, allowDefaultAutoInit, func() error {
		rt := newOfflineRuntime(paths)
		defer closeOfflineRuntime(rt)
		return rt.DeleteCustomSource(id)
	})
}

// --- Accounts & Subscriptions (10 Built-in Services) ---

func isLegacyTimestampKimiID(provider, id string) bool {
	p := strings.ToLower(strings.TrimSpace(provider))
	if p != "kimi" && p != "kimi-ai" && p != "kimi.ai" {
		return false
	}
	return reLegacyKimiTimestampFile.MatchString(strings.TrimSpace(id))
}

func resolveBuiltinService(registry *Registry, raw string) (*subscription, error) {
	q := strings.ToLower(strings.TrimSpace(raw))
	if q == "" {
		return nil, WrapOutcomeError(OutcomeUnchanged, NewAppError(ErrCodeUnsupportedProvider, "未指定订阅服务", "", nil))
	}
	svc := registry.aliases[q]
	if svc == nil {
		return nil, WrapOutcomeError(OutcomeUnchanged, NewAppError(ErrCodeUnsupportedProvider, "不支持的订阅服务", "", map[string]string{"provider": strings.TrimSpace(raw)}))
	}
	return svc, nil
}

func resolveLoginRouteForRequest(registry *Registry, svc *subscription, req LoginRequest) (loginRoute, error) {
	if svc == nil || svc.keyPlan != nil {
		return loginRoute{}, WrapOutcomeError(OutcomeUnchanged, NewAppError(ErrCodeUnsupportedProvider, "不支持浏览器或设备码登录", "", map[string]string{"reason": "browser_login"}))
	}
	site := strings.ToLower(strings.TrimSpace(req.Site))
	if site != "" {
		route, ok := registry.logins[site]
		if !ok || route.service != svc {
			return loginRoute{}, WrapOutcomeError(OutcomeUnchanged, NewAppError(ErrCodeUnsupportedProvider, "无效的登录站点", "", map[string]string{"provider": site}))
		}
		return route, nil
	}
	// Allow passing a specific site alias (e.g. "kimi-ai") as Service directly.
	rawSvc := strings.ToLower(strings.TrimSpace(req.Service))
	if route, ok := registry.logins[rawSvc]; ok && route.service == svc {
		return route, nil
	}
	if len(svc.sites) > 0 {
		if route, ok := registry.logins[svc.sites[0]]; ok {
			return route, nil
		}
	}
	return loginRoute{}, WrapOutcomeError(OutcomeUnchanged, NewAppError(ErrCodeUnsupportedProvider, "这个上游不能用浏览器登录", "", map[string]string{"reason": "browser_login"}))
}

func oauthAccountToRecord(svc *subscription, rec *coreauth.Auth, active *coreauth.Auth) AccountRecord {
	updatedAt := rec.UpdatedAt
	needsReauth := false
	if active != nil {
		needsReauth = needsReauthorization(active)
		if active.UpdatedAt.After(updatedAt) {
			updatedAt = active.UpdatedAt
		}
	}
	updatedStr := ""
	if !updatedAt.IsZero() {
		updatedStr = updatedAt.UTC().Format(time.RFC3339)
	}
	return AccountRecord{
		ID:                   rec.ID,
		Service:              svc.id,
		ServiceName:          svc.name,
		Provider:             rec.Provider,
		Label:                accountLabel(rec),
		AuthKind:             svc.kind,
		NeedsReauthorization: needsReauth,
		UpdatedAt:            updatedStr,
		Capabilities: AccountCapabilities{
			CanReauth:  !isLegacyTimestampKimiID(rec.Provider, rec.ID),
			CanRefresh: false,
			CanDelete:  true,
		},
	}
}

func keyPlanSourceToAccountRecord(svc *subscription, dto APISource) AccountRecord {
	return AccountRecord{
		ID:          dto.ID,
		Service:     svc.id,
		ServiceName: svc.name,
		Provider:    svc.id,
		Label:       dto.KeyMask,
		AuthKind:    svc.kind,
		KeyMask:     dto.KeyMask,
		UpdatedAt:   dto.UpdatedAt,
		ModelCount:  dto.ModelCount,
		Capabilities: AccountCapabilities{
			CanReauth:  false,
			CanRefresh: true,
			CanDelete:  true,
		},
	}
}

func (r *Runtime) listAccountsCore(serviceFilter string) ([]AccountRecord, error) {
	registry := r.subscriptions()
	var filterSvc *subscription
	if strings.TrimSpace(serviceFilter) != "" {
		var err error
		filterSvc, err = resolveBuiltinService(registry, serviceFilter)
		if err != nil {
			return nil, err
		}
	}

	// Read OAuth/device accounts without creating auths/ if absent.
	oauthByService := make(map[string][]AccountRecord)
	if strings.TrimSpace(r.paths.Auth) != "" {
		if info, err := os.Stat(r.paths.Auth); err == nil {
			if !info.IsDir() {
				return nil, NewAppError(ErrCodeAccountReadFailed, "读取账号失败", "", nil)
			}
			records, err := r.accountRecords()
			if err != nil {
				return nil, err
			}
			for _, rec := range records {
				if rec == nil {
					continue
				}
				svc := registry.providers[rec.Provider].service
				if svc == nil {
					continue
				}
				if filterSvc != nil && svc != filterSvc {
					continue
				}
				oauthByService[svc.id] = append(oauthByService[svc.id], oauthAccountToRecord(svc, rec, r.activeAccount(rec.ID)))
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return nil, WrapAppError(ErrCodeAccountReadFailed, "读取账号失败", "", nil, err)
		}
	}

	// Read key-plan accounts from sources.json purely read-only.
	keyPlanByService := make(map[string][]AccountRecord)
	sourceRecords, err := r.sourceRecords()
	if err != nil {
		return nil, err
	}
	for _, rec := range sourceRecords {
		if rec.Page == pageCustom {
			continue
		}
		svc := registry.byID[rec.Page]
		if svc == nil || svc.keyPlan == nil {
			continue
		}
		if filterSvc != nil && svc != filterSvc {
			continue
		}
		keyPlanByService[svc.id] = append(keyPlanByService[svc.id], keyPlanSourceToAccountRecord(svc, rec.toDTO()))
	}

	out := make([]AccountRecord, 0)
	for _, svc := range registry.ordered {
		if filterSvc != nil && svc != filterSvc {
			continue
		}
		var list []AccountRecord
		if svc.keyPlan != nil {
			list = keyPlanByService[svc.id]
		} else {
			list = oauthByService[svc.id]
		}
		slices.SortFunc(list, func(a, b AccountRecord) int {
			return strings.Compare(a.ID, b.ID)
		})
		out = append(out, list...)
	}
	return out, nil
}

// ListAccountsReadOnly lists unified OAuth/device and key-plan accounts purely read-only.
func ListAccountsReadOnly(paths Paths, serviceFilter string) ([]AccountRecord, error) {
	rt := &Runtime{paths: paths}
	return rt.listAccountsCore(serviceFilter)
}

// ListAccounts lists unified OAuth/device and key-plan accounts on a live Runtime.
func (r *Runtime) ListAccounts(serviceFilter string) ([]AccountRecord, error) {
	if r == nil {
		return nil, NewAppError(ErrCodeAppNotReady, "应用还没有准备好", "", nil)
	}
	return r.listAccountsCore(serviceFilter)
}

func (r *Runtime) showAccountCore(id string) (AccountDetailRecord, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return AccountDetailRecord{}, NewAppError(ErrCodeNotFound, "账号不存在", "", map[string]string{"resource": "account"})
	}
	registry := r.subscriptions()

	// 1. Check key-plan records in sources.json (pure read-only).
	records, err := r.sourceRecords()
	if err != nil {
		return AccountDetailRecord{}, err
	}
	for _, rec := range records {
		if rec.ID != id || rec.Page == pageCustom {
			continue
		}
		svc := registry.byID[rec.Page]
		if svc == nil || svc.keyPlan == nil {
			continue
		}
		detail, err := r.SubscriptionAccountDetail(svc.id, id)
		if err != nil {
			return AccountDetailRecord{}, err
		}
		models := make([]string, 0, len(detail.ModelDetails))
		for _, m := range detail.ModelDetails {
			models = append(models, m.ID)
		}
		acct := keyPlanSourceToAccountRecord(svc, rec.toDTO())
		acct.ModelCount = len(models)
		return AccountDetailRecord{
			Account:      acct,
			Models:       models,
			ModelDetails: detail.ModelDetails,
		}, nil
	}

	// 2. Check OAuth/device records in auths/ (pure read-only).
	if strings.TrimSpace(r.paths.Auth) != "" {
		if info, statErr := os.Stat(r.paths.Auth); statErr == nil && info.IsDir() {
			authRecs, err := r.accountRecords()
			if err != nil {
				return AccountDetailRecord{}, err
			}
			for _, rec := range authRecs {
				if rec == nil || rec.ID != id {
					continue
				}
				svc := registry.providers[rec.Provider].service
				if svc == nil {
					continue
				}
				detail, err := r.SubscriptionAccountDetail(svc.id, id)
				if err != nil {
					return AccountDetailRecord{}, err
				}
				models := make([]string, 0, len(detail.ModelDetails))
				for _, m := range detail.ModelDetails {
					models = append(models, m.ID)
				}
				acct := oauthAccountToRecord(svc, rec, r.activeAccount(rec.ID))
				acct.ModelCount = len(models)
				return AccountDetailRecord{
					Account:      acct,
					Models:       models,
					ModelDetails: detail.ModelDetails,
				}, nil
			}
		} else if statErr != nil && !errors.Is(statErr, os.ErrNotExist) {
			return AccountDetailRecord{}, WrapAppError(ErrCodeAccountReadFailed, "读取账号失败", "", nil, statErr)
		}
	}

	return AccountDetailRecord{}, NewAppError(ErrCodeNotFound, "账号不存在", "", map[string]string{"resource": "account"})
}

// ShowAccountReadOnly returns a pure read-only snapshot of one subscription account (zero network probe).
func ShowAccountReadOnly(paths Paths, id string) (AccountDetailRecord, error) {
	rt := newOfflineRuntime(paths)
	defer closeOfflineRuntime(rt)
	return rt.showAccountCore(id)
}

// ShowAccount returns a pure read-only snapshot of one subscription account on a live Runtime (zero network probe).
func (r *Runtime) ShowAccount(id string) (AccountDetailRecord, error) {
	if r == nil {
		return AccountDetailRecord{}, NewAppError(ErrCodeAppNotReady, "应用还没有准备好", "", nil)
	}
	return r.showAccountCore(id)
}

func validateLoginRequestUpfront(registry *Registry, req LoginRequest) (*subscription, loginRoute, error) {
	svc, err := resolveBuiltinService(registry, req.Service)
	if err != nil {
		return nil, loginRoute{}, err
	}
	if svc.keyPlan != nil {
		if strings.TrimSpace(req.Site) != "" {
			return nil, loginRoute{}, WrapOutcomeError(OutcomeUnchanged, NewAppError(ErrCodeUnsupportedProvider, "该密钥套餐不支持指定站点", "", map[string]string{"provider": req.Site}))
		}
		if strings.TrimSpace(req.APIKey) == "" {
			return nil, loginRoute{}, WrapOutcomeError(OutcomeUnchanged, NewAppError(ErrCodeEmptyAPIKey, "API Key 不能为空", "", nil))
		}
		return svc, loginRoute{}, nil
	}
	route, err := resolveLoginRouteForRequest(registry, svc, req)
	if err != nil {
		return nil, loginRoute{}, err
	}
	return svc, route, nil
}

// LoginAccount performs a built-in OAuth, device-code, or key-plan login on a live Runtime.
func (r *Runtime) LoginAccount(ctx context.Context, req LoginRequest) (LoginResult, error) {
	if r == nil {
		return LoginResult{}, WrapOutcomeError(OutcomeUnchanged, NewAppError(ErrCodeAppNotReady, "应用还没有准备好", "", nil))
	}
	if ctx == nil {
		ctx = context.Background()
	}
	registry := r.subscriptions()
	svc, route, err := validateLoginRequestUpfront(registry, req)
	if err != nil {
		return LoginResult{}, err
	}
	if svc.keyPlan != nil {
		dto, err := r.AddCatalogSource(svc.id, req.APIKey)
		if err != nil {
			return LoginResult{}, WrapOutcomeError(OutcomeUnchanged, err)
		}
		return LoginResult{Account: keyPlanSourceToAccountRecord(svc, dto)}, nil
	}
	record, err := r.runLoginWithRequest(ctx, route, nil, req)
	if err != nil {
		return LoginResult{}, err
	}
	return LoginResult{Account: oauthAccountToRecord(svc, record, r.activeAccount(record.ID))}, nil
}

// LoginAccountOffline performs a built-in subscription login under the exclusive offline lock.
func LoginAccountOffline(ctx context.Context, paths Paths, allowDefaultAutoInit bool, req LoginRequest) (LoginResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if _, _, err := validateLoginRequestUpfront(defaultRegistry, req); err != nil {
		return LoginResult{}, err
	}
	var res LoginResult
	err := WithOfflineWriteLock(ctx, paths, allowDefaultAutoInit, func() error {
		rt := newOfflineRuntime(paths)
		defer closeOfflineRuntime(rt)
		var loginErr error
		res, loginErr = rt.LoginAccount(ctx, req)
		return loginErr
	})
	return res, err
}

// ReauthorizeAccountWithOptions reauthorizes an existing OAuth/device account in place using
// sameAccountStore, rejecting key plans and legacy timestamp Kimi files without stable IDs.
func (r *Runtime) ReauthorizeAccountWithOptions(ctx context.Context, id string, req LoginRequest) (LoginResult, error) {
	if r == nil {
		return LoginResult{}, WrapOutcomeError(OutcomeUnchanged, NewAppError(ErrCodeAppNotReady, "应用还没有准备好", "", nil))
	}
	if ctx == nil {
		ctx = context.Background()
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return LoginResult{}, WrapOutcomeError(OutcomeUnchanged, NewAppError(ErrCodeInvalidAccount, "没有指定账号", "", map[string]string{"reason": "empty"}))
	}

	// Reject key-plan accounts explicitly before touching auths/.
	if records, err := r.sourceRecords(); err == nil {
		if idx := findSourceIndex(records, id); idx >= 0 && records[idx].Page != pageCustom {
			return LoginResult{}, WrapOutcomeError(OutcomeUnchanged, NewAppError(ErrCodeUnsupportedProvider, "该密钥套餐账号不支持重新授权", "", map[string]string{"reason": "browser_login"}))
		}
	}

	route, target, err := r.reauthorization(id)
	if err != nil {
		return LoginResult{}, WrapOutcomeError(OutcomeUnchanged, err)
	}
	if isLegacyTimestampKimiID(route.Provider, target.ID) {
		return LoginResult{}, WrapOutcomeError(OutcomeUnchanged, NewAppError(ErrCodeAccountMismatch, "旧版 Kimi 时间戳账号缺少稳定身份标识，请直接新增登录", "", map[string]string{"provider": route.Provider, "reason": "legacy_kimi_timestamp"}))
	}

	record, err := r.runLoginWithRequest(ctx, route, target, req)
	if err != nil {
		return LoginResult{}, err
	}
	return LoginResult{Account: oauthAccountToRecord(route.service, record, r.activeAccount(record.ID))}, nil
}

// ReauthorizeAccountOffline reauthorizes an existing OAuth/device account under the exclusive offline lock.
func ReauthorizeAccountOffline(ctx context.Context, paths Paths, allowDefaultAutoInit bool, id string, req LoginRequest) (LoginResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return LoginResult{}, WrapOutcomeError(OutcomeUnchanged, NewAppError(ErrCodeInvalidAccount, "没有指定账号", "", map[string]string{"reason": "empty"}))
	}
	var res LoginResult
	err := WithOfflineWriteLock(ctx, paths, allowDefaultAutoInit, func() error {
		rt := newOfflineRuntime(paths)
		defer closeOfflineRuntime(rt)
		var reauthErr error
		res, reauthErr = rt.ReauthorizeAccountWithOptions(ctx, id, req)
		return reauthErr
	})
	return res, err
}

func (r *Runtime) runLoginWithRequest(parentCtx context.Context, route loginRoute, target *reauthTarget, req LoginRequest) (*coreauth.Auth, error) {
	r.loginMu.Lock()
	if r.loginCancel != nil {
		r.loginMu.Unlock()
		return nil, WrapOutcomeError(OutcomeUnchanged, NewAppError(ErrCodeLoginInProgress, "已经有一个登录在进行", "", nil))
	}
	timeout := req.Timeout
	if timeout <= 0 {
		timeout = 6 * time.Minute
		if route.service.device != nil {
			timeout = 15 * time.Minute
		}
	}
	ctx, cancel := context.WithTimeout(parentCtx, timeout)
	r.loginCancel = cancel
	r.loginMu.Unlock()
	if r.emit != nil {
		r.emit("server:status", mustStatus(r))
	}

	release := func() {
		cancel()
		r.loginMu.Lock()
		r.loginCancel = nil
		r.loginMu.Unlock()
		if r.emit != nil {
			r.emit("server:status", mustStatus(r))
		}
	}

	type outcome struct {
		record *coreauth.Auth
		err    error
	}
	done := make(chan outcome, 1)
	go func() {
		record, err := r.authenticateWithOptions(ctx, route, target, req.NoOpen, req.OnDeviceCode)
		done <- outcome{record: record, err: err}
	}()

	var result outcome
	select {
	case result = <-done:
	case <-ctx.Done():
		unblockCallbackLogin(route)
		release()
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return nil, WrapOutcomeError(OutcomeUnchanged, NewAppError(ErrCodeLoginExpired, "登录已超时", "", nil))
		}
		return nil, WrapOutcomeError(OutcomeUnchanged, NewAppError(ErrCodeLoginCancelled, "登录已取消", "", nil))
	}
	release()

	if result.err != nil {
		if errors.Is(result.err, context.Canceled) {
			return nil, WrapOutcomeError(OutcomeUnchanged, NewAppError(ErrCodeLoginCancelled, "登录已取消", "", nil))
		}
		if errors.Is(result.err, context.DeadlineExceeded) {
			return nil, WrapOutcomeError(OutcomeUnchanged, NewAppError(ErrCodeLoginExpired, "登录已超时", "", nil))
		}
		var appErr *AppError
		if errors.As(result.err, &appErr) && appErr != nil {
			return nil, WrapOutcomeError(OutcomeUnchanged, appErr)
		}
		classified := ClassifyError(result.err)
		if classified.Code != ErrCodeUnknown {
			return nil, WrapOutcomeError(OutcomeUnchanged, classified)
		}
		return nil, WrapOutcomeError(OutcomeUnchanged, WrapAppError(ErrCodeLoginFailed, "登录失败: "+result.err.Error(), "", nil, result.err))
	}
	if result.record == nil {
		return nil, WrapOutcomeError(OutcomeUnchanged, NewAppError(ErrCodeLoginFailed, "登录失败: 上游没有返回账号", "", map[string]string{"reason": "no_account"}))
	}
	if r.emit != nil {
		r.emit("login:done", Account{ID: result.record.ID, Provider: result.record.Provider, Label: accountLabel(result.record)})
	}
	return result.record, nil
}

func (r *Runtime) authenticateWithOptions(ctx context.Context, route loginRoute, target *reauthTarget, noOpen bool, onDeviceCode func(DeviceLoginCode)) (*coreauth.Auth, error) {
	cfg, err := ReadConfigQuiet(r.paths.Config)
	if err != nil {
		return nil, err
	}
	cfg.AuthDir = r.paths.Auth
	proxy, err := outboundConfig(cfg.ProxyURL)
	if err != nil {
		return nil, err
	}
	cfg.ProxyURL = proxy.HTTPSProxy
	if route.TokenHost != "" && cfg.ProxyURL != "" {
		u := &url.URL{Scheme: "https", Host: route.TokenHost}
		if resolved, err := proxy.ProxyFunc()(u); err != nil {
			return nil, err
		} else if resolved == nil {
			cfg.ProxyURL = "direct"
		}
	}
	var store coreauth.Store = cancelCheckStore{Store: r.accountStore()}
	authenticator := route.Authenticator
	if device := route.service.device; device != nil {
		client := outboundClient(30*time.Second, proxy.ProxyFunc())
		defer client.CloseIdleConnections()
		emit := func(event string, data any) {
			if onDeviceCode != nil {
				if code, ok := data.(DeviceLoginCode); ok {
					onDeviceCode(code)
				}
			}
			if r.emit != nil {
				r.emit(event, data)
			}
		}
		authenticator = device.DeviceAuth(emit, client)
	}
	if target != nil {
		store = sameAccountStore{Store: store, target: *target, authDir: r.paths.Auth}
	}
	record, _, err := auth.NewManager(store, authenticator).Login(ctx, route.Provider, cfg, &auth.LoginOptions{NoBrowser: noOpen})
	return record, err
}

// RefreshAccount refreshes the model catalog for a key-plan subscription account on a live Runtime.
func (r *Runtime) RefreshAccount(id string) (AccountRecord, error) {
	if r == nil {
		return AccountRecord{}, WrapOutcomeError(OutcomeUnchanged, NewAppError(ErrCodeAppNotReady, "应用还没有准备好", "", nil))
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return AccountRecord{}, WrapOutcomeError(OutcomeUnchanged, NewAppError(ErrCodeNotFound, "账号不存在", "", map[string]string{"resource": "account"}))
	}
	registry := r.subscriptions()
	records, err := r.sourceRecords()
	if err != nil {
		return AccountRecord{}, WrapOutcomeError(OutcomeUnchanged, err)
	}
	if idx := findSourceIndex(records, id); idx >= 0 && records[idx].Page != pageCustom {
		svc := registry.byID[records[idx].Page]
		if svc == nil || svc.keyPlan == nil {
			return AccountRecord{}, WrapOutcomeError(OutcomeUnchanged, NewAppError(ErrCodeUnsupportedProvider, "该账号类型不支持目录刷新", "", map[string]string{"reason": "refresh"}))
		}
		dto, err := r.RefreshAPISource(id)
		if err != nil {
			return AccountRecord{}, WrapOutcomeError(OutcomeUnchanged, err)
		}
		return keyPlanSourceToAccountRecord(svc, dto), nil
	}

	// Check if id refers to an OAuth/device account so we return a clear unsupported error.
	if strings.TrimSpace(r.paths.Auth) != "" {
		if info, statErr := os.Stat(r.paths.Auth); statErr == nil && info.IsDir() {
			if authRecs, authErr := r.accountRecords(); authErr == nil {
				for _, rec := range authRecs {
					if rec != nil && rec.ID == id {
						return AccountRecord{}, WrapOutcomeError(OutcomeUnchanged, NewAppError(ErrCodeUnsupportedProvider, "该账号类型不支持目录刷新", "", map[string]string{"reason": "refresh"}))
					}
				}
			}
		}
	}
	return AccountRecord{}, WrapOutcomeError(OutcomeUnchanged, NewAppError(ErrCodeNotFound, "账号不存在", "", map[string]string{"resource": "account"}))
}

// RefreshAccountOffline refreshes a key-plan subscription account under the exclusive offline lock.
func RefreshAccountOffline(ctx context.Context, paths Paths, allowDefaultAutoInit bool, id string) (AccountRecord, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return AccountRecord{}, WrapOutcomeError(OutcomeUnchanged, NewAppError(ErrCodeNotFound, "账号不存在", "", map[string]string{"resource": "account"}))
	}
	var out AccountRecord
	err := WithOfflineWriteLock(ctx, paths, allowDefaultAutoInit, func() error {
		rt := newOfflineRuntime(paths)
		defer closeOfflineRuntime(rt)
		var refreshErr error
		out, refreshErr = rt.RefreshAccount(id)
		return refreshErr
	})
	return out, err
}

// DeleteManagedAccount deletes either a key-plan subscription record (sources.json)
// or an OAuth/device account file (auths/) on a live Runtime.
func (r *Runtime) DeleteManagedAccount(id string) (AccountRecord, error) {
	if r == nil {
		return AccountRecord{}, WrapOutcomeError(OutcomeUnchanged, NewAppError(ErrCodeAppNotReady, "应用还没有准备好", "", nil))
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return AccountRecord{}, WrapOutcomeError(OutcomeUnchanged, NewAppError(ErrCodeInvalidAccount, "没有指定账号", "", map[string]string{"reason": "empty"}))
	}
	registry := r.subscriptions()

	// 1. Key-plan subscription record in sources.json.
	records, err := r.sourceRecords()
	if err != nil {
		return AccountRecord{}, WrapOutcomeError(OutcomeUnchanged, err)
	}
	if idx := findSourceIndex(records, id); idx >= 0 && records[idx].Page != pageCustom {
		svc := registry.byID[records[idx].Page]
		if svc != nil && svc.keyPlan != nil {
			deleted := keyPlanSourceToAccountRecord(svc, records[idx].toDTO())
			if err := r.DeleteAPISource(id); err != nil {
				return AccountRecord{}, WrapOutcomeError(OutcomeUnchanged, err)
			}
			return deleted, nil
		}
	}

	// 2. OAuth/device account file in auths/.
	if !filepath.IsLocal(id) {
		return AccountRecord{}, WrapOutcomeError(OutcomeUnchanged, NewAppError(ErrCodeInvalidAccount, "账号无效", "", nil))
	}
	if strings.TrimSpace(r.paths.Auth) != "" {
		if info, statErr := os.Stat(r.paths.Auth); statErr == nil && info.IsDir() {
			authRecs, err := r.accountRecords()
			if err != nil {
				return AccountRecord{}, WrapOutcomeError(OutcomeUnchanged, err)
			}
			for _, rec := range authRecs {
				if rec == nil || rec.ID != id {
					continue
				}
				svc := registry.providers[rec.Provider].service
				if svc == nil {
					continue
				}
				deleted := oauthAccountToRecord(svc, rec, r.activeAccount(rec.ID))
				if err := r.DeleteAccount(id); err != nil {
					return AccountRecord{}, WrapOutcomeError(OutcomeUnchanged, err)
				}
				return deleted, nil
			}
		} else if statErr != nil && !errors.Is(statErr, os.ErrNotExist) {
			return AccountRecord{}, WrapOutcomeError(OutcomeUnchanged, WrapAppError(ErrCodeAccountReadFailed, "读取账号失败", "", nil, statErr))
		}
	}

	return AccountRecord{}, WrapOutcomeError(OutcomeUnchanged, NewAppError(ErrCodeNotFound, "账号不存在", "", map[string]string{"resource": "account"}))
}

// DeleteManagedAccountOffline deletes a key-plan or OAuth/device account under the exclusive offline lock.
func DeleteManagedAccountOffline(ctx context.Context, paths Paths, allowDefaultAutoInit bool, id string) (AccountRecord, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return AccountRecord{}, WrapOutcomeError(OutcomeUnchanged, NewAppError(ErrCodeInvalidAccount, "没有指定账号", "", map[string]string{"reason": "empty"}))
	}
	var deleted AccountRecord
	err := WithOfflineWriteLock(ctx, paths, allowDefaultAutoInit, func() error {
		rt := newOfflineRuntime(paths)
		defer closeOfflineRuntime(rt)
		var delErr error
		deleted, delErr = rt.DeleteManagedAccount(id)
		return delErr
	})
	return deleted, err
}
