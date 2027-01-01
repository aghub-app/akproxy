package desktop

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

func newTestDrainRuntime(t *testing.T, hook func(*gin.Engine)) (*Runtime, string) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	root := t.TempDir()
	paths := ResolveDir(root)
	if err := os.MkdirAll(paths.Auth, 0o700); err != nil {
		t.Fatal(err)
	}
	body := strings.Replace(defaultConfig(paths.Auth, "sk-drain-test"), "port: "+strconv.Itoa(DefaultPort()), "port: "+strconv.Itoa(port), 1)
	if err := os.WriteFile(paths.Config, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}

	rt := &Runtime{
		paths:           paths,
		emit:            func(string, any) {},
		extraRouterHook: hook,
		drainTimeout:    5 * time.Second,
	}
	if err := rt.Start(); err != nil {
		t.Fatalf("Runtime.Start() error = %v", err)
	}
	t.Cleanup(func() { rt.Shutdown() })
	return rt, "http://127.0.0.1:" + strconv.Itoa(port)
}

func TestServeDrainBudgetOnlyChangesRuntimeProjection(t *testing.T) {
	paths := ResolveDir(t.TempDir())
	saved := defaultConfig(paths.Auth, "sk-drain-test") + "shutdown-timeout: 12\n"
	if err := os.WriteFile(paths.Config, []byte(saved), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		budget time.Duration
		want   int
	}{{0, 12}, {1500 * time.Millisecond, 2}, {0, 12}} {
		rt := &Runtime{paths: paths, drainTimeout: tc.budget}
		_, cfg, err := rt.project(apiSourcesFile{})
		if err != nil {
			t.Fatal(err)
		}
		if cfg.ShutdownTimeoutSeconds != tc.want {
			t.Fatalf("drain %s: SDK timeout = %d, want %d", tc.budget, cfg.ShutdownTimeoutSeconds, tc.want)
		}
	}
	if got, err := os.ReadFile(paths.Config); err != nil || string(got) != saved {
		t.Fatalf("saved config changed during projection: %v", err)
	}
}

func TestRuntimeHealthzDrainFlipAndInFlightCompletion(t *testing.T) {
	entered := make(chan struct{})
	release := make(chan struct{})

	rt, baseURL := newTestDrainRuntime(t, func(engine *gin.Engine) {
		engine.GET("/_test/inflight", func(c *gin.Context) {
			close(entered)
			<-release
			c.String(http.StatusOK, "finished-cleanly")
		})
	})

	client := &http.Client{Timeout: 5 * time.Second}

	// Normal /healthz returns 200 {"status":"ok"}.
	resp, err := client.Get(baseURL + "/healthz")
	if err != nil {
		t.Fatalf("GET /healthz error = %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"ok"`) {
		t.Fatalf("normal GET /healthz = (%d, %q), want 200 ok", resp.StatusCode, string(body))
	}

	// Start an in-flight request and wait until the handler is active.
	type reqResult struct {
		status int
		body   string
		err    error
	}
	inFlightRes := make(chan reqResult, 1)
	go func() {
		r, err := client.Get(baseURL + "/_test/inflight")
		if err != nil {
			inFlightRes <- reqResult{err: err}
			return
		}
		b, readErr := io.ReadAll(r.Body)
		_ = r.Body.Close()
		inFlightRes <- reqResult{status: r.StatusCode, body: string(b), err: readErr}
	}()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for in-flight request to enter handler")
	}

	// Begin DrainAndStop with ample budget; it must flip /healthz to 503 immediately and wait for in-flight.
	drainDone := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		drainDone <- rt.DrainAndStop(ctx)
	}()

	// Poll briefly until draining flag is visible and assert /healthz returns 503 {"status":"draining"}.
	deadline := time.Now().Add(2 * time.Second)
	for !rt.IsDraining() && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if !rt.IsDraining() {
		t.Fatal("expected IsDraining() to be true")
	}

	hResp, err := client.Get(baseURL + "/healthz")
	if err != nil {
		t.Fatalf("draining GET /healthz error = %v", err)
	}
	hBody, _ := io.ReadAll(hResp.Body)
	_ = hResp.Body.Close()
	if hResp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("draining GET /healthz status = %d, want 503 (body=%s)", hResp.StatusCode, string(hBody))
	}
	var payload map[string]string
	if err := json.Unmarshal(hBody, &payload); err != nil || payload["status"] != "draining" {
		t.Fatalf("draining GET /healthz body = %q, want {\"status\":\"draining\"}", string(hBody))
	}

	headResp, err := client.Head(baseURL + "/healthz")
	if err != nil {
		t.Fatalf("draining HEAD /healthz error = %v", err)
	}
	_ = headResp.Body.Close()
	if headResp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("draining HEAD /healthz status = %d, want 503", headResp.StatusCode)
	}

	// DrainAndStop must still be waiting while the in-flight request is blocked.
	select {
	case err := <-drainDone:
		t.Fatalf("DrainAndStop returned early before in-flight request finished: %v", err)
	case <-time.After(60 * time.Millisecond):
	}

	// Release in-flight request: client gets full 200 response and DrainAndStop completes cleanly.
	close(release)
	res := <-inFlightRes
	if res.err != nil || res.status != http.StatusOK || res.body != "finished-cleanly" {
		t.Fatalf("in-flight result = (%d, %q, %v), want 200 finished-cleanly", res.status, res.body, res.err)
	}
	if err := <-drainDone; err != nil {
		t.Fatalf("DrainAndStop() error = %v", err)
	}
	if status, err := rt.Status(); err != nil || status.Running {
		t.Fatalf("post-drain Status() = (%+v, %v), want running=false", status, err)
	}
	if rt.IsDraining() {
		t.Fatal("expected IsDraining() to reset after stop")
	}

	// Restarting after drain must serve /healthz 200 again.
	if err := rt.Start(); err != nil {
		t.Fatalf("Start() after drain error = %v", err)
	}
	resp2, err := client.Get(baseURL + "/healthz")
	if err != nil {
		t.Fatalf("restarted GET /healthz error = %v", err)
	}
	_ = resp2.Body.Close()
	if resp2.StatusCode != http.StatusOK {
		t.Fatalf("restarted GET /healthz status = %d, want 200", resp2.StatusCode)
	}
}

func TestRuntimeDrainAndStopRespectsContextDeadline(t *testing.T) {
	entered := make(chan struct{})
	unblock := make(chan struct{})
	t.Cleanup(func() { close(unblock) })

	rt, baseURL := newTestDrainRuntime(t, func(engine *gin.Engine) {
		engine.GET("/_test/stuck", func(c *gin.Context) {
			close(entered)
			select {
			case <-unblock:
			case <-c.Request.Context().Done():
			}
		})
	})

	go func() {
		client := &http.Client{Timeout: 5 * time.Second}
		resp, err := client.Get(baseURL + "/_test/stuck")
		if err == nil {
			_ = resp.Body.Close()
		}
	}()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for stuck request")
	}

	start := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	if err := rt.DrainAndStop(ctx); err != nil {
		t.Fatalf("DrainAndStop(short deadline) error = %v", err)
	}
	elapsed := time.Since(start)
	if elapsed < 120*time.Millisecond {
		t.Fatalf("DrainAndStop stopped too early (%v), did not wait for drain budget", elapsed)
	}
	if status, err := rt.Status(); err != nil || status.Running {
		t.Fatalf("expected proxy stopped after deadline, got %+v, %v", status, err)
	}
}

func TestRuntimeShutdownHooksOrder(t *testing.T) {
	root := t.TempDir()
	paths := ResolveDir(root)
	if _, err := InitializeProfile(paths, "127.0.0.1"); err != nil {
		t.Fatal(err)
	}
	rt, err := NewRuntimeWithOptions(RuntimeOptions{
		Paths:              paths,
		SkipEnsure:         true,
		DisableAgentDetect: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	var events []string
	rt.OnBeforeShutdown(func() { events = append(events, "before-1") })
	rt.OnBeforeShutdown(func() { events = append(events, "before-2") })
	rt.OnAfterShutdown(func() { events = append(events, "after-1") })
	rt.OnAfterShutdown(func() { events = append(events, "after-2") })
	rt.Shutdown()
	want := "before-2,before-1,after-2,after-1"
	if got := strings.Join(events, ","); got != want {
		t.Fatalf("shutdown hook order = %q, want %q", got, want)
	}
	// Second Shutdown must not re-fire hooks.
	events = nil
	rt.Shutdown()
	if len(events) != 0 {
		t.Fatalf("second Shutdown re-fired hooks: %v", events)
	}
	if filepath.Clean(rt.Paths().Root) != filepath.Clean(root) {
		t.Fatalf("rt.Paths().Root = %q, want %q", rt.Paths().Root, root)
	}
}

func TestRuntimeStartFailsDeterministicallyOnBusyPort(t *testing.T) {
	newBusyRuntime := func(t *testing.T, port int) *Runtime {
		t.Helper()
		root := t.TempDir()
		paths := ResolveDir(root)
		if err := os.MkdirAll(paths.Auth, 0o700); err != nil {
			t.Fatal(err)
		}
		body := strings.Replace(defaultConfig(paths.Auth, "sk-busy-port"), "port: "+strconv.Itoa(DefaultPort()), "port: "+strconv.Itoa(port), 1)
		if err := os.WriteFile(paths.Config, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		rt := &Runtime{paths: paths, emit: func(string, any) {}}
		t.Cleanup(func() { rt.Shutdown() })
		return rt
	}

	t.Run("raw non-accepting TCP listener", func(t *testing.T) {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer ln.Close()
		port := ln.Addr().(*net.TCPAddr).Port

		rt := newBusyRuntime(t, port)
		err = rt.Start()
		if err == nil {
			t.Fatal("Start() succeeded on a port occupied by a raw TCP listener, want PORT_IN_USE")
		}
		appErr := ClassifyError(err)
		if appErr.Code != ErrCodePortInUse || appErr.Fix != FixSwitchFreePort {
			t.Fatalf("Start() error = %+v, want PORT_IN_USE with FixSwitchFreePort", appErr)
		}
		if st, stErr := rt.Status(); stErr != nil || st.Running {
			t.Fatalf("Status() after failed start = (%+v, %v), want running=false", st, stErr)
		}
	})

	t.Run("foreign HTTP server serving /healthz 200", func(t *testing.T) {
		foreign := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/healthz" {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(`{"status":"ok"}`))
				return
			}
			w.WriteHeader(http.StatusNotFound)
		}))
		defer foreign.Close()
		port := foreign.Listener.Addr().(*net.TCPAddr).Port

		rt := newBusyRuntime(t, port)
		err := rt.Start()
		if err == nil {
			t.Fatal("Start() succeeded on a port occupied by a foreign /healthz server, want PORT_IN_USE")
		}
		appErr := ClassifyError(err)
		if appErr.Code != ErrCodePortInUse || appErr.Fix != FixSwitchFreePort {
			t.Fatalf("Start() error = %+v, want PORT_IN_USE with FixSwitchFreePort", appErr)
		}
		if st, stErr := rt.Status(); stErr != nil || st.Running {
			t.Fatalf("Status() after failed start = (%+v, %v), want running=false", st, stErr)
		}
	})
}

func TestRuntimeRejectsControlMutationsWhileDraining(t *testing.T) {
	entered := make(chan struct{})
	release := make(chan struct{})

	rt, baseURL := newTestDrainRuntime(t, func(engine *gin.Engine) {
		engine.GET("/_test/drain-guard", func(c *gin.Context) {
			close(entered)
			<-release
			c.String(http.StatusOK, "still-intact")
		})
	})

	inFlight := make(chan error, 1)
	go func() {
		client := &http.Client{Timeout: 5 * time.Second}
		resp, err := client.Get(baseURL + "/_test/drain-guard")
		if err != nil {
			inFlight <- err
			return
		}
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK || string(body) != "still-intact" {
			inFlight <- io.ErrUnexpectedEOF
			return
		}
		inFlight <- nil
	}()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for in-flight request")
	}

	drainDone := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		drainDone <- rt.DrainAndStop(ctx)
	}()

	deadline := time.Now().Add(2 * time.Second)
	for !rt.IsDraining() && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if !rt.IsDraining() {
		t.Fatal("expected IsDraining() to be true")
	}

	assertDrainingErr := func(name string, err error) {
		t.Helper()
		if err == nil {
			t.Fatalf("%s succeeded while draining, want ErrCodeAppNotReady", name)
		}
		if code := ClassifyError(err).Code; code != ErrCodeAppNotReady {
			t.Fatalf("%s code = %q, want %q", name, code, ErrCodeAppNotReady)
		}
	}

	assertDrainingErr("Start", rt.Start())
	assertDrainingErr("Stop", rt.Stop())
	assertDrainingErr("Restart", rt.Restart())
	assertDrainingErr("EnsureRunning", rt.EnsureRunning())
	_, portErr := rt.SwitchToAvailablePort()
	assertDrainingErr("SwitchToAvailablePort", portErr)

	// Draining flag must still be set and in-flight request must finish cleanly.
	if !rt.IsDraining() {
		t.Fatal("concurrent control mutation cleared draining flag")
	}
	close(release)
	if err := <-inFlight; err != nil {
		t.Fatalf("in-flight request interrupted during drain: %v", err)
	}
	if err := <-drainDone; err != nil {
		t.Fatalf("DrainAndStop() error = %v", err)
	}
}
