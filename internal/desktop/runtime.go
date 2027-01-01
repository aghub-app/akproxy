package desktop

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"akproxy/internal/plugins"
	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/access"
	sdkapi "github.com/router-for-me/CLIProxyAPI/v8/sdk/api"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/api/handlers"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy"
	coreauth "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/config"
)

// RuntimeOptions configures a Runtime instance for desktop, server, or headless serve hosts.
type RuntimeOptions struct {
	Paths              Paths
	InitialHost        string
	PublicURL          string
	SkipEnsure         bool
	DisableAgentDetect bool
	DrainTimeout       time.Duration
	Emit               Emit
}

// Runtime owns the saved config and the embedded proxy process.
type Runtime struct {
	pluginOnce   sync.Once
	plugins      *plugins.Service
	pluginErr    error
	pluginClient *http.Client
	pluginRoutes *pluginRoutes

	paths     Paths
	publicURL string // Advertised server root only. Internal callers use the bound address.

	controlMu      sync.Mutex
	editMu         sync.Mutex
	mu             sync.Mutex
	autoManage     bool
	cancel         context.CancelFunc
	done           chan struct{}
	running        bool
	coreAuth       *coreauth.Manager
	bound          Listen
	runError       string
	runErrorDetail *AppError

	drainTimeout  time.Duration
	shutdown      func(context.Context) error
	draining      atomic.Bool
	inFlightMu    sync.Mutex
	inFlightCount int
	inFlightDone  chan struct{}

	shutdownHooksMu sync.Mutex
	beforeShutdown  []func()
	afterShutdown   []func()

	loginMu     sync.Mutex
	loginCancel context.CancelFunc
	remote      *remoteSession

	effectivePath   string               // guarded by editMu
	legacySources   *cachedLegacySources // guarded by editMu
	catalog         *ModelsCatalog
	modelsSync      *modelsDevSync
	httpClient      *http.Client
	detectAgents    func() []string
	extraRouterHook func(*gin.Engine) // test-only hook for deterministic drain tests

	emit func(event string, data any)
}

// NewRuntime prepares app-owned directories and the initial config.
func NewRuntime(emit func(event string, data any)) (*Runtime, error) {
	return newRuntime(emit, "127.0.0.1")
}

// NewRuntimeWithOptions constructs a Runtime for an explicit or default profile root.
func NewRuntimeWithOptions(opts RuntimeOptions) (*Runtime, error) {
	paths := opts.Paths
	if strings.TrimSpace(paths.Root) == "" {
		var err error
		paths, err = Resolve()
		if err != nil {
			return nil, err
		}
	}
	initialHost := strings.TrimSpace(opts.InitialHost)
	if initialHost == "" {
		initialHost = "127.0.0.1"
	}
	publicURL, err := ParsePublicURL(opts.PublicURL)
	if err != nil {
		return nil, NewAppError(ErrCodeInvalidBaseURL, "公开地址格式无效", "", nil)
	}
	if !opts.SkipEnsure {
		if err := ensureWithHost(paths, initialHost); err != nil {
			return nil, err
		}
	}
	emit := opts.Emit
	if emit == nil {
		emit = func(string, any) {}
	}
	catalog := paths.newModelsCatalog(filepath.Join(paths.Root, modelsCatalogCacheFilename))
	modelsSync := newModelsDevSync(cliproxy.GlobalModelRegistry(), catalog)
	catalog.OnRefresh(func(ModelsCatalogCache) {
		modelsSync.SyncAll()
	})
	cliproxy.SetGlobalModelRegistryHook(modelsSync)
	catalog.Start()
	r := &Runtime{
		paths:        paths,
		drainTimeout: opts.DrainTimeout,
		publicURL:    publicURL,
		catalog:      catalog,
		modelsSync:   modelsSync,
		emit:         emit,
	}
	if opts.DisableAgentDetect {
		r.detectAgents = func() []string { return nil }
	}
	return r, nil
}

func newRuntime(emit Emit, initialHost string) (*Runtime, error) {
	return NewRuntimeWithOptions(RuntimeOptions{
		InitialHost: initialHost,
		Emit:        emit,
	})
}

// Paths returns the profile paths owned by this Runtime.
func (r *Runtime) Paths() Paths {
	if r == nil {
		return Paths{}
	}
	return r.paths
}

// PublicURL returns the advertised external root URL (empty unless configured in server/headless mode).
func (r *Runtime) PublicURL() string {
	if r == nil {
		return ""
	}
	return r.publicURL
}

// BoundListen reports the currently bound proxy listener and running state.
func (r *Runtime) BoundListen() (Listen, bool) {
	if r == nil {
		return Listen{}, false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.bound, r.running
}

// BeginDrain flips /healthz immediately to HTTP 503 Service Unavailable while
// letting in-flight proxy requests continue until DrainAndStop completes.
func (r *Runtime) BeginDrain() {
	if r == nil {
		return
	}
	r.draining.Store(true)
}

// IsDraining reports whether BeginDrain has been triggered on this Runtime.
func (r *Runtime) IsDraining() bool {
	if r == nil {
		return false
	}
	return r.draining.Load()
}

// OnBeforeShutdown registers a hook invoked at the start of Shutdown before stopping the proxy.
func (r *Runtime) OnBeforeShutdown(fn func()) {
	if r == nil || fn == nil {
		return
	}
	r.shutdownHooksMu.Lock()
	r.beforeShutdown = append(r.beforeShutdown, fn)
	r.shutdownHooksMu.Unlock()
}

// OnAfterShutdown registers a hook invoked at the end of Shutdown after the proxy has stopped.
func (r *Runtime) OnAfterShutdown(fn func()) {
	if r == nil || fn == nil {
		return
	}
	r.shutdownHooksMu.Lock()
	r.afterShutdown = append(r.afterShutdown, fn)
	r.shutdownHooksMu.Unlock()
}

func (r *Runtime) enterInFlight() {
	r.inFlightMu.Lock()
	r.inFlightCount++
	if r.inFlightCount == 1 {
		r.inFlightDone = make(chan struct{})
	}
	r.inFlightMu.Unlock()
}

func (r *Runtime) leaveInFlight() {
	r.inFlightMu.Lock()
	r.inFlightCount--
	if r.inFlightCount == 0 && r.inFlightDone != nil {
		close(r.inFlightDone)
		r.inFlightDone = nil
	}
	r.inFlightMu.Unlock()
}

func (r *Runtime) drainMiddleware(bootID string) gin.HandlerFunc {
	return func(c *gin.Context) {
		if c.Request.URL.Path == "/healthz" {
			if bootID != "" {
				c.Header("X-Akproxy-Instance", bootID)
			}
			if r.draining.Load() {
				c.Header("Cache-Control", "no-store")
				if c.Request.Method == http.MethodHead {
					c.AbortWithStatus(http.StatusServiceUnavailable)
					return
				}
				c.AbortWithStatusJSON(http.StatusServiceUnavailable, gin.H{"status": "draining"})
				return
			}
			c.Next()
			return
		}
		r.enterInFlight()
		defer r.leaveInFlight()
		c.Next()
	}
}

func (r *Runtime) configureProxyRoutes(engine *gin.Engine, base *handlers.BaseAPIHandler, cfg *config.Config) {
	r.registerOpenAPIRoutes(engine, base, cfg)
	if r.extraRouterHook != nil && engine != nil {
		r.extraRouterHook(engine)
	}
}

// DrainAndStop marks the proxy as draining (/healthz -> 503), waits for
// in-flight non-/healthz HTTP requests to complete up to ctx's deadline, and
// stops the embedded proxy cleanly.
func (r *Runtime) DrainAndStop(ctx context.Context) error {
	if r == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	r.BeginDrain()

	r.mu.Lock()
	running := r.running
	r.mu.Unlock()
	if !running {
		r.draining.Store(false)
		return nil
	}

	for {
		r.inFlightMu.Lock()
		done := r.inFlightDone
		r.inFlightMu.Unlock()
		if done == nil {
			break
		}
		select {
		case <-done:
		case <-ctx.Done():
			goto stopNow
		}
	}

stopNow:
	r.controlMu.Lock()
	defer r.controlMu.Unlock()
	defer r.draining.Store(false)
	r.mu.Lock()
	stillRunning := r.running
	r.mu.Unlock()
	if !stillRunning {
		return nil
	}
	return r.stopWithDrain(ctx)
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
func (r *Runtime) StartAuto(version string) {
	if r.paths.consumeUpdateRestart(version) {
		return
	}
	r.mu.Lock()
	r.autoManage = true
	r.mu.Unlock()
	go func() {
		_ = r.EnsureRunning()
	}()
}

func drainingError() *AppError {
	return NewAppError(ErrCodeAppNotReady, "服务正在优雅停机", "", nil)
}

// EnsureRunning starts the embedded service if it is not already listening.
func (r *Runtime) EnsureRunning() error {
	if r.draining.Load() {
		return drainingError()
	}
	r.controlMu.Lock()
	defer r.controlMu.Unlock()
	if r.draining.Load() {
		return drainingError()
	}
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
	if r.draining.Load() {
		return
	}
	r.controlMu.Lock()
	defer r.controlMu.Unlock()
	if r.draining.Load() {
		return
	}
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
	if r.draining.Load() {
		return drainingError()
	}
	r.controlMu.Lock()
	defer r.controlMu.Unlock()
	if r.draining.Load() {
		return drainingError()
	}
	return r.start()
}

func (r *Runtime) start() error {
	r.mu.Lock()
	if r.running {
		r.mu.Unlock()
		return NewAppError(ErrCodeServiceAlreadyUp, "服务已经在运行", "", nil)
	}
	r.mu.Unlock()
	r.draining.Store(false)

	// Hold edits until CPA has attached its watcher. A listening socket alone
	// is too early: an immediate first source update could otherwise be missed.
	r.editMu.Lock()
	watcher, cfg, err := r.prepareProjectionLocked()
	if err != nil {
		r.editMu.Unlock()
		return err
	}
	effectivePath := r.effectivePath
	ready := make(chan struct{})
	applied := sync.OnceFunc(func() { close(ready) })
	if cfg.Home.Enabled { // CPA Home runs without a local watcher.
		applied()
	}
	listen := SavedListen(cfg)
	bootID, err := randomTempSuffix()
	if err != nil {
		r.closeProjectionLocked(watcher, effectivePath)
		r.editMu.Unlock()
		return WrapAppError(ErrCodeServiceStartFailed, "服务无法创建", "", map[string]string{"reason": "create"}, err)
	}
	manager := coreauth.NewManager(r.accountStore(), authSelector(cfg), nil)
	backend, pluginErr := r.Plugins()
	if pluginErr != nil {
		r.emit("plugins:status", plugins.Event{Action: "restore", Error: plugins.Storage})
	}
	routes := &pluginRoutes{models: r.modelsSync, manager: manager, backend: backend, access: access.NewManager(), routes: map[string]*pluginExecutor{}}
	builder := cliproxy.NewBuilder().WithRequestAccessManager(routes.access)
	if !cfg.Plugins.Enabled {
		builder.WithPluginInterceptorHost(routes)
	}
	svc, err := builder.
		WithConfig(cfg).
		WithConfigPath(effectivePath).
		WithHooks(cliproxy.Hooks{OnConfigApplied: func(*cliproxy.Service, *config.Config) { routes.sync(); applied() }}).
		WithCoreAuthManager(manager).
		WithServerOptions(
			sdkapi.WithMiddleware(r.drainMiddleware(bootID), routes.middleware),
			sdkapi.WithRouterConfigurator(r.configureProxyRoutes),
		).
		Build()
	if err != nil {
		r.closeProjectionLocked(watcher, effectivePath)
		r.editMu.Unlock()
		return WrapAppError(ErrCodeServiceStartFailed, "服务无法创建", "", map[string]string{"reason": "create"}, err)
	}

	r.mu.Lock()
	cliproxy.SetGlobalModelRegistryHook(routes)
	r.pluginRoutes = routes
	r.mu.Unlock()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	runErr := make(chan error, 1)
	go func() {
		defer close(done)
		defer func() {
			cancel()
			r.editMu.Lock()
			r.closeProjectionLocked(watcher, effectivePath)
			r.editMu.Unlock()
		}()
		go r.watchConfig(ctx, watcher)
		if backend != nil {
			go backend.WatchUpdates(ctx)
		}
		err := svc.Run(ctx)
		routes.stop()
		r.mu.Lock()
		if r.pluginRoutes == routes {
			r.pluginRoutes = nil
			if r.modelsSync != nil {
				cliproxy.SetGlobalModelRegistryHook(r.modelsSync)
			} else {
				cliproxy.SetGlobalModelRegistryHook(nil)
			}
		}
		r.mu.Unlock()
		// The SDK registry is process-wide. Do not carry stopped routes into
		// the next run if the user changes or deletes a source while stopped.
		for _, a := range manager.List() {
			cliproxy.GlobalModelRegistry().UnregisterClient(a.ID)
		}
		if err != nil && !errors.Is(err, context.Canceled) {
			runErr <- err
			return
		}
		runErr <- nil
	}()

	err = waitUntilListening(ctx, listen, bootID, ready, runErr)
	r.editMu.Unlock()
	if err != nil {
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
	r.shutdown = svc.Shutdown
	r.done = done
	r.mu.Unlock()
	go r.watchExit(done, runErr)
	r.emit("server:status", mustStatus(r))
	return nil
}

// SwitchToAvailablePort picks a free port near the saved one, persists it, and starts the service.
func (r *Runtime) SwitchToAvailablePort() (int, error) {
	if r.draining.Load() {
		return 0, drainingError()
	}
	r.controlMu.Lock()
	defer r.controlMu.Unlock()
	if r.draining.Load() {
		return 0, drainingError()
	}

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
	bindHost := strings.TrimSpace(host)
	switch bindHost {
	case "", "0.0.0.0", "::", "[::]":
		bindHost = "127.0.0.1"
	default:
		bindHost = strings.Trim(bindHost, "[]")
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
		return 0, WrapAppError(ErrCodeNoAvailablePort, "找不到可用端口", "", nil, err)
	}
	addr := ln.Addr().(*net.TCPAddr)
	_ = ln.Close()
	return addr.Port, nil
}

// Stop cancels the embedded service.
func (r *Runtime) Stop() error {
	if r.draining.Load() {
		return drainingError()
	}
	r.controlMu.Lock()
	defer r.controlMu.Unlock()
	if r.draining.Load() {
		return drainingError()
	}
	return r.stop()
}

func (r *Runtime) stop() error {
	return r.stopWithDrain(nil)
}

func (r *Runtime) stopWithDrain(ctx context.Context) error {
	r.mu.Lock()
	cancel, shutdown := r.cancel, r.shutdown
	done := r.done
	running := r.running
	r.mu.Unlock()
	if !running || cancel == nil {
		return NewAppError(ErrCodeServiceNotRunning, "服务没有在运行", FixStartService, nil)
	}
	// Gin returns before net/http writes the final bytes. Let the SDK
	// flush those responses within the CLI's remaining drain budget.
	if ctx != nil && shutdown != nil {
		_ = shutdown(ctx)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(15 * time.Second):
		return NewAppError(ErrCodeServiceStopTimeout, "停止服务超时", "", nil)
	}
	r.mu.Lock()
	r.running = false
	r.coreAuth = nil
	r.cancel = nil
	r.shutdown = nil
	r.done = nil
	r.runError = ""
	r.mu.Unlock()
	r.draining.Store(false)
	r.emit("server:status", mustStatus(r))
	return nil
}

// Restart stops the service and starts it with the saved config.
func (r *Runtime) Restart() error {
	if r.draining.Load() {
		return drainingError()
	}
	r.controlMu.Lock()
	defer r.controlMu.Unlock()
	if r.draining.Load() {
		return drainingError()
	}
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
	r.runShutdownHooks(&r.beforeShutdown)
	if r.catalog != nil {
		r.catalog.Stop()
	}
	if r.modelsSync != nil {
		defer cliproxy.SetGlobalModelRegistryHook(nil)
	}
	r.CancelLogin()
	r.controlMu.Lock()
	r.mu.Lock()
	running := r.running
	r.mu.Unlock()
	if running {
		_ = r.stop()
	}
	r.controlMu.Unlock()
	r.runShutdownHooks(&r.afterShutdown)
}

func (r *Runtime) runShutdownHooks(list *[]func()) {
	r.shutdownHooksMu.Lock()
	hooks := *list
	*list = nil
	r.shutdownHooksMu.Unlock()
	for i := len(hooks) - 1; i >= 0; i-- {
		if hooks[i] != nil {
			hooks[i]()
		}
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
	r.shutdown = nil
	r.done = nil
	if exitErr != nil {
		classified := ClassifyError(exitErr)
		r.runError = classified.Error()
		r.runErrorDetail = classified
	}
	r.mu.Unlock()
	r.emit("server:status", mustStatus(r))
}

func waitUntilListening(ctx context.Context, listen Listen, bootID string, ready <-chan struct{}, runErr chan error) error {
	select {
	case <-ready:
	case err := <-runErr:
		if classified := ClassifyError(err); classified.Code != ErrCodeUnknown {
			return classified
		}
		return WrapAppError(ErrCodeServiceStartFailed, "服务启动失败", "", nil, err)
	case <-time.After(20 * time.Second):
		return NewAppError(ErrCodeServiceStartTimeout, "服务启动超时", FixOpenSettingsService, nil)
	}

	scheme := "http"
	if listen.TLSEnabled {
		scheme = "https"
	}
	host := strings.TrimSpace(listen.Host)
	switch host {
	case "", "0.0.0.0", "::", "[::]":
		host = "127.0.0.1"
	default:
		host = strings.Trim(host, "[]")
	}
	probeURL := fmt.Sprintf("%s://%s/healthz", scheme, net.JoinHostPort(host, strconv.Itoa(listen.Port)))
	transport := &http.Transport{
		Proxy: nil,
		TLSClientConfig: &tls.Config{
			InsecureSkipVerify: true, // Loopback startup probe for this process's own listener.
		},
		DisableKeepAlives: true,
	}
	defer transport.CloseIdleConnections()
	client := &http.Client{
		Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	classifyRunFailure := func(runFailure error) error {
		if runFailure == nil {
			return NewAppError(ErrCodeServiceStartFailed, "服务启动后立即退出", "", map[string]string{"reason": "exited"})
		}
		if classified := ClassifyError(runFailure); classified.Code != ErrCodeUnknown {
			return classified
		}
		return WrapAppError(ErrCodeServiceStartFailed, "服务启动失败", "", nil, runFailure)
	}

	deadline := time.Now().Add(20 * time.Second)
	for {
		select {
		case runFailure := <-runErr:
			return classifyRunFailure(runFailure)
		default:
		}

		probeCtx, probeCancel := context.WithTimeout(ctx, 200*time.Millisecond)
		req, reqErr := http.NewRequestWithContext(probeCtx, http.MethodGet, probeURL, nil)
		if reqErr == nil {
			resp, doErr := client.Do(req)
			if doErr == nil {
				_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
				_ = resp.Body.Close()
				if resp.Header.Get("X-Akproxy-Instance") == bootID {
					probeCancel()
					return nil
				}
			}
		}
		probeCancel()

		select {
		case runFailure := <-runErr:
			return classifyRunFailure(runFailure)
		default:
		}
		if time.Now().After(deadline) {
			return NewAppError(ErrCodeServiceStartTimeout, "服务启动超时", FixOpenSettingsService, nil)
		}
		timer := time.NewTimer(50 * time.Millisecond)
		select {
		case runFailure := <-runErr:
			timer.Stop()
			return classifyRunFailure(runFailure)
		case <-timer.C:
		}
	}
}

func mustStatus(r *Runtime) Status {
	status, err := r.Status()
	if err != nil {
		return Status{Error: err.Error(), ErrorDetail: ClassifyError(err)}
	}
	return status
}
