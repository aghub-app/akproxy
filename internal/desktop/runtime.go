package desktop

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	sdkapi "github.com/router-for-me/CLIProxyAPI/v8/sdk/api"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy"
	coreauth "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/config"
)

// Runtime owns the saved config and the embedded proxy process.
type Runtime struct {
	paths Paths

	controlMu  sync.Mutex
	editMu     sync.Mutex
	mu         sync.Mutex
	autoManage bool
	cancel     context.CancelFunc
	done      chan struct{}
	running        bool
	coreAuth       *coreauth.Manager
	bound          Listen
	runError       string
	runErrorDetail *AppError

	loginMu     sync.Mutex
	loginCancel context.CancelFunc
	runLogin    func(ctx context.Context, provider string, target *reauthTarget) (*coreauth.Auth, error)

	sourcesMu     sync.Mutex
	catalog       *ModelsCatalog
	modelsSync    *modelsDevSync
	httpClient    *http.Client
	validateKeyFn func(ctx context.Context, page, apiKey string, catalog CatalogProvider) error
	detectAgents  func() []string

	emit func(event string, data any)
}

// NewRuntime prepares app-owned directories and the initial config.
func NewRuntime(emit func(event string, data any)) (*Runtime, error) {
	paths, err := Resolve()
	if err != nil {
		return nil, err
	}
	if err := Ensure(paths); err != nil {
		return nil, err
	}
	if emit == nil {
		emit = func(string, any) {}
	}
	catalog := NewModelsCatalog(filepath.Join(paths.Root, modelsCatalogCacheFilename))
	modelsSync := newModelsDevSync(cliproxy.GlobalModelRegistry(), catalog)
	catalog.OnRefresh(func(ModelsCatalogCache) {
		modelsSync.SyncAll()
	})
	cliproxy.SetGlobalModelRegistryHook(modelsSync)
	catalog.Start()
	r := &Runtime{paths: paths, catalog: catalog, modelsSync: modelsSync, emit: emit}
	r.runLogin = r.loginWithSDK
	return r, nil
}

// Status reports the navbar button and the address clients should use.
func (r *Runtime) Status() (Status, error) {
	cfg, err := loadConfig(r.paths.Config)
	if err != nil {
		return Status{}, err
	}
	saved := SavedListen(cfg)
	savedAddress, _ := ClientURL(saved)

	r.mu.Lock()
	defer r.mu.Unlock()
	r.loginMu.Lock()
	loginActive := r.loginCancel != nil
	r.loginMu.Unlock()
	action := ControlAction(r.running, r.bound, saved)
	shown := saved
	if r.running {
		shown = r.bound
	}
	address, all := ClientURL(shown)
	return Status{
		Running:         r.running,
		Action:          action,
		Address:         address,
		AllInterfaces:   all,
		RestartRequired: action == "restart",
		SavedAddress:    savedAddress,
		Error:           r.runError,
		ErrorDetail:     r.runErrorDetail,
		LoginActive:     loginActive,
	}, nil
}

// StartAuto enables automatic proxy lifecycle management and starts the service
// in the background so users never need to click Start manually.
func (r *Runtime) StartAuto() {
	r.mu.Lock()
	r.autoManage = true
	r.mu.Unlock()
	go func() {
		_ = r.EnsureRunning()
	}()
}

// EnsureRunning starts the embedded service if it is not already listening.
func (r *Runtime) EnsureRunning() error {
	r.controlMu.Lock()
	defer r.controlMu.Unlock()
	r.mu.Lock()
	running := r.running
	r.mu.Unlock()
	if running {
		return nil
	}
	return r.start()
}

// applyListenChange restarts or starts the service after listen settings change.
func (r *Runtime) applyListenChange() {
	r.controlMu.Lock()
	defer r.controlMu.Unlock()
	cfg, err := loadConfig(r.paths.Config)
	if err != nil {
		return
	}
	saved := SavedListen(cfg)
	r.mu.Lock()
	running := r.running
	bound := r.bound
	r.mu.Unlock()
	if running {
		if bound == saved {
			return
		}
		if err := r.stop(); err != nil {
			return
		}
	}
	_ = r.start()
}

// Start binds the saved config.
func (r *Runtime) Start() error {
	r.controlMu.Lock()
	defer r.controlMu.Unlock()
	return r.start()
}

func (r *Runtime) start() error {
	r.mu.Lock()
	if r.running {
		r.mu.Unlock()
		return fmt.Errorf("服务已经在运行")
	}
	r.mu.Unlock()

	cfg, err := loadConfig(r.paths.Config)
	if err != nil {
		return err
	}
	cfg.AuthDir = r.paths.Auth
	if port, ok, err := EnvPort(); ok {
		if err != nil {
			return err
		}
		cfg.Port = port
	}
	if err := CheckRunnable(cfg, r.paths.Auth); err != nil {
		return err
	}
	manager := coreauth.NewManager(r.accountStore(), authSelector(cfg), nil)
	svc, err := cliproxy.NewBuilder().
		WithConfig(cfg).
		WithConfigPath(r.paths.Config).
		WithCoreAuthManager(manager).
		WithServerOptions(sdkapi.WithRouterConfigurator(registerOpenAPIRoutes)).
		Build()
	if err != nil {
		return fmt.Errorf("服务无法创建: %w", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	runErr := make(chan error, 1)
	go func() {
		defer close(done)
		err := svc.Run(ctx)
		if err != nil && !errors.Is(err, context.Canceled) {
			runErr <- err
			return
		}
		runErr <- nil
	}()

	listen := SavedListen(cfg)
	if err := waitUntilListening(ctx, listen, runErr); err != nil {
		classified := ClassifyError(err)
		if classified.Code == ErrCodePortInUse && classified.Params["port"] == "" && listen.Port > 0 {
			classified = portInUseError(listen.Port, err)
		}
		cancel()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
		}
		r.mu.Lock()
		r.running = false
		r.coreAuth = nil
		r.runError = classified.Error()
		r.runErrorDetail = classified
		r.cancel = nil
		r.mu.Unlock()
		r.emit("server:status", mustStatus(r))
		return classified
	}

	r.mu.Lock()
	r.running = true
	r.coreAuth = manager
	r.bound = listen
	r.runError = ""
	r.runErrorDetail = nil
	r.cancel = cancel
	r.done = done
	r.mu.Unlock()
	go r.watchExit(done, runErr)
	r.emit("server:status", mustStatus(r))
	return nil
}

// SwitchToAvailablePort picks a free port near the saved one, persists it, and starts the service.
func (r *Runtime) SwitchToAvailablePort() (int, error) {
	r.controlMu.Lock()
	defer r.controlMu.Unlock()

	cfg, err := loadConfig(r.paths.Config)
	if err != nil {
		return 0, ClassifyError(err)
	}
	svc := ReadService(cfg)
	host := strings.TrimSpace(cfg.Host)
	if host == "" {
		host = "127.0.0.1"
	}
	port, err := findAvailablePort(host, svc.Port)
	if err != nil {
		return 0, ClassifyError(err)
	}
	svc.Port = port
	if err := r.edit(func(c *config.Config) error {
		return ApplyService(c, svc, r.paths.Auth)
	}); err != nil {
		return 0, ClassifyError(err)
	}

	r.mu.Lock()
	wasRunning := r.running
	r.mu.Unlock()
	if wasRunning {
		if err := r.stop(); err != nil {
			return 0, ClassifyError(err)
		}
	}
	if err := r.start(); err != nil {
		return 0, err
	}
	return port, nil
}

func findAvailablePort(host string, currentPort int) (int, error) {
	bindHost := host
	if bindHost == "" || bindHost == "0.0.0.0" {
		bindHost = "127.0.0.1"
	}
	startPort := currentPort + 1
	if startPort < 1024 || startPort > 65000 {
		startPort = defaultPort + 1
	}
	for p := startPort; p < startPort+100 && p <= 65535; p++ {
		ln, err := net.Listen("tcp", net.JoinHostPort(bindHost, strconv.Itoa(p)))
		if err == nil {
			_ = ln.Close()
			return p, nil
		}
	}
	ln, err := net.Listen("tcp", net.JoinHostPort(bindHost, "0"))
	if err != nil {
		return 0, fmt.Errorf("找不到可用端口: %w", err)
	}
	addr := ln.Addr().(*net.TCPAddr)
	_ = ln.Close()
	return addr.Port, nil
}

// Stop cancels the embedded service.
func (r *Runtime) Stop() error {
	r.controlMu.Lock()
	defer r.controlMu.Unlock()
	return r.stop()
}

func (r *Runtime) stop() error {
	r.mu.Lock()
	cancel := r.cancel
	done := r.done
	running := r.running
	r.mu.Unlock()
	if !running || cancel == nil {
		return fmt.Errorf("服务没有在运行")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(15 * time.Second):
		return fmt.Errorf("停止服务超时")
	}
	r.mu.Lock()
	r.running = false
	r.coreAuth = nil
	r.cancel = nil
	r.done = nil
	r.runError = ""
	r.mu.Unlock()
	r.emit("server:status", mustStatus(r))
	return nil
}

// Restart stops the service and starts it with the saved config.
func (r *Runtime) Restart() error {
	r.controlMu.Lock()
	defer r.controlMu.Unlock()
	if err := r.stop(); err != nil {
		return err
	}
	if err := r.start(); err != nil {
		return err
	}
	return nil
}

// Shutdown stops the service when the window closes.
func (r *Runtime) Shutdown() {
	if r.catalog != nil {
		r.catalog.Stop()
	}
	if r.modelsSync != nil {
		cliproxy.SetGlobalModelRegistryHook(nil)
	}
	r.CancelLogin()
	r.controlMu.Lock()
	defer r.controlMu.Unlock()
	r.mu.Lock()
	running := r.running
	r.mu.Unlock()
	if running {
		_ = r.stop()
	}
}

func (r *Runtime) watchExit(done chan struct{}, runErr chan error) {
	<-done
	var exitErr error
	select {
	case err := <-runErr:
		exitErr = err
	default:
	}
	r.mu.Lock()
	if r.done != done {
		r.mu.Unlock()
		return
	}
	r.running = false
	r.coreAuth = nil
	r.cancel = nil
	r.done = nil
	if exitErr != nil {
		classified := ClassifyError(exitErr)
		r.runError = classified.Error()
		r.runErrorDetail = classified
	}
	r.mu.Unlock()
	r.emit("server:status", mustStatus(r))
}

func waitUntilListening(ctx context.Context, listen Listen, runErr chan error) error {
	address, _ := ClientURL(listen)
	target := strings.TrimPrefix(strings.TrimPrefix(address, "https://"), "http://")
	deadline := time.Now().Add(20 * time.Second)
	for {
		dialer := net.Dialer{Timeout: 200 * time.Millisecond}
		conn, err := dialer.DialContext(ctx, "tcp", target)
		if err == nil {
			_ = conn.Close()
			return nil
		}
		select {
		case runFailure := <-runErr:
			if runFailure == nil {
				return fmt.Errorf("服务启动后立即退出")
			}
			return fmt.Errorf("服务启动失败: %w", runFailure)
		default:
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("服务启动超时")
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func mustStatus(r *Runtime) Status {
	status, err := r.Status()
	if err != nil {
		return Status{Error: err.Error()}
	}
	return status
}
