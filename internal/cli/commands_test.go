package cli

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"akproxy/internal/control"
	"akproxy/internal/desktop"
)

func invoke(t *testing.T, want int, args ...string) string {
	t.Helper()
	var out, diag bytes.Buffer
	err := Execute(&out, &diag, args)
	if code := ExitCode(err); code != want {
		t.Fatalf("%v: exit %d, want %d (%s)", args, code, want, diag.String())
	}
	if want != 0 {
		if out.Len() != 0 {
			t.Fatalf("%v wrote to stdout on failure", args)
		}
		return diag.String()
	}
	if diag.Len() != 0 {
		t.Fatalf("%v unexpected diagnostics %q", args, diag.String())
	}
	return out.String()
}

func isolatedCLI(t *testing.T) string {
	t.Helper()
	root := filepath.Join(t.TempDir(), "absent")
	for _, name := range []string{"AKPROXY_SERVER", "AKPROXY_CLIENT_KEY", "AKPROXY_WEB_TOKEN", "AKPROXY_LANG"} {
		t.Setenv(name, "")
	}
	t.Setenv("AKPROXY_CONFIG_DIR", root)
	return root
}

func TestNoHostNeverCreatesState(t *testing.T) {
	root := isolatedCLI(t)
	for _, line := range []string{
		"status", "start", "stop", "restart", "port-fix", "log", "logs --path",
		"setting", "settings list", "config get service.port", "setting set service.port 8888", "setting reset app.language", "setting validate",
		"key list --reveal", "keys add", "key label old new", "keys rotate old", "key rm old -y",
		"source list", "sources show src", "source templates --refresh", "source add --url http://127.0.0.1 --api-key-stdin", "source refresh src", "source rm src",
		"login claude", "account login kimi", "accounts", "account list", "account show abc", "account reauth abc", "account refresh abc", "accounts rm abc",
		"usage", "models", "model", "model get", "model set abc", "model clear", "connect", "env", "agent list", "agents", "agent inspect pi", "doctor",
		"claude --help", "codex -v", "pi --model x", "opencode --version",
	} {
		got := invoke(t, 1, strings.Fields(line)...)
		if !strings.Contains(got, "SERVICE_NOT_RUNNING") {
			t.Errorf("%s: %s", line, got)
		}
	}
	for _, line := range []string{"serve", "init", "healthcheck", "--token secret status", "--bogus", "model bad", "source list --unknown"} {
		if strings.Contains(invoke(t, 2, strings.Fields(line)...), "secret") {
			t.Fatal("echoed an invalid token")
		}
	}
	for _, line := range []string{"-v", "--version"} {
		if got := invoke(t, 0, line); got != Version+"\n" {
			t.Fatal("non-bare version", got)
		}
	}
	if got := invoke(t, 0, "version", "--json"); !json.Valid([]byte(got)) {
		t.Fatal(got)
	}
	for _, line := range []string{"--help", "-h", "help status", "key --help", "completion bash", "completion zsh", "completion fish", "completion powershell"} {
		if invoke(t, 0, strings.Fields(line)...) == "" {
			t.Error(line)
		}
	}
	if _, err := os.Lstat(root); !os.IsNotExist(err) {
		t.Fatalf("wrote to %s", root)
	}
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(root, "cli.json")
	if err := WriteModelID(file, "keep"); err != nil {
		t.Fatal(err)
	}
	invoke(t, 1, "model", "clear")
	if got, err := ReadModelID(file); err != nil || got != "keep" {
		t.Fatal("removed local preference without host")
	}
}

func TestDynamicCompletionWithoutHost(t *testing.T) {
	root := isolatedCLI(t)
	for _, request := range []string{"__complete", "__completeNoDesc"} {
		var out, diag bytes.Buffer
		err := Execute(&out, &diag, []string{request, "sta"})
		if err != nil || !strings.Contains(out.String(), "status") || !strings.Contains(out.String(), "\n:") {
			t.Errorf("%s failed to complete status without a host", request)
		}
	}
	if _, err := os.Lstat(root); !os.IsNotExist(err) {
		t.Fatal("completion created local state")
	}
}

func TestFailedHostProbeNeverWrites(t *testing.T) {
	for _, tc := range []struct{ name, code string }{
		{"timeout", "SERVICE_NOT_RUNNING"},
		{"unauthorized", "REMOTE_AUTH_FAILED"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := isolatedCLI(t)
			probe := make(chan struct{}, 1)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || r.URL.Path != control.Prefix+"ping" {
					t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
					return
				}
				select {
				case probe <- struct{}{}:
				default:
					t.Error("repeated probe")
				}
				if tc.name == "timeout" {
					<-r.Context().Done()
					return
				}
				w.WriteHeader(http.StatusUnauthorized)
			}))
			defer srv.Close()
			raw := invoke(t, 1, "--server", srv.URL, "--json", "--lang", "en", "setting", "set", "service.port", "8888")
			if tc.name == "timeout" && !strings.Contains(raw, "Start the desktop app") {
				t.Fatalf("missing host startup hint: %s", raw)
			}
			var e desktop.AppError
			if len(probe) != 1 || json.Unmarshal([]byte(raw), &e) != nil || string(e.Code) != tc.code {
				t.Fatalf("expected %s after ping, got %s", tc.code, raw)
			}
			if _, err := os.Lstat(root); !os.IsNotExist(err) {
				t.Fatal("failed probe created local state")
			}
		})
	}
}

func TestErrorLanguageAndExitCodes(t *testing.T) {
	isolatedCLI(t)
	for _, tc := range []struct{ lang, part string }{{"en", "Cannot reach"}, {"zh-CN", "无法连接宿主"}} {
		raw := invoke(t, 1, "--lang", tc.lang, "status", "--json")
		var e desktop.AppError
		if json.Unmarshal([]byte(raw), &e) != nil || e.Code != desktop.ErrCodeServiceNotRunning || !strings.Contains(e.Message, tc.part) {
			t.Fatal(raw)
		}
	}
	if ExitCode(failure("CLI_INTERRUPTED")) != 130 {
		t.Fatal("interrupt")
	}
	if !strings.Contains(invoke(t, 2, "--server", "http://example.test", "status"), "HTTPS_REQUIRED") {
		t.Fatal("plaintext accepted")
	}
}

func serveCLI(t *testing.T, handler http.HandlerFunc) string {
	t.Helper()
	s := httptest.NewServer(control.RemoteAPI("web-test", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == control.Prefix+"ping" {
			_ = json.NewEncoder(w).Encode(desktop.AppName())
			return
		}
		handler(w, r)
	})))
	t.Cleanup(s.Close)
	t.Setenv("AKPROXY_WEB_TOKEN", "web-test")
	t.Setenv("AKPROXY_SERVER", s.URL)
	return s.URL
}

func TestConnectedConfirmationAndUsage(t *testing.T) {
	isolatedCLI(t)
	serveCLI(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != control.Prefix+"usage" {
			t.Errorf("unexpected mutation %s", r.URL.Path)
			return
		}
		var id string
		if json.NewDecoder(r.Body).Decode(&id) != nil || id != "copilot" {
			t.Error("lost usage filter")
		}
		_ = json.NewEncoder(w).Encode(control.Usage{Entries: []desktop.SubscriptionUsageEntry{{Service: id, Name: "Copilot"}}})
	})
	for _, line := range []string{"stop", "key rotate testing", "key rm testing", "source rm src", "accounts rm demo"} {
		if s := invoke(t, 2, append([]string{"--json"}, strings.Fields(line)...)...); !strings.Contains(s, "CLI_CONFIRM") {
			t.Error(s)
		}
	}
	var result []desktop.SubscriptionUsageEntry
	if err := json.Unmarshal([]byte(invoke(t, 0, "usage", "copilot", "--json")), &result); err != nil || len(result) != 1 || result[0].Service != "copilot" {
		t.Fatal("usage array changed", err)
	}
}

func TestLauncherJSONBeforeConnect(t *testing.T) {
	isolatedCLI(t)
	for _, name := range agents {
		t.Run(name, func(t *testing.T) {
			raw := invoke(t, 2, "--json", name)
			var e desktop.AppError
			if json.Unmarshal([]byte(raw), &e) != nil || e.Code != "CLI_USAGE" {
				t.Fatal(raw)
			}
		})
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected request %s", r.URL.Path)
	}))
	defer srv.Close()
	input := strings.NewReader("test-token\n")
	c := commandLine{ctx: context.Background(), in: bufio.NewReader(input), out: new(bytes.Buffer), diagnostics: new(bytes.Buffer)}
	err := c.execute([]string{"--server", srv.URL, "--token-stdin", "--json", "claude"})
	if c.client != nil {
		c.client.Close()
	}
	if ExitCode(err) != 2 || int64(input.Len()) != input.Size() {
		t.Fatalf("exit %d, unread bytes %d", ExitCode(err), input.Len())
	}
}

func TestStructuredTerminalOutput(t *testing.T) {
	isolatedCLI(t)
	const label = "中文  \u009d52;c;test\u009c\u009b2J\x7f\u009d"
	serveCLI(t, func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{"label": label, "next": "visible"})
	})
	for _, args := range [][]string{{"source", "show", "src"}, {"source", "show", "src", "--json"}} {
		raw := invoke(t, 0, args...)
		var got map[string]string
		if json.Unmarshal([]byte(raw), &got) != nil || got["label"] != label || got["next"] != "visible" {
			t.Fatalf("lost structured data: %q", raw)
		}
		if !slices.Contains(args, "--json") && strings.ContainsAny(raw, "\u009d\u009c\u009b\x7f") {
			t.Errorf("raw terminal controls: %q", raw)
		}
	}
}

func TestLauncherExitStatus(t *testing.T) {
	if os.Getenv("AKPROXY_TEST_EXIT_42") == "1" {
		os.Exit(42)
	}
	isolatedCLI(t)
	serveCLI(t, func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(control.Access{BaseURL: "http://127.0.0.1:8317", ClientKey: "test", Models: []string{"gpt-test"}})
	})
	previous := start
	t.Cleanup(func() { start = previous })
	checkExit := func(result error, want int) {
		t.Helper()
		start = func(Launch) error { return result }
		var out, diag bytes.Buffer
		err := Execute(&out, &diag, []string{"opencode"})
		if err != result || ExitCode(err) != want || out.Len() != 0 || diag.Len() != 0 {
			t.Errorf("want %v passed through as %d, got %v (%d), stdout %q, stderr %q", result, want, err, ExitCode(err), out.String(), diag.String())
		}
	}
	child := exec.Command(os.Args[0], "-test.run=^TestLauncherExitStatus$")
	child.Env = append(os.Environ(), "AKPROXY_TEST_EXIT_42=1")
	exit := child.Run()
	checkExit(exit, 42)
	checkExit(fmt.Errorf("agent: %w", exit), 42)
	if runtime.GOOS != "windows" {
		checkExit(exec.Command("/bin/sh", "-c", "kill -TERM $$").Run(), 130)
	}
	start = func(Launch) error { return os.ErrPermission }
	if got := invoke(t, 1, "opencode"); !strings.Contains(got, "CLI_AGENT_FAILED") {
		t.Error(got)
	}
	start = func(Launch) error { return failure("CLI_AGENT_MISSING") }
	if got := invoke(t, 1, "opencode"); !strings.Contains(got, "CLI_AGENT_MISSING") {
		t.Error(got)
	}
}

func TestLaunchersUseRemoteModelsAndScrubSecrets(t *testing.T) {
	root := isolatedCLI(t)
	const advertised = "https://proxy.example.test/prefix"
	const key = "selected-client"
	t.Setenv("SECRET_VAR", "web-test")
	server := serveCLI(t, func(w http.ResponseWriter, r *http.Request) {
		var k control.Key
		if err := json.NewDecoder(r.Body).Decode(&k); err != nil || k.Ref != "testing" {
			t.Error("wrong key selection", err)
		}
		a := control.Access{PublicURL: advertised, BaseURL: "http://127.0.0.1:8317"}
		if k.Reveal {
			a.ClientKey = key
		}
		if r.URL.Path == control.Prefix+"models" {
			a.Models = []string{"org/claude-sonnet", "gpt-test"}
		}
		_ = json.NewEncoder(w).Encode(a)
	})
	t.Setenv("AKPROXY_CLIENT_KEY", "testing")
	t.Setenv("AKPROXY_WEB_TOKEN", "must-not-inherit")
	base := []string{"--server", server, "--token-env", "SECRET_VAR"}
	run := func(code int, args ...string) string { return invoke(t, code, append(slices.Clone(base), args...)...) }
	if got := run(0, "env", "--json"); strings.Contains(got, "KEY") || strings.Contains(got, key) || !strings.Contains(got, advertised+"/v1") {
		t.Fatal(got)
	}
	if got := run(0, "models", "--filter", "*sonnet"); got != "org/claude-sonnet\n" {
		t.Error(got)
	}
	run(2, "models", "--filter", "[")
	run(0, "model", "set", "gpt-test")
	run(1, "model", "set", "stale")
	if id, err := ReadModelID(filepath.Join(root, "cli.json")); err != nil || id != "gpt-test" {
		t.Fatal("invalid selection overwrote saved default")
	}
	previous, oldPi := start, piUserDir
	t.Cleanup(func() { start = previous; piUserDir = oldPi })
	piUserDir = func() string { return root }
	for _, name := range agents {
		ran := false
		start = func(l Launch) error {
			ran = true
			if l.Dir != "" {
				defer os.RemoveAll(l.Dir)
			}
			tail := []string{"--help", "--json", "--server", "keep"}
			if l.Argv[0] != name || !slices.Equal(l.Argv[len(l.Argv)-len(tail):], tail) {
				t.Errorf("did not preserve args for %s", name)
			}
			env := mergeEnv([]string{"AKPROXY_WEB_TOKEN=x", "secret_var=y", "PATH=z", "akproxy_cli_key=stale-client"}, l)
			if slices.Contains(env, "akproxy_cli_key=stale-client") || slices.Contains(env, CodexKeyEnv+"="+key) != (name == "codex" || name == "pi") {
				t.Errorf("unexpected client key inheritance for %s", name)
			}
			combined := strings.Join(env, " ")
			if strings.Contains(combined, "AKPROXY_WEB_TOKEN") || strings.Contains(combined, "secret_var=") || !strings.Contains(combined, "PATH=z") {
				t.Error("child environment leaked")
			}
			combined += strings.Join(l.Argv, " ")
			if l.Dir != "" {
				files, _ := filepath.Glob(filepath.Join(l.Dir, "*.json"))
				for _, file := range files {
					data, _ := os.ReadFile(file)
					combined += string(data)
				}
			}
			for _, want := range []string{advertised, key, "org/claude-sonnet", "gpt-test"} {
				if !strings.Contains(combined, want) {
					t.Errorf("%s missing launch data", name)
				}
			}
			return nil
		}
		run(0, name, "--help", "--json", "--server", "keep")
		if !ran {
			t.Error(name, "never started")
		}
	}
	run(0, "model", "clear")
	if _, err := os.Stat(filepath.Join(root, "cli.json")); !os.IsNotExist(err) {
		t.Fatal("model clear")
	}
}

func TestShellQuoting(t *testing.T) {
	for shell, want := range map[string]string{"sh": `'a'\''b$'`, "pwsh": `'a''b$'`, "fish": `'a\'b$'`, "dotenv": `"a'b\$"`} {
		if got := shellQuote(shell, "a'b$"); got != want {
			t.Errorf("%s: %s", shell, got)
		}
	}
}

func TestLoginCallbackAndCancellation(t *testing.T) {
	isolatedCLI(t)
	for _, valid := range []bool{false, true} {
		t.Run(fmt.Sprint(valid), func(t *testing.T) {
			changes := make(chan string, 4)
			serveCLI(t, func(w http.ResponseWriter, r *http.Request) {
				var in control.Login
				if json.NewDecoder(r.Body).Decode(&in) != nil {
					t.Error("missing login request")
				}
				switch strings.TrimPrefix(r.URL.Path, control.Prefix) {
				case "login/start":
					fmt.Fprint(w, `{"session":"new"}`)
				case "login/status":
					if len(changes) == 0 {
						fmt.Fprint(w, `{"phase":"callback","url":"https://example.test/auth"}`)
					} else {
						fmt.Fprint(w, `{"phase":"complete"}`)
					}
				case "login/complete":
					if in.Callback != "fixture-callback" || in.Session != "new" {
						t.Error("wrong submission")
					}
					if valid {
						changes <- "complete"
						fmt.Fprint(w, "true")
					} else {
						w.WriteHeader(400)
						fmt.Fprint(w, `{"code":"INVALID_CALLBACK"}`)
					}
				case "login/cancel":
					changes <- "cancel"
					fmt.Fprint(w, "true")
				default:
					t.Error("unexpected login path")
				}
			})
			var out, diag bytes.Buffer
			err := Execute(&out, &diag, []string{"login", "claude", "--callback-url", "fixture-callback"})
			want := "cancel"
			if valid {
				want = "complete"
			}
			if len(changes) != 1 || <-changes != want || (err == nil) != valid || !strings.Contains(diag.String(), "https://example.test/auth") || strings.Contains(diag.String(), "fixture-callback") {
				t.Fatal("wrong session result", err)
			}
		})
	}
}

func TestRemoteProxyAddressPolicy(t *testing.T) {
	for _, tc := range []struct {
		name   string
		access control.Access
		allow  bool
		want   string
	}{
		{"advertised prefix", control.Access{PublicURL: "https://proxy.example.test/prefix/v1"}, false, "https://proxy.example.test/prefix/v1"},
		{"wildcard", control.Access{BaseURL: "http://127.0.0.1:8317", AllInterfaces: true}, false, "http://127.0.0.1:8317/v1"},
		{"explicit bind", control.Access{BaseURL: "https://private.example.test:8317"}, false, "https://private.example.test:8317/v1"},
		{"insecure public", control.Access{PublicURL: "http://proxy.example.test"}, false, ""},
		{"explicit opt-in", control.Access{PublicURL: "http://proxy.example.test"}, true, "http://proxy.example.test/v1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			isolatedCLI(t)
			serveCLI(t, func(w http.ResponseWriter, r *http.Request) {
				_ = json.NewEncoder(w).Encode(tc.access)
			})
			args := []string{"connect", "--json"}
			if tc.allow {
				args = append(args, "--allow-insecure-http")
			}
			if tc.want == "" {
				if got := invoke(t, 2, args...); !strings.Contains(got, "HTTPS_REQUIRED") {
					t.Fatal(got)
				}
				return
			}
			var got map[string]string
			if json.Unmarshal([]byte(invoke(t, 0, args...)), &got) != nil || got["baseUrl"] != tc.want {
				t.Fatal(got)
			}
		})
	}
}

func TestStatusLocalizesHostErrorAndHelpOmitsEnvironment(t *testing.T) {
	isolatedCLI(t)
	t.Setenv("AKPROXY_SERVER", "https://user:private@example.test")
	t.Setenv("AKPROXY_CLIENT_KEY", "private")
	if got := invoke(t, 0, "--help"); strings.Contains(got, "private") {
		t.Fatal("help echoed a confidential environment value")
	}
	serveCLI(t, func(w http.ResponseWriter, r *http.Request) {
		err := desktop.NewAppError(desktop.ErrCodePortInUse, "private", "", map[string]string{"port": "8317"})
		err.Detail = "private"
		_ = json.NewEncoder(w).Encode(control.Status{Mode: "desktop", Status: desktop.Status{ErrorDetail: err}})
	})
	for _, tc := range []struct{ lang, want string }{{"zh-CN", "端口 8317 已被其他程序占用"}, {"en", "Port 8317 is already in use"}} {
		for _, jsonFlag := range []string{"--json", "--json=false"} {
			got := invoke(t, 0, "status", "--lang", tc.lang, jsonFlag)
			if !strings.Contains(got, tc.want) || strings.Contains(got, "private") {
				t.Error("status disclosure or language mismatch", got)
			}
		}
	}
}
