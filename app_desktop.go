//go:build !server

package main

import (
	"context"

	"akproxy/internal/desktop"
	"github.com/wailsapp/wails/v3/pkg/application"
)

type platformState struct {
	pluginLogin pluginLoginSlot
	aboutMenu   *application.MenuItem
	tray        *trayController
}

// Shutdown drains management handlers on the UI thread. Handlers must never
// wait for that thread to update the tray or present the login window.
func desktopEvents(ctx context.Context, dispatch func(func()), deliver desktop.Emit) desktop.Emit {
	return func(event string, data any) {
		if ctx.Err() != nil {
			return
		}
		if event != "server:status" && event != "login:done" {
			deliver(event, data)
			return
		}
		dispatch(func() {
			if ctx.Err() == nil {
				deliver(event, data)
			}
		})
	}
}

func (a *App) prepareRuntime() error {
	emit := desktopEvents(a.ctx, application.InvokeAsync, func(event string, data any) {
		if event == "login:done" {
			presentMainWindow()
		}
		if event == "server:status" {
			if status, ok := data.(desktop.Status); ok {
				a.tray.SetRunning(status.Running)
			}
		}
		application.Get().Event.Emit(event, data)
	})
	service, err := desktop.NewRuntime(emit)
	if err != nil {
		return err
	}
	a.desktop = service
	if !scheduler.systemPackage {
		a.syncCLIInstall()
	}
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
