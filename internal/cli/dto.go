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
