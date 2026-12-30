package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"akproxy/internal/desktop"
)

func TestModelsCommand(t *testing.T) {
	t.Setenv("AKPROXY_LANG", "en")
	t.Setenv("AKPROXY_PORT", "")
	t.Setenv("AKPROXY_CLIENT_KEY", "")
	// Poison HTTP_PROXY to prove loopback /v1/models bypasses proxy (Proxy: nil).
	t.Setenv("HTTP_PROXY", "http://127.0.0.1:1")
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:1")

	var reqCount atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqCount.Add(1)
		if r.URL.Path != "/v1/models" || r.Header.Get("Authorization") != "Bearer sk-models-key-1111" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		_, _ = io.WriteString(w, `{"data":[{"id":"gpt-5.4-codex"},{"id":"claude-sonnet-4-6"},{"id":"claude-opus-4-6"},{"id":"evil\u001b]52;c;ZXZpbA==\u0007-model"}]}`)
	}))
	t.Cleanup(srv.Close)

	port := srv.Listener.Addr().(*net.TCPAddr).Port
	paths := setupIsolatedProfile(t, port, []string{"sk-models-key-1111"}, nil)
	if err := WriteModelID(filepath.Join(paths.Root, "cli.json"), "claude-sonnet-4-6"); err != nil {
		t.Fatal(err)
	}

	prevFetch := fetchModels
	fetchModels = nil
	t.Cleanup(func() { fetchModels = prevFetch })

	// 1. Bad glob syntax MUST fail with exit 2 BEFORE touching network or disk.
	uninitDir := t.TempDir()
	for _, badGlob := range []string{"[unclosed", `trailing\`} {
		var out, errOut bytes.Buffer
		err := Execute(&out, &errOut, []string{"--lang", "en", "models", "--filter", badGlob}, WithPaths(desktop.ResolveDir(uninitDir)))
		if err == nil || ExitCode(err) != 2 || out.Len() != 0 {
			t.Fatalf("bad glob %q: err=%v exit=%d out=%q stderr=%q", badGlob, err, ExitCode(err), out.String(), errOut.String())
		}
		if reqCount.Load() != 0 {
			t.Fatalf("bad glob %q hit network (%d requests)", badGlob, reqCount.Load())
		}
		if !strings.Contains(errOut.String(), string(ErrCodeCLIUsage)) || !strings.Contains(errOut.String(), ": nothing was changed") || containsHan(errOut.String()) {
			t.Fatalf("bad glob %q stderr = %q", badGlob, errOut.String())
		}
	}

	// 2. Full human output: termsafe strips OSC 52, default model annotated, zero Chinese under --lang en.
	var out, errOut bytes.Buffer
	if err := Execute(&out, &errOut, []string{"--lang", "en", "models"}, WithPaths(paths)); err != nil {
		t.Fatalf("models human failed: %v (stderr=%q)", err, errOut.String())
	}
	if errOut.Len() != 0 || containsHan(out.String()) || strings.ContainsAny(out.String(), "\x1b\x07") {
		t.Fatalf("models human bad output: out=%q err=%q", out.String(), errOut.String())
	}
	if !strings.Contains(out.String(), "claude-sonnet-4-6") || !strings.Contains(out.String(), "(default)") || !strings.Contains(out.String(), "evil-model") {
		t.Fatalf("models human missing expected lines:\n%s", out.String())
	}

	// 3. Case-insensitive substring filter + --json decoupled DTO.
	out.Reset()
	errOut.Reset()
	if err := Execute(&out, &errOut, []string{"models", "--filter", "CLAUDE", "--json"}, WithPaths(paths)); err != nil {
		t.Fatalf("models --filter CLAUDE --json failed: %v (stderr=%q)", err, errOut.String())
	}
	if errOut.Len() != 0 {
		t.Fatalf("models --json stderr = %q", errOut.String())
	}
	var dto ModelsDTO
	if err := json.Unmarshal(out.Bytes(), &dto); err != nil {
		t.Fatalf("invalid models JSON: %v\n%s", err, out.String())
	}
	if dto.SchemaVersion != 1 || dto.Total != 4 || dto.Count != 2 || dto.DefaultModel != "claude-sonnet-4-6" ||
		!slices.Equal(dto.Models, []string{"claude-opus-4-6", "claude-sonnet-4-6"}) {
		t.Fatalf("unexpected ModelsDTO: %+v", dto)
	}

	// 4. Glob filter via path.Match (*codex, gpt-?.4-*)
	out.Reset()
	errOut.Reset()
	if err := Execute(&out, &errOut, []string{"models", "--filter", "GPT-?.4-*", "--json"}, WithPaths(paths)); err != nil {
		t.Fatalf("models glob failed: %v", err)
	}
	dto = ModelsDTO{}
	if err := json.Unmarshal(out.Bytes(), &dto); err != nil || !slices.Equal(dto.Models, []string{"gpt-5.4-codex"}) {
		t.Fatalf("glob ModelsDTO = %+v err=%v", dto, err)
	}

	// 5. No matches returns exit 0 with empty array in JSON.
	out.Reset()
	errOut.Reset()
	if err := Execute(&out, &errOut, []string{"models", "--filter", "no-such-model*", "--json"}, WithPaths(paths)); err != nil {
		t.Fatalf("models empty match failed: %v", err)
	}
	if !strings.Contains(out.String(), `"models": []`) {
		t.Fatalf("expected non-null empty models array:\n%s", out.String())
	}
}

func TestAgentListAndAgentsShortcut(t *testing.T) {
	t.Setenv("AKPROXY_LANG", "en")
	emptyRoot := t.TempDir()

	prevFind := findAgentBin
	t.Cleanup(func() { findAgentBin = prevFind })
	findAgentBin = func(name string) (string, bool) {
		if name == "claude" {
			return "/usr/local/bin/claude", true
		}
		if name == "pi" {
			return "/opt/bin/pi", true
		}
		return "", false
	}

	for _, cmdArgs := range [][]string{
		{"agent", "--json"},
		{"agent", "list", "--json"},
		{"agents", "--json"},
	} {
		var out, errOut bytes.Buffer
		if err := Execute(&out, &errOut, cmdArgs, WithPaths(desktop.ResolveDir(emptyRoot))); err != nil {
			t.Fatalf("%v failed: %v (stderr=%q)", cmdArgs, err, errOut.String())
		}
		if errOut.Len() != 0 {
			t.Fatalf("%v stderr = %q", cmdArgs, errOut.String())
		}
		var dto AgentListDTO
		if err := json.Unmarshal(out.Bytes(), &dto); err != nil {
			t.Fatalf("%v invalid JSON: %v\n%s", cmdArgs, err, out.String())
		}
		if dto.SchemaVersion != 1 || len(dto.Agents) != 4 {
			t.Fatalf("%v dto = %+v", cmdArgs, dto)
		}
		if !dto.Agents[0].Installed || dto.Agents[0].Name != "claude" || dto.Agents[0].Path != "/usr/local/bin/claude" {
			t.Fatalf("%v claude entry = %+v", cmdArgs, dto.Agents[0])
		}
		if dto.Agents[1].Installed || dto.Agents[1].Name != "codex" {
			t.Fatalf("%v codex entry = %+v", cmdArgs, dto.Agents[1])
		}
	}

	// Human output under --lang en has zero Chinese and zero writes on empty dir.
	var out, errOut bytes.Buffer
	if err := Execute(&out, &errOut, []string{"--lang", "en", "agents"}, WithPaths(desktop.ResolveDir(emptyRoot))); err != nil {
		t.Fatalf("agents human failed: %v", err)
	}
	if errOut.Len() != 0 || containsHan(out.String()) || !strings.Contains(out.String(), "/usr/local/bin/claude") {
		t.Fatalf("agents human output = %q stderr=%q", out.String(), errOut.String())
	}
	if entries, err := os.ReadDir(emptyRoot); err != nil || len(entries) != 0 {
		t.Fatalf("agents mutated empty dir: %v (err=%v)", entries, err)
	}
}

func TestAgentInspectZeroLeakAndZeroTempDirs(t *testing.T) {
	t.Setenv("AKPROXY_LANG", "en")
	t.Setenv("AKPROXY_PORT", "")
	t.Setenv("AKPROXY_CLIENT_KEY", "")

	key1 := "sk-inspect-secret-1111111111"
	key2 := "sk-inspect-secret-2222222222"
	paths := setupIsolatedProfile(t, 8317, []string{key1, key2}, map[string]string{
		key1: "primary",
		key2: "work",
	})

	fakePiHome := t.TempDir()
	origPiSettings := `{"theme":"nord"}`
	if err := os.WriteFile(filepath.Join(fakePiHome, "settings.json"), []byte(origPiSettings), 0o600); err != nil {
		t.Fatal(err)
	}

	prevFetch := fetchModels
	prevFind := findAgentBin
	prevPiUserDir := piUserDir
	t.Cleanup(func() {
		fetchModels = prevFetch
		findAgentBin = prevFind
		piUserDir = prevPiUserDir
	})
	fetchModels = func(address, apiKey string) ([]string, error) {
		return []string{"alpha-first", "claude-sonnet-4-6", "gpt-5.4-codex"}, nil
	}
	findAgentBin = func(name string) (string, bool) {
		if name == "claude" {
			return "/usr/local/bin/claude", true
		}
		return "", false
	}
	piUserDir = func() string { return fakePiHome }

	listAkproxyTempDirs := func() []string {
		matches, _ := filepath.Glob(filepath.Join(os.TempDir(), "akproxy-*"))
		slices.Sort(matches)
		return matches
	}
	beforeTemps := listAkproxyTempDirs()

	// 1. Invalid agent fails exit 2 before network.
	var out, errOut bytes.Buffer
	if err := Execute(&out, &errOut, []string{"agent", "inspect", "bogus"}, WithPaths(paths)); err == nil || ExitCode(err) != 2 {
		t.Fatalf("invalid agent = err:%v exit:%d", err, ExitCode(err))
	}

	// 2. Inspect ALL 4 agents without --reveal: ZERO plaintext key anywhere, ZERO temp dirs!
	for _, tc := range []struct {
		agent           string
		wantModel       string
		wantModelSource string
		wantFileCount   int
	}{
		{"claude", "claude-sonnet-4-6", "heuristic", 1},
		{"codex", "gpt-5.4-codex", "heuristic", 1},
		{"opencode", "alpha-first", "first", 0},
		{"pi", "alpha-first", "first", 2},
	} {
		out.Reset()
		errOut.Reset()
		if err := Execute(&out, &errOut, []string{"--port", "19444", "--client-key", "work", "agent", "inspect", tc.agent, "--json"}, WithPaths(paths)); err != nil {
			t.Fatalf("agent inspect %s failed: %v (stderr=%q)", tc.agent, err, errOut.String())
		}
		if errOut.Len() != 0 {
			t.Fatalf("agent inspect %s stderr = %q", tc.agent, errOut.String())
		}
		if strings.Contains(out.String(), key1) || strings.Contains(out.String(), key2) {
			t.Fatalf("agent inspect %s LEAKED plaintext key without --reveal!\n%s", tc.agent, out.String())
		}
		var dto AgentInspectDTO
		if err := json.Unmarshal(out.Bytes(), &dto); err != nil {
			t.Fatalf("agent inspect %s invalid JSON: %v\n%s", tc.agent, err, out.String())
		}
		if dto.SchemaVersion != 1 || dto.Agent != tc.agent || dto.Revealed {
			t.Fatalf("agent inspect %s header = %+v", tc.agent, dto)
		}
		if dto.Model.Effective != tc.wantModel || dto.Model.Source != tc.wantModelSource || !dto.Model.InCatalog || dto.Model.CatalogCount != 3 {
			t.Fatalf("agent inspect %s model = %+v", tc.agent, dto.Model)
		}
		if dto.Proxy.URL != "http://127.0.0.1:19444" || dto.Proxy.Source != "--port" {
			t.Fatalf("agent inspect %s proxy = %+v", tc.agent, dto.Proxy)
		}
		if dto.ClientKey.Index != 2 || dto.ClientKey.Label != "work" || dto.ClientKey.APIKey != "" || dto.ClientKey.Source != "--client-key" || len(dto.ClientKey.ID) != 8 {
			t.Fatalf("agent inspect %s clientKey = %+v", tc.agent, dto.ClientKey)
		}
		if len(dto.VirtualFiles) != tc.wantFileCount {
			t.Fatalf("agent inspect %s virtualFiles count = %d, want %d", tc.agent, len(dto.VirtualFiles), tc.wantFileCount)
		}
		if !slices.Contains(dto.ClearEnv, "AKPROXY_WEB_TOKEN") {
			t.Fatalf("agent inspect %s missing AKPROXY_WEB_TOKEN in ClearEnv: %v", tc.agent, dto.ClearEnv)
		}
	}

	// 3. cli.json model source + AKPROXY_PORT source + human output zero Chinese.
	if err := WriteModelID(filepath.Join(paths.Root, "cli.json"), "gpt-5.4-codex"); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AKPROXY_PORT", "19555")
	out.Reset()
	errOut.Reset()
	if err := Execute(&out, &errOut, []string{"--lang", "en", "agent", "inspect", "claude", "--json"}, WithPaths(paths)); err != nil {
		t.Fatalf("agent inspect cli.json failed: %v", err)
	}
	var cliDTO AgentInspectDTO
	if err := json.Unmarshal(out.Bytes(), &cliDTO); err != nil {
		t.Fatal(err)
	}
	if cliDTO.Model.Effective != "gpt-5.4-codex" || cliDTO.Model.Source != "cli.json" || cliDTO.Proxy.Source != "AKPROXY_PORT" {
		t.Fatalf("cli.json + AKPROXY_PORT resolution = model:%+v proxy:%+v", cliDTO.Model, cliDTO.Proxy)
	}

	// 4. --model override + --reveal reveals key cleanly in clientKey, env, and virtual files.
	out.Reset()
	errOut.Reset()
	if err := Execute(&out, &errOut, []string{"--lang", "en", "agent", "inspect", "claude", "--model", "custom-override", "--reveal", "--json"}, WithPaths(paths)); err != nil {
		t.Fatalf("agent inspect --model --reveal failed: %v", err)
	}
	var revealDTO AgentInspectDTO
	if err := json.Unmarshal(out.Bytes(), &revealDTO); err != nil {
		t.Fatal(err)
	}
	if !revealDTO.Revealed || revealDTO.Model.Effective != "custom-override" || revealDTO.Model.Source != "--model" || revealDTO.Model.InCatalog {
		t.Fatalf("reveal model = %+v", revealDTO.Model)
	}
	if revealDTO.ClientKey.APIKey != key1 || revealDTO.Env["ANTHROPIC_AUTH_TOKEN"] != key1 || !strings.Contains(revealDTO.VirtualFiles[0].Content, key1) {
		t.Fatalf("--reveal did not reveal key across DTO/env/virtualFiles")
	}

	// 5. Human output under --lang en has zero Chinese and masks key by default.
	out.Reset()
	errOut.Reset()
	if err := Execute(&out, &errOut, []string{"--lang", "en", "agent", "inspect", "claude"}, WithPaths(paths)); err != nil {
		t.Fatalf("agent inspect human failed: %v", err)
	}
	if errOut.Len() != 0 || containsHan(out.String()) || strings.Contains(out.String(), key1) || !strings.Contains(out.String(), "--reveal") {
		t.Fatalf("agent inspect human = %q err=%q", out.String(), errOut.String())
	}

	// 6. Verify ZERO temp dirs created and ~/.pi/agent untouched.
	afterTemps := listAkproxyTempDirs()
	if !slices.Equal(beforeTemps, afterTemps) {
		t.Fatalf("agent inspect leaked temp dirs! before=%v after=%v", beforeTemps, afterTemps)
	}
	gotPi, err := os.ReadFile(filepath.Join(fakePiHome, "settings.json"))
	if err != nil || string(gotPi) != origPiSettings {
		t.Fatalf("pi user settings mutated: %q err=%v", gotPi, err)
	}
}

func TestStatusCommandReadOnlyAndLiveProbe(t *testing.T) {
	t.Setenv("AKPROXY_LANG", "en")
	t.Setenv("AKPROXY_PORT", "")
	t.Setenv("AKPROXY_PUBLIC_URL", "")
	t.Setenv("HTTP_PROXY", "http://127.0.0.1:1")

	// 1. Uninitialized dir -> initialized: false, exit 0, zero writes!
	uninitRoot := t.TempDir()
	var out, errOut bytes.Buffer
	if err := Execute(&out, &errOut, []string{"--lang", "en", "status", "--json"}, WithPaths(desktop.ResolveDir(uninitRoot))); err != nil {
		t.Fatalf("status uninit failed: %v (stderr=%q)", err, errOut.String())
	}
	if errOut.Len() != 0 {
		t.Fatalf("status uninit stderr = %q", errOut.String())
	}
	var uninitDTO StatusDTO
	if err := json.Unmarshal(out.Bytes(), &uninitDTO); err != nil {
		t.Fatal(err)
	}
	if uninitDTO.Initialized || uninitDTO.ProxyRunning || uninitDTO.BackendMode != BackendModeLocalOffline || uninitDTO.AppName != desktop.AppName() {
		t.Fatalf("uninit status DTO = %+v", uninitDTO)
	}
	if entries, err := os.ReadDir(uninitRoot); err != nil || len(entries) != 0 {
		t.Fatalf("status mutated uninit dir: %v", entries)
	}

	// 2. Live /healthz + legacy v1 sources.json (zero writes!) + AKPROXY_PUBLIC_URL + OAuth account count.
	healthSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" {
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, `{"status":"ok"}`)
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(healthSrv.Close)
	port := healthSrv.Listener.Addr().(*net.TCPAddr).Port

	paths := setupIsolatedProfile(t, port, []string{"sk-status-key-111111", "sk-status-key-222222"}, nil)
	baseCfg, err := os.ReadFile(paths.Config)
	if err != nil {
		t.Fatal(err)
	}
	fullCfg := string(baseCfg) + `routing:
  strategy: "fill-first"
openai-compatibility:
  - name: akproxy-custom-1
    base-url: https://custom.example/v1
    api-key-entries: [{api-key: upstream-custom-key}]
    models: [{name: m1, alias: m1}]
  - name: akproxy-plan-1
    base-url: https://plan.example/v1
    api-key-entries: [{api-key: upstream-plan-key}]
    models: [{name: p1, alias: p1}]
`
	if err := os.WriteFile(paths.Config, []byte(fullCfg), 0o600); err != nil {
		t.Fatal(err)
	}
	legacyV1 := `{"version":1,"sources":[{"id":"c1","page":"custom","apiKey":"upstream-custom-key","label":"Custom","bindings":{"openaiNames":["akproxy-custom-1"]}},{"id":"p1","page":"opencode-go","apiKey":"upstream-plan-key","label":"Plan","bindings":{"openaiNames":["akproxy-plan-1"]}}]}`
	sourcesPath := filepath.Join(paths.Root, "sources.json")
	if err := os.WriteFile(sourcesPath, []byte(legacyV1), 0o600); err != nil {
		t.Fatal(err)
	}
	past := time.Now().Add(-1 * time.Hour).Truncate(time.Second)
	if err := os.Chtimes(sourcesPath, past, past); err != nil {
		t.Fatal(err)
	}
	beforeInfo, _ := os.Stat(sourcesPath)

	// Add one OAuth account file in auths/.
	oauthFile := filepath.Join(paths.Auth, "codex-alice.json")
	if err := os.WriteFile(oauthFile, []byte(`{"type":"codex","email":"alice@example.com"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	t.Setenv("AKPROXY_PUBLIC_URL", "https://proxy.example.com/gw/v1")
	out.Reset()
	errOut.Reset()
	if err := Execute(&out, &errOut, []string{"--lang", "en", "status", "--json"}, WithPaths(paths)); err != nil {
		t.Fatalf("status live failed: %v (stderr=%q)", err, errOut.String())
	}
	var liveDTO StatusDTO
	if err := json.Unmarshal(out.Bytes(), &liveDTO); err != nil {
		t.Fatal(err)
	}
	wantAddr := "http://127.0.0.1:" + strconv.Itoa(port)
	if !liveDTO.Initialized || !liveDTO.ProxyRunning || liveDTO.BoundAddress != wantAddr || liveDTO.SavedAddress != wantAddr ||
		liveDTO.PublicURL != "https://proxy.example.com/gw" || liveDTO.ListenMode != "local" || liveDTO.ProxyMode != "system" || liveDTO.RoutingStrategy != "fill-first" {
		t.Fatalf("unexpected live StatusDTO: %+v", liveDTO)
	}
	if liveDTO.Counts.ClientKeys != 2 || liveDTO.Counts.APISources != 1 || liveDTO.Counts.OAuthAccounts != 1 || liveDTO.Counts.KeyPlanAccounts != 1 || liveDTO.Counts.TotalAccounts != 2 {
		t.Fatalf("unexpected StatusDTO counts: %+v", liveDTO.Counts)
	}
	// Verify legacy v1 sources.json was NOT modified.
	afterBytes, _ := os.ReadFile(sourcesPath)
	afterInfo, _ := os.Stat(sourcesPath)
	if string(afterBytes) != legacyV1 || !afterInfo.ModTime().Equal(beforeInfo.ModTime()) {
		t.Fatalf("status mutated legacy v1 sources.json!")
	}

	// 3. Invalid AKPROXY_PUBLIC_URL warns on stderr (not stdout) without leaking credentials; human output has zero Chinese.
	t.Setenv("AKPROXY_PUBLIC_URL", "https://bob:supersecret@bad.example/v1?x=1")
	out.Reset()
	errOut.Reset()
	if err := Execute(&out, &errOut, []string{"--lang", "en", "status"}, WithPaths(paths)); err != nil {
		t.Fatalf("status human failed: %v", err)
	}
	if containsHan(out.String()) || containsHan(errOut.String()) ||
		strings.Contains(out.String(), "supersecret") || strings.Contains(errOut.String(), "supersecret") ||
		strings.Contains(out.String(), "AKPROXY_PUBLIC_URL") || !strings.Contains(errOut.String(), "AKPROXY_PUBLIC_URL") {
		t.Fatalf("status human warning stream separation = out:%q err:%q", out.String(), errOut.String())
	}
}

func TestDoctorCommandExitCodesRedactionAndOffline(t *testing.T) {
	t.Setenv("AKPROXY_LANG", "en")
	t.Setenv("AKPROXY_PORT", "")
	t.Setenv("AKPROXY_CLIENT_KEY", "")
	t.Setenv("HTTP_PROXY", "http://127.0.0.1:1")

	fakeHome := filepath.Join(t.TempDir(), "home-alice-secret")
	if err := os.MkdirAll(filepath.Join(fakeHome, ".local", "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	prevHome := userHomeDir
	prevFind := findAgentBin
	prevFetch := fetchModels
	t.Cleanup(func() {
		userHomeDir = prevHome
		findAgentBin = prevFind
		fetchModels = prevFetch
	})
	userHomeDir = func() (string, error) { return fakeHome, nil }
	findAgentBin = func(name string) (string, bool) {
		if name == "claude" {
			return filepath.Join(fakeHome, ".local", "bin", "claude"), true
		}
		return "", false
	}
	fetchModels = nil

	// 1. Live healthy server + custom proxy with credentials + OAuth account -> exit 0, privacy-redacted by default!
	var modelsStatus atomic.Int32
	modelsStatus.Store(http.StatusOK)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/healthz":
			w.WriteHeader(http.StatusOK)
		case "/v1/models":
			st := int(modelsStatus.Load())
			if st != http.StatusOK {
				http.Error(w, "denied", st)
				return
			}
			_, _ = io.WriteString(w, `{"data":[{"id":"claude-sonnet-4-6"}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	port := srv.Listener.Addr().(*net.TCPAddr).Port

	clientKey := "sk-doctor-secret-999999999"
	profileDir := filepath.Join(fakeHome, "profile")
	if err := os.MkdirAll(filepath.Join(profileDir, "auths"), 0o700); err != nil {
		t.Fatal(err)
	}
	paths := desktop.ResolveDir(profileDir)
	cfgBody := "host: \"127.0.0.1\"\nport: " + strconv.Itoa(port) + "\nauth-dir: \"" + filepath.ToSlash(paths.Auth) + "\"\nproxy-url: \"socks5h://bob:topsecretpw@127.0.0.1:7890\"\napi-keys:\n  - \"" + clientKey + "\"\n"
	if err := os.WriteFile(paths.Config, []byte(cfgBody), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(paths.Auth, "codex-1.json"), []byte(`{"type":"codex","email":"alice@secret-corp.example"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	var out, errOut bytes.Buffer
	if err := Execute(&out, &errOut, []string{"--lang", "en", "doctor", "--json"}, WithPaths(paths)); err != nil {
		t.Fatalf("doctor healthy failed: %v (stdout=%s stderr=%s)", err, out.String(), errOut.String())
	}
	if errOut.Len() != 0 {
		t.Fatalf("doctor healthy stderr = %q", errOut.String())
	}
	rawJSON := out.String()
	for _, secret := range []string{clientKey, "topsecretpw", "bob:", "alice@secret-corp.example", "home-alice-secret"} {
		if strings.Contains(rawJSON, secret) {
			t.Fatalf("doctor default output LEAKED %q:\n%s", secret, rawJSON)
		}
	}
	var docDTO DoctorDTO
	if err := json.Unmarshal(out.Bytes(), &docDTO); err != nil {
		t.Fatal(err)
	}
	if !docDTO.Initialized || !docDTO.Redacted || docDTO.Offline || docDTO.Summary.Fail != 0 {
		t.Fatalf("unexpected healthy DoctorDTO: %+v", docDTO)
	}

	// 2. --unredacted and --accounts reveal email and home path, STILL never leak API key or proxy password!
	for _, flag := range []string{"--unredacted", "--accounts"} {
		out.Reset()
		errOut.Reset()
		if err := Execute(&out, &errOut, []string{"--lang", "en", "doctor", flag, "--json"}, WithPaths(paths)); err != nil {
			t.Fatalf("doctor %s failed: %v", flag, err)
		}
		if !strings.Contains(out.String(), "alice@secret-corp.example") || !strings.Contains(out.String(), "home-alice-secret") {
			t.Fatalf("doctor %s did not unredact email/path:\n%s", flag, out.String())
		}
		if strings.Contains(out.String(), clientKey) || strings.Contains(out.String(), "topsecretpw") {
			t.Fatalf("doctor %s leaked key/proxy password:\n%s", flag, out.String())
		}
	}

	// 3. --offline skips live_proxy with status "skipped" and exits 0 even when /v1/models would fail!
	modelsStatus.Store(http.StatusUnauthorized)
	out.Reset()
	errOut.Reset()
	if err := Execute(&out, &errOut, []string{"--lang", "en", "doctor", "--offline", "--json"}, WithPaths(paths)); err != nil {
		t.Fatalf("doctor --offline failed: %v (out=%s)", err, out.String())
	}
	docDTO = DoctorDTO{}
	if err := json.Unmarshal(out.Bytes(), &docDTO); err != nil {
		t.Fatal(err)
	}
	var liveStatus DoctorCheckStatus
	for _, c := range docDTO.Checks {
		if c.ID == "live_proxy" {
			liveStatus = c.Status
		}
	}
	if !docDTO.Offline || liveStatus != CheckSkipped || docDTO.Summary.Fail != 0 {
		t.Fatalf("doctor --offline liveStatus=%q summary=%+v", liveStatus, docDTO.Summary)
	}

	// 4. Online with /v1/models 401 -> exit 1, full JSON report on stdout, empty stderr!
	out.Reset()
	errOut.Reset()
	err := Execute(&out, &errOut, []string{"--lang", "en", "doctor", "--json"}, WithPaths(paths))
	if err == nil || ExitCode(err) != 1 || errOut.Len() != 0 {
		t.Fatalf("doctor auth fail expected exit 1 & empty stderr: err=%v exit=%d stderr=%q", err, ExitCode(err), errOut.String())
	}
	docDTO = DoctorDTO{}
	if err := json.Unmarshal(out.Bytes(), &docDTO); err != nil || docDTO.Summary.Fail == 0 {
		t.Fatalf("doctor fail DTO = %+v err=%v", docDTO, err)
	}

	// 5. Uninitialized dir + --offline -> exit 0, initialized: false, zero writes, spec-aligned CLI install hint!
	emptyDir := t.TempDir()
	out.Reset()
	errOut.Reset()
	t.Setenv("PATH", "")
	if err := Execute(&out, &errOut, []string{"--lang", "en", "doctor", "--offline"}, WithPaths(desktop.ResolveDir(emptyDir))); err != nil {
		t.Fatalf("doctor uninit --offline failed: %v (stderr=%q)", err, errOut.String())
	}
	if containsHan(out.String()) || errOut.Len() != 0 {
		t.Fatalf("doctor human en = %q stderr=%q", out.String(), errOut.String())
	}
	if strings.Contains(out.String(), "Enable CLI installation") || !strings.Contains(out.String(), "install the CLI command automatically") {
		t.Fatalf("doctor CLI install hint contradicts spec:\n%s", out.String())
	}
	if entries, err := os.ReadDir(emptyDir); err != nil || len(entries) != 0 {
		t.Fatalf("doctor mutated empty dir: %v", entries)
	}

	// 5b. Corrupt existing config.yaml reports initialized=false and client_keys skipped due to invalid config (not uninitialized).
	corruptDir := t.TempDir()
	corruptPaths := desktop.ResolveDir(corruptDir)
	if err := os.WriteFile(corruptPaths.Config, []byte("- not-a-map\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	errOut.Reset()
	err = Execute(&out, &errOut, []string{"--lang", "en", "doctor", "--offline", "--json"}, WithPaths(corruptPaths))
	if err == nil || ExitCode(err) != 1 || errOut.Len() != 0 {
		t.Fatalf("doctor corrupt config expected exit 1: err=%v exit=%d stderr=%q", err, ExitCode(err), errOut.String())
	}
	docDTO = DoctorDTO{}
	if uErr := json.Unmarshal(out.Bytes(), &docDTO); uErr != nil {
		t.Fatal(uErr)
	}
	if docDTO.Initialized {
		t.Fatalf("corrupt config should report initialized=false: %+v", docDTO)
	}
	var keySkipSummary string
	for _, c := range docDTO.Checks {
		if c.ID == "client_keys" {
			keySkipSummary = c.Summary
		}
	}
	if !strings.Contains(keySkipSummary, "config.yaml is invalid") {
		t.Fatalf("corrupt config client_keys summary = %q, want invalid config skip reason", keySkipSummary)
	}

	// 5c. Forward-slash Windows home path with spaces redacts cleanly to ~.
	spacedHome := filepath.Join(t.TempDir(), "Alice Smith")
	userHomeDir = func() (string, error) { return spacedHome, nil }
	slashedTarget := filepath.ToSlash(spacedHome) + "/profile/config.yaml"
	if got := redactHomePath(slashedTarget, true); strings.Contains(got, "Alice Smith") || !strings.HasPrefix(got, "~") {
		t.Fatalf("redactHomePath(%q) = %q, expected ~ prefix without username", slashedTarget, got)
	}
	userHomeDir = func() (string, error) { return fakeHome, nil }

	// 6. Unable to check (resolveUserPaths fails) -> exit 2!
	prevResolve := resolveUserPaths
	resolveUserPaths = func() (desktop.Paths, error) {
		return desktop.Paths{}, desktop.NewAppError(desktop.ErrCodeConfigRead, "", "", nil)
	}
	t.Cleanup(func() { resolveUserPaths = prevResolve })
	t.Setenv("AKPROXY_CONFIG_DIR", "")
	out.Reset()
	errOut.Reset()
	err = Execute(&out, &errOut, []string{"--lang", "en", "doctor", "--offline"})
	if err == nil || ExitCode(err) != 2 {
		t.Fatalf("doctor unable to check expected exit 2, got err=%v exit=%d stderr=%q", err, ExitCode(err), errOut.String())
	}
}

func TestConnectAndSafeEnvCommand(t *testing.T) {
	t.Setenv("AKPROXY_LANG", "en")
	t.Setenv("AKPROXY_PORT", "")
	t.Setenv("AKPROXY_CLIENT_KEY", "")
	t.Setenv("AKPROXY_PUBLIC_URL", "")

	trickyKey := "sk-a'b\\c$HOME\"d;e\u2019f-9999"
	paths := setupIsolatedProfile(t, 8317, []string{"sk-primary-11111111", trickyKey}, map[string]string{
		trickyKey: "tricky",
	})

	// 1. connect default: masked key, Base URL /v1, Docs /docs, optional --curl, zero plaintext key!
	var out, errOut bytes.Buffer
	if err := Execute(&out, &errOut, []string{"--lang", "en", "connect", "--curl"}, WithPaths(paths)); err != nil {
		t.Fatalf("connect failed: %v (stderr=%q)", err, errOut.String())
	}
	if errOut.Len() != 0 || containsHan(out.String()) {
		t.Fatalf("connect human bad output: out=%q err=%q", out.String(), errOut.String())
	}
	if strings.Contains(out.String(), "sk-primary-11111111") {
		t.Fatalf("connect leaked plaintext key without --reveal:\n%s", out.String())
	}
	for _, want := range []string{"http://127.0.0.1:8317/v1", "http://127.0.0.1:8317/docs", "curl -sS"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("connect missing %q:\n%s", want, out.String())
		}
	}

	// 2. connect --reveal --json with AKPROXY_PUBLIC_URL and --client-key tricky.
	t.Setenv("AKPROXY_PUBLIC_URL", "https://api.example.com/proxy/v1")
	out.Reset()
	errOut.Reset()
	if err := Execute(&out, &errOut, []string{"--client-key", "tricky", "connect", "--reveal", "--curl", "--json"}, WithPaths(paths)); err != nil {
		t.Fatalf("connect --reveal --json failed: %v (stderr=%q)", err, errOut.String())
	}
	var connDTO ConnectDTO
	if err := json.Unmarshal(out.Bytes(), &connDTO); err != nil {
		t.Fatal(err)
	}
	if connDTO.BaseURL != "https://api.example.com/proxy/v1" || connDTO.AnthropicBaseURL != "https://api.example.com/proxy" ||
		connDTO.DocsURL != "https://api.example.com/proxy/docs" || connDTO.Key.APIKey != trickyKey || !connDTO.Revealed {
		t.Fatalf("unexpected ConnectDTO: %+v", connDTO)
	}

	// Invalid AKPROXY_PUBLIC_URL fails exit 2 without echoing credentials.
	t.Setenv("AKPROXY_PUBLIC_URL", "https://u:pwsecret@bad.example/v1")
	out.Reset()
	errOut.Reset()
	err := Execute(&out, &errOut, []string{"--lang", "en", "connect"}, WithPaths(paths))
	if err == nil || ExitCode(err) != 2 || strings.Contains(errOut.String(), "pwsecret") {
		t.Fatalf("invalid AKPROXY_PUBLIC_URL = err:%v exit:%d stderr:%q", err, ExitCode(err), errOut.String())
	}
	t.Setenv("AKPROXY_PUBLIC_URL", "")

	// 3. SAFE env WITHOUT --reveal: NEVER emits *_API_KEY or masked placeholder keys!
	out.Reset()
	errOut.Reset()
	if err := Execute(&out, &errOut, []string{"--lang", "en", "env"}, WithPaths(paths)); err != nil {
		t.Fatalf("env default failed: %v (stderr=%q)", err, errOut.String())
	}
	if strings.Contains(out.String(), "API_KEY") || strings.Contains(out.String(), "sk-") || strings.Contains(out.String(), "…") {
		t.Fatalf("env without --reveal MUST NOT emit any API key or masked placeholder:\n%s", out.String())
	}
	if !strings.Contains(out.String(), "export OPENAI_BASE_URL='http://127.0.0.1:8317/v1'") ||
		!strings.Contains(out.String(), "export ANTHROPIC_BASE_URL='http://127.0.0.1:8317'") {
		t.Fatalf("env stdout missing BASE_URLs:\n%s", out.String())
	}
	if !strings.Contains(errOut.String(), "--reveal") || containsHan(errOut.String()) {
		t.Fatalf("env without --reveal missing English --reveal hint on stderr: %q", errOut.String())
	}

	// 4. env --json WITHOUT --reveal: structured hint, NO prose stderr, NO keys in vars!
	out.Reset()
	errOut.Reset()
	if err := Execute(&out, &errOut, []string{"--lang", "en", "env", "--json"}, WithPaths(paths)); err != nil {
		t.Fatalf("env --json failed: %v", err)
	}
	if errOut.Len() != 0 {
		t.Fatalf("env --json MUST NOT emit prose stderr warnings: %q", errOut.String())
	}
	var envDTO EnvDTO
	if err := json.Unmarshal(out.Bytes(), &envDTO); err != nil {
		t.Fatal(err)
	}
	if envDTO.Revealed || len(envDTO.Vars) != 2 || envDTO.Vars["OPENAI_API_KEY"] != "" || envDTO.Vars["ANTHROPIC_API_KEY"] != "" ||
		!slices.Equal(envDTO.OmittedSecrets, []string{"OPENAI_API_KEY", "ANTHROPIC_API_KEY"}) || envDTO.Hint == "" {
		t.Fatalf("unexpected env --json DTO: %+v", envDTO)
	}

	// 5. Shell escaping across all 4 shells (sh, fish, pwsh, dotenv) with --reveal and --format!
	shellCases := []struct {
		shell  string
		format string
		want   []string
	}{
		{
			shell:  "sh",
			format: "openai",
			want: []string{
				"export OPENAI_BASE_URL='http://127.0.0.1:8317/v1'",
				`export OPENAI_API_KEY='sk-a'\''b\c$HOME"d;e’f-9999'`,
			},
		},
		{
			shell:  "fish",
			format: "anthropic",
			want: []string{
				"set -gx ANTHROPIC_BASE_URL 'http://127.0.0.1:8317'",
				`set -gx ANTHROPIC_API_KEY 'sk-a\'b\\c$HOME"d;e’f-9999'`,
			},
		},
		{
			shell:  "pwsh",
			format: "openai",
			want: []string{
				"$env:OPENAI_BASE_URL = 'http://127.0.0.1:8317/v1'",
				"$env:OPENAI_API_KEY = 'sk-a''b\\c$HOME\"d;e\u2019\u2019f-9999'",
			},
		},
		{
			shell:  "dotenv",
			format: "all",
			want: []string{
				"OPENAI_BASE_URL=http://127.0.0.1:8317/v1",
				`OPENAI_API_KEY="sk-a'b\\c\$HOME\"d;e’f-9999"`,
				"ANTHROPIC_BASE_URL=http://127.0.0.1:8317",
			},
		},
	}
	for _, tc := range shellCases {
		out.Reset()
		errOut.Reset()
		if err := Execute(&out, &errOut, []string{"--client-key", "tricky", "env", "--reveal", "--shell", tc.shell, "--format", tc.format}, WithPaths(paths)); err != nil {
			t.Fatalf("env --shell %s --format %s failed: %v (stderr=%q)", tc.shell, tc.format, err, errOut.String())
		}
		if errOut.Len() != 0 {
			t.Fatalf("env --reveal stderr = %q", errOut.String())
		}
		for _, w := range tc.want {
			if !strings.Contains(out.String(), w) {
				t.Fatalf("env --shell %s output missing %q:\n%s", tc.shell, w, out.String())
			}
		}
	}

	// 6. Invalid --shell or --format -> exit 2.
	for _, bad := range [][]string{
		{"env", "--shell", "cmd"},
		{"env", "--format", "gemini"},
	} {
		out.Reset()
		errOut.Reset()
		if err := Execute(&out, &errOut, bad, WithPaths(paths)); err == nil || ExitCode(err) != 2 {
			t.Fatalf("%v expected exit 2, got err=%v exit=%d", bad, err, ExitCode(err))
		}
	}
}

func TestHealthcheckCommandFastPathWaitAndAdmin(t *testing.T) {
	t.Setenv("AKPROXY_LANG", "en")
	t.Setenv("HTTP_PROXY", "http://127.0.0.1:1")
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:1")
	for _, k := range []string{"HOME", "XDG_CONFIG_HOME", "APPDATA", "LOCALAPPDATA", "USERPROFILE", "AKPROXY_CONFIG_DIR"} {
		t.Setenv(k, "")
	}

	prevResolve := resolveUserPaths
	prevInterval := healthcheckPollInterval
	healthcheckPollInterval = 15 * time.Millisecond
	t.Cleanup(func() {
		resolveUserPaths = prevResolve
		healthcheckPollInterval = prevInterval
	})
	// Prove fast-path healthcheck NEVER invokes desktop.Resolve() / os.UserConfigDir()!
	resolveUserPaths = func() (desktop.Paths, error) {
		t.Fatal("fast-path healthcheck MUST NOT call os.UserConfigDir() / desktop.Resolve()")
		return desktop.Paths{}, nil
	}

	var hits atomic.Int32
	var healthyAfter atomic.Int32
	healthyAfter.Store(1)
	var redirectMode atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if redirectMode.Load() {
			http.Redirect(w, r, "http://example.invalid/redirected", http.StatusFound)
			return
		}
		n := hits.Add(1)
		if r.URL.Path == "/healthz" || r.URL.Path == "/health" {
			if n < healthyAfter.Load() {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, `{"status":"ok"}`)
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(srv.Close)
	port := srv.Listener.Addr().(*net.TCPAddr).Port

	// 1. Healthy via --port: silent stdout & stderr, exit 0.
	var out, errOut bytes.Buffer
	if err := Execute(&out, &errOut, []string{"--port", strconv.Itoa(port), "healthcheck"}); err != nil {
		t.Fatalf("healthcheck --port failed: %v (stderr=%q)", err, errOut.String())
	}
	if out.Len() != 0 || errOut.Len() != 0 {
		t.Fatalf("healthy human healthcheck should be silent: out=%q err=%q", out.String(), errOut.String())
	}

	// 2. Healthy via --admin + WAILS_SERVER_PORT + --json.
	t.Setenv("WAILS_SERVER_PORT", strconv.Itoa(port))
	out.Reset()
	errOut.Reset()
	if err := Execute(&out, &errOut, []string{"healthcheck", "--admin", "--json"}); err != nil {
		t.Fatalf("healthcheck --admin --json failed: %v (stderr=%q)", err, errOut.String())
	}
	var hcDTO HealthcheckDTO
	if err := json.Unmarshal(out.Bytes(), &hcDTO); err != nil {
		t.Fatal(err)
	}
	if !hcDTO.Healthy || hcDTO.Target != "admin" || !strings.HasSuffix(hcDTO.URL, "/health") || hcDTO.StatusCode != 200 {
		t.Fatalf("unexpected admin HealthcheckDTO: %+v", hcDTO)
	}

	// 3. --url host:port with --wait polling (503 -> 503 -> 200) succeeds on attempt 3!
	hits.Store(0)
	healthyAfter.Store(3)
	out.Reset()
	errOut.Reset()
	if err := Execute(&out, &errOut, []string{"healthcheck", "--url", "127.0.0.1:" + strconv.Itoa(port), "--wait", "--timeout", "2s", "--json"}); err != nil {
		t.Fatalf("healthcheck --wait failed: %v (out=%s stderr=%q)", err, out.String(), errOut.String())
	}
	hcDTO = HealthcheckDTO{}
	if err := json.Unmarshal(out.Bytes(), &hcDTO); err != nil || !hcDTO.Healthy || hcDTO.Attempts < 3 {
		t.Fatalf("healthcheck --wait DTO = %+v err=%v", hcDTO, err)
	}

	// 4. --wait timeout expires on persistent 503 -> exit 1!
	hits.Store(0)
	healthyAfter.Store(9999)
	out.Reset()
	errOut.Reset()
	err := Execute(&out, &errOut, []string{"--lang", "en", "healthcheck", "--url", srv.URL, "--wait", "--timeout", "70ms"})
	if err == nil || ExitCode(err) != 1 || out.Len() != 0 || !strings.Contains(errOut.String(), "503") || containsHan(errOut.String()) {
		t.Fatalf("healthcheck --wait timeout = err:%v exit:%d out:%q stderr:%q", err, ExitCode(err), out.String(), errOut.String())
	}

	// 5. Redirect 302 MUST NOT be followed (CheckRedirect: ErrUseLastResponse) -> exit 1!
	redirectMode.Store(true)
	out.Reset()
	errOut.Reset()
	err = Execute(&out, &errOut, []string{"healthcheck", "--url", srv.URL, "--json"})
	redirectMode.Store(false)
	if err == nil || ExitCode(err) != 1 || errOut.Len() != 0 {
		t.Fatalf("healthcheck 302 expected exit 1 & empty stderr: err=%v exit=%d stderr=%q", err, ExitCode(err), errOut.String())
	}
	hcDTO = HealthcheckDTO{}
	if err := json.Unmarshal(out.Bytes(), &hcDTO); err != nil || hcDTO.Healthy || hcDTO.StatusCode != http.StatusFound {
		t.Fatalf("healthcheck 302 DTO = %+v err=%v", hcDTO, err)
	}

	// 6. Ctrl+C / context cancel during --wait -> exit 130!
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	t.Cleanup(cancel)
	out.Reset()
	errOut.Reset()
	err = Execute(&out, &errOut, []string{"healthcheck", "--url", srv.URL, "--wait", "--timeout", "5s"}, WithContext(ctx))
	if err == nil || ExitCode(err) != 130 {
		t.Fatalf("cancelled healthcheck --wait expected exit 130, got err=%v exit=%d", err, ExitCode(err))
	}

	// 7. Bad --url (incl. scheme-less userinfo, path, IPv6 zone, credentials without leaking) and bad --timeout -> exit 2!
	for _, badArgs := range [][]string{
		{"healthcheck", "--url", "ftp://127.0.0.1:8317"},
		{"healthcheck", "--url", "http://user:pwleak@127.0.0.1:8317"},
		{"healthcheck", "--url", "secretuser@127.0.0.1:8317"},
		{"healthcheck", "--url", "127.0.0.1/foo:8317"},
		{"healthcheck", "--url", "[fe80::1%eth0]:8317"},
		{"healthcheck", "--url", "not-a-host-port"},
		{"healthcheck", "--url", srv.URL, "--timeout", "0s"},
		{"healthcheck", "--url", srv.URL, "--timeout=-1s"},
		{"healthcheck", "--url", srv.URL, "--timeout", "nope"},
	} {
		out.Reset()
		errOut.Reset()
		err := Execute(&out, &errOut, append([]string{"--lang", "en"}, badArgs...))
		if err == nil || ExitCode(err) != 2 || strings.Contains(errOut.String(), "pwleak") || strings.Contains(errOut.String(), "secretuser") {
			t.Fatalf("%v expected exit 2 no leak: err=%v exit=%d stderr=%q", badArgs, err, ExitCode(err), errOut.String())
		}
	}
}

func TestSettingValidateCommandAndAliases(t *testing.T) {
	t.Setenv("AKPROXY_LANG", "en")

	// 1. Valid profile + legacy v1 sources.json -> exit 0, zero writes, aliases work!
	paths := setupIsolatedProfile(t, 8317, []string{"sk-validate-111111"}, nil)
	sourcesPath := filepath.Join(paths.Root, "sources.json")
	legacyV1 := `{"version":1,"sources":[{"id":"c1","page":"custom","apiKey":"k1","label":"Custom","bindings":{}}]}`
	if err := os.WriteFile(sourcesPath, []byte(legacyV1), 0o600); err != nil {
		t.Fatal(err)
	}
	past := time.Now().Add(-1 * time.Hour).Truncate(time.Second)
	if err := os.Chtimes(sourcesPath, past, past); err != nil {
		t.Fatal(err)
	}
	beforeInfo, _ := os.Stat(sourcesPath)

	for _, cmdName := range []string{"setting", "settings", "config"} {
		var out, errOut bytes.Buffer
		if err := Execute(&out, &errOut, []string{"--lang", "en", cmdName, "validate", "--json"}, WithPaths(paths)); err != nil {
			t.Fatalf("%s validate failed: %v (stderr=%q)", cmdName, err, errOut.String())
		}
		if errOut.Len() != 0 {
			t.Fatalf("%s validate stderr = %q", cmdName, errOut.String())
		}
		var dto SettingsValidateDTO
		if err := json.Unmarshal(out.Bytes(), &dto); err != nil {
			t.Fatal(err)
		}
		if !dto.Initialized || !dto.Valid || len(dto.Files) != 5 {
			t.Fatalf("%s validate DTO = %+v", cmdName, dto)
		}
		if dto.Files[1].File != "sources.json" || dto.Files[1].Status != CheckWarn || !dto.Files[1].Valid {
			t.Fatalf("legacy v1 sources.json file result = %+v", dto.Files[1])
		}
	}
	afterBytes, _ := os.ReadFile(sourcesPath)
	afterInfo, _ := os.Stat(sourcesPath)
	if string(afterBytes) != legacyV1 || !afterInfo.ModTime().Equal(beforeInfo.ModTime()) {
		t.Fatalf("setting validate mutated legacy v1 sources.json!")
	}

	// 2. Uninitialized dir -> exit 1, zero writes!
	uninit := t.TempDir()
	var out, errOut bytes.Buffer
	err := Execute(&out, &errOut, []string{"--lang", "en", "setting", "validate", "--json"}, WithPaths(desktop.ResolveDir(uninit)))
	if err == nil || ExitCode(err) != 1 || errOut.Len() != 0 {
		t.Fatalf("uninit setting validate = err:%v exit:%d stderr:%q", err, ExitCode(err), errOut.String())
	}
	if entries, err := os.ReadDir(uninit); err != nil || len(entries) != 0 {
		t.Fatalf("setting validate mutated uninit dir: %v", entries)
	}

	// 3. Corrupt / semantically invalid files -> exit 1 with exact error code.
	corruptCases := []struct {
		name     string
		file     string
		content  string
		wantCode string
	}{
		{"corrupt app.json", "app.json", `{broken`, string(desktop.ErrCodeConfigRead)},
		{"corrupt client_keys.json", "client_keys.json", `{"bad":1}`, string(desktop.ErrCodeConfigRead)},
		{"corrupt cli.json", "cli.json", `[1,2,3]`, string(desktop.ErrCodeConfigRead)},
		{"corrupt sources.json", "sources.json", `{"version":99,"sources":[]}`, string(desktop.ErrCodeConfigRead)},
		{"corrupt config.yaml multi-doc", "config.yaml", "host: 127.0.0.1\nport: 8317\napi-keys: [sk-1]\n---\n: bad\n", string(desktop.ErrCodeConfigRead)},
		{"invalid config.yaml 0 keys", "config.yaml", "host: 127.0.0.1\nport: 8317\napi-keys: []\n", string(desktop.ErrCodeNoClientKeys)},
		{"missing auth-dir", "config.yaml", "host: 127.0.0.1\nport: 8317\napi-keys:\n  - \"sk-ok-111111\"\n", string(desktop.ErrCodeInvalidAuthDir)},
		{"duplicate client keys", "config.yaml", "host: 127.0.0.1\nport: 8317\napi-keys:\n  - \"sk-dup\"\n  - \"sk-dup\"\n", string(desktop.ErrCodeDuplicateClientKey)},
		{"invalid listen host", "config.yaml", "host: \"http://127.0.0.1\"\nport: 8317\napi-keys:\n  - \"sk-ok-111111\"\n", string(desktop.ErrCodeInvalidListenHost)},
		{"overlong $2 secret-key", "config.yaml", "host: 127.0.0.1\nport: 8317\nremote-management:\n  secret-key: \"$2a$10$" + strings.Repeat("x", 70) + "\"\napi-keys:\n  - \"sk-ok-111111\"\n", string(desktop.ErrCodeConfigRead)},
	}
	for _, tc := range corruptCases {
		t.Run(tc.name, func(t *testing.T) {
			p := setupIsolatedProfile(t, 8317, []string{"sk-ok-111111"}, nil)
			if err := os.WriteFile(filepath.Join(p.Root, tc.file), []byte(tc.content), 0o600); err != nil {
				t.Fatal(err)
			}
			var o, e bytes.Buffer
			runErr := Execute(&o, &e, []string{"--lang", "en", "setting", "validate", "--json"}, WithPaths(p))
			if runErr == nil || ExitCode(runErr) != 1 || e.Len() != 0 {
				t.Fatalf("%s expected exit 1 & empty stderr: err=%v exit=%d stderr=%q", tc.name, runErr, ExitCode(runErr), e.String())
			}
			var dto SettingsValidateDTO
			if uErr := json.Unmarshal(o.Bytes(), &dto); uErr != nil || dto.Valid {
				t.Fatalf("%s DTO = %+v err=%v", tc.name, dto, uErr)
			}
			foundFail := false
			for _, f := range dto.Files {
				if f.File == tc.file && !f.Valid && f.Status == CheckFail && (tc.wantCode == "" || f.Code == tc.wantCode) {
					foundFail = true
				}
			}
			if !foundFail {
				t.Fatalf("%s did not mark %s as failed with code %s: %+v", tc.name, tc.file, tc.wantCode, dto.Files)
			}
		})
	}

	// 4. --verbose localizes detail label in zh-CN and en.
	pVerbose := setupIsolatedProfile(t, 8317, []string{"sk-ok-111111"}, nil)
	if err := os.WriteFile(filepath.Join(pVerbose.Root, "app.json"), []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	var zhOut, zhErr, enOut, enErr bytes.Buffer
	_ = Execute(&zhOut, &zhErr, []string{"--lang", "zh-CN", "--verbose", "setting", "validate"}, WithPaths(pVerbose))
	_ = Execute(&enOut, &enErr, []string{"--lang", "en", "--verbose", "setting", "validate"}, WithPaths(pVerbose))
	if !strings.Contains(zhOut.String(), "详情:") {
		t.Fatalf("zh-CN verbose setting validate missing localized 详情::\n%s", zhOut.String())
	}
	if !strings.Contains(enOut.String(), "detail:") || containsHan(enOut.String()) {
		t.Fatalf("en verbose setting validate unexpected:\n%s", enOut.String())
	}
}

func TestVersionAndCompletionFastPath(t *testing.T) {
	prevVer := Version
	prevCommit := BuildCommit
	prevMode := BuildMode
	prevResolve := resolveUserPaths
	Version = "1.5.0"
	BuildCommit = "abcdef123456"
	BuildMode = "cli"
	resolveUserPaths = func() (desktop.Paths, error) {
		t.Fatal("fast-path version/completion MUST NOT call os.UserConfigDir() / desktop.Resolve()")
		return desktop.Paths{}, nil
	}
	t.Cleanup(func() {
		Version = prevVer
		BuildCommit = prevCommit
		BuildMode = prevMode
		resolveUserPaths = prevResolve
	})

	for _, k := range []string{"HOME", "XDG_CONFIG_HOME", "APPDATA", "LOCALAPPDATA", "USERPROFILE", "AKPROXY_CONFIG_DIR"} {
		t.Setenv(k, "")
	}

	// 1. --version and -v remain strictly bare.
	for _, flag := range []string{"--version", "-v"} {
		var out, errOut bytes.Buffer
		if err := Execute(&out, &errOut, []string{flag}); err != nil {
			t.Fatalf("%s failed: %v", flag, err)
		}
		if out.String() != "1.5.0\n" || errOut.Len() != 0 {
			t.Fatalf("%s = out:%q err:%q", flag, out.String(), errOut.String())
		}
	}

	// 2. version --json emits rich metadata bound to desktop.AppName() and desktop.DefaultPort().
	var out, errOut bytes.Buffer
	if err := Execute(&out, &errOut, []string{"version", "--json"}); err != nil {
		t.Fatalf("version --json failed: %v (stderr=%q)", err, errOut.String())
	}
	var vDTO VersionDTO
	if err := json.Unmarshal(out.Bytes(), &vDTO); err != nil {
		t.Fatal(err)
	}
	if vDTO.SchemaVersion != 1 || vDTO.AppName != desktop.AppName() || vDTO.Version != "1.5.0" ||
		vDTO.Commit != "abcdef123456" || vDTO.Mode != "cli" || vDTO.DefaultPort != desktop.DefaultPort() ||
		vDTO.Platform != runtime.GOOS+"/"+runtime.GOARCH || vDTO.GoVersion != runtime.Version() {
		t.Fatalf("unexpected VersionDTO: %+v", vDTO)
	}

	// Human version under --lang en has zero Chinese.
	out.Reset()
	errOut.Reset()
	if err := Execute(&out, &errOut, []string{"--lang", "en", "version"}); err != nil {
		t.Fatalf("version human failed: %v", err)
	}
	if errOut.Len() != 0 || containsHan(out.String()) || !strings.Contains(out.String(), desktop.AppName()) || !strings.Contains(out.String(), "abcdef123456") {
		t.Fatalf("version human = %q err=%q", out.String(), errOut.String())
	}

	// 3. completion <bash|zsh|fish|powershell> and completions alias bound to desktop.AppName().
	appName := desktop.AppName()
	for _, tc := range []struct {
		args []string
	}{
		{[]string{"completion", "bash"}},
		{[]string{"completion", "zsh"}},
		{[]string{"completion", "fish"}},
		{[]string{"completion", "powershell"}},
		{[]string{"completions", "bash"}},
	} {
		out.Reset()
		errOut.Reset()
		if err := Execute(&out, &errOut, tc.args); err != nil {
			t.Fatalf("%v failed: %v (stderr=%q)", tc.args, err, errOut.String())
		}
		if errOut.Len() != 0 || !strings.Contains(out.String(), appName) {
			t.Fatalf("%v output missing appName %q (len=%d err=%q)", tc.args, appName, out.Len(), errOut.String())
		}
	}

	// 4. completion, version, and root meta flags refuse unknown shells/flags with exit 2 (zero UserConfigDir!).
	for _, badArgs := range [][]string{
		{"--lang", "en", "completion"},
		{"--lang", "en", "completion", "tcsh"},
		{"--lang", "en", "completion", "bash", "--bogus"},
		{"--lang", "en", "--json", "completion", "bash"},
		{"--lang", "en", "--bogus", "version"},
		{"--lang", "en", "--help", "--bogus"},
		{"--lang", "en", "--bogus", "-v"},
		{"--lang", "en", "--bogus", "completion", "bash"},
		{"--lang", "en", "--bogus", "--port", "8317", "healthcheck"},
	} {
		out.Reset()
		errOut.Reset()
		err := Execute(&out, &errOut, badArgs)
		if err == nil || ExitCode(err) != 2 || out.Len() != 0 {
			t.Fatalf("%v expected exit 2 no stdout: err=%v exit=%d out=%q stderr=%q", badArgs, err, ExitCode(err), out.String(), errOut.String())
		}
	}
}

func TestClientOriginURLIPv6AndMalformedHost(t *testing.T) {
	// Bare IPv6 ::1 and bracketed [::1] both format to http(s)://[::1]:<port>.
	for _, tc := range []struct {
		listen desktop.Listen
		want   string
	}{
		{desktop.Listen{Host: "::1", Port: 8317}, "http://[::1]:8317"},
		{desktop.Listen{Host: "[::1]", Port: 8317, TLSEnabled: true}, "https://[::1]:8317"},
		{desktop.Listen{Host: "::", Port: 8317}, "http://127.0.0.1:8317"},
		{desktop.Listen{Host: "[::]", Port: 8317}, "http://127.0.0.1:8317"},
		{desktop.Listen{Host: "0.0.0.0", Port: 8317}, "http://127.0.0.1:8317"},
		{desktop.Listen{Host: "", Port: 8317}, "http://127.0.0.1:8317"},
	} {
		got, err := clientOriginURL(tc.listen)
		if err != nil || got != tc.want {
			t.Fatalf("clientOriginURL(%+v) = (%q, %v), want %q", tc.listen, got, err, tc.want)
		}
	}

	// Malformed hosts fail with ErrCodeInvalidListenHost.
	for _, badHost := range []string{
		"http://127.0.0.1",
		"user@127.0.0.1",
		"127.0.0.1/path",
		"127.0.0.1:9999",
		"[::1",
		"[not-ip]",
		"host with space",
	} {
		if got, err := clientOriginURL(desktop.Listen{Host: badHost, Port: 8317}); err == nil {
			t.Fatalf("clientOriginURL(%q) unexpectedly succeeded: %q", badHost, got)
		} else if app := desktop.ClassifyError(err); app.Code != desktop.ErrCodeInvalidListenHost {
			t.Fatalf("clientOriginURL(%q) code = %s, want %s", badHost, app.Code, desktop.ErrCodeInvalidListenHost)
		}
	}
}
