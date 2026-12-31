//go:build !server

package main

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"akproxy/internal/control"
	"akproxy/internal/desktop"
	"github.com/wailsapp/wails/v3/pkg/application"
)

type platformState struct {
	pluginLogin pluginLoginSlot
	aboutMenu   *application.MenuItem
	tray        *trayController
	hostMu      sync.Mutex
	hostLock    *desktop.ProfileLock
	controlSrv  *control.Server
	discovery   desktop.RuntimeDiscovery
	hostPaths   desktop.Paths
}

func (a *App) acquireHostLock() error {
	a.hostMu.Lock()
	if a.hostLock != nil {
		a.hostMu.Unlock()
		return nil
	}
	a.hostMu.Unlock()

	paths, err := desktop.Resolve()
	if err != nil {
		return err
	}
	lockCtx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
	defer cancel()
	lock, err := desktop.AcquireProfileLockContext(lockCtx, paths.Root)
	if err != nil {
		if errors.Is(err, desktop.ErrProfileLocked) {
			return fmt.Errorf("another %s instance already owns profile %s", desktop.AppName(), paths.Root)
		}
		return err
	}

	a.hostMu.Lock()
	if a.hostLock != nil {
		a.hostMu.Unlock()
		_ = lock.Release()
		return nil
	}
	a.hostLock = lock
	a.hostPaths = paths
	a.hostMu.Unlock()
	return nil
}

func (a *App) startHostControl(service *desktop.Runtime) error {
	srv, err := control.NewServer(control.ServerConfig{
		Version: version,
		Mode:    buildMode,
		Runtime: service,
	})
	if err != nil {
		return err
	}
	disc, err := srv.Discovery()
	if err != nil {
		_ = srv.Close(context.Background())
		return err
	}
	if err := desktop.WriteRuntimeDiscovery(service.Paths(), disc); err != nil {
		_ = srv.Close(context.Background())
		return err
	}
	a.hostMu.Lock()
	a.controlSrv = srv
	a.discovery = disc
	a.hostPaths = service.Paths()
	a.hostMu.Unlock()
	return nil
}

func (a *App) stopHostControl() {
	a.hostMu.Lock()
	srv := a.controlSrv
	disc := a.discovery
	paths := a.hostPaths
	a.controlSrv = nil
	a.discovery = desktop.RuntimeDiscovery{}
	a.hostMu.Unlock()

	if srv != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = srv.Close(ctx)
		cancel()
	}
	if disc.PID > 0 && paths.Root != "" {
		_ = desktop.RemoveRuntimeDiscoveryIfMine(paths, disc)
	}
}

func (a *App) releaseHostLock() {
	a.hostMu.Lock()
	lock := a.hostLock
	a.hostLock = nil
	a.hostMu.Unlock()
	if lock != nil {
		_ = lock.Release()
	}
}

func (a *App) cleanupHost() {
	a.stopHostControl()
	a.releaseHostLock()
}

func (a *App) prepareRuntime() error {
	a.hostMu.Lock()
	alreadyLocked := a.hostLock != nil
	a.hostMu.Unlock()
	acquiredHere := false
	if !alreadyLocked {
		if err := a.acquireHostLock(); err != nil {
			return err
		}
		acquiredHere = true
	}

	service, err := desktop.NewRuntime(func(event string, data any) {
		if event == "login:done" {
			presentMainWindow()
		}
		if event == "server:status" {
			if status, ok := data.(desktop.Status); ok && a.tray != nil {
				a.tray.SetRunning(status.Running)
			}
		}
		if app := application.Get(); app != nil {
			app.Event.Emit(event, data)
		}
	})
	if err != nil {
		if acquiredHere {
			a.releaseHostLock()
		}
		return err
	}
	if err := desktop.WriteOwnershipProtocol(service.Paths()); err != nil {
		service.Shutdown()
		if acquiredHere {
			a.releaseHostLock()
		}
		return err
	}
	if err := a.startHostControl(service); err != nil {
		service.Shutdown()
		if acquiredHere {
			a.releaseHostLock()
		}
		return err
	}
	service.OnBeforeShutdown(a.stopHostControl)
	service.OnAfterShutdown(a.releaseHostLock)
	a.desktop = service
	a.syncCLIInstall()
	return nil
}

func (a *App) syncCLIInstall() {
	err := desktop.ApplyCLIInstall(true, version)
	desktop.RememberCLIError(err)
}

// presentMainWindow brings the window forward after a browser login has been saved.
// It runs before login:done reaches the renderer, so the new account paints while the window is visible.
func presentMainWindow() {
	app := application.Get()
	if app == nil {
		return
	}
	window, ok := app.Window.GetByName("main")
	if !ok || window == nil {
		return
	}
	window.UnMinimise()
	window.Show()
	window.Focus()
}

// SetPresentation keeps the native menu and window background in sync with the renderer.
func (a *App) SetPresentation(language string, dark bool) error {
	if language != "zh-CN" && language != "en" {
		return desktop.NewAppError(desktop.ErrCodeInvalidLanguage, "界面语言无效", "", nil)
	}
	if a.aboutMenu != nil {
		label := "关于 akproxy"
		if language == "en" {
			label = "About akproxy"
		}
		a.aboutMenu.SetLabel(label)
	}
	if window, ok := application.Get().Window.GetByName("main"); ok {
		window.SetBackgroundColour(windowBackground(dark))
	}
	a.tray.SetDark(dark)
	return nil
}

// ShowMainWindow hides the tray popover and brings the main window forward.
func (a *App) ShowMainWindow() {
	a.tray.Hide()
	presentMainWindow()
}

// QuitApp stops the proxy and terminates the application.
func (a *App) QuitApp() {
	appQuitting.Store(true)
	if app := application.Get(); app != nil {
		app.Quit()
	}
}

// ResizeTrayWindow adjusts the tray popover height to match its content.
func (a *App) ResizeTrayWindow(height int) {
	a.tray.Resize(height)
}

// Login opens the system browser for one upstream.
func (a *App) Login(provider string) error {
	return runWithRuntime(a, func(r *desktop.Runtime) error {
		return r.Login(provider)
	})
}

// ReauthorizeAccount renews the selected saved browser login.
func (a *App) ReauthorizeAccount(id string) error {
	return runWithRuntime(a, func(r *desktop.Runtime) error {
		return r.ReauthorizeAccount(id)
	})
}
