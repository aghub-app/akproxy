//go:build bundledengine && !server

package plugins

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	payload "akproxy/engine"
	"ekesti.dev/scarf"
)

var engineDigest = sync.OnceValue(func() string {
	return fmt.Sprintf("%x", sha256.Sum256(payload.Image))
})

// Wails swaps just the executable. Never search for a sibling library or
// rewrite an older DLL that may still be mapped by another process.
func EnginePath() (string, error) {
	if len(payload.Image) == 0 {
		return "", Missing
	}
	base, err := os.UserCacheDir()
	if err != nil || !filepath.IsAbs(base) {
		return "", Storage
	}
	path, err := cacheEngine(base, engineDigest(), scarf.PlatformLibFilename("akplugins"), payload.Image)
	if err != nil {
		return "", Storage
	}
	return path, nil
}
