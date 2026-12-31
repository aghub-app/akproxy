//go:build bundledengine && !server

package plugins

import (
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"

	"akproxy/internal/plugins/bridge"
)

func TestBundledEngineRetry(t *testing.T) {
	// The child starts with no resident library. Windows releases its DLL
	// when the child exits, before the parent removes the private cache.
	root := os.Getenv("AK_TEST_BUNDLED_CACHE")
	if root == "" {
		cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestBundledEngineRetry$", "-test.v")
		cmd.Env = append(os.Environ(), "AK_TEST_BUNDLED_CACHE="+t.TempDir(),
			"AK_TEST_ENGINE=", "SCARF_TEST_LIB=", "SCARF_AKPLUGINS_LIB=missing")
		out, err := cmd.CombinedOutput()
		t.Logf("%s", out)
		check(t, err)
		return
	}
	cache, err := os.MkdirTemp(root, "cache-")
	check(t, err)
	t.Setenv("LOCALAPPDATA", cache)
	t.Setenv("XDG_CACHE_HOME", cache)
	t.Setenv("HOME", cache)
	base, err := os.UserCacheDir()
	check(t, err)
	rel, err := filepath.Rel(cache, base)
	if err != nil || !filepath.IsLocal(rel) {
		t.Fatal("cache escaped the test directory")
	}
	check(t, os.MkdirAll(base, 0700))
	conflict := filepath.Join(base, "akproxy-engines")
	check(t, os.WriteFile(conflict, []byte("keep"), 0600))
	if err := CheckEngine(); err != Storage {
		t.Fatalf("cache conflict: got %v, want %v", err, Storage)
	}
	data, err := os.ReadFile(conflict)
	check(t, err)
	if string(data) != "keep" {
		t.Fatal("cache preparation modified an unrelated file")
	}
	check(t, os.Rename(conflict, conflict+".saved"))

	var libs [8]*bridge.Library
	var group sync.WaitGroup
	start := make(chan struct{})
	for i := range libs {
		group.Go(func() {
			<-start
			lib, err := engine()
			if err != nil {
				t.Errorf("retry after repair: %v", err)
			}
			libs[i] = lib
		})
	}
	close(start)
	group.Wait()
	for _, lib := range libs {
		if lib == nil || lib != libs[0] {
			t.Fatal("concurrent callers did not share one library")
		}
	}
	check(t, CheckEngine())
	t.Log("plugin_storage preserved the file. 8 concurrent retries shared one library and JS returned 42")
}
