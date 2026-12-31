// Headless desktop fixture. Use the same provider, Wails helper, and plugin
// loader as the desktop, with no application state or window.
package main

import (
	"context"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"

	"akproxy/internal/plugins"
	"akproxy/internal/updates"
	"github.com/wailsapp/wails/v3/pkg/updater"
)

var version string

type host struct{}

func (host) Emit(string, ...any) bool                              { return true }
func (host) OnEvent(string, func(any)) func()                      { return func() {} }
func (host) OpenWindow(updater.WindowOptions) updater.WindowHandle { panic("unexpected window") }
func (host) Quit()                                                 {}

func check(err error) {
	if err != nil {
		log.Fatal(err)
	}
}

func main() {
	updater.HandleHelperMode()
	if version != "1.0.4" {
		check(plugins.CheckEngine())
		path, err := plugins.EnginePath()
		check(err)
		if len(os.Args) == 1 {
			// The real Wails helper relaunched us at the installed location.
			exe, err := os.Executable()
			check(err)
			check(os.WriteFile(filepath.Join(filepath.Dir(exe), version), []byte(path), 0600))
			return
		}
		if os.Args[1] == "hold" {
			fmt.Println(path)
			_, err := io.Copy(io.Discard, os.Stdin)
			check(err)
			return
		}
	}
	provider, err := updates.NewProvider(os.Args[1], nil)
	check(err)
	provider.SetChannel("rc")
	u := updater.New(host{})
	check(u.Init(updater.Config{CurrentVersion: version, Providers: []updater.Provider{provider}, Window: updater.WindowNone}))
	check(u.CheckAndInstall(context.Background()))
	check(u.Restart(context.Background()))
}
