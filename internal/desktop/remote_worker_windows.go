package desktop

import (
	"os"
	"os/exec"
	"strconv"
	"syscall"
)

// Windows does not support Cmd.ExtraFiles. Pass only the private pipe
// handle to the child, keeping the result out of stdout and stderr.
func attachDeviceResult(cmd *exec.Cmd, writer *os.File) error {
	h := syscall.Handle(writer.Fd())
	if err := syscall.SetHandleInformation(h, syscall.HANDLE_FLAG_INHERIT, syscall.HANDLE_FLAG_INHERIT); err != nil {
		return err
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{AdditionalInheritedHandles: []syscall.Handle{h}, HideWindow: true}
	cmd.Env = append(cmd.Env, "AKPROXY_DEVICE_PIPE="+strconv.FormatUint(uint64(h), 10))
	return nil
}

func deviceResultPipe() *os.File {
	h, err := strconv.ParseUint(os.Getenv("AKPROXY_DEVICE_PIPE"), 10, strconv.IntSize)
	if err != nil || h == 0 {
		return nil
	}
	return os.NewFile(uintptr(h), "login-result")
}
