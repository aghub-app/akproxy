package probe

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

func TestWindowsBackgroundProbe(t *testing.T) {
	if os.Getenv("AKPROXY_TEST_PROBE_CHILD") == "1" {
		hwnd, _, _ := windows.NewLazySystemDLL("kernel32.dll").NewProc("GetConsoleWindow").Call()
		if hwnd != 0 {
			visible, _, _ := windows.NewLazySystemDLL("user32.dll").NewProc("IsWindowVisible").Call(hwnd)
			if visible != 0 {
				t.Fatal("probe opened a visible console")
			}
		}
		fmt.Println("probe output")
		return
	}

	cmd := CommandContext(t.Context(), os.Args[0], "-test.run=^TestWindowsBackgroundProbe$")
	if cmd.SysProcAttr == nil || cmd.SysProcAttr.CreationFlags&windows.CREATE_NO_WINDOW == 0 {
		t.Fatal("background probe may allocate a console")
	}
	cmd.Env = append(os.Environ(), "AKPROXY_TEST_PROBE_CHILD=1")
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "probe output") {
		t.Fatalf("child probe: %v, %s", err, out)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := CommandContext(ctx, os.Args[0], "-test.run=^$").Output(); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled probe: %v", err)
	}
}
