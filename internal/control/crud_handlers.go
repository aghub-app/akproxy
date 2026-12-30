package control

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"akproxy/internal/desktop"
)

// CRUDController abstracts the Tier 1 settings, client key, API source, and
// subscription account endpoints backed by a live *desktop.Runtime.
type CRUDController interface {
	// Settings
	ListSettings() ([]desktop.SettingValue, error)
	GetSetting(key string) (desktop.SettingValue, error)
	ApplySettings(updates map[string]string) (desktop.SettingsApplyResult, error)
	ResetSetting(key string) (desktop.SettingsApplyResult, error)

	// Client API keys
	ListClientKeys(reveal bool) ([]desktop.ClientKeyRecord, error)
	AddClientKey(value, label string) (desktop.ClientKeyRecord, error)
	LabelClientKey(ref, label string, clear bool) (desktop.ClientKeyRecord, error)
	RotateClientKey(ref string) (desktop.ClientKeyRecord, error)
	DeleteClientKey(ref string) (desktop.ClientKeyRecord, error)

	// API sources (custom)
	ListCustomSources(search string) ([]desktop.APISource, error)
	ShowCustomSource(id string) (desktop.APISourceDetail, error)
	ListProviderTemplates(ctx context.Context, refresh bool, search string) ([]desktop.ProviderTemplate, error)
	AddTemplateSource(templateID, apiKey string) (desktop.APISource, error)
	AddCustomSource(apiKey, rawBaseURL string) (desktop.APISource, error)
	RefreshCustomSource(id string) (desktop.APISource, error)
	DeleteCustomSource(id string) error

	// Accounts & subscriptions
	ListAccounts(serviceFilter string) ([]desktop.AccountRecord, error)
	ShowAccount(id string) (desktop.AccountDetailRecord, error)
	LoginAccount(ctx context.Context, req desktop.LoginRequest) (desktop.LoginResult, error)
	ReauthorizeAccount(ctx context.Context, id string, req desktop.LoginRequest) (desktop.LoginResult, error)
	RefreshAccount(id string) (desktop.AccountRecord, error)
	DeleteAccount(id string) (desktop.AccountRecord, error)
}

func (s *Server) registerCRUDRoutes() {
	// Settings
	s.mux.HandleFunc(PathSettings, s.requireMethod(http.MethodGet, s.handleSettingsList))
	s.mux.HandleFunc(PathSettingsApply, s.requireMethod(http.MethodPost, s.handleSettingsApply))
	s.mux.HandleFunc(PathSettingsReset, s.requireMethod(http.MethodPost, s.handleSettingsReset))

	// Client API Keys
	s.mux.HandleFunc(PathKeys, s.requireMethod(http.MethodGet, s.handleKeysList))
	s.mux.HandleFunc(PathKeysAdd, s.requireMethod(http.MethodPost, s.handleKeysAdd))
	s.mux.HandleFunc(PathKeysLabel, s.requireMethod(http.MethodPost, s.handleKeysLabel))
	s.mux.HandleFunc(PathKeysRotate, s.requireMethod(http.MethodPost, s.handleKeysRotate))
	s.mux.HandleFunc(PathKeysDelete, s.requireMethod(http.MethodPost, s.handleKeysDelete))

	// API Sources
	s.mux.HandleFunc(PathSources, s.requireMethod(http.MethodGet, s.handleSourcesList))
	s.mux.HandleFunc(PathSourcesShow, s.requireMethod(http.MethodGet, s.handleSourcesShow))
	s.mux.HandleFunc(PathSourcesTemplates, s.requireMethod(http.MethodGet, s.handleSourcesTemplates))
	s.mux.HandleFunc(PathSourcesAdd, s.requireMethod(http.MethodPost, s.handleSourcesAdd))
	s.mux.HandleFunc(PathSourcesRefresh, s.requireMethod(http.MethodPost, s.handleSourcesRefresh))
	s.mux.HandleFunc(PathSourcesDelete, s.requireMethod(http.MethodPost, s.handleSourcesDelete))

	// Accounts & Subscriptions
	s.mux.HandleFunc(PathAccounts, s.requireMethod(http.MethodGet, s.handleAccountsList))
	s.mux.HandleFunc(PathAccountsShow, s.requireMethod(http.MethodGet, s.handleAccountsShow))
	s.mux.HandleFunc(PathAccountsLogin, s.requireMethod(http.MethodPost, s.handleAccountsLogin))
	s.mux.HandleFunc(PathAccountsReauth, s.requireMethod(http.MethodPost, s.handleAccountsReauth))
	s.mux.HandleFunc(PathAccountsRefresh, s.requireMethod(http.MethodPost, s.handleAccountsRefresh))
	s.mux.HandleFunc(PathAccountsDelete, s.requireMethod(http.MethodPost, s.handleAccountsDelete))
}

func (s *Server) requireCRUD(w http.ResponseWriter) (CRUDController, bool) {
	if s.crud == nil {
		writeAppErrorWithOutcome(w, http.StatusNotImplemented, desktop.NewAppError(desktop.ErrCodeAppNotReady, "CRUD control plane is unavailable", "", nil), desktop.OutcomeUnchanged)
		return nil, false
	}
	return s.crud, true
}

func decodeJSONBody(w http.ResponseWriter, r *http.Request, dst any) bool {
	if r.Body == nil {
		writeAppErrorWithOutcome(w, http.StatusBadRequest, desktop.NewAppError(desktop.ErrCodeConfigWrite, "request body is required", "", map[string]string{"reason": "invalid_value"}), desktop.OutcomeUnchanged)
		return false
	}
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(dst); err != nil {
		writeAppErrorWithOutcome(w, http.StatusBadRequest, desktop.NewAppError(desktop.ErrCodeConfigWrite, "invalid JSON request body", "", map[string]string{"reason": "invalid_value"}), desktop.OutcomeUnchanged)
		return false
	}
	var trailing any
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		writeAppErrorWithOutcome(w, http.StatusBadRequest, desktop.NewAppError(desktop.ErrCodeConfigWrite, "unexpected trailing JSON data", "", map[string]string{"reason": "invalid_value"}), desktop.OutcomeUnchanged)
		return false
	}
	return true
}

func parseStrictBoolQuery(raw string) bool {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "1", "true":
		return true
	default:
		return false
	}
}

// --- Settings handlers ---

func (s *Server) handleSettingsList(w http.ResponseWriter, r *http.Request) {
	crud, ok := s.requireCRUD(w)
	if !ok {
		return
	}
	if q := r.URL.Query(); q.Has("key") {
		val, err := crud.GetSetting(q.Get("key"))
		if err != nil {
			writeClassifiedError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, SettingsListResponse{Values: []desktop.SettingValue{val}})
		return
	}
	values, err := crud.ListSettings()
	if err != nil {
		writeClassifiedError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, SettingsListResponse{Values: values})
}

func (s *Server) handleSettingsApply(w http.ResponseWriter, r *http.Request) {
	crud, ok := s.requireCRUD(w)
	if !ok {
		return
	}
	var req SettingsApplyRequest
	if !decodeJSONBody(w, r, &req) {
		return
	}
	res, err := crud.ApplySettings(req.Updates)
	if err != nil {
		outcome := res.Outcome
		if outcome == "" {
			outcome = desktop.ErrorOutcome(err)
		}
		writeClassifiedError(w, desktop.WrapOutcomeError(outcome, err))
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleSettingsReset(w http.ResponseWriter, r *http.Request) {
	crud, ok := s.requireCRUD(w)
	if !ok {
		return
	}
	var req SettingsResetRequest
	if !decodeJSONBody(w, r, &req) {
		return
	}
	res, err := crud.ResetSetting(req.Key)
	if err != nil {
		outcome := res.Outcome
		if outcome == "" {
			outcome = desktop.ErrorOutcome(err)
		}
		writeClassifiedError(w, desktop.WrapOutcomeError(outcome, err))
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// --- Client API Keys handlers ---

func (s *Server) handleKeysList(w http.ResponseWriter, r *http.Request) {
	crud, ok := s.requireCRUD(w)
	if !ok {
		return
	}
	reveal := parseStrictBoolQuery(r.URL.Query().Get("reveal"))
	keys, err := crud.ListClientKeys(reveal)
	if err != nil {
		writeClassifiedError(w, err)
		return
	}
	if !reveal {
		for i := range keys {
			keys[i].PlainKey = ""
		}
	}
	writeJSON(w, http.StatusOK, KeysListResponse{Keys: keys})
}

func (s *Server) handleKeysAdd(w http.ResponseWriter, r *http.Request) {
	crud, ok := s.requireCRUD(w)
	if !ok {
		return
	}
	var req KeyAddRequest
	if !decodeJSONBody(w, r, &req) {
		return
	}
	key, err := crud.AddClientKey(req.Value, req.Label)
	if err != nil {
		writeClassifiedError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, KeyMutationResponse{Key: key})
}

func (s *Server) handleKeysLabel(w http.ResponseWriter, r *http.Request) {
	crud, ok := s.requireCRUD(w)
	if !ok {
		return
	}
	var req KeyLabelRequest
	if !decodeJSONBody(w, r, &req) {
		return
	}
	key, err := crud.LabelClientKey(req.Ref, req.Label, req.Clear)
	if err != nil {
		writeClassifiedError(w, err)
		return
	}
	key.PlainKey = ""
	writeJSON(w, http.StatusOK, KeyMutationResponse{Key: key})
}

func (s *Server) handleKeysRotate(w http.ResponseWriter, r *http.Request) {
	crud, ok := s.requireCRUD(w)
	if !ok {
		return
	}
	var req KeyRefRequest
	if !decodeJSONBody(w, r, &req) {
		return
	}
	key, err := crud.RotateClientKey(req.Ref)
	if err != nil {
		writeClassifiedError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, KeyMutationResponse{Key: key})
}

func (s *Server) handleKeysDelete(w http.ResponseWriter, r *http.Request) {
	crud, ok := s.requireCRUD(w)
	if !ok {
		return
	}
	var req KeyRefRequest
	if !decodeJSONBody(w, r, &req) {
		return
	}
	key, err := crud.DeleteClientKey(req.Ref)
	if err != nil {
		writeClassifiedError(w, err)
		return
	}
	key.PlainKey = ""
	writeJSON(w, http.StatusOK, KeyMutationResponse{Key: key})
}

// --- API Sources handlers ---

func (s *Server) handleSourcesList(w http.ResponseWriter, r *http.Request) {
	crud, ok := s.requireCRUD(w)
	if !ok {
		return
	}
	sources, err := crud.ListCustomSources(r.URL.Query().Get("search"))
	if err != nil {
		writeClassifiedError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, SourcesListResponse{Sources: sources})
}

func (s *Server) handleSourcesShow(w http.ResponseWriter, r *http.Request) {
	crud, ok := s.requireCRUD(w)
	if !ok {
		return
	}
	detail, err := crud.ShowCustomSource(r.URL.Query().Get("id"))
	if err != nil {
		writeClassifiedError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, detail)
}

func (s *Server) handleSourcesTemplates(w http.ResponseWriter, r *http.Request) {
	crud, ok := s.requireCRUD(w)
	if !ok {
		return
	}
	q := r.URL.Query()
	refresh := parseStrictBoolQuery(q.Get("refresh"))
	templates, err := crud.ListProviderTemplates(r.Context(), refresh, q.Get("search"))
	if err != nil {
		writeClassifiedError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, ProviderTemplatesResponse{Templates: templates})
}

func (s *Server) handleSourcesAdd(w http.ResponseWriter, r *http.Request) {
	crud, ok := s.requireCRUD(w)
	if !ok {
		return
	}
	var req SourceAddRequest
	if !decodeJSONBody(w, r, &req) {
		return
	}
	templateID := strings.TrimSpace(req.TemplateID)
	baseURL := strings.TrimSpace(req.BaseURL)
	if (templateID != "" && baseURL != "") || (templateID == "" && baseURL == "") {
		writeAppErrorWithOutcome(w, http.StatusBadRequest, desktop.NewAppError(desktop.ErrCodeInvalidBaseURL, "specify either templateId or baseUrl", "", map[string]string{"reason": "invalid_value"}), desktop.OutcomeUnchanged)
		return
	}
	var (
		src desktop.APISource
		err error
	)
	if templateID != "" {
		src, err = crud.AddTemplateSource(templateID, req.APIKey)
	} else {
		src, err = crud.AddCustomSource(req.APIKey, baseURL)
	}
	if err != nil {
		writeClassifiedError(w, desktop.WrapOutcomeError(desktop.OutcomeUnchanged, err))
		return
	}
	writeJSON(w, http.StatusOK, SourceMutationResponse{Source: src})
}

func (s *Server) handleSourcesRefresh(w http.ResponseWriter, r *http.Request) {
	crud, ok := s.requireCRUD(w)
	if !ok {
		return
	}
	var req SourceIDRequest
	if !decodeJSONBody(w, r, &req) {
		return
	}
	src, err := crud.RefreshCustomSource(req.ID)
	if err != nil {
		writeClassifiedError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, SourceMutationResponse{Source: src})
}

func (s *Server) handleSourcesDelete(w http.ResponseWriter, r *http.Request) {
	crud, ok := s.requireCRUD(w)
	if !ok {
		return
	}
	var req SourceIDRequest
	if !decodeJSONBody(w, r, &req) {
		return
	}
	if err := crud.DeleteCustomSource(req.ID); err != nil {
		writeClassifiedError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, DeleteResponse{Deleted: true, ID: strings.TrimSpace(req.ID)})
}

// --- Accounts & Subscriptions handlers ---

func (s *Server) handleAccountsList(w http.ResponseWriter, r *http.Request) {
	crud, ok := s.requireCRUD(w)
	if !ok {
		return
	}
	accounts, err := crud.ListAccounts(r.URL.Query().Get("service"))
	if err != nil {
		writeClassifiedError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, AccountsListResponse{Accounts: accounts})
}

func (s *Server) handleAccountsShow(w http.ResponseWriter, r *http.Request) {
	crud, ok := s.requireCRUD(w)
	if !ok {
		return
	}
	detail, err := crud.ShowAccount(r.URL.Query().Get("id"))
	if err != nil {
		writeClassifiedError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, detail)
}

func wantsNDJSON(r *http.Request) bool {
	if r == nil {
		return false
	}
	return strings.Contains(strings.ToLower(r.Header.Get("Accept")), MediaTypeNDJSON)
}

func writeNDJSONFrame(w http.ResponseWriter, flusher http.Flusher, ev AccountAuthStreamEvent) {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(ev)
	if flusher != nil {
		flusher.Flush()
	}
}

func (s *Server) handleAccountsLogin(w http.ResponseWriter, r *http.Request) {
	crud, ok := s.requireCRUD(w)
	if !ok {
		return
	}
	var req AccountLoginRequest
	if !decodeJSONBody(w, r, &req) {
		return
	}
	loginReq := desktop.LoginRequest{
		Service: req.Service,
		Site:    req.Site,
		APIKey:  req.APIKey,
		NoOpen:  req.NoOpen,
	}
	if req.TimeoutSeconds > 0 {
		loginReq.Timeout = time.Duration(req.TimeoutSeconds) * time.Second
	}
	s.runAccountAuthHandler(w, r, &loginReq, func() (desktop.LoginResult, error) {
		return crud.LoginAccount(r.Context(), loginReq)
	})
}

func (s *Server) handleAccountsReauth(w http.ResponseWriter, r *http.Request) {
	crud, ok := s.requireCRUD(w)
	if !ok {
		return
	}
	var req AccountReauthRequest
	if !decodeJSONBody(w, r, &req) {
		return
	}
	loginReq := desktop.LoginRequest{
		NoOpen: req.NoOpen,
	}
	if req.TimeoutSeconds > 0 {
		loginReq.Timeout = time.Duration(req.TimeoutSeconds) * time.Second
	}
	s.runAccountAuthHandler(w, r, &loginReq, func() (desktop.LoginResult, error) {
		return crud.ReauthorizeAccount(r.Context(), req.ID, loginReq)
	})
}

func (s *Server) runAccountAuthHandler(w http.ResponseWriter, r *http.Request, loginReq *desktop.LoginRequest, run func() (desktop.LoginResult, error)) {
	var (
		streamMu sync.Mutex
		streamed bool
		closed   bool
	)
	flusher, _ := w.(http.Flusher)
	if wantsNDJSON(r) {
		loginReq.OnDeviceCode = func(code desktop.DeviceLoginCode) {
			streamMu.Lock()
			defer streamMu.Unlock()
			if closed {
				return
			}
			if !streamed {
				w.Header().Set("Content-Type", MediaTypeNDJSON)
				w.WriteHeader(http.StatusOK)
				streamed = true
			}
			c := code
			writeNDJSONFrame(w, flusher, AccountAuthStreamEvent{
				Type:       "device_code",
				DeviceCode: &c,
			})
		}
	}

	res, err := run()

	streamMu.Lock()
	defer func() {
		closed = true
		streamMu.Unlock()
	}()
	if !streamed {
		if err != nil {
			writeClassifiedError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, res)
		return
	}

	if err != nil {
		appErr := desktop.ClassifyError(err)
		outcome := desktop.ErrorOutcome(err)
		if outcome == "" {
			outcome = defaultOutcomeForAppError(appErr)
		}
		writeNDJSONFrame(w, flusher, AccountAuthStreamEvent{
			Type:    "error",
			Error:   appErr,
			Outcome: outcome,
		})
		return
	}
	rCopy := res
	writeNDJSONFrame(w, flusher, AccountAuthStreamEvent{
		Type:   "result",
		Result: &rCopy,
	})
}

func (s *Server) handleAccountsRefresh(w http.ResponseWriter, r *http.Request) {
	crud, ok := s.requireCRUD(w)
	if !ok {
		return
	}
	var req AccountIDRequest
	if !decodeJSONBody(w, r, &req) {
		return
	}
	acct, err := crud.RefreshAccount(req.ID)
	if err != nil {
		writeClassifiedError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, AccountMutationResponse{Account: acct})
}

func (s *Server) handleAccountsDelete(w http.ResponseWriter, r *http.Request) {
	crud, ok := s.requireCRUD(w)
	if !ok {
		return
	}
	var req AccountIDRequest
	if !decodeJSONBody(w, r, &req) {
		return
	}
	acct, err := crud.DeleteAccount(req.ID)
	if err != nil {
		writeClassifiedError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, AccountMutationResponse{Account: acct})
}

// --- runtimeController CRUDController implementation ---

var _ CRUDController = (*runtimeController)(nil)

func (c *runtimeController) ListSettings() ([]desktop.SettingValue, error) {
	if c == nil || c.rt == nil {
		return nil, desktop.NewAppError(desktop.ErrCodeAppNotReady, "应用还没有准备好", "", nil)
	}
	return desktop.ListSettingsReadOnly(c.rt.Paths())
}

func (c *runtimeController) GetSetting(key string) (desktop.SettingValue, error) {
	if c == nil || c.rt == nil {
		return desktop.SettingValue{}, desktop.NewAppError(desktop.ErrCodeAppNotReady, "应用还没有准备好", "", nil)
	}
	return desktop.GetSettingReadOnly(c.rt.Paths(), key)
}

func (c *runtimeController) ApplySettings(updates map[string]string) (desktop.SettingsApplyResult, error) {
	if c == nil || c.rt == nil {
		return desktop.SettingsApplyResult{Outcome: desktop.OutcomeUnchanged}, desktop.NewAppError(desktop.ErrCodeAppNotReady, "应用还没有准备好", "", nil)
	}
	return c.rt.ApplySettings(updates)
}

func (c *runtimeController) ResetSetting(key string) (desktop.SettingsApplyResult, error) {
	if c == nil || c.rt == nil {
		return desktop.SettingsApplyResult{Outcome: desktop.OutcomeUnchanged}, desktop.NewAppError(desktop.ErrCodeAppNotReady, "应用还没有准备好", "", nil)
	}
	return c.rt.ResetSetting(key)
}

func (c *runtimeController) ListClientKeys(reveal bool) ([]desktop.ClientKeyRecord, error) {
	return c.rt.ListClientKeys(reveal)
}

func (c *runtimeController) AddClientKey(value, label string) (desktop.ClientKeyRecord, error) {
	return c.rt.AddClientKey(value, label)
}

func (c *runtimeController) LabelClientKey(ref, label string, clear bool) (desktop.ClientKeyRecord, error) {
	return c.rt.LabelClientKey(ref, label, clear)
}

func (c *runtimeController) RotateClientKey(ref string) (desktop.ClientKeyRecord, error) {
	return c.rt.RotateClientKey(ref)
}

func (c *runtimeController) DeleteClientKey(ref string) (desktop.ClientKeyRecord, error) {
	return c.rt.DeleteClientKey(ref)
}

func (c *runtimeController) ListCustomSources(search string) ([]desktop.APISource, error) {
	return c.rt.ListCustomSources(search)
}

func (c *runtimeController) ShowCustomSource(id string) (desktop.APISourceDetail, error) {
	return c.rt.ShowCustomSource(id)
}

func (c *runtimeController) ListProviderTemplates(ctx context.Context, refresh bool, search string) ([]desktop.ProviderTemplate, error) {
	return c.rt.ListProviderTemplates(ctx, refresh, search)
}

func (c *runtimeController) AddTemplateSource(templateID, apiKey string) (desktop.APISource, error) {
	return c.rt.AddTemplateSource(templateID, apiKey)
}

func (c *runtimeController) AddCustomSource(apiKey, rawBaseURL string) (desktop.APISource, error) {
	return c.rt.AddCustomSource(apiKey, rawBaseURL)
}

func (c *runtimeController) RefreshCustomSource(id string) (desktop.APISource, error) {
	return c.rt.RefreshCustomSource(id)
}

func (c *runtimeController) DeleteCustomSource(id string) error {
	return c.rt.DeleteCustomSource(id)
}

func (c *runtimeController) ListAccounts(serviceFilter string) ([]desktop.AccountRecord, error) {
	return c.rt.ListAccounts(serviceFilter)
}

func (c *runtimeController) ShowAccount(id string) (desktop.AccountDetailRecord, error) {
	return c.rt.ShowAccount(id)
}

func (c *runtimeController) LoginAccount(ctx context.Context, req desktop.LoginRequest) (desktop.LoginResult, error) {
	return c.rt.LoginAccount(ctx, req)
}

func (c *runtimeController) ReauthorizeAccount(ctx context.Context, id string, req desktop.LoginRequest) (desktop.LoginResult, error) {
	return c.rt.ReauthorizeAccountWithOptions(ctx, id, req)
}

func (c *runtimeController) RefreshAccount(id string) (desktop.AccountRecord, error) {
	return c.rt.RefreshAccount(id)
}

func (c *runtimeController) DeleteAccount(id string) (desktop.AccountRecord, error) {
	return c.rt.DeleteManagedAccount(id)
}
