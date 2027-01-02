package desktop

import (
	"encoding/json"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/config"
)

func (r *Runtime) Paths() Paths      { return r.paths }
func (r *Runtime) PublicURL() string { return r.publicURL }

func (r *Runtime) ValidateSettings() error {
	r.editMu.Lock()
	defer r.editMu.Unlock()
	cfg, err := loadConfig(r.paths.Config)
	if err != nil {
		return err
	}
	if err = CheckRunnable(cfg, r.paths.Auth); err != nil {
		return err
	}
	if err = ApplyService(cfg, ReadService(cfg), r.paths.Auth); err != nil {
		return err
	}
	if _, err = r.loadSourcesLocked(); err != nil {
		return err
	}
	return r.validateMetadata()
}

func (r *Runtime) validateMetadata() error {
	for file, dest := range map[string]any{"app.json": new(AppPrefs), clientKeysMetaFile: new(clientKeysStore)} {
		b, err := os.ReadFile(filepath.Join(r.paths.Root, file))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil || json.Unmarshal(b, dest) != nil || strings.TrimSpace(string(b)) == "null" {
			return NewAppError(ErrCodeConfigRead, "配置无法读取", "", nil)
		}
		switch v := dest.(type) {
		case *clientKeysStore:
			if v.Keys == nil {
				return NewAppError(ErrCodeConfigRead, "密钥元数据无效", "", nil)
			}
		case *AppPrefs:
			if !oneOf(v.Language, "", "en", "system", "zh-CN") || !oneOf(v.UsagePercentMode, "", "left", "used") || !oneOf(v.UsageResetMode, "", "exact", "countdown") {
				return invalidSetting()
			}
		}
	}
	return nil
}

func oneOf(s string, values ...string) bool { return slices.Contains(values, s) }

func invalidSetting() error {
	return NewAppError("INVALID_SETTING", "设置名称或值无效", "", nil)
}

func onOff(v bool) string {
	if v {
		return "on"
	}
	return "off"
}

func settingValues(s ServiceSettings, p AppPrefs) map[string]string {
	host := s.ListenMode
	if host == listenCustom {
		host = s.CustomHost
	}
	proxy := "system"
	if s.ProxyURL != "" {
		proxy = "***"
		if u, err := url.Parse(s.ProxyURL); err == nil && u.Host != "" {
			proxy = u.Scheme + "://" + u.Host + u.EscapedPath()
		}
	}
	return map[string]string{
		"service.listen": host, "service.port": strconv.Itoa(s.Port), "service.proxy-url": proxy,
		"service.routing-strategy": s.RoutingStrategy, "service.debug": onOff(s.Debug),
		"app.language": p.Language, "app.livestream": onOff(p.Livestream),
		"app.usage-percent-mode": p.UsagePercentMode, "app.usage-reset-mode": p.UsageResetMode,
	}
}

func applySetting(s *ServiceSettings, p *AppPrefs, k, v string) error {
	switch k {
	case "service.listen":
		if oneOf(v, listenLocal, listenAll) {
			s.ListenMode, s.CustomHost = v, ""
			break
		}
		bracketedIPv6 := strings.HasPrefix(v, "[") && strings.HasSuffix(v, "]") && strings.Contains(v, ":") && net.ParseIP(v[1:len(v)-1]) != nil
		if strings.ContainsAny(v, "/@?#\\ \r\n\t") || (strings.ContainsAny(v, "[]:") && !bracketedIPv6) {
			return invalidSetting()
		}
		s.ListenMode, s.CustomHost = listenCustom, v
	case "service.port":
		port, err := strconv.Atoi(v)
		if err != nil {
			return invalidSetting()
		}
		s.Port = port
	case "service.proxy-url":
		s.ProxyMode, s.ProxyURL = proxyCustom, v
		if v == "" || v == "system" {
			s.ProxyMode, s.ProxyURL = proxySystem, ""
		}
	case "service.routing-strategy":
		s.RoutingStrategy = v
	case "service.debug", "app.livestream":
		if !oneOf(v, "on", "off", "true", "false") {
			return invalidSetting()
		}
		b := v == "on" || v == "true"
		if k == "service.debug" {
			s.Debug = b
		} else {
			p.Livestream = b
		}
	case "app.language":
		if !oneOf(v, "system", "zh-CN", "en") {
			return invalidSetting()
		}
		p.Language = v
	case "app.usage-percent-mode":
		if !oneOf(v, "left", "used") {
			return invalidSetting()
		}
		p.UsagePercentMode = v
	case "app.usage-reset-mode":
		if !oneOf(v, "countdown", "exact") {
			return invalidSetting()
		}
		p.UsageResetMode = v
	default:
		return invalidSetting()
	}
	return nil
}

// Settings changes only requested fields. Hold the same locks as proxy lifecycle
// and UI edits, dropping editMu before stopping the current projection.
func (r *Runtime) Settings(updates map[string]string, reset string, savePrefs func(AppPrefs) error) (map[string]string, error) {
	r.controlMu.Lock()
	defer r.controlMu.Unlock()
	if reset != "" {
		defaults := settingValues(ReadService(nil), DefaultAppPrefs())
		updates = map[string]string{reset: defaults[reset]}
	}
	r.editMu.Lock()
	values, rebind, err := r.settingsLocked(updates, savePrefs)
	r.editMu.Unlock()
	if err != nil {
		return nil, err
	}
	if rebind {
		if err = r.stop(); err != nil {
			return nil, err
		}
		if err = r.start(); err != nil {
			return nil, err
		}
	}
	if len(updates) > 0 {
		r.emit("server:status", mustStatus(r))
	}
	return values, nil
}

func (r *Runtime) settingsLocked(updates map[string]string, savePrefs func(AppPrefs) error) (map[string]string, bool, error) {
	if err := r.validateMetadata(); err != nil {
		return nil, false, err
	}
	svc, err := r.ServiceSettings()
	if err != nil {
		return nil, false, err
	}
	prefs := ReadAppPrefs(r.paths.Root)
	before := prefs
	service := false
	for key, val := range updates {
		if err = applySetting(&svc, &prefs, key, strings.TrimSpace(val)); err != nil {
			return nil, false, err
		}
		service = service || strings.HasPrefix(key, "service.")
	}
	rebind := false
	if service {
		err = r.editLocked(func(cfg *config.Config) error {
			old := SavedListen(cfg)
			if err := ApplyService(cfg, svc, r.paths.Auth); err != nil {
				return err
			}
			svc = ReadService(cfg)
			r.mu.Lock()
			rebind = r.running && old != SavedListen(cfg)
			r.mu.Unlock()
			return nil
		})
		if err != nil {
			return nil, false, err
		}
	}
	if prefs != before {
		if savePrefs == nil {
			savePrefs = func(p AppPrefs) error { return WriteAppPrefs(r.paths.Root, p) }
		}
		prefs.Base = &before
		if err = savePrefs(prefs); err != nil {
			return nil, false, err
		}
		prefs = ReadAppPrefs(r.paths.Root)
	}
	return settingValues(svc, prefs), rebind, nil
}
