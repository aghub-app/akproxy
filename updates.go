//go:build !server

package main

import (
	"context"
	"os"
	"runtime"
	"time"

	"akproxy/internal/desktop"
	"akproxy/internal/updates"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/updater"
)

// Build-time override for the local end-to-end fixture; production uses GitHub.
var updateAPIBase string

var scheduler *updateScheduler

type installedUpdater struct {
	*updater.Updater
	paths desktop.Paths
}

func (u installedUpdater) Restart(ctx context.Context, target string) error {
	return u.paths.RestartForUpdate(target, func() error { return u.Updater.Restart(ctx) })
}

// Linux reports the real executable path even when launched by a symlink.
// A package-owned executable must never become a Wails replacement target.
func systemPackage(platform, exe string) bool {
	return platform == "linux" && exe == "/usr/lib/akproxy/akproxy"
}

func configureUpdates(app *application.App) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if systemPackage(runtime.GOOS, exe) {
		// Keep preference persistence for language/theme and leave the updater uninitialised.
		scheduler = &updateScheduler{systemPackage: true, stopped: true, prefs: desktop.ReadAppPrefs(prefsRoot())}
		return nil
	}
	paths, err := desktop.Resolve()
	if err != nil {
		return err
	}
	p, err := updates.NewProvider(
		updateAPIBase,
		paths.OutboundClient(30*time.Minute),
		updates.WithTokenProvider(updates.GHTokenProvider(desktop.FindBinary)),
	)
	if err != nil {
		return err
	}
	if err := app.Updater.Init(updater.Config{
		CurrentVersion: version,
		Providers:      []updater.Provider{p},
		// The app runs its own timer so the 关于 preferences can toggle and
		// retune checks at runtime; the updater's built-in loop cannot be
		// restarted after StopPeriodicCheck.
		CheckInterval: 0,
		// The built-in window opens as soon as a check starts, including the
		// startup check and the up-to-date result. The app window shows a card
		// only when there is something to act on.
		Window: updater.WindowNone,
	}); err != nil {
		return err
	}
	scheduler = newUpdateScheduler(func(event string, data any) {
		app.Event.Emit(event, data)
	}, installedUpdater{app.Updater, paths}, p.SetChannel)
	scheduler.Start()
	app.OnShutdown(func() {
		scheduler.Stop()
		app.Updater.StopPeriodicCheck()
	})
	return nil
}

// UpdatePrefStatus returns the 关于 tab's preferences and last check result.
func (a *App) UpdatePrefStatus() (UpdatePrefsStatus, error) {
	return scheduler.Status(), nil
}

// SaveUpdatePrefs applies the 关于 tab's update preferences immediately.
func (a *App) SaveUpdatePrefs(in desktop.AppPrefs) (UpdatePrefsStatus, error) {
	saved, err := scheduler.Save(in)
	if err == nil {
		if app := application.Get(); app != nil {
			app.Event.Emit("updates:prefs", saved)
		}
	}
	return saved, err
}

func selfUpdateAllowed() error {
	if scheduler != nil && scheduler.systemPackage {
		return desktop.NewAppError(desktop.ErrCodeUpdateSystemPackage, "请安装新版 .deb 软件包进行更新", "", nil)
	}
	if version == "dev" {
		return desktop.NewAppError(desktop.ErrCodeUpdateDevBuild, "开发版本不执行更新，请使用正式安装包", "", nil)
	}
	return nil
}

// DownloadPendingUpdate downloads the release selected in the update card.
func (a *App) DownloadPendingUpdate() error {
	if err := selfUpdateAllowed(); err != nil {
		return err
	}
	return scheduler.DownloadPendingUpdate()
}

func (a *App) CheckUpdates() error {
	if err := selfUpdateAllowed(); err != nil {
		return err
	}
	return scheduler.ManualCheck(a.ctx)
}

// ApplyUpdate restarts into a downloaded release. It does not restart the proxy.
func (a *App) ApplyUpdate() error {
	if err := selfUpdateAllowed(); err != nil {
		return err
	}
	return scheduler.ApplyUpdate(a.ctx)
}
