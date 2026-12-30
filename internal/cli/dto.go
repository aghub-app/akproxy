package cli

// cliSchemaVersion is the schema version emitted in versioned CLI --json DTOs.
const cliSchemaVersion = 1

// ModelsDTO is the CLI-owned JSON output for `models --json`.
type ModelsDTO struct {
	SchemaVersion int      `json:"schemaVersion"`
	ProxyURL      string   `json:"proxyUrl"`
	Filter        string   `json:"filter,omitempty"`
	DefaultModel  string   `json:"defaultModel,omitempty"`
	Total         int      `json:"total"`
	Count         int      `json:"count"`
	Models        []string `json:"models"`
}

// AgentInfoDTO describes one coding agent's installation status.
type AgentInfoDTO struct {
	Name      string `json:"name"`
	Installed bool   `json:"installed"`
	Path      string `json:"path,omitempty"`
}

// AgentListDTO is the CLI-owned JSON output for `agent list --json` / `agents --json`.
type AgentListDTO struct {
	SchemaVersion int            `json:"schemaVersion"`
	Agents        []AgentInfoDTO `json:"agents"`
}

// AgentModelResolutionDTO explains how the effective launch model was selected.
type AgentModelResolutionDTO struct {
	Effective    string `json:"effective"`
	Source       string `json:"source"` // "--model", "cli.json", "heuristic", "first"
	Saved        string `json:"saved,omitempty"`
	InCatalog    bool   `json:"inCatalog"`
	CatalogCount int    `json:"catalogCount"`
}

// AgentProxyResolutionDTO explains how the proxy URL was resolved.
type AgentProxyResolutionDTO struct {
	URL    string `json:"url"`
	Source string `json:"source"` // "--port", "AKPROXY_PORT", "config.yaml"
	TLS    bool   `json:"tls"`
}

// ClientKeyDTO describes a selected client API key (masked unless --reveal).
type ClientKeyDTO struct {
	Index     int    `json:"index"`
	ID        string `json:"id"`
	Label     string `json:"label,omitempty"`
	KeyMask   string `json:"keyMask"`
	APIKey    string `json:"apiKey,omitempty"`
	Source    string `json:"source,omitempty"`
	Ref       string `json:"ref,omitempty"`
	CreatedAt string `json:"createdAt,omitempty"`
}

// VirtualFileDTO represents a temporary file that would be injected at launch.
type VirtualFileDTO struct {
	Path    string `json:"path"`
	Content string `json:"content"`
}

// AgentInspectDTO is the CLI-owned JSON output for `agent inspect <agent> --json`.
type AgentInspectDTO struct {
	SchemaVersion int                     `json:"schemaVersion"`
	Agent         string                  `json:"agent"`
	Installed     bool                    `json:"installed"`
	BinaryPath    string                  `json:"binaryPath,omitempty"`
	Revealed      bool                    `json:"revealed"`
	Model         AgentModelResolutionDTO `json:"model"`
	Proxy         AgentProxyResolutionDTO `json:"proxy"`
	ClientKey     ClientKeyDTO            `json:"clientKey"`
	Argv          []string                `json:"argv"`
	Env           map[string]string       `json:"env"`
	ClearEnv      []string                `json:"clearEnv"`
	VirtualFiles  []VirtualFileDTO        `json:"virtualFiles"`
	Notes         []string                `json:"notes,omitempty"`
}

// StatusCountsDTO summarizes configured profile entities.
type StatusCountsDTO struct {
	ClientKeys      int `json:"clientKeys"`
	APISources      int `json:"apiSources"`
	OAuthAccounts   int `json:"oauthAccounts"`
	KeyPlanAccounts int `json:"keyPlanAccounts"`
	TotalAccounts   int `json:"totalAccounts"`
}

// StatusDTO is the CLI-owned JSON output for `status --json`.
type StatusDTO struct {
	SchemaVersion   int             `json:"schemaVersion"`
	AppName         string          `json:"appName"`
	Version         string          `json:"version"`
	Initialized     bool            `json:"initialized"`
	ConfigDir       string          `json:"configDir"`
	BackendMode     BackendMode     `json:"backendMode"`
	Capabilities    Capabilities    `json:"capabilities"`
	ProxyRunning    bool            `json:"proxyRunning"`
	BoundAddress    string          `json:"boundAddress,omitempty"`
	SavedAddress    string          `json:"savedAddress,omitempty"`
	PublicURL       string          `json:"publicUrl,omitempty"`
	ListenMode      string          `json:"listenMode,omitempty"`
	ProxyMode       string          `json:"proxyMode,omitempty"`
	RoutingStrategy string          `json:"routingStrategy,omitempty"`
	Counts          StatusCountsDTO `json:"counts"`
	Warnings        []string        `json:"warnings,omitempty"`
}

// DoctorCheckStatus is the structured status of a single diagnostic check.
type DoctorCheckStatus string

const (
	CheckOK      DoctorCheckStatus = "ok"
	CheckWarn    DoctorCheckStatus = "warn"
	CheckFail    DoctorCheckStatus = "fail"
	CheckSkipped DoctorCheckStatus = "skipped"
)

// DoctorCheckDTO is one structured check in `doctor --json`.
type DoctorCheckDTO struct {
	ID      string            `json:"id"`
	Name    string            `json:"name"`
	Status  DoctorCheckStatus `json:"status"`
	Summary string            `json:"summary"`
	Detail  string            `json:"detail,omitempty"`
	Hint    string            `json:"hint,omitempty"`
}

// DoctorSummaryDTO aggregates check counts for `doctor --json`.
type DoctorSummaryDTO struct {
	OK      int    `json:"ok"`
	Warn    int    `json:"warn"`
	Fail    int    `json:"fail"`
	Skipped int    `json:"skipped"`
	Status  string `json:"status"` // "ok", "warn", "fail"
}

// DoctorDTO is the CLI-owned JSON output for `doctor --json`.
type DoctorDTO struct {
	SchemaVersion int              `json:"schemaVersion"`
	AppName       string           `json:"appName"`
	Initialized   bool             `json:"initialized"`
	Offline       bool             `json:"offline"`
	Redacted      bool             `json:"redacted"`
	ConfigDir     string           `json:"configDir"`
	Summary       DoctorSummaryDTO `json:"summary"`
	Checks        []DoctorCheckDTO `json:"checks"`
}

// ConnectDTO is the CLI-owned JSON output for `connect --json`.
type ConnectDTO struct {
	SchemaVersion    int          `json:"schemaVersion"`
	Origin           string       `json:"origin"`
	OriginSource     string       `json:"originSource"`
	BaseURL          string       `json:"baseUrl"`
	AnthropicBaseURL string       `json:"anthropicBaseUrl"`
	DocsURL          string       `json:"docsUrl"`
	OpenAPIURL       string       `json:"openApiUrl"`
	PublicURL        string       `json:"publicUrl,omitempty"`
	Key              ClientKeyDTO `json:"key"`
	Revealed         bool         `json:"revealed"`
	Curl             string       `json:"curl,omitempty"`
}

// EnvDTO is the CLI-owned JSON output for `env --json`.
type EnvDTO struct {
	SchemaVersion  int               `json:"schemaVersion"`
	Shell          string            `json:"shell"`
	Format         string            `json:"format"`
	Origin         string            `json:"origin"`
	Revealed       bool              `json:"revealed"`
	Vars           map[string]string `json:"vars"`
	OmittedSecrets []string          `json:"omittedSecrets,omitempty"`
	Hint           string            `json:"hint,omitempty"`
}

// HealthcheckDTO is the CLI-owned JSON output for `healthcheck --json`.
type HealthcheckDTO struct {
	SchemaVersion int    `json:"schemaVersion"`
	Healthy       bool   `json:"healthy"`
	Target        string `json:"target"` // "proxy" or "admin"
	URL           string `json:"url"`
	StatusCode    int    `json:"statusCode,omitempty"`
	Attempts      int    `json:"attempts"`
	ElapsedMs     int64  `json:"elapsedMs"`
	Error         string `json:"error,omitempty"`
}

// FileValidationDTO describes the validation result of one config/profile file.
type FileValidationDTO struct {
	File    string            `json:"file"`
	Path    string            `json:"path"`
	Exists  bool              `json:"exists"`
	Valid   bool              `json:"valid"`
	Status  DoctorCheckStatus `json:"status"`
	Message string            `json:"message"`
	Code    string            `json:"code,omitempty"`
	Detail  string            `json:"detail,omitempty"`
}

// SettingsValidateDTO is the CLI-owned JSON output for `setting validate --json`.
type SettingsValidateDTO struct {
	SchemaVersion int                 `json:"schemaVersion"`
	ConfigDir     string              `json:"configDir"`
	Initialized   bool                `json:"initialized"`
	Valid         bool                `json:"valid"`
	Files         []FileValidationDTO `json:"files"`
}

// VersionDTO is the CLI-owned JSON output for `version --json`.
type VersionDTO struct {
	SchemaVersion int    `json:"schemaVersion"`
	AppName       string `json:"appName"`
	Version       string `json:"version"`
	Commit        string `json:"commit,omitempty"`
	Mode          string `json:"mode"`
	Platform      string `json:"platform"`
	GoVersion     string `json:"goVersion"`
	DefaultPort   int    `json:"defaultPort"`
}

// InitDTO is the CLI-owned JSON output for `init --json`.
type InitDTO struct {
	SchemaVersion     int    `json:"schemaVersion"`
	ConfigDir         string `json:"configDir"`
	ConfigPath        string `json:"configPath"`
	Initialized       bool   `json:"initialized"`
	Created           bool   `json:"created"`
	Migrated          bool   `json:"migrated"`
	OwnershipProtocol int    `json:"ownershipProtocol"`
	Host              string `json:"host,omitempty"`
}

// ServiceActionDTO is the CLI-owned JSON output for `start`, `stop`, `restart`, and `port-fix` (`--json`).
type ServiceActionDTO struct {
	SchemaVersion int         `json:"schemaVersion"`
	Action        string      `json:"action"` // "start", "stop", "restart", "port-fix"
	BackendMode   BackendMode `json:"backendMode"`
	Running       bool        `json:"running"`
	BoundAddress  string      `json:"boundAddress,omitempty"`
	SavedAddress  string      `json:"savedAddress,omitempty"`
	PublicURL     string      `json:"publicUrl,omitempty"`
	Port          int         `json:"port,omitempty"`
	Waited        bool        `json:"waited,omitempty"`
	Healthy       *bool       `json:"healthy,omitempty"`
	ElapsedMs     int64       `json:"elapsedMs,omitempty"`
}

// LogDTO is the CLI-owned JSON output for `log --json` and `logs --json`.
type LogDTO struct {
	SchemaVersion  int      `json:"schemaVersion"`
	Path           string   `json:"path"`
	Exists         bool     `json:"exists"`
	PathOnly       bool     `json:"pathOnly,omitempty"`
	LinesRequested int      `json:"linesRequested,omitempty"`
	Count          int      `json:"count,omitempty"`
	Lines          []string `json:"lines,omitempty"`
}

// --- P1b CLI-owned versioned DTOs ---

// SettingItemDTO represents one canonical dot-key setting in CLI --json output.
type SettingItemDTO struct {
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

// SettingsListDTO is the CLI-owned JSON output for `setting list --json`.
type SettingsListDTO struct {
	SchemaVersion int              `json:"schemaVersion"`
	BackendMode   BackendMode      `json:"backendMode"`
	Settings      []SettingItemDTO `json:"settings"`
}

// SettingGetDTO is the CLI-owned JSON output for `setting get <key> --json`.
type SettingGetDTO struct {
	SchemaVersion int            `json:"schemaVersion"`
	BackendMode   BackendMode    `json:"backendMode"`
	Setting       SettingItemDTO `json:"setting"`
}

// SettingsApplyDTO is the CLI-owned JSON output for `setting set` and `setting reset` (`--json`).
type SettingsApplyDTO struct {
	SchemaVersion int              `json:"schemaVersion"`
	Action        string           `json:"action"` // "set" or "reset"
	BackendMode   BackendMode      `json:"backendMode"`
	ChangedKeys   []string         `json:"changedKeys"`
	Restarted     bool             `json:"restarted"`
	Outcome       Outcome          `json:"outcome"`
	Settings      []SettingItemDTO `json:"settings"`
}

// ClientKeyItemDTO represents one managed client API key in CLI --json output.
// APIKey is populated ONLY when --reveal is set or returned once by `key add` / `key rotate`.
type ClientKeyItemDTO struct {
	Index     int    `json:"index"`
	ID        string `json:"id"`
	Label     string `json:"label,omitempty"`
	KeyMask   string `json:"keyMask"`
	APIKey    string `json:"apiKey,omitempty"`
	CreatedAt string `json:"createdAt,omitempty"`
}

// ClientKeyListDTO is the CLI-owned JSON output for `key list --json` / `keys --json`.
type ClientKeyListDTO struct {
	SchemaVersion int                `json:"schemaVersion"`
	BackendMode   BackendMode        `json:"backendMode"`
	Revealed      bool               `json:"revealed"`
	Keys          []ClientKeyItemDTO `json:"keys"`
}

// ClientKeyMutationDTO is the CLI-owned JSON output for `key add|label|rotate|rm --json`.
type ClientKeyMutationDTO struct {
	SchemaVersion int              `json:"schemaVersion"`
	Action        string           `json:"action"` // "add", "label", "rotate", "rm"
	BackendMode   BackendMode      `json:"backendMode"`
	Key           ClientKeyItemDTO `json:"key"`
}

// SourceModelDTO describes one model in a local read-only source or account detail snapshot.
type SourceModelDTO struct {
	ID              string   `json:"id"`
	Name            string   `json:"name,omitempty"`
	ContextLimit    int      `json:"contextLimit,omitempty"`
	OutputLimit     int      `json:"outputLimit,omitempty"`
	Reasoning       bool     `json:"reasoning,omitempty"`
	InputModalities []string `json:"inputModalities,omitempty"`
}

// SourceItemDTO represents one managed custom API source in CLI --json output.
type SourceItemDTO struct {
	ID         string `json:"id"`
	TemplateID string `json:"templateId,omitempty"`
	Label      string `json:"label"`
	KeyMask    string `json:"keyMask"`
	BaseURL    string `json:"baseUrl"`
	Protocol   string `json:"protocol"`
	ModelCount int    `json:"modelCount"`
	UpdatedAt  string `json:"updatedAt,omitempty"`
}

// SourceListDTO is the CLI-owned JSON output for `source list --json` / `sources --json`.
type SourceListDTO struct {
	SchemaVersion int             `json:"schemaVersion"`
	BackendMode   BackendMode     `json:"backendMode"`
	Search        string          `json:"search,omitempty"`
	Redacted      bool            `json:"redacted,omitempty"`
	Sources       []SourceItemDTO `json:"sources"`
}

// SourceShowDTO is the CLI-owned JSON output for `source show <id> --json`.
type SourceShowDTO struct {
	SchemaVersion int              `json:"schemaVersion"`
	BackendMode   BackendMode      `json:"backendMode"`
	Redacted      bool             `json:"redacted,omitempty"`
	Source        SourceItemDTO    `json:"source"`
	Doc           string           `json:"doc,omitempty"`
	Models        []string         `json:"models"`
	ModelDetails  []SourceModelDTO `json:"modelDetails,omitempty"`
}

// ProviderTemplateItemDTO describes one proxyable models.dev template in CLI --json output.
type ProviderTemplateItemDTO struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	BaseURL        string `json:"baseUrl"`
	Doc            string `json:"doc,omitempty"`
	KeyPlaceholder string `json:"keyPlaceholder,omitempty"`
	ModelCount     int    `json:"modelCount"`
}

// ProviderTemplateListDTO is the CLI-owned JSON output for `source templates --json`.
type ProviderTemplateListDTO struct {
	SchemaVersion int                       `json:"schemaVersion"`
	BackendMode   BackendMode               `json:"backendMode"`
	Refreshed     bool                      `json:"refreshed"`
	Search        string                    `json:"search,omitempty"`
	Templates     []ProviderTemplateItemDTO `json:"templates"`
}

// SourceMutationDTO is the CLI-owned JSON output for `source add|refresh --json`.
type SourceMutationDTO struct {
	SchemaVersion int           `json:"schemaVersion"`
	Action        string        `json:"action"` // "add", "refresh"
	BackendMode   BackendMode   `json:"backendMode"`
	Source        SourceItemDTO `json:"source"`
}

// SourceDeleteDTO is the CLI-owned JSON output for `source rm --json`.
type SourceDeleteDTO struct {
	SchemaVersion int         `json:"schemaVersion"`
	Action        string      `json:"action"` // "rm"
	BackendMode   BackendMode `json:"backendMode"`
	ID            string      `json:"id"`
	Deleted       bool        `json:"deleted"`
}

// AccountCapabilitiesDTO reports per-operation capabilities for a subscription account.
type AccountCapabilitiesDTO struct {
	CanReauth  bool `json:"canReauth"`
	CanRefresh bool `json:"canRefresh"`
	CanDelete  bool `json:"canDelete"`
}

// AccountItemDTO represents one built-in subscription account (OAuth, device, or key plan).
type AccountItemDTO struct {
	ID                   string                 `json:"id"`
	Service              string                 `json:"service"`
	ServiceName          string                 `json:"serviceName"`
	Provider             string                 `json:"provider"`
	Label                string                 `json:"label"`
	AuthKind             string                 `json:"authKind"`
	NeedsReauthorization bool                   `json:"needsReauthorization,omitempty"`
	KeyMask              string                 `json:"keyMask,omitempty"`
	UpdatedAt            string                 `json:"updatedAt,omitempty"`
	ModelCount           int                    `json:"modelCount,omitempty"`
	Capabilities         AccountCapabilitiesDTO `json:"capabilities"`
}

// AccountListDTO is the CLI-owned JSON output for `account list --json` / `accounts --json`.
type AccountListDTO struct {
	SchemaVersion int              `json:"schemaVersion"`
	BackendMode   BackendMode      `json:"backendMode"`
	Service       string           `json:"service,omitempty"`
	Redacted      bool             `json:"redacted,omitempty"`
	Accounts      []AccountItemDTO `json:"accounts"`
}

// AccountShowDTO is the CLI-owned JSON output for `account show <id> --json`.
type AccountShowDTO struct {
	SchemaVersion int              `json:"schemaVersion"`
	BackendMode   BackendMode      `json:"backendMode"`
	Redacted      bool             `json:"redacted,omitempty"`
	Account       AccountItemDTO   `json:"account"`
	Models        []string         `json:"models"`
	ModelDetails  []SourceModelDTO `json:"modelDetails,omitempty"`
}

// AccountMutationDTO is the CLI-owned JSON output for `login` and `account login|reauth|refresh|rm --json`.
type AccountMutationDTO struct {
	SchemaVersion int            `json:"schemaVersion"`
	Action        string         `json:"action"` // "login", "reauth", "refresh", "rm"
	BackendMode   BackendMode    `json:"backendMode"`
	Account       AccountItemDTO `json:"account"`
}
