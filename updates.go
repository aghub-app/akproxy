package main

import (
	"context"
	"errors"
	"runtime"
	"time"

	"akproxy/internal/desktop"
	"akproxy/internal/updates"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/updater"
)

// Release builds inject the tag. Development builds never replace themselves.
var version = "dev"

// Development build metadata is injected by the build task.
var buildRevision string

type BuildInfo struct {
	Version  string `json:"version"`
	Revision string `json:"revision"`
}

// Build-time override for the local end-to-end fixture; production uses GitHub.
var updateAPIBase string

var scheduler *updateScheduler

func prefsRoot() string {
	paths, err := desktop.Resolve()
	if err != nil {
		return ""
	}
	return paths.Root
}

func platformLabel() string {
	switch runtime.GOOS {
	case "darwin":
		return "macOS " + runtime.GOARCH
	case "windows":
		return "Windows " + runtime.GOARCH
	case "linux":
		return "Linux " + runtime.GOARCH
	default:
		return runtime.GOOS + " " + runtime.GOARCH
	}
}

type installedUpdater struct {
	*updater.Updater
	paths desktop.Paths
}

func (u installedUpdater) Restart(ctx context.Context, target string) error {
	return u.paths.RestartForUpdate(target, func() error { return u.Updater.Restart(ctx) })
}

func configureUpdates(app *application.App) error {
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

func (a *App) BuildInfo() BuildInfo {
	info := BuildInfo{Version: version}
	if version == "dev" {
		info.Revision = buildRevision
	}
	return info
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

// DownloadPendingUpdate downloads the release selected in the update card.
func (a *App) DownloadPendingUpdate() error {
	if version == "dev" {
		return errors.New("开发版本不执行更新，请使用正式安装包")
	}
	return scheduler.DownloadPendingUpdate()
}

func (a *App) CheckUpdates() error {
	if version == "dev" {
		return errors.New("开发版本不执行更新，请使用正式安装包")
	}
	return scheduler.ManualCheck(a.ctx)
}

// ApplyUpdate restarts into a downloaded release. It does not restart the proxy.
func (a *App) ApplyUpdate() error {
	if version == "dev" {
		return errors.New("开发版本不执行更新，请使用正式安装包")
	}
	return scheduler.ApplyUpdate(a.ctx)
}
