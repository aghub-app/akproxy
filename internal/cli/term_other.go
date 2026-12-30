//go:build !windows && !darwin && !dragonfly && !freebsd && !netbsd && !openbsd && !linux

package cli

import "os"

func isTerminalFile(*os.File) bool {
	return false
}
