package control

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"akproxy/internal/desktop"
)

// ServiceController abstracts the host runtime operations exposed over the Tier 1 control plane.
type ServiceController interface {
	StatusPayload(version, mode string) (*StatusPayload, error)
	Start() error
	Stop() error
	Restart() error
	SwitchToAvailablePort() (int, error)
}

// ServerConfig configures a Tier 1 local loopback control server.
type ServerConfig struct {
	Version    string
	Mode       string // "desktop", "server", or "headless"
	Token      string // Optional; generated via desktop.GenerateControlToken when empty.
	Runtime    *desktop.Runtime
	Controller ServiceController // Optional override for tests; defaults to Runtime adapter.
	CRUD       CRUDController    // Optional override for tests; defaults to Controller if it implements CRUDController.
}

// Server serves the authenticated Tier 1 loopback HTTP control plane on 127.0.0.1:0.
type Server struct {
	version    string
	mode       string
	token      string
	controller ServiceController
	crud       CRUDController

	listener net.Listener
	addr     string
	port     string
	mux      *http.ServeMux
	httpSrv  *http.Server

	closeOnce sync.Once
	serveDone chan struct{}
}

// NewServer binds a Tier 1 loopback listener on 127.0.0.1:0 and starts serving requests.
func NewServer(cfg ServerConfig) (*Server, error) {
	controller := cfg.Controller
	if controller == nil {
		if cfg.Runtime == nil {
			return nil, errors.New("control server requires Runtime or Controller")
		}
		controller = NewRuntimeController(cfg.Runtime)
	}
	mode := strings.TrimSpace(cfg.Mode)
	if mode == "" {
		mode = desktop.RuntimeModeHeadless
	}
	version := strings.TrimSpace(cfg.Version)
	if version == "" {
		version = "dev"
	}
	token := strings.TrimSpace(cfg.Token)
	if token == "" {
		var err error
		token, err = desktop.GenerateControlToken()
		if err != nil {
			return nil, err
		}
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	tcpAddr, ok := ln.Addr().(*net.TCPAddr)
	if !ok {
		_ = ln.Close()
		return nil, errors.New("unexpected non-TCP control listener address")
	}

	crud := cfg.CRUD
	if crud == nil {
		if c, ok := controller.(CRUDController); ok {
			crud = c
		}
	}

	s := &Server{
		version:    version,
		mode:       mode,
		token:      token,
		controller: controller,
		crud:       crud,
		listener:   ln,
		addr:       ln.Addr().String(),
		port:       strconv.Itoa(tcpAddr.Port),
		mux:        http.NewServeMux(),
		serveDone:  make(chan struct{}),
	}
	s.registerDefaultRoutes()
	s.registerCRUDRoutes()
	s.httpSrv = &http.Server{
		Handler:           s.securityMiddleware(s.mux),
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       30 * time.Second,
	}

	go func() {
		defer close(s.serveDone)
		_ = s.httpSrv.Serve(ln)
	}()

	return s, nil
}

// Addr returns the bound loopback host:port (127.0.0.1:<ephemeral>).
func (s *Server) Addr() string {
	if s == nil {
		return ""
	}
	return s.addr
}

// Token returns the per-boot Bearer secret required by this server.
func (s *Server) Token() string {
	if s == nil {
		return ""
	}
	return s.token
}

// Discovery constructs the immutable RuntimeDiscovery metadata for this server.
func (s *Server) Discovery() (desktop.RuntimeDiscovery, error) {
	if s == nil {
		return desktop.RuntimeDiscovery{}, errors.New("control server is nil")
	}
	return desktop.NewRuntimeDiscovery(s.version, s.mode, s.addr, s.token)
}

// RegisterHandler mounts an additional authenticated Tier 1 route (extensible for P1b+).
func (s *Server) RegisterHandler(pattern string, handler http.Handler) {
	if s == nil || s.mux == nil || handler == nil {
		return
	}
	s.mux.Handle(pattern, handler)
}

// Close gracefully shuts down the control plane HTTP server up to ctx's deadline.
func (s *Server) Close(ctx context.Context) error {
	if s == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	var err error
	s.closeOnce.Do(func() {
		err = s.httpSrv.Shutdown(ctx)
		if err != nil {
			_ = s.httpSrv.Close()
		}
		<-s.serveDone
	})
	return err
}

func (s *Server) registerDefaultRoutes() {
	s.mux.HandleFunc(PathStatus, s.requireMethod(http.MethodGet, s.handleStatus))
	s.mux.HandleFunc(PathServiceStart, s.requireMethod(http.MethodPost, s.handleServiceStart))
	s.mux.HandleFunc(PathServiceStop, s.requireMethod(http.MethodPost, s.handleServiceStop))
	s.mux.HandleFunc(PathServiceRestart, s.requireMethod(http.MethodPost, s.handleServiceRestart))
	s.mux.HandleFunc(PathServicePortFix, s.requireMethod(http.MethodPost, s.handleServicePortFix))
	s.mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		writeAppErrorWithOutcome(w, http.StatusNotFound, desktop.NewAppError(desktop.ErrCodeNotFound, "endpoint not found", "", map[string]string{"resource": "endpoint"}), desktop.OutcomeUnchanged)
	})
}

func (s *Server) securityMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set(HeaderControlVersion, ControlVersion)
		w.Header().Set(HeaderAppVersion, s.version)
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")

		if !isValidLoopbackHostHeader(r.Host, s.port) {
			writeAppError(w, http.StatusForbidden, desktop.NewAppError(desktop.ErrCodeAuthInvalid, "invalid loopback Host header", "", nil))
			return
		}
		if hasForbiddenBrowserHeaders(r.Header) {
			writeAppError(w, http.StatusForbidden, desktop.NewAppError(desktop.ErrCodeAuthInvalid, "browser origin headers are forbidden", "", nil))
			return
		}
		if !s.validBearerAuth(r.Header.Get("Authorization")) {
			w.Header().Set("WWW-Authenticate", `Bearer realm="akproxy-control"`)
			writeAppError(w, http.StatusUnauthorized, desktop.NewAppError(desktop.ErrCodeAuthInvalid, "missing or invalid bearer token", "", nil))
			return
		}
		if r.Body != nil {
			r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
		}
		next.ServeHTTP(w, r)
	})
}

func isValidLoopbackHostHeader(hostHeader, expectedPort string) bool {
	host, port, err := net.SplitHostPort(strings.TrimSpace(hostHeader))
	if err != nil || port != expectedPort {
		return false
	}
	return host == "127.0.0.1" || strings.EqualFold(host, "localhost")
}

func hasForbiddenBrowserHeaders(h http.Header) bool {
	for k := range h {
		lower := strings.ToLower(k)
		if lower == "origin" || lower == "referer" || strings.HasPrefix(lower, "sec-fetch-") {
			return true
		}
	}
	return false
}

func (s *Server) validBearerAuth(header string) bool {
	if len(s.token) == 0 || len(header) < len("Bearer ") {
		return false
	}
	if !strings.EqualFold(header[:len("Bearer ")], "Bearer ") {
		return false
	}
	provided := header[len("Bearer "):]
	return subtle.ConstantTimeCompare([]byte(provided), []byte(s.token)) == 1
}

func (s *Server) requireMethod(allowed string, fn http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != allowed {
			w.Header().Set("Allow", allowed)
			writeAppError(w, http.StatusMethodNotAllowed, desktop.NewAppError(desktop.ErrCodeNotFound, "method not allowed", "", nil))
			return
		}
		fn(w, r)
	}
}

func (s *Server) handleStatus(w http.ResponseWriter, _ *http.Request) {
	payload, err := s.controller.StatusPayload(s.version, s.mode)
	if err != nil {
		writeClassifiedError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, payload)
}

func (s *Server) handleServiceStart(w http.ResponseWriter, _ *http.Request) {
	if err := s.controller.Start(); err != nil {
		writeClassifiedError(w, err)
		return
	}
	s.handleStatus(w, nil)
}

func (s *Server) handleServiceStop(w http.ResponseWriter, _ *http.Request) {
	if err := s.controller.Stop(); err != nil {
		writeClassifiedError(w, err)
		return
	}
	s.handleStatus(w, nil)
}

func (s *Server) handleServiceRestart(w http.ResponseWriter, _ *http.Request) {
	if err := s.controller.Restart(); err != nil {
		writeClassifiedError(w, err)
		return
	}
	s.handleStatus(w, nil)
}

func (s *Server) handleServicePortFix(w http.ResponseWriter, _ *http.Request) {
	port, err := s.controller.SwitchToAvailablePort()
	if err != nil {
		writeClassifiedError(w, err)
		return
	}
	payload, err := s.controller.StatusPayload(s.version, s.mode)
	if err != nil {
		writeClassifiedError(w, err)
		return
	}
	if port > 0 && payload.Port == 0 {
		payload.Port = port
	}
	writeJSON(w, http.StatusOK, payload)
}

func writeClassifiedError(w http.ResponseWriter, err error) {
	appErr := desktop.ClassifyError(err)
	outcome := desktop.ErrorOutcome(err)
	if outcome == "" {
		outcome = defaultOutcomeForAppError(appErr)
	}
	writeAppErrorWithOutcome(w, HTTPStatusForError(appErr), appErr, outcome)
}

func defaultOutcomeForAppError(appErr *desktop.AppError) string {
	if appErr == nil {
		return desktop.OutcomeUnknown
	}
	switch appErr.Code {
	case desktop.ErrCodePortInUse,
		desktop.ErrCodeNoAvailablePort,
		desktop.ErrCodeNoClientKeys,
		desktop.ErrCodeDuplicateClientKey,
		desktop.ErrCodeInvalidPort,
		desktop.ErrCodeInvalidListenHost,
		desktop.ErrCodeInvalidListenScope,
		desktop.ErrCodeInvalidProxyURL,
		desktop.ErrCodeInvalidRouting,
		desktop.ErrCodeTLSCertRequired,
		desktop.ErrCodeInvalidAuthDir,
		desktop.ErrCodeServiceNotRunning,
		desktop.ErrCodeServiceAlreadyUp,
		desktop.ErrCodeInvalidBaseURL,
		desktop.ErrCodeEmptyAPIKey,
		desktop.ErrCodeAuthInvalid,
		desktop.ErrCodeNoModelsDetected,
		desktop.ErrCodeDuplicateSource,
		desktop.ErrCodeUnsupportedProvider,
		desktop.ErrCodeTemplateNotSelected,
		desktop.ErrCodeTemplateNotProxy,
		desktop.ErrCodeCatalogUnavailable,
		desktop.ErrCodeKeyValidationFailed,
		desktop.ErrCodeInvalidCallback,
		desktop.ErrCodeLoginExpired,
		desktop.ErrCodeLoginInProgress,
		desktop.ErrCodeLoginCancelled,
		desktop.ErrCodeAccountMismatch,
		desktop.ErrCodeInvalidAccount,
		desktop.ErrCodeNotFound,
		desktop.ErrCodeAppNotReady,
		desktop.ErrCodeInvalidLanguage,
		desktop.ErrCodeInvalidCheckInterval,
		desktop.ErrCodeConfigRead:
		return desktop.OutcomeUnchanged
	default:
		return desktop.OutcomeUnknown
	}
}

func writeAppError(w http.ResponseWriter, statusCode int, appErr *desktop.AppError) {
	writeAppErrorWithOutcome(w, statusCode, appErr, desktop.OutcomeUnchanged)
}

func writeAppErrorWithOutcome(w http.ResponseWriter, statusCode int, appErr *desktop.AppError, outcome string) {
	if appErr == nil {
		appErr = desktop.NewAppError(desktop.ErrCodeUnknown, "internal error", "", nil)
	}
	if strings.TrimSpace(outcome) == "" {
		outcome = defaultOutcomeForAppError(appErr)
	}
	writeJSON(w, statusCode, ErrorResponse{Error: *appErr, Outcome: outcome})
}

func writeJSON(w http.ResponseWriter, statusCode int, v any) {
	w.WriteHeader(statusCode)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
}

type runtimeController struct {
	rt *desktop.Runtime
}

// NewRuntimeController wraps a live *desktop.Runtime as a Tier 1 ServiceController.
func NewRuntimeController(rt *desktop.Runtime) ServiceController {
	return &runtimeController{rt: rt}
}

func (c *runtimeController) StatusPayload(version, mode string) (*StatusPayload, error) {
	if c == nil || c.rt == nil {
		return nil, desktop.NewAppError(desktop.ErrCodeAppNotReady, "应用还没有准备好", "", nil)
	}
	paths := c.rt.Paths()
	status, err := c.rt.Status()
	if err != nil {
		return nil, err
	}
	bound, running := c.rt.BoundListen()

	payload := &StatusPayload{
		AppName:         desktop.AppName(),
		Version:         version,
		Mode:            mode,
		ConfigDir:       paths.Root,
		ProxyRunning:    status.Running,
		SavedAddress:    normalizeLoopbackAddress(status.SavedAddress),
		PublicURL:       c.rt.PublicURL(),
		AllInterfaces:   status.AllInterfaces,
		RestartRequired: status.RestartRequired,
		Draining:        c.rt.IsDraining(),
		LoginActive:     status.LoginActive,
		Error:           status.Error,
		ErrorDetail:     status.ErrorDetail,
		Capabilities: Capabilities{
			Mode:                  "local-ipc",
			CanControlService:     true,
			CanManagePlugins:      false,
			CanRunLivePluginUsage: false,
			CanImportLocal:        false,
			CanMutateOffline:      false,
			SupportsRemoteLogin:   mode == desktop.RuntimeModeServer,
		},
	}

	if initOK, initErr := desktop.IsProfileInitialized(paths); initErr == nil && initOK {
		payload.Initialized = true
	}

	if cfg, cfgErr := desktop.ReadConfigQuiet(paths.Config); cfgErr == nil {
		svc := desktop.ReadService(cfg)
		payload.ListenMode = svc.ListenMode
		payload.ProxyMode = svc.ProxyMode
		payload.RoutingStrategy = svc.RoutingStrategy
		persistedListen := desktop.Listen{
			Host:       cfg.Host,
			Port:       cfg.Port,
			TLSEnabled: cfg.TLS.Enable,
			TLSCert:    cfg.TLS.Cert,
			TLSKey:     cfg.TLS.Key,
		}
		if persistedListen.Port == 0 {
			persistedListen.Port = desktop.DefaultPort()
		}
		savedAddr, _ := desktop.ClientURL(persistedListen)
		payload.SavedAddress = normalizeLoopbackAddress(savedAddr)
		savedListen := desktop.SavedListen(cfg)
		payload.ProxyTLS = savedListen.TLSEnabled
		payload.Port = savedListen.Port
		for _, k := range cfg.APIKeys {
			if strings.TrimSpace(k) != "" {
				payload.Counts.ClientKeys++
			}
		}
	}

	if running {
		addr, all := desktop.ClientURL(bound)
		payload.ProxyRunning = true
		payload.ProxyAddr = normalizeLoopbackAddress(addr)
		payload.ProxyTLS = bound.TLSEnabled
		payload.AllInterfaces = all
		payload.Port = bound.Port
	} else if status.Running && status.Address != "" {
		payload.ProxyAddr = normalizeLoopbackAddress(status.Address)
		payload.ProxyTLS = strings.HasPrefix(strings.ToLower(payload.ProxyAddr), "https://")
	}

	if sourcesSnap, srcErr := desktop.ReadSourcesSnapshot(paths); srcErr == nil {
		payload.Counts.APISources = sourcesSnap.CustomCount
		payload.Counts.KeyPlanAccounts = sourcesSnap.KeyPlanCount
	} else {
		payload.Warnings = append(payload.Warnings, "sources.json could not be decoded")
	}
	if acctSnap, acctErr := desktop.ReadAccountsSnapshot(paths); acctErr == nil {
		payload.Counts.OAuthAccounts = acctSnap.OAuthCount
	} else {
		payload.Warnings = append(payload.Warnings, "accounts directory could not be read")
	}
	payload.Counts.TotalAccounts = payload.Counts.OAuthAccounts + payload.Counts.KeyPlanAccounts

	return payload, nil
}

func (c *runtimeController) Start() error {
	return c.rt.Start()
}

func (c *runtimeController) Stop() error {
	return c.rt.Stop()
}

func (c *runtimeController) Restart() error {
	return c.rt.Restart()
}

func (c *runtimeController) SwitchToAvailablePort() (int, error) {
	return c.rt.SwitchToAvailablePort()
}

func normalizeLoopbackAddress(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	for _, prefix := range []string{"http://", "https://"} {
		if strings.HasPrefix(strings.ToLower(raw), prefix) {
			rest := raw[len(prefix):]
			host, port, err := net.SplitHostPort(rest)
			if err == nil {
				switch strings.TrimSpace(host) {
				case "", "0.0.0.0", "::", "[::]":
					return fmt.Sprintf("%s127.0.0.1:%s", prefix, port)
				}
			}
			return raw
		}
	}
	return raw
}
