package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	// ProfileLockFilename is the OS-enforced exclusive host/writer lock under <root>.
	ProfileLockFilename = ".akproxy.lock"

	// ProfileMetaFilename persists the profile ownership protocol version under <root>.
	ProfileMetaFilename = "profile.json"

	// OwnershipProtocolVersion is the current profile lock ownership protocol version.
	OwnershipProtocolVersion = 1

	profileLockPollInterval = 15 * time.Millisecond
)

var (
	// ErrProfileLocked indicates another host or CLI writer holds <root>/.akproxy.lock.
	ErrProfileLocked = errors.New("profile is locked by another process")

	// ErrProfileNotInitialized indicates a profile root has no initialized config.yaml.
	ErrProfileNotInitialized = errors.New("profile is not initialized")

	// ErrProfileMigrationRequired indicates an initialized legacy profile lacks
	// ownershipProtocol >= 1 in profile.json and must be migrated before offline writes.
	ErrProfileMigrationRequired = errors.New("profile requires ownership protocol migration")
)

// ProfileMeta describes the ownership protocol metadata stored in <root>/profile.json.
type ProfileMeta struct {
	OwnershipProtocol int `json:"ownershipProtocol"`
}

// ProfileLock represents an acquired OS-enforced exclusive lock on <root>/.akproxy.lock.
type ProfileLock struct {
	path     string
	file     *os.File
	mu       sync.Mutex
	released bool
}

// Path returns the filesystem path of the locked file.
func (l *ProfileLock) Path() string {
	if l == nil {
		return ""
	}
	return l.path
}

// ProfileLockPath returns <root>/.akproxy.lock for a non-empty root path.
func ProfileLockPath(root string) string {
	root = strings.TrimSpace(root)
	if root == "" {
		return ""
	}
	return filepath.Join(filepath.Clean(root), ProfileLockFilename)
}

// ProfileMetaPath returns <root>/profile.json for a non-empty root path.
func ProfileMetaPath(root string) string {
	root = strings.TrimSpace(root)
	if root == "" {
		return ""
	}
	return filepath.Join(filepath.Clean(root), ProfileMetaFilename)
}

// AcquireProfileLock attempts a non-blocking exclusive OS lock on <root>/.akproxy.lock.
// It returns ErrProfileLocked immediately when another process or handle holds the lock.
func AcquireProfileLock(root string) (*ProfileLock, error) {
	root = strings.TrimSpace(root)
	if root == "" {
		return nil, NewAppError(ErrCodeConfigWrite, "配置目录无效", "", nil)
	}
	cleanRoot := filepath.Clean(root)
	if info, err := os.Stat(cleanRoot); err == nil && !info.IsDir() {
		return nil, NewAppError(ErrCodeConfigRead, "配置目录不是文件夹", "", nil)
	}
	if err := os.MkdirAll(cleanRoot, 0o700); err != nil {
		return nil, WrapAppError(ErrCodeConfigWrite, "创建配置目录失败", "", nil, err)
	}
	lockPath := filepath.Join(cleanRoot, ProfileLockFilename)
	return acquireProfileLockFile(lockPath)
}

// AcquireProfileLockContext acquires the exclusive profile lock, polling until
// the lock becomes available or ctx is done.
func AcquireProfileLockContext(ctx context.Context, root string) (*ProfileLock, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	for {
		lock, err := AcquireProfileLock(root)
		if err == nil {
			return lock, nil
		}
		if !errors.Is(err, ErrProfileLocked) {
			return nil, err
		}
		if ctxErr := ctx.Err(); ctxErr != nil {
			if errors.Is(ctxErr, context.DeadlineExceeded) {
				return nil, fmt.Errorf("%w: %w", ErrProfileLocked, ctxErr)
			}
			return nil, ctxErr
		}
		timer := time.NewTimer(profileLockPollInterval)
		select {
		case <-ctx.Done():
			timer.Stop()
			ctxErr := ctx.Err()
			if errors.Is(ctxErr, context.DeadlineExceeded) {
				return nil, fmt.Errorf("%w: %w", ErrProfileLocked, ctxErr)
			}
			return nil, ctxErr
		case <-timer.C:
		}
	}
}

// Release unlocks and closes the profile lock. Calling Release more than once
// or on a nil receiver is a safe no-op. The lock file itself is intentionally
// left on disk to avoid Unix flock inode races.
func (l *ProfileLock) Release() error {
	if l == nil {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.released {
		return nil
	}
	l.released = true
	return releaseProfileLockFile(l)
}

func (l *ProfileLock) holdsRoot(root string) bool {
	if l == nil {
		return false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.released {
		return false
	}
	return filepathClean(l.path) == filepathClean(ProfileLockPath(root))
}

// ReadOwnershipProtocol reads <root>/profile.json purely read-only.
// It returns (0, nil) when profile.json does not exist.
func ReadOwnershipProtocol(paths Paths) (int, error) {
	metaPath := ProfileMetaPath(paths.Root)
	if metaPath == "" {
		return 0, NewAppError(ErrCodeConfigRead, "配置路径无效", "", map[string]string{"resource": "profile"})
	}
	raw, err := os.ReadFile(metaPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return 0, nil
		}
		return 0, WrapAppError(ErrCodeConfigRead, "读取配置元数据失败", "", map[string]string{"resource": "profile"}, err)
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil || obj == nil {
		return 0, WrapAppError(ErrCodeConfigRead, "配置元数据格式无效", "", map[string]string{"resource": "profile"}, err)
	}
	var meta ProfileMeta
	if err := json.Unmarshal(raw, &meta); err != nil || meta.OwnershipProtocol < 0 {
		return 0, WrapAppError(ErrCodeConfigRead, "配置元数据格式无效", "", map[string]string{"resource": "profile"}, err)
	}
	return meta.OwnershipProtocol, nil
}

// WriteOwnershipProtocol atomically writes {"ownershipProtocol": 1} (owner-only)
// to <root>/profile.json. Callers must hold the exclusive profile lock.
// If an existing valid profile.json already records a newer protocol version,
// it is preserved rather than downgraded.
func WriteOwnershipProtocol(paths Paths) error {
	metaPath := ProfileMetaPath(paths.Root)
	if metaPath == "" {
		return NewAppError(ErrCodeConfigWrite, "配置路径无效", "", map[string]string{"resource": "profile"})
	}
	if err := os.MkdirAll(filepath.Clean(paths.Root), 0o700); err != nil {
		return WrapAppError(ErrCodeConfigWrite, "创建配置目录失败", "", map[string]string{"resource": "profile"}, err)
	}
	proto := OwnershipProtocolVersion
	if existing, err := ReadOwnershipProtocol(paths); err == nil && existing > proto {
		proto = existing
	}
	body, err := json.MarshalIndent(ProfileMeta{OwnershipProtocol: proto}, "", "  ")
	if err != nil {
		return WrapAppError(ErrCodeConfigWrite, "编码配置元数据失败", "", map[string]string{"resource": "profile"}, err)
	}
	if err := writeOwnerOnlyAtomic(metaPath, append(body, '\n')); err != nil {
		return WrapAppError(ErrCodeConfigWrite, "写入配置元数据失败", "", map[string]string{"resource": "profile"}, err)
	}
	return nil
}

// IsProfileInitialized judges valid profile state purely read-only:
//   - Empty or missing directories (including Docker empty bind-mount dirs) return (false, nil).
//   - A readable, valid config.yaml passing saved-config checks (and valid sources.json if present) returns (true, nil).
//   - A corrupt, unreadable, or incomplete config.yaml (or non-dir root/auth path) returns (false, *AppError{Code: ErrCodeConfigRead}).
func IsProfileInitialized(paths Paths) (bool, error) {
	if strings.TrimSpace(paths.Root) == "" || strings.TrimSpace(paths.Config) == "" {
		return false, NewAppError(ErrCodeConfigRead, "配置路径无效", "", nil)
	}
	if rootInfo, err := os.Stat(paths.Root); err == nil {
		if !rootInfo.IsDir() {
			return false, NewAppError(ErrCodeConfigRead, "配置目录不是文件夹", "", nil)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return false, WrapAppError(ErrCodeConfigRead, "读取配置目录失败", "", nil, err)
	}

	cfgInfo, err := os.Stat(paths.Config)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			if strings.TrimSpace(paths.Auth) != "" {
				if authInfo, authErr := os.Stat(paths.Auth); authErr == nil && !authInfo.IsDir() {
					return false, NewAppError(ErrCodeConfigRead, "账号目录不是文件夹", "", nil)
				}
			}
			return false, nil
		}
		return false, WrapAppError(ErrCodeConfigRead, "读取配置失败", "", nil, err)
	}
	if cfgInfo.IsDir() {
		return false, NewAppError(ErrCodeConfigRead, "配置路径是目录而非文件", "", nil)
	}

	cfg, err := ReadConfigQuiet(paths.Config)
	if err != nil {
		return false, err
	}
	if err := ValidateSavedConfig(cfg, paths.Auth); err != nil {
		cause := err
		var inner *AppError
		if errors.As(err, &inner) && inner != nil {
			if strings.TrimSpace(inner.Detail) != "" {
				cause = errors.New(strings.TrimSpace(inner.Detail))
			} else if inner.Code != "" {
				cause = fmt.Errorf("invalid saved config: %s", inner.Code)
			}
		}
		return false, WrapAppError(ErrCodeConfigRead, "配置不完整或无效", "", nil, cause)
	}
	if _, err := ReadSourcesSnapshot(paths); err != nil {
		return false, err
	}
	return true, nil
}

func normalizeInitialHost(initialHost string) (string, error) {
	host := strings.TrimSpace(initialHost)
	if host == "" {
		return "127.0.0.1", nil
	}
	if host == "0.0.0.0" {
		return host, nil
	}
	if host == "::" || host == "[::]" {
		return "[::]", nil
	}
	if ip := net.ParseIP(host); ip != nil && strings.Contains(host, ":") {
		host = "[" + ip.String() + "]"
	}
	if err := validateListenHostSyntax(host); err != nil {
		return "", err
	}
	return host, nil
}

// InitializeProfile ensures a valid initialized profile under paths while holding
// the exclusive profile lock.
//   - On an empty or missing directory (including empty Docker bind mounts), it creates
//     the initial config.yaml, auths/, client_keys.json, and profile.json (ownershipProtocol: 1),
//     returning (true, nil).
//   - On an already initialized valid profile, it is idempotent (ensuring ownershipProtocol >= 1)
//     and returns (false, nil).
//   - On a corrupt or incomplete profile, it refuses to overwrite anything and returns an error.
func InitializeProfile(paths Paths, initialHost string) (created bool, err error) {
	host, err := normalizeInitialHost(initialHost)
	if err != nil {
		return false, err
	}
	if strings.TrimSpace(paths.Root) == "" || strings.TrimSpace(paths.Config) == "" || strings.TrimSpace(paths.Auth) == "" {
		return false, NewAppError(ErrCodeConfigRead, "配置路径无效", "", nil)
	}
	// Pre-check corrupt existing config before creating or touching .akproxy.lock.
	if _, statErr := os.Stat(paths.Config); statErr == nil {
		if _, initErr := IsProfileInitialized(paths); initErr != nil {
			return false, initErr
		}
	} else if statErr != nil && !errors.Is(statErr, os.ErrNotExist) {
		return false, WrapAppError(ErrCodeConfigRead, "读取配置失败", "", nil, statErr)
	}
	if _, protoErr := ReadOwnershipProtocol(paths); protoErr != nil {
		return false, protoErr
	}

	lock, err := AcquireProfileLock(paths.Root)
	if err != nil {
		return false, err
	}
	defer func() {
		_ = lock.Release()
	}()
	return InitializeProfileLocked(lock, paths, host)
}

// InitializeProfileLocked performs InitializeProfile for a caller that already
// holds the exclusive ProfileLock for paths.Root.
func InitializeProfileLocked(lock *ProfileLock, paths Paths, initialHost string) (created bool, err error) {
	if !lock.holdsRoot(paths.Root) {
		return false, NewAppError(ErrCodeConfigWrite, "未持有配置目录独占锁", "", nil)
	}
	host, err := normalizeInitialHost(initialHost)
	if err != nil {
		return false, err
	}
	if strings.TrimSpace(paths.Root) == "" || strings.TrimSpace(paths.Config) == "" || strings.TrimSpace(paths.Auth) == "" {
		return false, NewAppError(ErrCodeConfigRead, "配置路径无效", "", nil)
	}

	initialized, err := IsProfileInitialized(paths)
	if err != nil {
		return false, err
	}
	proto, err := ReadOwnershipProtocol(paths)
	if err != nil {
		return false, err
	}
	if initialized {
		if proto < OwnershipProtocolVersion {
			if err := WriteOwnershipProtocol(paths); err != nil {
				return false, err
			}
		}
		return false, nil
	}

	// Refuse to silently initialize over a corrupt sources.json sitting in a partial dir.
	sourcesPath := filepath.Join(paths.Root, "sources.json")
	if raw, readErr := os.ReadFile(sourcesPath); readErr == nil {
		var file apiSourcesFile
		if jsonErr := json.Unmarshal(raw, &file); jsonErr != nil || file.Sources == nil || file.Version < 0 || file.Version > 2 {
			return false, NewAppError(ErrCodeConfigRead, "解析 API 上游列表失败，文件损坏或版本不支持", "", map[string]string{"resource": "sources"})
		}
	} else if !errors.Is(readErr, os.ErrNotExist) {
		return false, WrapAppError(ErrCodeConfigRead, "读取 API 上游列表失败", "", map[string]string{"resource": "sources"}, readErr)
	}

	if err := ensureWithHost(paths, host); err != nil {
		return false, err
	}
	if err := WriteOwnershipProtocol(paths); err != nil {
		return false, err
	}
	return true, nil
}

// MigrateProfileLock acquires the exclusive profile lock, verifies that the
// profile is already initialized and valid, and writes {"ownershipProtocol": 1}
// to <root>/profile.json.
func MigrateProfileLock(paths Paths) error {
	if strings.TrimSpace(paths.Root) == "" || strings.TrimSpace(paths.Config) == "" {
		return NewAppError(ErrCodeConfigRead, "配置路径无效", "", nil)
	}
	// Do not create missing directories or lock files for an uninitialized root.
	if _, err := os.Stat(paths.Config); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return ErrProfileNotInitialized
		}
		return WrapAppError(ErrCodeConfigRead, "读取配置失败", "", nil, err)
	}
	lock, err := AcquireProfileLock(paths.Root)
	if err != nil {
		return err
	}
	defer func() {
		_ = lock.Release()
	}()
	initialized, err := IsProfileInitialized(paths)
	if err != nil {
		return err
	}
	if !initialized {
		return ErrProfileNotInitialized
	}
	if _, err := ReadOwnershipProtocol(paths); err != nil {
		return err
	}
	return WriteOwnershipProtocol(paths)
}
