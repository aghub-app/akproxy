package desktop

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// appDirName can be overridden at link time via -X akproxy/internal/desktop.appDirName=akproxy-dev.
var appDirName = "akproxy"

// AppName returns the active application profile/command name.
func AppName() string {
	if name := strings.TrimSpace(appDirName); name != "" {
		return name
	}
	return "akproxy"
}

// DefaultPort returns the default local proxy listen port for the active AppName.
func DefaultPort() int {
	if AppName() == "akproxy-dev" {
		return 18317
	}
	return defaultPort
}

// Paths are the app-owned config and account locations.
type Paths struct {
	Root   string
	Config string
	Auth   string
}

// Resolve returns the user-config locations for this app.
func Resolve() (Paths, error) {
	if root := os.Getenv("AKPROXY_CONFIG_DIR"); root != "" {
		abs, err := filepath.Abs(root)
		if err != nil {
			return Paths{}, err
		}
		return ResolveDir(abs), nil
	}
	base, err := os.UserConfigDir()
	if err != nil {
		return Paths{}, WrapAppError(ErrCodeConfigRead, "找不到用户配置目录", "", nil, err)
	}
	return ResolveDir(filepath.Join(base, AppName())), nil
}

// ResolveDir builds the app-owned config and account locations under an explicit root
// without consulting os.UserConfigDir().
func ResolveDir(root string) Paths {
	if strings.TrimSpace(root) == "" {
		return Paths{}
	}
	root = filepath.Clean(root)
	return Paths{
		Root:   root,
		Config: filepath.Join(root, "config.yaml"),
		Auth:   filepath.Join(root, "auths"),
	}
}

// Ensure creates the data directories and the first config file.
func Ensure(p Paths) error { return ensureWithHost(p, "127.0.0.1") }

func ensureWithHost(p Paths, host string) error {
	if err := os.MkdirAll(p.Auth, 0o700); err != nil {
		return WrapAppError(ErrCodeConfigWrite, "创建账号目录失败", "", nil, err)
	}
	if _, err := os.Stat(p.Config); err == nil {
		return nil
	} else if !os.IsNotExist(err) {
		return WrapAppError(ErrCodeConfigRead, "读取配置失败", "", nil, err)
	}
	key, err := newClientKey()
	if err != nil {
		return err
	}
	body := initialConfig(p.Auth, key, host)
	if err := os.WriteFile(p.Config, []byte(body), 0o600); err != nil {
		return WrapAppError(ErrCodeConfigWrite, "写入初始配置失败", "", nil, err)
	}
	_ = syncClientKeyMeta(p.Root, []string{key}, []ClientKeyEntry{{Key: key, CreatedAt: time.Now().UTC().Format(time.RFC3339)}}, time.Now())
	return nil
}

func newClientKey() (string, error) {
	buf := make([]byte, 24)
	if _, err := rand.Read(buf); err != nil {
		return "", WrapAppError(ErrCodeConfigWrite, "生成客户端密钥失败", "", nil, err)
	}
	return "sk-" + hex.EncodeToString(buf), nil
}

func defaultConfig(authDir, clientKey string) string {
	return initialConfig(authDir, clientKey, "127.0.0.1")
}

func initialConfig(authDir, clientKey, host string) string {
	return fmt.Sprintf(`# akproxy 自己的配置。账号目录由应用固定，不要改到别处。
host: %q
port: %d
auth-dir: %q
api-keys:
  - %q
debug: false
proxy-url: ""
request-retry: 3
routing:
  strategy: "round-robin"
remote-management:
  allow-remote: false
  secret-key: ""
  disable-control-panel: true
ws-auth: true
`, host, DefaultPort(), authDir, clientKey)
}
