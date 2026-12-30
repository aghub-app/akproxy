package probe

import (
	"context"
	"os/exec"
	"syscall"

	"golang.org/x/sys/windows"
)

// CommandContext is for non-interactive desktop probes only.
func CommandContext(ctx context.Context, name string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW, HideWindow: true}
	return cmd
}
