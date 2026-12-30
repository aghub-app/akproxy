package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"akproxy/internal/control"
	"akproxy/internal/desktop"
)

func pickFreePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen free port: %v", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	return port
}

func TestInitCommand(t *testing.T) {
	t.Setenv("AKPROXY_LANG", "en")
	t.Setenv("AKPROXY_PORT", "")
	t.Setenv("AKPROXY_CONFIG_DIR", "")

	// 1. Flag validation failures leave empty dir untouched (exit 2, outcome: unchanged).
	badDir := t.TempDir()
	badPaths := desktop.ResolveDir(badDir)
	for _, args := range [][]string{
		{"init", "--migrate-lock", "--host", "127.0.0.1"},
		{"init", "--host", ""},
		{"init", "--host", "http://127.0.0.1"},
		{"init", "--host", "127.0.0.1:8317"},
		{"init", "--force-offline"},
	} {
		var out, errOut bytes.Buffer
		err := Execute(&out, &errOut, append([]string{"--json"}, args...), WithPaths(badPaths))
		if err == nil || ExitCode(err) != 2 || out.Len() != 0 {
			t.Fatalf("args=%v: err=%v exit=%d out=%q stderr=%q", args, err, ExitCode(err), out.String(), errOut.String())
		}
		var env errorEnvelope
		if uErr := json.Unmarshal(errOut.Bytes(), &env); uErr != nil || env.Error.Outcome != OutcomeUnchanged {
			t.Fatalf("args=%v invalid error envelope: %v raw=%q", args, uErr, errOut.String())
		}
		if entries, err := os.ReadDir(badDir); err != nil || len(entries) != 0 {
			t.Fatalf("args=%v mutated empty dir: entries=%v err=%v", args, entries, err)
		}
	}

	// 2. Empty Docker bind mount directory -> init --host 0.0.0.0 creates valid profile + ownershipProtocol=1.
	emptyMount := t.TempDir()
	mountPaths := desktop.ResolveDir(emptyMount)
	var out, errOut bytes.Buffer
	if err := Execute(&out, &errOut, []string{"init", "--host", "0.0.0.0", "--json"}, WithPaths(mountPaths)); err != nil {
		t.Fatalf("init on empty mount failed: %v (stderr=%q)", err, errOut.String())
	}
	if errOut.Len() != 0 {
		t.Fatalf("init --json stderr = %q", errOut.String())
	}
	var dto InitDTO
	if err := json.Unmarshal(out.Bytes(), &dto); err != nil {
		t.Fatalf("decode InitDTO: %v\n%s", err, out.String())
	}
	if dto.SchemaVersion != 1 || !dto.Initialized || !dto.Created || dto.Migrated || dto.OwnershipProtocol != 1 || dto.Host != "0.0.0.0" {
		t.Fatalf("unexpected InitDTO: %+v", dto)
	}
	cfgBefore, err := desktop.ReadConfigQuiet(mountPaths.Config)
	if err != nil || len(cfgBefore.APIKeys) == 0 {
		t.Fatalf("config after init invalid: cfg=%+v err=%v", cfgBefore, err)
	}
	origKey := cfgBefore.APIKeys[0]

	// 3. Re-running init on valid profile is idempotent and preserves existing client keys.
	out.Reset()
	errOut.Reset()
	if err := Execute(&out, &errOut, []string{"init", "--json"}, WithPaths(mountPaths)); err != nil {
		t.Fatalf("idempotent init failed: %v (stderr=%q)", err, errOut.String())
	}
	dto = InitDTO{}
	if err := json.Unmarshal(out.Bytes(), &dto); err != nil || !dto.Initialized || dto.Created || dto.OwnershipProtocol != 1 {
		t.Fatalf("idempotent InitDTO = %+v err=%v", dto, err)
	}
	cfgAfter, err := desktop.ReadConfigQuiet(mountPaths.Config)
	if err != nil || len(cfgAfter.APIKeys) == 0 || cfgAfter.APIKeys[0] != origKey {
		t.Fatalf("idempotent init altered client key!")
	}

	// 4. Corrupt config.yaml MUST NOT be overwritten; returns CONFIG_READ_FAILED (exit 1).
	corruptRoot := t.TempDir()
	corruptPaths := desktop.ResolveDir(corruptRoot)
	corruptBody := ":\n  - invalid: [yaml\n"
	if err := os.WriteFile(corruptPaths.Config, []byte(corruptBody), 0o600); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	errOut.Reset()
	err = Execute(&out, &errOut, []string{"--json", "init"}, WithPaths(corruptPaths))
	if err == nil || ExitCode(err) != 1 || out.Len() != 0 {
		t.Fatalf("corrupt init: err=%v exit=%d out=%q stderr=%q", err, ExitCode(err), out.String(), errOut.String())
	}
	var env errorEnvelope
	if uErr := json.Unmarshal(errOut.Bytes(), &env); uErr != nil || env.Error.Code != string(desktop.ErrCodeConfigRead) || env.Error.Outcome != OutcomeUnchanged {
		t.Fatalf("corrupt init envelope = %+v err=%v raw=%q", env, uErr, errOut.String())
	}
	gotCorrupt, err := os.ReadFile(corruptPaths.Config)
	if err != nil || string(gotCorrupt) != corruptBody {
		t.Fatalf("corrupt config.yaml was modified! got=%q", gotCorrupt)
	}

	// 5. --migrate-lock on uninitialized custom dir -> CONFIG_NOT_INITIALIZED (exit 2, zero files).
	uninitCustom := t.TempDir()
	out.Reset()
	errOut.Reset()
	err = Execute(&out, &errOut, []string{"--config-dir", uninitCustom, "--json", "init", "--migrate-lock"})
	if err == nil || ExitCode(err) != 2 || out.Len() != 0 {
		t.Fatalf("migrate uninit: err=%v exit=%d out=%q stderr=%q", err, ExitCode(err), out.String(), errOut.String())
	}
	env = errorEnvelope{}
	if uErr := json.Unmarshal(errOut.Bytes(), &env); uErr != nil || env.Error.Code != string(ErrCodeConfigNotInitialized) || env.Error.Outcome != OutcomeUnchanged {
		t.Fatalf("migrate uninit envelope = %+v raw=%q", env, errOut.String())
	}
	if entries, err := os.ReadDir(uninitCustom); err != nil || len(entries) != 0 {
		t.Fatalf("migrate uninit created files: %v", entries)
	}

	// 6. --migrate-lock on legacy valid profile writes profile.json (ownershipProtocol=1).
	legacyPaths := setupIsolatedProfile(t, 8317, []string{"sk-legacy-key-111111"}, nil)
	if proto, err := desktop.ReadOwnershipProtocol(legacyPaths); err != nil || proto != 0 {
		t.Fatalf("legacy profile before migrate should have proto=0, got %d err=%v", proto, err)
	}
	out.Reset()
	errOut.Reset()
	if err := Execute(&out, &errOut, []string{"init", "--migrate-lock", "--json"}, WithPaths(legacyPaths)); err != nil {
		t.Fatalf("init --migrate-lock failed: %v (stderr=%q)", err, errOut.String())
	}
	dto = InitDTO{}
	if err := json.Unmarshal(out.Bytes(), &dto); err != nil || !dto.Migrated || dto.Created || dto.OwnershipProtocol != 1 {
		t.Fatalf("migrate InitDTO = %+v err=%v", dto, err)
	}
	if proto, err := desktop.ReadOwnershipProtocol(legacyPaths); err != nil || proto != 1 {
		t.Fatalf("legacy profile after migrate proto=%d err=%v", proto, err)
	}

	// 7. Held .akproxy.lock causes CLI_DAEMON_CONFLICT on both `init` and `init --migrate-lock`.
	heldLock, err := desktop.AcquireProfileLock(legacyPaths.Root)
	if err != nil {
		t.Fatalf("acquire lock: %v", err)
	}
	t.Cleanup(func() { _ = heldLock.Release() })
	for _, args := range [][]string{{"init"}, {"init", "--migrate-lock"}} {
		out.Reset()
		errOut.Reset()
		err := Execute(&out, &errOut, append([]string{"--json"}, args...), WithPaths(legacyPaths))
		if err == nil || ExitCode(err) != 1 || out.Len() != 0 {
			t.Fatalf("locked %v: err=%v exit=%d out=%q stderr=%q", args, err, ExitCode(err), out.String(), errOut.String())
		}
		env = errorEnvelope{}
		if uErr := json.Unmarshal(errOut.Bytes(), &env); uErr != nil || env.Error.Code != string(ErrCodeCLIDaemonConflict) || env.Error.Outcome != OutcomeUnchanged {
			t.Fatalf("locked %v envelope = %+v raw=%q", args, env, errOut.String())
		}
	}
	_ = heldLock.Release()
}

func TestLocalIPCBackendDiscoveryAndLifecycleCommands(t *testing.T) {
	t.Setenv("AKPROXY_LANG", "en")
	t.Setenv("AKPROXY_PORT", "")
	t.Setenv("AKPROXY_CLIENT_KEY", "")
	t.Setenv("AKPROXY_CONFIG_DIR", "")
	t.Setenv("AKPROXY_PUBLIC_URL", "")
	// Poison HTTP_PROXY to prove Tier 1 IPC and /healthz probes bypass env proxies.
	t.Setenv("HTTP_PROXY", "http://127.0.0.1:1")
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:1")

	savedPort := pickFreePort(t)
	paths := setupIsolatedProfile(t, savedPort, []string{"sk-ipc-client-key-0001"}, nil)
	if err := desktop.WriteOwnershipProtocol(paths); err != nil {
		t.Fatal(err)
	}

	rt, err := desktop.NewRuntimeWithOptions(desktop.RuntimeOptions{
		Paths:              paths,
		SkipEnsure:         true,
		DisableAgentDetect: true,
		PublicURL:          "https://edge.example.com/proxy",
	})
	if err != nil {
		t.Fatalf("NewRuntimeWithOptions: %v", err)
	}
	t.Cleanup(rt.Shutdown)

	if err := rt.Start(); err != nil {
		t.Fatalf("rt.Start: %v", err)
	}

	ctrlSrv, err := control.NewServer(control.ServerConfig{
		Version: "1.9.0",
		Mode:    desktop.RuntimeModeHeadless,
		Runtime: rt,
	})
	if err != nil {
		t.Fatalf("control.NewServer: %v", err)
	}
	disc, err := ctrlSrv.Discovery()
	if err != nil {
		t.Fatalf("ctrlSrv.Discovery: %v", err)
	}
	if err := desktop.WriteRuntimeDiscovery(paths, disc); err != nil {
		t.Fatalf("WriteRuntimeDiscovery: %v", err)
	}
	t.Cleanup(func() {
		closeCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = ctrlSrv.Close(closeCtx)
		cancel()
		_ = desktop.RemoveRuntimeDiscoveryIfMine(paths, disc)
	})

	// 1. status --json discovers Tier 1 localIPCBackend.
	var out, errOut bytes.Buffer
	if err := Execute(&out, &errOut, []string{"status", "--json"}, WithPaths(paths)); err != nil {
		t.Fatalf("status --json failed: %v (stderr=%q)", err, errOut.String())
	}
	var stDTO StatusDTO
	if err := json.Unmarshal(out.Bytes(), &stDTO); err != nil {
		t.Fatalf("decode StatusDTO: %v\n%s", err, out.String())
	}
	wantAddr := fmt.Sprintf("http://127.0.0.1:%d", savedPort)
	if stDTO.BackendMode != BackendModeLocalIPC || !stDTO.Capabilities.CanControlService || !stDTO.ProxyRunning ||
		stDTO.BoundAddress != wantAddr || stDTO.PublicURL != "https://edge.example.com/proxy" {
		t.Fatalf("unexpected live StatusDTO: %+v", stDTO)
	}

	// 2. doctor --offline MUST skip ProbeLive completely.
	prevProbe := probeLiveControl
	var probeCalls atomic.Int32
	probeLiveControl = func(ctx context.Context, p desktop.Paths) (*control.Client, *control.StatusPayload, error) {
		probeCalls.Add(1)
		return prevProbe(ctx, p)
	}
	t.Cleanup(func() { probeLiveControl = prevProbe })

	out.Reset()
	errOut.Reset()
	if err := Execute(&out, &errOut, []string{"doctor", "--offline", "--json"}, WithPaths(paths)); err != nil {
		t.Fatalf("doctor --offline failed: %v (stderr=%q)", err, errOut.String())
	}
	if probeCalls.Load() != 0 {
		t.Fatalf("doctor --offline invoked ProbeLive %d times, want 0", probeCalls.Load())
	}

	// 3. connect & env pick up live publicUrl from Tier 1 host.
	out.Reset()
	errOut.Reset()
	if err := Execute(&out, &errOut, []string{"connect", "--json"}, WithPaths(paths)); err != nil {
		t.Fatalf("connect --json failed: %v (stderr=%q)", err, errOut.String())
	}
	var connDTO ConnectDTO
	if err := json.Unmarshal(out.Bytes(), &connDTO); err != nil || connDTO.PublicURL != "https://edge.example.com/proxy" || connDTO.BaseURL != "https://edge.example.com/proxy/v1" {
		t.Fatalf("connect live DTO = %+v err=%v", connDTO, err)
	}

	// 4. healthcheck discovers live proxy via Tier 1 control plane.
	out.Reset()
	errOut.Reset()
	if err := Execute(&out, &errOut, []string{"healthcheck", "--json"}, WithPaths(paths)); err != nil {
		t.Fatalf("healthcheck --json failed: %v (stderr=%q)", err, errOut.String())
	}
	var hcDTO HealthcheckDTO
	if err := json.Unmarshal(out.Bytes(), &hcDTO); err != nil || !hcDTO.Healthy || hcDTO.URL != wantAddr+"/healthz" {
		t.Fatalf("live healthcheck DTO = %+v err=%v", hcDTO, err)
	}

	// 5. stop gate: non-TTY without --yes -> CLI_CONFIRM_REQUIRED (exit 2, unchanged).
	out.Reset()
	errOut.Reset()
	err = Execute(&out, &errOut, []string{"stop"}, WithPaths(paths), WithIsTerminal(func() bool { return false }))
	if err == nil || ExitCode(err) != 2 || out.Len() != 0 || !strings.Contains(errOut.String(), string(ErrCodeCLIConfirmRequired)) {
		t.Fatalf("stop non-TTY without --yes: err=%v exit=%d out=%q stderr=%q", err, ExitCode(err), out.String(), errOut.String())
	}

	// 5b. stop --json without --yes even on TTY -> CLI_CONFIRM_REQUIRED (exit 2, unchanged).
	out.Reset()
	errOut.Reset()
	err = Execute(&out, &errOut, []string{"stop", "--json"}, WithPaths(paths), WithIsTerminal(func() bool { return true }))
	if err == nil || ExitCode(err) != 2 || out.Len() != 0 {
		t.Fatalf("stop --json without --yes: err=%v exit=%d out=%q stderr=%q", err, ExitCode(err), out.String(), errOut.String())
	}
	var env errorEnvelope
	if uErr := json.Unmarshal(errOut.Bytes(), &env); uErr != nil || env.Error.Code != string(ErrCodeCLIConfirmRequired) || env.Error.Outcome != OutcomeUnchanged {
		t.Fatalf("stop --json error envelope = %+v raw=%q", env, errOut.String())
	}

	// 5c. stop on TTY with "n\n" -> prompt goes strictly to stderr, stdout empty, exit 130, proxy still running.
	out.Reset()
	errOut.Reset()
	err = Execute(&out, &errOut, []string{"stop"}, WithPaths(paths), WithIsTerminal(func() bool { return true }), WithStdin(strings.NewReader("n\n")))
	if err == nil || ExitCode(err) != 130 || out.Len() != 0 || !strings.Contains(errOut.String(), "[y/N]") {
		t.Fatalf("stop TTY decline: err=%v exit=%d out=%q stderr=%q", err, ExitCode(err), out.String(), errOut.String())
	}
	if _, running := rt.BoundListen(); !running {
		t.Fatal("proxy stopped despite declined confirmation!")
	}

	// 5d. stop on TTY with "y\n" -> stops proxy cleanly!
	out.Reset()
	errOut.Reset()
	if err := Execute(&out, &errOut, []string{"stop"}, WithPaths(paths), WithIsTerminal(func() bool { return true }), WithStdin(strings.NewReader("y\n"))); err != nil {
		t.Fatalf("stop TTY confirm failed: %v (stderr=%q)", err, errOut.String())
	}
	if !strings.Contains(errOut.String(), "[y/N]") || !strings.Contains(out.String(), "stopped") {
		t.Fatalf("stop TTY confirm output: out=%q err=%q", out.String(), errOut.String())
	}
	if _, running := rt.BoundListen(); running {
		t.Fatal("proxy still running after confirmed stop!")
	}

	// 6. start --timeout without --wait rejected (exit 2); start --wait --timeout 5s --json starts and waits!
	out.Reset()
	errOut.Reset()
	if err := Execute(&out, &errOut, []string{"start", "--timeout", "5s"}, WithPaths(paths)); err == nil || ExitCode(err) != 2 {
		t.Fatalf("start --timeout without --wait should fail exit 2: err=%v exit=%d", err, ExitCode(err))
	}
	out.Reset()
	errOut.Reset()
	if err := Execute(&out, &errOut, []string{"start", "--wait", "--timeout", "10s", "--json"}, WithPaths(paths)); err != nil {
		t.Fatalf("start --wait --json failed: %v (stderr=%q)", err, errOut.String())
	}
	var actDTO ServiceActionDTO
	if err := json.Unmarshal(out.Bytes(), &actDTO); err != nil || actDTO.Action != "start" || !actDTO.Running || !actDTO.Waited || actDTO.Healthy == nil || !*actDTO.Healthy {
		t.Fatalf("start ServiceActionDTO = %+v err=%v", actDTO, err)
	}

	// 7. restart --wait --json restarts cleanly.
	out.Reset()
	errOut.Reset()
	if err := Execute(&out, &errOut, []string{"restart", "--wait", "--json"}, WithPaths(paths)); err != nil {
		t.Fatalf("restart --wait --json failed: %v (stderr=%q)", err, errOut.String())
	}
	actDTO = ServiceActionDTO{}
	if err := json.Unmarshal(out.Bytes(), &actDTO); err != nil || actDTO.Action != "restart" || !actDTO.Running || !actDTO.Waited || actDTO.Healthy == nil || !*actDTO.Healthy {
		t.Fatalf("restart ServiceActionDTO = %+v err=%v", actDTO, err)
	}

	// 8. port-fix --json switches to a different available port and restarts proxy!
	out.Reset()
	errOut.Reset()
	if err := Execute(&out, &errOut, []string{"port-fix", "--json"}, WithPaths(paths)); err != nil {
		t.Fatalf("port-fix --json failed: %v (stderr=%q)", err, errOut.String())
	}
	actDTO = ServiceActionDTO{}
	if err := json.Unmarshal(out.Bytes(), &actDTO); err != nil || actDTO.Action != "port-fix" || !actDTO.Running || actDTO.Port == 0 || actDTO.Port == savedPort {
		t.Fatalf("port-fix ServiceActionDTO = %+v (old port=%d) err=%v", actDTO, savedPort, err)
	}

	// 9. stop -y --json stops non-interactively!
	out.Reset()
	errOut.Reset()
	if err := Execute(&out, &errOut, []string{"-y", "stop", "--json"}, WithPaths(paths), WithIsTerminal(func() bool { return false })); err != nil {
		t.Fatalf("-y stop --json failed: %v (stderr=%q)", err, errOut.String())
	}
	actDTO = ServiceActionDTO{}
	if err := json.Unmarshal(out.Bytes(), &actDTO); err != nil || actDTO.Action != "stop" || actDTO.Running {
		t.Fatalf("stop -y ServiceActionDTO = %+v err=%v", actDTO, err)
	}
}

func TestProxyURLPrecedenceWithLiveTier1(t *testing.T) {
	t.Setenv("AKPROXY_LANG", "en")
	t.Setenv("AKPROXY_PORT", "")
	t.Setenv("AKPROXY_CLIENT_KEY", "")
	t.Setenv("AKPROXY_PUBLIC_URL", "")

	paths := setupIsolatedProfile(t, 18100, []string{"sk-prec-key-11111111"}, nil)

	prevProbe := probeLiveControl
	prevFetch := fetchModels
	prevStart := start
	t.Cleanup(func() {
		probeLiveControl = prevProbe
		fetchModels = prevFetch
		start = prevStart
	})

	// Mock Tier 1 host advertising wildcard 0.0.0.0 on live port 18200.
	probeLiveControl = func(context.Context, desktop.Paths) (*control.Client, *control.StatusPayload, error) {
		return &control.Client{}, &control.StatusPayload{
			AppName:      desktop.AppName(),
			Version:      "1.0.0",
			Initialized:  true,
			ConfigDir:    paths.Root,
			ProxyRunning: true,
			ProxyAddr:    "http://0.0.0.0:18200",
			Port:         18200,
			Capabilities: control.Capabilities{Mode: "local-ipc", CanControlService: true},
		}, nil
	}

	var seenAddr string
	fetchModels = func(address, apiKey string) ([]string, error) {
		seenAddr = address
		return []string{"claude-sonnet-4-6"}, nil
	}
	start = func(l Launch) error {
		if l.Dir != "" {
			_ = os.RemoveAll(l.Dir)
		}
		return nil
	}

	// 1. Live Tier 1 overrides config.yaml (18100 -> 18200, wildcard normalized to 127.0.0.1).
	var out, errOut bytes.Buffer
	if err := Execute(&out, &errOut, []string{"agent", "inspect", "claude", "--json"}, WithPaths(paths)); err != nil {
		t.Fatalf("agent inspect live failed: %v (stderr=%q)", err, errOut.String())
	}
	var insp AgentInspectDTO
	if err := json.Unmarshal(out.Bytes(), &insp); err != nil {
		t.Fatalf("decode AgentInspectDTO: %v", err)
	}
	if insp.Proxy.URL != "http://127.0.0.1:18200" || insp.Proxy.Source != "local-ipc" {
		t.Fatalf("live precedence got %+v, want 127.0.0.1:18200 from local-ipc", insp.Proxy)
	}

	// Launcher also uses live Tier 1 URL.
	seenAddr = ""
	out.Reset()
	errOut.Reset()
	if err := Execute(&out, &errOut, []string{"claude"}, WithPaths(paths)); err != nil {
		t.Fatalf("claude launcher live failed: %v (stderr=%q)", err, errOut.String())
	}
	if seenAddr != "http://127.0.0.1:18200" {
		t.Fatalf("launcher seenAddr = %q, want http://127.0.0.1:18200", seenAddr)
	}

	// 2. AKPROXY_PORT overrides live Tier 1.
	t.Setenv("AKPROXY_PORT", "18300")
	out.Reset()
	errOut.Reset()
	if err := Execute(&out, &errOut, []string{"agent", "inspect", "claude", "--json"}, WithPaths(paths)); err != nil {
		t.Fatalf("agent inspect env failed: %v", err)
	}
	insp = AgentInspectDTO{}
	if err := json.Unmarshal(out.Bytes(), &insp); err != nil || insp.Proxy.URL != "http://127.0.0.1:18300" || insp.Proxy.Source != "AKPROXY_PORT" {
		t.Fatalf("AKPROXY_PORT precedence got %+v", insp.Proxy)
	}

	// 3. --port overrides AKPROXY_PORT and live Tier 1.
	out.Reset()
	errOut.Reset()
	if err := Execute(&out, &errOut, []string{"--port", "18400", "agent", "inspect", "claude", "--json"}, WithPaths(paths)); err != nil {
		t.Fatalf("agent inspect --port failed: %v", err)
	}
	insp = AgentInspectDTO{}
	if err := json.Unmarshal(out.Bytes(), &insp); err != nil || insp.Proxy.URL != "http://127.0.0.1:18400" || insp.Proxy.Source != "--port" {
		t.Fatalf("--port precedence got %+v", insp.Proxy)
	}
}

func TestNoLiveHostLockConflictAndStaleDaemon(t *testing.T) {
	t.Setenv("AKPROXY_LANG", "en")
	t.Setenv("AKPROXY_PORT", "")
	t.Setenv("AKPROXY_CONFIG_DIR", "")

	// 1. Uninitialized dir with no live host -> SERVICE_NOT_RUNNING + actionable hint + zero disk writes!
	emptyDir := t.TempDir()
	emptyPaths := desktop.ResolveDir(emptyDir)
	for _, args := range [][]string{{"start"}, {"-y", "stop"}, {"restart"}, {"port-fix"}} {
		var out, errOut bytes.Buffer
		err := Execute(&out, &errOut, append([]string{"--json"}, args...), WithPaths(emptyPaths))
		if err == nil || ExitCode(err) != 1 || out.Len() != 0 {
			t.Fatalf("no-host %v: err=%v exit=%d out=%q stderr=%q", args, err, ExitCode(err), out.String(), errOut.String())
		}
		var env errorEnvelope
		if uErr := json.Unmarshal(errOut.Bytes(), &env); uErr != nil ||
			env.Error.Code != string(desktop.ErrCodeServiceNotRunning) ||
			env.Error.Outcome != OutcomeUnchanged ||
			!strings.Contains(env.Error.Hint, desktop.AppName()+" serve") {
			t.Fatalf("no-host %v envelope = %+v raw=%q", args, env, errOut.String())
		}
		if entries, err := os.ReadDir(emptyDir); err != nil || len(entries) != 0 {
			t.Fatalf("no-host %v wrote files into empty dir: %v", args, entries)
		}
	}

	// 2. Lock held without reachable runtime.json -> CLI_DAEMON_CONFLICT.
	lockedDir := t.TempDir()
	lockedPaths := desktop.ResolveDir(lockedDir)
	lock, err := desktop.AcquireProfileLock(lockedPaths.Root)
	if err != nil {
		t.Fatalf("AcquireProfileLock: %v", err)
	}
	t.Cleanup(func() { _ = lock.Release() })

	for _, args := range [][]string{{"start"}, {"-y", "stop"}, {"restart"}, {"port-fix"}} {
		var out, errOut bytes.Buffer
		err := Execute(&out, &errOut, append([]string{"--json"}, args...), WithPaths(lockedPaths))
		if err == nil || ExitCode(err) != 1 || out.Len() != 0 {
			t.Fatalf("locked %v: err=%v exit=%d out=%q stderr=%q", args, err, ExitCode(err), out.String(), errOut.String())
		}
		var env errorEnvelope
		if uErr := json.Unmarshal(errOut.Bytes(), &env); uErr != nil ||
			env.Error.Code != string(ErrCodeCLIDaemonConflict) ||
			env.Error.Outcome != OutcomeUnchanged {
			t.Fatalf("locked %v envelope = %+v raw=%q", args, env, errOut.String())
		}
	}
	_ = lock.Release()

	// 3. Stale daemon (HTTP server missing X-Akproxy-Control-Version header) -> CLI_STALE_DAEMON (exit 1, unchanged).
	staleSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Deliberately omit X-Akproxy-Control-Version to trigger control.ErrStaleDaemon.
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{}`)
	}))
	t.Cleanup(staleSrv.Close)

	stalePaths := setupIsolatedProfile(t, 8317, []string{"sk-stale-key-111111"}, nil)
	disc, err := desktop.NewRuntimeDiscovery("0.1.0", desktop.RuntimeModeHeadless, staleSrv.Listener.Addr().String(), "stale-token")
	if err != nil {
		t.Fatal(err)
	}
	if err := desktop.WriteRuntimeDiscovery(stalePaths, disc); err != nil {
		t.Fatal(err)
	}

	for _, args := range [][]string{
		{"status"},
		{"doctor"},
		{"models"},
		{"agent", "inspect", "claude"},
		{"connect"},
		{"env"},
		{"healthcheck"},
		{"start"},
		{"-y", "stop"},
		{"restart"},
		{"port-fix"},
		{"claude"},
	} {
		var out, errOut bytes.Buffer
		execArgs := args
		if args[0] != "claude" {
			execArgs = append([]string{"--json"}, args...)
		}
		err := Execute(&out, &errOut, execArgs, WithPaths(stalePaths))
		if err == nil || ExitCode(err) != 1 || out.Len() != 0 {
			t.Fatalf("stale %v: err=%v exit=%d out=%q stderr=%q", args, err, ExitCode(err), out.String(), errOut.String())
		}
		if args[0] == "claude" {
			if !strings.Contains(errOut.String(), string(ErrCodeCLIStaleDaemon)) {
				t.Fatalf("stale claude stderr = %q", errOut.String())
			}
			continue
		}
		var env errorEnvelope
		if uErr := json.Unmarshal(errOut.Bytes(), &env); uErr != nil ||
			env.Error.Code != string(ErrCodeCLIStaleDaemon) ||
			env.Error.Outcome != OutcomeUnchanged {
			t.Fatalf("stale %v envelope = %+v raw=%q", args, env, errOut.String())
		}
	}
}

func TestServeLifecycleE2E(t *testing.T) {
	t.Setenv("AKPROXY_LANG", "en")
	t.Setenv("AKPROXY_PORT", "")
	t.Setenv("AKPROXY_DRAIN", "")
	t.Setenv("AKPROXY_HOST", "")
	t.Setenv("AKPROXY_PUBLIC_URL", "")
	t.Setenv("AKPROXY_CONFIG_DIR", "")
	t.Setenv("KUBERNETES_SERVICE_HOST", "10.96.0.1") // Must NOT trigger hidden drain magic.

	// 1. Pre-flight flag validation rejects bad inputs BEFORE lock or disk writes (zero secret echo).
	emptyDir := t.TempDir()
	for _, args := range [][]string{
		{"--config-dir", emptyDir, "serve", "--host", "http://bad"},
		{"--config-dir", emptyDir, "serve", "--drain", "0s"},
		{"--config-dir", emptyDir, "serve", "--drain", "not-a-dur"},
		{"--config-dir", emptyDir, "serve", "--public-url", "https://alice:topsecretpass@example.com/v1"},
		{"--config-dir", emptyDir, "serve", "--public-url", "ftp://example.com"},
	} {
		var out, errOut bytes.Buffer
		err := Execute(&out, &errOut, append([]string{"--json"}, args...))
		if err == nil || ExitCode(err) != 2 || out.Len() != 0 {
			t.Fatalf("bad serve %v: err=%v exit=%d out=%q stderr=%q", args, err, ExitCode(err), out.String(), errOut.String())
		}
		if strings.Contains(errOut.String(), "topsecretpass") || strings.Contains(errOut.String(), "alice") {
			t.Fatalf("serve --public-url echoed secret input: %q", errOut.String())
		}
		if entries, err := os.ReadDir(emptyDir); err != nil || len(entries) != 0 {
			t.Fatalf("bad serve %v mutated dir: %v", args, entries)
		}
	}

	// 2. Uninitialized custom --config-dir without --init fails with CONFIG_NOT_INITIALIZED (exit 2, zero files).
	var out, errOut bytes.Buffer
	err := Execute(&out, &errOut, []string{"--json", "--config-dir", emptyDir, "serve"})
	if err == nil || ExitCode(err) != 2 || out.Len() != 0 {
		t.Fatalf("serve uninit custom dir: err=%v exit=%d out=%q stderr=%q", err, ExitCode(err), out.String(), errOut.String())
	}
	var env errorEnvelope
	if uErr := json.Unmarshal(errOut.Bytes(), &env); uErr != nil || env.Error.Code != string(ErrCodeConfigNotInitialized) || env.Error.Outcome != OutcomeUnchanged {
		t.Fatalf("serve uninit envelope = %+v raw=%q", env, errOut.String())
	}
	if entries, err := os.ReadDir(emptyDir); err != nil || len(entries) != 0 {
		t.Fatalf("serve uninit custom dir created files: %v", entries)
	}

	// 3. Full headless serve E2E: --init --port <freePort> --public-url ... --drain 2s.
	serveDir := t.TempDir()
	servePort := pickFreePort(t)
	serveCtx, cancelServe := context.WithCancel(context.Background())
	t.Cleanup(cancelServe)

	var serveOut, serveErr bytes.Buffer
	doneCh := make(chan error, 1)
	go func() {
		doneCh <- Execute(&serveOut, &serveErr, []string{
			"--config-dir", serveDir,
			"--port", strconv.Itoa(servePort),
			"serve",
			"--init",
			"--public-url", "https://proxy.example.com/gw/v1",
			"--drain", "2s",
		}, WithContext(serveCtx))
	}()

	// Wait until Tier 1 runtime.json is live and status reports local-ipc + proxyRunning.
	servePaths := desktop.ResolveDir(serveDir)
	deadline := time.Now().Add(15 * time.Second)
	var liveStatus StatusDTO
	ready := false
	for time.Now().Before(deadline) {
		select {
		case earlyErr := <-doneCh:
			t.Fatalf("serve exited early: err=%v stderr=%q", earlyErr, serveErr.String())
		default:
		}
		var stOut, stErr bytes.Buffer
		if err := Execute(&stOut, &stErr, []string{"--config-dir", serveDir, "status", "--json"}); err == nil {
			var parsed StatusDTO
			if json.Unmarshal(stOut.Bytes(), &parsed) == nil && parsed.BackendMode == BackendModeLocalIPC && parsed.ProxyRunning {
				liveStatus = parsed
				ready = true
				break
			}
		}
		time.Sleep(80 * time.Millisecond)
	}
	if !ready {
		cancelServe()
		<-doneCh
		t.Fatalf("timed out waiting for serve to become live (stderr=%q)", serveErr.String())
	}

	wantBound := fmt.Sprintf("http://127.0.0.1:%d", servePort)
	if liveStatus.BoundAddress != wantBound || liveStatus.PublicURL != "https://proxy.example.com/gw" || !liveStatus.Capabilities.CanControlService {
		t.Fatalf("unexpected serve liveStatus: %+v", liveStatus)
	}

	// Verify config.yaml retained default port (process-only --port did not rewrite config.yaml).
	savedCfg, err := desktop.ReadConfigQuiet(servePaths.Config)
	if err != nil {
		t.Fatalf("read saved config: %v", err)
	}
	if savedCfg.Port != desktop.DefaultPort() {
		t.Fatalf("serve --port rewrote config.yaml port=%d, want default %d", savedCfg.Port, desktop.DefaultPort())
	}

	// Verify .akproxy.lock is held while serve is running.
	if lock2, lockErr := desktop.AcquireProfileLock(serveDir); lockErr == nil {
		_ = lock2.Release()
		t.Fatal("expected .akproxy.lock to be held while serve is running")
	} else if !errors.Is(lockErr, desktop.ErrProfileLocked) {
		t.Fatalf("unexpected lock err while serve running: %v", lockErr)
	}

	// Verify second concurrent serve fails with CLI_DAEMON_CONFLICT.
	out.Reset()
	errOut.Reset()
	if err := Execute(&out, &errOut, []string{"--json", "--config-dir", serveDir, "serve"}); err == nil || ExitCode(err) != 1 || !strings.Contains(errOut.String(), string(ErrCodeCLIDaemonConflict)) {
		t.Fatalf("concurrent serve should fail CLI_DAEMON_CONFLICT: err=%v exit=%d stderr=%q", err, ExitCode(err), errOut.String())
	}

	// Verify healthcheck succeeds via Tier 1 live discovery.
	out.Reset()
	errOut.Reset()
	if err := Execute(&out, &errOut, []string{"--config-dir", serveDir, "healthcheck", "--json"}); err != nil {
		t.Fatalf("healthcheck against serve failed: %v (stderr=%q)", err, errOut.String())
	}

	// Verify runtime.json token does not appear in log or stderr.
	disc, exists, err := desktop.ReadRuntimeDiscovery(servePaths)
	if err != nil || !exists || disc.ControlToken == "" {
		t.Fatalf("ReadRuntimeDiscovery during serve: exists=%v err=%v", exists, err)
	}

	// Trigger graceful shutdown (SIGTERM / context cancel).
	cancelServe()
	select {
	case serveRunErr := <-doneCh:
		if serveRunErr != nil {
			t.Fatalf("serve graceful shutdown returned error: %v (stderr=%q)", serveRunErr, serveErr.String())
		}
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for serve graceful shutdown")
	}

	if serveOut.Len() != 0 {
		t.Fatalf("serve wrote to stdout: %q", serveOut.String())
	}
	if strings.Contains(serveErr.String(), disc.ControlToken) {
		t.Fatalf("serve stderr leaked control token!")
	}

	// Verify runtime.json was cleaned up and .akproxy.lock was released.
	if _, stillExists, err := desktop.ReadRuntimeDiscovery(servePaths); err != nil || stillExists {
		t.Fatalf("runtime.json should be removed after serve shutdown: exists=%v err=%v", stillExists, err)
	}
	lockAfter, err := desktop.AcquireProfileLock(serveDir)
	if err != nil {
		t.Fatalf(".akproxy.lock was not released after serve shutdown: %v", err)
	}
	_ = lockAfter.Release()

	// Verify log recorded startup + clean stop with zero secret leakage.
	out.Reset()
	errOut.Reset()
	if err := Execute(&out, &errOut, []string{"--config-dir", serveDir, "log", "-n", "20"}); err != nil {
		t.Fatalf("log after serve failed: %v (stderr=%q)", err, errOut.String())
	}
	if !strings.Contains(out.String(), "serve: started") || !strings.Contains(out.String(), "serve: stopped cleanly") {
		t.Fatalf("log missing serve lifecycle entries:\n%s", out.String())
	}
	if strings.Contains(out.String(), disc.ControlToken) {
		t.Fatal("log file leaked control token!")
	}
}

func TestLogAndLogsCommands(t *testing.T) {
	t.Setenv("AKPROXY_LANG", "en")
	t.Setenv("AKPROXY_CONFIG_DIR", "")

	// 1. Flag validation errors before touching disk (exit 2, unchanged, zero writes).
	emptyDir := t.TempDir()
	emptyPaths := desktop.ResolveDir(emptyDir)
	for _, args := range [][]string{
		{"log", "-n", "0"},
		{"log", "-n", "-5"},
		{"log", "-n", strconv.Itoa(desktop.MaxLogTailLines + 1)},
		{"log", "-n", "abc"},
		{"log", "--path", "-n", "10"},
		{"logs", "--path", "--lines", "5"},
	} {
		var out, errOut bytes.Buffer
		err := Execute(&out, &errOut, append([]string{"--json"}, args...), WithPaths(emptyPaths))
		if err == nil || ExitCode(err) != 2 || out.Len() != 0 {
			t.Fatalf("bad log args %v: err=%v exit=%d out=%q stderr=%q", args, err, ExitCode(err), out.String(), errOut.String())
		}
		if entries, err := os.ReadDir(emptyDir); err != nil || len(entries) != 0 {
			t.Fatalf("bad log args %v wrote files: %v", args, entries)
		}
	}

	// 2. Missing log file handled cleanly (exit 0, zero writes).
	wantPath := desktop.LogPath(emptyPaths)
	var out, errOut bytes.Buffer
	if err := Execute(&out, &errOut, []string{"log", "--path"}, WithPaths(emptyPaths)); err != nil {
		t.Fatalf("log --path failed: %v", err)
	}
	if strings.TrimSpace(out.String()) != wantPath || errOut.Len() != 0 {
		t.Fatalf("log --path = out:%q err:%q want:%q", out.String(), errOut.String(), wantPath)
	}

	out.Reset()
	errOut.Reset()
	if err := Execute(&out, &errOut, []string{"log", "--json"}, WithPaths(emptyPaths)); err != nil {
		t.Fatalf("log --json missing failed: %v", err)
	}
	var dto LogDTO
	if err := json.Unmarshal(out.Bytes(), &dto); err != nil || dto.SchemaVersion != 1 || dto.Exists || dto.Path != wantPath || len(dto.Lines) != 0 {
		t.Fatalf("missing log DTO = %+v err=%v", dto, err)
	}

	out.Reset()
	errOut.Reset()
	if err := Execute(&out, &errOut, []string{"log"}, WithPaths(emptyPaths)); err != nil {
		t.Fatalf("log missing human failed: %v", err)
	}
	if out.Len() != 0 || !strings.Contains(errOut.String(), "does not exist") {
		t.Fatalf("log missing human: out=%q err=%q", out.String(), errOut.String())
	}
	if entries, err := os.ReadDir(emptyDir); err != nil || len(entries) != 0 {
		t.Fatalf("log missing created files: %v", entries)
	}

	// 3. Existing log file with ANSI/OSC escapes is sanitized and tailed accurately by both `log` and `logs`.
	logContent := "line1\nline2 \x1b[31mred\x1b[0m\nline3 \x1b]52;c;ZXZpbA==\x07clean\n"
	if err := os.WriteFile(wantPath, []byte(logContent), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, cmdName := range []string{"log", "logs"} {
		out.Reset()
		errOut.Reset()
		if err := Execute(&out, &errOut, []string{cmdName, "-n", "2"}, WithPaths(emptyPaths)); err != nil {
			t.Fatalf("%s -n 2 failed: %v (stderr=%q)", cmdName, err, errOut.String())
		}
		if errOut.Len() != 0 || strings.ContainsAny(out.String(), "\x1b\x07") {
			t.Fatalf("%s -n 2 unsafe output: out=%q err=%q", cmdName, out.String(), errOut.String())
		}
		lines := strings.Split(strings.TrimRight(out.String(), "\n"), "\n")
		if !slices.Equal(lines, []string{"line2 red", "line3 clean"}) {
			t.Fatalf("%s -n 2 lines = %#v", cmdName, lines)
		}

		out.Reset()
		errOut.Reset()
		if err := Execute(&out, &errOut, []string{cmdName, "-n", "2", "--json"}, WithPaths(emptyPaths)); err != nil {
			t.Fatalf("%s -n 2 --json failed: %v", cmdName, err)
		}
		dto = LogDTO{}
		if err := json.Unmarshal(out.Bytes(), &dto); err != nil || !dto.Exists || dto.Count != 2 || !slices.Equal(dto.Lines, []string{"line2 red", "line3 clean"}) {
			t.Fatalf("%s --json DTO = %+v err=%v", cmdName, dto, err)
		}
	}
}

func TestYesFlagRejectedBeforeLaunchersAndPassedAfter(t *testing.T) {
	t.Setenv("AKPROXY_LANG", "en")
	t.Setenv("AKPROXY_PORT", "")
	t.Setenv("AKPROXY_CLIENT_KEY", "")

	paths := setupIsolatedProfile(t, 8317, []string{"sk-yes-launcher-111111"}, nil)
	prevFetch := fetchModels
	prevStart := start
	t.Cleanup(func() {
		fetchModels = prevFetch
		start = prevStart
	})

	fetchModels = func(string, string) ([]string, error) {
		return []string{"claude-sonnet-4-6"}, nil
	}
	var launched Launch
	launchCalls := 0
	start = func(l Launch) error {
		launchCalls++
		launched = l
		if l.Dir != "" {
			_ = os.RemoveAll(l.Dir)
		}
		return nil
	}

	// Reject -y / --yes before launcher verb (exit 2, unchanged, zero launch).
	for _, badArgs := range [][]string{
		{"-y", "claude"},
		{"--yes", "codex"},
		{"--yes=true", "opencode"},
		{"--yes=false", "pi"},
		{"-hy", "claude"},
		{"--port", "19001", "-y", "claude"},
	} {
		launchCalls = 0
		var out, errOut bytes.Buffer
		err := Execute(&out, &errOut, badArgs, WithPaths(paths))
		if err == nil || ExitCode(err) != 2 || launchCalls != 0 || out.Len() != 0 {
			t.Fatalf("%v expected exit 2 no-launch: err=%v exit=%d calls=%d out=%q stderr=%q",
				badArgs, err, ExitCode(err), launchCalls, out.String(), errOut.String())
		}
		if !strings.Contains(errOut.String(), string(ErrCodeCLIUsage)) || !strings.Contains(errOut.String(), ": nothing was changed") {
			t.Fatalf("%v stderr = %q", badArgs, errOut.String())
		}
	}

	// Pass -y / --yes AFTER launcher verb verbatim to child.
	for _, childFlag := range []string{"-y", "--yes"} {
		launchCalls = 0
		launched = Launch{}
		var out, errOut bytes.Buffer
		if err := Execute(&out, &errOut, []string{"claude", childFlag}, WithPaths(paths)); err != nil {
			t.Fatalf("claude %s failed: %v (stderr=%q)", childFlag, err, errOut.String())
		}
		if launchCalls != 1 || !slices.Contains(launched.Argv, childFlag) {
			t.Fatalf("claude %s did not pass verbatim: calls=%d argv=%#v", childFlag, launchCalls, launched.Argv)
		}
	}
}

func TestP1aPrePRPolishInvariants(t *testing.T) {
	t.Setenv("AKPROXY_LANG", "en")
	t.Setenv("AKPROXY_PORT", "")
	t.Setenv("AKPROXY_PUBLIC_URL", "")
	t.Setenv("AKPROXY_CONFIG_DIR", "")

	// 1. Corrupt config.yaml fails serve BEFORE creating .akproxy.lock (OutcomeUnchanged).
	corruptDir := t.TempDir()
	corruptPaths := desktop.ResolveDir(corruptDir)
	if err := os.WriteFile(corruptPaths.Config, []byte(":\n  - [corrupt\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var out, errOut bytes.Buffer
	err := Execute(&out, &errOut, []string{"--json", "--config-dir", corruptDir, "serve", "--init"})
	if err == nil || ExitCode(err) != 1 || out.Len() != 0 {
		t.Fatalf("serve on corrupt config: err=%v exit=%d out=%q stderr=%q", err, ExitCode(err), out.String(), errOut.String())
	}
	var env errorEnvelope
	if uErr := json.Unmarshal(errOut.Bytes(), &env); uErr != nil || env.Error.Code != string(desktop.ErrCodeConfigRead) || env.Error.Outcome != OutcomeUnchanged {
		t.Fatalf("corrupt serve envelope = %+v raw=%q", env, errOut.String())
	}
	if _, statErr := os.Stat(desktop.ProfileLockPath(corruptDir)); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("corrupt serve created .akproxy.lock: statErr=%v", statErr)
	}

	// 1b. serve --init failing on PORT_IN_USE after persisting config reports OutcomePersisted + port-fix hint!
	occupyLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = occupyLn.Close() })
	busyPort := occupyLn.Addr().(*net.TCPAddr).Port

	persistedDir := t.TempDir()
	out.Reset()
	errOut.Reset()
	busyCtx, cancelBusy := context.WithTimeout(context.Background(), 5*time.Second)
	t.Cleanup(cancelBusy)
	err = Execute(&out, &errOut, []string{"--json", "--config-dir", persistedDir, "--port", strconv.Itoa(busyPort), "serve", "--init"}, WithContext(busyCtx))
	if err == nil || ExitCode(err) != 1 || out.Len() != 0 {
		t.Fatalf("serve --init on busy port: err=%v exit=%d out=%q stderr=%q", err, ExitCode(err), out.String(), errOut.String())
	}
	env = errorEnvelope{}
	if uErr := json.Unmarshal(errOut.Bytes(), &env); uErr != nil ||
		env.Error.Code != string(desktop.ErrCodePortInUse) ||
		env.Error.Outcome != OutcomePersisted ||
		!strings.Contains(env.Error.Hint, desktop.AppName()+" port-fix") {
		t.Fatalf("serve --init PORT_IN_USE envelope = %+v raw=%q", env, errOut.String())
	}

	// 2. connectWithLive honors explicit --port and AKPROXY_PORT over live.PublicURL.
	paths := setupIsolatedProfile(t, 18100, []string{"sk-connect-prec-111111"}, nil)
	prevProbe := probeLiveControl
	t.Cleanup(func() { probeLiveControl = prevProbe })
	probeLiveControl = func(context.Context, desktop.Paths) (*control.Client, *control.StatusPayload, error) {
		return &control.Client{}, &control.StatusPayload{
			AppName:      desktop.AppName(),
			Version:      "1.0.0",
			Initialized:  true,
			ConfigDir:    paths.Root,
			ProxyRunning: true,
			ProxyAddr:    "http://127.0.0.1:18200",
			PublicURL:    "https://edge.example.com/proxy",
			Port:         18200,
			Capabilities: control.Capabilities{Mode: "local-ipc", CanControlService: true},
		}, nil
	}

	// Default uses live.PublicURL.
	out.Reset()
	errOut.Reset()
	if err := Execute(&out, &errOut, []string{"connect", "--json"}, WithPaths(paths)); err != nil {
		t.Fatalf("connect default live failed: %v", err)
	}
	var connDTO ConnectDTO
	if err := json.Unmarshal(out.Bytes(), &connDTO); err != nil || connDTO.Origin != "https://edge.example.com/proxy" || connDTO.OriginSource != "public-url" {
		t.Fatalf("connect default live = %+v err=%v", connDTO, err)
	}

	// Explicit --port overrides live.PublicURL.
	out.Reset()
	errOut.Reset()
	if err := Execute(&out, &errOut, []string{"--port", "18444", "connect", "--json"}, WithPaths(paths)); err != nil {
		t.Fatalf("connect --port live failed: %v", err)
	}
	connDTO = ConnectDTO{}
	if err := json.Unmarshal(out.Bytes(), &connDTO); err != nil || connDTO.Origin != "http://127.0.0.1:18444" || connDTO.OriginSource != "--port" || connDTO.PublicURL != "" {
		t.Fatalf("connect --port live = %+v err=%v", connDTO, err)
	}

	// Explicit AKPROXY_PORT overrides live.PublicURL.
	t.Setenv("AKPROXY_PORT", "18555")
	out.Reset()
	errOut.Reset()
	if err := Execute(&out, &errOut, []string{"connect", "--json"}, WithPaths(paths)); err != nil {
		t.Fatalf("connect AKPROXY_PORT live failed: %v", err)
	}
	connDTO = ConnectDTO{}
	if err := json.Unmarshal(out.Bytes(), &connDTO); err != nil || connDTO.Origin != "http://127.0.0.1:18555" || connDTO.OriginSource != desktop.EnvPortKey || connDTO.PublicURL != "" {
		t.Fatalf("connect AKPROXY_PORT live = %+v err=%v", connDTO, err)
	}

	// 3. mapControlError preserves OutcomeUnknown on interrupted mutating RPC (exit 130).
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	mutErr := mapControlError(canceledCtx, context.Canceled, OutcomeUnknown)
	var ce *CLIError
	if !errors.As(mutErr, &ce) || ce.ExitCode != 130 || ce.Outcome != OutcomeUnknown || ce.App.Code != ErrCodeCLIInterrupted {
		t.Fatalf("mapControlError mutating interrupt = %#v", mutErr)
	}
	readErr := mapControlError(canceledCtx, context.Canceled, OutcomeUnchanged)
	ce = nil
	if !errors.As(readErr, &ce) || ce.ExitCode != 130 || ce.Outcome != OutcomeUnchanged || ce.App.Code != ErrCodeCLIInterrupted {
		t.Fatalf("mapControlError read interrupt = %#v", readErr)
	}

	// 4. FixSwitchFreePort hint references "<AppName> port-fix" in both en and zh-CN.
	portErr := desktop.NewAppError(desktop.ErrCodePortInUse, "", desktop.FixSwitchFreePort, map[string]string{"port": "8317"})
	hintEN := formatErrorHint(portErr, OutcomeUnchanged, LangEN)
	hintZH := formatErrorHint(portErr, OutcomeUnchanged, LangZH)
	if !strings.Contains(hintEN, desktop.AppName()+" port-fix") || containsHan(hintEN) {
		t.Fatalf("FixSwitchFreePort EN hint = %q", hintEN)
	}
	if !strings.Contains(hintZH, desktop.AppName()+" port-fix") {
		t.Fatalf("FixSwitchFreePort ZH hint = %q", hintZH)
	}
}

func TestP1aMargoPolishInvariants(t *testing.T) {
	t.Setenv("AKPROXY_LANG", "en")
	t.Setenv("AKPROXY_PORT", "")
	t.Setenv("AKPROXY_PUBLIC_URL", "")
	t.Setenv("AKPROXY_CONFIG_DIR", "")

	// 1. validateListenHostFlag normalizes both "::" and "[::]" to "[::]".
	for _, raw := range []string{"::", "[::]"} {
		got, err := validateListenHostFlag(raw, "")
		if err != nil || got != "[::]" {
			t.Fatalf("validateListenHostFlag(%q) = (%q, %v), want \"[::]\"", raw, got, err)
		}
	}

	// 2. init --migrate-lock idempotence: second run reports migrated: false and "already migrated";
	//    normal init on legacy profile reports migrated: true!
	legacy1 := setupIsolatedProfile(t, 8317, []string{"sk-mig-idemp-111111"}, nil)
	var out, errOut bytes.Buffer
	if err := Execute(&out, &errOut, []string{"init", "--migrate-lock", "--json"}, WithPaths(legacy1)); err != nil {
		t.Fatalf("first migrate-lock failed: %v", err)
	}
	var dto InitDTO
	if err := json.Unmarshal(out.Bytes(), &dto); err != nil || !dto.Migrated {
		t.Fatalf("first migrate-lock DTO = %+v err=%v", dto, err)
	}
	out.Reset()
	errOut.Reset()
	if err := Execute(&out, &errOut, []string{"init", "--migrate-lock", "--json"}, WithPaths(legacy1)); err != nil {
		t.Fatalf("second migrate-lock failed: %v", err)
	}
	dto = InitDTO{}
	if err := json.Unmarshal(out.Bytes(), &dto); err != nil || dto.Migrated || dto.OwnershipProtocol != 1 {
		t.Fatalf("second migrate-lock DTO = %+v (want migrated=false)", dto)
	}
	out.Reset()
	errOut.Reset()
	if err := Execute(&out, &errOut, []string{"init", "--migrate-lock"}, WithPaths(legacy1)); err != nil {
		t.Fatalf("second migrate-lock human failed: %v", err)
	}
	if !strings.Contains(out.String(), "already migrated") {
		t.Fatalf("second migrate-lock human = %q, want 'already migrated'", out.String())
	}

	legacy2 := setupIsolatedProfile(t, 8317, []string{"sk-mig-init-222222"}, nil)
	out.Reset()
	errOut.Reset()
	if err := Execute(&out, &errOut, []string{"init", "--json"}, WithPaths(legacy2)); err != nil {
		t.Fatalf("normal init on legacy profile failed: %v", err)
	}
	dto = InitDTO{}
	if err := json.Unmarshal(out.Bytes(), &dto); err != nil || dto.Created || !dto.Migrated || dto.OwnershipProtocol != 1 {
		t.Fatalf("normal init on legacy DTO = %+v (want created=false, migrated=true)", dto)
	}

	// 3. localIPCBackend.Status honors --port and AKPROXY_PORT parity.
	healthSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" {
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, `{"status":"ok"}`)
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(healthSrv.Close)
	altPort := healthSrv.Listener.Addr().(*net.TCPAddr).Port
	deadPort := pickFreePort(t)

	ipcPaths := setupIsolatedProfile(t, 18100, []string{"sk-ipc-port-parity-1"}, nil)
	prevProbe := probeLiveControl
	t.Cleanup(func() { probeLiveControl = prevProbe })
	probeLiveControl = func(context.Context, desktop.Paths) (*control.Client, *control.StatusPayload, error) {
		return &control.Client{}, &control.StatusPayload{
			AppName:      desktop.AppName(),
			Version:      "1.0.0",
			Initialized:  true,
			ConfigDir:    ipcPaths.Root,
			ProxyRunning: true,
			ProxyAddr:    "http://127.0.0.1:18200",
			SavedAddress: "http://127.0.0.1:18100",
			Port:         18200,
			Capabilities: control.Capabilities{Mode: "local-ipc", CanControlService: true},
		}, nil
	}

	// --port pointing at healthy alternate server -> reports that bound address.
	out.Reset()
	errOut.Reset()
	if err := Execute(&out, &errOut, []string{"--port", strconv.Itoa(altPort), "status", "--json"}, WithPaths(ipcPaths)); err != nil {
		t.Fatalf("ipc status --port healthy failed: %v (stderr=%q)", err, errOut.String())
	}
	var stDTO StatusDTO
	if err := json.Unmarshal(out.Bytes(), &stDTO); err != nil || !stDTO.ProxyRunning || stDTO.BoundAddress != fmt.Sprintf("http://127.0.0.1:%d", altPort) {
		t.Fatalf("ipc status --port healthy DTO = %+v err=%v", stDTO, err)
	}

	// --port pointing at unused port -> reports ProxyRunning=false and empty BoundAddress.
	out.Reset()
	errOut.Reset()
	if err := Execute(&out, &errOut, []string{"--port", strconv.Itoa(deadPort), "status", "--json"}, WithPaths(ipcPaths)); err != nil {
		t.Fatalf("ipc status --port dead failed: %v", err)
	}
	stDTO = StatusDTO{}
	if err := json.Unmarshal(out.Bytes(), &stDTO); err != nil || stDTO.ProxyRunning || stDTO.BoundAddress != "" {
		t.Fatalf("ipc status --port dead DTO = %+v err=%v", stDTO, err)
	}

	// Invalid AKPROXY_PORT without --port fails with exit 2; with --port emits warning.
	t.Setenv("AKPROXY_PORT", "invalid")
	out.Reset()
	errOut.Reset()
	if err := Execute(&out, &errOut, []string{"status", "--json"}, WithPaths(ipcPaths)); err == nil || ExitCode(err) != 2 {
		t.Fatalf("ipc status invalid AKPROXY_PORT expected exit 2, got err=%v exit=%d", err, ExitCode(err))
	}
	out.Reset()
	errOut.Reset()
	if err := Execute(&out, &errOut, []string{"--port", strconv.Itoa(altPort), "status", "--json"}, WithPaths(ipcPaths)); err != nil {
		t.Fatalf("ipc status --port overriding bad AKPROXY_PORT failed: %v", err)
	}
	stDTO = StatusDTO{}
	if err := json.Unmarshal(out.Bytes(), &stDTO); err != nil || len(stDTO.Warnings) == 0 {
		t.Fatalf("ipc status expected invalid AKPROXY_PORT warning, got %+v", stDTO)
	}
	t.Setenv("AKPROXY_PORT", "")

	// 4. Honest outcomes for StartService / StopService / RestartService / PortFix AppErrors.
	outcomeCases := []struct {
		action string
		code   desktop.ErrorCode
		want   Outcome
	}{
		{"start", desktop.ErrCodePortInUse, OutcomeUnchanged},
		{"stop", desktop.ErrCodeServiceStopTimeout, OutcomeUnknown},
		{"stop", desktop.ErrCodeServiceNotRunning, OutcomeUnchanged},
		{"restart", desktop.ErrCodeServiceNotRunning, OutcomeUnchanged},
		{"restart", desktop.ErrCodeAppNotReady, OutcomeUnchanged},
		{"restart", desktop.ErrCodeServiceStopTimeout, OutcomeUnknown},
		{"restart", desktop.ErrCodePortInUse, OutcomePartial},
		{"restart", desktop.ErrCodeServiceStartFailed, OutcomePartial},
		{"port-fix", desktop.ErrCodeNoAvailablePort, OutcomeUnchanged},
		{"port-fix", desktop.ErrCodeAppNotReady, OutcomeUnchanged},
		{"port-fix", desktop.ErrCodeServiceStopTimeout, OutcomeUnknown},
		{"port-fix", desktop.ErrCodePortInUse, OutcomePersisted},
		{"port-fix", desktop.ErrCodeServiceStartFailed, OutcomePersisted},
	}
	for _, tc := range outcomeCases {
		gotErr := mapServiceControlError(context.Background(), tc.action, desktop.NewAppError(tc.code, "", "", nil))
		var ce *CLIError
		if !errors.As(gotErr, &ce) || ce.Outcome != tc.want {
			t.Fatalf("action=%s code=%s outcome=%v want=%v", tc.action, tc.code, ce.Outcome, tc.want)
		}
	}

	// 5. localOfflineBackend.Status warns when runtime.json exists but control plane is unreachable.
	probeLiveControl = prevProbe
	unreachablePaths := setupIsolatedProfile(t, pickFreePort(t), []string{"sk-unreach-key-111111"}, nil)
	deadCtrlPort := pickFreePort(t)
	disc, err := desktop.NewRuntimeDiscovery("1.0.0", desktop.RuntimeModeHeadless, fmt.Sprintf("127.0.0.1:%d", deadCtrlPort), "dead-token")
	if err != nil {
		t.Fatal(err)
	}
	if err := desktop.WriteRuntimeDiscovery(unreachablePaths, disc); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	errOut.Reset()
	if err := Execute(&out, &errOut, []string{"status", "--json"}, WithPaths(unreachablePaths)); err != nil {
		t.Fatalf("status with unreachable runtime.json failed: %v (stderr=%q)", err, errOut.String())
	}
	stDTO = StatusDTO{}
	if err := json.Unmarshal(out.Bytes(), &stDTO); err != nil || stDTO.BackendMode != BackendModeLocalOffline {
		t.Fatalf("unreachable status DTO = %+v err=%v", stDTO, err)
	}
	foundWarn := false
	for _, w := range stDTO.Warnings {
		if strings.Contains(w, "runtime.json") {
			foundWarn = true
			break
		}
	}
	if !foundWarn {
		t.Fatalf("expected unreachable runtime.json warning in StatusDTO.Warnings, got %+v", stDTO.Warnings)
	}
}

func TestHealthcheckWaitDiscoversLateRuntimeJSONAndEnglishDetailHygiene(t *testing.T) {
	t.Setenv("AKPROXY_PORT", "")
	deadPort := pickFreePort(t)
	paths := setupIsolatedProfile(t, deadPort, []string{"sk-late-hc-key-123456"}, nil)

	// Start a mock healthy proxy on a DIFFERENT port than config.yaml.
	liveProxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"status":"ok"}`))
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(liveProxy.Close)

	// Simulate a cold-starting host: first 2 probeLiveControl calls see no runtime.json,
	// then runtime.json appears pointing at liveProxy.URL.
	prevProbe := probeLiveControl
	t.Cleanup(func() { probeLiveControl = prevProbe })
	var calls int
	probeLiveControl = func(_ context.Context, _ desktop.Paths) (*control.Client, *control.StatusPayload, error) {
		calls++
		if calls <= 2 {
			return nil, nil, control.ErrControlUnavailable
		}
		return nil, &control.StatusPayload{
			AppName:      desktop.AppName(),
			Version:      "1.0.0",
			Initialized:  true,
			ConfigDir:    paths.Root,
			ProxyRunning: true,
			ProxyAddr:    liveProxy.URL,
			Capabilities: control.Capabilities{Mode: "local-ipc", CanControlService: true},
		}, nil
	}

	var out, errOut bytes.Buffer
	err := Execute(&out, &errOut, []string{"--lang", "en", "healthcheck", "--wait", "--timeout", "4s", "--json"}, WithPaths(paths))
	if err != nil {
		t.Fatalf("healthcheck --wait failed to discover late runtime.json: err=%v out=%q err=%q", err, out.String(), errOut.String())
	}
	var hc HealthcheckDTO
	if uErr := json.Unmarshal(out.Bytes(), &hc); uErr != nil || !hc.Healthy || hc.URL != liveProxy.URL+"/healthz" {
		t.Fatalf("unexpected late-discovery HealthcheckDTO = %+v err=%v", hc, uErr)
	}
	if calls < 3 {
		t.Fatalf("expected re-probe of runtime.json across retries, got calls=%d", calls)
	}

	// Verify a stalled control-plane probe that hits the 2s derived resolveCtx deadline
	// does NOT exit 130 (CLI_INTERRUPTED) and continues polling cleanly until recovery.
	var slowCalls int
	probeLiveControl = func(pCtx context.Context, _ desktop.Paths) (*control.Client, *control.StatusPayload, error) {
		slowCalls++
		if slowCalls == 1 {
			return nil, nil, control.ErrControlUnavailable
		}
		if slowCalls == 2 {
			<-pCtx.Done()
			return nil, nil, pCtx.Err()
		}
		return nil, &control.StatusPayload{
			AppName:      desktop.AppName(),
			Version:      "1.0.0",
			Initialized:  true,
			ConfigDir:    paths.Root,
			ProxyRunning: true,
			ProxyAddr:    liveProxy.URL,
			Capabilities: control.Capabilities{Mode: "local-ipc", CanControlService: true},
		}, nil
	}
	out.Reset()
	errOut.Reset()
	if err := Execute(&out, &errOut, []string{"--lang", "en", "healthcheck", "--wait", "--timeout", "5s", "--json"}, WithPaths(paths)); err != nil {
		t.Fatalf("healthcheck --wait should survive resolveCtx deadline without exit 130: err=%v exit=%d out=%q err=%q", err, ExitCode(err), out.String(), errOut.String())
	}
	var slowHC HealthcheckDTO
	if uErr := json.Unmarshal(out.Bytes(), &slowHC); uErr != nil || !slowHC.Healthy || slowHC.URL != liveProxy.URL+"/healthz" {
		t.Fatalf("unexpected post-timeout HealthcheckDTO = %+v err=%v", slowHC, uErr)
	}
	probeLiveControl = prevProbe

	// Verify --lang en never leaks Chinese AppError.Message into JSON detail for numeric key ref or invalid auth-dir.
	out.Reset()
	errOut.Reset()
	if err := Execute(&out, &errOut, []string{"--lang", "en", "--json", "key", "rm", "1", "-y"}, WithPaths(paths)); err == nil || ExitCode(err) != 2 {
		t.Fatalf("expected exit 2 on numeric key rm, got err=%v exit=%d", err, ExitCode(err))
	}
	var numEnv errorEnvelope
	if uErr := json.Unmarshal(errOut.Bytes(), &numEnv); uErr != nil {
		t.Fatalf("unmarshal numeric key error: %v raw=%q", uErr, errOut.String())
	}
	if containsHan(numEnv.Error.Message) || containsHan(numEnv.Error.Detail) || containsHan(numEnv.Error.Hint) {
		t.Fatalf("Chinese leaked under --lang en in numeric key error: %+v", numEnv.Error)
	}

	badAuthRoot := t.TempDir()
	badPaths := desktop.ResolveDir(badAuthRoot)
	badCfg := "host: \"127.0.0.1\"\nport: 8317\nauth-dir: \"/outside/other\"\napi-keys:\n  - \"sk-test-key-123456\"\n"
	if err := os.WriteFile(badPaths.Config, []byte(badCfg), 0o600); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	errOut.Reset()
	if err := Execute(&out, &errOut, []string{"--lang", "en", "--json", "init", "--migrate-lock"}, WithPaths(badPaths)); err == nil {
		t.Fatal("expected init --migrate-lock to fail on outside auth-dir")
	}
	var authEnv errorEnvelope
	if uErr := json.Unmarshal(errOut.Bytes(), &authEnv); uErr != nil {
		t.Fatalf("unmarshal bad auth-dir error: %v raw=%q", uErr, errOut.String())
	}
	if containsHan(authEnv.Error.Message) || containsHan(authEnv.Error.Detail) || containsHan(authEnv.Error.Hint) {
		t.Fatalf("Chinese leaked under --lang en in bad auth-dir error: %+v", authEnv.Error)
	}
}
