package plugins

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
)

// The OS user cache is the trust boundary (LocalAppData ACL on Windows).
// Refuse links, special files and shared Unix directories inside it.
func cacheEngine(base, digest, name string, image []byte) (string, error) {
	if err := os.MkdirAll(base, 0700); err != nil {
		return "", err
	}
	if info, err := os.Stat(base); err != nil || !info.IsDir() || runtime.GOOS != "windows" && info.Mode().Perm()&0022 != 0 {
		return "", Storage
	}
	dir := base
	for _, child := range []string{"akproxy-engines", digest} {
		dir = filepath.Join(dir, child)
		if err := os.Mkdir(dir, 0700); err != nil && !errors.Is(err, os.ErrExist) {
			return "", err
		}
		info, err := os.Lstat(dir)
		if err != nil || !info.IsDir() || runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0 {
			return "", Storage
		}
	}
	path := filepath.Join(dir, name)
	info, err := os.Lstat(path)
	if err == nil {
		if !info.Mode().IsRegular() {
			return "", Storage
		}
		if matchesEngine(path, digest) {
			return path, nil
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}

	tmp, err := os.CreateTemp(dir, ".engine-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(image)
	if closeErr := tmp.Close(); err != nil || closeErr != nil {
		return "", Storage
	}
	// Other launches may win the race, including on Windows where a loaded
	// DLL cannot be overwritten. Scarf also verifies the digest before dlopen.
	if err := os.Rename(tmp.Name(), path); err != nil && !matchesEngine(path, digest) {
		return "", err
	}
	return path, nil
}

func matchesEngine(path, digest string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	h := sha256.New()
	_, err = io.Copy(h, f)
	return err == nil && fmt.Sprintf("%x", h.Sum(nil)) == digest
}
