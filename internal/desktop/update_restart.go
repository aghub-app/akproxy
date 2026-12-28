package desktop

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"
)

// The Wails helper relaunches macOS bundles via open -n, which need not
// forward the process environment. Hand off one launch independently of the
// user's config and preferences, scoped to the exact installation and build.
type updateRestart struct {
	Executable string
	Version    string
	Expires    time.Time
}

const restartFile = ".update-restart.json"

func (p Paths) RestartForUpdate(target string, restart func() error) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	body, err := json.Marshal(updateRestart{exe, target, time.Now().Add(5 * time.Minute)})
	if err != nil {
		return err
	}
	path := filepath.Join(p.Root, restartFile)
	if err := writeAtomic(path, body); err != nil {
		return err
	}
	if err := restart(); err != nil {
		_ = os.Remove(path)
		return err
	}
	return nil
}

func (p Paths) consumeUpdateRestart(version string) bool {
	path := filepath.Join(p.Root, restartFile)
	body, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	var marker updateRestart
	if json.Unmarshal(body, &marker) != nil || !time.Now().Before(marker.Expires) {
		_ = os.Remove(path)
		return false
	}
	exe, err := os.Executable()
	if err != nil || marker.Executable != exe {
		return false
	}
	// A rollback must consume the marker too, without changing its startup.
	return os.Remove(path) == nil && marker.Version == version
}
