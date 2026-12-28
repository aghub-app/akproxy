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
	agentsCacheMu.Lock()
	if !agentsCacheAt.IsZero() && time.Since(agentsCacheAt) < agentsCacheTTL {
		out := append([]string{}, agentsCacheList...)
		agentsCacheMu.Unlock()
		return out
	}
	agentsCacheMu.Unlock()

	dirs := agentSearchDirs()
	found := detectAgentsInDirs(supportedCodingAgents, dirs)

	agentsCacheMu.Lock()
	agentsCacheList = append([]string{}, found...)
	agentsCacheAt = time.Now()
	agentsCacheMu.Unlock()
	return found
}

// FindBinary locates an executable by name across process PATH, login-shell PATH,
// and common user/system installation directories.
func FindBinary(name string) (string, bool) {
	return findExecutableInDirs(name, agentSearchDirs())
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
	candidates := []string{name}
	if runtime.GOOS == "windows" {
		candidates = []string{name + ".exe", name + ".cmd", name + ".bat", name}
	}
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

func agentSearchDirs() []string {
	seen := make(map[string]struct{})
	var dirs []string
	add := func(dir string) {
		dir = strings.TrimSpace(dir)
		if dir == "" {
			return
		}
		clean := filepath.Clean(dir)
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
		for _, dir := range readLoginShellPath() {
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

func readLoginShellPath() []string {
	loginShellPathOnce.Do(func() {
		shell := strings.TrimSpace(os.Getenv("SHELL"))
		if shell == "" {
			shell = "/bin/zsh"
		}
		ctx, cancel := context.WithTimeout(context.Background(), 800*time.Millisecond)
		defer cancel()
		out, err := exec.CommandContext(ctx, shell, "-lc", `printf '%s' "$PATH"`).Output()
		if err != nil {
			return
		}
		loginShellPathDirs = filepath.SplitList(strings.TrimSpace(string(out)))
	})
	return loginShellPathDirs
}
