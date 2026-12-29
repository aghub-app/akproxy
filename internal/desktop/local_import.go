package desktop

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/pelletier/go-toml/v2"
	_ "modernc.org/sqlite"
)

const (
	importOriginMagpie     = "magpie"
	importOriginCCSwitch   = "cc-switch"
	importOriginOpenCode   = "opencode"
	importOriginClaudeCode = "claude-code"
	importOriginCodexCLI   = "codex-cli"

	importStatusImported = "imported"
	importStatusSkipped  = "skipped"
	importStatusFailed   = "failed"

	localImportMaxConcurrency = 4
)

// LocalImportOrigin summarizes one detected local tool that has at least one
// discovered candidate. Tools not present on the machine or with zero
// candidates are omitted.
type LocalImportOrigin struct {
	ID              string `json:"id"`
	Label           string `json:"label"`
	Count           int    `json:"count"`
	ImportableCount int    `json:"importableCount"`
}

// LocalImportCandidate is a frontend-safe preview of a provider discovered from
// a local tool. Plaintext API keys are never exposed.
type LocalImportCandidate struct {
	ID           string `json:"id"`
	Origin       string `json:"origin"`
	OriginLabel  string `json:"originLabel"`
	AppType      string `json:"appType,omitempty"`
	Name         string `json:"name"`
	BaseURL      string `json:"baseUrl"`
	KeyMask      string `json:"keyMask"`
	ProtocolHint string `json:"protocolHint,omitempty"`
	AlreadyAdded bool   `json:"alreadyAdded"`
	Disabled     bool   `json:"disabled,omitempty"`
}

// LocalImportScanResult reports providers found in detected local tools.
type LocalImportScanResult struct {
	Origins    []LocalImportOrigin    `json:"origins"`
	Candidates []LocalImportCandidate `json:"candidates"`
	Sources    []string               `json:"sources"`
	Warnings   []string               `json:"warnings,omitempty"`
}

// LocalImportItemResult records the outcome for one selected candidate.
type LocalImportItemResult struct {
	ID     string     `json:"id"`
	Name   string     `json:"name"`
	Status string     `json:"status"`
	Error  string     `json:"error,omitempty"`
	Source *APISource `json:"source,omitempty"`
}

// LocalImportBatchResult summarizes one batch import run.
type LocalImportBatchResult struct {
	Items    []LocalImportItemResult `json:"items"`
	Imported int                     `json:"imported"`
	Skipped  int                     `json:"skipped"`
	Failed   int                     `json:"failed"`
}

type localImportSecret struct {
	ID           string
	Origin       string
	AppType      string
	Name         string
	BaseURL      string
	APIKey       string
	ProtocolHint string
}

type localImportLocations struct {
	MagpieProviders string
	CCSwitchDB      string
	CCSwitchJSON    string
	OpenCodeConfig  string
	OpenCodeAuth    string
	ClaudeSettings  string
	CodexConfig     string
	CodexAuth       string
}

func defaultLocalImportLocations() localImportLocations {
	home, err := os.UserHomeDir()
	if err != nil {
		return localImportLocations{}
	}
	ccSwitchDir := strings.TrimSpace(os.Getenv("CC_SWITCH_CONFIG_DIR"))
	if ccSwitchDir == "" {
		ccSwitchDir = filepath.Join(home, ".cc-switch")
	}
	xdgConfig := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME"))
	if xdgConfig == "" {
		xdgConfig = filepath.Join(home, ".config")
	}
	xdgData := strings.TrimSpace(os.Getenv("XDG_DATA_HOME"))
	if xdgData == "" {
		xdgData = filepath.Join(home, ".local", "share")
	}
	claudeDir := strings.TrimSpace(os.Getenv("CLAUDE_CONFIG_DIR"))
	if claudeDir == "" {
		claudeDir = filepath.Join(home, ".claude")
	}
	codexDir := strings.TrimSpace(os.Getenv("CODEX_HOME"))
	if codexDir == "" {
		codexDir = filepath.Join(home, ".codex")
	}
	return localImportLocations{
		MagpieProviders: filepath.Join(home, ".config", "magpie", "providers.json"),
		CCSwitchDB:      filepath.Join(ccSwitchDir, "cc-switch.db"),
		CCSwitchJSON:    filepath.Join(ccSwitchDir, "config.json"),
		OpenCodeConfig:  filepath.Join(xdgConfig, "opencode", "opencode.json"),
		OpenCodeAuth:    filepath.Join(xdgData, "opencode", "auth.json"),
		ClaudeSettings:  filepath.Join(claudeDir, "settings.json"),
		CodexConfig:     filepath.Join(codexDir, "config.toml"),
		CodexAuth:       filepath.Join(codexDir, "auth.json"),
	}
}

func (r *Runtime) resolveLocalImportLocations() localImportLocations {
	if r.localImportPaths != nil {
		return r.localImportPaths()
	}
	return defaultLocalImportLocations()
}

type localProviderScanner struct {
	id    string
	label string
	scan  func(loc localImportLocations) ([]discoveredProvider, string, bool)
}

func builtinLocalProviderScanners() []localProviderScanner {
	return []localProviderScanner{
		{
			id:    importOriginMagpie,
			label: "Magpie",
			scan: func(loc localImportLocations) ([]discoveredProvider, string, bool) {
				if !fileExists(loc.MagpieProviders) {
					return nil, "", false
				}
				items, warn := scanMagpieProviders(loc.MagpieProviders)
				return items, warn, true
			},
		},
		{
			id:    importOriginCCSwitch,
			label: "CC-Switch",
			scan: func(loc localImportLocations) ([]discoveredProvider, string, bool) {
				if fileExists(loc.CCSwitchDB) {
					items, warn := scanCCSwitchSQLite(loc.CCSwitchDB)
					return items, warn, true
				}
				if fileExists(loc.CCSwitchJSON) {
					items, warn := scanCCSwitchJSON(loc.CCSwitchJSON)
					return items, warn, true
				}
				return nil, "", false
			},
		},
		{
			id:    importOriginOpenCode,
			label: "OpenCode",
			scan: func(loc localImportLocations) ([]discoveredProvider, string, bool) {
				if !fileExists(loc.OpenCodeConfig) {
					return nil, "", false
				}
				items, warn := scanOpenCodeProviders(loc.OpenCodeConfig, loc.OpenCodeAuth)
				return items, warn, true
			},
		},
		{
			id:    importOriginClaudeCode,
			label: "Claude Code",
			scan: func(loc localImportLocations) ([]discoveredProvider, string, bool) {
				if !fileExists(loc.ClaudeSettings) {
					return nil, "", false
				}
				items, warn := scanClaudeCodeProviders(loc.ClaudeSettings)
				return items, warn, true
			},
		},
		{
			id:    importOriginCodexCLI,
			label: "Codex CLI",
			scan: func(loc localImportLocations) ([]discoveredProvider, string, bool) {
				if !fileExists(loc.CodexConfig) {
					return nil, "", false
				}
				items, warn := scanCodexCLIProviders(loc.CodexConfig, loc.CodexAuth)
				return items, warn, true
			},
		},
	}
}

func fileExists(path string) bool {
	if strings.TrimSpace(path) == "" {
		return false
	}
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

// ScanLocalProviders discovers importable API providers from detected local tools.
// Plaintext API keys remain cached in backend memory and are never sent to the renderer.
// Only tools actually detected on this machine with >= 1 discovered candidate appear in Origins.
func (r *Runtime) ScanLocalProviders() (LocalImportScanResult, error) {
	loc := r.resolveLocalImportLocations()
	existing, err := r.sourceRecords()
	if err != nil {
		return LocalImportScanResult{}, err
	}

	result := LocalImportScanResult{
		Origins:    []LocalImportOrigin{},
		Candidates: []LocalImportCandidate{},
		Sources:    []string{},
	}
	cache := make(map[string]localImportSecret)
	seen := make(map[string]bool)

	for _, scanner := range builtinLocalProviderScanners() {
		items, warn, detected := scanner.scan(loc)
		if !detected {
			continue
		}
		if warn != "" {
			result.Warnings = append(result.Warnings, warn)
		}

		originCandidates := make([]LocalImportCandidate, 0, len(items))
		importableCount := 0
		for _, item := range items {
			item.origin = scanner.id
			if strings.TrimSpace(item.originLabel) == "" {
				item.originLabel = scanner.label
			}
			cand, secret, ok := normalizeDiscoveredProvider(item, existing)
			if !ok {
				continue
			}
			dedupKey := item.origin + "\x00" + canonicalMatchURL(secret.BaseURL) + "\x00" + secret.APIKey
			if seen[dedupKey] {
				continue
			}
			seen[dedupKey] = true
			cache[cand.ID] = secret
			originCandidates = append(originCandidates, cand)
			if !cand.AlreadyAdded {
				importableCount++
			}
		}

		if len(originCandidates) == 0 {
			continue
		}
		result.Origins = append(result.Origins, LocalImportOrigin{
			ID:              scanner.id,
			Label:           scanner.label,
			Count:           len(originCandidates),
			ImportableCount: importableCount,
		})
		result.Sources = append(result.Sources, scanner.id)
		result.Candidates = append(result.Candidates, originCandidates...)
	}

	r.localImportMu.Lock()
	r.localImportCache = cache
	r.localImportMu.Unlock()

	return result, nil
}

// ImportLocalProviders probes and adds the selected candidates from the latest local scan.
// Individual failures do not block other selected providers.
func (r *Runtime) ImportLocalProviders(ids []string) (LocalImportBatchResult, error) {
	uniqueIDs := make([]string, 0, len(ids))
	seen := make(map[string]bool, len(ids))
	for _, raw := range ids {
		id := strings.TrimSpace(raw)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		uniqueIDs = append(uniqueIDs, id)
	}

	batch := LocalImportBatchResult{
		Items: make([]LocalImportItemResult, len(uniqueIDs)),
	}
	if len(uniqueIDs) == 0 {
		return batch, nil
	}

	r.localImportMu.Lock()
	snapshot := make(map[string]localImportSecret, len(uniqueIDs))
	for _, id := range uniqueIDs {
		if sec, ok := r.localImportCache[id]; ok {
			snapshot[id] = sec
		}
	}
	r.localImportMu.Unlock()

	sem := make(chan struct{}, localImportMaxConcurrency)
	var wg sync.WaitGroup
	for i, id := range uniqueIDs {
		sec, ok := snapshot[id]
		if !ok {
			batch.Items[i] = LocalImportItemResult{
				ID:     id,
				Status: importStatusFailed,
				Error:  "导入项已失效，请重新扫描",
			}
			continue
		}
		wg.Add(1)
		sem <- struct{}{}
		go func(idx int, secret localImportSecret) {
			defer wg.Done()
			defer func() { <-sem }()
			batch.Items[idx] = r.importOneLocalProvider(secret)
		}(i, sec)
	}
	wg.Wait()

	for _, item := range batch.Items {
		switch item.Status {
		case importStatusImported:
			batch.Imported++
		case importStatusSkipped:
			batch.Skipped++
		default:
			batch.Failed++
		}
	}
	return batch, nil
}

func (r *Runtime) importOneLocalProvider(secret localImportSecret) LocalImportItemResult {
	rec := apiSourceRecord{
		Page:     pageCustom,
		Label:    strings.TrimSpace(secret.Name),
		BaseURL:  secret.BaseURL,
		APIKey:   secret.APIKey,
		Protocol: secret.ProtocolHint,
	}
	created, err := r.putSource(rec, false)
	if err != nil {
		classified := ClassifyError(err)
		if classified.Code == ErrCodeDuplicateSource {
			return LocalImportItemResult{
				ID:     secret.ID,
				Name:   secret.Name,
				Status: importStatusSkipped,
				Error:  classified.Message,
			}
		}
		return LocalImportItemResult{
			ID:     secret.ID,
			Name:   secret.Name,
			Status: importStatusFailed,
			Error:  classified.Message,
		}
	}
	return LocalImportItemResult{
		ID:     secret.ID,
		Name:   created.Label,
		Status: importStatusImported,
		Source: &created,
	}
}

type discoveredProvider struct {
	origin       string
	originLabel  string
	appType      string
	name         string
	baseURL      string
	apiKey       string
	protocolHint string
	disabled     bool
}

func normalizeDiscoveredProvider(item discoveredProvider, existing []apiSourceRecord) (LocalImportCandidate, localImportSecret, bool) {
	apiKey := strings.TrimSpace(item.apiKey)
	if apiKey == "" {
		return LocalImportCandidate{}, localImportSecret{}, false
	}
	norm, err := NormalizeCustomBaseURL(item.baseURL)
	if err != nil {
		return LocalImportCandidate{}, localImportSecret{}, false
	}
	if isLoopbackOrLocalBaseURL(norm.CleanBase) {
		return LocalImportCandidate{}, localImportSecret{}, false
	}
	safeURL := sanitizeDisplayBaseURL(norm.CleanBase)
	if safeURL == "" {
		return LocalImportCandidate{}, localImportSecret{}, false
	}

	name := strings.TrimSpace(item.name)
	if name == "" {
		name = norm.Host
	}

	id := makeImportCandidateID(item.origin, item.appType, canonicalMatchURL(safeURL), apiKey)
	alreadyAdded := isProviderAlreadyAdded(existing, safeURL, apiKey)

	cand := LocalImportCandidate{
		ID:           id,
		Origin:       item.origin,
		OriginLabel:  item.originLabel,
		AppType:      item.appType,
		Name:         name,
		BaseURL:      safeURL,
		KeyMask:      MaskAPIKey(apiKey),
		ProtocolHint: item.protocolHint,
		AlreadyAdded: alreadyAdded,
		Disabled:     item.disabled,
	}
	secret := localImportSecret{
		ID:           id,
		Origin:       item.origin,
		AppType:      item.appType,
		Name:         name,
		BaseURL:      safeURL,
		APIKey:       apiKey,
		ProtocolHint: item.protocolHint,
	}
	return cand, secret, true
}

func makeImportCandidateID(origin, appType, canonicalURL, apiKey string) string {
	sum := sha256.Sum256([]byte(origin + "\x00" + appType + "\x00" + canonicalURL + "\x00" + apiKey))
	return "imp_" + hex.EncodeToString(sum[:8])
}

func sanitizeDisplayBaseURL(raw string) string {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" {
		return ""
	}
	parsed.User = nil
	parsed.RawQuery = ""
	parsed.Fragment = ""
	return strings.TrimRight(parsed.String(), "/")
}

func isLoopbackOrLocalBaseURL(raw string) bool {
	parsed, err := url.Parse(raw)
	if err != nil {
		return true
	}
	host := strings.ToLower(strings.TrimSpace(parsed.Hostname()))
	if host == "" || host == "localhost" || strings.HasSuffix(host, ".local") || host == "0.0.0.0" {
		return true
	}
	if ip := net.ParseIP(host); ip != nil {
		return ip.IsLoopback() || ip.IsUnspecified()
	}
	return false
}

func canonicalMatchURL(raw string) string {
	norm, err := NormalizeCustomBaseURL(raw)
	if err != nil {
		return strings.ToLower(strings.TrimRight(strings.TrimSpace(raw), "/"))
	}
	return strings.ToLower(stripTrailingV1(norm.CleanBase))
}

func isProviderAlreadyAdded(existing []apiSourceRecord, baseURL, apiKey string) bool {
	target := canonicalMatchURL(baseURL)
	for _, rec := range existing {
		if rec.Page != pageCustom || rec.APIKey != apiKey {
			continue
		}
		if canonicalMatchURL(rec.BaseURL) == target {
			return true
		}
		for _, ep := range rec.Endpoints {
			if canonicalMatchURL(ep.BaseURL) == target {
				return true
			}
		}
	}
	return false
}

// --- Magpie scanner (~/.config/magpie/providers.json) ---

type magpieProvidersFile struct {
	Providers []magpieProvider `json:"providers"`
}

type magpieProvider struct {
	ID        string           `json:"id"`
	Name      string           `json:"name"`
	Preset    string           `json:"preset"`
	BaseAPI   string           `json:"baseAPI"`
	Chat      string           `json:"chat"`
	Responses string           `json:"responses"`
	Anthropic string           `json:"anthropic"`
	Key       string           `json:"key"`
	KeyName   string           `json:"keyName"`
	Keys      []magpieKeyEntry `json:"keys"`
	Hidden    bool             `json:"hidden"`
	Off       bool             `json:"off"`
}

type magpieKeyEntry struct {
	Name string `json:"name"`
	Key  string `json:"key"`
	Off  bool   `json:"off"`
}

func scanMagpieProviders(path string) ([]discoveredProvider, string) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, "无法读取 Magpie 配置文件"
	}
	var file magpieProvidersFile
	if err := json.Unmarshal(raw, &file); err != nil {
		return nil, "解析 Magpie 配置文件失败"
	}

	out := make([]discoveredProvider, 0, len(file.Providers))
	for _, p := range file.Providers {
		if p.Hidden {
			continue
		}
		baseURL, protocolHint := pickMagpieEndpoint(p)
		if baseURL == "" {
			continue
		}
		baseName := strings.TrimSpace(p.Name)
		if baseName == "" {
			baseName = strings.TrimSpace(p.ID)
		}

		type keyItem struct {
			key  string
			name string
			off  bool
		}
		var keys []keyItem
		seenKeys := make(map[string]bool)
		if k := strings.TrimSpace(p.Key); k != "" {
			seenKeys[k] = true
			keys = append(keys, keyItem{key: k, name: strings.TrimSpace(p.KeyName), off: p.Off})
		}
		for _, entry := range p.Keys {
			k := strings.TrimSpace(entry.Key)
			if k == "" || seenKeys[k] {
				continue
			}
			seenKeys[k] = true
			keys = append(keys, keyItem{key: k, name: strings.TrimSpace(entry.Name), off: p.Off || entry.Off})
		}

		for _, entry := range keys {
			displayName := baseName
			if len(keys) > 1 && entry.name != "" && displayName != "" {
				displayName = fmt.Sprintf("%s (%s)", displayName, entry.name)
			}
			out = append(out, discoveredProvider{
				origin:       importOriginMagpie,
				originLabel:  "Magpie",
				name:         displayName,
				baseURL:      baseURL,
				apiKey:       entry.key,
				protocolHint: protocolHint,
				disabled:     entry.off,
			})
		}
	}
	return out, ""
}

func pickMagpieEndpoint(p magpieProvider) (string, string) {
	baseAPI := strings.TrimSpace(p.BaseAPI)
	chat := strings.TrimSpace(p.Chat)
	responses := strings.TrimSpace(p.Responses)
	anthropic := strings.TrimSpace(p.Anthropic)

	if strings.EqualFold(baseAPI, "anthropic") && looksLikeHTTPURL(anthropic) {
		return anthropic, protocolAnthropic
	}
	if looksLikeHTTPURL(chat) {
		return chat, protocolOpenAI
	}
	if looksLikeHTTPURL(responses) {
		return responses, protocolOpenAI
	}
	if looksLikeHTTPURL(anthropic) {
		return anthropic, protocolAnthropic
	}
	if looksLikeHTTPURL(baseAPI) {
		return baseAPI, ""
	}
	return "", ""
}

func looksLikeHTTPURL(raw string) bool {
	lower := strings.ToLower(strings.TrimSpace(raw))
	return strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://")
}

// --- CC-Switch scanner (~/.cc-switch/cc-switch.db or legacy config.json) ---

var ccSwitchOAuthProviderTypes = []string{
	"github_copilot",
	"codex_oauth",
	"xai_oauth",
}

func scanCCSwitchSQLite(dbPath string) ([]discoveredProvider, string) {
	dsn := fmt.Sprintf("file:%s?mode=ro&_busy_timeout=1000", filepath.ToSlash(dbPath))
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, "无法打开 CC-Switch 数据库"
	}
	defer db.Close()

	rows, err := db.Query(`
		SELECT id, app_type, name, settings_config, COALESCE(meta, '{}')
		FROM providers
		ORDER BY COALESCE(sort_index, 0) ASC, COALESCE(created_at, 0) ASC, name ASC
	`)
	if err != nil {
		return nil, "读取 CC-Switch 供应商表失败"
	}
	defer rows.Close()

	var out []discoveredProvider
	for rows.Next() {
		var id, appType, name, settingsRaw, metaRaw string
		if err := rows.Scan(&id, &appType, &name, &settingsRaw, &metaRaw); err != nil {
			continue
		}
		if item, ok := parseCCSwitchRow(id, appType, name, []byte(settingsRaw), []byte(metaRaw)); ok {
			out = append(out, item)
		}
	}
	return out, ""
}

type ccSwitchLegacyFile struct {
	Claude struct {
		Providers map[string]ccSwitchLegacyProvider `json:"providers"`
	} `json:"claude"`
	Codex struct {
		Providers map[string]ccSwitchLegacyProvider `json:"providers"`
	} `json:"codex"`
	Gemini struct {
		Providers map[string]ccSwitchLegacyProvider `json:"providers"`
	} `json:"gemini"`
}

type ccSwitchLegacyProvider struct {
	ID             string          `json:"id"`
	Name           string          `json:"name"`
	SettingsConfig json.RawMessage `json:"settingsConfig"`
	Meta           json.RawMessage `json:"meta"`
}

func scanCCSwitchJSON(jsonPath string) ([]discoveredProvider, string) {
	raw, err := os.ReadFile(jsonPath)
	if err != nil {
		return nil, "无法读取 CC-Switch 配置文件"
	}
	var file ccSwitchLegacyFile
	if err := json.Unmarshal(raw, &file); err != nil {
		return nil, "解析 CC-Switch 配置文件失败"
	}

	var out []discoveredProvider
	collect := func(appType string, entries map[string]ccSwitchLegacyProvider) {
		ids := make([]string, 0, len(entries))
		for k := range entries {
			ids = append(ids, k)
		}
		slices.Sort(ids)
		for _, k := range ids {
			entry := entries[k]
			id := entry.ID
			if id == "" {
				id = k
			}
			if item, ok := parseCCSwitchRow(id, appType, entry.Name, entry.SettingsConfig, entry.Meta); ok {
				out = append(out, item)
			}
		}
	}

	collect("claude", file.Claude.Providers)
	collect("codex", file.Codex.Providers)
	collect("gemini", file.Gemini.Providers)
	return out, ""
}

func parseCCSwitchRow(id, appType, name string, settingsRaw, metaRaw []byte) (discoveredProvider, bool) {
	if isCCSwitchManagedOAuth(metaRaw) {
		return discoveredProvider{}, false
	}
	var settings map[string]any
	if len(settingsRaw) == 0 || json.Unmarshal(settingsRaw, &settings) != nil || settings == nil {
		return discoveredProvider{}, false
	}

	normalizedApp := strings.ToLower(strings.TrimSpace(appType))
	baseURL, apiKey, protocolHint := extractCCSwitchEndpoint(normalizedApp, settings)
	if baseURL == "" || apiKey == "" {
		return discoveredProvider{}, false
	}
	if strings.Contains(strings.ToLower(baseURL), "githubcopilot.com") {
		return discoveredProvider{}, false
	}
	displayName := strings.TrimSpace(name)
	if displayName == "" {
		displayName = strings.TrimSpace(id)
	}
	return discoveredProvider{
		origin:       importOriginCCSwitch,
		originLabel:  "CC-Switch",
		appType:      normalizedApp,
		name:         displayName,
		baseURL:      baseURL,
		apiKey:       apiKey,
		protocolHint: protocolHint,
	}, true
}

func isCCSwitchManagedOAuth(metaRaw []byte) bool {
	if len(metaRaw) == 0 {
		return false
	}
	var meta struct {
		ProviderType string `json:"providerType"`
	}
	if err := json.Unmarshal(metaRaw, &meta); err != nil {
		return false
	}
	return slices.Contains(ccSwitchOAuthProviderTypes, strings.ToLower(strings.TrimSpace(meta.ProviderType)))
}

func extractCCSwitchEndpoint(appType string, settings map[string]any) (string, string, string) {
	env := mapField(settings, "env")
	auth := mapField(settings, "auth")
	options := mapField(settings, "options")

	switch appType {
	case "claude":
		baseURL := firstNonEmptyString(
			stringField(env, "ANTHROPIC_BASE_URL"),
			stringField(env, "BASE_URL"),
			stringField(settings, "base_url"),
			stringField(settings, "baseUrl"),
		)
		apiKey := firstNonEmptyString(
			stringField(env, "ANTHROPIC_AUTH_TOKEN"),
			stringField(env, "ANTHROPIC_API_KEY"),
			stringField(settings, "api_key"),
			stringField(settings, "apiKey"),
		)
		return baseURL, apiKey, protocolAnthropic

	case "codex":
		apiKey := firstNonEmptyString(
			stringField(auth, "OPENAI_API_KEY"),
			stringField(env, "OPENAI_API_KEY"),
			stringField(settings, "api_key"),
			stringField(settings, "apiKey"),
		)
		baseURL := firstNonEmptyString(
			extractCodexTOMLBaseURL(stringField(settings, "config")),
			stringField(env, "OPENAI_BASE_URL"),
			stringField(settings, "base_url"),
			stringField(settings, "baseUrl"),
		)
		return baseURL, apiKey, protocolOpenAI

	case "gemini":
		baseURL := firstNonEmptyString(
			stringField(env, "GOOGLE_GEMINI_BASE_URL"),
			stringField(env, "GEMINI_BASE_URL"),
			stringField(env, "BASE_URL"),
			stringField(settings, "base_url"),
			stringField(settings, "baseUrl"),
		)
		apiKey := firstNonEmptyString(
			stringField(env, "GEMINI_API_KEY"),
			stringField(env, "GOOGLE_API_KEY"),
			stringField(settings, "api_key"),
			stringField(settings, "apiKey"),
		)
		return baseURL, apiKey, ""

	default:
		baseURL := firstNonEmptyString(
			stringField(options, "baseURL"),
			stringField(options, "baseUrl"),
			stringField(options, "base_url"),
			stringField(settings, "base_url"),
			stringField(settings, "baseUrl"),
			stringField(settings, "baseURL"),
			stringField(env, "OPENAI_BASE_URL"),
			stringField(env, "ANTHROPIC_BASE_URL"),
		)
		apiKey := firstNonEmptyString(
			stringField(options, "apiKey"),
			stringField(options, "api_key"),
			stringField(settings, "api_key"),
			stringField(settings, "apiKey"),
			stringField(auth, "OPENAI_API_KEY"),
			stringField(env, "OPENAI_API_KEY"),
			stringField(env, "ANTHROPIC_AUTH_TOKEN"),
			stringField(env, "ANTHROPIC_API_KEY"),
		)
		hint := ""
		if strings.Contains(strings.ToLower(stringField(settings, "api_mode")), "anthropic") {
			hint = protocolAnthropic
		}
		return baseURL, apiKey, hint
	}
}

func extractCodexTOMLBaseURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	var doc map[string]any
	if err := toml.Unmarshal([]byte(raw), &doc); err != nil {
		return ""
	}
	if providers, ok := doc["model_providers"].(map[string]any); ok {
		if selected := stringField(doc, "model_provider"); selected != "" {
			if section, ok := providers[selected].(map[string]any); ok {
				if u := stringField(section, "base_url"); u != "" {
					return u
				}
			}
		}
		keys := make([]string, 0, len(providers))
		for k := range providers {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		for _, k := range keys {
			if section, ok := providers[k].(map[string]any); ok {
				if u := stringField(section, "base_url"); u != "" {
					return u
				}
			}
		}
	}
	return stringField(doc, "base_url")
}

// --- OpenCode scanner (~/.config/opencode/opencode.json + ~/.local/share/opencode/auth.json) ---

type openCodeAPIAuthEntry struct {
	Type string `json:"type"`
	Key  string `json:"key"`
}

func scanOpenCodeProviders(configPath, authPath string) ([]discoveredProvider, string) {
	raw, err := os.ReadFile(configPath)
	if err != nil {
		return nil, "无法读取 OpenCode 配置文件"
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, "解析 OpenCode 配置文件失败"
	}

	authMap := make(map[string]openCodeAPIAuthEntry)
	if fileExists(authPath) {
		if authRaw, err := os.ReadFile(authPath); err == nil && len(authRaw) > 0 {
			_ = json.Unmarshal(authRaw, &authMap)
		}
	}

	var out []discoveredProvider
	collectProviders := func(providers map[string]any) {
		if len(providers) == 0 {
			return
		}
		ids := make([]string, 0, len(providers))
		for id := range providers {
			ids = append(ids, id)
		}
		slices.Sort(ids)
		for _, id := range ids {
			entry, ok := providers[id].(map[string]any)
			if !ok || entry == nil {
				continue
			}
			options := mapField(entry, "options")
			settings := mapField(entry, "settings")

			baseURL := firstNonEmptyString(
				stringField(options, "baseURL"),
				stringField(options, "baseUrl"),
				stringField(options, "base_url"),
				stringField(settings, "baseURL"),
				stringField(settings, "baseUrl"),
				stringField(settings, "base_url"),
				stringField(entry, "api"),
			)
			if !looksLikeHTTPURL(baseURL) {
				continue
			}

			apiKey := firstNonEmptyString(
				literalOpenCodeSecret(stringField(options, "apiKey")),
				literalOpenCodeSecret(stringField(options, "api_key")),
				literalOpenCodeSecret(stringField(settings, "apiKey")),
				literalOpenCodeSecret(stringField(settings, "api_key")),
				literalOpenCodeSecret(stringField(entry, "apiKey")),
			)
			if apiKey == "" {
				if authEntry, ok := authMap[id]; ok && strings.EqualFold(strings.TrimSpace(authEntry.Type), "api") {
					apiKey = literalOpenCodeSecret(authEntry.Key)
				}
			}
			if apiKey == "" {
				continue
			}

			pkg := strings.ToLower(firstNonEmptyString(stringField(entry, "npm"), stringField(entry, "package")))
			hint := ""
			switch {
			case strings.Contains(pkg, "anthropic"):
				hint = protocolAnthropic
			case strings.Contains(pkg, "openai"):
				hint = protocolOpenAI
			}

			displayName := firstNonEmptyString(stringField(entry, "name"), id)
			out = append(out, discoveredProvider{
				origin:       importOriginOpenCode,
				originLabel:  "OpenCode",
				name:         displayName,
				baseURL:      baseURL,
				apiKey:       apiKey,
				protocolHint: hint,
			})
		}
	}

	collectProviders(mapField(doc, "provider"))
	collectProviders(mapField(doc, "providers"))
	return out, ""
}

func literalOpenCodeSecret(raw string) string {
	v := strings.TrimSpace(raw)
	if v == "" {
		return ""
	}
	if strings.HasPrefix(v, "{") && strings.HasSuffix(v, "}") {
		lower := strings.ToLower(v)
		if strings.HasPrefix(lower, "{env:") || strings.HasPrefix(lower, "{file:") {
			return ""
		}
	}
	return v
}

// --- Claude Code scanner (~/.claude/settings.json) ---

func scanClaudeCodeProviders(settingsPath string) ([]discoveredProvider, string) {
	raw, err := os.ReadFile(settingsPath)
	if err != nil {
		return nil, "无法读取 Claude Code 配置文件"
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, "解析 Claude Code 配置文件失败"
	}
	env := mapField(doc, "env")
	baseURL := stringField(env, "ANTHROPIC_BASE_URL")
	apiKey := firstNonEmptyString(
		stringField(env, "ANTHROPIC_AUTH_TOKEN"),
		stringField(env, "ANTHROPIC_API_KEY"),
	)
	if !looksLikeHTTPURL(baseURL) || apiKey == "" {
		return nil, ""
	}
	return []discoveredProvider{{
		origin:       importOriginClaudeCode,
		originLabel:  "Claude Code",
		name:         "Claude Code",
		baseURL:      baseURL,
		apiKey:       apiKey,
		protocolHint: protocolAnthropic,
	}}, ""
}

// --- Codex CLI scanner (~/.codex/config.toml + ~/.codex/auth.json) ---

func scanCodexCLIProviders(configPath, authPath string) ([]discoveredProvider, string) {
	raw, err := os.ReadFile(configPath)
	if err != nil {
		return nil, "无法读取 Codex CLI 配置文件"
	}
	var doc map[string]any
	if err := toml.Unmarshal(raw, &doc); err != nil {
		return nil, "解析 Codex CLI 配置文件失败"
	}

	var authDoc map[string]any
	if fileExists(authPath) {
		if authRaw, err := os.ReadFile(authPath); err == nil && len(authRaw) > 0 {
			_ = json.Unmarshal(authRaw, &authDoc)
		}
	}
	defaultAPIKey := stringField(authDoc, "OPENAI_API_KEY")

	var out []discoveredProvider
	if providers, ok := doc["model_providers"].(map[string]any); ok && len(providers) > 0 {
		selected := stringField(doc, "model_provider")
		keys := make([]string, 0, len(providers))
		for k := range providers {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		if selected != "" {
			if idx := slices.Index(keys, selected); idx > 0 {
				keys = append([]string{selected}, append(keys[:idx], keys[idx+1:]...)...)
			}
		}

		for _, id := range keys {
			section, ok := providers[id].(map[string]any)
			if !ok || section == nil {
				continue
			}
			baseURL := stringField(section, "base_url")
			if !looksLikeHTTPURL(baseURL) {
				continue
			}
			envKey := stringField(section, "env_key")
			apiKey := firstNonEmptyString(
				stringField(section, "experimental_bearer_token"),
				stringField(authDoc, envKey),
				defaultAPIKey,
			)
			if apiKey == "" {
				continue
			}
			displayName := firstNonEmptyString(stringField(section, "name"), id)
			out = append(out, discoveredProvider{
				origin:       importOriginCodexCLI,
				originLabel:  "Codex CLI",
				name:         displayName,
				baseURL:      baseURL,
				apiKey:       apiKey,
				protocolHint: protocolOpenAI,
			})
		}
	}

	if len(out) == 0 {
		if baseURL := stringField(doc, "base_url"); looksLikeHTTPURL(baseURL) && defaultAPIKey != "" {
			out = append(out, discoveredProvider{
				origin:       importOriginCodexCLI,
				originLabel:  "Codex CLI",
				name:         "Codex CLI",
				baseURL:      baseURL,
				apiKey:       defaultAPIKey,
				protocolHint: protocolOpenAI,
			})
		}
	}

	return out, ""
}

func mapField(m map[string]any, key string) map[string]any {
	if m == nil {
		return nil
	}
	v, ok := m[key].(map[string]any)
	if !ok {
		return nil
	}
	return v
}

func stringField(m map[string]any, key string) string {
	if m == nil || key == "" {
		return ""
	}
	v, ok := m[key].(string)
	if !ok {
		return ""
	}
	return strings.TrimSpace(v)
}

func firstNonEmptyString(values ...string) string {
	for _, v := range values {
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			return trimmed
		}
	}
	return ""
}
