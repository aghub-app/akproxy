package desktop

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	coreauth "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
)

const (
	xaiDefaultBaseURL     = "https://api.x.ai/v1"
	copilotDefaultBaseURL = "https://api.individual.githubcopilot.com"
	expiredPastRFC3339    = "1970-01-01T00:00:00Z"
)

// LocalSubscriptionCandidate is a secret-free summary of one locally discovered
// OAuth subscription account that can be imported into akproxy.
type LocalSubscriptionCandidate struct {
	ID           string `json:"id"`
	ServiceID    string `json:"serviceId"`
	Provider     string `json:"provider"`
	Source       string `json:"source"`
	SourceLabel  string `json:"sourceLabel"`
	Label        string `json:"label"`
	Plan         string `json:"plan"`
	AlreadyAdded bool   `json:"alreadyAdded"`
}

// LocalSubscriptionScanResult reports detected local tools with importable OAuth
// subscriptions along with all secret-free subscription candidates.
// Only tools actually detected on this machine with >= 1 valid candidate appear in Origins.
type LocalSubscriptionScanResult struct {
	Found      bool                         `json:"found"`
	Origins    []LocalImportOrigin          `json:"origins"`
	Candidates []LocalSubscriptionCandidate `json:"candidates"`
	Warnings   []string                     `json:"warnings,omitempty"`
}

// LocalSubscriptionImportResult reports which selected candidates were imported or skipped.
type LocalSubscriptionImportResult struct {
	Imported []Account `json:"imported"`
	Skipped  []string  `json:"skipped"`
}

type stagedLocalSubscription struct {
	candidate        LocalSubscriptionCandidate
	fileName         string
	identityKey      string
	email            string
	accountID        string
	username         string
	subject          string
	organizationUUID string
	refreshToken     string
	payload          map[string]any
}

type localSubscriptionImportLocations struct {
	MagpieDir    string
	CCSwitchDir  string
	CodexAuth    string
	ClaudeCreds  string
	OpenCodeAuth string
}

func defaultLocalSubImportLocations() localSubscriptionImportLocations {
	home, err := os.UserHomeDir()
	if err != nil {
		return localSubscriptionImportLocations{}
	}
	ccSwitchDir := strings.TrimSpace(os.Getenv("CC_SWITCH_CONFIG_DIR"))
	if ccSwitchDir == "" {
		ccSwitchDir = filepath.Join(home, ".cc-switch")
	}
	codexDir := strings.TrimSpace(os.Getenv("CODEX_HOME"))
	if codexDir == "" {
		codexDir = filepath.Join(home, ".codex")
	}
	claudeDir := strings.TrimSpace(os.Getenv("CLAUDE_CONFIG_DIR"))
	if claudeDir == "" {
		claudeDir = filepath.Join(home, ".claude")
	}
	xdgData := strings.TrimSpace(os.Getenv("XDG_DATA_HOME"))
	if xdgData == "" {
		xdgData = filepath.Join(home, ".local", "share")
	}
	return localSubscriptionImportLocations{
		MagpieDir:    filepath.Join(home, ".config", "magpie"),
		CCSwitchDir:  ccSwitchDir,
		CodexAuth:    filepath.Join(codexDir, "auth.json"),
		ClaudeCreds:  filepath.Join(claudeDir, ".credentials.json"),
		OpenCodeAuth: filepath.Join(xdgData, "opencode", "auth.json"),
	}
}

func (r *Runtime) resolveLocalSubImportLocations() localSubscriptionImportLocations {
	if r.localSubImportPaths != nil {
		return r.localSubImportPaths()
	}
	if strings.TrimSpace(r.magpieDir) != "" {
		return localSubscriptionImportLocations{MagpieDir: r.magpieDir}
	}
	return defaultLocalSubImportLocations()
}

type localSubscriptionScanner struct {
	id    string
	label string
	scan  func(loc localSubscriptionImportLocations) ([]stagedLocalSubscription, string, bool)
}

func builtinLocalSubscriptionScanners() []localSubscriptionScanner {
	// Note: Gemini CLI (~/.gemini/oauth_creds.json) is intentionally NOT scanned
	// because CLIProxyAPI v8 FileTokenStore ignores type:"gemini" and akproxy's
	// "gemini" service uses the "antigravity" provider whose OAuth client is
	// incompatible with Gemini CLI refresh tokens.
	return []localSubscriptionScanner{
		{
			id:    importOriginMagpie,
			label: "Magpie",
			scan:  scanMagpieSubscriptions,
		},
		{
			id:    importOriginCCSwitch,
			label: "CC-Switch",
			scan:  scanCCSwitchSubscriptions,
		},
		{
			id:    importOriginCodexCLI,
			label: "Codex CLI",
			scan:  scanCodexCLISubscriptions,
		},
		{
			id:    importOriginClaudeCode,
			label: "Claude Code",
			scan:  scanClaudeCodeSubscriptions,
		},
		{
			id:    importOriginOpenCode,
			label: "OpenCode",
			scan:  scanOpenCodeSubscriptions,
		},
	}
}

// ScanLocalSubscriptions scans detected local tools for compatible OAuth subscriptions,
// caching credentials in backend memory and returning only safe, secret-free candidate summaries.
// Only tools actually detected on this machine with >= 1 valid subscription candidate appear in Origins.
func (r *Runtime) ScanLocalSubscriptions() (LocalSubscriptionScanResult, error) {
	loc := r.resolveLocalSubImportLocations()
	existing, err := r.accountRecords()
	if err != nil {
		return LocalSubscriptionScanResult{}, err
	}

	result := LocalSubscriptionScanResult{
		Found:      false,
		Origins:    []LocalImportOrigin{},
		Candidates: []LocalSubscriptionCandidate{},
	}
	staged := make(map[string]stagedLocalSubscription)

	for _, scanner := range builtinLocalSubscriptionScanners() {
		items, warn, detected := scanner.scan(loc)
		if !detected {
			continue
		}
		if warn != "" {
			result.Warnings = append(result.Warnings, warn)
		}

		originCandidates := make([]LocalSubscriptionCandidate, 0, len(items))
		importableCount := 0
		for _, item := range items {
			item.candidate.Source = scanner.id
			item.candidate.SourceLabel = scanner.label
			if _, dup := staged[item.candidate.ID]; dup {
				continue
			}
			item.candidate.AlreadyAdded = isLocalAccountAlreadyAdded(item, existing)
			staged[item.candidate.ID] = item
			originCandidates = append(originCandidates, item.candidate)
			if !item.candidate.AlreadyAdded {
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
		result.Candidates = append(result.Candidates, originCandidates...)
	}

	result.Found = len(result.Origins) > 0

	r.importMu.Lock()
	r.importCache = staged
	r.importMu.Unlock()

	return result, nil
}

// ImportLocalSubscriptions persists the selected previously-scanned candidates into akproxy's
// auth directory without overwriting existing accounts or modifying config.yaml / sources.json.
func (r *Runtime) ImportLocalSubscriptions(ids []string) (LocalSubscriptionImportResult, error) {
	cleanIDs := make([]string, 0, len(ids))
	seen := make(map[string]bool, len(ids))
	for _, raw := range ids {
		id := strings.TrimSpace(raw)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		cleanIDs = append(cleanIDs, id)
	}
	if len(cleanIDs) == 0 {
		return LocalSubscriptionImportResult{}, NewAppError(ErrCodeInvalidAccount, "请先选择要导入的账号", "", map[string]string{"reason": "empty_import"})
	}

	r.importMu.Lock()
	selected := make([]stagedLocalSubscription, 0, len(cleanIDs))
	for _, id := range cleanIDs {
		item, ok := r.importCache[id]
		if !ok {
			r.importMu.Unlock()
			return LocalSubscriptionImportResult{}, NewAppError(ErrCodeNotFound, "本地扫描结果已过期，请重新扫描", "", map[string]string{"resource": "local_scan"})
		}
		selected = append(selected, item)
	}
	r.importMu.Unlock()

	if err := os.MkdirAll(r.paths.Auth, 0o700); err != nil {
		return LocalSubscriptionImportResult{}, WrapAppError(ErrCodeConfigWrite, "创建账号目录失败", "", map[string]string{"resource": "auth_dir"}, err)
	}

	existing, err := r.accountRecords()
	if err != nil {
		return LocalSubscriptionImportResult{}, err
	}

	result := LocalSubscriptionImportResult{
		Imported: []Account{},
		Skipped:  []string{},
	}

	for _, item := range selected {
		if isLocalAccountAlreadyAdded(item, existing) {
			result.Skipped = append(result.Skipped, item.candidate.ID)
			continue
		}
		writtenName, err := writeAuthFileExclusive(r.paths.Auth, item.fileName, item.candidate.ID, item.payload)
		if err != nil {
			var appErr *AppError
			if errors.As(err, &appErr) {
				return result, appErr
			}
			return result, WrapAppError(ErrCodeConfigWrite, "写入账号文件失败", "", map[string]string{"resource": "auth_file"}, err)
		}
		result.Imported = append(result.Imported, Account{
			ID:       writtenName,
			Provider: item.candidate.Provider,
			Label:    item.candidate.Label,
		})
		existing = append(existing, &coreauth.Auth{
			ID:       writtenName,
			Provider: item.candidate.Provider,
			Label:    item.candidate.Label,
			Metadata: item.payload,
		})

		r.importMu.Lock()
		if cached, ok := r.importCache[item.candidate.ID]; ok {
			cached.candidate.AlreadyAdded = true
			r.importCache[item.candidate.ID] = cached
		}
		r.importMu.Unlock()
	}

	if len(result.Imported) > 0 {
		r.mu.Lock()
		manager, running := r.coreAuth, r.running
		r.mu.Unlock()
		if running && manager != nil {
			_ = manager.Load(context.Background())
		}
	}

	return result, nil
}

// --- Magpie subscription scanner (~/.config/magpie/logins.json + plugin-auth.json) ---

type magpieLoginEntry struct {
	ID      string            `json:"id"`
	Agent   string            `json:"agent"`
	User    string            `json:"user"`
	Plan    string            `json:"plan"`
	Seen    string            `json:"seen"`
	Renewed string            `json:"renewed"`
	Home    string            `json:"home"`
	Auth    *magpieInlineAuth `json:"auth"`
}

type magpieInlineAuth struct {
	AuthMode    string             `json:"auth_mode"`
	LastRefresh string             `json:"last_refresh"`
	Tokens      *magpieCodexTokens `json:"tokens"`
}

type magpieCodexTokens struct {
	IDToken      string `json:"id_token"`
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	AccountID    string `json:"account_id"`
}

type magpiePluginAuth struct {
	Type      string `json:"type"`
	Access    string `json:"access"`
	Refresh   string `json:"refresh"`
	Expires   int64  `json:"expires"`
	AccountID string `json:"accountId"`
	Email     string `json:"email"`
}

func scanMagpieSubscriptions(loc localSubscriptionImportLocations) ([]stagedLocalSubscription, string, bool) {
	if strings.TrimSpace(loc.MagpieDir) == "" {
		return nil, "", false
	}
	loginsPath := filepath.Join(loc.MagpieDir, "logins.json")
	if !fileExists(loginsPath) {
		return nil, "", false
	}
	rawLogins, err := os.ReadFile(loginsPath)
	if err != nil {
		return nil, "无法读取 Magpie 登录配置", true
	}
	var entries []magpieLoginEntry
	if err := json.Unmarshal(rawLogins, &entries); err != nil {
		return nil, "解析 Magpie 登录配置失败", true
	}

	pluginAuth := make(map[string]magpiePluginAuth)
	if rawPlugin, err := os.ReadFile(filepath.Join(loc.MagpieDir, "plugin-auth.json")); err == nil && len(rawPlugin) > 0 {
		_ = json.Unmarshal(rawPlugin, &pluginAuth)
	}

	out := make([]stagedLocalSubscription, 0, len(entries))
	for _, entry := range entries {
		agent := strings.ToLower(strings.TrimSpace(entry.Agent))
		switch agent {
		case "codex":
			if item, ok := convertMagpieCodex(entry); ok {
				out = append(out, item)
			}
		case "plugin:grok", "grok", "xai":
			if item, ok := convertMagpieGrok(entry, pluginAuth); ok {
				out = append(out, item)
			}
		}
	}
	return out, "", true
}

func convertMagpieCodex(entry magpieLoginEntry) (stagedLocalSubscription, bool) {
	if entry.Auth == nil || entry.Auth.Tokens == nil {
		return stagedLocalSubscription{}, false
	}
	tokens := entry.Auth.Tokens
	accessToken := strings.TrimSpace(tokens.AccessToken)
	refreshToken := strings.TrimSpace(tokens.RefreshToken)
	if accessToken == "" || refreshToken == "" {
		return stagedLocalSubscription{}, false
	}
	return buildCodexSubscription(codexSubInput{
		source:       importOriginMagpie,
		sourceLabel:  "Magpie",
		idToken:      tokens.IDToken,
		accessToken:  accessToken,
		refreshToken: refreshToken,
		accountID:    tokens.AccountID,
		email:        entry.User,
		plan:         entry.Plan,
		lastRefresh:  firstNonEmpty(entry.Auth.LastRefresh, entry.Renewed, entry.Seen),
	})
}

func convertMagpieGrok(entry magpieLoginEntry, pluginAuth map[string]magpiePluginAuth) (stagedLocalSubscription, bool) {
	key := strings.TrimSpace(entry.Home)
	if key == "" {
		key = "grok"
	}
	pa, ok := pluginAuth[key]
	if !ok || !strings.EqualFold(strings.TrimSpace(pa.Type), "oauth") {
		return stagedLocalSubscription{}, false
	}
	accessToken := strings.TrimSpace(pa.Access)
	refreshToken := strings.TrimSpace(pa.Refresh)
	if accessToken == "" || refreshToken == "" {
		return stagedLocalSubscription{}, false
	}
	return buildXaiSubscription(xaiSubInput{
		source:       importOriginMagpie,
		sourceLabel:  "Magpie",
		accessToken:  accessToken,
		refreshToken: refreshToken,
		subject:      pa.AccountID,
		email:        firstNonEmpty(pa.Email, entry.User),
		plan:         entry.Plan,
		expires:      pa.Expires,
		lastRefresh:  firstNonEmpty(entry.Renewed, entry.Seen),
	})
}

// --- CC-Switch OAuth subscription scanner (~/.cc-switch/*_auth.json) ---

type ccSwitchCodexOAuthStore struct {
	Version  int                                `json:"version"`
	Accounts map[string]ccSwitchCodexOAuthEntry `json:"accounts"`
}

type ccSwitchCodexOAuthEntry struct {
	AccountID              string `json:"account_id"`
	ChatGPTAccountID       string `json:"chatgpt_account_id"`
	Email                  string `json:"email"`
	RefreshToken           string `json:"refresh_token"`
	AuthenticatedAt        int64  `json:"authenticated_at"`
	IDToken                string `json:"id_token"`
	TokenUpdatedAtMs       int64  `json:"token_updated_at_ms"`
	AccessToken            string `json:"access_token"`
	AccessTokenExpiresAtMs int64  `json:"access_token_expires_at_ms"`
}

type ccSwitchXaiOAuthStore struct {
	Version  int                              `json:"version"`
	Accounts map[string]ccSwitchXaiOAuthEntry `json:"accounts"`
}

type ccSwitchXaiOAuthEntry struct {
	AccountID       string `json:"account_id"`
	Login           string `json:"login"`
	RefreshToken    string `json:"refresh_token"`
	AuthenticatedAt int64  `json:"authenticated_at"`
	RequiresReauth  bool   `json:"requires_reauth"`
}

type ccSwitchCopilotAuthStore struct {
	Version         int                               `json:"version"`
	GithubToken     string                            `json:"github_token"`
	AuthenticatedAt int64                             `json:"authenticated_at"`
	Accounts        map[string]ccSwitchCopilotAccount `json:"accounts"`
}

type ccSwitchCopilotAccount struct {
	GithubToken     string `json:"github_token"`
	AuthenticatedAt int64  `json:"authenticated_at"`
	GithubDomain    string `json:"github_domain"`
	User            *struct {
		Login string `json:"login"`
		ID    int64  `json:"id"`
	} `json:"user"`
}

func scanCCSwitchSubscriptions(loc localSubscriptionImportLocations) ([]stagedLocalSubscription, string, bool) {
	if strings.TrimSpace(loc.CCSwitchDir) == "" {
		return nil, "", false
	}
	codexPath := filepath.Join(loc.CCSwitchDir, "codex_oauth_auth.json")
	xaiPath := filepath.Join(loc.CCSwitchDir, "xai_oauth_auth.json")
	copilotPath := filepath.Join(loc.CCSwitchDir, "copilot_auth.json")

	hasCodex := fileExists(codexPath)
	hasXai := fileExists(xaiPath)
	hasCopilot := fileExists(copilotPath)
	if !hasCodex && !hasXai && !hasCopilot {
		return nil, "", false
	}

	var out []stagedLocalSubscription
	var warnings []string

	if hasCodex {
		raw, err := os.ReadFile(codexPath)
		if err != nil {
			warnings = append(warnings, "无法读取 CC-Switch Codex 认证文件")
		} else {
			var store ccSwitchCodexOAuthStore
			if err := json.Unmarshal(raw, &store); err != nil {
				warnings = append(warnings, "解析 CC-Switch Codex 认证文件失败")
			} else {
				keys := sortedMapKeys(store.Accounts)
				for _, k := range keys {
					acct := store.Accounts[k]
					if strings.TrimSpace(acct.RefreshToken) == "" {
						continue
					}
					item, ok := buildCodexSubscription(codexSubInput{
						source:       importOriginCCSwitch,
						sourceLabel:  "CC-Switch",
						idToken:      acct.IDToken,
						accessToken:  acct.AccessToken,
						refreshToken: acct.RefreshToken,
						accountID:    firstNonEmpty(acct.ChatGPTAccountID, acct.AccountID, k),
						email:        acct.Email,
						expires:      acct.AccessTokenExpiresAtMs,
						lastRefresh:  firstNonEmpty(unixToRFC3339(acct.TokenUpdatedAtMs), unixToRFC3339(acct.AuthenticatedAt)),
					})
					if ok {
						out = append(out, item)
					}
				}
			}
		}
	}

	if hasXai {
		raw, err := os.ReadFile(xaiPath)
		if err != nil {
			warnings = append(warnings, "无法读取 CC-Switch xAI 认证文件")
		} else {
			var store ccSwitchXaiOAuthStore
			if err := json.Unmarshal(raw, &store); err != nil {
				warnings = append(warnings, "解析 CC-Switch xAI 认证文件失败")
			} else {
				keys := sortedMapKeys(store.Accounts)
				for _, k := range keys {
					acct := store.Accounts[k]
					if acct.RequiresReauth || strings.TrimSpace(acct.RefreshToken) == "" {
						continue
					}
					login := strings.TrimSpace(acct.Login)
					email := ""
					if strings.Contains(login, "@") {
						email = login
					}
					item, ok := buildXaiSubscription(xaiSubInput{
						source:       importOriginCCSwitch,
						sourceLabel:  "CC-Switch",
						refreshToken: acct.RefreshToken,
						subject:      firstNonEmpty(acct.AccountID, k),
						email:        email,
						label:        login,
						lastRefresh:  unixToRFC3339(acct.AuthenticatedAt),
					})
					if ok {
						out = append(out, item)
					}
				}
			}
		}
	}

	if hasCopilot {
		raw, err := os.ReadFile(copilotPath)
		if err != nil {
			warnings = append(warnings, "无法读取 CC-Switch Copilot 认证文件")
		} else {
			var store ccSwitchCopilotAuthStore
			if err := json.Unmarshal(raw, &store); err != nil {
				warnings = append(warnings, "解析 CC-Switch Copilot 认证文件失败")
			} else if len(store.Accounts) > 0 {
				keys := sortedMapKeys(store.Accounts)
				for _, k := range keys {
					acct := store.Accounts[k]
					domain := strings.ToLower(strings.TrimSpace(acct.GithubDomain))
					if domain != "" && domain != "github.com" {
						continue
					}
					var accountID, username string
					if acct.User != nil {
						if acct.User.ID > 0 {
							accountID = strconv.FormatInt(acct.User.ID, 10)
						}
						username = strings.TrimSpace(acct.User.Login)
					}
					if accountID == "" {
						accountID = strings.TrimSpace(k)
					}
					item, ok := buildCopilotSubscription(copilotSubInput{
						source:      importOriginCCSwitch,
						sourceLabel: "CC-Switch",
						githubToken: acct.GithubToken,
						accountID:   accountID,
						username:    username,
					})
					if ok {
						out = append(out, item)
					}
				}
			} else if store.Version < 2 && strings.TrimSpace(store.GithubToken) != "" {
				item, ok := buildCopilotSubscription(copilotSubInput{
					source:      importOriginCCSwitch,
					sourceLabel: "CC-Switch",
					githubToken: store.GithubToken,
				})
				if ok {
					out = append(out, item)
				}
			}
		}
	}

	return out, strings.Join(warnings, "；"), true
}

// --- Codex CLI subscription scanner (~/.codex/auth.json) ---

func scanCodexCLISubscriptions(loc localSubscriptionImportLocations) ([]stagedLocalSubscription, string, bool) {
	if !fileExists(loc.CodexAuth) {
		return nil, "", false
	}
	raw, err := os.ReadFile(loc.CodexAuth)
	if err != nil {
		return nil, "无法读取 Codex CLI 认证文件", true
	}
	var authFile magpieInlineAuth
	if err := json.Unmarshal(raw, &authFile); err != nil {
		return nil, "解析 Codex CLI 认证文件失败", true
	}
	if authFile.Tokens == nil {
		return nil, "", true
	}
	accessToken := strings.TrimSpace(authFile.Tokens.AccessToken)
	refreshToken := strings.TrimSpace(authFile.Tokens.RefreshToken)
	if accessToken == "" || refreshToken == "" {
		return nil, "", true
	}
	item, ok := buildCodexSubscription(codexSubInput{
		source:       importOriginCodexCLI,
		sourceLabel:  "Codex CLI",
		idToken:      authFile.Tokens.IDToken,
		accessToken:  accessToken,
		refreshToken: refreshToken,
		accountID:    authFile.Tokens.AccountID,
		lastRefresh:  authFile.LastRefresh,
	})
	if !ok {
		return nil, "", true
	}
	return []stagedLocalSubscription{item}, "", true
}

// --- Claude Code subscription scanner (~/.claude/.credentials.json) ---

type claudeCodeCredentialsFile struct {
	ClaudeAIOAuth *struct {
		AccessToken      string   `json:"accessToken"`
		RefreshToken     string   `json:"refreshToken"`
		ExpiresAt        int64    `json:"expiresAt"`
		Scopes           []string `json:"scopes"`
		SubscriptionType string   `json:"subscriptionType"`
		RateLimitTier    string   `json:"rateLimitTier"`
	} `json:"claudeAiOauth"`
	OrganizationUUID string `json:"organizationUuid"`
	Email            string `json:"email"`
}

func scanClaudeCodeSubscriptions(loc localSubscriptionImportLocations) ([]stagedLocalSubscription, string, bool) {
	if !fileExists(loc.ClaudeCreds) {
		return nil, "", false
	}
	raw, err := os.ReadFile(loc.ClaudeCreds)
	if err != nil {
		return nil, "无法读取 Claude Code 凭据文件", true
	}
	var creds claudeCodeCredentialsFile
	if err := json.Unmarshal(raw, &creds); err != nil {
		return nil, "解析 Claude Code 凭据文件失败", true
	}
	if creds.ClaudeAIOAuth == nil {
		return nil, "", true
	}
	item, ok := buildClaudeSubscription(claudeSubInput{
		source:           importOriginClaudeCode,
		sourceLabel:      "Claude Code",
		accessToken:      creds.ClaudeAIOAuth.AccessToken,
		refreshToken:     creds.ClaudeAIOAuth.RefreshToken,
		expiresAt:        creds.ClaudeAIOAuth.ExpiresAt,
		email:            creds.Email,
		organizationUUID: creds.OrganizationUUID,
		subscriptionType: creds.ClaudeAIOAuth.SubscriptionType,
		rateLimitTier:    creds.ClaudeAIOAuth.RateLimitTier,
	})
	if !ok {
		return nil, "", true
	}
	return []stagedLocalSubscription{item}, "", true
}

// --- OpenCode OAuth subscription scanner (~/.local/share/opencode/auth.json) ---

type openCodeOAuthEntry struct {
	Type      string `json:"type"`
	Access    string `json:"access"`
	Token     string `json:"token"`
	Refresh   string `json:"refresh"`
	Expires   int64  `json:"expires"`
	ExpiresAt int64  `json:"expiresAt"`
	AccountID string `json:"accountId"`
	Email     string `json:"email"`
}

func scanOpenCodeSubscriptions(loc localSubscriptionImportLocations) ([]stagedLocalSubscription, string, bool) {
	if !fileExists(loc.OpenCodeAuth) {
		return nil, "", false
	}
	raw, err := os.ReadFile(loc.OpenCodeAuth)
	if err != nil {
		return nil, "无法读取 OpenCode 认证文件", true
	}
	var entries map[string]openCodeOAuthEntry
	if err := json.Unmarshal(raw, &entries); err != nil {
		return nil, "解析 OpenCode 认证文件失败", true
	}

	keys := sortedMapKeys(entries)
	var out []stagedLocalSubscription
	for _, k := range keys {
		entry := entries[k]
		if !strings.EqualFold(strings.TrimSpace(entry.Type), "oauth") {
			continue
		}
		access := firstNonEmpty(entry.Access, entry.Token)
		refresh := strings.TrimSpace(entry.Refresh)
		expires := entry.Expires
		if expires == 0 {
			expires = entry.ExpiresAt
		}

		switch strings.ToLower(strings.TrimSpace(k)) {
		case "openai", "codex", "chatgpt":
			if refresh == "" || (access == "" && strings.TrimSpace(entry.AccountID) == "") {
				continue
			}
			if item, ok := buildCodexSubscription(codexSubInput{
				source:       importOriginOpenCode,
				sourceLabel:  "OpenCode",
				accessToken:  access,
				refreshToken: refresh,
				accountID:    entry.AccountID,
				email:        entry.Email,
				expires:      expires,
			}); ok {
				out = append(out, item)
			}
		case "anthropic", "claude":
			if item, ok := buildClaudeSubscription(claudeSubInput{
				source:       importOriginOpenCode,
				sourceLabel:  "OpenCode",
				accessToken:  access,
				refreshToken: refresh,
				expiresAt:    expires,
				email:        entry.Email,
			}); ok {
				out = append(out, item)
			}
		case "xai", "grok":
			if access == "" || refresh == "" {
				continue
			}
			if item, ok := buildXaiSubscription(xaiSubInput{
				source:       importOriginOpenCode,
				sourceLabel:  "OpenCode",
				accessToken:  access,
				refreshToken: refresh,
				subject:      entry.AccountID,
				email:        entry.Email,
				expires:      expires,
			}); ok {
				out = append(out, item)
			}
		case "github-copilot", "copilot":
			ghToken := firstNonEmpty(refresh, access)
			if item, ok := buildCopilotSubscription(copilotSubInput{
				source:      importOriginOpenCode,
				sourceLabel: "OpenCode",
				githubToken: ghToken,
				accountID:   entry.AccountID,
				username:    entry.Email,
			}); ok {
				out = append(out, item)
			}
		}
	}

	return out, "", true
}

// --- Shared subscription builders ---

type codexSubInput struct {
	source       string
	sourceLabel  string
	idToken      string
	accessToken  string
	refreshToken string
	accountID    string
	email        string
	plan         string
	expires      int64
	lastRefresh  string
}

func buildCodexSubscription(in codexSubInput) (stagedLocalSubscription, bool) {
	refreshToken := strings.TrimSpace(in.refreshToken)
	if refreshToken == "" {
		return stagedLocalSubscription{}, false
	}
	accessToken := strings.TrimSpace(in.accessToken)
	idToken := strings.TrimSpace(in.idToken)

	idClaims := parseJWTClaimsMap(idToken)
	accessClaims := parseJWTClaimsMap(accessToken)
	authInfo, _ := idClaims["https://api.openai.com/auth"].(map[string]any)
	if authInfo == nil {
		authInfo, _ = accessClaims["https://api.openai.com/auth"].(map[string]any)
	}

	email := firstNonEmpty(
		jwtString(idClaims, "email"),
		jwtString(accessClaims, "email"),
		strings.TrimSpace(in.email),
	)
	accountID := firstNonEmpty(
		strings.TrimSpace(in.accountID),
		jwtString(authInfo, "chatgpt_account_id"),
	)
	planType := firstNonEmpty(
		jwtString(authInfo, "chatgpt_plan_type"),
		strings.TrimSpace(in.plan),
		"free",
	)
	expired := firstNonEmpty(
		unixToRFC3339(in.expires),
		jwtExpiryRFC3339(accessClaims),
		jwtExpiryRFC3339(idClaims),
	)
	if accessToken == "" && expired == "" {
		expired = expiredPastRFC3339
	}
	lastRefresh := firstNonEmpty(
		strings.TrimSpace(in.lastRefresh),
		time.Now().UTC().Format(time.RFC3339),
	)

	var identityKey string
	switch {
	case accountID != "":
		identityKey = "codex:acct:" + strings.ToLower(accountID)
	case email != "":
		identityKey = "codex:email:" + strings.ToLower(email)
	default:
		return stagedLocalSubscription{}, false
	}

	label := firstNonEmpty(email, accountID, "Codex")
	fileName := codexCredentialFileName(email, planType, accountID)
	candidateID := deterministicCandidateID(in.source, codexProviderName, identityKey)

	payload := map[string]any{
		"type":          codexProviderName,
		"id_token":      idToken,
		"access_token":  accessToken,
		"refresh_token": refreshToken,
		"account_id":    accountID,
		"email":         email,
		"plan_type":     planType,
		"expired":       expired,
		"last_refresh":  lastRefresh,
	}

	return stagedLocalSubscription{
		candidate: LocalSubscriptionCandidate{
			ID:          candidateID,
			ServiceID:   codexProviderName,
			Provider:    codexProviderName,
			Source:      in.source,
			SourceLabel: in.sourceLabel,
			Label:       label,
			Plan:        codexPlanName(planType),
		},
		fileName:     fileName,
		identityKey:  identityKey,
		email:        email,
		accountID:    accountID,
		refreshToken: refreshToken,
		payload:      payload,
	}, true
}

type xaiSubInput struct {
	source       string
	sourceLabel  string
	accessToken  string
	refreshToken string
	subject      string
	email        string
	label        string
	plan         string
	expires      int64
	lastRefresh  string
}

func buildXaiSubscription(in xaiSubInput) (stagedLocalSubscription, bool) {
	refreshToken := strings.TrimSpace(in.refreshToken)
	if refreshToken == "" {
		return stagedLocalSubscription{}, false
	}
	accessToken := strings.TrimSpace(in.accessToken)
	accessClaims := parseJWTClaimsMap(accessToken)
	if iss := jwtString(accessClaims, "iss"); iss != "" && !isXAIHost(iss) {
		return stagedLocalSubscription{}, false
	}

	subject := firstNonEmpty(
		jwtString(accessClaims, "sub"),
		strings.TrimSpace(in.subject),
	)
	email := firstNonEmpty(
		jwtString(accessClaims, "email"),
		strings.TrimSpace(in.email),
	)
	expired := firstNonEmpty(
		unixToRFC3339(in.expires),
		jwtExpiryRFC3339(accessClaims),
	)
	if accessToken == "" && expired == "" {
		expired = expiredPastRFC3339
	}
	lastRefresh := firstNonEmpty(
		strings.TrimSpace(in.lastRefresh),
		time.Now().UTC().Format(time.RFC3339),
	)

	var identityKey string
	switch {
	case subject != "":
		identityKey = "xai:sub:" + strings.ToLower(subject)
	case email != "":
		identityKey = "xai:email:" + strings.ToLower(email)
	default:
		return stagedLocalSubscription{}, false
	}

	label := firstNonEmpty(email, strings.TrimSpace(in.label), subject, "xAI")
	fileName := xaiCredentialFileName(email, subject)
	candidateID := deterministicCandidateID(in.source, "grok", identityKey)

	payload := map[string]any{
		"type":          "xai",
		"auth_kind":     "oauth",
		"access_token":  accessToken,
		"refresh_token": refreshToken,
		"token_type":    "Bearer",
		"base_url":      xaiDefaultBaseURL,
		"last_refresh":  lastRefresh,
	}
	if expired != "" {
		payload["expired"] = expired
	}
	if email != "" {
		payload["email"] = email
	}
	if subject != "" {
		payload["sub"] = subject
	}

	return stagedLocalSubscription{
		candidate: LocalSubscriptionCandidate{
			ID:          candidateID,
			ServiceID:   "grok",
			Provider:    "xai",
			Source:      in.source,
			SourceLabel: in.sourceLabel,
			Label:       label,
			Plan:        strings.TrimSpace(in.plan),
		},
		fileName:     fileName,
		identityKey:  identityKey,
		email:        email,
		subject:      subject,
		refreshToken: refreshToken,
		payload:      payload,
	}, true
}

type copilotSubInput struct {
	source      string
	sourceLabel string
	githubToken string
	accountID   string
	username    string
}

func buildCopilotSubscription(in copilotSubInput) (stagedLocalSubscription, bool) {
	ghToken := strings.TrimSpace(in.githubToken)
	if ghToken == "" {
		return stagedLocalSubscription{}, false
	}
	accountID := strings.TrimSpace(in.accountID)
	username := strings.TrimSpace(in.username)

	var identityKey string
	switch {
	case accountID != "":
		identityKey = "copilot:acct:" + strings.ToLower(accountID)
	case username != "":
		identityKey = "copilot:user:" + strings.ToLower(username)
	default:
		sum := sha256.Sum256([]byte("copilot-token\x00" + ghToken))
		identityKey = "copilot:tok:" + hex.EncodeToString(sum[:8])
	}

	label := firstNonEmpty(username, accountID, "GitHub Copilot")
	fileName := copilotCredentialFileName(accountID, username, identityKey)
	candidateID := deterministicCandidateID(in.source, "copilot", identityKey)

	payload := map[string]any{
		"type":          "copilot",
		"auth_kind":     "oauth",
		"account_id":    accountID,
		"username":      username,
		"access_token":  "",
		"refresh_token": ghToken,
		"base_url":      copilotDefaultBaseURL,
		"expired":       expiredPastRFC3339,
	}

	return stagedLocalSubscription{
		candidate: LocalSubscriptionCandidate{
			ID:          candidateID,
			ServiceID:   "copilot",
			Provider:    "copilot",
			Source:      in.source,
			SourceLabel: in.sourceLabel,
			Label:       label,
		},
		fileName:     fileName,
		identityKey:  identityKey,
		accountID:    accountID,
		username:     username,
		refreshToken: ghToken,
		payload:      payload,
	}, true
}

type claudeSubInput struct {
	source           string
	sourceLabel      string
	accessToken      string
	refreshToken     string
	expiresAt        int64
	email            string
	organizationUUID string
	subscriptionType string
	rateLimitTier    string
}

func buildClaudeSubscription(in claudeSubInput) (stagedLocalSubscription, bool) {
	accessToken := strings.TrimSpace(in.accessToken)
	refreshToken := strings.TrimSpace(in.refreshToken)
	if accessToken == "" || refreshToken == "" {
		return stagedLocalSubscription{}, false
	}

	email := strings.TrimSpace(in.email)
	orgUUID := strings.TrimSpace(in.organizationUUID)
	expired := unixToRFC3339(in.expiresAt)
	lastRefresh := time.Now().UTC().Format(time.RFC3339)

	var identityKey string
	switch {
	case orgUUID != "":
		identityKey = "claude:org:" + strings.ToLower(orgUUID)
	case email != "":
		identityKey = "claude:email:" + strings.ToLower(email)
	default:
		sum := sha256.Sum256([]byte("claude-refresh\x00" + refreshToken))
		identityKey = "claude:tok:" + hex.EncodeToString(sum[:8])
	}

	plan := formatClaudePlan(in.subscriptionType, in.rateLimitTier)
	label := firstNonEmpty(email, in.sourceLabel, "Claude")
	fileName := claudeCredentialFileName(email, orgUUID, identityKey)
	candidateID := deterministicCandidateID(in.source, "claude", identityKey)

	payload := map[string]any{
		"type":          "claude",
		"access_token":  accessToken,
		"refresh_token": refreshToken,
		"last_refresh":  lastRefresh,
	}
	if expired != "" {
		payload["expired"] = expired
	}
	if email != "" {
		payload["email"] = email
	}
	if orgUUID != "" {
		payload["organization_uuid"] = orgUUID
	}
	if tier := strings.TrimSpace(in.rateLimitTier); tier != "" {
		payload["rate_limit_tier"] = tier
	}

	return stagedLocalSubscription{
		candidate: LocalSubscriptionCandidate{
			ID:          candidateID,
			ServiceID:   "claude",
			Provider:    "claude",
			Source:      in.source,
			SourceLabel: in.sourceLabel,
			Label:       label,
			Plan:        plan,
		},
		fileName:         fileName,
		identityKey:      identityKey,
		email:            email,
		organizationUUID: orgUUID,
		refreshToken:     refreshToken,
		payload:          payload,
	}, true
}

func formatClaudePlan(subscriptionType, rateLimitTier string) string {
	sub := strings.ToLower(strings.TrimSpace(subscriptionType))
	switch sub {
	case "max":
		if strings.Contains(strings.ToLower(rateLimitTier), "20x") {
			return "Max 20x"
		}
		if strings.Contains(strings.ToLower(rateLimitTier), "5x") {
			return "Max 5x"
		}
		return "Max"
	case "pro":
		return "Pro"
	case "team":
		return "Team"
	case "enterprise":
		return "Enterprise"
	default:
		return strings.TrimSpace(subscriptionType)
	}
}

func isLocalAccountAlreadyAdded(item stagedLocalSubscription, existing []*coreauth.Auth) bool {
	for _, record := range existing {
		if record == nil || !strings.EqualFold(record.Provider, item.candidate.Provider) {
			continue
		}
		if strings.EqualFold(record.ID, item.fileName) {
			return true
		}
		switch item.candidate.Provider {
		case codexProviderName:
			existingAccountID := metadataString(record.Metadata, "account_id")
			if item.accountID != "" && existingAccountID != "" {
				if strings.EqualFold(item.accountID, existingAccountID) {
					return true
				}
				continue
			}
			existingEmail := metadataString(record.Metadata, "email")
			if item.email != "" && existingEmail != "" && strings.EqualFold(item.email, existingEmail) {
				return true
			}
		case "xai":
			existingSub := metadataString(record.Metadata, "sub")
			if item.subject != "" && existingSub != "" && strings.EqualFold(item.subject, existingSub) {
				return true
			}
			existingEmail := metadataString(record.Metadata, "email")
			if item.email != "" && existingEmail != "" && strings.EqualFold(item.email, existingEmail) {
				return true
			}
		case "copilot":
			existingAccountID := metadataString(record.Metadata, "account_id")
			if item.accountID != "" && existingAccountID != "" && strings.EqualFold(item.accountID, existingAccountID) {
				return true
			}
			existingUser := metadataString(record.Metadata, "username")
			if item.username != "" && existingUser != "" && strings.EqualFold(item.username, existingUser) {
				return true
			}
			existingRefresh := metadataString(record.Metadata, "refresh_token")
			if item.refreshToken != "" && existingRefresh != "" && item.refreshToken == existingRefresh {
				return true
			}
		case "claude":
			existingOrg := metadataString(record.Metadata, "organization_uuid")
			if item.organizationUUID != "" && existingOrg != "" && strings.EqualFold(item.organizationUUID, existingOrg) {
				return true
			}
			existingEmail := metadataString(record.Metadata, "email")
			if item.email != "" && existingEmail != "" && strings.EqualFold(item.email, existingEmail) {
				return true
			}
			existingRefresh := metadataString(record.Metadata, "refresh_token")
			if item.refreshToken != "" && existingRefresh != "" && item.refreshToken == existingRefresh {
				return true
			}
		}
	}
	return false
}

func writeAuthFileExclusive(authDir, baseName, candidateID string, payload map[string]any) (string, error) {
	baseName = strings.TrimSpace(baseName)
	if baseName == "" || !filepath.IsLocal(baseName) || strings.ContainsAny(baseName, `/\`) {
		return "", NewAppError(ErrCodeInvalidAccount, "无效的账号文件名", "", map[string]string{"reason": "invalid_filename"})
	}
	raw, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return "", err
	}
	raw = append(raw, '\n')

	ext := filepath.Ext(baseName)
	stem := strings.TrimSuffix(baseName, ext)
	shortSuffix := candidateID
	if len(shortSuffix) > 8 {
		shortSuffix = shortSuffix[:8]
	}

	candidates := []string{baseName}
	for i := 0; i < 16; i++ {
		if i == 0 {
			candidates = append(candidates, fmt.Sprintf("%s-%s%s", stem, shortSuffix, ext))
		} else {
			candidates = append(candidates, fmt.Sprintf("%s-%s-%d%s", stem, shortSuffix, i, ext))
		}
	}

	for _, name := range candidates {
		fullPath := filepath.Join(authDir, name)
		f, err := os.OpenFile(fullPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			if errors.Is(err, os.ErrExist) {
				continue
			}
			return "", err
		}
		_, writeErr := f.Write(raw)
		closeErr := f.Close()
		if writeErr != nil {
			_ = os.Remove(fullPath)
			return "", writeErr
		}
		if closeErr != nil {
			_ = os.Remove(fullPath)
			return "", closeErr
		}
		return name, nil
	}
	return "", NewAppError(ErrCodeDuplicateSource, "目标账号文件已存在", "", map[string]string{"kind": "account_file"})
}

func deterministicCandidateID(source, serviceID, identityKey string) string {
	sum := sha256.Sum256([]byte(source + "\x00" + serviceID + "\x00" + identityKey))
	return hex.EncodeToString(sum[:8])
}

func codexCredentialFileName(email, planType, accountID string) string {
	cleanEmail := sanitizeAuthFileSegment(strings.ToLower(strings.TrimSpace(email)))
	if cleanEmail == "" {
		cleanEmail = "account"
	}
	plan := normalizePlanSegment(planType)
	hashAccountID := ""
	if trimmed := strings.TrimSpace(accountID); trimmed != "" {
		digest := sha256.Sum256([]byte(trimmed))
		hashAccountID = hex.EncodeToString(digest[:])[:8]
	}
	if hashAccountID != "" {
		if plan == "" {
			return fmt.Sprintf("codex-%s-%s.json", hashAccountID, cleanEmail)
		}
		return fmt.Sprintf("codex-%s-%s-%s.json", hashAccountID, cleanEmail, plan)
	}
	if plan == "" {
		return fmt.Sprintf("codex-%s.json", cleanEmail)
	}
	return fmt.Sprintf("codex-%s-%s.json", cleanEmail, plan)
}

func xaiCredentialFileName(email, subject string) string {
	if cleanEmail := strings.TrimSpace(email); cleanEmail != "" {
		normalized := strings.ToLower(cleanEmail)
		sanitized := sanitizeAuthFileSegment(normalized)
		if sanitized == "" {
			sanitized = "account"
		}
		if len(sanitized) > 120 {
			sanitized = sanitized[:120]
		}
		digest := sha256.Sum256([]byte("email\x00" + normalized))
		return fmt.Sprintf("xai-%s-%s.json", sanitized, hex.EncodeToString(digest[:8]))
	}
	cleanSub := strings.TrimSpace(subject)
	sanitized := sanitizeAuthFileSegment(cleanSub)
	if sanitized == "" {
		sanitized = "account"
	}
	if len(sanitized) > 120 {
		sanitized = sanitized[:120]
	}
	digest := sha256.Sum256([]byte("subject\x00" + cleanSub))
	return fmt.Sprintf("xai-%s-%s.json", sanitized, hex.EncodeToString(digest[:8]))
}

func copilotCredentialFileName(accountID, username, identityKey string) string {
	if cleanID := sanitizeAuthFileSegment(accountID); cleanID != "" {
		return fmt.Sprintf("copilot-%s.json", cleanID)
	}
	if cleanUser := sanitizeAuthFileSegment(strings.ToLower(username)); cleanUser != "" {
		return fmt.Sprintf("copilot-%s.json", cleanUser)
	}
	digest := sha256.Sum256([]byte(identityKey))
	return fmt.Sprintf("copilot-%s.json", hex.EncodeToString(digest[:6]))
}

func claudeCredentialFileName(email, orgUUID, identityKey string) string {
	cleanEmail := sanitizeAuthFileSegment(strings.ToLower(strings.TrimSpace(email)))
	hashSeed := strings.TrimSpace(orgUUID)
	if hashSeed == "" {
		hashSeed = identityKey
	}
	digest := sha256.Sum256([]byte(hashSeed))
	shortHash := hex.EncodeToString(digest[:4])
	if cleanEmail != "" {
		return fmt.Sprintf("claude-%s-%s.json", shortHash, cleanEmail)
	}
	return fmt.Sprintf("claude-%s.json", shortHash)
}

func sanitizeAuthFileSegment(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	var b strings.Builder
	for _, r := range value {
		switch {
		case r >= 'a' && r <= 'z':
			b.WriteRune(r)
		case r >= 'A' && r <= 'Z':
			b.WriteRune(r)
		case r >= '0' && r <= '9':
			b.WriteRune(r)
		case r == '@' || r == '.' || r == '_' || r == '-':
			b.WriteRune(r)
		default:
			b.WriteRune('-')
		}
	}
	return strings.Trim(b.String(), "-")
}

func normalizePlanSegment(planType string) string {
	parts := strings.FieldsFunc(strings.TrimSpace(planType), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
	if len(parts) == 0 {
		return ""
	}
	for i, part := range parts {
		parts[i] = strings.ToLower(strings.TrimSpace(part))
	}
	return strings.Join(parts, "-")
}

func parseJWTClaimsMap(token string) map[string]any {
	parts := strings.Split(strings.TrimSpace(token), ".")
	if len(parts) != 3 {
		return nil
	}
	decoded, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		padded := parts[1]
		switch len(padded) % 4 {
		case 2:
			padded += "=="
		case 3:
			padded += "="
		}
		decoded, err = base64.URLEncoding.DecodeString(padded)
		if err != nil {
			return nil
		}
	}
	var claims map[string]any
	if err := json.Unmarshal(decoded, &claims); err != nil {
		return nil
	}
	return claims
}

func jwtString(claims map[string]any, key string) string {
	if claims == nil {
		return ""
	}
	value, _ := claims[key].(string)
	return strings.TrimSpace(value)
}

func jwtExpiryRFC3339(claims map[string]any) string {
	if claims == nil {
		return ""
	}
	raw, ok := claims["exp"]
	if !ok {
		return ""
	}
	switch v := raw.(type) {
	case float64:
		if v > 0 {
			return unixToRFC3339(int64(v))
		}
	case int64:
		if v > 0 {
			return unixToRFC3339(v)
		}
	}
	return ""
}

func unixToRFC3339(value int64) string {
	if value <= 0 {
		return ""
	}
	if value >= 1_000_000_000_000 {
		return time.UnixMilli(value).UTC().Format(time.RFC3339)
	}
	return time.Unix(value, 0).UTC().Format(time.RFC3339)
}

func isXAIHost(rawURL string) bool {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || parsed.Scheme != "https" {
		return false
	}
	host := strings.ToLower(strings.TrimSpace(parsed.Hostname()))
	return host == "x.ai" || strings.HasSuffix(host, ".x.ai")
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func sortedMapKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}
