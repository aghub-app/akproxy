package cli

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode"

	"akproxy/internal/desktop"
	"charm.land/gum/v2/filter"
	"github.com/spf13/cobra"
)

func setupIsolatedProfile(t *testing.T, port int, keys []string, labels map[string]string) desktop.Paths {
	t.Helper()
	root := t.TempDir()
	paths := desktop.ResolveDir(root)
	if err := os.MkdirAll(paths.Auth, 0o700); err != nil {
		t.Fatal(err)
	}
	if port <= 0 {
		port = desktop.DefaultPort()
	}
	if len(keys) == 0 {
		keys = []string{"sk-primary-key-000001"}
	}
	var keyLines strings.Builder
	for _, k := range keys {
		fmt.Fprintf(&keyLines, "  - %q\n", k)
	}
	cfg := fmt.Sprintf("host: \"127.0.0.1\"\nport: %d\nauth-dir: %q\napi-keys:\n%s", port, paths.Auth, keyLines.String())
	if err := os.WriteFile(paths.Config, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	if len(labels) > 0 {
		meta := make(map[string]clientKeyMeta, len(labels))
		for k, label := range labels {
			sum := sha256.Sum256([]byte(k))
			meta[hex.EncodeToString(sum[:])] = clientKeyMeta{Label: label}
		}
		body, err := json.MarshalIndent(clientKeysStore{Keys: meta}, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "client_keys.json"), append(body, '\n'), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return paths
}

func shaPrefix(key string, n int) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:])[:n]
}

func TestFastPathVersionAndHelpWithoutUserConfigDir(t *testing.T) {
	prevVer := Version
	Version = "1.2.3-rc.1"
	t.Cleanup(func() { Version = prevVer })

	// Unset all standard config/home env vars so os.UserConfigDir() cannot succeed
	// (or has no valid directory) and verify fast-path commands never touch it.
	for _, k := range []string{"HOME", "XDG_CONFIG_HOME", "APPDATA", "LOCALAPPDATA", "USERPROFILE", "AKPROXY_CONFIG_DIR", "AKPROXY_LANG"} {
		t.Setenv(k, "")
	}

	cases := []struct {
		name      string
		args      []string
		exactOut  string
		wantInOut string
	}{
		{name: "bare --version", args: []string{"--version"}, exactOut: "1.2.3-rc.1\n"},
		{name: "bare -v", args: []string{"-v"}, exactOut: "1.2.3-rc.1\n"},
		{name: "leading -v before launcher", args: []string{"-v", "claude"}, exactOut: "1.2.3-rc.1\n"},
		{name: "leading --version before launcher", args: []string{"--version", "codex"}, exactOut: "1.2.3-rc.1\n"},
		{name: "root --help", args: []string{"--help"}, wantInOut: desktop.AppName()},
		{name: "root -h", args: []string{"-h"}, wantInOut: "--verbose"},
		{name: "no args root help", args: nil, wantInOut: "--client-key"},
		{name: "leading -h claude", args: []string{"-h", "claude"}, wantInOut: "claude"},
		{name: "leading --help claude", args: []string{"--lang", "en", "--help", "claude"}, wantInOut: "Launch claude"},
		{name: "help claude", args: []string{"--lang", "en", "help", "claude"}, wantInOut: "Launch claude"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var out, errOut bytes.Buffer
			err := Execute(&out, &errOut, tc.args)
			if err != nil {
				t.Fatalf("Execute(%v) failed: %v (stderr=%q)", tc.args, err, errOut.String())
			}
			if ExitCode(err) != 0 {
				t.Fatalf("ExitCode = %d, want 0", ExitCode(err))
			}
			if errOut.Len() != 0 {
				t.Fatalf("stderr = %q, want empty", errOut.String())
			}
			if tc.exactOut != "" && out.String() != tc.exactOut {
				t.Fatalf("stdout = %q, want exact %q", out.String(), tc.exactOut)
			}
			if tc.wantInOut != "" && !strings.Contains(out.String(), tc.wantInOut) {
				t.Fatalf("stdout missing %q:\n%s", tc.wantInOut, out.String())
			}
		})
	}
}

func TestLauncherPreSplitterMatrix(t *testing.T) {
	t.Setenv("AKPROXY_PORT", "")
	t.Setenv("AKPROXY_CLIENT_KEY", "")
	t.Setenv("AKPROXY_CONFIG_DIR", "")
	t.Setenv("AKPROXY_LANG", "en")

	key1 := "sk-alpha-111111111111"
	key2 := "sk-beta-222222222222"
	paths := setupIsolatedProfile(t, 8317, []string{key1, key2}, map[string]string{
		key1: "primary",
		key2: "codex",
	})

	prevFetch := fetchModels
	prevStart := start
	prevPiUserDir := piUserDir
	piUserDir = func() string { return t.TempDir() }
	t.Cleanup(func() {
		fetchModels = prevFetch
		start = prevStart
		piUserDir = prevPiUserDir
	})

	var lastAddr, lastKey string
	var launched Launch
	launchCalls := 0
	fetchModels = func(address, apiKey string) ([]string, error) {
		lastAddr, lastKey = address, apiKey
		return []string{"claude-sonnet-4-6", "gpt-5.4-codex"}, nil
	}
	start = func(l Launch) error {
		launchCalls++
		launched = l
		if l.Dir != "" {
			defer os.RemoveAll(l.Dir)
		}
		return nil
	}

	resetCapture := func() {
		lastAddr, lastKey = "", ""
		launched = Launch{}
		launchCalls = 0
	}

	// 1. --flag=val and --flag val before launcher, zero leak into child argv.
	resetCapture()
	var out, errOut bytes.Buffer
	if err := Execute(&out, &errOut, []string{"--port=19001", "--client-key", "2", "--verbose", "--no-color=false", "claude", "--resume", "--foo=bar"}, WithPaths(paths)); err != nil {
		t.Fatalf("leading flags launch failed: %v (stderr=%q)", err, errOut.String())
	}
	if launchCalls != 1 || lastAddr != "http://127.0.0.1:19001" || lastKey != key2 {
		t.Fatalf("got calls=%d addr=%q key=%q", launchCalls, lastAddr, lastKey)
	}
	joined := strings.Join(launched.Argv, " ")
	for _, leaked := range []string{"--port", "--client-key", "--verbose", "--no-color"} {
		if strings.Contains(joined, leaked) {
			t.Fatalf("root flag %q leaked into child argv: %#v", leaked, launched.Argv)
		}
	}
	if !strings.HasSuffix(joined, "--resume --foo=bar") {
		t.Fatalf("trailing args not preserved: %#v", launched.Argv)
	}

	// 2. Repeated flags: last wins, no leak.
	resetCapture()
	if err := Execute(&out, &errOut, []string{"--port", "19002", "--port=19003", "codex", "exec", "hi"}, WithPaths(paths)); err != nil {
		t.Fatalf("repeated flags failed: %v", err)
	}
	if launchCalls != 1 || lastAddr != "http://127.0.0.1:19003" {
		t.Fatalf("repeated port got addr=%q", lastAddr)
	}
	if strings.Contains(strings.Join(launched.Argv, " "), "19002") {
		t.Fatalf("old repeated flag leaked: %#v", launched.Argv)
	}

	// 3. "--" stops root flag parsing before launcher without leaking "--"; "--" after launcher passes verbatim.
	resetCapture()
	if err := Execute(&out, &errOut, []string{"--port", "19004", "--", "opencode", "--", "--flag"}, WithPaths(paths)); err != nil {
		t.Fatalf("-- delimiter failed: %v", err)
	}
	if launchCalls != 1 || lastAddr != "http://127.0.0.1:19004" || strings.Join(launched.Argv, " ") != "opencode -- --flag" {
		t.Fatalf("opencode argv = %#v, addr = %q", launched.Argv, lastAddr)
	}

	// 4. Flag value equal to launcher name: --client-key codex claude --help
	resetCapture()
	if err := Execute(&out, &errOut, []string{"--client-key", "codex", "claude", "--help"}, WithPaths(paths)); err != nil {
		t.Fatalf("flag value == launcher name failed: %v", err)
	}
	if launchCalls != 1 || lastKey != key2 || !slices.Contains(launched.Argv, "--help") {
		t.Fatalf("expected claude --help with key2, got calls=%d key=%q argv=%#v", launchCalls, lastKey, launched.Argv)
	}

	// 5. Flag value equal to launcher name for non-launcher command: --config-dir <dir named "claude"> model get
	resetCapture()
	claudeNamedRoot := filepath.Join(t.TempDir(), "claude")
	if err := os.MkdirAll(claudeNamedRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	claudeNamedPaths := desktop.ResolveDir(claudeNamedRoot)
	if err := desktop.Ensure(claudeNamedPaths); err != nil {
		t.Fatal(err)
	}
	if err := WriteModelID(filepath.Join(claudeNamedRoot, "cli.json"), "saved-in-claude-dir"); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	errOut.Reset()
	if err := Execute(&out, &errOut, []string{"--config-dir", claudeNamedRoot, "model", "get"}); err != nil {
		t.Fatalf("--config-dir claude model get failed: %v (stderr=%q)", err, errOut.String())
	}
	if launchCalls != 0 || strings.TrimSpace(out.String()) != "saved-in-claude-dir" {
		t.Fatalf("got calls=%d out=%q", launchCalls, out.String())
	}

	// 6. claude --help, claude -v, claude --version, claude --json pass verbatim to child.
	for _, childFlag := range []string{"--help", "-v", "--version", "--json"} {
		resetCapture()
		out.Reset()
		errOut.Reset()
		if err := Execute(&out, &errOut, []string{"claude", childFlag}, WithPaths(paths)); err != nil {
			t.Fatalf("claude %s failed: %v (stderr=%q)", childFlag, err, errOut.String())
		}
		if launchCalls != 1 || !slices.Contains(launched.Argv, childFlag) {
			t.Fatalf("claude %s did not pass through: calls=%d argv=%#v", childFlag, launchCalls, launched.Argv)
		}
	}

	// 7. Reject incompatible --json before launcher (exit 2, outcome: unchanged, JSON error on stderr, empty stdout).
	for _, badArgs := range [][]string{
		{"--json", "claude"},
		{"--json=true", "codex", "exec"},
		{"--port", "19001", "--json", "pi"},
	} {
		resetCapture()
		out.Reset()
		errOut.Reset()
		err := Execute(&out, &errOut, badArgs, WithPaths(paths))
		if err == nil || ExitCode(err) != 2 {
			t.Fatalf("%v should fail with exit 2: err=%v code=%d", badArgs, err, ExitCode(err))
		}
		if launchCalls != 0 {
			t.Fatalf("%v launched child!", badArgs)
		}
		if out.Len() != 0 {
			t.Fatalf("%v wrote to stdout: %q", badArgs, out.String())
		}
		var env errorEnvelope
		if uErr := json.Unmarshal(errOut.Bytes(), &env); uErr != nil {
			t.Fatalf("%v stderr not valid JSON: %v\n%s", badArgs, uErr, errOut.String())
		}
		if env.Error.Code != string(ErrCodeCLIUsage) || env.Error.Outcome != OutcomeUnchanged {
			t.Fatalf("%v error envelope = %+v", badArgs, env.Error)
		}
	}

	// 8. Reject unknown leading flags and missing flag values (exit 2, outcome: unchanged, zero launch).
	for _, badArgs := range [][]string{
		{"--bogus", "claude"},
		{"--bogus=1", "codex"},
		{"-x", "opencode"},
		{"--port", "19001", "--unknown", "pi"},
		{"--lang", "en", "--bogus", "foo", "claude", "--help"},
		{"--bogus", "foo", "claude", "--help"},
		{"-x", "foo", "codex"},
		{"-hx", "foo", "pi"},
		{"--port"},
		{"--config-dir"},
		{"--client-key"},
		{"--lang"},
		{"--port=abc", "claude"},
		{"--port", "70000", "claude"},
	} {
		resetCapture()
		out.Reset()
		errOut.Reset()
		err := Execute(&out, &errOut, badArgs, WithPaths(paths))
		if err == nil || ExitCode(err) != 2 {
			t.Fatalf("%v should fail with exit 2: err=%v code=%d stderr=%q", badArgs, err, ExitCode(err), errOut.String())
		}
		if launchCalls != 0 {
			t.Fatalf("%v should not launch child", badArgs)
		}
		if out.Len() != 0 {
			t.Fatalf("%v wrote to stdout: %q", badArgs, out.String())
		}
		if !strings.Contains(errOut.String(), ": nothing was changed") {
			t.Fatalf("%v stderr missing nothing-was-changed: %q", badArgs, errOut.String())
		}
	}

	// 9. Child env scrubbing verifies AKPROXY_WEB_TOKEN & AKPROXY_CONTROL_TOKEN are removed for ALL launchers.
	baseEnv := []string{
		"PATH=/usr/bin",
		"AKPROXY_WEB_TOKEN=top-secret-web",
		"AKPROXY_CONTROL_TOKEN=top-secret-ctrl",
		"ANTHROPIC_API_KEY=old-anthropic-key",
	}
	for _, agent := range []string{"claude", "codex", "opencode", "pi"} {
		l, err := BuildLaunch(agent, "http://127.0.0.1:8317", key1, "claude-sonnet-4-6", []string{"claude-sonnet-4-6"}, nil)
		if err != nil {
			t.Fatalf("BuildLaunch(%s): %v", agent, err)
		}
		if l.Dir != "" {
			t.Cleanup(func() { os.RemoveAll(l.Dir) })
		}
		merged := mergeEnv(baseEnv, l)
		for _, item := range merged {
			if strings.HasPrefix(item, "AKPROXY_WEB_TOKEN=") || strings.HasPrefix(item, "AKPROXY_CONTROL_TOKEN=") {
				t.Fatalf("%s child env leaked secret: %q", agent, item)
			}
			if agent == "claude" && strings.HasPrefix(item, "ANTHROPIC_API_KEY=") {
				t.Fatalf("claude child env leaked ANTHROPIC_API_KEY: %q", item)
			}
		}
	}
}

func TestClientKeyResolution(t *testing.T) {
	key1 := "sk-key-one-aaaaaaaaaaaa"
	key2 := "sk-key-two-bbbbbbbbbbbb"
	key3 := "sk-key-thr-cccccccccccc"
	entries := []clientKeyEntry{
		{Index: 1, Key: key1, Hash: shaPrefix(key1, 64), Label: "work"},
		{Index: 2, Key: key2, Hash: shaPrefix(key2, 64), Label: "1"},
		{Index: 3, Key: key3, Hash: shaPrefix(key3, 64), Label: "dup"},
		{Index: 4, Key: "sk-key-fou-dddddddddddd", Hash: shaPrefix("sk-key-fou-dddddddddddd", 64), Label: "dup"},
	}

	// Default -> index 1
	if got, err := selectClientKey(entries, ""); err != nil || got.Key != key1 {
		t.Fatalf("default = %+v %v", got, err)
	}
	// Index precedence beats label "1" on entry 2
	if got, err := selectClientKey(entries, "1"); err != nil || got.Key != key1 {
		t.Fatalf("index 1 = %+v %v", got, err)
	}
	if got, err := selectClientKey(entries, "2"); err != nil || got.Key != key2 {
		t.Fatalf("index 2 = %+v %v", got, err)
	}
	// sha256 prefix (raw >=6 hex chars and with sha256: prefix)
	p2 := shaPrefix(key2, 8)
	if got, err := selectClientKey(entries, p2); err != nil || got.Key != key2 {
		t.Fatalf("sha prefix = %+v %v", got, err)
	}
	if got, err := selectClientKey(entries, "sha256:"+p2); err != nil || got.Key != key2 {
		t.Fatalf("sha256: prefix = %+v %v", got, err)
	}
	// Unique label
	if got, err := selectClientKey(entries, "work"); err != nil || got.Key != key1 {
		t.Fatalf("unique label = %+v %v", got, err)
	}
	// Duplicate label -> ambiguous exit 2
	if _, err := selectClientKey(entries, "dup"); err == nil || ExitCode(err) != 2 {
		t.Fatalf("duplicate label should fail with exit 2: %v", err)
	}
	// Ambiguous sha256 prefix -> exit 2
	ambiguous := []clientKeyEntry{
		{Index: 1, Key: key1, Hash: "abcdef1111111111111111111111111111111111111111111111111111111111"},
		{Index: 2, Key: key2, Hash: "abcdef2222222222222222222222222222222222222222222222222222222222"},
	}
	if _, err := selectClientKey(ambiguous, "abcdef"); err == nil || ExitCode(err) != 2 {
		t.Fatalf("ambiguous sha256 prefix should fail with exit 2: %v", err)
	}
	// Deterministic precedence: sha256 prefix beats label matching the same hex string
	precedenceEntries := []clientKeyEntry{
		{Index: 1, Key: key1, Hash: "deadbe1111111111111111111111111111111111111111111111111111111111", Label: "first"},
		{Index: 2, Key: key2, Hash: "0000002222222222222222222222222222222222222222222222222222222222", Label: "deadbe"},
	}
	if got, err := selectClientKey(precedenceEntries, "deadbe"); err != nil || got.Key != key1 {
		t.Fatalf("sha256 prefix should beat label: %+v %v", got, err)
	}
	// Leading-zero sha256 hex prefix (e.g. "00000001") must NOT be misparsed as 1-based index 1.
	leadingZeroEntries := []clientKeyEntry{
		{Index: 1, Key: key1, Hash: "abcdef1111111111111111111111111111111111111111111111111111111111", Label: "first"},
		{Index: 2, Key: key2, Hash: "00000001aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", Label: "second"},
	}
	if got, err := selectClientKey(leadingZeroEntries, "00000001"); err != nil || got.Key != key2 {
		t.Fatalf("leading-zero sha256 prefix should select key2: %+v %v", got, err)
	}
	if _, err := selectClientKey(leadingZeroEntries, "01"); err == nil || ExitCode(err) != 2 {
		t.Fatalf("leading-zero short numeric ref should not match index 1: %v", err)
	}
	if got, err := selectClientKey(leadingZeroEntries, "1"); err != nil || got.Key != key1 {
		t.Fatalf("plain index 1 should still select key1: %+v %v", got, err)
	}
	// Short sha256: prefix fails
	if _, err := selectClientKey(entries, "sha256:abcd"); err == nil || ExitCode(err) != 2 {
		t.Fatalf("short sha256: prefix should fail: %v", err)
	}
	// Unquoted #-prefixed ref rejected with non-# hint
	err := func() error {
		_, e := selectClientKey(entries, "#1")
		return e
	}()
	if err == nil || ExitCode(err) != 2 {
		t.Fatalf("#1 should fail with exit 2: %v", err)
	}
	var errOut bytes.Buffer
	renderError(&errOut, err, LangEN, false, false)
	if strings.Contains(errOut.String(), "e.g. #1") || !strings.Contains(errOut.String(), "without a '#'") {
		t.Fatalf("#1 hint should reject # prefix cleanly: %q", errOut.String())
	}
}

func TestEveryCommandRefusesUnknownFlags(t *testing.T) {
	isoHome := t.TempDir()
	for _, k := range []string{"HOME", "XDG_CONFIG_HOME", "APPDATA", "LOCALAPPDATA", "USERPROFILE"} {
		t.Setenv(k, isoHome)
	}
	t.Setenv("AKPROXY_CONFIG_DIR", "")
	t.Setenv("AKPROXY_PORT", "")
	t.Setenv("AKPROXY_CLIENT_KEY", "")

	// Collect all command paths from root.Commands() recursively.
	probeCtx := &cliContext{
		stdout: &bytes.Buffer{},
		stderr: &bytes.Buffer{},
		flags: &rootFlags{
			configDir: nonEmptyFlagValue{name: "--config-dir", kind: "path"},
			clientKey: nonEmptyFlagValue{name: "--client-key", kind: "ref"},
		},
	}
	root := newRoot(probeCtx, LangEN)

	var paths [][]string
	var launchers []string
	var walk func(cmd *cobra.Command, prefix []string)
	walk = func(cmd *cobra.Command, prefix []string) {
		paths = append(paths, append([]string(nil), prefix...))
		for _, sub := range cmd.Commands() {
			next := append(append([]string(nil), prefix...), sub.Name())
			if sub.DisableFlagParsing {
				launchers = append(launchers, sub.Name())
				continue
			}
			walk(sub, next)
		}
	}
	walk(root, nil)
	// Ensure SetHelpCommand's "help" subcommand is also tested in the unknown-flag gate.
	hasHelp := false
	for _, p := range paths {
		if len(p) == 1 && p[0] == "help" {
			hasHelp = true
			break
		}
	}
	if !hasHelp {
		paths = append(paths, []string{"help"})
	}

	if len(paths) < 15 || len(launchers) != 4 {
		t.Fatalf("unexpected command tree: paths=%v launchers=%v", paths, launchers)
	}
	// Also test key command aliases explicitly.
	paths = append(paths,
		[]string{"settings", "validate"},
		[]string{"settings", "list"},
		[]string{"settings", "get"},
		[]string{"settings", "set"},
		[]string{"settings", "reset"},
		[]string{"config", "validate"},
		[]string{"config", "list"},
		[]string{"config", "get"},
		[]string{"config", "set"},
		[]string{"config", "reset"},
		[]string{"completions"},
	)

	assertZeroWrites := func(t *testing.T) {
		t.Helper()
		entries, err := os.ReadDir(isoHome)
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) != 0 {
			t.Fatalf("isolated config/home was modified! entries=%v", entries)
		}
	}

	for _, cmdPath := range paths {
		for _, langCase := range []struct {
			lang   string
			suffix string
		}{
			{"en", ": nothing was changed"},
			{"zh-CN", "：未做任何更改"},
		} {
			name := strings.Join(cmdPath, "/")
			if name == "" {
				name = "<root>"
			}
			t.Run(name+"/"+langCase.lang, func(t *testing.T) {
				args := append([]string{"--lang", langCase.lang}, cmdPath...)
				args = append(args, "--bogus-akproxy-flag")
				var out, errOut bytes.Buffer
				err := Execute(&out, &errOut, args)
				if err == nil || ExitCode(err) != 2 {
					t.Fatalf("args=%v: err=%v exit=%d stderr=%q", args, err, ExitCode(err), errOut.String())
				}
				if out.Len() != 0 {
					t.Fatalf("args=%v polluted stdout: %q", args, out.String())
				}
				if !strings.Contains(errOut.String(), string(ErrCodeCLIUsage)) || !strings.Contains(errOut.String(), langCase.suffix) {
					t.Fatalf("args=%v stderr=%q missing code or suffix %q", args, errOut.String(), langCase.suffix)
				}
				assertZeroWrites(t)
			})
		}

		// Also verify --json produces JSON error on stderr with zero bytes on stdout.
		args := append([]string{"--json", "--lang", "en"}, cmdPath...)
		args = append(args, "--bogus-akproxy-flag")
		var out, errOut bytes.Buffer
		err := Execute(&out, &errOut, args)
		if err == nil || ExitCode(err) != 2 || out.Len() != 0 {
			t.Fatalf("json unknown flag %v: err=%v code=%d out=%q", args, err, ExitCode(err), out.String())
		}
		var env errorEnvelope
		if uErr := json.Unmarshal(errOut.Bytes(), &env); uErr != nil || env.Error.Code != string(ErrCodeCLIUsage) || env.Error.Outcome != OutcomeUnchanged {
			t.Fatalf("json unknown flag %v envelope=%+v err=%v raw=%q", args, env, uErr, errOut.String())
		}
		assertZeroWrites(t)
	}

	// Verify every pass-through launcher refuses unknown leading root flags with zero writes.
	for _, l := range launchers {
		t.Run("launcher/"+l, func(t *testing.T) {
			var out, errOut bytes.Buffer
			err := Execute(&out, &errOut, []string{"--lang", "en", "--bogus-akproxy-flag", l})
			if err == nil || ExitCode(err) != 2 || out.Len() != 0 || !strings.Contains(errOut.String(), ": nothing was changed") {
				t.Fatalf("launcher %s unknown leading flag: err=%v code=%d out=%q stderr=%q", l, err, ExitCode(err), out.String(), errOut.String())
			}
			assertZeroWrites(t)
		})
	}
}

func TestModelCommandMatrix(t *testing.T) {
	t.Setenv("AKPROXY_LANG", "en")
	t.Setenv("AKPROXY_PORT", "")
	t.Setenv("AKPROXY_CLIENT_KEY", "")

	paths := setupIsolatedProfile(t, 8317, []string{"sk-model-test-111111"}, nil)

	prevFetch := fetchModels
	t.Cleanup(func() { fetchModels = prevFetch })
	fetchCalls := 0
	fetchModels = func(address, apiKey string) ([]string, error) {
		fetchCalls++
		return []string{"claude-haiku-4-5", "claude-sonnet-4-6", "deepseek-v4-pro", "gpt-5.4-codex"}, nil
	}

	// 1. Bare non-TTY fails with CLI_NON_INTERACTIVE (exit 2, unchanged, zero network).
	var out, errOut bytes.Buffer
	err := Execute(&out, &errOut, []string{"model"}, WithPaths(paths), WithIsTerminal(func() bool { return false }))
	if err == nil || ExitCode(err) != 2 || out.Len() != 0 || !strings.Contains(errOut.String(), string(ErrCodeCLINonInteractive)) {
		t.Fatalf("bare non-TTY = err=%v code=%d out=%q stderr=%q", err, ExitCode(err), out.String(), errOut.String())
	}
	if fetchCalls != 0 {
		t.Fatalf("bare non-TTY should not hit network, calls=%d", fetchCalls)
	}

	// 2. Bare model --json fails with CLI_NON_INTERACTIVE even on a TTY.
	out.Reset()
	errOut.Reset()
	err = Execute(&out, &errOut, []string{"model", "--json"}, WithPaths(paths), WithIsTerminal(func() bool { return true }))
	if err == nil || ExitCode(err) != 2 || out.Len() != 0 {
		t.Fatalf("bare --json = err=%v code=%d out=%q", err, ExitCode(err), out.String())
	}
	var env errorEnvelope
	if err := json.Unmarshal(errOut.Bytes(), &env); err != nil || env.Error.Code != string(ErrCodeCLINonInteractive) || env.Error.Outcome != OutcomeUnchanged {
		t.Fatalf("bare --json stderr = %q", errOut.String())
	}

	// 3. model get offline when unset -> zero network, zero writes.
	out.Reset()
	errOut.Reset()
	if err := Execute(&out, &errOut, []string{"model", "get", "--json"}, WithPaths(paths)); err != nil {
		t.Fatalf("model get offline failed: %v", err)
	}
	if fetchCalls != 0 || errOut.Len() != 0 {
		t.Fatalf("model get offline hit network (%d) or stderr (%q)", fetchCalls, errOut.String())
	}
	var getDTO modelGetDTO
	if err := json.Unmarshal(out.Bytes(), &getDTO); err != nil || getDTO.Saved || getDTO.Model != "" || getDTO.Source != "none" {
		t.Fatalf("model get unset DTO = %+v", getDTO)
	}
	if _, statErr := os.Stat(filepath.Join(paths.Root, "cli.json")); !os.IsNotExist(statErr) {
		t.Fatalf("model get created cli.json!")
	}

	// 4. model get --agent without --effective rejected with exit 2.
	out.Reset()
	errOut.Reset()
	if err := Execute(&out, &errOut, []string{"model", "get", "--agent", "claude"}, WithPaths(paths)); err == nil || ExitCode(err) != 2 {
		t.Fatalf("--agent without --effective should fail with exit 2: %v", err)
	}

	// 5. model get --effective --agent claude resolves heuristic.
	out.Reset()
	errOut.Reset()
	if err := Execute(&out, &errOut, []string{"model", "get", "--effective", "--agent", "claude", "--json"}, WithPaths(paths)); err != nil {
		t.Fatalf("model get --effective failed: %v (stderr=%q)", err, errOut.String())
	}
	if err := json.Unmarshal(out.Bytes(), &getDTO); err != nil || getDTO.Model != "claude-sonnet-4-6" || getDTO.Source != "heuristic" || getDTO.Agent != "claude" {
		t.Fatalf("effective claude DTO = %+v", getDTO)
	}

	// 6. model set rejects flag-shaped <id> and nonexistent model without --force.
	out.Reset()
	errOut.Reset()
	if err := Execute(&out, &errOut, []string{"model", "set", "--", "--bogus-id"}, WithPaths(paths)); err == nil || ExitCode(err) != 2 {
		t.Fatalf("flag-shaped model id should fail with exit 2: %v", err)
	}
	out.Reset()
	errOut.Reset()
	if err := Execute(&out, &errOut, []string{"model", "set", "nonexistent-model"}, WithPaths(paths)); err == nil || ExitCode(err) != 1 || !strings.Contains(errOut.String(), string(desktop.ErrCodeNotFound)) {
		t.Fatalf("nonexistent model should fail NOT_FOUND: err=%v code=%d stderr=%q", err, ExitCode(err), errOut.String())
	}

	// 7. model set valid live model saves cli.json; model get offline returns it.
	out.Reset()
	errOut.Reset()
	if err := Execute(&out, &errOut, []string{"model", "set", "deepseek-v4-pro", "--json"}, WithPaths(paths)); err != nil {
		t.Fatalf("model set valid failed: %v (stderr=%q)", err, errOut.String())
	}
	var setDTO modelSetDTO
	if err := json.Unmarshal(out.Bytes(), &setDTO); err != nil || setDTO.Model != "deepseek-v4-pro" || !setDTO.Saved || setDTO.Forced {
		t.Fatalf("setDTO = %+v", setDTO)
	}

	fetchCalls = 0
	out.Reset()
	errOut.Reset()
	if err := Execute(&out, &errOut, []string{"model", "get"}, WithPaths(paths)); err != nil {
		t.Fatalf("model get human failed: %v", err)
	}
	if fetchCalls != 0 || out.String() != "deepseek-v4-pro\n" {
		t.Fatalf("model get human = %q (fetchCalls=%d)", out.String(), fetchCalls)
	}

	// 8. model get --effective now sees saved override.
	out.Reset()
	errOut.Reset()
	if err := Execute(&out, &errOut, []string{"model", "get", "--effective", "--agent", "codex"}, WithPaths(paths)); err != nil {
		t.Fatalf("model get --effective saved failed: %v", err)
	}
	if !strings.Contains(out.String(), "deepseek-v4-pro") || !strings.Contains(out.String(), "saved") {
		t.Fatalf("model get --effective human = %q", out.String())
	}

	// 9. model set --force saves offline without fetching /v1/models.
	fetchCalls = 0
	out.Reset()
	errOut.Reset()
	if err := Execute(&out, &errOut, []string{"model", "set", "custom-offline-model", "--force"}, WithPaths(paths)); err != nil {
		t.Fatalf("model set --force failed: %v", err)
	}
	if fetchCalls != 0 || out.String() != "custom-offline-model\n" {
		t.Fatalf("model set --force out=%q fetchCalls=%d", out.String(), fetchCalls)
	}

	// 10. model clear removes cli.json and is idempotent.
	out.Reset()
	errOut.Reset()
	if err := Execute(&out, &errOut, []string{"model", "clear", "--json"}, WithPaths(paths)); err != nil {
		t.Fatalf("model clear failed: %v", err)
	}
	var clearDTO modelClearDTO
	if err := json.Unmarshal(out.Bytes(), &clearDTO); err != nil || !clearDTO.Cleared || !clearDTO.Existed || clearDTO.PreviousModel != "custom-offline-model" {
		t.Fatalf("first clearDTO = %+v", clearDTO)
	}
	out.Reset()
	errOut.Reset()
	if err := Execute(&out, &errOut, []string{"model", "clear", "--json"}, WithPaths(paths)); err != nil {
		t.Fatalf("second model clear failed: %v", err)
	}
	clearDTO = modelClearDTO{}
	if err := json.Unmarshal(out.Bytes(), &clearDTO); err != nil || !clearDTO.Cleared || clearDTO.Existed {
		t.Fatalf("second clearDTO = %+v", clearDTO)
	}
}

func TestUsageLegacyV1ReadOnlyAndAppPrefs(t *testing.T) {
	t.Setenv("AKPROXY_LANG", "")
	paths := setupIsolatedProfile(t, 8317, []string{"sk-usage-test-111111"}, nil)
	baseCfg, err := os.ReadFile(paths.Config)
	if err != nil {
		t.Fatal(err)
	}
	fullCfg := string(baseCfg) + `
openai-compatibility:
  - name: akproxy-opencode-go-plan
    base-url: https://opencode.example/openai/v1
    api-key-entries: [{api-key: plan-fixture}]
    models: [{name: plan-o1, alias: plan-o1}]
`
	if err := os.WriteFile(paths.Config, []byte(fullCfg), 0o600); err != nil {
		t.Fatal(err)
	}

	// Write a legacy v1 sources.json (version 1 + bindings).
	sourcesPath := filepath.Join(paths.Root, "sources.json")
	legacyV1 := `{"version":1,"sources":[{"id":"legacy-plan","page":"opencode-go","apiKey":"plan-fixture","label":"plan-fixture","bindings":{"openaiNames":["akproxy-opencode-go-plan"]}}]}`
	if err := os.WriteFile(sourcesPath, []byte(legacyV1), 0o600); err != nil {
		t.Fatal(err)
	}
	past := time.Now().Add(-1 * time.Hour).Truncate(time.Second)
	if err := os.Chtimes(sourcesPath, past, past); err != nil {
		t.Fatal(err)
	}
	beforeInfo, err := os.Stat(sourcesPath)
	if err != nil {
		t.Fatal(err)
	}
	beforeDirEntries, err := os.ReadDir(paths.Root)
	if err != nil {
		t.Fatal(err)
	}

	// Run real desktop.FetchAllSubscriptionUsage against the legacy v1 store for
	// "goat" (commandcode keyMeter service -> calls r.sourceRecords() -> decodeSourcesLocked()
	// on our legacy v1 sources.json with zero upstream HTTP calls since there are 0 goat records).
	var out, errOut bytes.Buffer
	if err := Execute(&out, &errOut, []string{"usage", "goat", "--json"}, WithPaths(paths)); err != nil {
		t.Fatalf("usage legacy v1 --json failed: %v (stderr=%q)", err, errOut.String())
	}
	if strings.TrimSpace(out.String()) != "[]" || errOut.Len() != 0 {
		t.Fatalf("legacy v1 usage --json = out:%q err:%q", out.String(), errOut.String())
	}
	out.Reset()
	errOut.Reset()
	if err := Execute(&out, &errOut, []string{"usage", "goat", "--lang", "en"}, WithPaths(paths)); err != nil {
		t.Fatalf("usage legacy v1 human failed: %v (stderr=%q)", err, errOut.String())
	}
	if errOut.Len() != 0 || !strings.Contains(out.String(), "Command Code Goat") {
		t.Fatalf("legacy v1 usage human = out:%q err:%q", out.String(), errOut.String())
	}
	afterBytes, err := os.ReadFile(sourcesPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(afterBytes) != legacyV1 {
		t.Fatalf("usage mutated legacy v1 sources.json!\ngot:  %s\nwant: %s", afterBytes, legacyV1)
	}
	afterInfo, err := os.Stat(sourcesPath)
	if err != nil {
		t.Fatal(err)
	}
	if !afterInfo.ModTime().Equal(beforeInfo.ModTime()) {
		t.Fatalf("sources.json mtime changed: before=%v after=%v", beforeInfo.ModTime(), afterInfo.ModTime())
	}
	afterDirEntries, err := os.ReadDir(paths.Root)
	if err != nil {
		t.Fatal(err)
	}
	if len(afterDirEntries) != len(beforeDirEntries) {
		t.Fatalf("usage created/removed files in root: before=%d after=%d", len(beforeDirEntries), len(afterDirEntries))
	}

	// Now test AppPrefs (UsagePercentMode=used, UsageResetMode=exact, UsageShowExtra=false,
	// UsageShowResets=false, UsageEnabled=false still runs, Livestream=true vs --unredacted)
	// plus --lang en and termsafe escape stripping.
	prefs := desktop.DefaultAppPrefs()
	prefs.UsageEnabled = false
	prefs.UsagePercentMode = "used"
	prefs.UsageResetMode = "exact"
	prefs.UsageShowExtra = false
	prefs.UsageShowResets = false
	prefs.Livestream = true
	prefs.Language = "en"
	if err := desktop.WriteAppPrefs(paths.Root, prefs); err != nil {
		t.Fatal(err)
	}

	prevFetch := fetchSubscriptionUsage
	prevNow := usageNow
	t.Cleanup(func() {
		fetchSubscriptionUsage = prevFetch
		usageNow = prevNow
	})
	fixedNow := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	usageNow = func() time.Time { return fixedNow }
	resets := 3
	fetchSubscriptionUsage = func(_ context.Context, _ desktop.Paths, _ string) ([]desktop.SubscriptionUsageEntry, error) {
		return []desktop.SubscriptionUsageEntry{
			{
				Service: "codex",
				Name:    "Codex\x1b]52;c;ZXZpbA==\x07",
				Label:   "alice@example.com\x1b[31m",
				Usage: desktop.AccountUsage{
					ID:           "c1",
					Plan:         "Pro\x1b[2J",
					Windows:      []desktop.UsageWindow{{Kind: "5h", Used: 35, ResetsAt: fixedNow.Add(2 * time.Hour).Format(time.RFC3339)}},
					Extra:        &desktop.UsageExtra{Amount: 10, Currency: "credits", Kind: "used"},
					ResetCredits: &resets,
				},
			},
			{
				Service: "opencode-go",
				Name:    "OpenCode Go",
				Label:   "sk-ab…9f2a",
				Usage: desktop.AccountUsage{
					ID:          "o1",
					Plan:        "免费版",
					Error:       "额度暂时读不到",
					ErrorDetail: desktop.NewAppError(desktop.ErrCodeQuotaUnavailable, "额度暂时读不到", "", map[string]string{"status": "503"}),
				},
			},
		}, nil
	}

	// Livestream ON (default from app.json): emails & key masks redacted, extra/resets hidden, English localized, termsafe stripped.
	out.Reset()
	errOut.Reset()
	if err := Execute(&out, &errOut, []string{"usage"}, WithPaths(paths)); err != nil {
		t.Fatalf("usage with prefs failed: %v (stderr=%q)", err, errOut.String())
	}
	text := out.String()
	if strings.ContainsAny(text, "\x1b\x07") {
		t.Fatalf("usage leaked ANSI/OSC escape sequences: %q", text)
	}
	if containsHan(text) {
		t.Fatalf("usage under app.json language=en leaked Chinese:\n%s", text)
	}
	for _, want := range []string{
		"Codex · Pro · ••••@••••",
		"35% used",
		"Resets at 14:00",
		"OpenCode Go · Free · ••••••••",
		"Quota API returned HTTP 503",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("usage output missing %q:\n%s", want, text)
		}
	}
	for _, unwanted := range []string{"alice@example.com", "sk-ab…9f2a", "Extra allowance", "Reset credits"} {
		if strings.Contains(text, unwanted) {
			t.Fatalf("usage output should not contain %q:\n%s", unwanted, text)
		}
	}

	// --unredacted reveals full sanitized labels while preserving other prefs.
	out.Reset()
	errOut.Reset()
	if err := Execute(&out, &errOut, []string{"usage", "--unredacted"}, WithPaths(paths)); err != nil {
		t.Fatalf("usage --unredacted failed: %v", err)
	}
	unredactedText := out.String()
	if !strings.Contains(unredactedText, "alice@example.com") || !strings.Contains(unredactedText, "sk-ab…9f2a") {
		t.Fatalf("--unredacted should show labels:\n%s", unredactedText)
	}
	if strings.ContainsAny(unredactedText, "\x1b\x07") {
		t.Fatalf("--unredacted leaked escape chars: %q", unredactedText)
	}
}

func TestBilingualErrorRenderingAndZeroChineseLeakage(t *testing.T) {
	codes := allKnownErrorCodes()
	if len(codes) < 60 {
		t.Fatalf("expected >=60 known error codes, got %d", len(codes))
	}

	for _, code := range codes {
		appErr := desktop.WrapAppError(
			code,
			"原始中文回退错误不应泄露到英文模式",
			desktop.FixSwitchFreePort,
			map[string]string{
				"port":     "8317",
				"provider": "Codex",
				"agent":    "claude",
				"model":    "gpt-5",
				"flag":     "--bogus",
				"status":   "502",
				"resetAt":  "12:30",
				"maxHours": "720",
			},
			errors.New("upstream failed Bearer sk-secret1234567890abcdef \x1b]52;c;evil\x07"),
		)

		// English JSON rendering must have ZERO Chinese runes and valid schema.
		var jsonBuf bytes.Buffer
		renderError(&jsonBuf, &CLIError{App: appErr, Outcome: OutcomeUnchanged, ExitCode: 1}, LangEN, true, true)
		var env errorEnvelope
		if err := json.Unmarshal(jsonBuf.Bytes(), &env); err != nil {
			t.Fatalf("code %s invalid JSON: %v\n%s", code, err, jsonBuf.String())
		}
		if env.Error.Code != string(code) {
			t.Fatalf("code mismatch: got %q want %q", env.Error.Code, code)
		}
		if env.Error.Message == "" || containsHan(env.Error.Message) {
			t.Fatalf("code %s leaked Chinese or empty message under --lang en: %q", code, env.Error.Message)
		}
		if containsHan(env.Error.Hint) {
			t.Fatalf("code %s leaked Chinese in hint under --lang en: %q", code, env.Error.Hint)
		}
		if strings.Contains(env.Error.Detail, "sk-secret1234567890abcdef") || strings.ContainsAny(env.Error.Detail, "\x1b\x07") {
			t.Fatalf("code %s detail was not sanitized/redacted: %q", code, env.Error.Detail)
		}
		if strings.Contains(jsonBuf.String(), `\u003c`) || strings.Contains(jsonBuf.String(), `\u003e`) {
			t.Fatalf("code %s JSON escaped HTML characters:\n%s", code, jsonBuf.String())
		}

		// Chinese human rendering must be non-empty.
		var zhBuf bytes.Buffer
		renderError(&zhBuf, &CLIError{App: appErr, Outcome: OutcomeUnchanged, ExitCode: 1}, LangZH, false, true)
		if !strings.Contains(zhBuf.String(), "["+string(code)+"]") || !strings.Contains(zhBuf.String(), "：未做任何更改") {
			t.Fatalf("code %s zh human output malformed: %q", code, zhBuf.String())
		}
	}

	// Verify all CLI_USAGE_ERROR reasons render cleanly in both en (zero Chinese) and zh-CN.
	for _, reason := range []string{
		"unknown_flag", "missing_flag_value", "unknown_command", "unexpected_args",
		"missing_arg", "flag_as_arg", "launcher_json", "launcher_yes", "conflicting_flags",
		"invalid_port", "invalid_lang", "invalid_host", "invalid_drain", "timeout_requires_wait",
		"invalid_lines", "invalid_agent", "agent_requires_effective", "empty_flag",
		"client_key_hash_prefix", "client_key_short_sha256", "client_key_ambiguous",
		"client_key_not_found", "incomplete_launch", "invalid_filter", "invalid_shell",
		"invalid_format", "invalid_timeout", "invalid_url", "invalid_public_url", "completion_json",
	} {
		ue := usageError(reason, map[string]string{
			"flag":    "--test",
			"value":   "bad",
			"pattern": "[bad",
			"env":     "AKPROXY_PUBLIC_URL",
			"kind":    "env",
		}, nil)
		var enBuf, zhBuf bytes.Buffer
		renderError(&enBuf, ue, LangEN, false, false)
		renderError(&zhBuf, ue, LangZH, false, false)
		if enBuf.Len() == 0 || containsHan(enBuf.String()) {
			t.Fatalf("usage reason %q leaked Chinese under --lang en: %q", reason, enBuf.String())
		}
		if zhBuf.Len() == 0 {
			t.Fatalf("usage reason %q produced empty zh-CN error", reason)
		}
	}

	// Verify 5-state outcome semantics: ONLY OutcomeUnchanged appends "nothing was changed".
	for _, tc := range []struct {
		outcome     Outcome
		wantSuffix  bool
		wantOutcome Outcome
	}{
		{OutcomeUnchanged, true, OutcomeUnchanged},
		{OutcomePersisted, false, OutcomePersisted},
		{OutcomeApplied, false, OutcomeApplied},
		{OutcomePartial, false, OutcomePartial},
		{OutcomeUnknown, false, OutcomeUnknown},
	} {
		var humanBuf, jsonBuf bytes.Buffer
		ce := newCLIError(desktop.ErrCodeConfigWrite, tc.outcome, 1, "", nil, nil)
		renderError(&humanBuf, ce, LangEN, false, false)
		hasSuffix := strings.Contains(humanBuf.String(), ": nothing was changed")
		if hasSuffix != tc.wantSuffix {
			t.Fatalf("outcome %s hasSuffix=%v want=%v: %q", tc.outcome, hasSuffix, tc.wantSuffix, humanBuf.String())
		}
		renderError(&jsonBuf, ce, LangEN, true, false)
		var env errorEnvelope
		if err := json.Unmarshal(jsonBuf.Bytes(), &env); err != nil || env.Error.Outcome != tc.wantOutcome {
			t.Fatalf("outcome %s json=%q err=%v", tc.outcome, jsonBuf.String(), err)
		}
	}

	// Verify notFlag allows "-" and negative numbers while rejecting flags.
	for _, okVal := range []string{"-", "-1", "-3.14", "claude-sonnet-4-6"} {
		if err := notFlag(okVal, "model"); err != nil {
			t.Fatalf("notFlag(%q) unexpectedly failed: %v", okVal, err)
		}
	}
	for _, badVal := range []string{"--force", "-x", "--foo=bar"} {
		if err := notFlag(badVal, "model"); err == nil || ExitCode(err) != 2 {
			t.Fatalf("notFlag(%q) should fail with exit 2: %v", badVal, err)
		}
	}
}

func TestLanguagePrecedence(t *testing.T) {
	dir := t.TempDir()
	prefs := desktop.DefaultAppPrefs()
	prefs.Language = "en"
	if err := desktop.WriteAppPrefs(dir, prefs); err != nil {
		t.Fatal(err)
	}

	t.Setenv("LC_ALL", "")
	t.Setenv("LC_MESSAGES", "")
	t.Setenv("LANG", "zh_CN.UTF-8")
	t.Setenv("AKPROXY_LANG", "")

	// app.json wins over OS locale
	if got := resolveLang("", false, dir); got != LangEN {
		t.Fatalf("app.json en = %q", got)
	}
	// AKPROXY_LANG wins over app.json
	t.Setenv("AKPROXY_LANG", "zh-CN")
	if got := resolveLang("", false, dir); got != LangZH {
		t.Fatalf("AKPROXY_LANG zh-CN = %q", got)
	}
	// --lang flag wins over AKPROXY_LANG
	if got := resolveLang("en", true, dir); got != LangEN {
		t.Fatalf("--lang en = %q", got)
	}
	// --lang system falls through to OS locale
	t.Setenv("LANG", "en_US.UTF-8")
	if got := resolveLang("system", true, dir); got != LangEN {
		t.Fatalf("--lang system with en_US = %q", got)
	}
	t.Setenv("LANG", "fr_FR.UTF-8")
	if got := resolveLang("system", true, dir); got != LangZH {
		t.Fatalf("unsupported OS locale should fallback to zh-CN, got %q", got)
	}
}

// TestNoRawChineseCLIErrors enforces PR #53's i18n guard across internal/cli/*.go,
// banning raw Chinese string literals inside errors.New and fmt.Errorf.
func TestNoRawChineseCLIErrors(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatal("no Go files found in internal/cli")
	}
	fset := token.NewFileSet()
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		ast.Inspect(file, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			pkg, ok := sel.X.(*ast.Ident)
			if !ok {
				return true
			}
			isRawErr := (pkg.Name == "errors" && sel.Sel.Name == "New") ||
				(pkg.Name == "fmt" && sel.Sel.Name == "Errorf")
			if !isRawErr {
				return true
			}
			for _, arg := range call.Args {
				if exprContainsChinese(arg) {
					pos := fset.Position(call.Pos())
					t.Errorf("%s:%d: raw Chinese string in %s.%s; use typed CLIError/AppError codes instead",
						pos.Filename, pos.Line, pkg.Name, sel.Sel.Name)
					break
				}
			}
			return true
		})
	}
}

func exprContainsChinese(expr ast.Expr) bool {
	found := false
	ast.Inspect(expr, func(n ast.Node) bool {
		if found {
			return false
		}
		lit, ok := n.(*ast.BasicLit)
		if !ok || lit.Kind != token.STRING {
			return true
		}
		text, err := strconv.Unquote(lit.Value)
		if err != nil {
			text = lit.Value
		}
		for _, r := range text {
			if unicode.Is(unicode.Han, r) {
				found = true
				return false
			}
		}
		return true
	})
	return found
}

func TestWindowsEnvScrubbingCaseInsensitive(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("case-insensitive env key scrubbing applies on Windows")
	}
	merged := mergeEnv(
		[]string{"akproxy_web_token=secret1", "Akproxy_Control_Token=secret2", "KEEP=ok"},
		Launch{Clear: baseClearEnv()},
	)
	for _, item := range merged {
		if strings.Contains(strings.ToLower(item), "token") {
			t.Fatalf("Windows case-insensitive scrub leaked: %q", item)
		}
	}
}

func TestPreParseHintsWithLauncherNamedArgs(t *testing.T) {
	t.Setenv("AKPROXY_LANG", "zh-CN")
	t.Setenv("AKPROXY_CONFIG_DIR", "")

	// 1. usage claude --lang en --help -> English help
	var out, errOut bytes.Buffer
	if err := Execute(&out, &errOut, []string{"usage", "claude", "--lang", "en", "--help"}); err != nil {
		t.Fatalf("usage claude --lang en --help failed: %v (stderr=%q)", err, errOut.String())
	}
	if errOut.Len() != 0 || !strings.Contains(out.String(), "Show live quota usage") || containsHan(out.String()) {
		t.Fatalf("usage claude --lang en --help expected English help:\nout=%q\nerr=%q", out.String(), errOut.String())
	}

	// 2. help claude --lang en -> English help for claude
	out.Reset()
	errOut.Reset()
	if err := Execute(&out, &errOut, []string{"help", "claude", "--lang", "en"}); err != nil {
		t.Fatalf("help claude --lang en failed: %v (stderr=%q)", err, errOut.String())
	}
	if errOut.Len() != 0 || !strings.Contains(out.String(), "Launch claude") || containsHan(out.String()) {
		t.Fatalf("help claude --lang en expected English help:\nout=%q\nerr=%q", out.String(), errOut.String())
	}

	// 3. usage claude --bogus --json -> JSON error envelope on stderr, empty stdout
	out.Reset()
	errOut.Reset()
	err := Execute(&out, &errOut, []string{"usage", "claude", "--bogus", "--json"})
	if err == nil || ExitCode(err) != 2 || out.Len() != 0 {
		t.Fatalf("usage claude --bogus --json: err=%v code=%d out=%q", err, ExitCode(err), out.String())
	}
	var env errorEnvelope
	if uErr := json.Unmarshal(errOut.Bytes(), &env); uErr != nil || env.Error.Code != string(ErrCodeCLIUsage) || env.Error.Outcome != OutcomeUnchanged {
		t.Fatalf("usage claude --bogus --json stderr not valid JSON envelope: err=%v raw=%q", uErr, errOut.String())
	}

	// 4. usage claude --bogus --lang en -> English error on stderr
	out.Reset()
	errOut.Reset()
	err = Execute(&out, &errOut, []string{"usage", "claude", "--bogus", "--lang", "en"})
	if err == nil || ExitCode(err) != 2 || out.Len() != 0 {
		t.Fatalf("usage claude --bogus --lang en: err=%v code=%d out=%q", err, ExitCode(err), out.String())
	}
	if !strings.Contains(errOut.String(), ": nothing was changed") || containsHan(errOut.String()) {
		t.Fatalf("usage claude --bogus --lang en expected English error: %q", errOut.String())
	}

	// 5. Post-launcher --json / --lang en MUST NOT be picked up as root hints.
	probeRoot := newRoot(&cliContext{
		stdout: &bytes.Buffer{},
		stderr: &bytes.Buffer{},
		flags: &rootFlags{
			configDir: nonEmptyFlagValue{name: "--config-dir", kind: "path"},
			clientKey: nonEmptyFlagValue{name: "--client-key", kind: "ref"},
		},
	}, LangZH)
	hints := scanPreParseHints(probeRoot, []string{"claude", "--json", "--lang", "en"})
	if hints.jsonOut || hints.langSet {
		t.Fatalf("scanPreParseHints leaked post-launcher flags: %+v", hints)
	}
}

func TestAppJSONLanguageHonoredOnPrePathsErrorsWithoutWithPaths(t *testing.T) {
	isoHome := t.TempDir()
	t.Setenv("HOME", isoHome)
	t.Setenv("XDG_CONFIG_HOME", isoHome)
	t.Setenv("APPDATA", isoHome)
	t.Setenv("LOCALAPPDATA", isoHome)
	t.Setenv("USERPROFILE", isoHome)
	t.Setenv("AKPROXY_CONFIG_DIR", "")
	t.Setenv("AKPROXY_LANG", "")
	t.Setenv("LC_ALL", "")
	t.Setenv("LC_MESSAGES", "")
	t.Setenv("LANG", "zh_CN.UTF-8")

	resolved, err := desktop.Resolve()
	if err != nil {
		t.Fatalf("desktop.Resolve() failed: %v", err)
	}
	if err := os.MkdirAll(resolved.Root, 0o700); err != nil {
		t.Fatal(err)
	}
	prefs := desktop.DefaultAppPrefs()
	prefs.Language = "en"
	if err := desktop.WriteAppPrefs(resolved.Root, prefs); err != nil {
		t.Fatal(err)
	}

	beforeEntries, err := os.ReadDir(resolved.Root)
	if err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name     string
		args     []string
		wantCode desktop.ErrorCode
	}{
		{name: "model non-TTY", args: []string{"model"}, wantCode: ErrCodeCLINonInteractive},
		{name: "unknown root flag", args: []string{"--bogus-flag"}, wantCode: ErrCodeCLIUsage},
		{name: "unknown subcommand", args: []string{"unknown-cmd"}, wantCode: ErrCodeCLIUsage},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var out, errOut bytes.Buffer
			err := Execute(&out, &errOut, tc.args, WithIsTerminal(func() bool { return false }))
			if err == nil || ExitCode(err) != 2 {
				t.Fatalf("Execute(%v) = err:%v exit:%d stderr:%q", tc.args, err, ExitCode(err), errOut.String())
			}
			if out.Len() != 0 {
				t.Fatalf("Execute(%v) polluted stdout: %q", tc.args, out.String())
			}
			if !strings.Contains(errOut.String(), "["+string(tc.wantCode)+"]") ||
				!strings.Contains(errOut.String(), ": nothing was changed") ||
				containsHan(errOut.String()) {
				t.Fatalf("Execute(%v) expected English error from app.json, got: %q", tc.args, errOut.String())
			}
		})
	}

	afterEntries, err := os.ReadDir(resolved.Root)
	if err != nil {
		t.Fatal(err)
	}
	if len(afterEntries) != len(beforeEntries) {
		t.Fatalf("pre-paths errors created/removed files: before=%d after=%d", len(beforeEntries), len(afterEntries))
	}
}

func TestPiInheritSkipsCaseInsensitiveModelsAndSettings(t *testing.T) {
	fakePiHome := t.TempDir()
	origSettings := `{"theme":"solarized","defaultProvider":"old"}`
	origModels := `{"providers":{"user":{"baseUrl":"https://user.example"}}}`
	if err := os.WriteFile(filepath.Join(fakePiHome, "Settings.json"), []byte(origSettings), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fakePiHome, "Models.json"), []byte(origModels), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fakePiHome, "auth.json"), []byte(`{"ok":true}`), 0o600); err != nil {
		t.Fatal(err)
	}

	prevPiUserDir := piUserDir
	piUserDir = func() string { return fakePiHome }
	t.Cleanup(func() { piUserDir = prevPiUserDir })

	launch, err := BuildLaunch("pi", "http://127.0.0.1:8317", "sk-test", "m1", []string{"m1"}, nil)
	if err != nil {
		t.Fatalf("BuildLaunch(pi) failed: %v", err)
	}
	t.Cleanup(func() { os.RemoveAll(launch.Dir) })

	// User's original Settings.json and Models.json must stay untouched.
	gotSettings, err := os.ReadFile(filepath.Join(fakePiHome, "Settings.json"))
	if err != nil || string(gotSettings) != origSettings {
		t.Fatalf("Settings.json was clobbered: %q (err=%v)", gotSettings, err)
	}
	gotModels, err := os.ReadFile(filepath.Join(fakePiHome, "Models.json"))
	if err != nil || string(gotModels) != origModels {
		t.Fatalf("Models.json was clobbered: %q (err=%v)", gotModels, err)
	}
	// Temp settings.json must inherit theme from Settings.json and override provider/model.
	tempSettingsBytes, err := os.ReadFile(filepath.Join(launch.Dir, "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	var tempSettings map[string]any
	if err := json.Unmarshal(tempSettingsBytes, &tempSettings); err != nil {
		t.Fatal(err)
	}
	if tempSettings["theme"] != "solarized" || tempSettings["defaultProvider"] != "akproxy" || tempSettings["defaultModel"] != "m1" {
		t.Fatalf("temp settings = %#v", tempSettings)
	}
}

func TestSecretRedactionInClientKeyAndFlagErrors(t *testing.T) {
	t.Setenv("AKPROXY_LANG", "en")
	t.Setenv("AKPROXY_PORT", "")
	t.Setenv("AKPROXY_CLIENT_KEY", "")

	realKey := "sk-live-secret-9876543210"
	nonPrefixSecret := "my-real-client-secret-token-value"
	paths := setupIsolatedProfile(t, 8317, []string{realKey, nonPrefixSecret}, nil)

	// Passing a real client key or sk-... value or >24 char ref to --client-key must NEVER leak it.
	for _, secretRef := range []string{
		realKey,
		nonPrefixSecret,
		"sk-notfound99",
		"very-long-secret-string-over-24-chars",
	} {
		for _, asJSON := range []bool{false, true} {
			args := []string{"--lang", "en", "--client-key", secretRef, "model", "get", "--effective"}
			if asJSON {
				args = append([]string{"--json"}, args...)
			}
			var out, errOut bytes.Buffer
			err := Execute(&out, &errOut, args, WithPaths(paths))
			if err == nil || ExitCode(err) != 2 {
				t.Fatalf("ref=%q json=%v: err=%v exit=%d", secretRef, asJSON, err, ExitCode(err))
			}
			if strings.Contains(errOut.String(), secretRef) {
				t.Fatalf("client-key secret %q leaked in stderr (json=%v): %q", secretRef, asJSON, errOut.String())
			}
		}
	}

	// Flag parse errors must not echo complex/JSON/escaped secrets in message, params, or detail.
	secretPayloads := []string{
		`{"access_token":"tok_super_secret_123"}`,
		`{"access_token":"a'b\"c"}`,
		`{\"password\":\"pw_super_secret_456\"}`,
		`sk-12345678`,
	}
	for _, payload := range secretPayloads {
		var out, errOut bytes.Buffer
		err := Execute(&out, &errOut, []string{"--json", "--lang", "en", "--verbose", "--port", payload, "usage"}, WithPaths(paths))
		if err == nil || ExitCode(err) != 2 {
			t.Fatalf("--port %q should fail with exit 2: err=%v exit=%d", payload, err, ExitCode(err))
		}
		for _, needle := range []string{"tok_super_secret_123", `a'b\"c`, "pw_super_secret_456", "sk-12345678", "access_token"} {
			if strings.Contains(errOut.String(), needle) {
				t.Fatalf("secret %q leaked in flag error stderr: %q", needle, errOut.String())
			}
		}
		var env errorEnvelope
		if uErr := json.Unmarshal(errOut.Bytes(), &env); uErr != nil {
			t.Fatalf("invalid json error: %v\n%s", uErr, errOut.String())
		}
		if env.Error.Detail != "" || env.Error.Params["value"] != "" {
			t.Fatalf("unsafe flag payload should omit detail & value param, got: %+v", env.Error)
		}
	}

	// Verify redactSecrets handles embedded quotes/escapes, mixed quotes, and truncated JSON.
	if got := redactSecrets(`{"access_token":"a'b\"c","ok":"1"}`); strings.Contains(got, `a'b`) || !strings.Contains(got, `"ok":"1"`) {
		t.Fatalf("redactSecrets double-quoted with escapes = %q", got)
	}
	if got := redactSecrets(`secret='a"b\'c' ok=1`); strings.Contains(got, `a"b`) || !strings.Contains(got, `ok=1`) {
		t.Fatalf("redactSecrets single-quoted with escapes = %q", got)
	}
	if got := redactSecrets(`{"access_token": 'mixed_secret_789', "ok":"1"}`); strings.Contains(got, "mixed_secret_789") || !strings.Contains(got, `"ok":"1"`) {
		t.Fatalf("redactSecrets mixed quotes = %q", got)
	}
	if got := redactSecrets(`{"access_token":"trunc_secret_789`); strings.Contains(got, "trunc_secret_789") {
		t.Fatalf("redactSecrets truncated JSON = %q", got)
	}
	// Positional arg errors containing mixed-quote or truncated JSON secrets must redact them.
	for _, argSecret := range []string{`--{"access_token":"trunc_pos_999`, `--"password": 'mix_pos_999'`} {
		var out, errOut bytes.Buffer
		err := Execute(&out, &errOut, []string{"--json", "--lang", "en", "model", "set", "--", argSecret}, WithPaths(paths))
		if err == nil || ExitCode(err) != 2 {
			t.Fatalf("positional secret %q expected exit 2: err=%v exit=%d", argSecret, err, ExitCode(err))
		}
		if strings.Contains(errOut.String(), "trunc_pos_999") || strings.Contains(errOut.String(), "mix_pos_999") {
			t.Fatalf("positional secret leaked in stderr: %q", errOut.String())
		}
	}
}

func TestDevNullIsNotTerminal(t *testing.T) {
	f, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatalf("open %s: %v", os.DevNull, err)
	}
	defer f.Close()
	if isTerminalFile(f) {
		t.Fatalf("isTerminalFile(%s) = true, want false", os.DevNull)
	}

	paths := setupIsolatedProfile(t, 8317, []string{"sk-term-test-111111"}, nil)
	prevFetch := fetchModels
	t.Cleanup(func() { fetchModels = prevFetch })
	calls := 0
	fetchModels = func(string, string) ([]string, error) {
		calls++
		return []string{"m1"}, nil
	}

	var out, errOut bytes.Buffer
	execErr := Execute(&out, &errOut, []string{"--lang", "en", "model"}, WithPaths(paths), WithIsTerminal(func() bool {
		return isTerminalFile(f)
	}))
	if execErr == nil || ExitCode(execErr) != 2 || calls != 0 || !strings.Contains(errOut.String(), string(ErrCodeCLINonInteractive)) {
		t.Fatalf("devnull model = err:%v exit:%d calls:%d stderr:%q", execErr, ExitCode(execErr), calls, errOut.String())
	}
}

func TestContextCancellationAndInterruptExit130(t *testing.T) {
	t.Setenv("AKPROXY_LANG", "en")
	t.Setenv("AKPROXY_PORT", "")
	t.Setenv("AKPROXY_CLIENT_KEY", "")

	// 1. Live HTTP /v1/models cancelled mid-flight via fetchModelsHTTP -> exit 130.
	started := make(chan struct{})
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		select {
		case <-r.Context().Done():
		case <-release:
			_, _ = io.WriteString(w, `{"data":[{"id":"m1"}]}`)
		}
	}))
	t.Cleanup(func() {
		close(release)
		srv.Close()
	})
	port := srv.Listener.Addr().(*net.TCPAddr).Port
	paths := setupIsolatedProfile(t, port, []string{"sk-cancel-test-111111"}, nil)

	prevFetch := fetchModels
	fetchModels = nil // Exercise real fetchModelsHTTP path!
	t.Cleanup(func() { fetchModels = prevFetch })

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go func() {
		select {
		case <-started:
			cancel()
		case <-release:
		}
	}()
	var out, errOut bytes.Buffer
	err := Execute(&out, &errOut, []string{"model", "get", "--effective"}, WithPaths(paths), WithContext(ctx))
	if err == nil || ExitCode(err) != 130 || !strings.Contains(errOut.String(), string(ErrCodeCLIInterrupted)) {
		t.Fatalf("cancelled model get --effective = err:%v exit:%d stderr:%q", err, ExitCode(err), errOut.String())
	}

	// 2. model set cancelled before WriteModelID does not create cli.json and exits 130.
	preCtx, preCancel := context.WithCancel(context.Background())
	preCancel()
	out.Reset()
	errOut.Reset()
	err = Execute(&out, &errOut, []string{"model", "set", "m1", "--force"}, WithPaths(paths), WithContext(preCtx))
	if err == nil || ExitCode(err) != 130 {
		t.Fatalf("cancelled model set = err:%v exit:%d", err, ExitCode(err))
	}
	if _, statErr := os.Stat(filepath.Join(paths.Root, "cli.json")); !os.IsNotExist(statErr) {
		t.Fatalf("cancelled model set should not write cli.json")
	}

	// 3. usage detects cancelled reqCtx even when fetchSubscriptionUsage returns nil err.
	prevUsage := fetchSubscriptionUsage
	t.Cleanup(func() { fetchSubscriptionUsage = prevUsage })
	usageCtx, usageCancel := context.WithCancel(context.Background())
	fetchSubscriptionUsage = func(reqCtx context.Context, _ desktop.Paths, _ string) ([]desktop.SubscriptionUsageEntry, error) {
		usageCancel()
		return []desktop.SubscriptionUsageEntry{{Service: "codex", Name: "Codex"}}, nil
	}
	out.Reset()
	errOut.Reset()
	err = Execute(&out, &errOut, []string{"usage", "--json"}, WithPaths(paths), WithContext(usageCtx))
	if err == nil || ExitCode(err) != 130 || out.Len() != 0 {
		t.Fatalf("cancelled usage = err:%v exit:%d out:%q stderr:%q", err, ExitCode(err), out.String(), errOut.String())
	}

	// 4. Launcher cancelled before launch does not invoke start and exits 130.
	prevStart := start
	t.Cleanup(func() { start = prevStart })
	launched := false
	start = func(Launch) error {
		launched = true
		return nil
	}
	out.Reset()
	errOut.Reset()
	err = Execute(&out, &errOut, []string{"claude"}, WithPaths(paths), WithContext(preCtx))
	if err == nil || ExitCode(err) != 130 || launched {
		t.Fatalf("cancelled launcher = err:%v exit:%d launched:%v", err, ExitCode(err), launched)
	}
}

func TestResolveProxyClientYAMLAndPortHygiene(t *testing.T) {
	t.Setenv("AKPROXY_LANG", "en")
	t.Setenv("AKPROXY_PORT", "")
	t.Setenv("AKPROXY_CLIENT_KEY", "")

	// 1. Standard config with unknown/warning fields parses silently via (*config.Config).UnmarshalYAML.
	wantKey1 := "client-yaml-fixture-1"
	root1 := t.TempDir()
	paths1 := desktop.ResolveDir(root1)
	cfg1 := fmt.Sprintf("host: \"127.0.0.1\"\nport: 9123\nredis-usage-queue-retention-seconds: 3601\napi-keys:\n  - %q\n", wantKey1)
	if err := os.WriteFile(paths1.Config, []byte(cfg1), 0o600); err != nil {
		t.Fatal(err)
	}
	base, key, err := resolveProxyClient(paths1, 0, false, "", false)
	if err != nil || base != "http://127.0.0.1:9123" || key != wantKey1 {
		t.Fatalf("standard yaml = (%q, %q, %v)", base, key, err)
	}

	// 2. v8 config format (server + access) decodes cleanly.
	wantKeyV8 := "client-v8-fixture-2"
	rootV8 := t.TempDir()
	pathsV8 := desktop.ResolveDir(rootV8)
	cfgV8 := fmt.Sprintf("config-version: 8\nserver:\n  host: \"0.0.0.0\"\n  port: 9443\n  tls:\n    enable: true\naccess:\n  api-keys:\n    - %q\n", wantKeyV8)
	if err := os.WriteFile(pathsV8.Config, []byte(cfgV8), 0o600); err != nil {
		t.Fatal(err)
	}
	base, key, err = resolveProxyClient(pathsV8, 0, false, "", false)
	if err != nil || base != "https://127.0.0.1:9443" || key != wantKeyV8 {
		t.Fatalf("v8 yaml = (%q, %q, %v)", base, key, err)
	}

	// 2b. Mixed legacy host+tls+api-keys with server.port merges field-by-field like SDK.
	wantKeyMixed := "client-mixed-fixture-3"
	rootMixed := t.TempDir()
	pathsMixed := desktop.ResolveDir(rootMixed)
	cfgMixed := fmt.Sprintf("host: \"192.168.1.20\"\ntls:\n  enable: true\napi-keys:\n  - %q\nserver:\n  port: 9443\n", wantKeyMixed)
	if err := os.WriteFile(pathsMixed.Config, []byte(cfgMixed), 0o600); err != nil {
		t.Fatal(err)
	}
	base, key, err = resolveProxyClient(pathsMixed, 0, false, "", false)
	if err != nil || base != "https://192.168.1.20:9443" || key != wantKeyMixed {
		t.Fatalf("mixed yaml = (%q, %q, %v)", base, key, err)
	}

	// 2c. v8 top-level api-keys upstream provider map alongside access.api-keys client keys.
	wantKeyV8Map := "client-v8-map-fixture-4"
	rootV8Map := t.TempDir()
	pathsV8Map := desktop.ResolveDir(rootV8Map)
	cfgV8Map := fmt.Sprintf(`config-version: 8
server:
  host: "127.0.0.1"
  port: 9555
access:
  api-keys:
    - %q
api-keys:
  claude:
    - base-url: "https://upstream.example"
      keys:
        - api-key: "upstream-provider-fixture"
          models:
            - name: "claude-sonnet-4-6"
`, wantKeyV8Map)
	if err := os.WriteFile(pathsV8Map.Config, []byte(cfgV8Map), 0o600); err != nil {
		t.Fatal(err)
	}
	base, key, err = resolveProxyClient(pathsV8Map, 0, false, "", false)
	if err != nil || base != "http://127.0.0.1:9555" || key != wantKeyV8Map {
		t.Fatalf("v8 map yaml = (%q, %q, %v)", base, key, err)
	}

	// 2d. usage goat --json on legacy v1 sources.json with redis-usage-queue-retention-seconds: 3601 emits empty stderr.
	rootLegacy := t.TempDir()
	pathsLegacy := desktop.ResolveDir(rootLegacy)
	if err := os.MkdirAll(pathsLegacy.Auth, 0o700); err != nil {
		t.Fatal(err)
	}
	cfgLegacy := fmt.Sprintf("host: \"127.0.0.1\"\nport: 8317\nauth-dir: %q\nredis-usage-queue-retention-seconds: 3601\napi-keys:\n  - %q\n", pathsLegacy.Auth, wantKey1)
	if err := os.WriteFile(pathsLegacy.Config, []byte(cfgLegacy), 0o600); err != nil {
		t.Fatal(err)
	}
	legacyV1 := `{"version":1,"sources":[{"id":"legacy-plan","page":"opencode-go","apiKey":"plan-fixture","label":"plan-fixture","bindings":{}}]}`
	if err := os.WriteFile(filepath.Join(pathsLegacy.Root, "sources.json"), []byte(legacyV1), 0o600); err != nil {
		t.Fatal(err)
	}
	var legacyOut, legacyErr bytes.Buffer
	if err := Execute(&legacyOut, &legacyErr, []string{"usage", "goat", "--json"}, WithPaths(pathsLegacy)); err != nil {
		t.Fatalf("usage goat --json with retention field failed: %v (stderr=%q)", err, legacyErr.String())
	}
	if strings.TrimSpace(legacyOut.String()) != "[]" || legacyErr.Len() != 0 {
		t.Fatalf("usage goat --json expected [] and empty stderr, got out=%q err=%q", legacyOut.String(), legacyErr.String())
	}

	// 2e. Valid multi-doc YAML uses the first document (matching SDK decodeConfigStream).
	rootMulti := t.TempDir()
	pathsMulti := desktop.ResolveDir(rootMulti)
	cfgMulti := fmt.Sprintf("host: \"127.0.0.1\"\nport: 9123\napi-keys:\n  - %q\n---\nnotes: ok\n", wantKey1)
	if err := os.WriteFile(pathsMulti.Config, []byte(cfgMulti), 0o600); err != nil {
		t.Fatal(err)
	}
	base, key, err = resolveProxyClient(pathsMulti, 0, false, "", false)
	if err != nil || base != "http://127.0.0.1:9123" || key != wantKey1 {
		t.Fatalf("valid multi-doc yaml = (%q, %q, %v)", base, key, err)
	}

	// 3. Empty, non-mapping, malformed trailing multi-doc, unsupported config-version, or semantically invalid YAML fails with ErrCodeConfigRead.
	for _, badYAML := range []string{
		"",
		"   \n",
		"- not-a-map\n",
		"just-a-scalar",
		"host: 127.0.0.1\nport: 8317\n---\n: bad\n",
		"config-version: 99\nserver:\n  port: 8317\n",
		"host: 127.0.0.1\nport: 8317\ntrusted-proxies:\n  - \"not-a-cidr\"\napi-keys:\n  - \"client-bad-proxy\"\n",
	} {
		r := t.TempDir()
		p := desktop.ResolveDir(r)
		if err := os.WriteFile(p.Config, []byte(badYAML), 0o600); err != nil {
			t.Fatal(err)
		}
		_, _, err := resolveProxyClient(p, 0, false, "", false)
		var app *desktop.AppError
		if !errors.As(err, &app) || app.Code != desktop.ErrCodeConfigRead {
			t.Fatalf("bad yaml %q expected CONFIG_READ_FAILED, got %v", badYAML, err)
		}
	}

	// 4. Saved port <= 0 MUST fail with INVALID_PORT (exit 1), NEVER fallback to DefaultPort().
	wantKeyZero := "client-zero-fixture-5"
	rootZero := t.TempDir()
	pathsZero := desktop.ResolveDir(rootZero)
	if err := os.WriteFile(pathsZero.Config, []byte(fmt.Sprintf("host: \"127.0.0.1\"\nport: 0\napi-keys:\n  - %q\n", wantKeyZero)), 0o600); err != nil {
		t.Fatal(err)
	}
	_, _, err = resolveProxyClient(pathsZero, 0, false, "", false)
	var app *desktop.AppError
	if !errors.As(err, &app) || app.Code != desktop.ErrCodeInvalidPort || ExitCode(err) != 1 {
		t.Fatalf("port: 0 expected INVALID_PORT (exit 1), got err=%v exit=%d", err, ExitCode(err))
	}

	// 5. Invalid AKPROXY_PORT emits bilingual env-aware message with ZERO Chinese detail.
	t.Setenv("AKPROXY_PORT", "99999")
	var out, errOut bytes.Buffer
	err = Execute(&out, &errOut, []string{"--json", "--lang", "en", "model", "get", "--effective"}, WithPaths(paths1))
	if err == nil || ExitCode(err) != 2 {
		t.Fatalf("invalid AKPROXY_PORT expected exit 2, got err=%v exit=%d", err, ExitCode(err))
	}
	var env errorEnvelope
	if uErr := json.Unmarshal(errOut.Bytes(), &env); uErr != nil {
		t.Fatalf("invalid json: %v\n%s", uErr, errOut.String())
	}
	if env.Error.Params["env"] != desktop.EnvPortKey || env.Error.Detail != "" || containsHan(env.Error.Message) || !strings.Contains(env.Error.Message, desktop.EnvPortKey) {
		t.Fatalf("invalid AKPROXY_PORT envelope = %+v", env.Error)
	}
}

func TestPreSplitterHardeningHelpAndTestFlags(t *testing.T) {
	t.Setenv("AKPROXY_LANG", "en")
	t.Setenv("AKPROXY_PORT", "")
	t.Setenv("AKPROXY_CLIENT_KEY", "")
	t.Setenv("AKPROXY_CONFIG_DIR", "")

	paths := setupIsolatedProfile(t, 8317, []string{"sk-harden-111111"}, nil)
	prevFetch := fetchModels
	prevStart := start
	t.Cleanup(func() {
		fetchModels = prevFetch
		start = prevStart
	})
	launched := false
	fetchModels = func(string, string) ([]string, error) { return []string{"m1"}, nil }
	start = func(Launch) error {
		launched = true
		return nil
	}

	// 1. Invalid bool values on --help/-h/--version/-v, incompatible flags before -h/-v launcher,
	//    empty/dash first positional tokens, and unconsumed -test.* flags MUST all fail exit 2.
	rejectCases := [][]string{
		{"--help=invalid"},
		{"--help=fAlSe", "claude"},
		{"--version=nope", "codex"},
		{"-h=bad", "claude"},
		{"-v=bad", "pi"},
		{"--json", "-h", "claude"},
		{"--port=70000", "-v", "codex"},
		{"-h", "-", "claude"},
		{"--json", "", "codex"},
		{"-"},
		{""},
		{"model", "clear", "-test.invalid"},
		{"-test.v"},
	}
	for _, args := range rejectCases {
		launched = false
		var out, errOut bytes.Buffer
		err := Execute(&out, &errOut, args, WithPaths(paths))
		if err == nil || ExitCode(err) != 2 || launched || out.Len() != 0 {
			t.Fatalf("args=%q expected exit 2 no-launch no-stdout, got err=%v exit=%d launched=%v out=%q stderr=%q",
				args, err, ExitCode(err), launched, out.String(), errOut.String())
		}
	}

	// 2. scanPreParseHints supports strconv.ParseBool forms (--json=t, T, f, F).
	probeRoot := newRoot(&cliContext{
		stdout: &bytes.Buffer{},
		stderr: &bytes.Buffer{},
		flags: &rootFlags{
			configDir: nonEmptyFlagValue{name: "--config-dir", kind: "path", preserveSpace: true},
			clientKey: nonEmptyFlagValue{name: "--client-key", kind: "ref"},
		},
	}, LangZH)
	for _, tc := range []struct {
		arg  string
		want bool
	}{
		{"--json=t", true},
		{"--json=T", true},
		{"--json=1", true},
		{"--json=f", false},
		{"--json=F", false},
		{"--json=0", false},
	} {
		if got := scanPreParseHints(probeRoot, []string{tc.arg, "usage"}).jsonOut; got != tc.want {
			t.Fatalf("scanPreParseHints(%s).jsonOut = %v, want %v", tc.arg, got, tc.want)
		}
	}

	// 3. Unknown help topic returns CLI_USAGE_ERROR (exit 2), JSON envelope on stderr, empty stdout.
	var out, errOut bytes.Buffer
	err := Execute(&out, &errOut, []string{"--json", "--lang", "en", "help", "nonexistent"}, WithPaths(paths))
	if err == nil || ExitCode(err) != 2 || out.Len() != 0 {
		t.Fatalf("help nonexistent = err:%v exit:%d out:%q stderr:%q", err, ExitCode(err), out.String(), errOut.String())
	}
	var env errorEnvelope
	if uErr := json.Unmarshal(errOut.Bytes(), &env); uErr != nil || env.Error.Code != string(ErrCodeCLIUsage) || env.Error.Outcome != OutcomeUnchanged {
		t.Fatalf("help nonexistent envelope = %+v err=%v raw=%q", env, uErr, errOut.String())
	}

	// 3b. help usage includes -h, --help consistently and preserves completion ValidArgsFunction.
	out.Reset()
	errOut.Reset()
	if err := Execute(&out, &errOut, []string{"--lang", "en", "help", "usage"}, WithPaths(paths)); err != nil {
		t.Fatalf("help usage failed: %v", err)
	}
	if !strings.Contains(out.String(), "-h, --help") {
		t.Fatalf("help usage missing -h, --help:\n%s", out.String())
	}
	out.Reset()
	errOut.Reset()
	if err := Execute(&out, &errOut, []string{"__complete", "help", "model", "g"}, WithPaths(paths)); err != nil {
		t.Fatalf("__complete help model g failed: %v (stderr=%q)", err, errOut.String())
	}
	if !strings.Contains(out.String(), "get") {
		t.Fatalf("__complete help model g missing get:\n%s", out.String())
	}

	// 4. Fast-path --help ignores app.json even when --config-dir points to a dir with language=en (or a dir named app.json).
	t.Setenv("AKPROXY_LANG", "")
	t.Setenv("LC_ALL", "")
	t.Setenv("LC_MESSAGES", "")
	t.Setenv("LANG", "zh_CN.UTF-8")
	fastDir := t.TempDir()
	enPrefs := desktop.DefaultAppPrefs()
	enPrefs.Language = "en"
	if err := desktop.WriteAppPrefs(fastDir, enPrefs); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	errOut.Reset()
	if err := Execute(&out, &errOut, []string{"--config-dir", fastDir, "--help"}); err != nil {
		t.Fatalf("fast-path --config-dir --help failed: %v", err)
	}
	if !strings.Contains(out.String(), "把本机代理接到终端") {
		t.Fatalf("fast-path --help should not read app.json, got:\n%s", out.String())
	}

	// 5. Non-blank --config-dir with leading (and on Unix trailing) spaces is preserved without TrimSpace.
	spacedBase := " spaced dir "
	if runtime.GOOS == "windows" {
		// Win32 strips trailing spaces from directory names, while leading spaces are valid.
		spacedBase = " spaced dir"
	}
	spacedDir := filepath.Join(t.TempDir(), spacedBase)
	if err := os.MkdirAll(spacedDir, 0o700); err != nil {
		t.Fatal(err)
	}
	// Verify nonEmptyFlagValue preserves spaces directly.
	var dirFlag nonEmptyFlagValue
	dirFlag.preserveSpace = true
	if err := dirFlag.Set(spacedDir); err != nil || dirFlag.val != spacedDir {
		t.Fatalf("config-dir flag trimmed spaces: got %q want %q (err=%v)", dirFlag.val, spacedDir, err)
	}
	if hints := scanPreParseHints(probeRoot, []string{"--config-dir", spacedDir, "model", "get"}); hints.configDir != spacedDir {
		t.Fatalf("scanPreParseHints trimmed --config-dir: got %q want %q", hints.configDir, spacedDir)
	}
	spacedPaths := desktop.ResolveDir(spacedDir)
	if err := os.MkdirAll(spacedPaths.Root, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := desktop.Ensure(spacedPaths); err != nil {
		t.Fatal(err)
	}
	if err := WriteModelID(filepath.Join(spacedPaths.Root, "cli.json"), "spaced-model"); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	errOut.Reset()
	if err := Execute(&out, &errOut, []string{"--config-dir", spacedDir, "model", "get"}); err != nil {
		t.Fatalf("--config-dir with spaces failed: %v (stderr=%q)", err, errOut.String())
	}
	if strings.TrimSpace(out.String()) != "spaced-model" {
		t.Fatalf("--config-dir with spaces got %q, want spaced-model", out.String())
	}
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) {
	return 0, errors.New("broken pipe")
}

type cancelledWriter struct{}

func (cancelledWriter) Write([]byte) (int, error) {
	return 0, context.Canceled
}

func TestModelClearAndPostWriteOutcomeAndLocaleFallback(t *testing.T) {
	// 1. OS locale fallback when env vars are unset.
	prevDetector := osLocaleDetector
	t.Cleanup(func() { osLocaleDetector = prevDetector })
	t.Setenv("LC_ALL", "")
	t.Setenv("LC_MESSAGES", "")
	t.Setenv("LANG", "")
	t.Setenv("AKPROXY_LANG", "")

	osLocaleDetector = func() string { return "en-US" }
	if got := detectSystemLang(); got != LangEN {
		t.Fatalf("osLocaleDetector en-US = %q, want en", got)
	}
	osLocaleDetector = func() string { return "zh-CN" }
	if got := detectSystemLang(); got != LangZH {
		t.Fatalf("osLocaleDetector zh-CN = %q, want zh-CN", got)
	}
	osLocaleDetector = func() string { return "ja-JP" }
	if got := detectSystemLang(); got != LangZH {
		t.Fatalf("osLocaleDetector ja-JP = %q, want zh-CN fallback", got)
	}

	// 2. ClearModelID performs zero writes when cli.json is absent (no .cli.json.lock created)
	//    and refuses to delete a directory named cli.json.
	emptyRoot := t.TempDir()
	if existed, prev, err := ClearModelID(filepath.Join(emptyRoot, "cli.json")); err != nil || existed || prev != "" {
		t.Fatalf("ClearModelID absent = (%v, %q, %v)", existed, prev, err)
	}
	if entries, err := os.ReadDir(emptyRoot); err != nil || len(entries) != 0 {
		t.Fatalf("ClearModelID on absent cli.json created files: %v (err=%v)", entries, err)
	}

	// 2b. Contended .cli.json.lock honors context cancellation (exit 130, OutcomeUnchanged).
	lockDir := t.TempDir()
	lockedPath := filepath.Join(lockDir, "cli.json")
	if err := os.WriteFile(lockedPath, []byte(`{"model":{"id":"existing"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	unlockHeld, err := acquireFileLockContext(context.Background(), modelLockPath(lockedPath))
	if err != nil {
		t.Fatalf("acquire held lock: %v", err)
	}
	t.Cleanup(unlockHeld)
	lockCtx, lockCancel := context.WithTimeout(context.Background(), 60*time.Millisecond)
	t.Cleanup(lockCancel)
	if err := WriteModelIDContext(lockCtx, lockedPath, "blocked"); err == nil || ExitCode(err) != 130 {
		t.Fatalf("WriteModelIDContext under held lock expected exit 130, got err=%v exit=%d", err, ExitCode(err))
	}
	lockCtx2, lockCancel2 := context.WithTimeout(context.Background(), 60*time.Millisecond)
	t.Cleanup(lockCancel2)
	if _, _, err := ClearModelIDContext(lockCtx2, lockedPath); err == nil || ExitCode(err) != 130 {
		t.Fatalf("ClearModelIDContext under held lock expected exit 130, got err=%v exit=%d", err, ExitCode(err))
	}
	unlockHeld()

	dirRoot := t.TempDir()
	dirCliJSON := filepath.Join(dirRoot, "cli.json")
	if err := os.Mkdir(dirCliJSON, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, _, err := ClearModelID(dirCliJSON); err == nil {
		t.Fatal("ClearModelID should fail on directory cli.json")
	}
	if info, statErr := os.Stat(dirCliJSON); statErr != nil || !info.IsDir() {
		t.Fatalf("ClearModelID removed or altered directory cli.json: err=%v", statErr)
	}

	// 3. Post-mutation stdout write error reports OutcomeApplied (NOT OutcomeUnchanged).
	paths := setupIsolatedProfile(t, 8317, []string{"sk-outcome-111111"}, nil)
	var errOut bytes.Buffer
	err = Execute(failingWriter{}, &errOut, []string{"--json", "--lang", "en", "model", "set", "m-applied", "--force"}, WithPaths(paths))
	if err == nil {
		t.Fatal("expected stdout write error")
	}
	var env errorEnvelope
	if uErr := json.Unmarshal(errOut.Bytes(), &env); uErr != nil || env.Error.Outcome != OutcomeApplied {
		t.Fatalf("post-write model set stdout error expected outcome=applied, got %+v raw=%q", env, errOut.String())
	}

	errOut.Reset()
	err = Execute(failingWriter{}, &errOut, []string{"--json", "--lang", "en", "model", "clear"}, WithPaths(paths))
	if err == nil {
		t.Fatal("expected stdout write error on model clear")
	}
	env = errorEnvelope{}
	if uErr := json.Unmarshal(errOut.Bytes(), &env); uErr != nil || env.Error.Outcome != OutcomeApplied {
		t.Fatalf("post-delete model clear stdout error expected outcome=applied, got %+v raw=%q", env, errOut.String())
	}

	// 3b. Cancelled stdout write after WriteModelID preserves OutcomeApplied + exit 130.
	errOut.Reset()
	err = Execute(cancelledWriter{}, &errOut, []string{"--json", "--lang", "en", "model", "set", "m-cancel-out", "--force"}, WithPaths(paths))
	if err == nil || ExitCode(err) != 130 {
		t.Fatalf("cancelled post-write expected exit 130, got err=%v exit=%d", err, ExitCode(err))
	}
	env = errorEnvelope{}
	if uErr := json.Unmarshal(errOut.Bytes(), &env); uErr != nil || env.Error.Outcome != OutcomeApplied || env.Error.Code != string(ErrCodeCLIInterrupted) {
		t.Fatalf("cancelled post-write envelope expected outcome=applied CLI_INTERRUPTED, got %+v raw=%q", env, errOut.String())
	}

	// 4. redactUsageLabel preserves non-email OAuth labels containing "…" while redacting emails & key-plans.
	if got := redactUsageLabel("codex", "工作区…上海", true, false); got != "工作区…上海" {
		t.Fatalf("non-email OAuth label with ellipsis was redacted: %q", got)
	}
	if got := redactUsageLabel("codex", "alice@example.com", true, false); got != "••••@••••" {
		t.Fatalf("email should be redacted: %q", got)
	}
	if got := redactUsageLabel("opencode-go", "sk-ab…9f2a", true, false); got != "••••••••" {
		t.Fatalf("opencode-go key mask should be redacted: %q", got)
	}
	if got := redactUsageLabel("commandcode", "sk-cd…1234", true, false); got != "••••••••" {
		t.Fatalf("commandcode key mask should be redacted: %q", got)
	}
}

func TestPickWithGumForcesNoColorEvenWhenZero(t *testing.T) {
	prevRun := runGumFilter
	t.Cleanup(func() { runGumFilter = prevRun })

	var seenInPicker string
	runGumFilter = func(filter.Options) error {
		seenInPicker = os.Getenv("NO_COLOR")
		_, err := os.Stdout.WriteString("m1\n")
		return err
	}

	// When NO_COLOR=0 is set, noColor=true MUST force NO_COLOR=1 during execution and restore "0" after.
	t.Setenv("NO_COLOR", "0")
	chosen, err := pickWithGumOptions([]string{"m1", "m2"}, "", true)
	if err != nil || chosen != "m1" {
		t.Fatalf("pickWithGumOptions = (%q, %v)", chosen, err)
	}
	if seenInPicker != "1" {
		t.Fatalf("NO_COLOR during picker = %q, want 1", seenInPicker)
	}
	if got := os.Getenv("NO_COLOR"); got != "0" {
		t.Fatalf("NO_COLOR after picker = %q, want restored 0", got)
	}

	// When NO_COLOR is originally unset, noColor=true sets "1" and unsets after.
	if err := os.Unsetenv("NO_COLOR"); err != nil {
		t.Fatal(err)
	}
	seenInPicker = ""
	if _, err := pickWithGumOptions([]string{"m1"}, "", true); err != nil {
		t.Fatal(err)
	}
	if seenInPicker != "1" {
		t.Fatalf("NO_COLOR during picker (unset case) = %q, want 1", seenInPicker)
	}
	if _, stillSet := os.LookupEnv("NO_COLOR"); stillSet {
		t.Fatal("NO_COLOR should be unset after picker returns")
	}
}

func TestHelperProcessSleep(t *testing.T) {
	if os.Getenv("AKPROXY_TEST_SLEEP_CHILD") != "1" {
		return
	}
	signal.Ignore(os.Interrupt)
	if readyFile := os.Getenv("AKPROXY_TEST_READY_FILE"); readyFile != "" {
		_ = os.WriteFile(readyFile, []byte("ready"), 0o600)
	}
	time.Sleep(30 * time.Second)
	os.Exit(0)
}

func TestStartProcessContextBoundedInterruptGracePeriod(t *testing.T) {
	prevGrace := interruptGracePeriod
	interruptGracePeriod = 150 * time.Millisecond
	t.Cleanup(func() { interruptGracePeriod = prevGrace })

	tempDir, err := os.MkdirTemp("", "akproxy-grace-test-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(tempDir) })

	readyFile := filepath.Join(t.TempDir(), "child-ready")
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	readyErr := make(chan error, 1)
	go func() {
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			if _, statErr := os.Stat(readyFile); statErr == nil {
				cancel()
				readyErr <- nil
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		cancel()
		readyErr <- errors.New("timed out waiting for child ready file")
	}()

	startTime := time.Now()
	launch := Launch{
		Argv: []string{os.Args[0], "-test.run=^TestHelperProcessSleep$"},
		Env: map[string]string{
			"AKPROXY_TEST_SLEEP_CHILD": "1",
			"AKPROXY_TEST_READY_FILE":  readyFile,
		},
		Dir: tempDir,
	}
	err = startProcessContext(ctx, launch)
	elapsed := time.Since(startTime)
	if rErr := <-readyErr; rErr != nil {
		t.Fatal(rErr)
	}
	if err == nil || ExitCode(err) != 130 {
		t.Fatalf("expected exit 130 on cancelled child, got err=%v exit=%d", err, ExitCode(err))
	}
	if elapsed > 5*time.Second {
		t.Fatalf("startProcessContext took too long (%v); grace kill did not bound wait", elapsed)
	}
	if _, statErr := os.Stat(tempDir); !os.IsNotExist(statErr) {
		t.Fatalf("launch.Dir was not cleaned up after kill: statErr=%v", statErr)
	}
}
