package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"akproxy/internal/control"
	"akproxy/internal/desktop"
)

func setupMigratedProfile(t *testing.T, port int, keys []string, labels map[string]string) desktop.Paths {
	t.Helper()
	paths := setupIsolatedProfile(t, port, keys, labels)
	if err := desktop.WriteOwnershipProtocol(paths); err != nil {
		t.Fatalf("WriteOwnershipProtocol: %v", err)
	}
	return paths
}

func startMockOpenAIUpstream(t *testing.T, models []string, hits *atomic.Int32) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hits != nil {
			hits.Add(1)
		}
		if r.Header.Get("Authorization") == "" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if strings.HasSuffix(r.URL.Path, "/models") {
			type modelObj struct {
				ID string `json:"id"`
			}
			data := make([]modelObj, 0, len(models))
			for _, m := range models {
				data = append(data, modelObj{ID: m})
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestP1bSettingsCommands(t *testing.T) {
	t.Setenv("AKPROXY_LANG", "en")
	t.Setenv("AKPROXY_PORT", "")
	t.Setenv("AKPROXY_CONFIG_DIR", "")

	paths := setupMigratedProfile(t, 8317, []string{"sk-settings-test-key-0001"}, nil)

	// 1. setting list --json returns all 9 canonical keys.
	var out, errOut bytes.Buffer
	if err := Execute(&out, &errOut, []string{"setting", "list", "--json"}, WithPaths(paths)); err != nil {
		t.Fatalf("setting list --json failed: %v (stderr=%q)", err, errOut.String())
	}
	if errOut.Len() != 0 {
		t.Fatalf("setting list --json stderr = %q", errOut.String())
	}
	var listDTO SettingsListDTO
	if err := json.Unmarshal(out.Bytes(), &listDTO); err != nil {
		t.Fatalf("decode SettingsListDTO: %v\n%s", err, out.String())
	}
	if listDTO.SchemaVersion != 1 || len(listDTO.Settings) != 9 {
		t.Fatalf("expected 9 canonical settings, got %+v", listDTO)
	}

	// 2. Multi-key set across config.yaml + app.json, plus proxy-url with credentials.
	out.Reset()
	errOut.Reset()
	args := []string{
		"settings", "set",
		"service.routing-strategy=fill-first",
		"service.debug=on",
		"service.proxy-url=http://alice:super-secret-pass@127.0.0.1:7890",
		"app.language=en",
		"app.livestream=on",
		"--json",
	}
	if err := Execute(&out, &errOut, args, WithPaths(paths)); err != nil {
		t.Fatalf("multi-key set failed: %v (stderr=%q)", err, errOut.String())
	}
	if strings.Contains(out.String(), "super-secret-pass") {
		t.Fatalf("proxy-url password leaked in setting set output:\n%s", out.String())
	}
	var applyDTO SettingsApplyDTO
	if err := json.Unmarshal(out.Bytes(), &applyDTO); err != nil {
		t.Fatalf("decode SettingsApplyDTO: %v\n%s", err, out.String())
	}
	if applyDTO.SchemaVersion != 1 || applyDTO.Action != "set" || applyDTO.Outcome != OutcomeApplied || len(applyDTO.ChangedKeys) != 5 {
		t.Fatalf("unexpected SettingsApplyDTO: %+v", applyDTO)
	}

	// 3. setting get service.proxy-url redacts credentials (both human and --json).
	out.Reset()
	errOut.Reset()
	if err := Execute(&out, &errOut, []string{"config", "get", "service.proxy-url", "--json"}, WithPaths(paths)); err != nil {
		t.Fatalf("setting get proxy-url failed: %v (stderr=%q)", err, errOut.String())
	}
	if strings.Contains(out.String(), "super-secret-pass") {
		t.Fatalf("proxy-url password leaked in setting get:\n%s", out.String())
	}
	var getDTO SettingGetDTO
	if err := json.Unmarshal(out.Bytes(), &getDTO); err != nil || !getDTO.Setting.Redacted {
		t.Fatalf("expected redacted proxy-url DTO, got %+v err=%v", getDTO, err)
	}

	// 4. Single "<key> <value>" form works.
	out.Reset()
	errOut.Reset()
	if err := Execute(&out, &errOut, []string{"setting", "set", "app.usage-percent-mode", "used"}, WithPaths(paths)); err != nil {
		t.Fatalf("single pair set failed: %v (stderr=%q)", err, errOut.String())
	}
	out.Reset()
	errOut.Reset()
	if err := Execute(&out, &errOut, []string{"setting", "get", "app.usage-percent-mode"}, WithPaths(paths)); err != nil {
		t.Fatalf("setting get failed: %v", err)
	}
	if strings.TrimSpace(out.String()) != "used" {
		t.Fatalf("got %q, want used", out.String())
	}

	// 5. Unknown setting key returns CLI_USAGE_ERROR (exit 2, unchanged) + "Did you mean" suggestion.
	out.Reset()
	errOut.Reset()
	err := Execute(&out, &errOut, []string{"--json", "--lang", "en", "setting", "get", "service.prt"}, WithPaths(paths))
	if err == nil || ExitCode(err) != 2 || out.Len() != 0 {
		t.Fatalf("unknown setting key: err=%v exit=%d out=%q stderr=%q", err, ExitCode(err), out.String(), errOut.String())
	}
	var env errorEnvelope
	if uErr := json.Unmarshal(errOut.Bytes(), &env); uErr != nil || env.Error.Code != string(ErrCodeCLIUsage) || env.Error.Outcome != OutcomeUnchanged {
		t.Fatalf("unknown setting envelope = %+v err=%v raw=%q", env, uErr, errOut.String())
	}
	if !strings.Contains(env.Error.Hint, "service.port") || containsHan(env.Error.Message+env.Error.Hint) {
		t.Fatalf("expected 'Did you mean service.port' English hint, got %+v", env.Error)
	}

	// 6. Upfront multi-key validation: invalid value in 2nd pair leaves 1st key completely unchanged on disk!
	out.Reset()
	errOut.Reset()
	err = Execute(&out, &errOut, []string{"--json", "setting", "set", "app.usage-reset-mode=exact", "service.port=99999"}, WithPaths(paths))
	if err == nil || ExitCode(err) != 2 || out.Len() != 0 {
		t.Fatalf("invalid multi-key set: err=%v exit=%d out=%q", err, ExitCode(err), out.String())
	}
	env = errorEnvelope{}
	if uErr := json.Unmarshal(errOut.Bytes(), &env); uErr != nil || env.Error.Code != string(ErrCodeCLIUsage) || env.Error.Outcome != OutcomeUnchanged {
		t.Fatalf("invalid multi-key envelope = %+v raw=%q", env, errOut.String())
	}
	if got := desktop.ReadAppPrefs(paths.Root).UsageResetMode; got != "countdown" {
		t.Fatalf("app.usage-reset-mode was modified despite upfront validation failure! got=%q", got)
	}

	// 7. Duplicate key and flag-like args rejected upfront (exit 2, unchanged).
	for _, badArgs := range [][]string{
		{"setting", "set", "service.debug=on", "service.debug=off"},
		{"setting", "set", "--", "--bogus=1"},
		{"setting", "set", "service.debug"},
	} {
		out.Reset()
		errOut.Reset()
		err := Execute(&out, &errOut, append([]string{"--json"}, badArgs...), WithPaths(paths))
		if err == nil || ExitCode(err) != 2 || out.Len() != 0 {
			t.Fatalf("%v expected exit 2, got err=%v exit=%d out=%q", badArgs, err, ExitCode(err), out.String())
		}
	}

	// 8. setting reset restores default value; repeating the same set is a no-op with outcome="unchanged".
	out.Reset()
	errOut.Reset()
	if err := Execute(&out, &errOut, []string{"setting", "reset", "service.debug", "--json"}, WithPaths(paths)); err != nil {
		t.Fatalf("setting reset failed: %v (stderr=%q)", err, errOut.String())
	}
	applyDTO = SettingsApplyDTO{}
	if err := json.Unmarshal(out.Bytes(), &applyDTO); err != nil || applyDTO.Action != "reset" || len(applyDTO.ChangedKeys) != 1 || applyDTO.ChangedKeys[0] != "service.debug" {
		t.Fatalf("unexpected reset DTO: %+v err=%v", applyDTO, err)
	}

	out.Reset()
	errOut.Reset()
	if err := Execute(&out, &errOut, []string{"setting", "set", "service.debug=off", "--json"}, WithPaths(paths)); err != nil {
		t.Fatalf("no-op setting set failed: %v (stderr=%q)", err, errOut.String())
	}
	applyDTO = SettingsApplyDTO{}
	if err := json.Unmarshal(out.Bytes(), &applyDTO); err != nil || len(applyDTO.ChangedKeys) != 0 || applyDTO.Outcome != OutcomeUnchanged {
		t.Fatalf("no-op setting set expected outcome=unchanged, got %+v err=%v", applyDTO, err)
	}
}

func TestP1bClientKeyCommands(t *testing.T) {
	t.Setenv("AKPROXY_LANG", "en")
	t.Setenv("AKPROXY_PORT", "")
	t.Setenv("AKPROXY_CONFIG_DIR", "")

	shortKey := "short-key-12" // <16 runes -> must be masked opaquely as "••••••••"
	longKey := "sk-long-primary-key-1234567890"
	paths := setupMigratedProfile(t, 8317, []string{shortKey, longKey}, map[string]string{
		longKey: "primary",
	})
	// Inject a YAML comment to verify key writes preserve config.yaml comments.
	rawCfg, err := os.ReadFile(paths.Config)
	if err != nil {
		t.Fatal(err)
	}
	commentMarker := "# keep-this-user-comment"
	if err := os.WriteFile(paths.Config, append([]byte(commentMarker+"\n"), rawCfg...), 0o600); err != nil {
		t.Fatal(err)
	}

	// 1. key list & thin plural keys mask by default; short key <16 runes is opaque "••••••••".
	for _, cmdArgs := range [][]string{{"key", "list", "--json"}, {"keys", "--json"}, {"key", "--json"}} {
		var out, errOut bytes.Buffer
		if err := Execute(&out, &errOut, cmdArgs, WithPaths(paths)); err != nil {
			t.Fatalf("%v failed: %v (stderr=%q)", cmdArgs, err, errOut.String())
		}
		if strings.Contains(out.String(), shortKey) || strings.Contains(out.String(), longKey) {
			t.Fatalf("%v leaked plaintext key:\n%s", cmdArgs, out.String())
		}
		var dto ClientKeyListDTO
		if err := json.Unmarshal(out.Bytes(), &dto); err != nil || dto.Revealed || len(dto.Keys) != 2 {
			t.Fatalf("%v unexpected DTO: %+v err=%v", cmdArgs, dto, err)
		}
		if dto.Keys[0].KeyMask != "••••••••" || dto.Keys[0].APIKey != "" {
			t.Fatalf("short key (<16 runes) not opaquely masked: %+v", dto.Keys[0])
		}
	}

	// 2. keys --reveal --json shows plaintext.
	var out, errOut bytes.Buffer
	if err := Execute(&out, &errOut, []string{"keys", "--reveal", "--json"}, WithPaths(paths)); err != nil {
		t.Fatalf("keys --reveal failed: %v", err)
	}
	var revDTO ClientKeyListDTO
	if err := json.Unmarshal(out.Bytes(), &revDTO); err != nil || !revDTO.Revealed || revDTO.Keys[0].APIKey != shortKey || revDTO.Keys[1].APIKey != longKey {
		t.Fatalf("keys --reveal DTO = %+v err=%v", revDTO, err)
	}

	// 3. key add auto-generates sk-<48hex> and prints full key ONCE.
	out.Reset()
	errOut.Reset()
	if err := Execute(&out, &errOut, []string{"key", "add", "--label", "ci-bot", "--json"}, WithPaths(paths)); err != nil {
		t.Fatalf("key add auto failed: %v (stderr=%q)", err, errOut.String())
	}
	var addDTO ClientKeyMutationDTO
	if err := json.Unmarshal(out.Bytes(), &addDTO); err != nil || addDTO.Action != "add" || addDTO.Key.Label != "ci-bot" || !strings.HasPrefix(addDTO.Key.APIKey, "sk-") || len(addDTO.Key.APIKey) != 51 {
		t.Fatalf("unexpected auto key add DTO: %+v err=%v", addDTO, err)
	}

	// 4. key add via --value-stdin and --value-env; conflicting flags rejected.
	out.Reset()
	errOut.Reset()
	err = Execute(&out, &errOut, []string{"--json", "key", "add", "--value-stdin", "--value-env", "MY_KEY"}, WithPaths(paths))
	if err == nil || ExitCode(err) != 2 {
		t.Fatalf("conflicting value flags expected exit 2: err=%v exit=%d", err, ExitCode(err))
	}

	out.Reset()
	errOut.Reset()
	if err := Execute(&out, &errOut, []string{"key", "add", "--label", "from-stdin", "--value-stdin", "--json"}, WithPaths(paths), WithStdin(strings.NewReader("sk-custom-stdin-key-0000001\n"))); err != nil {
		t.Fatalf("key add --value-stdin failed: %v (stderr=%q)", err, errOut.String())
	}
	addDTO = ClientKeyMutationDTO{}
	if err := json.Unmarshal(out.Bytes(), &addDTO); err != nil || addDTO.Key.APIKey != "sk-custom-stdin-key-0000001" {
		t.Fatalf("stdin key add DTO = %+v err=%v", addDTO, err)
	}

	t.Setenv("AKPROXY_TEST_KEY_ENV", "sk-custom-env-key-0000002")
	out.Reset()
	errOut.Reset()
	if err := Execute(&out, &errOut, []string{"key", "add", "--label", "from-env", "--value-env", "AKPROXY_TEST_KEY_ENV", "--json"}, WithPaths(paths)); err != nil {
		t.Fatalf("key add --value-env failed: %v (stderr=%q)", err, errOut.String())
	}

	// 5. key label rejects numeric index "1", rejects <label> + --clear conflict, succeeds with stable ref.
	out.Reset()
	errOut.Reset()
	err = Execute(&out, &errOut, []string{"--json", "key", "label", "1", "bad-ref"}, WithPaths(paths))
	if err == nil || ExitCode(err) != 2 {
		t.Fatalf("numeric index label expected exit 2: err=%v exit=%d stderr=%q", err, ExitCode(err), errOut.String())
	}
	out.Reset()
	errOut.Reset()
	err = Execute(&out, &errOut, []string{"--json", "key", "label", "ci-bot", "extra", "--clear"}, WithPaths(paths))
	if err == nil || ExitCode(err) != 2 {
		t.Fatalf("conflicting label + --clear expected exit 2: err=%v exit=%d", err, ExitCode(err))
	}
	out.Reset()
	errOut.Reset()
	if err := Execute(&out, &errOut, []string{"key", "label", "ci-bot", "ci-renamed", "--json"}, WithPaths(paths)); err != nil {
		t.Fatalf("key label by unique label failed: %v (stderr=%q)", err, errOut.String())
	}
	out.Reset()
	errOut.Reset()
	if err := Execute(&out, &errOut, []string{"key", "label", "ci-renamed", "--clear", "--json"}, WithPaths(paths)); err != nil {
		t.Fatalf("key label --clear failed: %v (stderr=%q)", err, errOut.String())
	}

	// 6. key rotate requires --yes in non-TTY (CLI_CONFIRM_REQUIRED, exit 2), rejects numeric index, preserves label.
	out.Reset()
	errOut.Reset()
	err = Execute(&out, &errOut, []string{"--json", "key", "rotate", "from-env"}, WithPaths(paths), WithIsTerminal(func() bool { return false }))
	if err == nil || ExitCode(err) != 2 {
		t.Fatalf("rotate without --yes expected exit 2: err=%v exit=%d", err, ExitCode(err))
	}
	var env errorEnvelope
	if uErr := json.Unmarshal(errOut.Bytes(), &env); uErr != nil || env.Error.Code != string(ErrCodeCLIConfirmRequired) || env.Error.Outcome != OutcomeUnchanged {
		t.Fatalf("rotate confirm envelope = %+v raw=%q", env, errOut.String())
	}

	// Interactive TTY prompt declines on 'n' (exit 130) and proceeds on 'y'.
	out.Reset()
	errOut.Reset()
	err = Execute(&out, &errOut, []string{"key", "rotate", "from-env"}, WithPaths(paths), WithIsTerminal(func() bool { return true }), WithStdin(strings.NewReader("n\n")))
	if err == nil || ExitCode(err) != 130 {
		t.Fatalf("rotate declined on TTY expected exit 130: err=%v exit=%d", err, ExitCode(err))
	}

	out.Reset()
	errOut.Reset()
	if err := Execute(&out, &errOut, []string{"key", "rotate", "from-env", "--yes", "--json"}, WithPaths(paths)); err != nil {
		t.Fatalf("key rotate --yes failed: %v (stderr=%q)", err, errOut.String())
	}
	var rotDTO ClientKeyMutationDTO
	if err := json.Unmarshal(out.Bytes(), &rotDTO); err != nil || rotDTO.Action != "rotate" || rotDTO.Key.Label != "from-env" || rotDTO.Key.APIKey == "sk-custom-env-key-0000002" || !strings.HasPrefix(rotDTO.Key.APIKey, "sk-") {
		t.Fatalf("unexpected rotate DTO: %+v err=%v", rotDTO, err)
	}

	// 7. key rm requires --yes in non-TTY, rejects numeric index, removes keys down to 1, refuses last key (NO_CLIENT_KEYS).
	out.Reset()
	errOut.Reset()
	err = Execute(&out, &errOut, []string{"--json", "key", "rm", "from-env"}, WithPaths(paths), WithIsTerminal(func() bool { return false }))
	if err == nil || ExitCode(err) != 2 {
		t.Fatalf("key rm without --yes expected exit 2: err=%v exit=%d", err, ExitCode(err))
	}
	out.Reset()
	errOut.Reset()
	err = Execute(&out, &errOut, []string{"--json", "key", "rm", "1", "-y"}, WithPaths(paths))
	if err == nil || ExitCode(err) != 2 {
		t.Fatalf("key rm numeric index expected exit 2: err=%v exit=%d", err, ExitCode(err))
	}

	// Delete until only 1 key remains.
	out.Reset()
	errOut.Reset()
	if err := Execute(&out, &errOut, []string{"keys", "--json"}, WithPaths(paths)); err != nil {
		t.Fatal(err)
	}
	var curKeys ClientKeyListDTO
	if err := json.Unmarshal(out.Bytes(), &curKeys); err != nil {
		t.Fatal(err)
	}
	for i := 1; i < len(curKeys.Keys); i++ {
		out.Reset()
		errOut.Reset()
		if err := Execute(&out, &errOut, []string{"key", "rm", curKeys.Keys[i].ID, "-y", "--json"}, WithPaths(paths)); err != nil {
			t.Fatalf("key rm %s failed: %v (stderr=%q)", curKeys.Keys[i].ID, err, errOut.String())
		}
	}
	// Attempting to delete the last key MUST fail with NO_CLIENT_KEYS.
	out.Reset()
	errOut.Reset()
	err = Execute(&out, &errOut, []string{"--json", "key", "rm", curKeys.Keys[0].ID, "-y"}, WithPaths(paths))
	if err == nil || ExitCode(err) != 1 {
		t.Fatalf("deleting last key expected exit 1: err=%v exit=%d stderr=%q", err, ExitCode(err), errOut.String())
	}
	env = errorEnvelope{}
	if uErr := json.Unmarshal(errOut.Bytes(), &env); uErr != nil || env.Error.Code != string(desktop.ErrCodeNoClientKeys) || env.Error.Outcome != OutcomeUnchanged {
		t.Fatalf("last key delete envelope = %+v raw=%q", env, errOut.String())
	}

	// Verify YAML comment was preserved across all key mutations.
	afterCfg, err := os.ReadFile(paths.Config)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(afterCfg), commentMarker) {
		t.Fatalf("config.yaml comment was lost during key CRUD!\n%s", string(afterCfg))
	}
}

func TestP1bSourceCommands(t *testing.T) {
	t.Setenv("AKPROXY_LANG", "en")
	t.Setenv("AKPROXY_PORT", "")
	t.Setenv("AKPROXY_CONFIG_DIR", "")

	paths := setupMigratedProfile(t, 8317, []string{"sk-source-test-key-0001"}, nil)
	rawCfg, err := os.ReadFile(paths.Config)
	if err != nil {
		t.Fatal(err)
	}
	commentMarker := "# preserve-source-comment"
	if err := os.WriteFile(paths.Config, append([]byte(commentMarker+"\n"), rawCfg...), 0o600); err != nil {
		t.Fatal(err)
	}

	var hits atomic.Int32
	upstream := startMockOpenAIUpstream(t, []string{"gpt-custom-1", "gpt-custom-2"}, &hits)

	// 1. Flag validation: conflicting <template-id> + --url, conflicting secret flags, missing secret on non-TTY.
	for _, tc := range []struct {
		args     []string
		wantCode desktop.ErrorCode
	}{
		{[]string{"source", "add", "deepseek", "--url", upstream.URL}, ErrCodeCLIUsage},
		{[]string{"source", "add"}, ErrCodeCLIUsage},
		{[]string{"source", "add", "--url", upstream.URL, "--api-key-stdin", "--api-key-env", "FOO"}, ErrCodeCLIUsage},
		{[]string{"source", "add", "--url", upstream.URL}, ErrCodeCLINonInteractive},
	} {
		var out, errOut bytes.Buffer
		err := Execute(&out, &errOut, append([]string{"--json"}, tc.args...), WithPaths(paths), WithIsTerminal(func() bool { return false }))
		if err == nil || ExitCode(err) != 2 || out.Len() != 0 {
			t.Fatalf("%v expected exit 2: err=%v exit=%d out=%q", tc.args, err, ExitCode(err), out.String())
		}
		var env errorEnvelope
		if uErr := json.Unmarshal(errOut.Bytes(), &env); uErr != nil || env.Error.Code != string(tc.wantCode) || env.Error.Outcome != OutcomeUnchanged {
			t.Fatalf("%v envelope = %+v want %s raw=%q", tc.args, env, tc.wantCode, errOut.String())
		}
		if tc.wantCode == ErrCodeCLINonInteractive && !strings.Contains(env.Error.Hint, "--api-key-stdin") {
			t.Fatalf("missing concrete secret flag hint: %+v", env.Error)
		}
	}

	// 1b. BaseURL userinfo is rejected without leaking credentials; apiSourceToDTO also redacts embedded userinfo defensively.
	{
		var uOut, uErr bytes.Buffer
		secretURL := "https://alice:top-secret-pass@api.example.com/v1"
		err := Execute(&uOut, &uErr, []string{"--json", "--lang", "en", "source", "add", "--url", secretURL, "--api-key-stdin"}, WithPaths(paths), WithStdin(strings.NewReader("sk-test-key\n")))
		if err == nil || uOut.Len() != 0 {
			t.Fatalf("source add with userinfo URL should fail: err=%v out=%q", err, uOut.String())
		}
		if strings.Contains(uErr.String(), "top-secret-pass") || strings.Contains(uErr.String(), "alice:") {
			t.Fatalf("source add userinfo URL error leaked credentials: %q", uErr.String())
		}
		sanitizedDTO := apiSourceToDTO(desktop.APISource{
			ID:      "src-u",
			BaseURL: secretURL + "?api_key=leak#frag",
			KeyMask: "sk-1…9999",
		}, false)
		if sanitizedDTO.BaseURL != "https://[REDACTED]@api.example.com/v1" {
			t.Fatalf("apiSourceToDTO(userinfo) = %q, want %q", sanitizedDTO.BaseURL, "https://[REDACTED]@api.example.com/v1")
		}
		for _, tc := range []struct {
			in   string
			want string
		}{
			{"http://127.0.0.1:3425/v1", "http://127.0.0.1:3425/v1"},
			{"https://gateway.example.com/…", "https://gateway.example.com/…"},
			{"https://api.deepseek.com/v1?token=abc#h", "https://api.deepseek.com/v1"},
			{"socks5://user:pass@127.0.0.1:1080/v1", ""},
			{"not a url", ""},
		} {
			got := apiSourceToDTO(desktop.APISource{ID: "src-c", BaseURL: tc.in}, false).BaseURL
			if got != tc.want {
				t.Fatalf("apiSourceToDTO(%q).BaseURL = %q, want %q", tc.in, got, tc.want)
			}
		}
	}

	// 2. source add --url via hidden TTY prompt (prompt strictly on stderr!).
	prevReadPass := readPasswordTTYHook
	readPasswordTTYHook = func(int) ([]byte, error) {
		return []byte("sk-upstream-secret-9999"), nil
	}
	t.Cleanup(func() { readPasswordTTYHook = prevReadPass })

	var out, errOut bytes.Buffer
	if err := Execute(&out, &errOut, []string{"source", "add", "--url", upstream.URL}, WithPaths(paths), WithIsTerminal(func() bool { return true })); err != nil {
		t.Fatalf("source add TTY failed: %v (stderr=%q)", err, errOut.String())
	}
	if !strings.Contains(errOut.String(), "Enter upstream API key") {
		t.Fatalf("hidden TTY prompt not written to stderr: %q", errOut.String())
	}
	if strings.Contains(out.String(), "sk-upstream-secret-9999") {
		t.Fatalf("plaintext upstream key leaked to stdout: %q", out.String())
	}

	// 3. source list & thin plural sources return custom source with masked key; livestream redacts unless --unredacted.
	out.Reset()
	errOut.Reset()
	if err := Execute(&out, &errOut, []string{"sources", "--json"}, WithPaths(paths)); err != nil {
		t.Fatalf("sources --json failed: %v (stderr=%q)", err, errOut.String())
	}
	var listDTO SourceListDTO
	if err := json.Unmarshal(out.Bytes(), &listDTO); err != nil || len(listDTO.Sources) != 1 {
		t.Fatalf("sources DTO = %+v err=%v", listDTO, err)
	}
	srcID := listDTO.Sources[0].ID

	prefs := desktop.DefaultAppPrefs()
	prefs.Livestream = true
	if err := desktop.WriteAppPrefs(paths.Root, prefs); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	errOut.Reset()
	if err := Execute(&out, &errOut, []string{"source", "list", "--json"}, WithPaths(paths)); err != nil {
		t.Fatal(err)
	}
	var redactedDTO SourceListDTO
	if err := json.Unmarshal(out.Bytes(), &redactedDTO); err != nil || !redactedDTO.Redacted || redactedDTO.Sources[0].KeyMask != "••••••••" {
		t.Fatalf("livestream source redaction failed: %+v", redactedDTO)
	}
	out.Reset()
	errOut.Reset()
	if err := Execute(&out, &errOut, []string{"source", "list", "--unredacted", "--json"}, WithPaths(paths)); err != nil {
		t.Fatal(err)
	}
	var unredDTO SourceListDTO
	if err := json.Unmarshal(out.Bytes(), &unredDTO); err != nil || unredDTO.Redacted || unredDTO.Sources[0].KeyMask == "••••••••" {
		t.Fatalf("--unredacted failed: %+v", unredDTO)
	}

	// 4. source show <id> is STRICTLY pure read-only (ZERO upstream HTTP hits!).
	beforeHits := hits.Load()
	out.Reset()
	errOut.Reset()
	if err := Execute(&out, &errOut, []string{"source", "show", srcID, "--json"}, WithPaths(paths)); err != nil {
		t.Fatalf("source show failed: %v (stderr=%q)", err, errOut.String())
	}
	if hits.Load() != beforeHits {
		t.Fatalf("source show probed upstream! before=%d after=%d", beforeHits, hits.Load())
	}
	var showDTO SourceShowDTO
	if err := json.Unmarshal(out.Bytes(), &showDTO); err != nil || showDTO.Source.ID != srcID || len(showDTO.Models) != 2 {
		t.Fatalf("source show DTO = %+v err=%v", showDTO, err)
	}

	// 5. source refresh <id> re-probes upstream.
	out.Reset()
	errOut.Reset()
	if err := Execute(&out, &errOut, []string{"source", "refresh", srcID, "--json"}, WithPaths(paths)); err != nil {
		t.Fatalf("source refresh failed: %v (stderr=%q)", err, errOut.String())
	}
	if hits.Load() <= beforeHits {
		t.Fatalf("source refresh did not probe upstream")
	}

	// 6. source templates reads warm local desktop.ModelsCatalogCache cleanly offline.
	cachePayload := desktop.ModelsCatalogCache{
		FetchedAt:        time.Now().UTC().Format(time.RFC3339),
		TemplatesVersion: 1,
		Providers: map[string]desktop.CatalogProvider{
			"deepseek": {
				ID:   "deepseek",
				Name: "DeepSeek",
				API:  "https://api.deepseek.com/v1",
				NPM:  "@ai-sdk/openai-compatible",
				Models: []desktop.CatalogModel{
					{
						ID:               "deepseek-chat",
						Name:             "DeepSeek Chat",
						InputModalities:  []string{"text"},
						OutputModalities: []string{"text"},
					},
				},
			},
		},
	}
	cacheBytes, err := json.Marshal(cachePayload)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(paths.Root, "models-dev-cache.json"), cacheBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	errOut.Reset()
	if err := Execute(&out, &errOut, []string{"source", "templates", "--search", "deep", "--json"}, WithPaths(paths)); err != nil {
		t.Fatalf("source templates failed: %v (stderr=%q)", err, errOut.String())
	}
	var tplDTO ProviderTemplateListDTO
	if err := json.Unmarshal(out.Bytes(), &tplDTO); err != nil || len(tplDTO.Templates) == 0 || tplDTO.Templates[0].ID != "deepseek" {
		t.Fatalf("source templates DTO = %+v err=%v", tplDTO, err)
	}

	// 7. source rm requires --yes in non-TTY, deletes with -y, preserves config.yaml comments.
	out.Reset()
	errOut.Reset()
	err = Execute(&out, &errOut, []string{"--json", "source", "rm", srcID}, WithPaths(paths), WithIsTerminal(func() bool { return false }))
	if err == nil || ExitCode(err) != 2 {
		t.Fatalf("source rm without --yes expected exit 2: err=%v exit=%d", err, ExitCode(err))
	}
	out.Reset()
	errOut.Reset()
	if err := Execute(&out, &errOut, []string{"source", "rm", srcID, "-y", "--json"}, WithPaths(paths)); err != nil {
		t.Fatalf("source rm -y failed: %v (stderr=%q)", err, errOut.String())
	}
	var delDTO SourceDeleteDTO
	if err := json.Unmarshal(out.Bytes(), &delDTO); err != nil || !delDTO.Deleted || delDTO.ID != srcID {
		t.Fatalf("source rm DTO = %+v err=%v", delDTO, err)
	}
	afterCfg, err := os.ReadFile(paths.Config)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(afterCfg), commentMarker) {
		t.Fatalf("config.yaml comment was lost during source CRUD!")
	}
}

func TestP1bAccountAndLoginCommands(t *testing.T) {
	t.Setenv("AKPROXY_LANG", "en")
	t.Setenv("AKPROXY_PORT", "")
	t.Setenv("AKPROXY_CONFIG_DIR", "")

	paths := setupMigratedProfile(t, 8317, []string{"sk-account-test-key-0001"}, nil)

	// Seed an OAuth codex account, a legacy timestamp Kimi account, and a key-plan opencode-go account.
	codexAuth := `{"type":"codex","email":"alice@example.com","access_token":"tok-1","refresh_token":"ref-1"}`
	if err := os.WriteFile(filepath.Join(paths.Auth, "codex-alice.json"), []byte(codexAuth), 0o600); err != nil {
		t.Fatal(err)
	}
	legacyKimiAuth := `{"type":"kimi","email":"old@kimi.cn","access_token":"tok-k"}`
	if err := os.WriteFile(filepath.Join(paths.Auth, "kimi-1700000000.json"), []byte(legacyKimiAuth), 0o600); err != nil {
		t.Fatal(err)
	}
	sourcesBody := `{
		"version": 2,
		"sources": [{
			"id": "plan-ocg-1",
			"page": "opencode-go",
			"label": "OpenCode Go",
			"apiKey": "sk-ocg-secret-key-9999",
			"baseUrl": "https://opencode.example/v1",
			"protocol": "openai",
			"endpoints": [{"family": "openai", "name": "akproxy-opencode-go-1", "baseUrl": "https://opencode.example/v1", "models": [{"name": "ocg-pro", "alias": "ocg-pro"}]}],
			"updatedAt": "2026-01-01T00:00:00Z"
		}]
	}`
	if err := os.WriteFile(filepath.Join(paths.Root, "sources.json"), []byte(sourcesBody), 0o600); err != nil {
		t.Fatal(err)
	}

	// 1. account list & accounts include OAuth + key-plan with per-op capabilities, and honor livestream redaction.
	prefs := desktop.DefaultAppPrefs()
	prefs.Livestream = true
	if err := desktop.WriteAppPrefs(paths.Root, prefs); err != nil {
		t.Fatal(err)
	}
	var out, errOut bytes.Buffer
	if err := Execute(&out, &errOut, []string{"accounts", "--json"}, WithPaths(paths)); err != nil {
		t.Fatalf("accounts --json failed: %v (stderr=%q)", err, errOut.String())
	}
	var listDTO AccountListDTO
	if err := json.Unmarshal(out.Bytes(), &listDTO); err != nil || !listDTO.Redacted || len(listDTO.Accounts) != 3 {
		t.Fatalf("accounts DTO = %+v err=%v", listDTO, err)
	}
	if strings.Contains(out.String(), "alice@example.com") {
		t.Fatalf("livestream mode leaked email in accounts list:\n%s", out.String())
	}
	byID := map[string]AccountItemDTO{}
	for _, a := range listDTO.Accounts {
		byID[a.ID] = a
	}
	if !byID["codex-alice.json"].Capabilities.CanReauth || byID["codex-alice.json"].Capabilities.CanRefresh {
		t.Fatalf("codex capabilities wrong: %+v", byID["codex-alice.json"].Capabilities)
	}
	if byID["kimi-1700000000.json"].Capabilities.CanReauth {
		t.Fatalf("legacy timestamp kimi should have CanReauth=false: %+v", byID["kimi-1700000000.json"].Capabilities)
	}
	if byID["plan-ocg-1"].Capabilities.CanReauth || !byID["plan-ocg-1"].Capabilities.CanRefresh {
		t.Fatalf("key-plan capabilities wrong: %+v", byID["plan-ocg-1"].Capabilities)
	}

	// 2. account show <id> --unredacted is pure read-only snapshot (zero network).
	out.Reset()
	errOut.Reset()
	if err := Execute(&out, &errOut, []string{"account", "show", "codex-alice.json", "--unredacted", "--json"}, WithPaths(paths)); err != nil {
		t.Fatalf("account show failed: %v (stderr=%q)", err, errOut.String())
	}
	var showDTO AccountShowDTO
	if err := json.Unmarshal(out.Bytes(), &showDTO); err != nil || showDTO.Redacted || showDTO.Account.Label != "alice@example.com" || !showDTO.Account.Capabilities.CanReauth {
		t.Fatalf("account show DTO = %+v err=%v", showDTO, err)
	}

	// 3. login / account login upfront validation: --site, --timeout, secret flags, non-TTY key-plan.
	for _, tc := range []struct {
		args     []string
		wantCode desktop.ErrorCode
	}{
		{[]string{"login", "codex", "--site", "kimi"}, ErrCodeCLIUsage},
		{[]string{"login", "kimi", "--site", "invalid-site"}, ErrCodeCLIUsage},
		{[]string{"login", "opencode-go", "--site", "kimi"}, ErrCodeCLIUsage},
		{[]string{"login", "codex", "--timeout", "0s"}, ErrCodeCLIUsage},
		{[]string{"login", "codex", "--timeout", "-5s"}, ErrCodeCLIUsage},
		{[]string{"login", "codex", "--api-key-stdin"}, ErrCodeCLIUsage},
		{[]string{"login", "opencode-go", "--api-key-stdin", "--api-key-env", "FOO"}, ErrCodeCLIUsage},
		{[]string{"login", "opencode-go"}, ErrCodeCLINonInteractive},
		{[]string{"account", "login", "unknown-svc"}, ErrCodeCLIUsage},
	} {
		out.Reset()
		errOut.Reset()
		err := Execute(&out, &errOut, append([]string{"--json", "--lang", "en"}, tc.args...), WithPaths(paths), WithIsTerminal(func() bool { return false }))
		if err == nil || ExitCode(err) != 2 || out.Len() != 0 {
			t.Fatalf("%v expected exit 2: err=%v exit=%d out=%q stderr=%q", tc.args, err, ExitCode(err), out.String(), errOut.String())
		}
		var env errorEnvelope
		if uErr := json.Unmarshal(errOut.Bytes(), &env); uErr != nil || env.Error.Code != string(tc.wantCode) || env.Error.Outcome != OutcomeUnchanged {
			t.Fatalf("%v envelope = %+v want %s raw=%q", tc.args, env, tc.wantCode, errOut.String())
		}
		if containsHan(env.Error.Message + env.Error.Hint) {
			t.Fatalf("%v leaked Chinese under --lang en: %+v", tc.args, env.Error)
		}
	}

	// 3b. Device-code services reject --json upfront (login + reauth) to preserve --json stream purity.
	if err := os.WriteFile(filepath.Join(paths.Auth, "copilot-dev.json"), []byte(`{"type":"copilot","login":"devuser","access_token":"tok-c"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, devArgs := range [][]string{
		{"login", "copilot"},
		{"login", "meta"},
		{"account", "reauth", "copilot-dev.json"},
	} {
		out.Reset()
		errOut.Reset()
		err := Execute(&out, &errOut, append([]string{"--json", "--lang", "en"}, devArgs...), WithPaths(paths), WithIsTerminal(func() bool { return true }))
		if err == nil || ExitCode(err) != 2 || out.Len() != 0 {
			t.Fatalf("%v --json expected exit 2 CLI_NON_INTERACTIVE: err=%v exit=%d out=%q stderr=%q", devArgs, err, ExitCode(err), out.String(), errOut.String())
		}
		var env errorEnvelope
		if uErr := json.Unmarshal(errOut.Bytes(), &env); uErr != nil || env.Error.Code != string(ErrCodeCLINonInteractive) || env.Error.Outcome != OutcomeUnchanged {
			t.Fatalf("%v --json envelope = %+v raw=%q", devArgs, env, errOut.String())
		}
		if containsHan(env.Error.Message+env.Error.Hint) || !strings.Contains(env.Error.Hint, "--json") {
			t.Fatalf("%v --json English message/hint wrong: %+v", devArgs, env.Error)
		}
	}
	_ = os.Remove(filepath.Join(paths.Auth, "copilot-dev.json"))

	// 4. Device code printing strips ANSI/OSC escapes and writes strictly to stderr (and stays silent under --json).
	var devOut, devErr bytes.Buffer
	printDeviceLoginCode(&cliContext{stdout: &devOut, stderr: &devErr}, LangEN, desktop.DeviceLoginCode{
		URL:  "https://example.com/device\x1b]52;c;evil\x07",
		Code: "ABCD-\x1b[31m1234\x1b[0m",
	})
	if devOut.Len() != 0 || strings.Contains(devErr.String(), "\x1b") || !strings.Contains(devErr.String(), "ABCD-1234") {
		t.Fatalf("device code output not sanitized to stderr: out=%q err=%q", devOut.String(), devErr.String())
	}
	devOut.Reset()
	devErr.Reset()
	printDeviceLoginCode(&cliContext{stdout: &devOut, stderr: &devErr, flags: &rootFlags{jsonOut: true}}, LangEN, desktop.DeviceLoginCode{
		URL:  "https://example.com/device",
		Code: "ABCD-1234",
	})
	if devOut.Len() != 0 || devErr.Len() != 0 {
		t.Fatalf("printDeviceLoginCode must stay silent under --json: out=%q err=%q", devOut.String(), devErr.String())
	}

	// 5. account reauth rejects legacy timestamp Kimi file upfront (ACCOUNT_MISMATCH, unchanged, clean English).
	out.Reset()
	errOut.Reset()
	err := Execute(&out, &errOut, []string{"--json", "--lang", "en", "account", "reauth", "kimi-1700000000.json"}, WithPaths(paths))
	if err == nil || ExitCode(err) != 1 || out.Len() != 0 {
		t.Fatalf("legacy kimi reauth expected exit 1: err=%v exit=%d out=%q stderr=%q", err, ExitCode(err), out.String(), errOut.String())
	}
	var env errorEnvelope
	if uErr := json.Unmarshal(errOut.Bytes(), &env); uErr != nil || env.Error.Code != string(desktop.ErrCodeAccountMismatch) || env.Error.Outcome != OutcomeUnchanged {
		t.Fatalf("legacy kimi reauth envelope = %+v raw=%q", env, errOut.String())
	}
	if containsHan(env.Error.Message+env.Error.Hint) || !strings.Contains(env.Error.Hint, "login kimi") {
		t.Fatalf("legacy kimi reauth English message/hint wrong: %+v", env.Error)
	}

	// 6. account refresh on OAuth account returns UNSUPPORTED_PROVIDER (unchanged).
	out.Reset()
	errOut.Reset()
	err = Execute(&out, &errOut, []string{"--json", "--lang", "en", "account", "refresh", "codex-alice.json"}, WithPaths(paths))
	if err == nil || ExitCode(err) != 1 {
		t.Fatalf("refresh oauth account expected exit 1: err=%v exit=%d", err, ExitCode(err))
	}
	env = errorEnvelope{}
	if uErr := json.Unmarshal(errOut.Bytes(), &env); uErr != nil || env.Error.Code != string(desktop.ErrCodeUnsupportedProvider) || env.Error.Outcome != OutcomeUnchanged {
		t.Fatalf("refresh oauth envelope = %+v raw=%q", env, errOut.String())
	}

	// 7. account rm enforces --yes gate and deletes both OAuth and key-plan records cleanly.
	out.Reset()
	errOut.Reset()
	err = Execute(&out, &errOut, []string{"--json", "account", "rm", "codex-alice.json"}, WithPaths(paths), WithIsTerminal(func() bool { return false }))
	if err == nil || ExitCode(err) != 2 {
		t.Fatalf("account rm without --yes expected exit 2: err=%v exit=%d", err, ExitCode(err))
	}
	for _, id := range []string{"codex-alice.json", "plan-ocg-1"} {
		out.Reset()
		errOut.Reset()
		if err := Execute(&out, &errOut, []string{"account", "rm", id, "-y", "--json"}, WithPaths(paths)); err != nil {
			t.Fatalf("account rm %s -y failed: %v (stderr=%q)", id, err, errOut.String())
		}
		var rmDTO AccountMutationDTO
		if err := json.Unmarshal(out.Bytes(), &rmDTO); err != nil || rmDTO.Action != "rm" || rmDTO.Account.ID != id {
			t.Fatalf("account rm DTO = %+v err=%v", rmDTO, err)
		}
	}
}

func TestP1bOfflineWriteGateAndMigrationRequired(t *testing.T) {
	t.Setenv("AKPROXY_LANG", "en")
	t.Setenv("AKPROXY_PORT", "")
	t.Setenv("AKPROXY_CONFIG_DIR", "")

	// 1. Legacy pre-lock profile (no profile.json -> ownershipProtocol=0) blocks ALL offline writes with CLI_MIGRATION_REQUIRED (exit 2, unchanged, zero .akproxy.lock created!)
	//    and reports canMutateOffline=false in `status --json`.
	legacyPaths := setupIsolatedProfile(t, 8317, []string{"sk-legacy-key-00000001"}, nil)
	lockFile := desktop.ProfileLockPath(legacyPaths.Root)
	var legacyStOut, legacyStErr bytes.Buffer
	if err := Execute(&legacyStOut, &legacyStErr, []string{"status", "--json"}, WithPaths(legacyPaths)); err != nil {
		t.Fatalf("legacy status --json failed: %v", err)
	}
	var legacyStatus StatusDTO
	if err := json.Unmarshal(legacyStOut.Bytes(), &legacyStatus); err != nil || legacyStatus.Capabilities.CanMutateOffline {
		t.Fatalf("legacy profile status expected canMutateOffline=false, got %+v err=%v", legacyStatus.Capabilities, err)
	}

	for _, args := range [][]string{
		{"setting", "set", "service.debug=on"},
		{"setting", "reset", "service.debug"},
		{"key", "add", "--label", "new"},
		{"source", "rm", "missing-id", "-y"},
		{"account", "rm", "missing-id", "-y"},
	} {
		var out, errOut bytes.Buffer
		err := Execute(&out, &errOut, append([]string{"--json", "--lang", "en"}, args...), WithPaths(legacyPaths))
		if err == nil || ExitCode(err) != 2 || out.Len() != 0 {
			t.Fatalf("legacy %v expected exit 2: err=%v exit=%d out=%q stderr=%q", args, err, ExitCode(err), out.String(), errOut.String())
		}
		var env errorEnvelope
		if uErr := json.Unmarshal(errOut.Bytes(), &env); uErr != nil || env.Error.Code != string(ErrCodeCLIMigrationRequired) || env.Error.Outcome != OutcomeUnchanged {
			t.Fatalf("legacy %v envelope = %+v raw=%q", args, env, errOut.String())
		}
		if !strings.Contains(env.Error.Hint, "init --migrate-lock") {
			t.Fatalf("legacy %v missing migrate-lock hint: %+v", args, env.Error)
		}
		if _, statErr := os.Stat(lockFile); !os.IsNotExist(statErr) {
			t.Fatalf("legacy %v created .akproxy.lock!", args)
		}
	}

	// 2. Uninitialized custom --config-dir blocks offline writes with CONFIG_NOT_INITIALIZED (exit 2, unchanged, zero files!).
	uninitCustom := t.TempDir()
	var out, errOut bytes.Buffer
	err := Execute(&out, &errOut, []string{"--config-dir", uninitCustom, "--json", "setting", "set", "service.debug=on"})
	if err == nil || ExitCode(err) != 2 || out.Len() != 0 {
		t.Fatalf("uninit custom dir expected exit 2: err=%v exit=%d out=%q", err, ExitCode(err), out.String())
	}
	var env errorEnvelope
	if uErr := json.Unmarshal(errOut.Bytes(), &env); uErr != nil || env.Error.Code != string(ErrCodeConfigNotInitialized) || env.Error.Outcome != OutcomeUnchanged {
		t.Fatalf("uninit custom envelope = %+v raw=%q", env, errOut.String())
	}
	if entries, err := os.ReadDir(uninitCustom); err != nil || len(entries) != 0 {
		t.Fatalf("uninit custom dir was mutated: %v", entries)
	}

	// 3. Uninitialized default root (WithPaths -> allowDefaultAutoInit=true):
	//    invalid args create ZERO files; valid write auto-initializes.
	defaultRoot := t.TempDir()
	defaultPaths := desktop.ResolveDir(defaultRoot)
	out.Reset()
	errOut.Reset()
	err = Execute(&out, &errOut, []string{"--json", "setting", "set", "service.port=99999"}, WithPaths(defaultPaths))
	if err == nil || ExitCode(err) != 2 {
		t.Fatalf("invalid default write expected exit 2: err=%v exit=%d", err, ExitCode(err))
	}
	if entries, err := os.ReadDir(defaultRoot); err != nil || len(entries) != 0 {
		t.Fatalf("invalid write on uninit default dir created files: %v", entries)
	}
	out.Reset()
	errOut.Reset()
	if err := Execute(&out, &errOut, []string{"setting", "set", "app.language=en", "--json"}, WithPaths(defaultPaths)); err != nil {
		t.Fatalf("valid write on uninit default dir should auto-init: %v (stderr=%q)", err, errOut.String())
	}
	if ok, err := desktop.IsProfileInitialized(defaultPaths); err != nil || !ok {
		t.Fatalf("default profile was not auto-initialized: ok=%v err=%v", ok, err)
	}
	// Migrated/initialized offline profile reports canMutateOffline=true in `status --json`.
	out.Reset()
	errOut.Reset()
	if err := Execute(&out, &errOut, []string{"status", "--json"}, WithPaths(defaultPaths)); err != nil {
		t.Fatalf("migrated status --json failed: %v", err)
	}
	var migratedStatus StatusDTO
	if err := json.Unmarshal(out.Bytes(), &migratedStatus); err != nil || !migratedStatus.Capabilities.CanMutateOffline {
		t.Fatalf("migrated profile status expected canMutateOffline=true, got %+v err=%v", migratedStatus.Capabilities, err)
	}

	// 4. Held lock without live control plane -> CLI_DAEMON_CONFLICT (exit 1, unchanged).
	heldLock, err := desktop.AcquireProfileLock(defaultPaths.Root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = heldLock.Release() })
	out.Reset()
	errOut.Reset()
	err = Execute(&out, &errOut, []string{"--json", "setting", "set", "service.debug=on"}, WithPaths(defaultPaths))
	if err == nil || ExitCode(err) != 1 || out.Len() != 0 {
		t.Fatalf("locked write expected exit 1: err=%v exit=%d out=%q stderr=%q", err, ExitCode(err), out.String(), errOut.String())
	}
	env = errorEnvelope{}
	if uErr := json.Unmarshal(errOut.Bytes(), &env); uErr != nil || env.Error.Code != string(ErrCodeCLIDaemonConflict) || env.Error.Outcome != OutcomeUnchanged {
		t.Fatalf("locked write envelope = %+v raw=%q", env, errOut.String())
	}
	_ = heldLock.Release()
}

func TestP1bLiveTier1IPCCRUDRoundTrip(t *testing.T) {
	t.Setenv("AKPROXY_LANG", "en")
	t.Setenv("AKPROXY_PORT", "")
	t.Setenv("AKPROXY_CONFIG_DIR", "")
	// Poison env proxies to confirm Tier 1 IPC CRUD bypasses proxies.
	t.Setenv("HTTP_PROXY", "http://127.0.0.1:1")
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:1")

	port := pickFreePort(t)
	shortIPCKey := "short-key-12"
	paths := setupMigratedProfile(t, port, []string{shortIPCKey, "sk-ipc-primary-key-0001"}, nil)
	if err := os.WriteFile(filepath.Join(paths.Auth, "codex-live.json"), []byte(`{"type":"codex","email":"live@example.com","access_token":"tok"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	rt, err := desktop.NewRuntimeWithOptions(desktop.RuntimeOptions{
		Paths:              paths,
		SkipEnsure:         true,
		DisableAgentDetect: true,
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
		t.Fatal(err)
	}
	if err := desktop.WriteRuntimeDiscovery(paths, disc); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		closeCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = ctrlSrv.Close(closeCtx)
		cancel()
		_ = desktop.RemoveRuntimeDiscoveryIfMine(paths, disc)
	})

	// 1. Live Tier 1 Settings CRUD
	var out, errOut bytes.Buffer
	if err := Execute(&out, &errOut, []string{"setting", "list", "--json"}, WithPaths(paths)); err != nil {
		t.Fatalf("live setting list failed: %v (stderr=%q)", err, errOut.String())
	}
	var setList SettingsListDTO
	if err := json.Unmarshal(out.Bytes(), &setList); err != nil || setList.BackendMode != BackendModeLocalIPC || len(setList.Settings) != 9 {
		t.Fatalf("live setting list DTO = %+v err=%v", setList, err)
	}

	out.Reset()
	errOut.Reset()
	if err := Execute(&out, &errOut, []string{"setting", "set", "service.debug=on", "app.language=en", "--json"}, WithPaths(paths)); err != nil {
		t.Fatalf("live setting set failed: %v (stderr=%q)", err, errOut.String())
	}
	var setApply SettingsApplyDTO
	if err := json.Unmarshal(out.Bytes(), &setApply); err != nil || setApply.BackendMode != BackendModeLocalIPC || setApply.Outcome != OutcomeApplied {
		t.Fatalf("live setting apply DTO = %+v err=%v", setApply, err)
	}

	// Unknown key over live IPC still maps cleanly to CLI_USAGE_ERROR (exit 2) + suggestion!
	out.Reset()
	errOut.Reset()
	err = Execute(&out, &errOut, []string{"--json", "setting", "get", "service.prt"}, WithPaths(paths))
	if err == nil || ExitCode(err) != 2 {
		t.Fatalf("live unknown setting key expected exit 2: err=%v exit=%d stderr=%q", err, ExitCode(err), errOut.String())
	}
	var env errorEnvelope
	if uErr := json.Unmarshal(errOut.Bytes(), &env); uErr != nil || env.Error.Code != string(ErrCodeCLIUsage) || !strings.Contains(env.Error.Hint, "service.port") {
		t.Fatalf("live unknown setting envelope = %+v raw=%q", env, errOut.String())
	}

	// 2. Live Tier 1 Client Key CRUD (add -> list masked -> label -> rotate -> numeric reject -> rm)
	out.Reset()
	errOut.Reset()
	if err := Execute(&out, &errOut, []string{"key", "add", "--label", "ipc-key", "--json"}, WithPaths(paths)); err != nil {
		t.Fatalf("live key add failed: %v (stderr=%q)", err, errOut.String())
	}
	var keyAdd ClientKeyMutationDTO
	if err := json.Unmarshal(out.Bytes(), &keyAdd); err != nil || keyAdd.BackendMode != BackendModeLocalIPC || !strings.HasPrefix(keyAdd.Key.APIKey, "sk-") {
		t.Fatalf("live key add DTO = %+v err=%v", keyAdd, err)
	}

	out.Reset()
	errOut.Reset()
	if err := Execute(&out, &errOut, []string{"keys", "--json"}, WithPaths(paths)); err != nil {
		t.Fatalf("live keys list failed: %v", err)
	}
	if strings.Contains(out.String(), keyAdd.Key.APIKey) || strings.Contains(out.String(), shortIPCKey) {
		t.Fatalf("live keys list leaked plaintext key!")
	}
	var liveKeysDTO ClientKeyListDTO
	if err := json.Unmarshal(out.Bytes(), &liveKeysDTO); err != nil || len(liveKeysDTO.Keys) < 2 || liveKeysDTO.Keys[0].KeyMask != "••••••••" {
		t.Fatalf("live IPC <16-rune key must be opaquely masked as ••••••••, got %+v err=%v", liveKeysDTO, err)
	}

	out.Reset()
	errOut.Reset()
	err = Execute(&out, &errOut, []string{"--json", "key", "rm", "1", "-y"}, WithPaths(paths))
	if err == nil || ExitCode(err) != 2 {
		t.Fatalf("live numeric index rm expected exit 2: err=%v exit=%d stderr=%q", err, ExitCode(err), errOut.String())
	}

	out.Reset()
	errOut.Reset()
	if err := Execute(&out, &errOut, []string{"key", "rotate", "ipc-key", "-y", "--json"}, WithPaths(paths)); err != nil {
		t.Fatalf("live key rotate failed: %v (stderr=%q)", err, errOut.String())
	}
	out.Reset()
	errOut.Reset()
	if err := Execute(&out, &errOut, []string{"key", "rm", "ipc-key", "-y", "--json"}, WithPaths(paths)); err != nil {
		t.Fatalf("live key rm failed: %v (stderr=%q)", err, errOut.String())
	}

	// 3. Live Tier 1 Source CRUD (add -> list -> show -> refresh -> rm)
	upstream := startMockOpenAIUpstream(t, []string{"live-model-1"}, nil)
	out.Reset()
	errOut.Reset()
	if err := Execute(&out, &errOut, []string{"source", "add", "--url", upstream.URL, "--api-key-stdin", "--json"}, WithPaths(paths), WithStdin(strings.NewReader("sk-live-upstream-key-123\n"))); err != nil {
		t.Fatalf("live source add failed: %v (stderr=%q)", err, errOut.String())
	}
	var srcAdd SourceMutationDTO
	if err := json.Unmarshal(out.Bytes(), &srcAdd); err != nil || srcAdd.BackendMode != BackendModeLocalIPC || srcAdd.Source.ID == "" {
		t.Fatalf("live source add DTO = %+v err=%v", srcAdd, err)
	}
	if !strings.HasPrefix(srcAdd.Source.BaseURL, upstream.URL) {
		t.Fatalf("live source add BaseURL = %q, want prefix %q", srcAdd.Source.BaseURL, upstream.URL)
	}
	out.Reset()
	errOut.Reset()
	if err := Execute(&out, &errOut, []string{"source", "show", srcAdd.Source.ID, "--json"}, WithPaths(paths)); err != nil {
		t.Fatalf("live source show failed: %v (stderr=%q)", err, errOut.String())
	}
	out.Reset()
	errOut.Reset()
	if err := Execute(&out, &errOut, []string{"source", "rm", srcAdd.Source.ID, "-y", "--json"}, WithPaths(paths)); err != nil {
		t.Fatalf("live source rm failed: %v (stderr=%q)", err, errOut.String())
	}

	// 4. Live Tier 1 Account list / show / rm
	out.Reset()
	errOut.Reset()
	if err := Execute(&out, &errOut, []string{"accounts", "--json"}, WithPaths(paths)); err != nil {
		t.Fatalf("live accounts list failed: %v (stderr=%q)", err, errOut.String())
	}
	var acctList AccountListDTO
	if err := json.Unmarshal(out.Bytes(), &acctList); err != nil || acctList.BackendMode != BackendModeLocalIPC || len(acctList.Accounts) != 1 {
		t.Fatalf("live accounts DTO = %+v err=%v", acctList, err)
	}
	out.Reset()
	errOut.Reset()
	if err := Execute(&out, &errOut, []string{"account", "rm", "codex-live.json", "-y", "--json"}, WithPaths(paths)); err != nil {
		t.Fatalf("live account rm failed: %v (stderr=%q)", err, errOut.String())
	}
}
