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

	// Tier 1 local loopback control endpoints.
	PathStatus         = "/_akproxy/v1/status"
	PathPlugins        = "/_akproxy/v1/plugins"
	PathServiceStart   = "/_akproxy/v1/service/start"
	PathServiceStop    = "/_akproxy/v1/service/stop"
	PathServiceRestart = "/_akproxy/v1/service/restart"
	PathServicePortFix = "/_akproxy/v1/service/port-fix"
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
	Error desktop.AppError `json:"error"`
}

// HTTPStatusForError maps a structured desktop.AppError code to a clean HTTP status code.
func HTTPStatusForError(appErr *desktop.AppError) int {
	if appErr == nil {
		return http.StatusInternalServerError
	}
	switch appErr.Code {
	case desktop.ErrCodePortInUse,
		desktop.ErrCodeLoginInProgress,
		desktop.ErrCodeServiceAlreadyUp,
		desktop.ErrCodeServiceNotRunning,
		desktop.ErrCodeDuplicateSource,
		desktop.ErrCodeDuplicateClientKey,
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
