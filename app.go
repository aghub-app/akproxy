package main

import (
	"context"
	"fmt"

	"akproxy/internal/desktop"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// App is the Wails binding surface. It delegates to the desktop runtime.
type App struct {
	ctx       context.Context
	desktop   *desktop.Runtime
	aboutMenu *application.MenuItem
	tray      *trayController
}

// NewApp creates the application before the window starts.
func NewApp() *App {
	return &App{}
}

func (a *App) ServiceStartup(ctx context.Context, _ application.ServiceOptions) error {
	a.ctx = ctx
	service, err := desktop.NewRuntime(func(event string, data any) {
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
	if err != nil {
		return err
	}
	a.desktop = service
	a.syncCLIInstall()
	a.desktop.StartAuto(version)
	return nil
}

func (a *App) syncCLIInstall() {
	err := desktop.ApplyCLIInstall(true, version)
	desktop.RememberCLIError(err)
}

func (a *App) ServiceShutdown() error {
	if a.desktop != nil {
		a.desktop.Shutdown()
	}
	return nil
}

func withRuntime[T any](a *App, fn func(*desktop.Runtime) (T, error)) (T, error) {
	if a.desktop == nil {
		var zero T
		return zero, errNotReady
	}
	return fn(a.desktop)
}

func runWithRuntime(a *App, fn func(*desktop.Runtime) error) error {
	if a.desktop == nil {
		return errNotReady
	}
	return fn(a.desktop)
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
		return fmt.Errorf("界面语言无效")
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

// AllSubscriptionUsage queries live session-limit windows across all saved subscription accounts.
func (a *App) AllSubscriptionUsage() ([]desktop.SubscriptionUsageEntry, error) {
	return withRuntime(a, func(r *desktop.Runtime) ([]desktop.SubscriptionUsageEntry, error) {
		return r.AllSubscriptionUsage(a.ctx)
	})
}

// Status returns the navbar button and listen address.
func (a *App) Status() (desktop.Status, error) {
	return withRuntime(a, (*desktop.Runtime).Status)
}

// ServiceSettings returns the 服务 page.
func (a *App) ServiceSettings() (desktop.ServiceSettings, error) {
	return withRuntime(a, (*desktop.Runtime).ServiceSettings)
}

// SaveService writes the 服务 page.
func (a *App) SaveService(in desktop.ServiceSettings) error {
	return runWithRuntime(a, func(r *desktop.Runtime) error {
		return r.SaveService(in)
	})
}

// Start binds the saved config.
func (a *App) Start() error {
	return runWithRuntime(a, (*desktop.Runtime).Start)
}

// Stop cancels the embedded service.
func (a *App) Stop() error {
	return runWithRuntime(a, (*desktop.Runtime).Stop)
}

// Restart stops the service and starts the saved config.
func (a *App) Restart() error {
	return runWithRuntime(a, (*desktop.Runtime).Restart)
}

// SwitchToAvailablePort picks a free port, persists it, and starts the proxy.
func (a *App) SwitchToAvailablePort() (int, error) {
	return withRuntime(a, (*desktop.Runtime).SwitchToAvailablePort)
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

// CancelLogin stops the login that is waiting.
func (a *App) CancelLogin() {
	if a.desktop != nil {
		a.desktop.CancelLogin()
	}
}

// SubscriptionAccounts returns the browser logins grouped by subscription.
func (a *App) SubscriptionAccounts() (map[string][]desktop.Account, error) {
	return withRuntime(a, (*desktop.Runtime).SubscriptionAccounts)
}

// SubscriptionAccountDetail returns local metadata and available models for one subscription account.
func (a *App) SubscriptionAccountDetail(page, id string) (desktop.SubscriptionAccountDetail, error) {
	return withRuntime(a, func(r *desktop.Runtime) (desktop.SubscriptionAccountDetail, error) {
		return r.SubscriptionAccountDetail(page, id)
	})
}

// AccountUsage reads session-limit windows for one subscription.
func (a *App) AccountUsage(page string) ([]desktop.AccountUsage, error) {
	return withRuntime(a, func(r *desktop.Runtime) ([]desktop.AccountUsage, error) {
		return r.AccountUsage(page)
	})
}

// DeleteAccount removes one browser-login file.
func (a *App) DeleteAccount(id string) error {
	return runWithRuntime(a, func(r *desktop.Runtime) error {
		return r.DeleteAccount(id)
	})
}

// ScanLocalSubscriptions scans local Magpie logins for importable OAuth subscriptions.
func (a *App) ScanLocalSubscriptions() (desktop.LocalSubscriptionScanResult, error) {
	return withRuntime(a, (*desktop.Runtime).ScanLocalSubscriptions)
}

// ImportLocalSubscriptions writes selected local subscriptions into akproxy's auth directory.
func (a *App) ImportLocalSubscriptions(ids []string) (desktop.LocalSubscriptionImportResult, error) {
	return withRuntime(a, func(r *desktop.Runtime) (desktop.LocalSubscriptionImportResult, error) {
		return r.ImportLocalSubscriptions(ids)
	})
}

// APISources lists masked upstream records for one page or "all".
func (a *App) APISources(page string) ([]desktop.APISource, error) {
	return withRuntime(a, func(r *desktop.Runtime) ([]desktop.APISource, error) {
		return r.APISources(page)
	})
}

// APISourceDetail reads the selected API source without contacting its upstream.
func (a *App) APISourceDetail(id string) (desktop.APISourceDetail, error) {
	return withRuntime(a, func(r *desktop.Runtime) (desktop.APISourceDetail, error) {
		return r.APISourceDetail(id)
	})
}

// ProviderTemplates returns filtered proxyable models.dev templates for the Custom page.
func (a *App) ProviderTemplates(forceRefresh bool) ([]desktop.ProviderTemplate, error) {
	return withRuntime(a, func(r *desktop.Runtime) ([]desktop.ProviderTemplate, error) {
		return r.ProviderTemplates(forceRefresh)
	})
}

// AddTemplateSource adds a custom-page provider from a models.dev template.
func (a *App) AddTemplateSource(templateID, apiKey string) (desktop.APISource, error) {
	return withRuntime(a, func(r *desktop.Runtime) (desktop.APISource, error) {
		return r.AddTemplateSource(templateID, apiKey)
	})
}

// AddCustomSource probes and registers a custom OpenAI/Anthropic-compatible upstream.
func (a *App) AddCustomSource(apiKey, baseURL string) (desktop.APISource, error) {
	return withRuntime(a, func(r *desktop.Runtime) (desktop.APISource, error) {
		return r.AddCustomSource(apiKey, baseURL)
	})
}

// AddCatalogSource validates an API key and registers a models.dev catalog upstream.
func (a *App) AddCatalogSource(page, apiKey string) (desktop.APISource, error) {
	return withRuntime(a, func(r *desktop.Runtime) (desktop.APISource, error) {
		return r.AddCatalogSource(page, apiKey)
	})
}

// RefreshAPISource re-syncs models from models.dev or re-probes a custom upstream.
func (a *App) RefreshAPISource(id string) (desktop.APISource, error) {
	return withRuntime(a, func(r *desktop.Runtime) (desktop.APISource, error) {
		return r.RefreshAPISource(id)
	})
}

// DeleteAPISource deletes a managed API-key upstream and removes its config entries.
func (a *App) DeleteAPISource(id string) error {
	return runWithRuntime(a, func(r *desktop.Runtime) error {
		return r.DeleteAPISource(id)
	})
}

// Home returns the setup state and client-facing connection details.
func (a *App) Home() (desktop.HomeSnapshot, error) {
	return withRuntime(a, (*desktop.Runtime).Home)
}

// CLIStatus reports whether the terminal command is enabled and the latest install error.
func (a *App) CLIStatus() (desktop.CLIStatus, error) {
	return withRuntime(a, func(*desktop.Runtime) (desktop.CLIStatus, error) {
		return desktop.CurrentCLIStatus(true), nil
	})
}

// HomeModels reads models from the running local proxy.
func (a *App) HomeModels() ([]string, error) {
	return withRuntime(a, (*desktop.Runtime).HomeModels)
}
