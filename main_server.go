//go:build server

package main

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"io"
	"log"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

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
	defer service.cleanupHost()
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
	if token != "" {
		opts.Assets.Middleware = basicAuth(token)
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

type platformState struct {
	prefsMu    sync.Mutex
	hostMu     sync.Mutex
	hostLock   *desktop.ProfileLock
	controlSrv *control.Server
	discovery  desktop.RuntimeDiscovery
	hostPaths  desktop.Paths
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

	service, err := desktop.NewServerRuntime(func(event string, _ any) {
		// The event socket is outside AssetOptions.Middleware. Invalidate only.
		switch event {
		case "server:status", "login:done", "plugins:status":
			if app := application.Get(); app != nil {
				app.Event.Emit(event)
			}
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
