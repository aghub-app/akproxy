package desktop

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	// RuntimeDiscoveryFilename is the immutable-per-boot Tier 1 discovery file under <root>.
	RuntimeDiscoveryFilename = "runtime.json"

	// RuntimeProtocolVersion is the discovery schema version written to runtime.json.
	RuntimeProtocolVersion = 1

	// Host mode identifiers written to RuntimeDiscovery.Mode.
	RuntimeModeDesktop  = "desktop"
	RuntimeModeServer   = "server"
	RuntimeModeHeadless = "headless"
)

// RuntimeDiscovery holds minimal immutable-per-boot metadata for a running host's
// Tier 1 loopback control plane. Mutable live state is queried from GET /_akproxy/v1/status.
type RuntimeDiscovery struct {
	Version         string `json:"version"`
	ProtocolVersion int    `json:"protocolVersion"`
	AppName         string `json:"appName"`
	Mode            string `json:"mode"`
	PID             int    `json:"pid"`
	Host            string `json:"host"`
	StartedAt       string `json:"startedAt"`
	ControlAddr     string `json:"controlAddr"`
	ControlToken    string `json:"controlToken"`
}

// RuntimeDiscoveryPath returns <root>/runtime.json for a non-empty root path.
func RuntimeDiscoveryPath(paths Paths) string {
	root := strings.TrimSpace(paths.Root)
	if root == "" {
		return ""
	}
	return filepath.Join(filepath.Clean(root), RuntimeDiscoveryFilename)
}

// GenerateControlToken returns a 64-character lowercase hex string encoding 256 bits
// of cryptographic randomness for per-boot Tier 1 Bearer authentication.
func GenerateControlToken() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", WrapAppError(ErrCodeConfigWrite, "生成控制面令牌失败", "", nil, err)
	}
	return hex.EncodeToString(buf), nil
}

// NewRuntimeDiscovery constructs a RuntimeDiscovery record for the current process.
func NewRuntimeDiscovery(version, mode, controlAddr, controlToken string) (RuntimeDiscovery, error) {
	mode = strings.TrimSpace(mode)
	switch mode {
	case RuntimeModeDesktop, RuntimeModeServer, RuntimeModeHeadless:
	default:
		return RuntimeDiscovery{}, NewAppError(ErrCodeConfigWrite, "运行模式无效", "", nil)
	}
	controlAddr = strings.TrimSpace(controlAddr)
	if controlAddr == "" {
		return RuntimeDiscovery{}, NewAppError(ErrCodeConfigWrite, "控制面地址无效", "", nil)
	}
	controlToken = strings.TrimSpace(controlToken)
	if controlToken == "" {
		var err error
		controlToken, err = GenerateControlToken()
		if err != nil {
			return RuntimeDiscovery{}, err
		}
	}
	version = strings.TrimSpace(version)
	if version == "" {
		version = "dev"
	}
	host, _ := os.Hostname()
	host = strings.TrimSpace(host)
	if host == "" {
		host = "localhost"
	}
	return RuntimeDiscovery{
		Version:         version,
		ProtocolVersion: RuntimeProtocolVersion,
		AppName:         AppName(),
		Mode:            mode,
		PID:             os.Getpid(),
		Host:            host,
		StartedAt:       time.Now().UTC().Format(time.RFC3339Nano),
		ControlAddr:     controlAddr,
		ControlToken:    controlToken,
	}, nil
}

// MatchesOwner reports whether d and other identify the same host boot instance
// using the {PID, StartedAt, Host} mine() ownership tuple.
func (d RuntimeDiscovery) MatchesOwner(other RuntimeDiscovery) bool {
	return d.PID > 0 &&
		d.PID == other.PID &&
		d.StartedAt != "" &&
		d.StartedAt == other.StartedAt &&
		d.Host == other.Host
}

// WriteRuntimeDiscovery atomically writes <root>/runtime.json with owner-only
// permissions enforced at file creation time.
func WriteRuntimeDiscovery(paths Paths, info RuntimeDiscovery) error {
	dest := RuntimeDiscoveryPath(paths)
	if dest == "" {
		return NewAppError(ErrCodeConfigWrite, "配置路径无效", "", map[string]string{"resource": "runtime"})
	}
	if info.ProtocolVersion <= 0 {
		info.ProtocolVersion = RuntimeProtocolVersion
	}
	if strings.TrimSpace(info.AppName) == "" {
		info.AppName = AppName()
	}
	if strings.TrimSpace(info.Mode) == "" || info.PID <= 0 ||
		strings.TrimSpace(info.StartedAt) == "" ||
		strings.TrimSpace(info.ControlAddr) == "" ||
		strings.TrimSpace(info.ControlToken) == "" {
		return NewAppError(ErrCodeConfigWrite, "运行状态元数据不完整", "", map[string]string{"resource": "runtime"})
	}
	if err := os.MkdirAll(filepath.Clean(paths.Root), 0o700); err != nil {
		return WrapAppError(ErrCodeConfigWrite, "创建配置目录失败", "", map[string]string{"resource": "runtime"}, err)
	}
	body, err := json.MarshalIndent(info, "", "  ")
	if err != nil {
		return WrapAppError(ErrCodeConfigWrite, "编码运行状态文件失败", "", map[string]string{"resource": "runtime"}, err)
	}
	if err := writeOwnerOnlyAtomic(dest, append(body, '\n')); err != nil {
		return WrapAppError(ErrCodeConfigWrite, "写入运行状态文件失败", "", map[string]string{"resource": "runtime"}, err)
	}
	return nil
}

// ReadRuntimeDiscovery reads <root>/runtime.json purely read-only.
// It returns (zero, false, nil) when the file does not exist.
func ReadRuntimeDiscovery(paths Paths) (RuntimeDiscovery, bool, error) {
	dest := RuntimeDiscoveryPath(paths)
	if dest == "" {
		return RuntimeDiscovery{}, false, nil
	}
	raw, err := os.ReadFile(dest)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return RuntimeDiscovery{}, false, nil
		}
		return RuntimeDiscovery{}, true, WrapAppError(ErrCodeConfigRead, "读取运行状态文件失败", "", map[string]string{"resource": "runtime"}, err)
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil || obj == nil {
		return RuntimeDiscovery{}, true, WrapAppError(ErrCodeConfigRead, "运行状态文件格式无效", "", map[string]string{"resource": "runtime"}, err)
	}
	var info RuntimeDiscovery
	if err := json.Unmarshal(raw, &info); err != nil {
		return RuntimeDiscovery{}, true, WrapAppError(ErrCodeConfigRead, "运行状态文件格式无效", "", map[string]string{"resource": "runtime"}, err)
	}
	return info, true, nil
}

// RemoveRuntimeDiscoveryIfMine deletes <root>/runtime.json only if its current
// {PID, StartedAt, Host} matches own (the mine() guard).
func RemoveRuntimeDiscoveryIfMine(paths Paths, own RuntimeDiscovery) error {
	dest := RuntimeDiscoveryPath(paths)
	if dest == "" {
		return nil
	}
	current, exists, err := ReadRuntimeDiscovery(paths)
	if !exists {
		return nil
	}
	if err != nil {
		return err
	}
	if !current.MatchesOwner(own) {
		return nil
	}
	if err := os.Remove(dest); err != nil && !errors.Is(err, os.ErrNotExist) {
		return WrapAppError(ErrCodeConfigWrite, "清理运行状态文件失败", "", map[string]string{"resource": "runtime"}, err)
	}
	return nil
}

func randomTempSuffix() (string, error) {
	buf := make([]byte, 12)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}
