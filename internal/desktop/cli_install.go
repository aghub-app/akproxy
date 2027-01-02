package desktop

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"akproxy/internal/probe"
)

const (
	cliPathBegin = "# akproxy cli"
	cliPathEnd   = "# end akproxy cli"
)

var cliInstall struct {
	mu     sync.Mutex
	error  string
	detail *AppError
}

// CLIStatus reports whether the CLI is enabled and the latest install failure.
type CLIStatus struct {
	Enabled     bool      `json:"enabled"`
	Error       string    `json:"error"`
	ErrorDetail *AppError `json:"errorDetail,omitempty"`
}

// CurrentCLIStatus returns the last install or removal error for this process.
func CurrentCLIStatus(enabled bool) CLIStatus {
	cliInstall.mu.Lock()
	defer cliInstall.mu.Unlock()
	return CLIStatus{Enabled: enabled, Error: cliInstall.error, ErrorDetail: cliInstall.detail}
}

// RememberCLIError records the startup installation result for the renderer.
func RememberCLIError(err error) {
	cliInstall.mu.Lock()
	defer cliInstall.mu.Unlock()
	if err == nil {
		cliInstall.error = ""
		cliInstall.detail = nil
		return
	}
	cliInstall.error = err.Error()
	cliInstall.detail = ClassifyError(err)
}

// ApplyCLIInstall puts the bundled CLI on the user PATH, or removes it.
// version is the running app version. "dev" always replaces the installed command.
// Any other version replaces it only when `akproxy --version` does not match.
func ApplyCLIInstall(enabled bool, version string) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return WrapAppError(ErrCodeCLIInstallFailed, "找不到用户目录", "", map[string]string{"reason": "home"}, err)
	}
	return applyCLIInstallAtHome(home, enabled, version, BundledCLI)
}

func applyCLIInstallAtHome(home string, enabled bool, version string, findBundled func() (string, error)) error {
	bundled := ""
	if enabled {
		// Recovery also works when the bundled command is missing.
		recoverInstalledCLI(home)
		var err error
		bundled, err = findBundled()
		if err != nil {
			return err
		}
	}
	return syncCLIInstall(home, bundled, enabled, version)
}

// BundledCLI is the CLI shipped beside the desktop executable.
func BundledCLI() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", WrapAppError(ErrCodeCLIInstallFailed, "找不到随附的命令行程序", "", map[string]string{"reason": "missing_cli"}, err)
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	name := "akproxy-cli"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	candidate := filepath.Join(filepath.Dir(exe), name)
	info, err := os.Stat(candidate)
	if err != nil || info.IsDir() {
		return "", NewAppError(ErrCodeCLIInstallFailed, "找不到随附的命令行程序", "", map[string]string{"reason": "missing_cli"})
	}
	return candidate, nil
}

var managedCLIAppNames = []string{"akproxy", "akproxy-dev"}

func cliBinDir(home string) string {
	return filepath.Join(home, ".local", "bin")
}

func cliPathLockPath(home string) string {
	return filepath.Join(home, ".akproxy-cli-path.lock")
}

func cliCommandPathFor(home, appName string) string {
	name := appName
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return filepath.Join(cliBinDir(home), name)
}

func cliMarkerPathFor(home, appName string) string {
	return filepath.Join(cliBinDir(home), "."+appName+"-cli")
}

func cliCommandPath(home string) string {
	return cliCommandPathFor(home, AppName())
}

func cliMarkerPath(home string) string {
	return cliMarkerPathFor(home, AppName())
}

func installedCLIVersion(path string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out, err := probe.CommandContext(ctx, path, "--version").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func syncCLIInstall(home, bundled string, enabled bool, version string) error {
	unlockPath, err := acquireCLIPathLock(home)
	if err != nil {
		if enabled && version != "dev" && canInstallCLI(home, bundled) && installedCLIVersion(cliCommandPath(home)) == version {
			return ensureUserPath(home)
		}
		reason := "install"
		msg := "无法安装 akproxy 命令"
		if !enabled {
			reason = "remove"
			msg = "无法移除 akproxy 命令"
		}
		return WrapAppError(ErrCodeCLIInstallFailed, msg, "", map[string]string{"reason": reason}, err)
	}
	defer unlockPath()

	if enabled {
		if version != "dev" && !canInstallCLI(home, bundled) {
			return NewAppError(ErrCodeCLIInstallFailed, "已有未受管的 akproxy 命令，请先将其移走", "", map[string]string{"reason": "conflict"})
		}
		dest := cliCommandPath(home)
		cleanupStaleCLIInstall(home)
		if version != "dev" && installedCLIVersion(dest) == version {
			return ensureUserPath(home)
		}
		if err := installCLIBinary(bundled, dest); err != nil {
			return err
		}
		if err := os.WriteFile(cliMarkerPath(home), []byte(dest+"\n"), 0o644); err != nil {
			return WrapAppError(ErrCodeCLIInstallFailed, "无法安装 akproxy 命令", "", map[string]string{"reason": "install"}, err)
		}
		if err := ensureUserPath(home); err != nil {
			return err
		}
		return nil
	}
	return removeInstalledCLI(home)
}

func hasOtherInstalledCLI(home string) bool {
	current := AppName()
	for _, peer := range managedCLIAppNames {
		if peer == current {
			continue
		}
		body, err := os.ReadFile(cliMarkerPathFor(home, peer))
		if err != nil {
			continue
		}
		expected := cliCommandPathFor(home, peer)
		if !pathEqual(strings.TrimSpace(string(body)), expected) {
			continue
		}
		if info, err := os.Stat(expected); err == nil && !info.IsDir() {
			return true
		}
	}
	return false
}

func removeInstalledCLI(home string) error {
	marker := cliMarkerPath(home)
	body, err := os.ReadFile(marker)
	if err != nil {
		if os.IsNotExist(err) {
			if runtime.GOOS != "windows" && !hasOtherInstalledCLI(home) {
				return removeUserPath(home)
			}
			return nil
		}
		return WrapAppError(ErrCodeCLIInstallFailed, "无法移除 akproxy 命令", "", map[string]string{"reason": "remove"}, err)
	}
	dest := strings.TrimSpace(string(body))
	if dest != cliCommandPath(home) {
		if runtime.GOOS == "windows" {
			return nil // A marker for another command grants no ownership.
		}
		return NewAppError(ErrCodeCLIInstallFailed, "无法移除 akproxy 命令", "", map[string]string{"reason": "remove"})
	}
	// Windows recovery runs before the PATH lock and can restore a backup
	// between deleting the command and removing its marker.
	unlock, err := acquireCLIRemovalLock(dest)
	if err != nil {
		return WrapAppError(ErrCodeCLIInstallFailed, "无法移除 akproxy 命令", "", map[string]string{"reason": "lock"}, err)
	}
	defer unlock()
	owned, err := ownsInstalledCLI(dest, dest)
	if err != nil {
		return WrapAppError(ErrCodeCLIInstallFailed, "无法核验 akproxy 命令", "", map[string]string{"reason": "remove"}, err)
	}
	if !owned {
		return nil
	}
	if err := os.Remove(dest); err != nil && !os.IsNotExist(err) {
		return WrapAppError(ErrCodeCLIInstallFailed, "无法移除 akproxy 命令", "", map[string]string{"reason": "remove"}, err)
	}
	cleanupRemovedCLIInstall(dest)
	if err := os.Remove(marker); err != nil && !os.IsNotExist(err) {
		return WrapAppError(ErrCodeCLIInstallFailed, "无法移除 akproxy 命令", "", map[string]string{"reason": "remove"}, err)
	}
	if hasOtherInstalledCLI(home) {
		return nil
	}
	return removeUserPath(home)
}

func pathBlock() string {
	return cliPathBegin + "\nexport PATH=\"$HOME/.local/bin:$PATH\"\n" + cliPathEnd + "\n"
}

func stripCLIBlock(body string) string {
	for {
		start := strings.Index(body, cliPathBegin)
		if start < 0 {
			return body
		}
		rel := strings.Index(body[start:], cliPathEnd)
		if rel < 0 {
			return body
		}
		end := start + rel + len(cliPathEnd)
		if end < len(body) && body[end] == '\n' {
			end++
		}
		body = body[:start] + body[end:]
	}
}

func shellStartupFiles(home string) []string {
	switch runtime.GOOS {
	case "darwin":
		return []string{filepath.Join(home, ".zprofile"), filepath.Join(home, ".zshrc")}
	case "linux":
		return []string{filepath.Join(home, ".profile"), filepath.Join(home, ".bashrc")}
	default:
		return nil
	}
}

func ensureShellPath(home string) error {
	block := pathBlock()
	for _, path := range shellStartupFiles(home) {
		body, err := os.ReadFile(path)
		if err != nil && !os.IsNotExist(err) {
			return WrapAppError(ErrCodeCLIInstallFailed, "无法写入终端 PATH", "", map[string]string{"reason": "path"}, err)
		}
		text := string(body)
		if strings.Contains(text, cliPathBegin) {
			continue
		}
		next := text
		if next != "" && !strings.HasSuffix(next, "\n") {
			next += "\n"
		}
		if err := os.WriteFile(path, []byte(next+block), 0o644); err != nil {
			return WrapAppError(ErrCodeCLIInstallFailed, "无法写入终端 PATH", "", map[string]string{"reason": "path"}, err)
		}
	}
	return nil
}

func removeShellPath(home string) error {
	for _, path := range shellStartupFiles(home) {
		body, err := os.ReadFile(path)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return WrapAppError(ErrCodeCLIInstallFailed, "无法写入终端 PATH", "", map[string]string{"reason": "path"}, err)
		}
		next := stripCLIBlock(string(body))
		if next == string(body) {
			continue
		}
		if strings.TrimSpace(next) == "" {
			if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
				return WrapAppError(ErrCodeCLIInstallFailed, "无法写入终端 PATH", "", map[string]string{"reason": "path"}, err)
			}
			continue
		}
		if err := os.WriteFile(path, []byte(next), 0o644); err != nil {
			return WrapAppError(ErrCodeCLIInstallFailed, "无法写入终端 PATH", "", map[string]string{"reason": "path"}, err)
		}
	}
	return nil
}

// MergePathDir prepends dir when it is not already listed.
func MergePathDir(existing, dir string) (string, bool) {
	if pathHasDir(existing, dir) {
		return existing, false
	}
	if strings.TrimSpace(existing) == "" {
		return dir, true
	}
	return dir + string(os.PathListSeparator) + existing, true
}

// DropPathDir removes dir from a PATH list.
func DropPathDir(existing, dir string) (string, bool) {
	parts := strings.Split(existing, string(os.PathListSeparator))
	kept := make([]string, 0, len(parts))
	changed := false
	for _, part := range parts {
		if pathEqual(part, dir) {
			changed = true
			continue
		}
		if part == "" {
			continue
		}
		kept = append(kept, part)
	}
	if !changed {
		return existing, false
	}
	return strings.Join(kept, string(os.PathListSeparator)), true
}

func pathHasDir(existing, dir string) bool {
	for _, part := range strings.Split(existing, string(os.PathListSeparator)) {
		if pathEqual(part, dir) {
			return true
		}
	}
	return false
}

func pathEqual(left, right string) bool {
	left = strings.TrimSpace(left)
	right = strings.TrimSpace(right)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(filepath.Clean(left), filepath.Clean(right))
	}
	return filepath.Clean(left) == filepath.Clean(right)
}
