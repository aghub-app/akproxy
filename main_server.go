//go:build server

package main

import (
	"crypto/subtle"
	"fmt"
	"io"
	"log"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"

	"akproxy/internal/cli"
	"akproxy/internal/control"
	"akproxy/internal/desktop"
	"github.com/wailsapp/wails/v3/pkg/application"
)

const buildMode = "server"

func main() {
	if handled, code := dispatchServerArgs(os.Args[1:], os.Stdout, os.Stderr, desktop.RunDeviceWorker); handled {
		if code != 0 {
			os.Exit(code)
		}
		return
	}
	if err := runServer(); err != nil {
		log.Fatal(err)
	}
}

func runServer() error {
	service := NewApp()
	opts, err := serverOptionsForApp(service)
	if err != nil {
		return err
	}
	// Wails 3.2 constructs host:port with Sprintf, including env overrides.
	if ip := net.ParseIP(os.Getenv("WAILS_SERVER_HOST")); ip != nil && strings.Contains(os.Getenv("WAILS_SERVER_HOST"), ":") {
		if err := os.Setenv("WAILS_SERVER_HOST", "["+ip.String()+"]"); err != nil {
			return err
		}
	}
	if err := service.acquireHostLock(); err != nil {
		return err
	}
	defer service.host.Release()
	// Wails' server loop handles SIGINT/SIGTERM and runs ServiceShutdown.
	return application.New(opts).Run()
}

func dispatchServerArgs(args []string, stdout, stderr io.Writer, runDeviceWorker func(string) error) (bool, int) {
	if len(args) == 2 && args[0] == "--device-login" {
		if err := runDeviceWorker(args[1]); err != nil {
			return true, 1
		}
		return true, 0
	}
	if len(args) > 0 {
		if cli.Version == "dev" && version != "" {
			cli.Version = version
		}
		if cli.BuildCommit == "" && buildRevision != "" {
			cli.BuildCommit = buildRevision
		}
		cli.BuildMode = buildMode
		err := cli.Execute(stdout, stderr, args)
		return true, cli.ExitCode(err)
	}
	return false, 0
}

func serverOptions() (application.Options, error) {
	return serverOptionsForApp(NewApp())
}

func serverOptionsForApp(service *App) (application.Options, error) {
	host := os.Getenv("WAILS_SERVER_HOST")
	token := os.Getenv("AKPROXY_WEB_TOKEN")
	if strings.TrimSpace(token) == "" {
		token = ""
	}
	local := host == "" || strings.EqualFold(host, "localhost") || net.ParseIP(strings.Trim(host, "[]")).IsLoopback()
	if !local && token == "" && os.Getenv("AKPROXY_WEB_NO_AUTH") != "1" {
		return application.Options{}, fmt.Errorf("non-loopback WAILS_SERVER_HOST requires AKPROXY_WEB_TOKEN (or explicitly set AKPROXY_WEB_NO_AUTH=1 behind an authenticated reverse proxy)")
	}
	var origins []string
	for origin := range strings.SplitSeq(os.Getenv("AKPROXY_WEB_ORIGINS"), ",") {
		if origin = strings.TrimSpace(origin); origin != "" {
			origins = append(origins, origin)
		}
	}
	opts := application.Options{
		Name: "akproxy", Services: []application.Service{appService(service)},
		Assets:       application.AssetOptions{Handler: application.AssetFileServerFS(assets)},
		Server:       application.ServerOptions{WebSocketOriginPatterns: origins},
		MarshalError: desktop.MarshalAppError,
		Logger:       slog.Default(), DisableDefaultSignalHandler: true,
	}
	opts.Assets.Middleware = func(next http.Handler) http.Handler {
		if token != "" {
			next = basicAuth(token)(next)
		}
		api := control.RemoteAPI(token, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			service.host.Guard(service.controller()).ServeHTTP(w, r)
		}))
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api/v1" || strings.HasPrefix(r.URL.Path, control.Prefix) {
				api.ServeHTTP(w, r)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
	return opts, nil
}

func basicAuth(token string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, password, ok := r.BasicAuth()
			if !ok || subtle.ConstantTimeCompare([]byte(password), []byte(token)) != 1 {
				w.Header().Set("WWW-Authenticate", `Basic realm="akproxy"`)
				http.Error(w, http.StatusText(http.StatusUnauthorized), http.StatusUnauthorized)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

type platformState struct{ prefsMu sync.Mutex }

func (a *App) prepareRuntime() error {
	service, err := desktop.NewServerRuntime(func(event string, _ any) {
		// The event socket is outside AssetOptions.Middleware. Invalidate only.
		switch event {
		case "server:status", "login:done", "plugins:status":
			application.Get().Event.Emit(event)
		}
	})
	if err != nil {
		return err
	}
	a.desktop = service
	return nil
}

func (a *App) UpdatePrefStatus() (UpdatePrefsStatus, error) {
	a.prefsMu.Lock()
	defer a.prefsMu.Unlock()
	return UpdatePrefsStatus{Prefs: desktop.ReadAppPrefs(prefsRoot()), Platform: platformLabel()}, nil
}

func (a *App) SaveUpdatePrefs(in desktop.AppPrefs) (UpdatePrefsStatus, error) {
	a.prefsMu.Lock()
	defer a.prefsMu.Unlock()
	root := prefsRoot()
	prefs := desktop.ReadAppPrefs(root)
	in = in.Merge(prefs)
	in.AutoCheck, in.AutoUpdate, in.UpdateChannel, in.CheckIntervalHours = prefs.AutoCheck, prefs.AutoUpdate, prefs.UpdateChannel, prefs.CheckIntervalHours
	in.SidebarPins, in.CLIEnabled = prefs.SidebarPins, prefs.CLIEnabled
	in = desktop.NormalizeAppPrefs(in)
	if err := desktop.WriteAppPrefs(root, in); err != nil {
		return UpdatePrefsStatus{}, err
	}
	if app := application.Get(); app != nil {
		app.Event.Emit("updates:prefs")
	}
	return UpdatePrefsStatus{Prefs: in, Platform: platformLabel()}, nil
}
