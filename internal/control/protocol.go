package control

import (
	"errors"
	"net/http"

	"akproxy/internal/desktop"
)

const (
	// ControlVersion is the Tier 1 control plane protocol version advertised in X-Akproxy-Control-Version.
	ControlVersion = "1"

	// HeaderControlVersion identifies the control plane protocol version on every response.
	HeaderControlVersion = "X-Akproxy-Control-Version"

	// HeaderAppVersion identifies the host build version on every response.
	HeaderAppVersion = "X-Akproxy-Version"

	// MediaTypeNDJSON is the streaming media type used when device-code frames are emitted during login/reauth.
	MediaTypeNDJSON = "application/x-ndjson"

	// Tier 1 local loopback control endpoints.
	PathStatus         = "/_akproxy/v1/status"
	PathServiceStart   = "/_akproxy/v1/service/start"
	PathServiceStop    = "/_akproxy/v1/service/stop"
	PathServiceRestart = "/_akproxy/v1/service/restart"
	PathServicePortFix = "/_akproxy/v1/service/port-fix"

	// Tier 1 CRUD endpoints (settings, client keys, API sources, accounts).
	PathSettings         = "/_akproxy/v1/settings"
	PathSettingsApply    = "/_akproxy/v1/settings/apply"
	PathSettingsReset    = "/_akproxy/v1/settings/reset"
	PathKeys             = "/_akproxy/v1/keys"
	PathKeysAdd          = "/_akproxy/v1/keys/add"
	PathKeysLabel        = "/_akproxy/v1/keys/label"
	PathKeysRotate       = "/_akproxy/v1/keys/rotate"
	PathKeysDelete       = "/_akproxy/v1/keys/delete"
	PathSources          = "/_akproxy/v1/sources"
	PathSourcesShow      = "/_akproxy/v1/sources/show"
	PathSourcesTemplates = "/_akproxy/v1/sources/templates"
	PathSourcesAdd       = "/_akproxy/v1/sources/add"
	PathSourcesRefresh   = "/_akproxy/v1/sources/refresh"
	PathSourcesDelete    = "/_akproxy/v1/sources/delete"
	PathAccounts         = "/_akproxy/v1/accounts"
	PathAccountsShow     = "/_akproxy/v1/accounts/show"
	PathAccountsLogin    = "/_akproxy/v1/accounts/login"
	PathAccountsReauth   = "/_akproxy/v1/accounts/reauth"
	PathAccountsRefresh  = "/_akproxy/v1/accounts/refresh"
	PathAccountsDelete   = "/_akproxy/v1/accounts/delete"
)

var (
	// ErrStaleDaemon indicates the running host predates or does not match this control protocol/endpoint.
	ErrStaleDaemon = errors.New("running host control plane is stale or incompatible")

	// ErrControlUnavailable indicates no reachable live Tier 1 control plane matches the profile.
	ErrControlUnavailable = errors.New("local control plane is unavailable")
)

// StatusCounts summarizes configured profile entities reported by GET /_akproxy/v1/status.
type StatusCounts struct {
	ClientKeys      int `json:"clientKeys"`
	APISources      int `json:"apiSources"`
	OAuthAccounts   int `json:"oauthAccounts"`
	KeyPlanAccounts int `json:"keyPlanAccounts"`
	TotalAccounts   int `json:"totalAccounts"`
}

// Capabilities describes what operations the live host control plane supports.
type Capabilities struct {
	Mode                  string `json:"mode"`
	CanControlService     bool   `json:"canControlService"`
	CanManagePlugins      bool   `json:"canManagePlugins"`
	CanRunLivePluginUsage bool   `json:"canRunLivePluginUsage"`
	CanImportLocal        bool   `json:"canImportLocal"`
	CanMutateOffline      bool   `json:"canMutateOffline"`
	SupportsRemoteLogin   bool   `json:"supportsRemoteLogin"`
}

// StatusPayload is the live mutable host status returned by Tier 1 control endpoints.
type StatusPayload struct {
	AppName         string            `json:"appName"`
	Version         string            `json:"version"`
	Mode            string            `json:"mode"`
	Initialized     bool              `json:"initialized"`
	ConfigDir       string            `json:"configDir"`
	ProxyRunning    bool              `json:"proxyRunning"`
	ProxyAddr       string            `json:"proxyAddr,omitempty"`
	ProxyTLS        bool              `json:"proxyTls"`
	SavedAddress    string            `json:"savedAddress,omitempty"`
	PublicURL       string            `json:"publicUrl,omitempty"`
	ListenMode      string            `json:"listenMode,omitempty"`
	ProxyMode       string            `json:"proxyMode,omitempty"`
	RoutingStrategy string            `json:"routingStrategy,omitempty"`
	AllInterfaces   bool              `json:"allInterfaces,omitempty"`
	RestartRequired bool              `json:"restartRequired,omitempty"`
	Draining        bool              `json:"draining,omitempty"`
	LoginActive     bool              `json:"loginActive,omitempty"`
	Port            int               `json:"port,omitempty"`
	Error           string            `json:"error,omitempty"`
	ErrorDetail     *desktop.AppError `json:"errorDetail,omitempty"`
	Counts          StatusCounts      `json:"counts"`
	Capabilities    Capabilities      `json:"capabilities"`
	Warnings        []string          `json:"warnings,omitempty"`
}

// ErrorResponse is the structured JSON error envelope returned by control endpoints.
type ErrorResponse struct {
	Error   desktop.AppError `json:"error"`
	Outcome string           `json:"outcome,omitempty"`
}

// SettingsListResponse wraps GET /_akproxy/v1/settings responses.
type SettingsListResponse struct {
	Values []desktop.SettingValue `json:"values"`
}

// SettingsApplyRequest is the JSON body for POST /_akproxy/v1/settings/apply.
type SettingsApplyRequest struct {
	Updates map[string]string `json:"updates"`
}

// SettingsResetRequest is the JSON body for POST /_akproxy/v1/settings/reset.
type SettingsResetRequest struct {
	Key string `json:"key"`
}

// KeysListResponse wraps GET /_akproxy/v1/keys responses.
type KeysListResponse struct {
	Keys []desktop.ClientKeyRecord `json:"keys"`
}

// KeyAddRequest is the JSON body for POST /_akproxy/v1/keys/add.
type KeyAddRequest struct {
	Value string `json:"value,omitempty"`
	Label string `json:"label,omitempty"`
}

// KeyLabelRequest is the JSON body for POST /_akproxy/v1/keys/label.
type KeyLabelRequest struct {
	Ref   string `json:"ref"`
	Label string `json:"label,omitempty"`
	Clear bool   `json:"clear,omitempty"`
}

// KeyRefRequest is the JSON body for POST /_akproxy/v1/keys/rotate and /delete.
type KeyRefRequest struct {
	Ref string `json:"ref"`
}

// KeyMutationResponse wraps add/label/rotate/delete client key responses.
type KeyMutationResponse struct {
	Key desktop.ClientKeyRecord `json:"key"`
}

// SourcesListResponse wraps GET /_akproxy/v1/sources responses.
type SourcesListResponse struct {
	Sources []desktop.APISource `json:"sources"`
}

// ProviderTemplatesResponse wraps GET /_akproxy/v1/sources/templates responses.
type ProviderTemplatesResponse struct {
	Templates []desktop.ProviderTemplate `json:"templates"`
}

// SourceAddRequest is the JSON body for POST /_akproxy/v1/sources/add.
// Set either TemplateID or BaseURL (never both).
type SourceAddRequest struct {
	TemplateID string `json:"templateId,omitempty"`
	BaseURL    string `json:"baseUrl,omitempty"`
	APIKey     string `json:"apiKey"`
}

// SourceIDRequest is the JSON body for POST /_akproxy/v1/sources/refresh and /delete.
type SourceIDRequest struct {
	ID string `json:"id"`
}

// SourceMutationResponse wraps add/refresh API source responses.
type SourceMutationResponse struct {
	Source desktop.APISource `json:"source"`
}

// DeleteResponse confirms deletion of a resource by ID.
type DeleteResponse struct {
	Deleted bool   `json:"deleted"`
	ID      string `json:"id"`
}

// AccountsListResponse wraps GET /_akproxy/v1/accounts responses.
type AccountsListResponse struct {
	Accounts []desktop.AccountRecord `json:"accounts"`
}

// AccountLoginRequest is the JSON body for POST /_akproxy/v1/accounts/login.
type AccountLoginRequest struct {
	Service        string                        `json:"service"`
	Site           string                        `json:"site,omitempty"`
	APIKey         string                        `json:"apiKey,omitempty"`
	NoOpen         bool                          `json:"noOpen,omitempty"`
	TimeoutSeconds int                           `json:"timeoutSeconds,omitempty"`
	OnDeviceCode   func(desktop.DeviceLoginCode) `json:"-"`
}

// AccountReauthRequest is the JSON body for POST /_akproxy/v1/accounts/reauth.
type AccountReauthRequest struct {
	ID             string                        `json:"id"`
	NoOpen         bool                          `json:"noOpen,omitempty"`
	TimeoutSeconds int                           `json:"timeoutSeconds,omitempty"`
	OnDeviceCode   func(desktop.DeviceLoginCode) `json:"-"`
}

// AccountAuthStreamEvent is one NDJSON frame streamed during POST /_akproxy/v1/accounts/{login,reauth}
// when Accept: application/x-ndjson is requested and a device-code prompt is emitted.
type AccountAuthStreamEvent struct {
	Type       string                   `json:"type"`
	DeviceCode *desktop.DeviceLoginCode `json:"deviceCode,omitempty"`
	Result     *desktop.LoginResult     `json:"result,omitempty"`
	Error      *desktop.AppError        `json:"error,omitempty"`
	Outcome    string                   `json:"outcome,omitempty"`
}

// AccountIDRequest is the JSON body for POST /_akproxy/v1/accounts/refresh and /delete.
type AccountIDRequest struct {
	ID string `json:"id"`
}

// AccountMutationResponse wraps refresh/delete account responses.
type AccountMutationResponse struct {
	Account desktop.AccountRecord `json:"account"`
}

// HTTPStatusForError maps a structured desktop.AppError code to a clean HTTP status code.
func HTTPStatusForError(appErr *desktop.AppError) int {
	if appErr == nil {
		return http.StatusInternalServerError
	}
	if appErr.Params != nil {
		switch appErr.Params["reason"] {
		case "invalid_value", "invalid_ref", "numeric_index_rejected":
			return http.StatusBadRequest
		}
	}
	switch appErr.Code {
	case desktop.ErrCodePortInUse,
		desktop.ErrCodeLoginInProgress,
		desktop.ErrCodeServiceAlreadyUp,
		desktop.ErrCodeServiceNotRunning,
		desktop.ErrCodeDuplicateSource,
		desktop.ErrCodeDuplicateClientKey,
		desktop.ErrCodeAccountMismatch,
		desktop.ErrCodeUpdateBusy:
		return http.StatusConflict
	case desktop.ErrCodeInvalidPort,
		desktop.ErrCodeInvalidListenHost,
		desktop.ErrCodeInvalidListenScope,
		desktop.ErrCodeInvalidProxyURL,
		desktop.ErrCodeInvalidRouting,
		desktop.ErrCodeTLSCertRequired,
		desktop.ErrCodeInvalidAuthDir,
		desktop.ErrCodeNoClientKeys,
		desktop.ErrCodeInvalidBaseURL,
		desktop.ErrCodeEmptyAPIKey,
		desktop.ErrCodeInvalidCallback,
		desktop.ErrCodeInvalidAccount,
		desktop.ErrCodeInvalidLanguage,
		desktop.ErrCodeInvalidCheckInterval,
		desktop.ErrCodeUnsupportedProvider,
		desktop.ErrCodeTemplateNotSelected,
		desktop.ErrCodeTemplateNotProxy:
		return http.StatusBadRequest
	case desktop.ErrCodeAuthInvalid:
		return http.StatusUnauthorized
	case desktop.ErrCodeNotFound:
		return http.StatusNotFound
	case desktop.ErrCodeAppNotReady,
		desktop.ErrCodeCatalogUnavailable:
		return http.StatusServiceUnavailable
	case desktop.ErrCodeServiceStartTimeout,
		desktop.ErrCodeServiceStopTimeout,
		desktop.ErrCodeUpstreamTimeout:
		return http.StatusGatewayTimeout
	default:
		return http.StatusInternalServerError
	}
}
