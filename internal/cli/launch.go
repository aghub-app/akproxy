package cli

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"akproxy/internal/desktop"
)

// CodexKeyEnv is the environment variable Codex and Pi read for this launch.
// The key stays out of the process arguments.
const CodexKeyEnv = "AKPROXY_CLI_KEY"

const codexBaseInstructions = "You are a coding agent running in the Codex CLI. Help the user with software engineering tasks concisely and accurately."

var scrubbedChildEnvKeys = []string{
	"AKPROXY_WEB_TOKEN",
	"AKPROXY_CONTROL_TOKEN",
}

var (
	piUserDir     = defaultPiUserDir
	piSymlink     = os.Symlink
	piDirJunction = createDirJunction
	piHardLink    = os.Link
)

// Launch is the process that would be started for one CLI.
type Launch struct {
	Argv  []string
	Env   map[string]string
	Clear []string
	Dir   string
}

func baseClearEnv(extra ...string) []string {
	out := make([]string, 0, len(extra)+len(scrubbedChildEnvKeys))
	out = append(out, extra...)
	out = append(out, scrubbedChildEnvKeys...)
	return out
}

// BuildLaunch assembles the process for one CLI with the full live model catalog.
// baseURL is the proxy origin, without a path.
func BuildLaunch(name, baseURL, apiKey, model string, models, extra []string) (Launch, error) {
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	apiKey = strings.TrimSpace(apiKey)
	model = strings.TrimSpace(model)
	catalog := normalizeModels(models, model)
	if baseURL == "" || apiKey == "" || len(catalog) == 0 {
		return Launch{}, usageError("incomplete_launch", nil, nil)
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
			Clear: baseClearEnv("ANTHROPIC_API_KEY"),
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
			Argv:  append(argv, extra...),
			Env:   map[string]string{CodexKeyEnv: apiKey},
			Clear: baseClearEnv(),
			Dir:   dir,
		}, nil
	case "opencode":
		content, err := openCodeConfig(baseURL+"/v1", apiKey, model, catalog)
		if err != nil {
			return Launch{}, err
		}
		return Launch{
			Argv:  append([]string{"opencode"}, extra...),
			Env:   map[string]string{"OPENCODE_CONFIG_CONTENT": content},
			Clear: baseClearEnv(),
		}, nil
	case "pi":
		dir, sessionDir, err := writePiConfig(baseURL+"/v1", model, catalog)
		if err != nil {
			return Launch{}, err
		}
		argv := []string{"pi"}
		if sessionDir != "" && !hasPiSessionFlag(extra) && !isPiSubcommand(extra) {
			argv = append(argv, "--session-dir", sessionDir)
		}
		return Launch{
			Argv: append(argv, extra...),
			Env: map[string]string{
				CodexKeyEnv:           apiKey,
				"PI_CODING_AGENT_DIR": dir,
			},
			Clear: baseClearEnv(),
			Dir:   dir,
		}, nil
	default:
		return Launch{}, usageError("unknown_command", map[string]string{"command": name}, nil)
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
	model, _ := resolveEffectiveModel(name, saved, models)
	return model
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

func launchConfigWriteError(agent string, err error) error {
	return wrapWithOutcome(
		desktop.WrapAppError(desktop.ErrCodeConfigWrite, "", "", map[string]string{
			"resource": "launch",
			"agent":    agent,
		}, err),
		OutcomeUnchanged,
	)
}

func buildClaudeSettingsDoc(models []string, env map[string]string) map[string]any {
	options := make([]map[string]any, 0, len(models))
	for _, id := range models {
		options = append(options, map[string]any{
			"model":       id,
			"label":       id,
			"description": "via akproxy",
		})
	}
	return map[string]any{
		"env": env,
		"modelPicker": map[string]any{
			"replaceBuiltInOptions": true,
			"options":               options,
		},
	}
}

func writeClaudeSettings(models []string, env map[string]string) (string, string, error) {
	dir, err := os.MkdirTemp("", "akproxy-claude-")
	if err != nil {
		return "", "", launchConfigWriteError("claude", err)
	}
	settings := buildClaudeSettingsDoc(models, env)
	path := filepath.Join(dir, "settings.json")
	if err := writeJSON(path, settings, "claude"); err != nil {
		os.RemoveAll(dir)
		return "", "", err
	}
	return dir, path, nil
}

func buildCodexCatalogDoc(models []string) map[string]any {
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
	return map[string]any{"models": entries}
}

func writeCodexCatalog(models []string) (string, string, error) {
	dir, err := os.MkdirTemp("", "akproxy-codex-")
	if err != nil {
		return "", "", launchConfigWriteError("codex", err)
	}
	path := filepath.Join(dir, "catalog.json")
	if err := writeJSON(path, buildCodexCatalogDoc(models), "codex"); err != nil {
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
		return "", launchConfigWriteError("opencode", err)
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

func buildPiModelsDoc(baseURL string, models []string) map[string]any {
	modelEntries := make([]any, 0, len(models))
	for _, id := range models {
		modelEntries = append(modelEntries, map[string]any{
			"id":   id,
			"name": id,
		})
	}
	return map[string]any{
		"providers": map[string]any{
			"akproxy": map[string]any{
				"baseUrl": baseURL,
				"api":     "openai-completions",
				"apiKey":  "$" + CodexKeyEnv,
				"models":  modelEntries,
			},
		},
	}
}

func readPiSettingsReadOnly(userDir string) map[string]any {
	settings := map[string]any{}
	if strings.TrimSpace(userDir) == "" {
		return settings
	}
	entries, err := os.ReadDir(userDir)
	if err != nil {
		return settings
	}
	settingsFile := "settings.json"
	exact := false
	fallback := ""
	for _, entry := range entries {
		name := entry.Name()
		if strings.EqualFold(name, "settings.json") {
			if name == "settings.json" {
				exact = true
			} else if fallback == "" {
				fallback = name
			}
		}
	}
	if !exact && fallback != "" {
		settingsFile = fallback
	}
	body, err := os.ReadFile(filepath.Join(userDir, settingsFile))
	if err != nil {
		return settings
	}
	var existing map[string]any
	if json.Unmarshal(body, &existing) != nil {
		return settings
	}
	for k, v := range existing {
		settings[k] = v
	}
	return settings
}

func writePiConfig(baseURL, model string, models []string) (string, string, error) {
	dir, err := os.MkdirTemp("", "akproxy-pi-")
	if err != nil {
		return "", "", launchConfigWriteError("pi", err)
	}
	settings := map[string]any{}
	var sessionDir string
	if userDir := piUserDir(); userDir != "" {
		sessionDir = inheritPiUserDir(userDir, dir, settings)
	}
	settings["defaultProvider"] = "akproxy"
	settings["defaultModel"] = model

	doc := buildPiModelsDoc(baseURL, models)
	if err := writeJSON(filepath.Join(dir, "models.json"), doc, "pi"); err != nil {
		os.RemoveAll(dir)
		return "", "", err
	}
	if err := writeJSON(filepath.Join(dir, "settings.json"), settings, "pi"); err != nil {
		os.RemoveAll(dir)
		return "", "", err
	}
	return dir, sessionDir, nil
}

type launchPreview struct {
	Argv         []string
	Env          map[string]string
	Clear        []string
	VirtualFiles []VirtualFileDTO
}

// previewLaunch builds a zero-write, zero-temp-dir dry-run preview of launching
// a coding agent using the exact same payload builders as BuildLaunch.
// displayKey MUST already be masked unless the caller explicitly requested --reveal.
func previewLaunch(name, baseURL, displayKey, model string, models []string) (launchPreview, error) {
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	displayKey = strings.TrimSpace(displayKey)
	model = strings.TrimSpace(model)
	catalog := normalizeModels(models, model)
	if baseURL == "" || displayKey == "" || len(catalog) == 0 {
		return launchPreview{}, usageError("incomplete_launch", nil, nil)
	}
	if model == "" || !slices.Contains(catalog, model) {
		model = defaultModelFor(name, model, catalog)
	}

	marshalPretty := func(v any, agent string) (string, error) {
		b, err := json.MarshalIndent(v, "", "  ")
		if err != nil {
			return "", launchConfigWriteError(agent, err)
		}
		return string(b), nil
	}

	switch name {
	case "claude":
		env := claudeEnv(baseURL, displayKey, model, catalog)
		vPath := "<tmp>/akproxy-claude-XXXXXX/settings.json"
		content, err := marshalPretty(buildClaudeSettingsDoc(catalog, env), "claude")
		if err != nil {
			return launchPreview{}, err
		}
		return launchPreview{
			Argv:  []string{"claude", "--settings", vPath, "--model", model},
			Env:   env,
			Clear: baseClearEnv("ANTHROPIC_API_KEY"),
			VirtualFiles: []VirtualFileDTO{
				{Path: vPath, Content: content},
			},
		}, nil
	case "codex":
		vPath := "<tmp>/akproxy-codex-XXXXXX/catalog.json"
		content, err := marshalPretty(buildCodexCatalogDoc(catalog), "codex")
		if err != nil {
			return launchPreview{}, err
		}
		argv := []string{
			"codex",
			"-c", "model_provider=akproxy",
			"-c", configValue("model_providers.akproxy.name", "akproxy"),
			"-c", configValue("model_providers.akproxy.base_url", baseURL+"/v1"),
			"-c", configValue("model_providers.akproxy.env_key", CodexKeyEnv),
			"-c", configValue("model_providers.akproxy.wire_api", "responses"),
			"-c", quotedConfigValue("model_catalog_json", vPath),
			"-c", configValue("model", model),
		}
		return launchPreview{
			Argv:  argv,
			Env:   map[string]string{CodexKeyEnv: displayKey},
			Clear: baseClearEnv(),
			VirtualFiles: []VirtualFileDTO{
				{Path: vPath, Content: content},
			},
		}, nil
	case "opencode":
		content, err := openCodeConfig(baseURL+"/v1", displayKey, model, catalog)
		if err != nil {
			return launchPreview{}, err
		}
		return launchPreview{
			Argv:         []string{"opencode"},
			Env:          map[string]string{"OPENCODE_CONFIG_CONTENT": content},
			Clear:        baseClearEnv(),
			VirtualFiles: []VirtualFileDTO{},
		}, nil
	case "pi":
		vDir := "<tmp>/akproxy-pi-XXXXXX"
		modelsPath := vDir + "/models.json"
		settingsPath := vDir + "/settings.json"
		modelsContent, err := marshalPretty(buildPiModelsDoc(baseURL+"/v1", catalog), "pi")
		if err != nil {
			return launchPreview{}, err
		}
		settings := readPiSettingsReadOnly(piUserDir())
		settings["defaultProvider"] = "akproxy"
		settings["defaultModel"] = model
		settingsContent, err := marshalPretty(settings, "pi")
		if err != nil {
			return launchPreview{}, err
		}
		return launchPreview{
			Argv: []string{"pi"},
			Env: map[string]string{
				CodexKeyEnv:           displayKey,
				"PI_CODING_AGENT_DIR": vDir,
			},
			Clear: baseClearEnv(),
			VirtualFiles: []VirtualFileDTO{
				{Path: modelsPath, Content: modelsContent},
				{Path: settingsPath, Content: settingsContent},
			},
		}, nil
	default:
		return launchPreview{}, usageError("unknown_command", map[string]string{"command": name}, nil)
	}
}

func inheritPiUserDir(userDir, tempDir string, settings map[string]any) string {
	var externalSessionDir string
	entries, err := os.ReadDir(userDir)
	if err != nil {
		return ""
	}
	exactSettings := false
	fallbackSettings := ""
	for _, entry := range entries {
		name := entry.Name()
		if strings.EqualFold(name, "models.json") {
			continue
		}
		if strings.EqualFold(name, "settings.json") {
			if name == "settings.json" {
				exactSettings = true
			} else if fallbackSettings == "" {
				fallbackSettings = name
			}
			continue
		}
		src := filepath.Join(userDir, name)
		dst := filepath.Join(tempDir, name)
		if err := piSymlink(src, dst); err == nil {
			continue
		}
		info, statErr := os.Stat(src)
		if statErr != nil {
			continue
		}
		if info.IsDir() {
			if err := piDirJunction(src, dst); err == nil {
				continue
			}
			// Never copy sessions into tempDir — startProcess removes tempDir on exit,
			// which would delete the user's new conversation history. Point Pi directly
			// at the real sessions directory via --session-dir instead.
			if name == "sessions" {
				externalSessionDir = src
				continue
			}
			_ = copyPiEntry(src, dst, map[string]bool{})
			continue
		}
		if err := piHardLink(src, dst); err == nil {
			continue
		}
		_ = copyPiFile(src, dst)
	}
	settingsFile := "settings.json"
	if !exactSettings && fallbackSettings != "" {
		settingsFile = fallbackSettings
	}
	body, err := os.ReadFile(filepath.Join(userDir, settingsFile))
	if err != nil {
		return externalSessionDir
	}
	var existing map[string]any
	if json.Unmarshal(body, &existing) != nil {
		return externalSessionDir
	}
	for k, v := range existing {
		settings[k] = v
	}
	return externalSessionDir
}

func hasPiSessionFlag(args []string) bool {
	return hasModelFlag(args, "--session-dir", "--no-session")
}

func isPiSubcommand(args []string) bool {
	if len(args) == 0 {
		return false
	}
	switch args[0] {
	case "install", "remove", "uninstall", "update", "list", "config", "auth", "mcp":
		return true
	default:
		return false
	}
}

func copyPiEntry(src, dst string, visiting map[string]bool) error {
	linfo, err := os.Lstat(src)
	if err != nil {
		return err
	}
	target := src
	if linfo.Mode()&os.ModeSymlink != 0 {
		resolved, err := filepath.EvalSymlinks(src)
		if err != nil {
			// Skip broken symlinks cleanly instead of aborting the tree copy.
			return nil
		}
		target = resolved
	}
	info, err := os.Stat(target)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return copyPiFile(target, dst)
	}
	realDir := target
	if resolved, err := filepath.EvalSymlinks(target); err == nil {
		realDir = resolved
	}
	if abs, err := filepath.Abs(realDir); err == nil {
		realDir = abs
	}
	if visiting[realDir] {
		// Guard against symlink cycles.
		return nil
	}
	visiting[realDir] = true
	defer delete(visiting, realDir)

	if err := os.MkdirAll(dst, 0o700); err != nil {
		return err
	}
	entries, err := os.ReadDir(target)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if err := copyPiEntry(filepath.Join(target, entry.Name()), filepath.Join(dst, entry.Name()), visiting); err != nil {
			return err
		}
	}
	return nil
}

func copyPiFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

func writeJSON(path string, value any, agent string) error {
	body, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return launchConfigWriteError(agent, err)
	}
	if err := os.WriteFile(path, append(body, '\n'), 0o600); err != nil {
		return launchConfigWriteError(agent, err)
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
