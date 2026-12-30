package desktop

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/config"
)

// Honest side-effect outcome values shared across desktop mutations and control-plane envelopes.
const (
	OutcomeUnchanged = "unchanged"
	OutcomePersisted = "persisted"
	OutcomeApplied   = "applied"
	OutcomePartial   = "partial"
	OutcomeUnknown   = "unknown"
)

var (
	// ErrUnknownSettingKey indicates a requested setting key is not in the canonical schema.
	ErrUnknownSettingKey = errors.New("unknown setting key")

	// ErrInvalidSettingValue indicates a setting value failed schema validation.
	ErrInvalidSettingValue = errors.New("invalid setting value")
)

// OutcomeError associates a domain error with an honest side-effect outcome so
// callers and control-plane servers report accurate mutation state.
type OutcomeError struct {
	Outcome string
	Err     error
}

func (e *OutcomeError) Error() string {
	if e == nil {
		return ""
	}
	if e.Err != nil {
		return e.Err.Error()
	}
	return e.Outcome
}

func (e *OutcomeError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

// WrapOutcomeError attaches an honest outcome string to err.
func WrapOutcomeError(outcome string, err error) error {
	if err == nil {
		return nil
	}
	var existing *OutcomeError
	if errors.As(err, &existing) && existing != nil {
		return err
	}
	if strings.TrimSpace(outcome) == "" {
		outcome = OutcomeUnchanged
	}
	return &OutcomeError{Outcome: outcome, Err: err}
}

// ErrorOutcome extracts the explicit honest outcome attached to err, or "".
func ErrorOutcome(err error) string {
	if err == nil {
		return ""
	}
	var oe *OutcomeError
	if errors.As(err, &oe) && oe != nil {
		return oe.Outcome
	}
	return ""
}

const (
	settingKeyServiceListen          = "service.listen"
	settingKeyServicePort            = "service.port"
	settingKeyServiceProxyURL        = "service.proxy-url"
	settingKeyServiceRoutingStrategy = "service.routing-strategy"
	settingKeyServiceDebug           = "service.debug"
	settingKeyAppLanguage            = "app.language"
	settingKeyAppLivestream          = "app.livestream"
	settingKeyAppUsagePercentMode    = "app.usage-percent-mode"
	settingKeyAppUsageResetMode      = "app.usage-reset-mode"

	settingStoreConfig = "config.yaml"
	settingStoreApp    = "app.json"
)

// SettingSpec describes one canonical CLI/control-plane setting dot-key.
type SettingSpec struct {
	Key             string   `json:"key"`
	Store           string   `json:"store"`
	Type            string   `json:"type"`
	Choices         []string `json:"choices,omitempty"`
	Default         string   `json:"default"`
	RequiresRestart bool     `json:"requiresRestart,omitempty"`
	Sensitive       bool     `json:"sensitive,omitempty"`
}

// SettingValue is a redacted snapshot of one canonical setting.
type SettingValue struct {
	Key             string   `json:"key"`
	Value           string   `json:"value"`
	Default         string   `json:"default"`
	IsDefault       bool     `json:"isDefault"`
	Store           string   `json:"store"`
	Type            string   `json:"type"`
	Choices         []string `json:"choices,omitempty"`
	RequiresRestart bool     `json:"requiresRestart,omitempty"`
	Redacted        bool     `json:"redacted,omitempty"`
}

// SettingsApplyResult reports the redacted post-apply values, changed keys,
// whether the live proxy listener restarted, and the honest side-effect outcome.
type SettingsApplyResult struct {
	Values      []SettingValue `json:"values"`
	ChangedKeys []string       `json:"changedKeys"`
	Restarted   bool           `json:"restarted"`
	Outcome     string         `json:"outcome"`
}

// CanonicalSettingKeys returns the 9 canonical settings in deterministic order.
// Default port derives dynamically from DefaultPort().
func CanonicalSettingKeys() []SettingSpec {
	return []SettingSpec{
		{
			Key:             settingKeyServiceListen,
			Store:           settingStoreConfig,
			Type:            "string",
			Choices:         []string{"local", "all", "<ip-or-host>"},
			Default:         listenLocal,
			RequiresRestart: true,
		},
		{
			Key:             settingKeyServicePort,
			Store:           settingStoreConfig,
			Type:            "int",
			Default:         strconv.Itoa(DefaultPort()),
			RequiresRestart: true,
		},
		{
			Key:       settingKeyServiceProxyURL,
			Store:     settingStoreConfig,
			Type:      "string",
			Choices:   []string{"system", "http|https|socks5|socks5h://..."},
			Default:   proxySystem,
			Sensitive: true,
		},
		{
			Key:     settingKeyServiceRoutingStrategy,
			Store:   settingStoreConfig,
			Type:    "enum",
			Choices: []string{strategyRoundRobin, strategyWeightedRoundRobin, strategyFillFirst},
			Default: strategyRoundRobin,
		},
		{
			Key:     settingKeyServiceDebug,
			Store:   settingStoreConfig,
			Type:    "bool",
			Choices: []string{"on", "off"},
			Default: "off",
		},
		{
			Key:     settingKeyAppLanguage,
			Store:   settingStoreApp,
			Type:    "enum",
			Choices: []string{"system", "zh-CN", "en"},
			Default: "system",
		},
		{
			Key:     settingKeyAppLivestream,
			Store:   settingStoreApp,
			Type:    "bool",
			Choices: []string{"on", "off"},
			Default: "off",
		},
		{
			Key:     settingKeyAppUsagePercentMode,
			Store:   settingStoreApp,
			Type:    "enum",
			Choices: []string{"left", "used"},
			Default: "left",
		},
		{
			Key:     settingKeyAppUsageResetMode,
			Store:   settingStoreApp,
			Type:    "enum",
			Choices: []string{"countdown", "exact"},
			Default: "countdown",
		},
	}
}

func lookupSettingSpec(key string) (SettingSpec, bool) {
	k := strings.TrimSpace(key)
	for _, spec := range CanonicalSettingKeys() {
		if spec.Key == k {
			return spec, true
		}
	}
	return SettingSpec{}, false
}

// SuggestSettingKey returns the closest canonical setting key for an unknown key
// using suffix matching and Levenshtein edit distance, or "" if none is close.
func SuggestSettingKey(unknown string) string {
	query := strings.ToLower(strings.TrimSpace(unknown))
	if query == "" {
		return ""
	}
	normalized := strings.ReplaceAll(query, "_", "-")
	specs := CanonicalSettingKeys()

	// 1. Exact match after normalization or unambiguous suffix match (e.g. "port" -> "service.port").
	for _, spec := range specs {
		if spec.Key == normalized {
			return spec.Key
		}
	}
	for _, spec := range specs {
		if idx := strings.IndexByte(spec.Key, '.'); idx >= 0 && spec.Key[idx+1:] == normalized {
			return spec.Key
		}
	}

	// 2. Closest Levenshtein match against full key or key suffix.
	bestKey := ""
	bestDist := 1 << 30
	for _, spec := range specs {
		d := levenshteinDistance(normalized, spec.Key)
		if idx := strings.IndexByte(spec.Key, '.'); idx >= 0 && !strings.Contains(normalized, ".") {
			if sd := levenshteinDistance(normalized, spec.Key[idx+1:]); sd < d {
				d = sd
			}
		}
		if d < bestDist {
			bestDist = d
			bestKey = spec.Key
		}
	}
	limit := 3
	if len(bestKey) >= 16 {
		limit = 4
	}
	if bestDist <= limit {
		return bestKey
	}
	return ""
}

func levenshteinDistance(a, b string) int {
	ra, rb := []rune(a), []rune(b)
	la, lb := len(ra), len(rb)
	if la == 0 {
		return lb
	}
	if lb == 0 {
		return la
	}
	prev := make([]int, lb+1)
	curr := make([]int, lb+1)
	for j := 0; j <= lb; j++ {
		prev[j] = j
	}
	for i := 1; i <= la; i++ {
		curr[0] = i
		for j := 1; j <= lb; j++ {
			cost := 1
			if ra[i-1] == rb[j-1] {
				cost = 0
			}
			del := prev[j] + 1
			ins := curr[j-1] + 1
			sub := prev[j-1] + cost
			m := del
			if ins < m {
				m = ins
			}
			if sub < m {
				m = sub
			}
			curr[j] = m
		}
		prev, curr = curr, prev
	}
	return prev[lb]
}

type parsedSettingUpdate struct {
	spec       SettingSpec
	listenMode string
	customHost string
	port       int
	proxyMode  string
	proxyURL   string
	strategy   string
	boolVal    bool
	strVal     string
}

func parseSettingUpdate(key, rawVal string) (parsedSettingUpdate, error) {
	spec, ok := lookupSettingSpec(key)
	if !ok {
		return parsedSettingUpdate{}, unknownSettingError(key)
	}
	val := strings.TrimSpace(rawVal)
	out := parsedSettingUpdate{spec: spec}

	switch spec.Key {
	case settingKeyServiceListen:
		if val == "" {
			return parsedSettingUpdate{}, WrapOutcomeError(OutcomeUnchanged, WrapAppError(
				ErrCodeInvalidListenHost,
				"监听地址不能为空",
				FixOpenSettingsService,
				map[string]string{"resource": "setting", "key": spec.Key, "reason": "empty"},
				ErrInvalidSettingValue,
			))
		}
		lower := strings.ToLower(val)
		switch lower {
		case listenLocal:
			out.listenMode = listenLocal
		case listenAll, "0.0.0.0", "::", "[::]":
			out.listenMode = listenAll
		case "127.0.0.1", "localhost":
			out.listenMode = listenLocal
		default:
			host := val
			if ip := net.ParseIP(host); ip != nil && strings.Contains(host, ":") {
				host = "[" + ip.String() + "]"
			}
			if err := validateListenHostSyntax(host); err != nil {
				return parsedSettingUpdate{}, WrapOutcomeError(OutcomeUnchanged, WrapAppError(
					ErrCodeInvalidListenHost,
					"监听地址格式无效",
					FixOpenSettingsService,
					map[string]string{"resource": "setting", "key": spec.Key, "reason": "invalid_value"},
					ErrInvalidSettingValue,
				))
			}
			if _, err := hostFromSettings(ServiceSettings{ListenMode: listenCustom, CustomHost: host}); err != nil {
				return parsedSettingUpdate{}, WrapOutcomeError(OutcomeUnchanged, WrapAppError(
					ErrCodeInvalidListenHost,
					"监听地址格式无效",
					FixOpenSettingsService,
					map[string]string{"resource": "setting", "key": spec.Key, "reason": "invalid_value"},
					ErrInvalidSettingValue,
				))
			}
			out.listenMode = listenCustom
			out.customHost = host
		}
	case settingKeyServicePort:
		port, err := strconv.Atoi(val)
		if err != nil || port < 1 || port > 65535 {
			return parsedSettingUpdate{}, WrapOutcomeError(OutcomeUnchanged, WrapAppError(
				ErrCodeInvalidPort,
				"端口要在 1 到 65535 之间",
				FixOpenSettingsService,
				map[string]string{"resource": "setting", "key": spec.Key, "reason": "invalid_value"},
				ErrInvalidSettingValue,
			))
		}
		out.port = port
	case settingKeyServiceProxyURL:
		if val == "" || strings.EqualFold(val, proxySystem) {
			out.proxyMode = proxySystem
			out.proxyURL = ""
		} else {
			if !validProxyURL(val) {
				// Never echo raw proxy URL: it may contain credentials.
				return parsedSettingUpdate{}, WrapOutcomeError(OutcomeUnchanged, WrapAppError(
					ErrCodeInvalidProxyURL,
					"请填写有效的出站代理地址",
					FixOpenSettingsService,
					map[string]string{"resource": "setting", "key": spec.Key, "reason": "invalid_value"},
					ErrInvalidSettingValue,
				))
			}
			out.proxyMode = proxyCustom
			out.proxyURL = val
		}
	case settingKeyServiceRoutingStrategy:
		if !validStrategy(val) {
			return parsedSettingUpdate{}, WrapOutcomeError(OutcomeUnchanged, WrapAppError(
				ErrCodeInvalidRouting,
				"路由策略无效",
				"",
				map[string]string{"resource": "setting", "key": spec.Key, "reason": "invalid_value", "expected": strings.Join(spec.Choices, "|")},
				ErrInvalidSettingValue,
			))
		}
		out.strategy = val
	case settingKeyServiceDebug, settingKeyAppLivestream:
		b, ok := parseOnOffBool(val)
		if !ok {
			return parsedSettingUpdate{}, WrapOutcomeError(OutcomeUnchanged, WrapAppError(
				ErrCodeConfigWrite,
				"开关值仅支持 on/off 或 true/false",
				"",
				map[string]string{"resource": "setting", "key": spec.Key, "reason": "invalid_value", "expected": "on|off"},
				ErrInvalidSettingValue,
			))
		}
		out.boolVal = b
	case settingKeyAppLanguage:
		if val != "system" && val != "zh-CN" && val != "en" {
			return parsedSettingUpdate{}, WrapOutcomeError(OutcomeUnchanged, WrapAppError(
				ErrCodeInvalidLanguage,
				"界面语言无效",
				"",
				map[string]string{"resource": "setting", "key": spec.Key, "reason": "invalid_value", "expected": "system|zh-CN|en"},
				ErrInvalidSettingValue,
			))
		}
		out.strVal = val
	case settingKeyAppUsagePercentMode:
		if val != "left" && val != "used" {
			return parsedSettingUpdate{}, WrapOutcomeError(OutcomeUnchanged, WrapAppError(
				ErrCodeConfigWrite,
				"额度百分比模式仅支持 left 或 used",
				"",
				map[string]string{"resource": "setting", "key": spec.Key, "reason": "invalid_value", "expected": "left|used"},
				ErrInvalidSettingValue,
			))
		}
		out.strVal = val
	case settingKeyAppUsageResetMode:
		if val != "countdown" && val != "exact" {
			return parsedSettingUpdate{}, WrapOutcomeError(OutcomeUnchanged, WrapAppError(
				ErrCodeConfigWrite,
				"额度重置显示模式仅支持 countdown 或 exact",
				"",
				map[string]string{"resource": "setting", "key": spec.Key, "reason": "invalid_value", "expected": "countdown|exact"},
				ErrInvalidSettingValue,
			))
		}
		out.strVal = val
	}
	return out, nil
}

func parseOnOffBool(raw string) (bool, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "on", "true":
		return true, true
	case "off", "false":
		return false, true
	default:
		return false, false
	}
}

func formatOnOffBool(v bool) string {
	if v {
		return "on"
	}
	return "off"
}

func unknownSettingError(key string) error {
	trimmed := strings.TrimSpace(key)
	params := map[string]string{
		"resource": "setting",
		"key":      trimmed,
	}
	if sug := SuggestSettingKey(trimmed); sug != "" {
		params["suggestion"] = sug
	}
	return WrapOutcomeError(OutcomeUnchanged, WrapAppError(
		ErrCodeNotFound,
		"未知的设置项",
		"",
		params,
		ErrUnknownSettingKey,
	))
}

func validateAllSettingUpdates(updates map[string]string) ([]parsedSettingUpdate, error) {
	if len(updates) == 0 {
		return nil, WrapOutcomeError(OutcomeUnchanged, WrapAppError(
			ErrCodeConfigWrite,
			"未提供任何设置项",
			"",
			map[string]string{"resource": "setting", "reason": "invalid_value"},
			ErrInvalidSettingValue,
		))
	}

	keys := make([]string, 0, len(updates))
	for k := range updates {
		keys = append(keys, k)
	}
	slices.Sort(keys)

	// Validate every key/value upfront so invalid inputs fail with zero disk writes.
	byCanonical := make(map[string]parsedSettingUpdate, len(updates))
	for _, k := range keys {
		parsed, err := parseSettingUpdate(k, updates[k])
		if err != nil {
			return nil, err
		}
		byCanonical[parsed.spec.Key] = parsed
	}

	ordered := make([]parsedSettingUpdate, 0, len(byCanonical))
	for _, spec := range CanonicalSettingKeys() {
		if u, ok := byCanonical[spec.Key]; ok {
			ordered = append(ordered, u)
		}
	}
	return ordered, nil
}

func buildSettingValues(svc ServiceSettings, prefs AppPrefs) []SettingValue {
	specs := CanonicalSettingKeys()
	out := make([]SettingValue, 0, len(specs))
	for _, spec := range specs {
		val := ""
		redacted := false
		switch spec.Key {
		case settingKeyServiceListen:
			switch svc.ListenMode {
			case listenAll:
				val = listenAll
			case listenCustom:
				val = strings.TrimSpace(svc.CustomHost)
			default:
				val = listenLocal
			}
		case settingKeyServicePort:
			port := svc.Port
			if port == 0 {
				port = DefaultPort()
			}
			val = strconv.Itoa(port)
		case settingKeyServiceProxyURL:
			raw := strings.TrimSpace(svc.ProxyURL)
			if svc.ProxyMode == proxySystem || raw == "" {
				val = proxySystem
			} else {
				val = RedactProxyURL(raw)
				if u, err := url.Parse(raw); err == nil && u.User != nil {
					redacted = true
				}
			}
		case settingKeyServiceRoutingStrategy:
			if strings.TrimSpace(svc.RoutingStrategy) == "" {
				val = strategyRoundRobin
			} else {
				val = svc.RoutingStrategy
			}
		case settingKeyServiceDebug:
			val = formatOnOffBool(svc.Debug)
		case settingKeyAppLanguage:
			val = prefs.Language
		case settingKeyAppLivestream:
			val = formatOnOffBool(prefs.Livestream)
		case settingKeyAppUsagePercentMode:
			val = prefs.UsagePercentMode
		case settingKeyAppUsageResetMode:
			val = prefs.UsageResetMode
		}
		out = append(out, SettingValue{
			Key:             spec.Key,
			Value:           val,
			Default:         spec.Default,
			IsDefault:       val == spec.Default,
			Store:           spec.Store,
			Type:            spec.Type,
			Choices:         slices.Clone(spec.Choices),
			RequiresRestart: spec.RequiresRestart,
			Redacted:        redacted,
		})
	}
	return out
}

func applyParsedUpdatesInMemory(svc *ServiceSettings, prefs *AppPrefs, parsed []parsedSettingUpdate) (changedKeys []string, needConfig, needPrefs, listenChanged bool) {
	for _, u := range parsed {
		switch u.spec.Key {
		case settingKeyServiceListen:
			if svc.ListenMode != u.listenMode || (u.listenMode == listenCustom && svc.CustomHost != u.customHost) || (u.listenMode != listenCustom && svc.CustomHost != "") {
				svc.ListenMode = u.listenMode
				svc.CustomHost = u.customHost
				changedKeys = append(changedKeys, u.spec.Key)
				needConfig = true
				listenChanged = true
			}
		case settingKeyServicePort:
			if svc.Port != u.port {
				svc.Port = u.port
				changedKeys = append(changedKeys, u.spec.Key)
				needConfig = true
				listenChanged = true
			}
		case settingKeyServiceProxyURL:
			if svc.ProxyMode != u.proxyMode || strings.TrimSpace(svc.ProxyURL) != u.proxyURL {
				svc.ProxyMode = u.proxyMode
				svc.ProxyURL = u.proxyURL
				changedKeys = append(changedKeys, u.spec.Key)
				needConfig = true
			}
		case settingKeyServiceRoutingStrategy:
			if svc.RoutingStrategy != u.strategy {
				svc.RoutingStrategy = u.strategy
				changedKeys = append(changedKeys, u.spec.Key)
				needConfig = true
			}
		case settingKeyServiceDebug:
			if svc.Debug != u.boolVal {
				svc.Debug = u.boolVal
				changedKeys = append(changedKeys, u.spec.Key)
				needConfig = true
			}
		case settingKeyAppLanguage:
			if prefs.Language != u.strVal {
				prefs.Language = u.strVal
				changedKeys = append(changedKeys, u.spec.Key)
				needPrefs = true
			}
		case settingKeyAppLivestream:
			if prefs.Livestream != u.boolVal {
				prefs.Livestream = u.boolVal
				changedKeys = append(changedKeys, u.spec.Key)
				needPrefs = true
			}
		case settingKeyAppUsagePercentMode:
			if prefs.UsagePercentMode != u.strVal {
				prefs.UsagePercentMode = u.strVal
				changedKeys = append(changedKeys, u.spec.Key)
				needPrefs = true
			}
		case settingKeyAppUsageResetMode:
			if prefs.UsageResetMode != u.strVal {
				prefs.UsageResetMode = u.strVal
				changedKeys = append(changedKeys, u.spec.Key)
				needPrefs = true
			}
		}
	}
	if changedKeys == nil {
		changedKeys = []string{}
	}
	return changedKeys, needConfig, needPrefs, listenChanged
}

// ListSettingsReadOnly reads all 9 canonical settings purely read-only (zero disk writes).
// Missing config.yaml or app.json fall back to canonical defaults; corrupt files return an error.
// Credentials in service.proxy-url are always redacted.
func ListSettingsReadOnly(paths Paths) ([]SettingValue, error) {
	var cfg *config.Config
	if strings.TrimSpace(paths.Config) != "" {
		if _, err := os.Stat(paths.Config); err == nil {
			parsed, readErr := ReadConfigQuiet(paths.Config)
			if readErr != nil {
				return nil, readErr
			}
			cfg = parsed
		} else if !errors.Is(err, os.ErrNotExist) {
			return nil, WrapAppError(ErrCodeConfigRead, "配置无法读取", "", nil, err)
		}
	}
	svc := ReadService(cfg)

	prefs := DefaultAppPrefs()
	if strings.TrimSpace(paths.Root) != "" {
		_, loadedPrefs, err := ValidateAppPrefsFile(paths.Root)
		if err != nil {
			return nil, err
		}
		prefs = loadedPrefs
	}
	return buildSettingValues(svc, prefs), nil
}

// GetSettingReadOnly returns a single redacted canonical setting purely read-only.
func GetSettingReadOnly(paths Paths, key string) (SettingValue, error) {
	spec, ok := lookupSettingSpec(key)
	if !ok {
		return SettingValue{}, unknownSettingError(key)
	}
	values, err := ListSettingsReadOnly(paths)
	if err != nil {
		return SettingValue{}, err
	}
	for _, v := range values {
		if v.Key == spec.Key {
			return v, nil
		}
	}
	return SettingValue{}, unknownSettingError(key)
}

// ApplySettingsOffline validates all requested settings upfront (zero disk writes on failure),
// acquires the exclusive profile lock with offline ownership/migration checks, and performs
// at most ONE write to config.yaml and at most ONE write to app.json.
func ApplySettingsOffline(paths Paths, updates map[string]string, allowDefaultAutoInit bool) (SettingsApplyResult, error) {
	parsed, err := validateAllSettingUpdates(updates)
	if err != nil {
		return SettingsApplyResult{Outcome: OutcomeUnchanged}, err
	}

	result := SettingsApplyResult{
		ChangedKeys: []string{},
		Outcome:     OutcomeUnchanged,
	}

	lockErr := WithOfflineWriteLock(context.Background(), paths, allowDefaultAutoInit, func() error {
		cfg, err := ReadConfigQuiet(paths.Config)
		if err != nil {
			return WrapOutcomeError(OutcomeUnchanged, err)
		}
		_, prefs, err := ValidateAppPrefsFile(paths.Root)
		if err != nil {
			return WrapOutcomeError(OutcomeUnchanged, err)
		}

		svc := ReadService(cfg)
		changedKeys, needConfig, needPrefs, _ := applyParsedUpdatesInMemory(&svc, &prefs, parsed)

		configWritten := false
		if needConfig {
			if err := ApplyService(cfg, svc, paths.Auth); err != nil {
				return WrapOutcomeError(OutcomeUnchanged, err)
			}
			if err := atLeastOneClientKey(cfg.APIKeys); err != nil {
				return WrapOutcomeError(OutcomeUnchanged, err)
			}
			if err := saveConfig(paths.Config, cfg); err != nil {
				return WrapOutcomeError(OutcomeUnchanged, err)
			}
			configWritten = true
		}

		if needPrefs {
			if err := WriteAppPrefs(paths.Root, prefs); err != nil {
				outcome := OutcomeUnchanged
				if configWritten {
					outcome = OutcomePartial
				}
				result.Values = buildSettingValues(ReadService(cfg), ReadAppPrefs(paths.Root))
				result.ChangedKeys = changedKeys
				result.Outcome = outcome
				return WrapOutcomeError(outcome, err)
			}
		}

		result.Values = buildSettingValues(ReadService(cfg), NormalizeAppPrefs(prefs))
		result.ChangedKeys = changedKeys
		result.Restarted = false
		if len(changedKeys) == 0 {
			result.Outcome = OutcomeUnchanged
		} else {
			result.Outcome = OutcomeApplied
		}
		return nil
	})
	if lockErr != nil {
		if result.Outcome == "" {
			if o := ErrorOutcome(lockErr); o != "" {
				result.Outcome = o
			} else {
				result.Outcome = OutcomeUnchanged
			}
		}
		return result, WrapOutcomeError(result.Outcome, lockErr)
	}
	return result, nil
}

// ResetSettingOffline restores a single canonical setting to its default value offline.
func ResetSettingOffline(paths Paths, key string, allowDefaultAutoInit bool) (SettingsApplyResult, error) {
	spec, ok := lookupSettingSpec(key)
	if !ok {
		return SettingsApplyResult{Outcome: OutcomeUnchanged}, unknownSettingError(key)
	}
	return ApplySettingsOffline(paths, map[string]string{spec.Key: spec.Default}, allowDefaultAutoInit)
}

// ApplySettings validates all requested settings upfront (zero disk writes on failure),
// performs at most ONE write to config.yaml and ONE write to app.json, and triggers at
// most ONE synchronous listener restart when live listen settings change.
func (r *Runtime) ApplySettings(updates map[string]string) (SettingsApplyResult, error) {
	if r == nil {
		err := NewAppError(ErrCodeAppNotReady, "应用还没有准备好", "", nil)
		return SettingsApplyResult{Outcome: OutcomeUnchanged}, WrapOutcomeError(OutcomeUnchanged, err)
	}
	parsed, err := validateAllSettingUpdates(updates)
	if err != nil {
		return SettingsApplyResult{Outcome: OutcomeUnchanged}, err
	}

	result := SettingsApplyResult{
		ChangedKeys: []string{},
		Outcome:     OutcomeUnchanged,
	}

	r.editMu.Lock()
	cfg, err := ReadConfigQuiet(r.paths.Config)
	if err != nil {
		r.editMu.Unlock()
		return result, WrapOutcomeError(OutcomeUnchanged, err)
	}
	_, prefs, err := ValidateAppPrefsFile(r.paths.Root)
	if err != nil {
		r.editMu.Unlock()
		return result, WrapOutcomeError(OutcomeUnchanged, err)
	}

	svc := ReadService(cfg)
	changedKeys, needConfig, needPrefs, listenChanged := applyParsedUpdatesInMemory(&svc, &prefs, parsed)
	configWritten := false
	var reloadErr error

	if needConfig {
		if err := ApplyService(cfg, svc, r.paths.Auth); err != nil {
			r.editMu.Unlock()
			return result, WrapOutcomeError(OutcomeUnchanged, err)
		}
		if err := atLeastOneClientKey(cfg.APIKeys); err != nil {
			r.editMu.Unlock()
			return result, WrapOutcomeError(OutcomeUnchanged, err)
		}
		if err := saveConfig(r.paths.Config, cfg); err != nil {
			r.editMu.Unlock()
			return result, WrapOutcomeError(OutcomeUnchanged, err)
		}
		configWritten = true
		if r.effectivePath != "" {
			_, reloadErr = r.reloadLocked()
		}
	}

	if needPrefs {
		if err := WriteAppPrefs(r.paths.Root, prefs); err != nil {
			r.editMu.Unlock()
			outcome := OutcomeUnchanged
			if configWritten {
				outcome = OutcomePartial
			}
			result.Values = buildSettingValues(ReadService(cfg), ReadAppPrefs(r.paths.Root))
			result.ChangedKeys = changedKeys
			result.Outcome = outcome
			return result, WrapOutcomeError(outcome, err)
		}
	}
	newSavedListen := SavedListen(cfg)
	finalValues := buildSettingValues(ReadService(cfg), NormalizeAppPrefs(prefs))
	r.editMu.Unlock()

	if needPrefs && r.emit != nil {
		r.emit("updates:prefs", NormalizeAppPrefs(prefs))
	}
	if configWritten && r.emit != nil {
		r.emit("server:status", mustStatus(r))
	}

	result.Values = finalValues
	result.ChangedKeys = changedKeys

	if reloadErr != nil {
		result.Outcome = OutcomePersisted
		return result, WrapOutcomeError(OutcomePersisted, reloadErr)
	}

	if listenChanged {
		restarted, restartErr := r.applyListenChangeSync(newSavedListen)
		result.Restarted = restarted
		if restartErr != nil {
			result.Outcome = OutcomePersisted
			return result, WrapOutcomeError(OutcomePersisted, restartErr)
		}
	}

	if len(changedKeys) == 0 {
		result.Outcome = OutcomeUnchanged
	} else {
		result.Outcome = OutcomeApplied
	}
	return result, nil
}

// applyListenChangeSync restarts the running proxy at most once when bound != saved.
func (r *Runtime) applyListenChangeSync(saved Listen) (restarted bool, err error) {
	if r.draining.Load() {
		r.mu.Lock()
		wasRunning := r.running
		r.mu.Unlock()
		if wasRunning {
			return false, drainingError()
		}
		return false, nil
	}

	r.mu.Lock()
	running := r.running
	bound := r.bound
	r.mu.Unlock()
	if !running || bound == saved {
		return false, nil
	}

	r.controlMu.Lock()
	defer r.controlMu.Unlock()
	if r.draining.Load() {
		return false, drainingError()
	}

	r.mu.Lock()
	running = r.running
	bound = r.bound
	r.mu.Unlock()
	if !running || bound == saved {
		return false, nil
	}

	if err := r.stop(); err != nil {
		return false, err
	}
	if err := r.start(); err != nil {
		return false, err
	}
	return true, nil
}

// ResetSetting restores a single canonical setting to its default value on a live Runtime.
func (r *Runtime) ResetSetting(key string) (SettingsApplyResult, error) {
	spec, ok := lookupSettingSpec(key)
	if !ok {
		return SettingsApplyResult{Outcome: OutcomeUnchanged}, unknownSettingError(key)
	}
	return r.ApplySettings(map[string]string{spec.Key: spec.Default})
}

// FormatSettingSummary formats key=value cleanly for diagnostics without exposing secrets.
func FormatSettingSummary(v SettingValue) string {
	return fmt.Sprintf("%s=%s", v.Key, v.Value)
}
