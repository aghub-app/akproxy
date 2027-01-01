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
	// ProfileLockFilename is the OS-enforced exclusive host lock under <root>.
	ProfileLockFilename = ".akproxy.lock"

	profileLockPollInterval = 15 * time.Millisecond
)

var (
	// ErrProfileLocked indicates another host holds <root>/.akproxy.lock.
	ErrProfileLocked = errors.New("profile is locked by another process")

	// ErrProfileNotInitialized indicates a profile root has no initialized config.yaml.
	ErrProfileNotInitialized = errors.New("profile is not initialized")
)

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

// InitializeProfileLocked ensures a valid initialized profile under paths for a
// host that already holds the exclusive ProfileLock for paths.Root.
//   - On an empty or missing directory (including empty Docker bind mounts), it creates
//     the initial config.yaml, auths/, and client_keys.json, returning (true, nil).
//   - On an already initialized valid profile, it is idempotent and returns (false, nil).
//   - On a corrupt or incomplete profile, it refuses to overwrite anything and returns an error.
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
	if initialized {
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
	return true, nil
}
