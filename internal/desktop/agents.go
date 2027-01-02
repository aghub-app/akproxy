package desktop

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

var supportedCodingAgents = []string{"claude", "codex", "opencode", "pi"}

var (
	loginShellPathOnce sync.Once
	loginShellPathDirs []string

	agentsCacheMu   sync.Mutex
	agentsCacheAt   time.Time
	agentsCacheList []string
)

const agentsCacheTTL = 5 * time.Second

// DetectInstalledAgents returns the subset of supported coding agent CLIs
// (claude, codex, opencode, pi) currently installed on the machine, in canonical order.
func DetectInstalledAgents() []string {
	return DetectInstalledAgentsExcludingEnv()
}

// DetectInstalledAgentsExcludingEnv omits additional secrets from the login shell.
func DetectInstalledAgentsExcludingEnv(clear ...string) []string {
	agentsCacheMu.Lock()
	if !agentsCacheAt.IsZero() && time.Since(agentsCacheAt) < agentsCacheTTL {
		out := append([]string{}, agentsCacheList...)
		agentsCacheMu.Unlock()
		return out
	}
	agentsCacheMu.Unlock()

	dirs := agentSearchDirs(clear...)
	found := detectAgentsInDirs(supportedCodingAgents, dirs)

	agentsCacheMu.Lock()
	agentsCacheList = append([]string{}, found...)
	agentsCacheAt = time.Now()
	agentsCacheMu.Unlock()
	return found
}

// FindBinary locates an executable by name across process PATH (respecting
// Windows PATHEXT via exec.LookPath), login-shell PATH, and common user/system
// installation directories.
func FindBinary(name string) (string, bool) {
	return FindBinaryExcludingEnv(name)
}

// FindBinaryExcludingEnv omits additional secrets from the login shell.
func FindBinaryExcludingEnv(name string, clear ...string) (string, bool) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", false
	}
	if path, err := exec.LookPath(name); err == nil {
		return path, true
	}
	return findExecutableInDirs(name, agentSearchDirs(clear...))
}

func detectAgentsInDirs(names, dirs []string) []string {
	found := make([]string, 0, len(names))
	for _, name := range names {
		if hasExecutableInDirs(name, dirs) {
			found = append(found, name)
		}
	}
	return found
}

func hasExecutableInDirs(name string, dirs []string) bool {
	_, ok := findExecutableInDirs(name, dirs)
	return ok
}

func findExecutableInDirs(name string, dirs []string) (string, bool) {
	candidates := executableCandidates(name, runtime.GOOS, os.Getenv("PATHEXT"))
	for _, dir := range dirs {
		if dir == "" {
			continue
		}
		for _, candidate := range candidates {
			full := filepath.Join(dir, candidate)
			info, err := os.Stat(full)
			if err != nil || info.IsDir() {
				continue
			}
			if runtime.GOOS == "windows" || info.Mode()&0o111 != 0 {
				return full, true
			}
		}
	}
	return "", false
}

func executableCandidates(name, goos, pathExt string) []string {
	if goos != "windows" {
		return []string{name}
	}
	exts := windowsPathExts(pathExt)
	if ext := strings.ToLower(filepath.Ext(name)); ext != "" {
		return []string{name}
	}
	candidates := make([]string, 0, len(exts))
	for _, ext := range exts {
		candidates = append(candidates, name+ext)
	}
	return candidates
}

func windowsPathExts(pathExt string) []string {
	var exts []string
	seen := make(map[string]struct{})
	for _, raw := range strings.Split(pathExt, ";") {
		ext := strings.ToLower(strings.TrimSpace(raw))
		if ext == "" {
			continue
		}
		if !strings.HasPrefix(ext, ".") {
			ext = "." + ext
		}
		if _, ok := seen[ext]; ok {
			continue
		}
		seen[ext] = struct{}{}
		exts = append(exts, ext)
	}
	if len(exts) == 0 {
		return []string{".exe", ".cmd", ".bat", ".com"}
	}
	return exts
}

func agentSearchDirs(clear ...string) []string {
	seen := make(map[string]struct{})
	var dirs []string
	add := func(dir string) {
		dir = strings.TrimSpace(dir)
		if dir == "" {
			return
		}
		clean := filepath.Clean(dir)
		if !filepath.IsAbs(clean) {
			return
		}
		if _, ok := seen[clean]; ok {
			return
		}
		seen[clean] = struct{}{}
		dirs = append(dirs, clean)
	}

	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		add(dir)
	}

	if runtime.GOOS != "windows" {
		for _, dir := range readLoginShellPath(clear...) {
			add(dir)
		}
	}

	home, _ := os.UserHomeDir()
	if runtime.GOOS == "windows" {
		if appData := os.Getenv("APPDATA"); appData != "" {
			add(filepath.Join(appData, "npm"))
		}
		if localAppData := os.Getenv("LOCALAPPDATA"); localAppData != "" {
			add(filepath.Join(localAppData, "pnpm"))
			add(filepath.Join(localAppData, "Programs", "GitHub CLI"))
		}
		if programFiles := os.Getenv("ProgramFiles"); programFiles != "" {
			add(filepath.Join(programFiles, "GitHub CLI"))
		}
		if home != "" {
			add(filepath.Join(home, ".bun", "bin"))
			add(filepath.Join(home, ".volta", "bin"))
			add(filepath.Join(home, ".local", "bin"))
			add(filepath.Join(home, ".claude", "local"))
			add(filepath.Join(home, ".opencode", "bin"))
		}
		return dirs
	}

	if home != "" {
		for _, rel := range []string{
			filepath.Join(".local", "bin"),
			filepath.Join(".opencode", "bin"),
			filepath.Join(".claude", "local"),
			filepath.Join(".bun", "bin"),
			filepath.Join(".volta", "bin"),
			filepath.Join(".npm-global", "bin"),
			filepath.Join("Library", "pnpm"),
			filepath.Join(".local", "share", "pnpm"),
			filepath.Join(".asdf", "shims"),
			filepath.Join(".local", "share", "mise", "shims"),
			filepath.Join(".nix-profile", "bin"),
		} {
			add(filepath.Join(home, rel))
		}
		if matches, err := filepath.Glob(filepath.Join(home, ".nvm", "versions", "node", "*", "bin")); err == nil {
			for _, m := range matches {
				add(m)
			}
		}
		if matches, err := filepath.Glob(filepath.Join(home, ".fnm", "node-versions", "*", "installation", "bin")); err == nil {
			for _, m := range matches {
				add(m)
			}
		}
	}
	if user := strings.TrimSpace(os.Getenv("USER")); user != "" {
		add(filepath.Join("/etc/profiles/per-user", user, "bin"))
	}
	for _, sysDir := range []string{
		"/run/current-system/sw/bin",
		"/opt/homebrew/bin",
		"/usr/local/bin",
		"/usr/bin",
		"/bin",
	} {
		add(sysDir)
	}
	return dirs
}

func scrubbedLoginShellEnv(env []string, clear ...string) []string {
	drop := map[string]bool{"AKPROXY_WEB_TOKEN": true, "AKPROXY_CONTROL_TOKEN": true, "AKPROXY_CLI_KEY": true}
	for _, key := range clear {
		drop[strings.ToUpper(key)] = true
	}
	out := make([]string, 0, len(env))
	for _, entry := range env {
		key, _, ok := strings.Cut(entry, "=")
		if ok && drop[strings.ToUpper(key)] {
			continue
		}
		out = append(out, entry)
	}
	return out
}

func readLoginShellPath(clear ...string) []string {
	loginShellPathOnce.Do(func() {
		shell := strings.TrimSpace(os.Getenv("SHELL"))
		if shell == "" {
			shell = "/bin/zsh"
		}
		ctx, cancel := context.WithTimeout(context.Background(), 800*time.Millisecond)
		defer cancel()
		cmd := exec.CommandContext(ctx, shell, "-lc", `printf '%s' "$PATH"`)
		cmd.Env = scrubbedLoginShellEnv(os.Environ(), clear...)
		out, err := cmd.Output()
		if err != nil {
			return
		}
		loginShellPathDirs = filepath.SplitList(strings.TrimSpace(string(out)))
	})
	return loginShellPathDirs
}
