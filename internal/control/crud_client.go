package control

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"akproxy/internal/desktop"
)

const defaultLongOpTimeout = 16 * time.Minute

func (c *Client) longOpHTTPClient() *http.Client {
	if c == nil || c.transport == nil {
		return nil
	}
	return &http.Client{
		Transport: c.transport,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

// --- Settings ---

// ListSettings fetches all 9 canonical settings (with sensitive values redacted) from GET /_akproxy/v1/settings.
func (c *Client) ListSettings(ctx context.Context) ([]desktop.SettingValue, error) {
	var out SettingsListResponse
	if err := c.doJSON(ctx, http.MethodGet, PathSettings, nil, &out); err != nil {
		return nil, err
	}
	return out.Values, nil
}

// GetSetting fetches a single canonical setting from GET /_akproxy/v1/settings?key=<key>.
func (c *Client) GetSetting(ctx context.Context, key string) (desktop.SettingValue, error) {
	q := url.Values{}
	q.Set("key", strings.TrimSpace(key))
	var out SettingsListResponse
	if err := c.doJSON(ctx, http.MethodGet, PathSettings+"?"+q.Encode(), nil, &out); err != nil {
		return desktop.SettingValue{}, err
	}
	if len(out.Values) == 0 {
		return desktop.SettingValue{}, desktop.NewAppError(desktop.ErrCodeNotFound, "setting not found", "", map[string]string{"resource": "setting", "key": key})
	}
	return out.Values[0], nil
}

// ApplySettings validates and applies one or more canonical settings via POST /_akproxy/v1/settings/apply.
func (c *Client) ApplySettings(ctx context.Context, updates map[string]string) (desktop.SettingsApplyResult, error) {
	var out desktop.SettingsApplyResult
	if err := c.doJSON(ctx, http.MethodPost, PathSettingsApply, SettingsApplyRequest{Updates: updates}, &out); err != nil {
		if o := desktop.ErrorOutcome(err); o != "" {
			out.Outcome = o
		}
		return out, err
	}
	return out, nil
}

// ResetSetting restores a single canonical setting to its default via POST /_akproxy/v1/settings/reset.
func (c *Client) ResetSetting(ctx context.Context, key string) (desktop.SettingsApplyResult, error) {
	var out desktop.SettingsApplyResult
	if err := c.doJSON(ctx, http.MethodPost, PathSettingsReset, SettingsResetRequest{Key: key}, &out); err != nil {
		if o := desktop.ErrorOutcome(err); o != "" {
			out.Outcome = o
		}
		return out, err
	}
	return out, nil
}

// --- Client API Keys ---

// ListClientKeys lists client API keys from GET /_akproxy/v1/keys (masked unless reveal is true).
func (c *Client) ListClientKeys(ctx context.Context, reveal bool) ([]desktop.ClientKeyRecord, error) {
	path := PathKeys
	if reveal {
		path += "?reveal=1"
	}
	var out KeysListResponse
	if err := c.doJSON(ctx, http.MethodGet, path, nil, &out); err != nil {
		return nil, err
	}
	return out.Keys, nil
}

// AddClientKey adds or generates a client API key via POST /_akproxy/v1/keys/add.
func (c *Client) AddClientKey(ctx context.Context, value, label string) (desktop.ClientKeyRecord, error) {
	var out KeyMutationResponse
	if err := c.doJSON(ctx, http.MethodPost, PathKeysAdd, KeyAddRequest{Value: value, Label: label}, &out); err != nil {
		return desktop.ClientKeyRecord{}, err
	}
	return out.Key, nil
}

// LabelClientKey sets or clears a client key label via POST /_akproxy/v1/keys/label.
func (c *Client) LabelClientKey(ctx context.Context, ref, label string, clear bool) (desktop.ClientKeyRecord, error) {
	var out KeyMutationResponse
	if err := c.doJSON(ctx, http.MethodPost, PathKeysLabel, KeyLabelRequest{Ref: ref, Label: label, Clear: clear}, &out); err != nil {
		return desktop.ClientKeyRecord{}, err
	}
	return out.Key, nil
}

// RotateClientKey rotates a client API key via POST /_akproxy/v1/keys/rotate.
func (c *Client) RotateClientKey(ctx context.Context, ref string) (desktop.ClientKeyRecord, error) {
	var out KeyMutationResponse
	if err := c.doJSON(ctx, http.MethodPost, PathKeysRotate, KeyRefRequest{Ref: ref}, &out); err != nil {
		return desktop.ClientKeyRecord{}, err
	}
	return out.Key, nil
}

// DeleteClientKey deletes a client API key via POST /_akproxy/v1/keys/delete.
func (c *Client) DeleteClientKey(ctx context.Context, ref string) (desktop.ClientKeyRecord, error) {
	var out KeyMutationResponse
	if err := c.doJSON(ctx, http.MethodPost, PathKeysDelete, KeyRefRequest{Ref: ref}, &out); err != nil {
		return desktop.ClientKeyRecord{}, err
	}
	return out.Key, nil
}

// --- API Sources ---

// ListCustomSources lists custom API sources from GET /_akproxy/v1/sources.
func (c *Client) ListCustomSources(ctx context.Context, search string) ([]desktop.APISource, error) {
	path := PathSources
	if s := strings.TrimSpace(search); s != "" {
		q := url.Values{}
		q.Set("search", s)
		path += "?" + q.Encode()
	}
	var out SourcesListResponse
	if err := c.doJSON(ctx, http.MethodGet, path, nil, &out); err != nil {
		return nil, err
	}
	return out.Sources, nil
}

// ShowCustomSource fetches a read-only custom source snapshot from GET /_akproxy/v1/sources/show.
func (c *Client) ShowCustomSource(ctx context.Context, id string) (desktop.APISourceDetail, error) {
	q := url.Values{}
	q.Set("id", strings.TrimSpace(id))
	var out desktop.APISourceDetail
	if err := c.doJSON(ctx, http.MethodGet, PathSourcesShow+"?"+q.Encode(), nil, &out); err != nil {
		return desktop.APISourceDetail{}, err
	}
	return out, nil
}

// ListProviderTemplates lists proxyable models.dev templates from GET /_akproxy/v1/sources/templates.
func (c *Client) ListProviderTemplates(ctx context.Context, refresh bool, search string) ([]desktop.ProviderTemplate, error) {
	q := url.Values{}
	if refresh {
		q.Set("refresh", "1")
	}
	if s := strings.TrimSpace(search); s != "" {
		q.Set("search", s)
	}
	path := PathSourcesTemplates
	if encoded := q.Encode(); encoded != "" {
		path += "?" + encoded
	}
	var out ProviderTemplatesResponse
	if err := c.doJSON(ctx, http.MethodGet, path, nil, &out); err != nil {
		return nil, err
	}
	return out.Templates, nil
}

// AddSource adds a template or custom API source via POST /_akproxy/v1/sources/add.
func (c *Client) AddSource(ctx context.Context, req SourceAddRequest) (desktop.APISource, error) {
	var out SourceMutationResponse
	if err := c.doJSON(ctx, http.MethodPost, PathSourcesAdd, req, &out); err != nil {
		return desktop.APISource{}, err
	}
	return out.Source, nil
}

// RefreshCustomSource re-probes a custom API source via POST /_akproxy/v1/sources/refresh.
func (c *Client) RefreshCustomSource(ctx context.Context, id string) (desktop.APISource, error) {
	var out SourceMutationResponse
	if err := c.doJSON(ctx, http.MethodPost, PathSourcesRefresh, SourceIDRequest{ID: id}, &out); err != nil {
		return desktop.APISource{}, err
	}
	return out.Source, nil
}

// DeleteCustomSource removes a custom API source via POST /_akproxy/v1/sources/delete.
func (c *Client) DeleteCustomSource(ctx context.Context, id string) error {
	var out DeleteResponse
	return c.doJSON(ctx, http.MethodPost, PathSourcesDelete, SourceIDRequest{ID: id}, &out)
}

// --- Accounts & Subscriptions ---

// ListAccounts lists unified OAuth/device and key-plan accounts from GET /_akproxy/v1/accounts.
func (c *Client) ListAccounts(ctx context.Context, serviceFilter string) ([]desktop.AccountRecord, error) {
	path := PathAccounts
	if s := strings.TrimSpace(serviceFilter); s != "" {
		q := url.Values{}
		q.Set("service", s)
		path += "?" + q.Encode()
	}
	var out AccountsListResponse
	if err := c.doJSON(ctx, http.MethodGet, path, nil, &out); err != nil {
		return nil, err
	}
	return out.Accounts, nil
}

// ShowAccount fetches a pure read-only account snapshot from GET /_akproxy/v1/accounts/show.
func (c *Client) ShowAccount(ctx context.Context, id string) (desktop.AccountDetailRecord, error) {
	q := url.Values{}
	q.Set("id", strings.TrimSpace(id))
	var out desktop.AccountDetailRecord
	if err := c.doJSON(ctx, http.MethodGet, PathAccountsShow+"?"+q.Encode(), nil, &out); err != nil {
		return desktop.AccountDetailRecord{}, err
	}
	return out, nil
}

// LoginAccount initiates a built-in OAuth, device, or key-plan login via POST /_akproxy/v1/accounts/login.
// When req.OnDeviceCode is non-nil, the client negotiates NDJSON streaming so device-code prompts are delivered immediately.
func (c *Client) LoginAccount(ctx context.Context, req AccountLoginRequest) (desktop.LoginResult, error) {
	return c.doAccountAuth(ctx, PathAccountsLogin, req, req.TimeoutSeconds, req.OnDeviceCode)
}

// ReauthorizeAccount reauthorizes an existing OAuth/device account via POST /_akproxy/v1/accounts/reauth.
// When req.OnDeviceCode is non-nil, the client negotiates NDJSON streaming so device-code prompts are delivered immediately.
func (c *Client) ReauthorizeAccount(ctx context.Context, req AccountReauthRequest) (desktop.LoginResult, error) {
	return c.doAccountAuth(ctx, PathAccountsReauth, req, req.TimeoutSeconds, req.OnDeviceCode)
}

func accountAuthClientTimeout(timeoutSeconds int) time.Duration {
	if timeoutSeconds > 0 {
		return time.Duration(timeoutSeconds)*time.Second + 30*time.Second
	}
	return defaultLongOpTimeout
}

func (c *Client) doAccountAuth(ctx context.Context, path string, reqBody any, timeoutSeconds int, onDeviceCode func(desktop.DeviceLoginCode)) (desktop.LoginResult, error) {
	if c == nil || c.transport == nil {
		return desktop.LoginResult{}, ErrControlUnavailable
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, accountAuthClientTimeout(timeoutSeconds))
		defer cancel()
	}
	if onDeviceCode == nil {
		var out desktop.LoginResult
		if err := c.doJSONWithClient(ctx, c.longOpHTTPClient(), http.MethodPost, path, reqBody, &out); err != nil {
			return desktop.LoginResult{}, err
		}
		return out, nil
	}

	encoded, err := json.Marshal(reqBody)
	if err != nil {
		return desktop.LoginResult{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+path, bytes.NewReader(encoded))
	if err != nil {
		return desktop.LoginResult{}, err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Accept", MediaTypeNDJSON+", application/json")
	req.Header.Set("Content-Type", "application/json; charset=utf-8")

	resp, err := c.longOpHTTPClient().Do(req)
	if err != nil {
		return desktop.LoginResult{}, err
	}
	defer resp.Body.Close()

	ctrlVer := strings.TrimSpace(resp.Header.Get(HeaderControlVersion))
	if ctrlVer == "" || ctrlVer != ControlVersion {
		return desktop.LoginResult{}, fmt.Errorf("%w: unexpected control version %q (HTTP %d)", ErrStaleDaemon, ctrlVer, resp.StatusCode)
	}

	ct := strings.ToLower(strings.TrimSpace(resp.Header.Get("Content-Type")))
	if resp.StatusCode == http.StatusOK && strings.HasPrefix(ct, MediaTypeNDJSON) {
		dec := json.NewDecoder(io.LimitReader(resp.Body, maxResponseBytes))
		for {
			var ev AccountAuthStreamEvent
			if err := dec.Decode(&ev); err != nil {
				if errors.Is(err, io.EOF) {
					return desktop.LoginResult{}, errors.New("control plane auth stream ended without a terminal event")
				}
				return desktop.LoginResult{}, fmt.Errorf("decode control plane auth stream: %w", err)
			}
			switch ev.Type {
			case "device_code":
				if ev.DeviceCode != nil {
					onDeviceCode(*ev.DeviceCode)
				}
			case "result":
				if ev.Result != nil {
					return *ev.Result, nil
				}
				return desktop.LoginResult{}, nil
			case "error":
				if ev.Error != nil && ev.Error.Code != "" {
					appErr := *ev.Error
					if ev.Outcome != "" {
						return desktop.LoginResult{}, desktop.WrapOutcomeError(ev.Outcome, &appErr)
					}
					return desktop.LoginResult{}, &appErr
				}
				return desktop.LoginResult{}, errors.New("control plane auth stream returned error")
			}
		}
	}

	// Non-streaming JSON response (OnDeviceCode never fired or immediate error).
	body, readErr := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if readErr != nil {
		return desktop.LoginResult{}, readErr
	}
	if len(body) > maxResponseBytes {
		return desktop.LoginResult{}, errors.New("control plane response exceeded size limit")
	}
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		var out desktop.LoginResult
		if err := json.Unmarshal(body, &out); err != nil {
			return desktop.LoginResult{}, fmt.Errorf("decode control plane response: %w", err)
		}
		return out, nil
	}

	var errResp ErrorResponse
	decodedErr := json.Unmarshal(body, &errResp) == nil && errResp.Error.Code != ""
	if resp.StatusCode == http.StatusNotFound {
		if decodedErr && errResp.Error.Code == desktop.ErrCodeNotFound &&
			errResp.Error.Params != nil &&
			errResp.Error.Params["resource"] != "" &&
			errResp.Error.Params["resource"] != "endpoint" {
			appErr := errResp.Error
			if errResp.Outcome != "" {
				return desktop.LoginResult{}, desktop.WrapOutcomeError(errResp.Outcome, &appErr)
			}
			return desktop.LoginResult{}, &appErr
		}
		return desktop.LoginResult{}, fmt.Errorf("%w: endpoint %s returned 404", ErrStaleDaemon, path)
	}
	if decodedErr {
		appErr := errResp.Error
		if errResp.Outcome != "" {
			return desktop.LoginResult{}, desktop.WrapOutcomeError(errResp.Outcome, &appErr)
		}
		return desktop.LoginResult{}, &appErr
	}
	return desktop.LoginResult{}, fmt.Errorf("control plane returned HTTP %d", resp.StatusCode)
}

// RefreshAccount refreshes a key-plan account's catalog via POST /_akproxy/v1/accounts/refresh.
func (c *Client) RefreshAccount(ctx context.Context, id string) (desktop.AccountRecord, error) {
	var out AccountMutationResponse
	if err := c.doJSON(ctx, http.MethodPost, PathAccountsRefresh, AccountIDRequest{ID: id}, &out); err != nil {
		return desktop.AccountRecord{}, err
	}
	return out.Account, nil
}

// DeleteAccount deletes an OAuth/device or key-plan account via POST /_akproxy/v1/accounts/delete.
func (c *Client) DeleteAccount(ctx context.Context, id string) (desktop.AccountRecord, error) {
	var out AccountMutationResponse
	if err := c.doJSON(ctx, http.MethodPost, PathAccountsDelete, AccountIDRequest{ID: id}, &out); err != nil {
		return desktop.AccountRecord{}, err
	}
	return out.Account, nil
}
