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
	"strings"
	"time"
	"unicode"

	coreauth "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
)

const (
	localImportSourceMagpie = "magpie"
	xaiDefaultBaseURL       = "https://api.x.ai/v1"
)

// LocalSubscriptionCandidate is a secret-free summary of one locally discovered
// OAuth subscription account that can be imported into akproxy.
type LocalSubscriptionCandidate struct {
	ID           string `json:"id"`
	ServiceID    string `json:"serviceId"`
	Provider     string `json:"provider"`
	Source       string `json:"source"`
	Label        string `json:"label"`
	Plan         string `json:"plan"`
	AlreadyAdded bool   `json:"alreadyAdded"`
}

// LocalSubscriptionScanResult reports whether a local Magpie logins store was found
// along with all importable, secret-free subscription candidates.
type LocalSubscriptionScanResult struct {
	Found      bool                         `json:"found"`
	Candidates []LocalSubscriptionCandidate `json:"candidates"`
}

// LocalSubscriptionImportResult reports which selected candidates were imported or skipped.
type LocalSubscriptionImportResult struct {
	Imported []Account `json:"imported"`
	Skipped  []string  `json:"skipped"`
}

type stagedLocalSubscription struct {
	candidate   LocalSubscriptionCandidate
	fileName    string
	identityKey string
	email       string
	accountID   string
	subject     string
	payload     map[string]any
}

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

func (r *Runtime) resolveMagpieDir() (string, error) {
	if strings.TrimSpace(r.magpieDir) != "" {
		return r.magpieDir, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("无法定位用户目录: %w", err)
	}
	return filepath.Join(home, ".config", "magpie"), nil
}

// ScanLocalSubscriptions scans ~/.config/magpie/logins.json (and plugin-auth.json when present)
// for supported OAuth subscriptions, caching credentials in backend memory and returning only
// safe, secret-free candidate summaries.
func (r *Runtime) ScanLocalSubscriptions() (LocalSubscriptionScanResult, error) {
	dir, err := r.resolveMagpieDir()
	if err != nil {
		return LocalSubscriptionScanResult{}, err
	}
	loginsPath := filepath.Join(dir, "logins.json")
	rawLogins, err := os.ReadFile(loginsPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			r.importMu.Lock()
			r.importCache = nil
			r.importMu.Unlock()
			return LocalSubscriptionScanResult{Found: false, Candidates: []LocalSubscriptionCandidate{}}, nil
		}
		return LocalSubscriptionScanResult{}, fmt.Errorf("读取本地登录配置失败: %w", err)
	}

	var entries []magpieLoginEntry
	if err := json.Unmarshal(rawLogins, &entries); err != nil {
		return LocalSubscriptionScanResult{}, fmt.Errorf("解析本地登录配置失败")
	}

	pluginAuth := make(map[string]magpiePluginAuth)
	if rawPlugin, err := os.ReadFile(filepath.Join(dir, "plugin-auth.json")); err == nil && len(rawPlugin) > 0 {
		_ = json.Unmarshal(rawPlugin, &pluginAuth)
	}

	existing, err := r.accountRecords()
	if err != nil {
		return LocalSubscriptionScanResult{}, err
	}

	staged := make(map[string]stagedLocalSubscription)
	candidates := make([]LocalSubscriptionCandidate, 0, len(entries))

	for _, entry := range entries {
		item, ok := convertMagpieEntry(entry, pluginAuth)
		if !ok {
			continue
		}
		if _, dup := staged[item.candidate.ID]; dup {
			continue
		}
		item.candidate.AlreadyAdded = isLocalAccountAlreadyAdded(item, existing)
		staged[item.candidate.ID] = item
		candidates = append(candidates, item.candidate)
	}

	r.importMu.Lock()
	r.importCache = staged
	r.importMu.Unlock()

	return LocalSubscriptionScanResult{
		Found:      true,
		Candidates: candidates,
	}, nil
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
		return LocalSubscriptionImportResult{}, fmt.Errorf("请先选择要导入的账号")
	}

	r.importMu.Lock()
	selected := make([]stagedLocalSubscription, 0, len(cleanIDs))
	for _, id := range cleanIDs {
		item, ok := r.importCache[id]
		if !ok {
			r.importMu.Unlock()
			return LocalSubscriptionImportResult{}, fmt.Errorf("本地扫描结果已过期，请重新扫描")
		}
		selected = append(selected, item)
	}
	r.importMu.Unlock()

	if err := os.MkdirAll(r.paths.Auth, 0o700); err != nil {
		return LocalSubscriptionImportResult{}, fmt.Errorf("创建账号目录失败: %w", err)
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
			return result, fmt.Errorf("写入账号文件失败: %w", err)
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

func convertMagpieEntry(entry magpieLoginEntry, pluginAuth map[string]magpiePluginAuth) (stagedLocalSubscription, bool) {
	agent := strings.ToLower(strings.TrimSpace(entry.Agent))
	switch agent {
	case "codex":
		return convertMagpieCodex(entry)
	case "plugin:grok", "grok", "xai":
		return convertMagpieGrok(entry, pluginAuth)
	default:
		return stagedLocalSubscription{}, false
	}
}

func convertMagpieCodex(entry magpieLoginEntry) (stagedLocalSubscription, bool) {
	if entry.Auth == nil || entry.Auth.Tokens == nil {
		return stagedLocalSubscription{}, false
	}
	tokens := entry.Auth.Tokens
	accessToken := strings.TrimSpace(tokens.AccessToken)
	refreshToken := strings.TrimSpace(tokens.RefreshToken)
	idToken := strings.TrimSpace(tokens.IDToken)
	if accessToken == "" || refreshToken == "" {
		return stagedLocalSubscription{}, false
	}

	idClaims := parseJWTClaimsMap(idToken)
	accessClaims := parseJWTClaimsMap(accessToken)
	authInfo, _ := idClaims["https://api.openai.com/auth"].(map[string]any)

	email := firstNonEmpty(
		jwtString(idClaims, "email"),
		strings.TrimSpace(entry.User),
	)
	accountID := firstNonEmpty(
		strings.TrimSpace(tokens.AccountID),
		jwtString(authInfo, "chatgpt_account_id"),
	)
	planType := firstNonEmpty(
		jwtString(authInfo, "chatgpt_plan_type"),
		strings.TrimSpace(entry.Plan),
		"free",
	)
	expired := firstNonEmpty(
		jwtExpiryRFC3339(accessClaims),
		jwtExpiryRFC3339(idClaims),
	)
	lastRefresh := firstNonEmpty(
		strings.TrimSpace(entry.Auth.LastRefresh),
		strings.TrimSpace(entry.Renewed),
		strings.TrimSpace(entry.Seen),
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
	candidateID := deterministicCandidateID(localImportSourceMagpie, codexProviderName, identityKey)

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
			ID:        candidateID,
			ServiceID: codexProviderName,
			Provider:  codexProviderName,
			Source:    localImportSourceMagpie,
			Label:     label,
			Plan:      codexPlanName(planType),
		},
		fileName:    fileName,
		identityKey: identityKey,
		email:       email,
		accountID:   accountID,
		payload:     payload,
	}, true
}

func convertMagpieGrok(entry magpieLoginEntry, pluginAuth map[string]magpiePluginAuth) (stagedLocalSubscription, bool) {
	key := strings.TrimSpace(entry.Home)
	if key == "" {
		key = "grok"
	}
	pa, ok := pluginAuth[key]
	if !ok {
		return stagedLocalSubscription{}, false
	}
	if !strings.EqualFold(strings.TrimSpace(pa.Type), "oauth") {
		return stagedLocalSubscription{}, false
	}
	accessToken := strings.TrimSpace(pa.Access)
	refreshToken := strings.TrimSpace(pa.Refresh)
	if accessToken == "" || refreshToken == "" {
		return stagedLocalSubscription{}, false
	}

	accessClaims := parseJWTClaimsMap(accessToken)
	if iss := jwtString(accessClaims, "iss"); iss != "" && !isXAIHost(iss) {
		return stagedLocalSubscription{}, false
	}

	subject := firstNonEmpty(
		jwtString(accessClaims, "sub"),
		strings.TrimSpace(pa.AccountID),
	)
	email := firstNonEmpty(
		jwtString(accessClaims, "email"),
		strings.TrimSpace(pa.Email),
		strings.TrimSpace(entry.User),
	)
	expired := unixToRFC3339(pa.Expires)
	if expired == "" {
		expired = jwtExpiryRFC3339(accessClaims)
	}
	lastRefresh := firstNonEmpty(
		strings.TrimSpace(entry.Renewed),
		strings.TrimSpace(entry.Seen),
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

	label := firstNonEmpty(email, subject, "xAI")
	fileName := xaiCredentialFileName(email, subject)
	candidateID := deterministicCandidateID(localImportSourceMagpie, "grok", identityKey)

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
			ID:        candidateID,
			ServiceID: "grok",
			Provider:  "xai",
			Source:    localImportSourceMagpie,
			Label:     label,
			Plan:      strings.TrimSpace(entry.Plan),
		},
		fileName:    fileName,
		identityKey: identityKey,
		email:       email,
		subject:     subject,
		payload:     payload,
	}, true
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
		}
	}
	return false
}

func writeAuthFileExclusive(authDir, baseName, candidateID string, payload map[string]any) (string, error) {
	baseName = strings.TrimSpace(baseName)
	if baseName == "" || !filepath.IsLocal(baseName) || strings.ContainsAny(baseName, `/\`) {
		return "", fmt.Errorf("无效的账号文件名")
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
	return "", fmt.Errorf("目标账号文件已存在")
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
