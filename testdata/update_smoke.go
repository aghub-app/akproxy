// Compiled only via the macOS smoke test's go build -overlay. LaunchServices
// may reset HOME on open -n, so isolate every process before Wails starts,
// including the helper and the newly installed app.
package main

import (
	"encoding/json"
	"fmt"
	"log"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"
)

var smokeRoot string

func init() {
	exe, err := os.Executable()
	if err != nil {
		log.Fatal(err)
	}
	home := filepath.Clean(filepath.Join(exe, "../../../.."))
	if smokeRoot == "" || filepath.Dir(home) != smokeRoot || !strings.HasPrefix(filepath.Base(home), "case-") ||
		exe != filepath.Join(home, "akproxy.app/Contents/MacOS/akproxy") {
		log.Fatal("refusing to run outside the disposable smoke installation")
	}
	for _, key := range []string{"HOME", "CFFIXED_USER_HOME", "TMPDIR"} {
		if err := os.Setenv(key, home); err != nil {
			log.Fatal(err)
		}
	}
	if prefsRoot() != filepath.Join(home, "Library/Application Support/akproxy") {
		log.Fatal("preferences escaped temporary HOME")
	}
	time.AfterFunc(45*time.Second, func() { os.Exit(2) })
}

func runSmoke(service *App) {
	scheduler.tick()
	updates := scheduler.Status()
	exe, _ := os.Executable()
	home := os.Getenv("HOME")
	// The proxy normally starts asynchronously. Observe its real state on
	// both launches, including the grace period for a delayed listener.
	deadline := time.Now().Add(2 * time.Second)
	status, err := service.Status()
	for err == nil && !status.Running && time.Now().Before(deadline) {
		time.Sleep(25 * time.Millisecond)
		status, err = service.Status()
	}
	if err != nil {
		log.Fatal(err)
	}
	conn, err := net.DialTimeout("tcp", strings.TrimPrefix(status.Address, "http://"), time.Second)
	if conn != nil {
		conn.Close()
	}
	if (err == nil) != status.Running {
		log.Fatalf("proxy listener disagrees with running=%t: %v", status.Running, err)
	}
	report, err := json.Marshal(map[string]any{
		"pid": os.Getpid(), "exe": exe, "version": service.BuildInfo().Version,
		"running": status.Running, "error": status.Error, "ready": updates.ReadyVersion, "result": updates.LastCheckResult,
	})
	if err != nil {
		log.Fatal(err)
	}
	path := filepath.Join(home, fmt.Sprintf("launch-%d.json", os.Getpid()))
	if err := os.WriteFile(path+".tmp", report, 0600); err != nil {
		log.Fatal(err)
	}
	if err := os.Rename(path+".tmp", path); err != nil {
		log.Fatal(err)
	}
	if updates.State == UpdateReady {
		// If the helper rolled back, don't start a second swap.
		f, err := os.OpenFile(filepath.Join(home, "attempted"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err == nil {
			f.Close()
			if err := service.ApplyUpdate(); err != nil {
				log.Fatal(err)
			}
			return
		}
	}
	service.QuitApp()
}
