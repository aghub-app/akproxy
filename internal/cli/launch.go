package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// CodexKeyEnv is the environment variable Codex and Pi read for this launch.
// The key stays out of the process arguments.
const CodexKeyEnv = "AKPROXY_CLI_KEY"

const codexBaseInstructions = "You are a coding agent running in the Codex CLI. Help the user with software engineering tasks concisely and accurately."

var piUserDir = defaultPiUserDir

// Launch is the process that would be started for one CLI.
type Launch struct {
	Argv  []string
	Env   map[string]string
	Clear []string
	Dir   string
}

// BuildLaunch assembles the process for one CLI with the full live model catalog.
// baseURL is the proxy origin, without a path.
func BuildLaunch(name, baseURL, apiKey, model string, models, extra []string) (Launch, error) {
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	apiKey = strings.TrimSpace(apiKey)
	model = strings.TrimSpace(model)
	catalog := normalizeModels(models, model)
	if baseURL == "" || apiKey == "" || len(catalog) == 0 {
		return Launch{}, fmt.Errorf("启动环境不完整")
	}
	if model == "" || !slices.Contains(catalog, model) {
		model = defaultModelFor(name, model, catalog)
	}
	extra = append([]string(nil), extra...)
	switch name {
	case "claude":
		env := claudeEnv(baseURL, apiKey, model, catalog)
		dir, settingsPath, err := writeClaudeSettings(catalog, env)
		if err != nil {
			return Launch{}, err
		}
		argv := []string{"claude", "--settings", settingsPath}
		if !hasModelFlag(extra, "--model") {
			argv = append(argv, "--model", model)
		}
		return Launch{
			Argv:  append(argv, extra...),
			Env:   env,
			Clear: []string{"ANTHROPIC_API_KEY"},
			Dir:   dir,
		}, nil
	case "codex":
		dir, catalogPath, err := writeCodexCatalog(catalog)
		if err != nil {
			return Launch{}, err
		}
		argv := []string{
			"codex",
			"-c", "model_provider=akproxy",
			"-c", configValue("model_providers.akproxy.name", "akproxy"),
			"-c", configValue("model_providers.akproxy.base_url", baseURL+"/v1"),
			"-c", configValue("model_providers.akproxy.env_key", CodexKeyEnv),
			"-c", configValue("model_providers.akproxy.wire_api", "responses"),
			"-c", quotedConfigValue("model_catalog_json", catalogPath),
		}
		if !hasModelFlag(extra, "-m", "--model") {
			argv = append(argv, "-c", configValue("model", model))
		}
		return Launch{
			Argv: append(argv, extra...),
			Env:  map[string]string{CodexKeyEnv: apiKey},
			Dir:  dir,
		}, nil
	case "opencode":
		content, err := openCodeConfig(baseURL+"/v1", apiKey, model, catalog)
		if err != nil {
			return Launch{}, err
		}
		return Launch{
			Argv: append([]string{"opencode"}, extra...),
			Env:  map[string]string{"OPENCODE_CONFIG_CONTENT": content},
		}, nil
	case "pi":
		dir, err := writePiConfig(baseURL+"/v1", model, catalog)
		if err != nil {
			return Launch{}, err
		}
		return Launch{
			Argv: append([]string{"pi"}, extra...),
			Env: map[string]string{
				CodexKeyEnv:           apiKey,
				"PI_CODING_AGENT_DIR": dir,
			},
			Dir: dir,
		}, nil
	default:
		return Launch{}, fmt.Errorf("未知命令 %q", name)
	}
}

func normalizeModels(models []string, fallback string) []string {
	out := make([]string, 0, len(models)+1)
	seen := make(map[string]bool, len(models)+1)
	for _, raw := range models {
		id := strings.TrimSpace(raw)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	if fallback != "" && !seen[fallback] {
		out = append(out, fallback)
	}
	return out
}

func defaultModelFor(name, saved string, models []string) string {
	if len(models) == 0 {
		return ""
	}
	saved = strings.TrimSpace(saved)
	if saved != "" && slices.Contains(models, saved) {
		return saved
	}
	switch name {
	case "claude":
		if m := firstMatching(models, "claude", "sonnet"); m != "" {
			return m
		}
		if m := firstMatching(models, "claude", "opus"); m != "" {
			return m
		}
		if m := firstMatching(models, "claude"); m != "" {
			return m
		}
	case "codex":
		if m := firstMatching(models, "codex"); m != "" {
			return m
		}
		if m := firstMatching(models, "gpt-"); m != "" {
			return m
		}
	}
	return models[0]
}

func firstMatching(models []string, needles ...string) string {
	for _, id := range models {
		lower := strings.ToLower(id)
		matched := true
		for _, needle := range needles {
			if !strings.Contains(lower, needle) {
				matched = false
				break
			}
		}
		if matched {
			return id
		}
	}
	return ""
}

func hasModelFlag(args []string, flags ...string) bool {
	for _, arg := range args {
		if arg == "--" {
			return false
		}
		for _, flag := range flags {
			if arg == flag || strings.HasPrefix(arg, flag+"=") {
				return true
			}
		}
	}
	return false
}

func claudeEnv(baseURL, apiKey, model string, models []string) map[string]string {
	opus := firstMatching(models, "claude", "opus")
	if opus == "" {
		opus = model
	}
	sonnet := firstMatching(models, "claude", "sonnet")
	if sonnet == "" {
		sonnet = model
	}
	haiku := firstMatching(models, "claude", "haiku")
	if haiku == "" {
		haiku = model
	}
	return map[string]string{
		"ANTHROPIC_BASE_URL":             baseURL,
		"ANTHROPIC_AUTH_TOKEN":           apiKey,
		"ANTHROPIC_MODEL":                model,
		"ANTHROPIC_DEFAULT_OPUS_MODEL":   opus,
		"ANTHROPIC_DEFAULT_SONNET_MODEL": sonnet,
		"ANTHROPIC_DEFAULT_HAIKU_MODEL":  haiku,
		"CLAUDE_CODE_SUBAGENT_MODEL":     model,
	}
}

func writeClaudeSettings(models []string, env map[string]string) (string, string, error) {
	dir, err := os.MkdirTemp("", "akproxy-claude-")
	if err != nil {
		return "", "", fmt.Errorf("无法准备 Claude 配置: %w", err)
	}
	options := make([]map[string]any, 0, len(models))
	for _, id := range models {
		options = append(options, map[string]any{
			"model":       id,
			"label":       id,
			"description": "via akproxy",
		})
	}
	settings := map[string]any{
		"env": env,
		"modelPicker": map[string]any{
			"replaceBuiltInOptions": true,
			"options":               options,
		},
	}
	path := filepath.Join(dir, "settings.json")
	if err := writeJSON(path, settings, "无法准备 Claude 配置"); err != nil {
		os.RemoveAll(dir)
		return "", "", err
	}
	return dir, path, nil
}

func writeCodexCatalog(models []string) (string, string, error) {
	dir, err := os.MkdirTemp("", "akproxy-codex-")
	if err != nil {
		return "", "", fmt.Errorf("无法准备 Codex 配置: %w", err)
	}
	reasoningLevels := []map[string]string{
		{"effort": "low", "description": "Fast responses with lighter reasoning"},
		{"effort": "medium", "description": "Balances speed and reasoning depth"},
		{"effort": "high", "description": "Greater reasoning depth"},
	}
	entries := make([]map[string]any, 0, len(models))
	for i, id := range models {
		entries = append(entries, map[string]any{
			"slug":                         id,
			"display_name":                 id,
			"description":                  "via akproxy",
			"base_instructions":            codexBaseInstructions,
			"visibility":                   "list",
			"priority":                     i,
			"supported_in_api":             true,
			"shell_type":                   "shell_command",
			"prefer_websockets":            false,
			"support_verbosity":            false,
			"supports_parallel_tool_calls": true,
			"supports_reasoning_summaries": false,
			"default_reasoning_summary":    "none",
			"minimal_client_version":       "0.1.0",
			"truncation_policy": map[string]any{
				"mode":  "tokens",
				"limit": 10000,
			},
			"input_modalities":             []string{"text", "image"},
			"experimental_supported_tools": []string{},
			"default_reasoning_level":      "medium",
			"supported_reasoning_levels":   reasoningLevels,
		})
	}
	path := filepath.Join(dir, "catalog.json")
	if err := writeJSON(path, map[string]any{"models": entries}, "无法准备 Codex 配置"); err != nil {
		os.RemoveAll(dir)
		return "", "", err
	}
	return dir, path, nil
}

func openCodeConfig(baseURL, apiKey, model string, models []string) (string, error) {
	modelMap := make(map[string]any, len(models))
	for _, id := range models {
		modelMap[id] = map[string]any{"name": id}
	}
	config := map[string]any{
		"$schema": "https://opencode.ai/config.json",
		"provider": map[string]any{
			"akproxy": map[string]any{
				"npm":  "@ai-sdk/openai-compatible",
				"name": "akproxy",
				"options": map[string]any{
					"baseURL": baseURL,
					"apiKey":  apiKey,
				},
				"models": modelMap,
			},
		},
		"model": "akproxy/" + model,
	}
	body, err := json.Marshal(config)
	if err != nil {
		return "", fmt.Errorf("无法准备 OpenCode 配置: %w", err)
	}
	return string(body), nil
}

func defaultPiUserDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".pi", "agent")
}

func writePiConfig(baseURL, model string, models []string) (string, error) {
	dir, err := os.MkdirTemp("", "akproxy-pi-")
	if err != nil {
		return "", fmt.Errorf("无法准备 Pi 配置: %w", err)
	}
	settings := map[string]any{}
	if userDir := piUserDir(); userDir != "" {
		inheritPiUserDir(userDir, dir, settings)
	}
	settings["defaultProvider"] = "akproxy"
	settings["defaultModel"] = model

	modelEntries := make([]any, 0, len(models))
	for _, id := range models {
		modelEntries = append(modelEntries, map[string]any{
			"id":   id,
			"name": id,
		})
	}
	doc := map[string]any{
		"providers": map[string]any{
			"akproxy": map[string]any{
				"baseUrl": baseURL,
				"api":     "openai-completions",
				"apiKey":  "$" + CodexKeyEnv,
				"models":  modelEntries,
			},
		},
	}
	if err := writeJSON(filepath.Join(dir, "models.json"), doc, "无法准备 Pi 配置"); err != nil {
		os.RemoveAll(dir)
		return "", err
	}
	if err := writeJSON(filepath.Join(dir, "settings.json"), settings, "无法准备 Pi 配置"); err != nil {
		os.RemoveAll(dir)
		return "", err
	}
	return dir, nil
}

func inheritPiUserDir(userDir, tempDir string, settings map[string]any) {
	entries, err := os.ReadDir(userDir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		name := entry.Name()
		if name == "models.json" || name == "settings.json" {
			continue
		}
		src := filepath.Join(userDir, name)
		dst := filepath.Join(tempDir, name)
		if err := os.Symlink(src, dst); err != nil {
			// Windows without Developer Mode cannot create symlinks; copy instead.
			_ = copyPiEntry(src, dst)
		}
	}
	body, err := os.ReadFile(filepath.Join(userDir, "settings.json"))
	if err != nil {
		return
	}
	var existing map[string]any
	if json.Unmarshal(body, &existing) != nil {
		return
	}
	for k, v := range existing {
		settings[k] = v
	}
}

func copyPiEntry(src, dst string) error {
	info, err := os.Stat(src)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		body, err := os.ReadFile(src)
		if err != nil {
			return err
		}
		return os.WriteFile(dst, body, 0o600)
	}
	if err := os.MkdirAll(dst, 0o700); err != nil {
		return err
	}
	entries, err := os.ReadDir(src)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if err := copyPiEntry(filepath.Join(src, entry.Name()), filepath.Join(dst, entry.Name())); err != nil {
			return err
		}
	}
	return nil
}

func writeJSON(path string, value any, errPrefix string) error {
	body, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return fmt.Errorf("%s: %w", errPrefix, err)
	}
	if err := os.WriteFile(path, append(body, '\n'), 0o600); err != nil {
		return fmt.Errorf("%s: %w", errPrefix, err)
	}
	return nil
}

func configValue(key, value string) string {
	if strings.ContainsAny(value, " \t\"'\\") {
		value = strconv.Quote(value)
	}
	return key + "=" + value
}

func quotedConfigValue(key, value string) string {
	return key + "=" + strconv.Quote(value)
}
