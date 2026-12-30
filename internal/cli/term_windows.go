//go:build windows

package cli

import (
	"os"

	"golang.org/x/sys/windows"
)

func isTerminalFile(f *os.File) bool {
	if f == nil {
		return false
	}
	var mode uint32
	return windows.GetConsoleMode(windows.Handle(f.Fd()), &mode) == nil
}
