//go:build !bundledengine || server

package plugins

import (
	"os"
	"path/filepath"
	"runtime"
)

func engineDigest() string { return "" }

func EnginePath() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", Missing
	}
	dir := filepath.Dir(exe)
	name := "libakplugins.so"
	switch runtime.GOOS {
	case "darwin":
		name = "libakplugins.dylib"
		if filepath.Base(dir) == "MacOS" {
			dir = filepath.Join(filepath.Dir(dir), "Frameworks")
		}
	case "windows":
		name = "akplugins.dll"
	}
	return filepath.Join(dir, name), nil
}
