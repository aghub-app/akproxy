//go:build !windows

package cli

import (
	"os/exec"
	"syscall"
)

func exitStatusFromExecError(exitErr *exec.ExitError) int {
	if exitErr == nil {
		return 1
	}
	if ws, ok := exitErr.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
		return 128 + int(ws.Signal())
	}
	if code := exitErr.ExitCode(); code >= 0 {
		return code
	}
	return 1
}
