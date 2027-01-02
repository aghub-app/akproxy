package cli

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadModelID(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "cli.json")
	if _, err := ReadModelID(path); !errors.Is(err, errNoModel) {
		t.Fatalf("missing file: %v", err)
	}
	if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadModelID(path); !errors.Is(err, errNoModel) {
		t.Fatal("broken json should return errNoModel")
	}
	if err := os.WriteFile(path, []byte(`{"model":{"id":" claude-sonnet "}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	id, err := ReadModelID(path)
	if err != nil || id != "claude-sonnet" {
		t.Fatalf("id = %q %v", id, err)
	}
}

func TestDefaultModelFor(t *testing.T) {
	models := []string{"claude-haiku-4-5", "claude-opus-4-6", "claude-sonnet-4-6", "deepseek-v4-pro", "gpt-5.4-codex"}
	if got := defaultModelFor("claude", "", models); got != "claude-sonnet-4-6" {
		t.Fatalf("claude default = %q", got)
	}
	if got := defaultModelFor("codex", "", models); got != "gpt-5.4-codex" {
		t.Fatalf("codex default = %q", got)
	}
	if got := defaultModelFor("opencode", "", models); got != "claude-haiku-4-5" {
		t.Fatalf("opencode default = %q", got)
	}
	if got := defaultModelFor("claude", "deepseek-v4-pro", models); got != "deepseek-v4-pro" {
		t.Fatalf("saved model should win: %q", got)
	}
	if got := defaultModelFor("claude", "removed-model", models); got != "claude-sonnet-4-6" {
		t.Fatalf("stale saved model should fall back: %q", got)
	}
	if got := strings.Join(prioritizeModel([]string{"a", "b", "c"}, "b"), ","); got != "b,a,c" {
		t.Fatalf("prioritizeModel = %q", got)
	}
	if got := strings.Join(prioritizeModel([]string{"a", "b"}, ""), ","); got != "a,b" {
		t.Fatalf("prioritizeModel empty = %q", got)
	}
}

func TestBuildLaunch(t *testing.T) {
	allModels := []string{"claude-haiku-4-5", "claude-opus-4-6", "claude-sonnet-4-6", "deepseek-v4-pro", "gpt space"}

	// Claude: injects --settings with modelPicker.options and replaceBuiltInOptions=true
	claude, err := BuildLaunch("claude", "http://127.0.0.1:8317/", "sk-test", "claude-sonnet-4-6", allModels, []string{"--resume"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(claude.Dir) })
	if claude.Dir == "" {
		t.Fatal("claude should create a temp dir for settings")
	}
	settingsPath := filepath.Join(claude.Dir, "settings.json")
	if strings.Join(claude.Argv, " ") != "claude --settings "+settingsPath+" --model claude-sonnet-4-6 --resume" {
		t.Fatalf("claude argv = %#v", claude.Argv)
	}
	if claude.Env["ANTHROPIC_BASE_URL"] != "http://127.0.0.1:8317" ||
		claude.Env["ANTHROPIC_AUTH_TOKEN"] != "sk-test" ||
		claude.Env["ANTHROPIC_MODEL"] != "claude-sonnet-4-6" ||
		claude.Env["ANTHROPIC_DEFAULT_OPUS_MODEL"] != "claude-opus-4-6" ||
		claude.Env["ANTHROPIC_DEFAULT_SONNET_MODEL"] != "claude-sonnet-4-6" ||
		claude.Env["ANTHROPIC_DEFAULT_HAIKU_MODEL"] != "claude-haiku-4-5" {
		t.Fatalf("claude env = %#v", claude.Env)
	}
	if len(claude.Clear) != 1 || claude.Clear[0] != "ANTHROPIC_API_KEY" {
		t.Fatalf("claude clear = %#v", claude.Clear)
	}
	settingsBytes, err := os.ReadFile(settingsPath)
	if err != nil {
		t.Fatal(err)
	}
	var claudeDoc struct {
		Env         map[string]string `json:"env"`
		ModelPicker struct {
			ReplaceBuiltInOptions bool `json:"replaceBuiltInOptions"`
			Options               []struct {
				Model string `json:"model"`
				Label string `json:"label"`
			} `json:"options"`
		} `json:"modelPicker"`
	}
	if err := json.Unmarshal(settingsBytes, &claudeDoc); err != nil {
		t.Fatal(err)
	}
	if !claudeDoc.ModelPicker.ReplaceBuiltInOptions || len(claudeDoc.ModelPicker.Options) != len(allModels) {
		t.Fatalf("claude modelPicker = %#v", claudeDoc.ModelPicker)
	}
	if claudeDoc.Env["ANTHROPIC_BASE_URL"] != "http://127.0.0.1:8317" || claudeDoc.Env["ANTHROPIC_AUTH_TOKEN"] != "sk-test" {
		t.Fatalf("claude settings env = %#v", claudeDoc.Env)
	}

	// Claude with explicit --model in user args does not duplicate --model
	claudeExplicit, err := BuildLaunch("claude", "http://127.0.0.1:8317", "sk-test", "claude-sonnet-4-6", allModels, []string{"--model", "deepseek-v4-pro"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(claudeExplicit.Dir) })
	if strings.Count(strings.Join(claudeExplicit.Argv, " "), "--model") != 1 {
		t.Fatalf("explicit --model should not be duplicated: %#v", claudeExplicit.Argv)
	}

	// Codex: injects -c model_catalog_json=... with full model list
	codex, err := BuildLaunch("codex", "http://127.0.0.1:8317", "sk-test", "gpt space", allModels, []string{"exec", "hi"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(codex.Dir) })
	joined := strings.Join(codex.Argv, " ")
	if !strings.HasPrefix(joined, "codex -c ") || !strings.HasSuffix(joined, "exec hi") {
		t.Fatalf("codex argv = %s", joined)
	}
	if !strings.Contains(joined, "base_url=http://127.0.0.1:8317/v1") || !strings.Contains(joined, `model="gpt space"`) || !strings.Contains(joined, "model_catalog_json=") {
		t.Fatalf("codex config = %s", joined)
	}
	if strings.Contains(joined, "sk-test") || codex.Env[CodexKeyEnv] != "sk-test" {
		t.Fatalf("key leaked into argv or missing from env: %s %#v", joined, codex.Env)
	}
	catalogBytes, err := os.ReadFile(filepath.Join(codex.Dir, "catalog.json"))
	if err != nil {
		t.Fatal(err)
	}
	var codexCatalog struct {
		Models []struct {
			Slug       string `json:"slug"`
			Visibility string `json:"visibility"`
			Priority   int    `json:"priority"`
			ShellType  string `json:"shell_type"`
		} `json:"models"`
	}
	if err := json.Unmarshal(catalogBytes, &codexCatalog); err != nil {
		t.Fatal(err)
	}
	if len(codexCatalog.Models) != len(allModels) || codexCatalog.Models[0].Visibility != "list" || codexCatalog.Models[0].ShellType != "shell_command" {
		t.Fatalf("codex catalog = %#v", codexCatalog)
	}

	// OpenCode: injects all models into OPENCODE_CONFIG_CONTENT
	opencode, err := BuildLaunch("opencode", "http://127.0.0.1:8317", "sk-test", "claude-sonnet-4-6", allModels, []string{"--port", "1"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(opencode.Argv, " ") != "opencode --port 1" {
		t.Fatalf("opencode argv = %#v", opencode.Argv)
	}
	var ocDoc struct {
		Model    string `json:"model"`
		Provider struct {
			Akproxy struct {
				Options map[string]string         `json:"options"`
				Models  map[string]map[string]any `json:"models"`
			} `json:"akproxy"`
		} `json:"provider"`
	}
	if err := json.Unmarshal([]byte(opencode.Env["OPENCODE_CONFIG_CONTENT"]), &ocDoc); err != nil {
		t.Fatal(err)
	}
	if ocDoc.Model != "akproxy/claude-sonnet-4-6" || ocDoc.Provider.Akproxy.Options["baseURL"] != "http://127.0.0.1:8317/v1" || len(ocDoc.Provider.Akproxy.Models) != len(allModels) {
		t.Fatalf("opencode config = %#v", ocDoc)
	}

	// Pi: writes all models to models.json and inherits user ~/.pi/agent without mutating it
	fakePiHome := t.TempDir()
	if err := os.MkdirAll(filepath.Join(fakePiHome, "extensions"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fakePiHome, "extensions", "demo.js"), []byte("// hi"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fakePiHome, "settings.json"), []byte(`{"theme":"dark","defaultProvider":"old"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	prevPiUserDir := piUserDir
	piUserDir = func() string { return fakePiHome }
	t.Cleanup(func() { piUserDir = prevPiUserDir })

	pi, err := BuildLaunch("pi", "http://127.0.0.1:8317", "sk-test", "claude-sonnet-4-6", allModels, nil)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(pi.Argv, " ") != "pi" || pi.Env["PI_CODING_AGENT_DIR"] == "" || pi.Env[CodexKeyEnv] != "sk-test" {
		t.Fatalf("pi = %#v", pi)
	}
	piModelsBytes, err := os.ReadFile(filepath.Join(pi.Dir, "models.json"))
	if err != nil {
		t.Fatal(err)
	}
	var piModelsDoc struct {
		Providers struct {
			Akproxy struct {
				BaseURL string              `json:"baseUrl"`
				APIKey  string              `json:"apiKey"`
				Models  []map[string]string `json:"models"`
			} `json:"akproxy"`
		} `json:"providers"`
	}
	if err := json.Unmarshal(piModelsBytes, &piModelsDoc); err != nil {
		t.Fatal(err)
	}
	if piModelsDoc.Providers.Akproxy.BaseURL != "http://127.0.0.1:8317/v1" ||
		piModelsDoc.Providers.Akproxy.APIKey != "$"+CodexKeyEnv ||
		len(piModelsDoc.Providers.Akproxy.Models) != len(allModels) {
		t.Fatalf("pi models = %#v", piModelsDoc)
	}
	piSettingsBytes, err := os.ReadFile(filepath.Join(pi.Dir, "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	var piSettings map[string]any
	if err := json.Unmarshal(piSettingsBytes, &piSettings); err != nil {
		t.Fatal(err)
	}
	if piSettings["theme"] != "dark" || piSettings["defaultProvider"] != "akproxy" || piSettings["defaultModel"] != "claude-sonnet-4-6" {
		t.Fatalf("pi settings = %#v", piSettings)
	}
	if _, err := os.Stat(filepath.Join(pi.Dir, "extensions", "demo.js")); err != nil {
		t.Fatalf("pi should inherit user extensions: %v", err)
	}
	// Cleaning up temp dir must NOT delete user's real ~/.pi/agent files
	if err := os.RemoveAll(pi.Dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(fakePiHome, "extensions", "demo.js")); err != nil {
		t.Fatalf("cleanup must preserve user extensions: %v", err)
	}
	origSettings, _ := os.ReadFile(filepath.Join(fakePiHome, "settings.json"))
	if !strings.Contains(string(origSettings), `"defaultProvider":"old"`) {
		t.Fatalf("user settings.json was mutated: %s", origSettings)
	}

	if _, err := BuildLaunch("claude", "http://127.0.0.1:8317", "", "m", allModels, nil); err == nil {
		t.Fatal("missing key should fail")
	}
	if _, err := BuildLaunch("claude", "http://127.0.0.1:8317", "sk-test", "", nil, nil); err == nil {
		t.Fatal("empty models should fail")
	}
}
