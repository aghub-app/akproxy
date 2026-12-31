package plugins

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
)

func TestEngineCache(t *testing.T) {
	base := t.TempDir()
	install := func(image string) string {
		t.Helper()
		data := []byte(image)
		path, err := cacheEngine(base, fmt.Sprintf("%x", sha256.Sum256(data)), "engine", data)
		if err != nil {
			t.Errorf("install: %v", err)
			return ""
		}
		got, err := os.ReadFile(path)
		if err != nil || string(got) != image {
			t.Errorf("cache %q: %v", got, err)
		}
		return path
	}
	old := install("old")
	concurrentInstall := func() {
		var group sync.WaitGroup
		for range 8 {
			group.Go(func() { install("new") })
		}
		group.Wait()
	}
	concurrentInstall()
	path := install("new")
	if err := os.WriteFile(path, []byte("bad"), 0600); err != nil {
		t.Fatal(err)
	}
	concurrentInstall()
	if install("new") != path {
		t.Fatal("did not repair corrupt entry")
	}
	if b, err := os.ReadFile(old); err != nil || string(b) != "old" {
		t.Fatal("changed previous engine")
	}
	if runtime.GOOS != "windows" {
		fi, err := os.Stat(path)
		if err != nil || fi.Mode().Perm() != 0600 {
			t.Fatalf("private file: %v %v", fi, err)
		}
		if err := os.Chmod(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if _, err := cacheEngine(base, filepath.Base(filepath.Dir(path)), "engine", []byte("new")); err == nil {
			t.Fatal("accepted shared directory")
		}
	}
}

func TestEngineCacheRejectsLinks(t *testing.T) {
	for _, where := range []string{"akproxy-engines", "akproxy-engines/hash", "akproxy-engines/hash/.lock", "akproxy-engines/hash/engine"} {
		t.Run(where, func(t *testing.T) {
			base := t.TempDir()
			outside := t.TempDir()
			link := filepath.Join(base, where)
			if err := os.MkdirAll(filepath.Dir(link), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(outside, link); err != nil {
				if runtime.GOOS == "windows" {
					t.Skip(err)
				}
				t.Fatal(err)
			}
			if _, err := cacheEngine(base, "hash", "engine", []byte("new")); err == nil {
				t.Fatal("accepted link")
			}
			if entries, err := os.ReadDir(outside); err != nil || len(entries) != 0 {
				t.Fatal("modified link target")
			}
		})
	}
}
