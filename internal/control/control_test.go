package control

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"akproxy/internal/desktop"
)

type fakeController struct {
	mu          sync.Mutex
	running     bool
	port        int
	startErr    error
	stopErr     error
	restartErr  error
	portFixErr  error
	portFixPort int
}

func (f *fakeController) StatusPayload(version, mode string) (*StatusPayload, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	addr := ""
	if f.running {
		addr = "http://127.0.0.1:" + strconv.Itoa(f.port)
	}
	return &StatusPayload{
		AppName:         desktop.AppName(),
		Version:         version,
		Mode:            mode,
		Initialized:     true,
		ConfigDir:       "/tmp/akproxy-test",
		ProxyRunning:    f.running,
		ProxyAddr:       addr,
		ProxyTLS:        false,
		SavedAddress:    "http://127.0.0.1:" + strconv.Itoa(f.port),
		ListenMode:      "local",
		ProxyMode:       "system",
		RoutingStrategy: "round-robin",
		Port:            f.port,
		Counts: StatusCounts{
			ClientKeys:      2,
			APISources:      1,
			OAuthAccounts:   1,
			KeyPlanAccounts: 0,
			TotalAccounts:   1,
		},
		Capabilities: Capabilities{
			Mode:              "local-ipc",
			CanControlService: true,
		},
	}, nil
}

func (f *fakeController) Start() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.startErr != nil {
		return f.startErr
	}
	f.running = true
	return nil
}

func (f *fakeController) Stop() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.stopErr != nil {
		return f.stopErr
	}
	f.running = false
	return nil
}

func (f *fakeController) Restart() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.restartErr != nil {
		return f.restartErr
	}
	f.running = true
	return nil
}

func (f *fakeController) SwitchToAvailablePort() (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.portFixErr != nil {
		return 0, f.portFixErr
	}
	if f.portFixPort > 0 {
		f.port = f.portFixPort
	} else {
		f.port++
	}
	f.running = true
	return f.port, nil
}

func TestControlServerSecurityMiddleware(t *testing.T) {
	fc := &fakeController{port: 8317, running: true}
	srv, err := NewServer(ServerConfig{
		Version:    "1.2.3",
		Mode:       desktop.RuntimeModeDesktop,
		Controller: fc,
	})
	if err != nil {
		t.Fatalf("NewServer() error = %v", err)
	}
	t.Cleanup(func() { _ = srv.Close(context.Background()) })

	_, port, _ := net.SplitHostPort(srv.Addr())
	rawClient := &http.Client{
		Transport: &http.Transport{Proxy: nil},
		Timeout:   3 * time.Second,
	}

	doReq := func(method, path, hostHeader, authHeader string, extraHeaders map[string]string) *http.Response {
		t.Helper()
		req, err := http.NewRequest(method, "http://"+srv.Addr()+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		if hostHeader != "" {
			req.Host = hostHeader
		}
		if authHeader != "" {
			req.Header.Set("Authorization", authHeader)
		}
		for k, v := range extraHeaders {
			req.Header[k] = []string{v}
		}
		resp, err := rawClient.Do(req)
		if err != nil {
			t.Fatalf("HTTP request failed: %v", err)
		}
		t.Cleanup(func() { _ = resp.Body.Close() })
		return resp
	}

	// 1. Valid request on 127.0.0.1:<port> and localhost:<port> both succeed and carry required headers.
	for _, host := range []string{"127.0.0.1:" + port, "localhost:" + port, "LOCALHOST:" + port} {
		resp := doReq(http.MethodGet, PathStatus, host, "Bearer "+srv.Token(), nil)
		if resp.StatusCode != http.StatusOK {
			body, _ := io.ReadAll(resp.Body)
			t.Fatalf("Host=%q status=%d, want 200 (body=%s)", host, resp.StatusCode, string(body))
		}
		if resp.Header.Get(HeaderControlVersion) != ControlVersion {
			t.Fatalf("missing %s header", HeaderControlVersion)
		}
		if resp.Header.Get(HeaderAppVersion) != "1.2.3" {
			t.Fatalf("%s = %q, want 1.2.3", HeaderAppVersion, resp.Header.Get(HeaderAppVersion))
		}
		if resp.Header.Get("Cache-Control") != "no-store" {
			t.Fatalf("Cache-Control = %q, want no-store", resp.Header.Get("Cache-Control"))
		}
		if !strings.HasPrefix(resp.Header.Get("Content-Type"), "application/json") {
			t.Fatalf("Content-Type = %q, want application/json", resp.Header.Get("Content-Type"))
		}
	}

	// 2. Non-loopback or wrong-port Host headers must be rejected with 403 Forbidden (DNS rebinding guard).
	for _, badHost := range []string{
		"evil.example:" + port,
		"127.0.0.1:99999",
		"127.0.0.1",
		"localhost",
		"[::1]:" + port,
		"127.0.0.1.evil.test:" + port,
	} {
		resp := doReq(http.MethodGet, PathStatus, badHost, "Bearer "+srv.Token(), nil)
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("bad Host %q returned %d, want 403", badHost, resp.StatusCode)
		}
	}

	// 3. Any Origin, Referer, or Sec-Fetch-* header must be rejected with 403 Forbidden (even when empty).
	for _, hdr := range []struct {
		k string
		v string
	}{
		{"Origin", "http://127.0.0.1:" + port},
		{"Origin", ""},
		{"Referer", "http://localhost:" + port + "/"},
		{"Referer", ""},
		{"Sec-Fetch-Site", "same-origin"},
		{"Sec-Fetch-Mode", "cors"},
		{"Sec-Fetch-Dest", "empty"},
		{"Sec-Fetch-User", "?1"},
		{"Sec-Fetch-Custom", ""},
	} {
		resp := doReq(http.MethodGet, PathStatus, "127.0.0.1:"+port, "Bearer "+srv.Token(), map[string]string{hdr.k: hdr.v})
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("forbidden browser header %s=%q returned %d, want 403", hdr.k, hdr.v, resp.StatusCode)
		}
	}

	// 4. Missing or invalid Bearer token must be rejected with 401 Unauthorized.
	for _, badAuth := range []string{
		"",
		"Basic dXNlcjpwYXNz",
		"Bearer ",
		"Bearer wrong-token",
		"Bearer " + srv.Token()[:len(srv.Token())-1],
		"Bearer " + srv.Token() + "0",
	} {
		resp := doReq(http.MethodGet, PathStatus, "127.0.0.1:"+port, badAuth, nil)
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("bad auth %q returned %d, want 401", badAuth, resp.StatusCode)
		}
		if !strings.Contains(resp.Header.Get("WWW-Authenticate"), "Bearer") {
			t.Fatalf("401 missing WWW-Authenticate Bearer challenge")
		}
	}

	// 5. Wrong HTTP methods return 405 Method Not Allowed.
	if resp := doReq(http.MethodPost, PathStatus, "127.0.0.1:"+port, "Bearer "+srv.Token(), nil); resp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("POST /status = %d, want 405", resp.StatusCode)
	}
	if resp := doReq(http.MethodGet, PathServiceStart, "127.0.0.1:"+port, "Bearer "+srv.Token(), nil); resp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("GET /service/start = %d, want 405", resp.StatusCode)
	}
}

func TestControlClientErrorMappingAndStaleDaemon(t *testing.T) {
	fc := &fakeController{
		port: 8317,
		startErr: desktop.NewAppError(
			desktop.ErrCodePortInUse,
			"端口 8317 已被占用",
			desktop.FixSwitchFreePort,
			map[string]string{"port": "8317"},
		),
		stopErr: desktop.NewAppError(
			desktop.ErrCodeLoginInProgress,
			"已有登录正在进行",
			"",
			nil,
		),
		restartErr: desktop.NewAppError(
			desktop.ErrCodeInvalidPort,
			"端口无效",
			desktop.FixOpenSettingsService,
			nil,
		),
		portFixErr: desktop.NewAppError(
			desktop.ErrCodeConfigWrite,
			"保存失败",
			"",
			nil,
		),
	}
	srv, err := NewServer(ServerConfig{
		Version:    "1.2.3",
		Mode:       desktop.RuntimeModeHeadless,
		Controller: fc,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Close(context.Background()) })

	client, err := NewClient(srv.Addr(), srv.Token())
	if err != nil {
		t.Fatal(err)
	}
	defer client.CloseIdleConnections()

	// Verify structured AppError decoding & HTTP status mapping.
	if _, err := client.StartService(context.Background()); err == nil {
		t.Fatal("expected PORT_IN_USE error")
	} else {
		var appErr *desktop.AppError
		if !errors.As(err, &appErr) || appErr.Code != desktop.ErrCodePortInUse || appErr.Params["port"] != "8317" || appErr.Fix != desktop.FixSwitchFreePort {
			t.Fatalf("decoded error = %#v, want PORT_IN_USE with port=8317 & fix", err)
		}
	}
	if HTTPStatusForError(desktop.NewAppError(desktop.ErrCodePortInUse, "", "", nil)) != http.StatusConflict {
		t.Fatal("PORT_IN_USE should map to 409")
	}
	if HTTPStatusForError(desktop.NewAppError(desktop.ErrCodeLoginInProgress, "", "", nil)) != http.StatusConflict {
		t.Fatal("LOGIN_IN_PROGRESS should map to 409")
	}
	if HTTPStatusForError(desktop.NewAppError(desktop.ErrCodeInvalidPort, "", "", nil)) != http.StatusBadRequest {
		t.Fatal("INVALID_PORT should map to 400")
	}
	if HTTPStatusForError(desktop.NewAppError(desktop.ErrCodeConfigWrite, "", "", nil)) != http.StatusInternalServerError {
		t.Fatal("CONFIG_WRITE_FAILED should map to 500")
	}

	// 404 on a newer/unknown endpoint from a genuine control server must return ErrStaleDaemon.
	if err := client.DoJSON(context.Background(), http.MethodGet, "/_akproxy/v1/future-endpoint", nil, nil); !errors.Is(err, ErrStaleDaemon) {
		t.Fatalf("404 endpoint err = %v, want ErrStaleDaemon", err)
	}

	// Server missing X-Akproxy-Control-Version header must return ErrStaleDaemon.
	missingHdrSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{}`))
	}))
	defer missingHdrSrv.Close()
	c2, err := NewClient(strings.TrimPrefix(missingHdrSrv.URL, "http://"), "token123")
	if err != nil {
		t.Fatal(err)
	}
	defer c2.CloseIdleConnections()
	if _, err := c2.Status(context.Background()); !errors.Is(err, ErrStaleDaemon) {
		t.Fatalf("missing control version header err = %v, want ErrStaleDaemon", err)
	}

	// Wrong control version header must also return ErrStaleDaemon.
	badVerSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set(HeaderControlVersion, "99")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{}`))
	}))
	defer badVerSrv.Close()
	c3, err := NewClient(strings.TrimPrefix(badVerSrv.URL, "http://"), "token123")
	if err != nil {
		t.Fatal(err)
	}
	defer c3.CloseIdleConnections()
	if _, err := c3.Status(context.Background()); !errors.Is(err, ErrStaleDaemon) {
		t.Fatalf("wrong control version header err = %v, want ErrStaleDaemon", err)
	}
}

func TestControlClientBypassesProxyAndRefusesRedirectsAndNonLoopback(t *testing.T) {
	// Reject non-loopback addresses so controlToken never leaves localhost.
	for _, bad := range []string{"192.168.1.5:8080", "example.com:8080", "http://10.0.0.1:9000", "https://127.0.0.1:8080"} {
		if _, err := NewClient(bad, "secret"); err == nil {
			t.Fatalf("NewClient(%q) accepted non-loopback or invalid address", bad)
		}
	}

	// Trap HTTP proxy: must NEVER be contacted even when HTTP_PROXY / ALL_PROXY are set.
	var proxyHits atomic.Int32
	trapProxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		proxyHits.Add(1)
		w.WriteHeader(http.StatusTeapot)
	}))
	defer trapProxy.Close()
	t.Setenv("HTTP_PROXY", trapProxy.URL)
	t.Setenv("ALL_PROXY", trapProxy.URL)
	t.Setenv("http_proxy", trapProxy.URL)
	t.Setenv("NO_PROXY", "")

	fc := &fakeController{port: 8317, running: true}
	srv, err := NewServer(ServerConfig{Version: "1.0.4", Mode: desktop.RuntimeModeDesktop, Controller: fc})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Close(context.Background()) })

	client, err := NewClient(srv.Addr(), srv.Token())
	if err != nil {
		t.Fatal(err)
	}
	defer client.CloseIdleConnections()

	if _, err := client.Status(context.Background()); err != nil {
		t.Fatalf("Status() with HTTP_PROXY set failed: %v", err)
	}
	if proxyHits.Load() != 0 {
		t.Fatalf("control client leaked loopback request to HTTP_PROXY (%d hits)", proxyHits.Load())
	}

	// Redirect trap: client must NOT follow redirects or replay Bearer token.
	var redirectHits atomic.Int32
	redirectTarget := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		redirectHits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer redirectTarget.Close()

	redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set(HeaderControlVersion, ControlVersion)
		http.Redirect(w, r, redirectTarget.URL, http.StatusFound)
	}))
	defer redirector.Close()

	rc, err := NewClient(strings.TrimPrefix(redirector.URL, "http://"), "secret-token")
	if err != nil {
		t.Fatal(err)
	}
	defer rc.CloseIdleConnections()

	if _, err := rc.Status(context.Background()); err == nil {
		t.Fatal("expected redirect response to fail")
	}
	if redirectHits.Load() != 0 {
		t.Fatalf("control client followed redirect (%d hits) and leaked Bearer token", redirectHits.Load())
	}
}

func TestControlClientRejectsNonLoopbackResolvedDNSAndChecksTimeoutsAndEmptyHost(t *testing.T) {
	if defaultClientTimeout != 65*time.Second {
		t.Fatalf("defaultClientTimeout = %v, want 65s", defaultClientTimeout)
	}
	if defaultProbeTimeout != 3*time.Second {
		t.Fatalf("defaultProbeTimeout = %v, want 3s", defaultProbeTimeout)
	}

	// Simulate poisoned localhost DNS resolving to a public non-loopback IP.
	prevLookup := lookupIPAddr
	t.Cleanup(func() { lookupIPAddr = prevLookup })
	lookupIPAddr = func(context.Context, string) ([]net.IPAddr, error) {
		return []net.IPAddr{{IP: net.ParseIP("203.0.113.10")}}, nil
	}

	client, err := NewClient("localhost:54321", "super-secret-token")
	if err != nil {
		t.Fatalf("NewClient(localhost) error = %v", err)
	}
	defer client.CloseIdleConnections()

	if _, err := client.Status(context.Background()); err == nil || !errors.Is(err, ErrControlUnavailable) {
		t.Fatalf("Status() on poisoned localhost DNS = %v, want ErrControlUnavailable", err)
	}

	// Empty discovery host in runtime.json must be rejected by ProbeLive.
	root := t.TempDir()
	paths := desktop.ResolveDir(root)
	fc := &fakeController{port: 8317, running: true}
	srv, err := NewServer(ServerConfig{Version: "1.0.5", Mode: desktop.RuntimeModeHeadless, Controller: fc})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Close(context.Background()) })

	disc, err := srv.Discovery()
	if err != nil {
		t.Fatal(err)
	}
	if disc.Host == "" {
		t.Fatal("NewRuntimeDiscovery returned empty Host; expected hostname or localhost fallback")
	}
	disc.Host = ""
	if err := desktop.WriteRuntimeDiscovery(paths, disc); err != nil {
		t.Fatal(err)
	}
	if _, _, err := ProbeLive(context.Background(), paths); !errors.Is(err, ErrControlUnavailable) {
		t.Fatalf("ProbeLive(empty host) = %v, want ErrControlUnavailable", err)
	}
}

func TestProbeLiveAndRuntimeEndToEndControl(t *testing.T) {
	root := t.TempDir()
	paths := desktop.ResolveDir(root)

	// Missing runtime.json -> ErrControlUnavailable.
	if _, _, err := ProbeLive(context.Background(), paths); !errors.Is(err, ErrControlUnavailable) {
		t.Fatalf("ProbeLive(missing) err = %v, want ErrControlUnavailable", err)
	}

	// Initialize profile with an ephemeral free port so Runtime.Start() never collides.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	freePort := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	if _, err := desktop.InitializeProfile(paths, "127.0.0.1"); err != nil {
		t.Fatal(err)
	}
	rawCfg, err := os.ReadFile(paths.Config)
	if err != nil {
		t.Fatal(err)
	}
	updatedCfg := strings.Replace(string(rawCfg), "port: "+strconv.Itoa(desktop.DefaultPort()), "port: "+strconv.Itoa(freePort), 1)
	if err := os.WriteFile(paths.Config, []byte(updatedCfg), 0o600); err != nil {
		t.Fatal(err)
	}

	rt, err := desktop.NewRuntimeWithOptions(desktop.RuntimeOptions{
		Paths:              paths,
		SkipEnsure:         true,
		DisableAgentDetect: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { rt.Shutdown() })

	srv, err := NewServer(ServerConfig{
		Version: "1.0.5",
		Mode:    desktop.RuntimeModeHeadless,
		Runtime: rt,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Close(context.Background()) })

	disc, err := srv.Discovery()
	if err != nil {
		t.Fatal(err)
	}

	// Mismatched appName must be rejected by ProbeLive.
	wrongApp := disc
	wrongApp.AppName = "other-app"
	if err := desktop.WriteRuntimeDiscovery(paths, wrongApp); err != nil {
		t.Fatal(err)
	}
	if _, _, err := ProbeLive(context.Background(), paths); !errors.Is(err, ErrControlUnavailable) {
		t.Fatalf("ProbeLive(wrong appName) err = %v, want ErrControlUnavailable", err)
	}

	// Mismatched host must be rejected by ProbeLive.
	wrongHost := disc
	wrongHost.Host = disc.Host + "-other-host"
	if err := desktop.WriteRuntimeDiscovery(paths, wrongHost); err != nil {
		t.Fatal(err)
	}
	if _, _, err := ProbeLive(context.Background(), paths); !errors.Is(err, ErrControlUnavailable) {
		t.Fatalf("ProbeLive(wrong host) err = %v, want ErrControlUnavailable", err)
	}

	// Valid runtime.json connects cleanly via ProbeLive.
	if err := desktop.WriteRuntimeDiscovery(paths, disc); err != nil {
		t.Fatal(err)
	}
	client, status, err := ProbeLive(context.Background(), paths)
	if err != nil {
		t.Fatalf("ProbeLive(valid) error = %v", err)
	}
	defer client.CloseIdleConnections()

	if status.AppName != desktop.AppName() || status.Version != "1.0.5" || status.Mode != desktop.RuntimeModeHeadless {
		t.Fatalf("unexpected initial status: %+v", status)
	}
	if !status.Initialized || status.ProxyRunning || status.Counts.ClientKeys != 1 || !status.Capabilities.CanControlService {
		t.Fatalf("unexpected initial status fields: %+v", status)
	}

	// Start proxy via Tier 1 IPC.
	started, err := client.StartService(context.Background())
	if err != nil {
		t.Fatalf("StartService() error = %v", err)
	}
	if !started.ProxyRunning || started.ProxyAddr != "http://127.0.0.1:"+strconv.Itoa(freePort) {
		t.Fatalf("started status = %+v", started)
	}

	// Restart proxy via Tier 1 IPC.
	restarted, err := client.RestartService(context.Background())
	if err != nil {
		t.Fatalf("RestartService() error = %v", err)
	}
	if !restarted.ProxyRunning {
		t.Fatalf("expected running after restart: %+v", restarted)
	}

	// PortFix via Tier 1 IPC switches to a new port and keeps proxy running.
	fixed, err := client.PortFix(context.Background())
	if err != nil {
		t.Fatalf("PortFix() error = %v", err)
	}
	if !fixed.ProxyRunning || fixed.Port == freePort || fixed.ProxyAddr == started.ProxyAddr {
		t.Fatalf("PortFix() did not switch port: before=%d after=%+v", freePort, fixed)
	}

	// Stop proxy via Tier 1 IPC.
	stopped, err := client.StopService(context.Background())
	if err != nil {
		t.Fatalf("StopService() error = %v", err)
	}
	if stopped.ProxyRunning || stopped.ProxyAddr != "" {
		t.Fatalf("expected stopped status, got %+v", stopped)
	}

	// Second StopService returns structured SERVICE_NOT_RUNNING AppError.
	if _, err := client.StopService(context.Background()); err == nil {
		t.Fatal("expected SERVICE_NOT_RUNNING on second stop")
	} else {
		var appErr *desktop.AppError
		if !errors.As(err, &appErr) || appErr.Code != desktop.ErrCodeServiceNotRunning {
			t.Fatalf("second StopService err = %#v, want SERVICE_NOT_RUNNING", err)
		}
	}

	// Verify StatusPayload separates process-overridden bound ProxyAddr from config.yaml SavedAddress.
	overrideLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	overridePort := overrideLn.Addr().(*net.TCPAddr).Port
	_ = overrideLn.Close()
	t.Setenv(desktop.EnvPortKey, strconv.Itoa(overridePort))
	overridden, err := client.StartService(context.Background())
	if err != nil {
		t.Fatalf("StartService(with AKPROXY_PORT) error = %v", err)
	}
	if !overridden.ProxyRunning || overridden.ProxyAddr != "http://127.0.0.1:"+strconv.Itoa(overridePort) {
		t.Fatalf("overridden ProxyAddr = %q, want :%d", overridden.ProxyAddr, overridePort)
	}
	if overridden.SavedAddress == overridden.ProxyAddr {
		t.Fatalf("SavedAddress %q should remain config.yaml's persisted port, not process override %q", overridden.SavedAddress, overridden.ProxyAddr)
	}
	if _, err := client.StopService(context.Background()); err != nil {
		t.Fatalf("final StopService() error = %v", err)
	}
}
