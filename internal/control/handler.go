package control

import (
	"crypto/subtle"
	"encoding/json"
	"io"
	"net/http"
	"strings"

	"akproxy/internal/desktop"
	"akproxy/internal/i18n"
)

type Handler struct {
	Runtime       *desktop.Runtime
	Mode, Version string
	SavePrefs     func(desktop.AppPrefs) error
}

func respond(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func reject(w http.ResponseWriter, status int, code desktop.ErrorCode) {
	respond(w, status, i18n.Error(desktop.NewAppError(code, "", "", nil), true))
}

// RemoteAPI wraps only the versioned control API. Web UI no-auth never applies.
func RemoteAPI(token string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.TrimSpace(token) == "" {
			reject(w, 403, "REMOTE_API_DISABLED")
			return
		}
		_, password, ok := r.BasicAuth()
		if !ok || subtle.ConstantTimeCompare([]byte(password), []byte(token)) != 1 {
			w.Header().Set("WWW-Authenticate", `Basic realm="akproxy"`)
			reject(w, 401, "REMOTE_AUTH_FAILED")
			return
		}
		for key := range r.Header {
			k := strings.ToLower(key)
			if k == "origin" || k == "referer" || strings.HasPrefix(k, "sec-fetch-") {
				reject(w, 403, "REMOTE_FORBIDDEN")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

type Status struct {
	desktop.Status
	AppName   string `json:"appName"`
	Mode      string `json:"mode"`
	Version   string `json:"version"`
	PublicURL string `json:"publicUrl,omitempty"`
}

type Settings struct {
	Values map[string]string `json:"values,omitempty"`
	Reset  string            `json:"reset,omitempty"`
}

type Key struct {
	Ref    string `json:"ref,omitempty"`
	Label  string `json:"label,omitempty"`
	Value  string `json:"value,omitempty"`
	Reveal bool   `json:"reveal,omitempty"`
}

type Source struct {
	ID       string `json:"id,omitempty"`
	Template string `json:"template,omitempty"`
	BaseURL  string `json:"baseUrl,omitempty"`
	APIKey   string `json:"apiKey,omitempty"`
	Refresh  bool   `json:"refresh,omitempty"`
}

type Login struct {
	Service  string `json:"service,omitempty"`
	Site     string `json:"site,omitempty"`
	APIKey   string `json:"apiKey,omitempty"`
	ReauthID string `json:"reauthId,omitempty"`
	Session  string `json:"session,omitempty"`
	Callback string `json:"callback,omitempty"`
}

type Access struct {
	BaseURL       string   `json:"baseUrl"`
	AllInterfaces bool     `json:"allInterfaces,omitempty"`
	PublicURL     string   `json:"publicUrl,omitempty"`
	ClientKey     string   `json:"clientKey,omitempty"`
	Models        []string `json:"models,omitempty"`
}

type Usage struct {
	Entries     []desktop.SubscriptionUsageEntry `json:"entries"`
	PercentMode string                           `json:"percentMode"`
	ResetMode   string                           `json:"resetMode"`
	ShowExtra   bool                             `json:"showExtra"`
	ShowResets  bool                             `json:"showResets"`
}

func (h Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if h.Runtime == nil {
		reject(w, 503, desktop.ErrCodeAppNotReady)
		return
	}
	path := strings.TrimPrefix(r.URL.Path, Prefix)
	method := http.MethodPost
	switch path {
	case "ping", "status", "plugins", "settings", "settings/validate", "sources", "log":
		method = http.MethodGet
	}
	if r.Method != method {
		reject(w, 405, "CLI_USAGE")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	value, err := h.handle(r, path)
	if err != nil {
		e := i18n.Error(err, true)
		status := http.StatusBadRequest
		if e.Code == desktop.ErrCodeNotFound {
			status = 404
		} else if path == "plugins" && e.Code == desktop.ErrCodePlugin {
			status = http.StatusServiceUnavailable
		}
		respond(w, status, e)
		return
	}
	respond(w, 200, value)
}

func decode[T any](r *http.Request, fn func(T) (any, error)) (any, error) {
	var in *T
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if dec.Decode(&in) != nil || in == nil || dec.Decode(new(any)) != io.EOF {
		return nil, badRequest()
	}
	return fn(*in)
}

func badRequest() error { return desktop.NewAppError("CLI_USAGE", "Invalid arguments", "", nil) }

func (h Handler) status() (Status, error) {
	status, err := h.Runtime.Status()
	if status.ErrorDetail != nil {
		status.ErrorDetail = i18n.Error(status.ErrorDetail, true)
		status.Error = status.ErrorDetail.Message
	}
	return Status{status, desktop.AppName(), h.Mode, h.Version, h.Runtime.PublicURL()}, err
}

func (h Handler) handle(r *http.Request, path string) (any, error) {
	rt := h.Runtime
	group, action, _ := strings.Cut(path, "/")
	switch path {
	case "ping":
		return desktop.AppName(), nil
	case "status":
		return h.status()
	case "service/start", "service/stop", "service/restart", "service/port-fix":
		var err error
		switch action {
		case "start":
			err = rt.EnsureRunning()
		case "stop":
			err = rt.Stop()
		case "restart":
			err = rt.Restart()
		case "port-fix":
			_, err = rt.SwitchToAvailablePort()
		}
		if err != nil {
			return nil, err
		}
		_ = desktop.AppendLog(rt.Paths(), "service "+action)
		return h.status()
	case "log":
		return readLog(rt, r)
	case "settings":
		return rt.Settings(nil, "", nil)
	case "settings/validate":
		return true, rt.ValidateSettings()
	case "plugins":
		return rt.InstalledPlugins()
	case "plugins/enable", "plugins/configure":
		return h.pluginState(r, action)
	case "settings/apply":
		return decode(r, func(in Settings) (any, error) {
			if (len(in.Values) == 0) == (in.Reset == "") {
				return nil, badRequest()
			}
			return rt.Settings(in.Values, in.Reset, h.SavePrefs)
		})
	case "keys/list", "keys/add", "keys/label", "keys/rotate", "keys/rm":
		return decode(r, func(in Key) (any, error) {
			if action == "list" {
				return rt.ClientKeys(in.Reveal)
			}
			return rt.EditClientKey(action, in.Ref, in.Label, in.Value)
		})
	case "sources":
		return rt.APISources("custom")
	case "sources/show", "sources/templates", "sources/add", "sources/refresh", "sources/rm":
		return decode(r, func(in Source) (any, error) {
			switch action {
			case "templates":
				return rt.ProviderTemplates(in.Refresh)
			case "add":
				if (in.Template == "") == (in.BaseURL == "") {
					return nil, badRequest()
				}
				if in.Template != "" {
					return rt.AddTemplateSource(in.Template, in.APIKey)
				}
				return rt.AddCustomSource(in.APIKey, in.BaseURL)
			}
			detail, err := rt.APISourceDetail(in.ID)
			if err != nil {
				return nil, err
			}
			if action == "rm" {
				return detail.Source, rt.DeleteAPISource(in.ID)
			}
			if action == "refresh" {
				return rt.RefreshAPISource(in.ID)
			}
			return detail, nil
		})
	case "accounts/list", "accounts/show", "accounts/refresh", "accounts/rm":
		return decode(r, func(id string) (any, error) {
			if action == "list" {
				return rt.ManagedAccounts(id)
			}
			return rt.ManageAccount(action, id)
		})
	case "login/start", "login/status", "login/complete", "login/cancel":
		return decode(r, func(in Login) (any, error) {
			switch action {
			case "start":
				return rt.StartLogin(in.Service, in.Site, in.APIKey, in.ReauthID)
			case "complete":
				return true, rt.SubmitRemoteCallback(in.Session, in.Callback)
			case "cancel":
				rt.CancelRemoteLogin(in.Session)
				return true, nil
			default:
				return rt.RemoteLoginStatus(in.Session), nil
			}
		})
	case "usage":
		return decode(r, func(filter string) (any, error) {
			entries, err := rt.SubscriptionUsage(r.Context(), filter)
			p := desktop.ReadAppPrefs(rt.Paths().Root)
			for i := range entries {
				e := &entries[i]
				if p.Livestream {
					e.Label = "••••"
					e.Usage.ID = ""
				}
				if e.Usage.ErrorDetail != nil {
					e.Usage.ErrorDetail = i18n.Error(e.Usage.ErrorDetail, true)
					e.Usage.Error = e.Usage.ErrorDetail.Message
				}
			}
			return Usage{entries, p.UsagePercentMode, p.UsageResetMode, p.UsageShowExtra, p.UsageShowResets}, err
		})
	case "connect", "models":
		return decode(r, func(in Key) (any, error) {
			s, err := rt.Status()
			if err != nil {
				return nil, err
			}
			key, err := rt.SelectClientKey(in.Ref)
			if err != nil {
				return nil, err
			}
			access := Access{BaseURL: s.Address, AllInterfaces: s.AllInterfaces, PublicURL: rt.PublicURL()}
			if in.Reveal {
				access.ClientKey = key
			}
			if group == "models" {
				if !s.Running {
					return nil, desktop.NewAppError(desktop.ErrCodeServiceNotRunning, "", desktop.FixStartService, nil)
				}
				access.Models, err = desktop.FetchModels(s.Address, key)
			}
			return access, err
		})
	}
	return nil, desktop.NewAppError(desktop.ErrCodeNotFound, "", "", nil)
}
