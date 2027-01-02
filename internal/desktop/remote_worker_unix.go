//go:build !windows

package desktop

import (
	"os"
	"os/exec"
)

func attachDeviceResult(cmd *exec.Cmd, writer *os.File) error {
	cmd.ExtraFiles = []*os.File{writer}
	return nil
}

func deviceResultPipe() *os.File { return os.NewFile(3, "login-result") }
