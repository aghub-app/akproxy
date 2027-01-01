//go:build windows

package cli

import "os/exec"

func exitStatusFromExecError(exitErr *exec.ExitError) int {
	if exitErr == nil {
		return 1
	}
	if code := exitErr.ExitCode(); code >= 0 {
		return code
	}
	return 1
}
