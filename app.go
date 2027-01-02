package main

import (
	"context"

	"akproxy/internal/control"
	"akproxy/internal/desktop"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// App is the Wails binding surface. It delegates to the desktop runtime.
type App struct {
	ctx     context.Context
	desktop *desktop.Runtime
	host    *control.Host
	platformState
}

// NewApp creates the application before the window starts.
func NewApp() *App {
	return &App{}
}

// Wails 3.2 binds method errors using the service's marshaler. Plain JSON
// encoding loses the AppError inside a wrapped error.
func appService(app *App) application.Service {
	return application.NewServiceWithOptions(app, application.ServiceOptions{MarshalError: desktop.MarshalAppError})
}

func (a *App) acquireHostLock() error {
	paths, err := desktop.Resolve()
	if err != nil {
		return err
	}
	a.host, err = control.Acquire(paths.Root, buildMode)
	return err
}

func (a *App) controller() control.Handler {
	return control.Handler{Runtime: a.desktop, Mode: buildMode, Version: version, SavePrefs: func(p desktop.AppPrefs) error {
		_, err := a.SaveUpdatePrefs(p)
		return err
	}}
}

func (a *App) ServiceStartup(ctx context.Context, _ application.ServiceOptions) error {
	a.ctx = ctx
	if err := a.prepareRuntime(); err != nil {
		return err
	}
	if err := a.host.Serve(a.controller()); err != nil {
		a.desktop.Shutdown()
		return err
	}
	_ = desktop.AppendLog(a.desktop.Paths(), buildMode+" started")
	a.desktop.StartAuto(version)
	return nil
}

func (a *App) ServiceShutdown() error {
	if a.host != nil {
		a.host.Close()
	}
	if a.desktop != nil {
		a.desktop.Shutdown()
		_ = desktop.AppendLog(a.desktop.Paths(), buildMode+" stopped")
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
		return desktop.CurrentCLIStatus(buildMode == "desktop"), nil
	})
}

// HomeModels reads models from the running local proxy.
func (a *App) HomeModels() ([]string, error) {
	return withRuntime(a, (*desktop.Runtime).HomeModels)
}

// BeginRemoteLogin starts a server-only sign-in without holding an HTTP request open.
func (a *App) BeginRemoteLogin(id string, reauthorize bool) (string, error) {
	if buildMode != "server" {
		return "", errNotReady
	}
	return withRuntime(a, func(r *desktop.Runtime) (string, error) { return r.BeginRemoteLogin(id, reauthorize) })
}

func (a *App) RemoteLoginStatus(id string) (desktop.RemoteLoginStatus, error) {
	return withRuntime(a, func(r *desktop.Runtime) (desktop.RemoteLoginStatus, error) { return r.RemoteLoginStatus(id), nil })
}

// SubmitRemoteCallback returns a field validation code. A rejected paste is
// expected user input, not a failed Wails transport request.
func (a *App) SubmitRemoteCallback(id, address string) (desktop.ErrorCode, error) {
	return withRuntime(a, func(r *desktop.Runtime) (desktop.ErrorCode, error) {
		if err := r.SubmitRemoteCallback(id, address); err != nil {
			return desktop.ClassifyError(err).Code, nil
		}
		return "", nil
	})
}

func (a *App) CancelRemoteLogin(id string) {
	if a.desktop != nil {
		a.desktop.CancelRemoteLogin(id)
	}
}
