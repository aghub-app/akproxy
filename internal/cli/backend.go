package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"akproxy/internal/control"
	"akproxy/internal/desktop"
	"akproxy/internal/termsafe"
)

// BackendMode identifies which control-plane tier serves the current CLI invocation.
type BackendMode string

const (
	BackendModeLocalOffline BackendMode = "local-offline"
	BackendModeLocalIPC     BackendMode = "local-ipc"
	BackendModeRemoteHTTP   BackendMode = "remote-http"
)

// Capabilities advertises what operations the active Backend supports.
type Capabilities struct {
	Mode                  BackendMode `json:"mode"`
	CanControlService     bool        `json:"canControlService"`
	CanManagePlugins      bool        `json:"canManagePlugins"`
	CanRunLivePluginUsage bool        `json:"canRunLivePluginUsage"`
	CanImportLocal        bool        `json:"canImportLocal"`
	CanMutateOffline      bool        `json:"canMutateOffline"`
	SupportsRemoteLogin   bool        `json:"supportsRemoteLogin"`
}

// ModelsSnapshot holds live /v1/models output alongside the resolved proxy origin
// and any saved cli.json default model.
type ModelsSnapshot struct {
	ProxyURL     string
	DefaultModel string
	Models       []string
}

// AgentInspectOptions customizes `agent inspect`.
type AgentInspectOptions struct {
	ModelOverride string
	Reveal        bool
	Lang          Lang
}

// ConnectOptions customizes `connect` and `env`.
type ConnectOptions struct {
	Reveal bool
	Curl   bool
}

// DoctorOptions customizes `doctor`.
type DoctorOptions struct {
	Offline    bool
	Unredacted bool
	Lang       Lang
}

// Backend is the unified capability-scoped interface consumed by CLI commands.
// P0b ships localOfflineBackend; P1a plugs in Tier 1 localIPCBackend and P2 plugs
// in Tier 3 remoteHTTPBackend without rewriting any command handlers.
type Backend interface {
	Capabilities() Capabilities
	ListModels(ctx context.Context) (ModelsSnapshot, error)
	ListAgents(ctx context.Context) ([]AgentInfoDTO, error)
	InspectAgent(ctx context.Context, agent string, opts AgentInspectOptions) (AgentInspectDTO, error)
	Status(ctx context.Context, lang Lang) (StatusDTO, error)
	Doctor(ctx context.Context, opts DoctorOptions) (DoctorDTO, error)
	Connect(ctx context.Context, opts ConnectOptions) (ConnectDTO, error)
	ValidateSettings(ctx context.Context, lang Lang) (SettingsValidateDTO, error)
	StartService(ctx context.Context) (*control.StatusPayload, error)
	StopService(ctx context.Context) (*control.StatusPayload, error)
	RestartService(ctx context.Context) (*control.StatusPayload, error)
	PortFix(ctx context.Context) (*control.StatusPayload, error)

	// P1b Settings
	ListSettings(ctx context.Context) ([]desktop.SettingValue, error)
	GetSetting(ctx context.Context, key string) (desktop.SettingValue, error)
	ApplySettings(ctx context.Context, updates map[string]string) (desktop.SettingsApplyResult, error)
	ResetSetting(ctx context.Context, key string) (desktop.SettingsApplyResult, error)

	// P1b Client API Keys
	ListClientKeys(ctx context.Context, reveal bool) ([]desktop.ClientKeyRecord, error)
	AddClientKey(ctx context.Context, value, label string) (desktop.ClientKeyRecord, error)
	LabelClientKey(ctx context.Context, ref, label string, clear bool) (desktop.ClientKeyRecord, error)
	RotateClientKey(ctx context.Context, ref string) (desktop.ClientKeyRecord, error)
	DeleteClientKey(ctx context.Context, ref string) (desktop.ClientKeyRecord, error)

	// P1b Custom API Sources
	ListCustomSources(ctx context.Context, search string) ([]desktop.APISource, error)
	ShowCustomSource(ctx context.Context, id string) (desktop.APISourceDetail, error)
	ListProviderTemplates(ctx context.Context, refresh bool, search string) ([]desktop.ProviderTemplate, error)
	AddTemplateSource(ctx context.Context, templateID, apiKey string) (desktop.APISource, error)
	AddCustomSource(ctx context.Context, apiKey, rawBaseURL string) (desktop.APISource, error)
	RefreshCustomSource(ctx context.Context, id string) (desktop.APISource, error)
	DeleteCustomSource(ctx context.Context, id string) error

	// P1b Accounts & Subscriptions
	ListAccounts(ctx context.Context, serviceFilter string) ([]desktop.AccountRecord, error)
	ShowAccount(ctx context.Context, id string) (desktop.AccountDetailRecord, error)
	LoginAccount(ctx context.Context, req desktop.LoginRequest) (desktop.LoginResult, error)
	ReauthorizeAccount(ctx context.Context, id string, req desktop.LoginRequest) (desktop.LoginResult, error)
	RefreshAccount(ctx context.Context, id string) (desktop.AccountRecord, error)
	DeleteAccount(ctx context.Context, id string) (desktop.AccountRecord, error)
}

// Test hooks for local inspection and Tier 1 discovery helpers.
var (
	probeHealthURL   = probeHTTPHealth
	probeLiveControl = control.ProbeLive
	findAgentBin     = desktop.FindBinaryOffline
	userHomeDir      = os.UserHomeDir
)

type localOfflineBackend struct {
	ctx *cliContext
}

func newLocalOfflineBackend(ctx *cliContext) Backend {
	return &localOfflineBackend{ctx: ctx}
}

func (b *localOfflineBackend) Capabilities() Capabilities {
	canMutate := false
	if b != nil && b.ctx != nil {
		if paths, err := b.ctx.paths(); err == nil {
			if initialized, initErr := desktop.IsProfileInitialized(paths); initErr == nil && initialized {
				if proto, protoErr := desktop.ReadOwnershipProtocol(paths); protoErr == nil && proto >= desktop.OwnershipProtocolVersion {
					canMutate = true
				}
			}
		}
	}
	return Capabilities{
		Mode:                  BackendModeLocalOffline,
		CanControlService:     false,
		CanManagePlugins:      false,
		CanRunLivePluginUsage: false,
		CanImportLocal:        false,
		CanMutateOffline:      canMutate,
		SupportsRemoteLogin:   false,
	}
}

func (b *localOfflineBackend) ListModels(reqCtx context.Context) (ModelsSnapshot, error) {
	return b.listModelsWithLive(reqCtx, nil)
}

func (b *localOfflineBackend) listModelsWithLive(reqCtx context.Context, live *control.StatusPayload) (ModelsSnapshot, error) {
	if reqCtx == nil {
		reqCtx = context.Background()
	}
	if reqCtx.Err() != nil {
		return ModelsSnapshot{}, interruptedError(reqCtx.Err())
	}
	paths, err := b.ctx.requireApp()
	if err != nil {
		return ModelsSnapshot{}, err
	}
	client, err := b.ctx.proxyClientDetailedWithLive(paths, live)
	if err != nil {
		return ModelsSnapshot{}, err
	}
	models, err := fetchModelsWithContext(reqCtx, client.BaseURL, client.Key.Key)
	if err != nil {
		return ModelsSnapshot{}, wrapWithOutcome(err, OutcomeUnchanged)
	}
	if reqCtx.Err() != nil {
		return ModelsSnapshot{}, interruptedError(reqCtx.Err())
	}
	saved, _ := ReadModelID(filepath.Join(paths.Root, "cli.json"))
	return ModelsSnapshot{
		ProxyURL:     client.BaseURL,
		DefaultModel: saved,
		Models:       models,
	}, nil
}

func (b *localOfflineBackend) ListAgents(_ context.Context) ([]AgentInfoDTO, error) {
	names := desktop.SupportedCodingAgents()
	out := make([]AgentInfoDTO, 0, len(names))
	for _, name := range names {
		p, installed := findAgentBin(name)
		out = append(out, AgentInfoDTO{
			Name:      name,
			Installed: installed,
			Path:      p,
		})
	}
	return out, nil
}

func (b *localOfflineBackend) InspectAgent(reqCtx context.Context, agent string, opts AgentInspectOptions) (AgentInspectDTO, error) {
	return b.inspectAgentWithLive(reqCtx, agent, opts, nil)
}

func (b *localOfflineBackend) inspectAgentWithLive(reqCtx context.Context, agent string, opts AgentInspectOptions, live *control.StatusPayload) (AgentInspectDTO, error) {
	if reqCtx == nil {
		reqCtx = context.Background()
	}
	if reqCtx.Err() != nil {
		return AgentInspectDTO{}, interruptedError(reqCtx.Err())
	}
	paths, err := b.ctx.requireApp()
	if err != nil {
		return AgentInspectDTO{}, err
	}
	client, err := b.ctx.proxyClientDetailedWithLive(paths, live)
	if err != nil {
		return AgentInspectDTO{}, err
	}
	models, err := fetchModelsWithContext(reqCtx, client.BaseURL, client.Key.Key)
	if err != nil {
		return AgentInspectDTO{}, wrapWithOutcome(err, OutcomeUnchanged)
	}
	if reqCtx.Err() != nil {
		return AgentInspectDTO{}, interruptedError(reqCtx.Err())
	}
	if len(models) == 0 {
		return AgentInspectDTO{}, newCLIError(ErrCodeCLINoModels, OutcomeUnchanged, 1, "", nil, nil)
	}
	saved, err := ReadModelID(filepath.Join(paths.Root, "cli.json"))
	if err != nil && !errors.Is(err, errNoModel) {
		return AgentInspectDTO{}, wrapWithOutcome(err, OutcomeUnchanged)
	}

	// Resolve base default model from (saved, live models) first — matching
	// real runProvider + BuildLaunch — and pass --model override as extra argv.
	baseDefaultModel, rawBaseSource := resolveEffectiveModel(agent, saved, models)
	var effectiveModel, modelSource string
	var extra []string
	if override := strings.TrimSpace(opts.ModelOverride); override != "" {
		effectiveModel = override
		modelSource = "--model"
		extra = []string{"--model", override}
	} else {
		effectiveModel = baseDefaultModel
		if rawBaseSource == "saved" {
			modelSource = "cli.json"
		} else {
			modelSource = rawBaseSource
		}
	}
	inCatalog := slices.Contains(models, effectiveModel)

	displayKey := maskClientKeyForCLI(client.Key.Key)
	if opts.Reveal {
		displayKey = client.Key.Key
	}
	preview, err := previewLaunch(agent, client.BaseURL, displayKey, baseDefaultModel, models, extra)
	if err != nil {
		return AgentInspectDTO{}, err
	}

	var notes []string
	if agent == "pi" {
		if uDir := piUserDir(); uDir != "" {
			sessDir := filepath.Join(uDir, "sessions")
			if info, statErr := os.Stat(sessDir); statErr == nil && info.IsDir() {
				lang := opts.Lang
				if lang == "" {
					lang = LangEN
				}
				notes = append(notes, tr(lang,
					"如果启动时临时目录无法为 sessions 建立软链或目录联接，启动器将自动附加 --session-dir 指向现有的 sessions 目录。",
					"If <tmp> cannot symlink or junction sessions at launch, --session-dir pointing to the existing user sessions directory is appended automatically.",
				))
			}
		}
	}

	binPath, installed := findAgentBin(agent)
	return AgentInspectDTO{
		SchemaVersion: cliSchemaVersion,
		Agent:         agent,
		Installed:     installed,
		BinaryPath:    binPath,
		Revealed:      opts.Reveal,
		Model: AgentModelResolutionDTO{
			Effective:    effectiveModel,
			Source:       modelSource,
			Saved:        saved,
			InCatalog:    inCatalog,
			CatalogCount: len(models),
		},
		Proxy: AgentProxyResolutionDTO{
			URL:    client.BaseURL,
			Source: client.ProxySource,
			TLS:    client.Listen.TLSEnabled,
		},
		ClientKey:    client.Key.toDTO(opts.Reveal, client.KeyRefSource, client.KeyRefSafe, client.AllEntries),
		Argv:         preview.Argv,
		Env:          preview.Env,
		ClearEnv:     preview.Clear,
		VirtualFiles: preview.VirtualFiles,
		Notes:        notes,
	}, nil
}

func (b *localOfflineBackend) Status(reqCtx context.Context, lang Lang) (StatusDTO, error) {
	if reqCtx == nil {
		reqCtx = context.Background()
	}
	if reqCtx.Err() != nil {
		return StatusDTO{}, interruptedError(reqCtx.Err())
	}
	paths, err := b.ctx.paths()
	if err != nil {
		return StatusDTO{}, err
	}

	caps := b.Capabilities()
	dto := StatusDTO{
		SchemaVersion: cliSchemaVersion,
		AppName:       desktop.AppName(),
		Version:       effectiveVersion(),
		ConfigDir:     paths.Root,
		BackendMode:   caps.Mode,
		Capabilities:  caps,
	}

	if rawPub := strings.TrimSpace(os.Getenv("AKPROXY_PUBLIC_URL")); rawPub != "" {
		if containsControlRune(rawPub) {
			dto.Warnings = append(dto.Warnings, tr(lang,
				"AKPROXY_PUBLIC_URL 格式无效，已忽略",
				"AKPROXY_PUBLIC_URL is invalid and was ignored",
			))
		} else if pub, pubErr := desktop.ParsePublicURL(rawPub); pubErr != nil {
			dto.Warnings = append(dto.Warnings, tr(lang,
				"AKPROXY_PUBLIC_URL 格式无效，已忽略",
				"AKPROXY_PUBLIC_URL is invalid and was ignored",
			))
		} else {
			dto.PublicURL = pub
		}
	}

	if _, exists, _ := desktop.ReadRuntimeDiscovery(paths); exists {
		dto.Warnings = append(dto.Warnings, tr(lang,
			"检测到 runtime.json 但本机控制面不可达，已回退至离线状态检查",
			"runtime.json is present but the local control plane was unreachable; fell back to offline status",
		))
	}

	portFlagSet := b.ctx.flagChanged("port")
	envPort, envPortSet, envPortErr := desktop.EnvPort()

	statInfo, statErr := os.Stat(paths.Config)
	if statErr != nil {
		if errors.Is(statErr, os.ErrNotExist) {
			dto.Initialized = false
			// Even when uninitialized, honor explicit --port or AKPROXY_PORT for live probing.
			var probePort int
			if portFlagSet {
				probePort = int(b.ctx.flags.port)
				if envPortSet && envPortErr != nil {
					dto.Warnings = append(dto.Warnings, tr(lang,
						"AKPROXY_PORT 格式无效，已由 --port 覆盖",
						"AKPROXY_PORT is invalid and was overridden by --port",
					))
				}
			} else if envPortSet {
				if envPortErr != nil {
					return StatusDTO{}, usageError("invalid_port", map[string]string{
						"env":   desktop.EnvPortKey,
						"value": safeScalarFlagValue(os.Getenv(desktop.EnvPortKey)),
					}, nil)
				}
				probePort = envPort
			}
			if probePort >= 1 && probePort <= 65535 {
				probeAddr, addrErr := clientOriginURL(desktop.Listen{Host: "127.0.0.1", Port: probePort})
				if addrErr == nil {
					healthy, _, probeErr := probeHealthURL(reqCtx, probeAddr+"/healthz", 1500*time.Millisecond, true)
					if probeErr != nil && isInterruptError(probeErr) {
						return StatusDTO{}, probeErr
					}
					if healthy {
						dto.ProxyRunning = true
						dto.BoundAddress = probeAddr
					}
				}
			}
			return dto, nil
		}
		return StatusDTO{}, wrapWithOutcome(
			desktop.WrapAppError(desktop.ErrCodeConfigRead, "", "", nil, statErr),
			OutcomeUnchanged,
		)
	}
	if statInfo.IsDir() {
		return StatusDTO{}, wrapWithOutcome(
			desktop.NewAppError(desktop.ErrCodeConfigRead, "", "", nil),
			OutcomeUnchanged,
		)
	}

	cfg, err := desktop.ReadConfigQuiet(paths.Config)
	if err != nil {
		return StatusDTO{}, wrapWithOutcome(err, OutcomeUnchanged)
	}
	if valErr := desktop.ValidateSavedConfig(cfg, paths.Auth); valErr != nil {
		dto.Initialized = false
		dto.Warnings = append(dto.Warnings, formatErrorMessage(desktop.ClassifyError(valErr), lang))
	} else {
		dto.Initialized = true
	}

	svc := desktop.ReadService(cfg)
	dto.ListenMode = svc.ListenMode
	dto.ProxyMode = svc.ProxyMode
	dto.RoutingStrategy = svc.RoutingStrategy

	savedListen := desktop.Listen{
		Host:       cfg.Host,
		Port:       cfg.Port,
		TLSEnabled: cfg.TLS.Enable,
		TLSCert:    cfg.TLS.Cert,
		TLSKey:     cfg.TLS.Key,
	}
	if envPortSet {
		if envPortErr != nil {
			if !portFlagSet {
				return StatusDTO{}, usageError("invalid_port", map[string]string{
					"env":   desktop.EnvPortKey,
					"value": safeScalarFlagValue(os.Getenv(desktop.EnvPortKey)),
				}, nil)
			}
			dto.Warnings = append(dto.Warnings, tr(lang,
				"AKPROXY_PORT 格式无效，已由 --port 覆盖",
				"AKPROXY_PORT is invalid and was overridden by --port",
			))
		} else if !portFlagSet {
			savedListen.Port = envPort
		}
	}
	if savedListen.Port >= 1 && savedListen.Port <= 65535 {
		if savedAddr, addrErr := clientOriginURL(savedListen); addrErr == nil {
			dto.SavedAddress = savedAddr
		} else {
			dto.Warnings = append(dto.Warnings, tr(lang,
				"config.yaml 中的监听地址无效",
				"Listen host in config.yaml is invalid",
			))
		}
	}

	probeListen := savedListen
	if portFlagSet {
		probeListen.Port = int(b.ctx.flags.port)
	}
	if probeListen.Port >= 1 && probeListen.Port <= 65535 {
		if probeAddr, addrErr := clientOriginURL(probeListen); addrErr == nil {
			healthy, _, probeErr := probeHealthURL(reqCtx, probeAddr+"/healthz", 1500*time.Millisecond, true)
			if probeErr != nil && isInterruptError(probeErr) {
				return StatusDTO{}, probeErr
			}
			if healthy {
				dto.ProxyRunning = true
				dto.BoundAddress = probeAddr
			}
		}
	}

	dto.Counts.ClientKeys = len(loadClientKeyEntries(paths.Root, cfg.APIKeys))

	sourcesSnap, srcErr := desktop.ReadSourcesSnapshot(paths)
	if srcErr != nil {
		dto.Warnings = append(dto.Warnings, tr(lang,
			"sources.json 无法读取或已损坏",
			"sources.json could not be decoded",
		))
	} else {
		dto.Counts.APISources = sourcesSnap.CustomCount
		dto.Counts.KeyPlanAccounts = sourcesSnap.KeyPlanCount
	}

	accountsSnap, acctErr := desktop.ReadAccountsSnapshot(paths)
	if acctErr != nil {
		dto.Warnings = append(dto.Warnings, tr(lang,
			"账号目录无法读取",
			"Could not read accounts directory",
		))
	} else {
		dto.Counts.OAuthAccounts = accountsSnap.OAuthCount
	}
	dto.Counts.TotalAccounts = dto.Counts.OAuthAccounts + dto.Counts.KeyPlanAccounts

	return dto, nil
}

func (b *localOfflineBackend) Connect(reqCtx context.Context, opts ConnectOptions) (ConnectDTO, error) {
	return b.connectWithLive(reqCtx, opts, nil)
}

func (b *localOfflineBackend) connectWithLive(_ context.Context, opts ConnectOptions, live *control.StatusPayload) (ConnectDTO, error) {
	paths, err := b.ctx.requireApp()
	if err != nil {
		return ConnectDTO{}, err
	}
	client, err := b.ctx.proxyClientDetailedWithLive(paths, live)
	if err != nil {
		return ConnectDTO{}, err
	}
	if opts.Reveal && containsControlRune(client.Key.Key) {
		return ConnectDTO{}, wrapWithOutcome(
			desktop.NewAppError(desktop.ErrCodeConfigRead, "", "", map[string]string{"resource": "client_keys"}),
			OutcomeUnchanged,
		)
	}

	origin := client.BaseURL
	originSource := client.ProxySource
	publicURL := ""
	if rawPub := strings.TrimSpace(os.Getenv("AKPROXY_PUBLIC_URL")); rawPub != "" {
		if containsControlRune(rawPub) {
			return ConnectDTO{}, usageError("invalid_public_url", map[string]string{"env": "AKPROXY_PUBLIC_URL"}, nil)
		}
		parsed, pubErr := desktop.ParsePublicURL(rawPub)
		if pubErr != nil {
			return ConnectDTO{}, usageError("invalid_public_url", map[string]string{"env": "AKPROXY_PUBLIC_URL"}, nil)
		}
		if parsed != "" {
			publicURL = parsed
			origin = parsed
			originSource = "AKPROXY_PUBLIC_URL"
		}
	} else if live != nil && strings.TrimSpace(live.PublicURL) != "" &&
		client.ProxySource != "--port" && client.ProxySource != desktop.EnvPortKey {
		parsed, pubErr := desktop.ParsePublicURL(live.PublicURL)
		if pubErr == nil && parsed != "" {
			publicURL = parsed
			origin = parsed
			originSource = "public-url"
		}
	}

	if containsControlRune(origin) {
		if originSource == "AKPROXY_PUBLIC_URL" {
			return ConnectDTO{}, usageError("invalid_public_url", map[string]string{"env": "AKPROXY_PUBLIC_URL"}, nil)
		}
		return ConnectDTO{}, wrapWithOutcome(
			desktop.NewAppError(desktop.ErrCodeInvalidListenHost, "", desktop.FixOpenSettingsService, nil),
			OutcomeUnchanged,
		)
	}

	origin = strings.TrimRight(origin, "/")
	keyDTO := client.Key.toDTO(opts.Reveal, client.KeyRefSource, client.KeyRefSafe, client.AllEntries)
	dto := ConnectDTO{
		SchemaVersion:    cliSchemaVersion,
		Origin:           origin,
		OriginSource:     originSource,
		BaseURL:          origin + "/v1",
		AnthropicBaseURL: origin,
		DocsURL:          origin + "/docs",
		OpenAPIURL:       origin + "/openapi.json",
		PublicURL:        publicURL,
		Key:              keyDTO,
		Revealed:         opts.Reveal,
	}
	if opts.Curl {
		token := keyDTO.KeyMask
		if opts.Reveal {
			token = keyDTO.APIKey
		}
		dto.Curl = fmt.Sprintf("curl -sS %s -H %s", quoteShellSh(dto.BaseURL+"/models"), quoteShellSh("Authorization: Bearer "+token))
	}
	return dto, nil
}

func (b *localOfflineBackend) ValidateSettings(_ context.Context, lang Lang) (SettingsValidateDTO, error) {
	paths, err := b.ctx.paths()
	if err != nil {
		var ce *CLIError
		if errors.As(err, &ce) && ce != nil && ce.ExitCode == 2 {
			return SettingsValidateDTO{}, ce
		}
		return SettingsValidateDTO{}, newCLIError(desktop.ErrCodeConfigRead, OutcomeUnchanged, 2, "", nil, err)
	}
	return buildSettingsValidation(paths, lang), nil
}

func (b *localOfflineBackend) Doctor(reqCtx context.Context, opts DoctorOptions) (DoctorDTO, error) {
	return runLocalDoctor(reqCtx, b.ctx, opts, nil)
}

func (b *localOfflineBackend) noLiveHostError() error {
	paths, err := b.ctx.paths()
	if err != nil {
		return err
	}
	// Only probe .akproxy.lock if the lock file already exists on disk so
	// uninitialized or missing directories suffer zero disk writes.
	lockPath := desktop.ProfileLockPath(paths.Root)
	if lockPath != "" {
		if _, statErr := os.Stat(lockPath); statErr == nil {
			lock, lockErr := desktop.AcquireProfileLock(paths.Root)
			if lockErr != nil {
				if errors.Is(lockErr, desktop.ErrProfileLocked) {
					return newCLIError(ErrCodeCLIDaemonConflict, OutcomeUnchanged, 1, "", nil, lockErr)
				}
				return wrapWithOutcome(lockErr, OutcomeUnchanged)
			}
			_ = lock.Release()
		}
	}
	return newCLIError(desktop.ErrCodeServiceNotRunning, OutcomeUnchanged, 1, "", map[string]string{"reason": "no_host"}, nil)
}

func (b *localOfflineBackend) StartService(_ context.Context) (*control.StatusPayload, error) {
	return nil, b.noLiveHostError()
}

func (b *localOfflineBackend) StopService(_ context.Context) (*control.StatusPayload, error) {
	return nil, b.noLiveHostError()
}

func (b *localOfflineBackend) RestartService(_ context.Context) (*control.StatusPayload, error) {
	return nil, b.noLiveHostError()
}

func (b *localOfflineBackend) PortFix(_ context.Context) (*control.StatusPayload, error) {
	return nil, b.noLiveHostError()
}

// --- P1b localOfflineBackend CRUD ---

func (b *localOfflineBackend) allowDefaultAutoInit() bool {
	return !b.ctx.customConfigDir
}

func (b *localOfflineBackend) ListSettings(reqCtx context.Context) ([]desktop.SettingValue, error) {
	if reqCtx != nil && reqCtx.Err() != nil {
		return nil, interruptedError(reqCtx.Err())
	}
	paths, err := b.ctx.paths()
	if err != nil {
		return nil, err
	}
	vals, err := desktop.ListSettingsReadOnly(paths)
	if err != nil {
		return nil, mapBackendError(reqCtx, b.ctx, paths, err, OutcomeUnchanged)
	}
	return vals, nil
}

func (b *localOfflineBackend) GetSetting(reqCtx context.Context, key string) (desktop.SettingValue, error) {
	if reqCtx != nil && reqCtx.Err() != nil {
		return desktop.SettingValue{}, interruptedError(reqCtx.Err())
	}
	paths, err := b.ctx.paths()
	if err != nil {
		return desktop.SettingValue{}, err
	}
	val, err := desktop.GetSettingReadOnly(paths, key)
	if err != nil {
		return desktop.SettingValue{}, mapBackendError(reqCtx, b.ctx, paths, err, OutcomeUnchanged)
	}
	return val, nil
}

func (b *localOfflineBackend) ApplySettings(reqCtx context.Context, updates map[string]string) (desktop.SettingsApplyResult, error) {
	if reqCtx != nil && reqCtx.Err() != nil {
		return desktop.SettingsApplyResult{Outcome: string(OutcomeUnchanged)}, interruptedError(reqCtx.Err())
	}
	paths, err := b.ctx.paths()
	if err != nil {
		return desktop.SettingsApplyResult{Outcome: string(OutcomeUnchanged)}, err
	}
	res, err := desktop.ApplySettingsOffline(paths, updates, b.allowDefaultAutoInit())
	if err != nil {
		return res, mapBackendError(reqCtx, b.ctx, paths, err, OutcomeUnchanged)
	}
	return res, nil
}

func (b *localOfflineBackend) ResetSetting(reqCtx context.Context, key string) (desktop.SettingsApplyResult, error) {
	if reqCtx != nil && reqCtx.Err() != nil {
		return desktop.SettingsApplyResult{Outcome: string(OutcomeUnchanged)}, interruptedError(reqCtx.Err())
	}
	paths, err := b.ctx.paths()
	if err != nil {
		return desktop.SettingsApplyResult{Outcome: string(OutcomeUnchanged)}, err
	}
	res, err := desktop.ResetSettingOffline(paths, key, b.allowDefaultAutoInit())
	if err != nil {
		return res, mapBackendError(reqCtx, b.ctx, paths, err, OutcomeUnchanged)
	}
	return res, nil
}

func (b *localOfflineBackend) ListClientKeys(reqCtx context.Context, reveal bool) ([]desktop.ClientKeyRecord, error) {
	if reqCtx != nil && reqCtx.Err() != nil {
		return nil, interruptedError(reqCtx.Err())
	}
	paths, err := b.ctx.paths()
	if err != nil {
		return nil, err
	}
	// Read with plaintext internally so CLI applies opaque masking (<16 runes),
	// then scrub PlainKey whenever reveal is false.
	records, err := desktop.ListClientKeysReadOnly(paths, true)
	if err != nil {
		return nil, mapBackendError(reqCtx, b.ctx, paths, err, OutcomeUnchanged)
	}
	for i := range records {
		if records[i].PlainKey != "" {
			records[i].KeyMask = maskClientKeyForCLI(records[i].PlainKey)
		}
		if !reveal {
			records[i].PlainKey = ""
		}
	}
	return records, nil
}

func (b *localOfflineBackend) AddClientKey(reqCtx context.Context, value, label string) (desktop.ClientKeyRecord, error) {
	if reqCtx != nil && reqCtx.Err() != nil {
		return desktop.ClientKeyRecord{}, interruptedError(reqCtx.Err())
	}
	paths, err := b.ctx.paths()
	if err != nil {
		return desktop.ClientKeyRecord{}, err
	}
	rec, err := desktop.AddClientKeyOffline(reqCtx, paths, b.allowDefaultAutoInit(), value, label)
	if err != nil {
		return desktop.ClientKeyRecord{}, mapBackendError(reqCtx, b.ctx, paths, err, OutcomeUnchanged)
	}
	if rec.PlainKey != "" {
		rec.KeyMask = maskClientKeyForCLI(rec.PlainKey)
	}
	return rec, nil
}

func (b *localOfflineBackend) LabelClientKey(reqCtx context.Context, ref, label string, clear bool) (desktop.ClientKeyRecord, error) {
	if reqCtx != nil && reqCtx.Err() != nil {
		return desktop.ClientKeyRecord{}, interruptedError(reqCtx.Err())
	}
	paths, err := b.ctx.paths()
	if err != nil {
		return desktop.ClientKeyRecord{}, err
	}
	rec, err := desktop.LabelClientKeyOffline(reqCtx, paths, b.allowDefaultAutoInit(), ref, label, clear)
	if err != nil {
		return desktop.ClientKeyRecord{}, mapBackendError(reqCtx, b.ctx, paths, err, OutcomeUnchanged)
	}
	rec.KeyMask = sanitizeKeyMaskForCLI(rec)
	return rec, nil
}

func (b *localOfflineBackend) RotateClientKey(reqCtx context.Context, ref string) (desktop.ClientKeyRecord, error) {
	if reqCtx != nil && reqCtx.Err() != nil {
		return desktop.ClientKeyRecord{}, interruptedError(reqCtx.Err())
	}
	paths, err := b.ctx.paths()
	if err != nil {
		return desktop.ClientKeyRecord{}, err
	}
	rec, err := desktop.RotateClientKeyOffline(reqCtx, paths, b.allowDefaultAutoInit(), ref)
	if err != nil {
		return desktop.ClientKeyRecord{}, mapBackendError(reqCtx, b.ctx, paths, err, OutcomeUnchanged)
	}
	if rec.PlainKey != "" {
		rec.KeyMask = maskClientKeyForCLI(rec.PlainKey)
	}
	return rec, nil
}

func (b *localOfflineBackend) DeleteClientKey(reqCtx context.Context, ref string) (desktop.ClientKeyRecord, error) {
	if reqCtx != nil && reqCtx.Err() != nil {
		return desktop.ClientKeyRecord{}, interruptedError(reqCtx.Err())
	}
	paths, err := b.ctx.paths()
	if err != nil {
		return desktop.ClientKeyRecord{}, err
	}
	rec, err := desktop.DeleteClientKeyOffline(reqCtx, paths, b.allowDefaultAutoInit(), ref)
	if err != nil {
		return desktop.ClientKeyRecord{}, mapBackendError(reqCtx, b.ctx, paths, err, OutcomeUnchanged)
	}
	rec.KeyMask = sanitizeKeyMaskForCLI(rec)
	return rec, nil
}

func (b *localOfflineBackend) ListCustomSources(reqCtx context.Context, search string) ([]desktop.APISource, error) {
	if reqCtx != nil && reqCtx.Err() != nil {
		return nil, interruptedError(reqCtx.Err())
	}
	paths, err := b.ctx.paths()
	if err != nil {
		return nil, err
	}
	sources, err := desktop.ListCustomSourcesReadOnly(paths, search)
	if err != nil {
		return nil, mapBackendError(reqCtx, b.ctx, paths, err, OutcomeUnchanged)
	}
	return sources, nil
}

func (b *localOfflineBackend) ShowCustomSource(reqCtx context.Context, id string) (desktop.APISourceDetail, error) {
	if reqCtx != nil && reqCtx.Err() != nil {
		return desktop.APISourceDetail{}, interruptedError(reqCtx.Err())
	}
	paths, err := b.ctx.paths()
	if err != nil {
		return desktop.APISourceDetail{}, err
	}
	detail, err := desktop.ShowCustomSourceReadOnly(paths, id)
	if err != nil {
		return desktop.APISourceDetail{}, mapBackendError(reqCtx, b.ctx, paths, err, OutcomeUnchanged)
	}
	return detail, nil
}

func (b *localOfflineBackend) ListProviderTemplates(reqCtx context.Context, refresh bool, search string) ([]desktop.ProviderTemplate, error) {
	if reqCtx != nil && reqCtx.Err() != nil {
		return nil, interruptedError(reqCtx.Err())
	}
	paths, err := b.ctx.paths()
	if err != nil {
		return nil, err
	}
	templates, err := desktop.ListProviderTemplatesReadOnly(reqCtx, paths, refresh, search)
	if err != nil {
		return nil, mapBackendError(reqCtx, b.ctx, paths, err, OutcomeUnchanged)
	}
	return templates, nil
}

func (b *localOfflineBackend) AddTemplateSource(reqCtx context.Context, templateID, apiKey string) (desktop.APISource, error) {
	if reqCtx != nil && reqCtx.Err() != nil {
		return desktop.APISource{}, interruptedError(reqCtx.Err())
	}
	paths, err := b.ctx.paths()
	if err != nil {
		return desktop.APISource{}, err
	}
	src, err := desktop.AddTemplateSourceOffline(reqCtx, paths, b.allowDefaultAutoInit(), templateID, apiKey)
	if err != nil {
		return desktop.APISource{}, mapBackendError(reqCtx, b.ctx, paths, err, OutcomeUnchanged)
	}
	return src, nil
}

func (b *localOfflineBackend) AddCustomSource(reqCtx context.Context, apiKey, rawBaseURL string) (desktop.APISource, error) {
	if reqCtx != nil && reqCtx.Err() != nil {
		return desktop.APISource{}, interruptedError(reqCtx.Err())
	}
	paths, err := b.ctx.paths()
	if err != nil {
		return desktop.APISource{}, err
	}
	src, err := desktop.AddCustomSourceOffline(reqCtx, paths, b.allowDefaultAutoInit(), apiKey, rawBaseURL)
	if err != nil {
		return desktop.APISource{}, mapBackendError(reqCtx, b.ctx, paths, err, OutcomeUnchanged)
	}
	return src, nil
}

func (b *localOfflineBackend) RefreshCustomSource(reqCtx context.Context, id string) (desktop.APISource, error) {
	if reqCtx != nil && reqCtx.Err() != nil {
		return desktop.APISource{}, interruptedError(reqCtx.Err())
	}
	paths, err := b.ctx.paths()
	if err != nil {
		return desktop.APISource{}, err
	}
	src, err := desktop.RefreshCustomSourceOffline(reqCtx, paths, b.allowDefaultAutoInit(), id)
	if err != nil {
		return desktop.APISource{}, mapBackendError(reqCtx, b.ctx, paths, err, OutcomeUnchanged)
	}
	return src, nil
}

func (b *localOfflineBackend) DeleteCustomSource(reqCtx context.Context, id string) error {
	if reqCtx != nil && reqCtx.Err() != nil {
		return interruptedError(reqCtx.Err())
	}
	paths, err := b.ctx.paths()
	if err != nil {
		return err
	}
	if err := desktop.DeleteCustomSourceOffline(reqCtx, paths, b.allowDefaultAutoInit(), id); err != nil {
		return mapBackendError(reqCtx, b.ctx, paths, err, OutcomeUnchanged)
	}
	return nil
}

func (b *localOfflineBackend) ListAccounts(reqCtx context.Context, serviceFilter string) ([]desktop.AccountRecord, error) {
	if reqCtx != nil && reqCtx.Err() != nil {
		return nil, interruptedError(reqCtx.Err())
	}
	paths, err := b.ctx.paths()
	if err != nil {
		return nil, err
	}
	accts, err := desktop.ListAccountsReadOnly(paths, serviceFilter)
	if err != nil {
		return nil, mapBackendError(reqCtx, b.ctx, paths, err, OutcomeUnchanged)
	}
	return accts, nil
}

func (b *localOfflineBackend) ShowAccount(reqCtx context.Context, id string) (desktop.AccountDetailRecord, error) {
	if reqCtx != nil && reqCtx.Err() != nil {
		return desktop.AccountDetailRecord{}, interruptedError(reqCtx.Err())
	}
	paths, err := b.ctx.paths()
	if err != nil {
		return desktop.AccountDetailRecord{}, err
	}
	detail, err := desktop.ShowAccountReadOnly(paths, id)
	if err != nil {
		return desktop.AccountDetailRecord{}, mapBackendError(reqCtx, b.ctx, paths, err, OutcomeUnchanged)
	}
	return detail, nil
}

func (b *localOfflineBackend) LoginAccount(reqCtx context.Context, req desktop.LoginRequest) (desktop.LoginResult, error) {
	if reqCtx != nil && reqCtx.Err() != nil {
		return desktop.LoginResult{}, interruptedError(reqCtx.Err())
	}
	paths, err := b.ctx.paths()
	if err != nil {
		return desktop.LoginResult{}, err
	}
	res, err := desktop.LoginAccountOffline(reqCtx, paths, b.allowDefaultAutoInit(), req)
	if err != nil {
		return desktop.LoginResult{}, mapBackendError(reqCtx, b.ctx, paths, err, OutcomeUnchanged)
	}
	return res, nil
}

func (b *localOfflineBackend) ReauthorizeAccount(reqCtx context.Context, id string, req desktop.LoginRequest) (desktop.LoginResult, error) {
	if reqCtx != nil && reqCtx.Err() != nil {
		return desktop.LoginResult{}, interruptedError(reqCtx.Err())
	}
	paths, err := b.ctx.paths()
	if err != nil {
		return desktop.LoginResult{}, err
	}
	res, err := desktop.ReauthorizeAccountOffline(reqCtx, paths, b.allowDefaultAutoInit(), id, req)
	if err != nil {
		return desktop.LoginResult{}, mapBackendError(reqCtx, b.ctx, paths, err, OutcomeUnchanged)
	}
	return res, nil
}

func (b *localOfflineBackend) RefreshAccount(reqCtx context.Context, id string) (desktop.AccountRecord, error) {
	if reqCtx != nil && reqCtx.Err() != nil {
		return desktop.AccountRecord{}, interruptedError(reqCtx.Err())
	}
	paths, err := b.ctx.paths()
	if err != nil {
		return desktop.AccountRecord{}, err
	}
	rec, err := desktop.RefreshAccountOffline(reqCtx, paths, b.allowDefaultAutoInit(), id)
	if err != nil {
		return desktop.AccountRecord{}, mapBackendError(reqCtx, b.ctx, paths, err, OutcomeUnchanged)
	}
	return rec, nil
}

func (b *localOfflineBackend) DeleteAccount(reqCtx context.Context, id string) (desktop.AccountRecord, error) {
	if reqCtx != nil && reqCtx.Err() != nil {
		return desktop.AccountRecord{}, interruptedError(reqCtx.Err())
	}
	paths, err := b.ctx.paths()
	if err != nil {
		return desktop.AccountRecord{}, err
	}
	rec, err := desktop.DeleteManagedAccountOffline(reqCtx, paths, b.allowDefaultAutoInit(), id)
	if err != nil {
		return desktop.AccountRecord{}, mapBackendError(reqCtx, b.ctx, paths, err, OutcomeUnchanged)
	}
	return rec, nil
}

// --- Tier 1 local loopback IPC backend ---

type localIPCBackend struct {
	ctx     *cliContext
	offline *localOfflineBackend
	client  *control.Client
	status  *control.StatusPayload
}

func newLocalIPCBackend(ctx *cliContext, client *control.Client, status *control.StatusPayload) *localIPCBackend {
	return &localIPCBackend{
		ctx:     ctx,
		offline: &localOfflineBackend{ctx: ctx},
		client:  client,
		status:  status,
	}
}

func (b *localIPCBackend) Close() {
	if b != nil && b.client != nil {
		b.client.CloseIdleConnections()
	}
}

func (b *localIPCBackend) Capabilities() Capabilities {
	if b == nil || b.status == nil {
		return Capabilities{Mode: BackendModeLocalIPC, CanControlService: true}
	}
	c := b.status.Capabilities
	return Capabilities{
		Mode:                  BackendModeLocalIPC,
		CanControlService:     c.CanControlService,
		CanManagePlugins:      c.CanManagePlugins,
		CanRunLivePluginUsage: c.CanRunLivePluginUsage,
		CanImportLocal:        c.CanImportLocal,
		CanMutateOffline:      c.CanMutateOffline,
		SupportsRemoteLogin:   c.SupportsRemoteLogin,
	}
}

func (b *localIPCBackend) ListModels(reqCtx context.Context) (ModelsSnapshot, error) {
	return b.offline.listModelsWithLive(reqCtx, b.status)
}

func (b *localIPCBackend) ListAgents(reqCtx context.Context) ([]AgentInfoDTO, error) {
	return b.offline.ListAgents(reqCtx)
}

func (b *localIPCBackend) InspectAgent(reqCtx context.Context, agent string, opts AgentInspectOptions) (AgentInspectDTO, error) {
	return b.offline.inspectAgentWithLive(reqCtx, agent, opts, b.status)
}

func (b *localIPCBackend) Status(reqCtx context.Context, lang Lang) (StatusDTO, error) {
	if reqCtx == nil {
		reqCtx = context.Background()
	}
	if reqCtx.Err() != nil {
		return StatusDTO{}, interruptedError(reqCtx.Err())
	}
	live := b.status
	if live == nil && b.client != nil {
		var err error
		live, err = b.client.Status(reqCtx)
		if err != nil {
			return StatusDTO{}, mapControlError(reqCtx, err, OutcomeUnchanged)
		}
		b.status = live
	}
	if live == nil {
		return b.offline.Status(reqCtx, lang)
	}

	caps := b.Capabilities()
	appName := strings.TrimSpace(live.AppName)
	if appName == "" {
		appName = desktop.AppName()
	}
	ver := strings.TrimSpace(live.Version)
	if ver == "" {
		ver = effectiveVersion()
	}
	cfgDir := live.ConfigDir
	if cfgDir == "" {
		if p, err := b.ctx.paths(); err == nil {
			cfgDir = p.Root
		}
	}

	boundAddr := strings.TrimSpace(live.ProxyAddr)
	if boundAddr != "" {
		if norm, _, err := normalizeLiveProxyOrigin(boundAddr, live.ProxyTLS); err == nil {
			boundAddr = norm
		}
	}

	dto := StatusDTO{
		SchemaVersion:   cliSchemaVersion,
		AppName:         appName,
		Version:         ver,
		Initialized:     live.Initialized,
		ConfigDir:       cfgDir,
		BackendMode:     BackendModeLocalIPC,
		Capabilities:    caps,
		ProxyRunning:    live.ProxyRunning,
		BoundAddress:    boundAddr,
		SavedAddress:    live.SavedAddress,
		PublicURL:       live.PublicURL,
		ListenMode:      live.ListenMode,
		ProxyMode:       live.ProxyMode,
		RoutingStrategy: live.RoutingStrategy,
		Counts: StatusCountsDTO{
			ClientKeys:      live.Counts.ClientKeys,
			APISources:      live.Counts.APISources,
			OAuthAccounts:   live.Counts.OAuthAccounts,
			KeyPlanAccounts: live.Counts.KeyPlanAccounts,
			TotalAccounts:   live.Counts.TotalAccounts,
		},
	}

	if rawPub := strings.TrimSpace(os.Getenv("AKPROXY_PUBLIC_URL")); rawPub != "" {
		if containsControlRune(rawPub) {
			dto.Warnings = append(dto.Warnings, tr(lang,
				"AKPROXY_PUBLIC_URL 格式无效，已忽略",
				"AKPROXY_PUBLIC_URL is invalid and was ignored",
			))
		} else if pub, pubErr := desktop.ParsePublicURL(rawPub); pubErr != nil {
			dto.Warnings = append(dto.Warnings, tr(lang,
				"AKPROXY_PUBLIC_URL 格式无效，已忽略",
				"AKPROXY_PUBLIC_URL is invalid and was ignored",
			))
		} else if pub != "" {
			dto.PublicURL = pub
		}
	}

	// Parity with localOfflineBackend.Status: honor explicit --port / AKPROXY_PORT overrides.
	portFlagSet := b.ctx.flagChanged("port")
	envPort, envPortSet, envPortErr := desktop.EnvPort()
	if portFlagSet {
		if envPortSet && envPortErr != nil {
			dto.Warnings = append(dto.Warnings, tr(lang,
				"AKPROXY_PORT 格式无效，已由 --port 覆盖",
				"AKPROXY_PORT is invalid and was overridden by --port",
			))
		}
	} else if envPortSet {
		if envPortErr != nil {
			return StatusDTO{}, usageError("invalid_port", map[string]string{
				"env":   desktop.EnvPortKey,
				"value": safeScalarFlagValue(os.Getenv(desktop.EnvPortKey)),
			}, nil)
		}
		if envSaved, addrErr := clientOriginURL(desktop.Listen{Host: "127.0.0.1", Port: envPort, TLSEnabled: live.ProxyTLS}); addrErr == nil {
			dto.SavedAddress = envSaved
		}
	}
	if portFlagSet || envPortSet {
		overridePort := envPort
		if portFlagSet {
			overridePort = int(b.ctx.flags.port)
		}
		dto.ProxyRunning = false
		dto.BoundAddress = ""
		if probeAddr, addrErr := clientOriginURL(desktop.Listen{Host: "127.0.0.1", Port: overridePort, TLSEnabled: live.ProxyTLS}); addrErr == nil {
			healthy, _, probeErr := probeHealthURL(reqCtx, probeAddr+"/healthz", 1500*time.Millisecond, true)
			if probeErr != nil && isInterruptError(probeErr) {
				return StatusDTO{}, probeErr
			}
			if healthy {
				dto.ProxyRunning = true
				dto.BoundAddress = probeAddr
			}
		}
	}

	for _, w := range live.Warnings {
		switch w {
		case "sources.json could not be decoded":
			dto.Warnings = append(dto.Warnings, tr(lang, "sources.json 无法读取或已损坏", w))
		case "accounts directory could not be read":
			dto.Warnings = append(dto.Warnings, tr(lang, "账号目录无法读取", w))
		default:
			if strings.TrimSpace(w) != "" {
				dto.Warnings = append(dto.Warnings, w)
			}
		}
	}
	return dto, nil
}

func (b *localIPCBackend) Doctor(reqCtx context.Context, opts DoctorOptions) (DoctorDTO, error) {
	if opts.Offline {
		return runLocalDoctor(reqCtx, b.ctx, opts, nil)
	}
	return runLocalDoctor(reqCtx, b.ctx, opts, b.status)
}

func (b *localIPCBackend) Connect(reqCtx context.Context, opts ConnectOptions) (ConnectDTO, error) {
	return b.offline.connectWithLive(reqCtx, opts, b.status)
}

func (b *localIPCBackend) ValidateSettings(reqCtx context.Context, lang Lang) (SettingsValidateDTO, error) {
	return b.offline.ValidateSettings(reqCtx, lang)
}

func (b *localIPCBackend) StartService(reqCtx context.Context) (*control.StatusPayload, error) {
	st, err := b.client.StartService(reqCtx)
	if err != nil {
		return nil, mapServiceControlError(reqCtx, "start", err)
	}
	b.status = st
	return st, nil
}

func (b *localIPCBackend) StopService(reqCtx context.Context) (*control.StatusPayload, error) {
	st, err := b.client.StopService(reqCtx)
	if err != nil {
		return nil, mapServiceControlError(reqCtx, "stop", err)
	}
	b.status = st
	return st, nil
}

func (b *localIPCBackend) RestartService(reqCtx context.Context) (*control.StatusPayload, error) {
	st, err := b.client.RestartService(reqCtx)
	if err != nil {
		return nil, mapServiceControlError(reqCtx, "restart", err)
	}
	b.status = st
	return st, nil
}

func (b *localIPCBackend) PortFix(reqCtx context.Context) (*control.StatusPayload, error) {
	st, err := b.client.PortFix(reqCtx)
	if err != nil {
		return nil, mapServiceControlError(reqCtx, "port-fix", err)
	}
	b.status = st
	return st, nil
}

// --- P1b localIPCBackend CRUD ---

func (b *localIPCBackend) ipcPaths() desktop.Paths {
	if b.ctx != nil {
		if p, err := b.ctx.paths(); err == nil {
			return p
		}
	}
	return desktop.Paths{}
}

func (b *localIPCBackend) ListSettings(reqCtx context.Context) ([]desktop.SettingValue, error) {
	vals, err := b.client.ListSettings(reqCtx)
	if err != nil {
		return nil, mapBackendError(reqCtx, b.ctx, b.ipcPaths(), err, OutcomeUnchanged)
	}
	return vals, nil
}

func (b *localIPCBackend) GetSetting(reqCtx context.Context, key string) (desktop.SettingValue, error) {
	val, err := b.client.GetSetting(reqCtx, key)
	if err != nil {
		return desktop.SettingValue{}, mapBackendError(reqCtx, b.ctx, b.ipcPaths(), err, OutcomeUnchanged)
	}
	return val, nil
}

func (b *localIPCBackend) ApplySettings(reqCtx context.Context, updates map[string]string) (desktop.SettingsApplyResult, error) {
	res, err := b.client.ApplySettings(reqCtx, updates)
	if err != nil {
		return res, mapBackendError(reqCtx, b.ctx, b.ipcPaths(), err, OutcomeUnknown)
	}
	return res, nil
}

func (b *localIPCBackend) ResetSetting(reqCtx context.Context, key string) (desktop.SettingsApplyResult, error) {
	res, err := b.client.ResetSetting(reqCtx, key)
	if err != nil {
		return res, mapBackendError(reqCtx, b.ctx, b.ipcPaths(), err, OutcomeUnknown)
	}
	return res, nil
}

func (b *localIPCBackend) ListClientKeys(reqCtx context.Context, reveal bool) ([]desktop.ClientKeyRecord, error) {
	records, err := b.client.ListClientKeys(reqCtx, reveal)
	if err != nil {
		return nil, mapBackendError(reqCtx, b.ctx, b.ipcPaths(), err, OutcomeUnchanged)
	}
	for i := range records {
		records[i].KeyMask = sanitizeKeyMaskForCLI(records[i])
		if !reveal {
			records[i].PlainKey = ""
		}
	}
	return records, nil
}

func (b *localIPCBackend) AddClientKey(reqCtx context.Context, value, label string) (desktop.ClientKeyRecord, error) {
	rec, err := b.client.AddClientKey(reqCtx, value, label)
	if err != nil {
		return desktop.ClientKeyRecord{}, mapBackendError(reqCtx, b.ctx, b.ipcPaths(), err, OutcomeUnknown)
	}
	rec.KeyMask = sanitizeKeyMaskForCLI(rec)
	return rec, nil
}

func (b *localIPCBackend) LabelClientKey(reqCtx context.Context, ref, label string, clear bool) (desktop.ClientKeyRecord, error) {
	rec, err := b.client.LabelClientKey(reqCtx, ref, label, clear)
	if err != nil {
		return desktop.ClientKeyRecord{}, mapBackendError(reqCtx, b.ctx, b.ipcPaths(), err, OutcomeUnknown)
	}
	rec.KeyMask = sanitizeKeyMaskForCLI(rec)
	return rec, nil
}

func (b *localIPCBackend) RotateClientKey(reqCtx context.Context, ref string) (desktop.ClientKeyRecord, error) {
	rec, err := b.client.RotateClientKey(reqCtx, ref)
	if err != nil {
		return desktop.ClientKeyRecord{}, mapBackendError(reqCtx, b.ctx, b.ipcPaths(), err, OutcomeUnknown)
	}
	rec.KeyMask = sanitizeKeyMaskForCLI(rec)
	return rec, nil
}

func (b *localIPCBackend) DeleteClientKey(reqCtx context.Context, ref string) (desktop.ClientKeyRecord, error) {
	rec, err := b.client.DeleteClientKey(reqCtx, ref)
	if err != nil {
		return desktop.ClientKeyRecord{}, mapBackendError(reqCtx, b.ctx, b.ipcPaths(), err, OutcomeUnknown)
	}
	rec.KeyMask = sanitizeKeyMaskForCLI(rec)
	return rec, nil
}

func (b *localIPCBackend) ListCustomSources(reqCtx context.Context, search string) ([]desktop.APISource, error) {
	sources, err := b.client.ListCustomSources(reqCtx, search)
	if err != nil {
		return nil, mapBackendError(reqCtx, b.ctx, b.ipcPaths(), err, OutcomeUnchanged)
	}
	return sources, nil
}

func (b *localIPCBackend) ShowCustomSource(reqCtx context.Context, id string) (desktop.APISourceDetail, error) {
	detail, err := b.client.ShowCustomSource(reqCtx, id)
	if err != nil {
		return desktop.APISourceDetail{}, mapBackendError(reqCtx, b.ctx, b.ipcPaths(), err, OutcomeUnchanged)
	}
	return detail, nil
}

func (b *localIPCBackend) ListProviderTemplates(reqCtx context.Context, refresh bool, search string) ([]desktop.ProviderTemplate, error) {
	templates, err := b.client.ListProviderTemplates(reqCtx, refresh, search)
	if err != nil {
		return nil, mapBackendError(reqCtx, b.ctx, b.ipcPaths(), err, OutcomeUnchanged)
	}
	return templates, nil
}

func (b *localIPCBackend) AddTemplateSource(reqCtx context.Context, templateID, apiKey string) (desktop.APISource, error) {
	src, err := b.client.AddSource(reqCtx, control.SourceAddRequest{
		TemplateID: templateID,
		APIKey:     apiKey,
	})
	if err != nil {
		return desktop.APISource{}, mapBackendError(reqCtx, b.ctx, b.ipcPaths(), err, OutcomeUnknown)
	}
	return src, nil
}

func (b *localIPCBackend) AddCustomSource(reqCtx context.Context, apiKey, rawBaseURL string) (desktop.APISource, error) {
	src, err := b.client.AddSource(reqCtx, control.SourceAddRequest{
		BaseURL: rawBaseURL,
		APIKey:  apiKey,
	})
	if err != nil {
		return desktop.APISource{}, mapBackendError(reqCtx, b.ctx, b.ipcPaths(), err, OutcomeUnknown)
	}
	return src, nil
}

func (b *localIPCBackend) RefreshCustomSource(reqCtx context.Context, id string) (desktop.APISource, error) {
	src, err := b.client.RefreshCustomSource(reqCtx, id)
	if err != nil {
		return desktop.APISource{}, mapBackendError(reqCtx, b.ctx, b.ipcPaths(), err, OutcomeUnknown)
	}
	return src, nil
}

func (b *localIPCBackend) DeleteCustomSource(reqCtx context.Context, id string) error {
	if err := b.client.DeleteCustomSource(reqCtx, id); err != nil {
		return mapBackendError(reqCtx, b.ctx, b.ipcPaths(), err, OutcomeUnknown)
	}
	return nil
}

func (b *localIPCBackend) ListAccounts(reqCtx context.Context, serviceFilter string) ([]desktop.AccountRecord, error) {
	accts, err := b.client.ListAccounts(reqCtx, serviceFilter)
	if err != nil {
		return nil, mapBackendError(reqCtx, b.ctx, b.ipcPaths(), err, OutcomeUnchanged)
	}
	return accts, nil
}

func (b *localIPCBackend) ShowAccount(reqCtx context.Context, id string) (desktop.AccountDetailRecord, error) {
	detail, err := b.client.ShowAccount(reqCtx, id)
	if err != nil {
		return desktop.AccountDetailRecord{}, mapBackendError(reqCtx, b.ctx, b.ipcPaths(), err, OutcomeUnchanged)
	}
	return detail, nil
}

func (b *localIPCBackend) LoginAccount(reqCtx context.Context, req desktop.LoginRequest) (desktop.LoginResult, error) {
	ctrlReq := control.AccountLoginRequest{
		Service:      req.Service,
		Site:         req.Site,
		APIKey:       req.APIKey,
		NoOpen:       req.NoOpen,
		OnDeviceCode: req.OnDeviceCode,
	}
	if req.Timeout > 0 {
		secs := int(math.Ceil(req.Timeout.Seconds()))
		if secs < 1 {
			secs = 1
		}
		ctrlReq.TimeoutSeconds = secs
	}
	res, err := b.client.LoginAccount(reqCtx, ctrlReq)
	if err != nil {
		return desktop.LoginResult{}, mapBackendError(reqCtx, b.ctx, b.ipcPaths(), err, OutcomeUnknown)
	}
	return res, nil
}

func (b *localIPCBackend) ReauthorizeAccount(reqCtx context.Context, id string, req desktop.LoginRequest) (desktop.LoginResult, error) {
	ctrlReq := control.AccountReauthRequest{
		ID:           id,
		NoOpen:       req.NoOpen,
		OnDeviceCode: req.OnDeviceCode,
	}
	if req.Timeout > 0 {
		secs := int(math.Ceil(req.Timeout.Seconds()))
		if secs < 1 {
			secs = 1
		}
		ctrlReq.TimeoutSeconds = secs
	}
	res, err := b.client.ReauthorizeAccount(reqCtx, ctrlReq)
	if err != nil {
		return desktop.LoginResult{}, mapBackendError(reqCtx, b.ctx, b.ipcPaths(), err, OutcomeUnknown)
	}
	return res, nil
}

func (b *localIPCBackend) RefreshAccount(reqCtx context.Context, id string) (desktop.AccountRecord, error) {
	rec, err := b.client.RefreshAccount(reqCtx, id)
	if err != nil {
		return desktop.AccountRecord{}, mapBackendError(reqCtx, b.ctx, b.ipcPaths(), err, OutcomeUnknown)
	}
	return rec, nil
}

func (b *localIPCBackend) DeleteAccount(reqCtx context.Context, id string) (desktop.AccountRecord, error) {
	rec, err := b.client.DeleteAccount(reqCtx, id)
	if err != nil {
		return desktop.AccountRecord{}, mapBackendError(reqCtx, b.ctx, b.ipcPaths(), err, OutcomeUnknown)
	}
	return rec, nil
}

func sanitizeKeyMaskForCLI(rec desktop.ClientKeyRecord) string {
	if rec.PlainKey != "" {
		return maskClientKeyForCLI(rec.PlainKey)
	}
	if strings.Contains(rec.KeyMask, "••••") {
		return "••••••••"
	}
	return rec.KeyMask
}

func parseDesktopOutcome(raw string, fallback Outcome) Outcome {
	switch Outcome(strings.TrimSpace(raw)) {
	case OutcomeUnchanged, OutcomePersisted, OutcomeApplied, OutcomePartial, OutcomeUnknown:
		return Outcome(strings.TrimSpace(raw))
	default:
		if fallback != "" {
			return fallback
		}
		return OutcomeUnknown
	}
}

// mapBackendError maps desktop/control CRUD & offline-lock errors into typed
// CLIError values with accurate exit codes and preserved honest outcomes.
func mapBackendError(reqCtx context.Context, ctx *cliContext, paths desktop.Paths, err error, defaultOutcome Outcome) error {
	if err == nil {
		return nil
	}
	var ce *CLIError
	if errors.As(err, &ce) && ce != nil {
		return ce
	}
	if errors.Is(err, control.ErrStaleDaemon) {
		return newCLIError(ErrCodeCLIStaleDaemon, OutcomeUnchanged, 1, "", nil, err)
	}
	if errors.Is(err, desktop.ErrProfileMigrationRequired) {
		return newCLIError(ErrCodeCLIMigrationRequired, OutcomeUnchanged, 2, "", nil, err)
	}
	if errors.Is(err, desktop.ErrProfileNotInitialized) {
		params := map[string]string{}
		if ctx != nil && ctx.customConfigDir {
			params["custom"] = "true"
			if paths.Root != "" {
				params["dir"] = paths.Root
			}
		}
		return newCLIError(ErrCodeConfigNotInitialized, OutcomeUnchanged, 2, "", params, err)
	}
	if errors.Is(err, desktop.ErrProfileLocked) {
		return newCLIError(ErrCodeCLIDaemonConflict, OutcomeUnchanged, 1, "", nil, err)
	}

	outcome := parseDesktopOutcome(desktop.ErrorOutcome(err), defaultOutcome)

	if (reqCtx != nil && reqCtx.Err() != nil) || isInterruptError(err) {
		if outcome != "" && outcome != OutcomeUnchanged {
			return newCLIError(ErrCodeCLIInterrupted, outcome, 130, "", nil, err)
		}
		return interruptedError(err)
	}

	var appErr *desktop.AppError
	hasAppErr := errors.As(err, &appErr) && appErr != nil

	if errors.Is(err, desktop.ErrNumericClientKeyRef) ||
		(hasAppErr && appErr.Params != nil && appErr.Params["resource"] == "client_key" && appErr.Params["reason"] == "numeric_index_rejected") {
		return usageError("client_key_numeric_index", nil, err)
	}
	if errors.Is(err, desktop.ErrAmbiguousClientKeyRef) ||
		(hasAppErr && appErr.Params != nil && appErr.Params["resource"] == "client_key" && appErr.Params["reason"] == "ambiguous") {
		return usageError("client_key_ambiguous", nil, err)
	}
	if hasAppErr && appErr.Params != nil && appErr.Params["resource"] == "client_key" && appErr.Params["reason"] == "invalid_ref" {
		return usageError("client_key_short_sha256", nil, err)
	}
	if hasAppErr && appErr.Code == desktop.ErrCodeConfigWrite && appErr.Params != nil &&
		appErr.Params["resource"] == "client_key" && appErr.Params["reason"] == "invalid_value" {
		return usageError("empty_label", nil, err)
	}
	if errors.Is(err, desktop.ErrUnknownSettingKey) ||
		(hasAppErr && appErr.Code == desktop.ErrCodeNotFound && appErr.Params != nil && appErr.Params["resource"] == "setting") {
		params := map[string]string{}
		if hasAppErr && appErr.Params != nil {
			if k := strings.TrimSpace(appErr.Params["key"]); k != "" {
				params["key"] = k
				if sug := strings.TrimSpace(appErr.Params["suggestion"]); sug != "" {
					params["suggestion"] = sug
				} else if sug := desktop.SuggestSettingKey(k); sug != "" {
					params["suggestion"] = sug
				}
			}
		}
		return usageError("unknown_setting_key", params, err)
	}
	if errors.Is(err, desktop.ErrInvalidSettingValue) ||
		(hasAppErr && appErr.Params != nil && appErr.Params["resource"] == "setting" &&
			(appErr.Params["reason"] == "invalid_value" || appErr.Params["reason"] == "empty")) {
		params := map[string]string{}
		if hasAppErr && appErr.Params != nil {
			if k := strings.TrimSpace(appErr.Params["key"]); k != "" {
				params["key"] = k
			}
			if exp := strings.TrimSpace(appErr.Params["expected"]); exp != "" {
				params["expected"] = exp
			}
		}
		return usageError("invalid_setting_value", params, err)
	}

	if hasAppErr {
		return wrapWithOutcome(appErr, outcome)
	}
	return wrapWithOutcome(err, outcome)
}

func mapServiceControlError(reqCtx context.Context, action string, err error) error {
	return mapControlErrorWithOutcome(reqCtx, err, OutcomeUnknown, func(appErr *desktop.AppError) Outcome {
		return serviceAppErrorOutcome(action, appErr)
	})
}

func serviceAppErrorOutcome(action string, appErr *desktop.AppError) Outcome {
	if appErr == nil {
		return OutcomeUnknown
	}
	switch action {
	case "start", "stop":
		if appErr.Code == desktop.ErrCodeServiceStopTimeout {
			return OutcomeUnknown
		}
		return OutcomeUnchanged
	case "restart":
		switch appErr.Code {
		case desktop.ErrCodeServiceNotRunning,
			desktop.ErrCodeAppNotReady,
			desktop.ErrCodeLoginInProgress:
			return OutcomeUnchanged
		case desktop.ErrCodeServiceStopTimeout:
			return OutcomeUnknown
		default:
			return OutcomePartial
		}
	case "port-fix":
		switch appErr.Code {
		case desktop.ErrCodeConfigRead,
			desktop.ErrCodeConfigWrite,
			desktop.ErrCodeNoAvailablePort,
			desktop.ErrCodeAppNotReady,
			desktop.ErrCodeInvalidPort,
			desktop.ErrCodeInvalidListenHost,
			desktop.ErrCodeInvalidListenScope,
			desktop.ErrCodeInvalidProxyURL,
			desktop.ErrCodeInvalidRouting,
			desktop.ErrCodeNoClientKeys,
			desktop.ErrCodeDuplicateClientKey,
			desktop.ErrCodeInvalidAuthDir,
			desktop.ErrCodeTLSCertRequired:
			return OutcomeUnchanged
		case desktop.ErrCodeServiceStopTimeout:
			return OutcomeUnknown
		case desktop.ErrCodePortInUse,
			desktop.ErrCodeServiceStartFailed,
			desktop.ErrCodeServiceStartTimeout:
			return OutcomePersisted
		default:
			return OutcomeUnknown
		}
	default:
		return OutcomeUnchanged
	}
}

func mapControlError(reqCtx context.Context, err error, transportOutcome Outcome) error {
	return mapControlErrorWithOutcome(reqCtx, err, transportOutcome, nil)
}

func mapControlErrorWithOutcome(reqCtx context.Context, err error, transportOutcome Outcome, appOutcomeFn func(*desktop.AppError) Outcome) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, control.ErrStaleDaemon) {
		return newCLIError(ErrCodeCLIStaleDaemon, OutcomeUnchanged, 1, "", nil, err)
	}
	if (reqCtx != nil && reqCtx.Err() != nil) || isInterruptError(err) {
		if transportOutcome != "" && transportOutcome != OutcomeUnchanged {
			return newCLIError(ErrCodeCLIInterrupted, transportOutcome, 130, "", nil, err)
		}
		return interruptedError(err)
	}
	var appErr *desktop.AppError
	if errors.As(err, &appErr) && appErr != nil {
		outcome := OutcomeUnchanged
		if appOutcomeFn != nil {
			if computed := appOutcomeFn(appErr); computed != "" {
				outcome = computed
			}
		}
		return wrapWithOutcome(appErr, outcome)
	}
	if transportOutcome == "" {
		transportOutcome = OutcomeUnknown
	}
	return wrapWithOutcome(err, transportOutcome)
}

func containsControlRune(s string) bool {
	if !utf8.ValidString(s) {
		return true
	}
	for _, r := range s {
		if unicode.IsControl(r) || r < 0x20 || r == 0x7f {
			return true
		}
	}
	return false
}

// --- Shared loopback HTTP health probe & sanitization helpers ---

func isLoopbackURL(u *url.URL) bool {
	if u == nil {
		return false
	}
	host := strings.TrimSuffix(strings.TrimSpace(u.Hostname()), ".")
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func probeHTTPHealth(ctx context.Context, targetURL string, timeout time.Duration, alwaysBypassProxy bool) (healthy bool, statusCode int, err error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if ctx.Err() != nil {
		return false, 0, interruptedError(ctx.Err())
	}
	u, parseErr := url.Parse(targetURL)
	if parseErr != nil {
		return false, 0, parseErr
	}
	probeCtx := ctx
	var cancel context.CancelFunc
	if timeout > 0 {
		probeCtx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	req, reqErr := http.NewRequestWithContext(probeCtx, http.MethodGet, targetURL, nil)
	if reqErr != nil {
		return false, 0, reqErr
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	if alwaysBypassProxy || isLoopbackURL(u) {
		transport.Proxy = nil
	}
	defer transport.CloseIdleConnections()
	client := &http.Client{
		Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	resp, doErr := client.Do(req)
	if doErr != nil {
		if ctx.Err() != nil {
			return false, 0, interruptedError(ctx.Err())
		}
		return false, 0, doErr
	}
	defer resp.Body.Close()
	_, copyErr := io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if ctx.Err() != nil {
		return false, resp.StatusCode, interruptedError(ctx.Err())
	}
	if copyErr != nil {
		return false, resp.StatusCode, copyErr
	}
	if probeCtx.Err() != nil {
		return false, resp.StatusCode, probeCtx.Err()
	}
	return resp.StatusCode >= 200 && resp.StatusCode < 300, resp.StatusCode, nil
}

func validateCLIJSONReadOnly(root string) (exists bool, valid bool, modelID string, err error) {
	path := filepath.Join(root, "cli.json")
	raw, readErr := os.ReadFile(path)
	if readErr != nil {
		if errors.Is(readErr, os.ErrNotExist) {
			return false, true, "", nil
		}
		return true, false, "", readErr
	}
	var obj map[string]json.RawMessage
	if jsonErr := json.Unmarshal(raw, &obj); jsonErr != nil || obj == nil {
		return true, false, "", errors.New("cli.json must be a JSON object")
	}
	var doc struct {
		Model *struct {
			ID string `json:"id"`
		} `json:"model"`
	}
	if jsonErr := json.Unmarshal(raw, &doc); jsonErr != nil {
		return true, false, "", jsonErr
	}
	if doc.Model != nil {
		modelID = strings.TrimSpace(doc.Model.ID)
	}
	return true, true, modelID, nil
}

var (
	reWholeUnixHome   = regexp.MustCompile(`^(/(?:Users|home)/)([^/\\\r\n,:;"']+)$`)
	reWholeWinHome    = regexp.MustCompile(`(?i)^([A-Z]:[/\\]Users[/\\])([^/\\\r\n,:;"']+)$`)
	reUnixHomeSlashed = regexp.MustCompile(`(/(?:Users|home)/)([^/\\\r\n,:;"']+)(/|\\)`)
	reWinHomeSlashed  = regexp.MustCompile(`(?i)([A-Z]:[/\\]Users[/\\])([^/\\\r\n,:;"']+)([/\\])`)
	reUnixHomeToken   = regexp.MustCompile(`(/(?:Users|home)/)([^/\\\s,:;"'()]+)`)
	reWinHomeToken    = regexp.MustCompile(`(?i)([A-Z]:[/\\]Users[/\\])([^/\\\s,:;"'()]+)`)
)

// redactHomePath masks OS home directory usernames when redact is true.
func redactHomePath(raw string, redact bool) string {
	clean := termsafe.Line(raw)
	if !redact || clean == "" {
		return clean
	}
	sep := string(os.PathSeparator)
	var homes []string
	if h, err := userHomeDir(); err == nil && strings.TrimSpace(h) != "" {
		homes = append(homes, filepath.Clean(h))
	}
	for _, envKey := range []string{"HOME", "USERPROFILE"} {
		if h := strings.TrimSpace(os.Getenv(envKey)); h != "" {
			homes = append(homes, filepath.Clean(h))
		}
	}
	for _, home := range homes {
		if home == "" || home == sep {
			continue
		}
		if replaced, ok := trimPathPrefix(clean, home); ok {
			return replaced
		}
		if slashed := filepath.ToSlash(home); slashed != home {
			if replaced, ok := trimPathPrefix(clean, slashed); ok {
				return replaced
			}
		}
	}
	out := clean
	for _, home := range homes {
		if len(home) > 3 {
			out = replacePathVariant(out, home, "~")
			if slashed := filepath.ToSlash(home); slashed != home && len(slashed) > 3 {
				out = replacePathVariant(out, slashed, "~")
			}
		}
	}
	if reWholeUnixHome.MatchString(out) {
		return reWholeUnixHome.ReplaceAllString(out, "${1}<redacted>")
	}
	if reWholeWinHome.MatchString(out) {
		return reWholeWinHome.ReplaceAllString(out, "${1}<redacted>")
	}
	out = reUnixHomeSlashed.ReplaceAllString(out, "${1}<redacted>${3}")
	out = reWinHomeSlashed.ReplaceAllString(out, "${1}<redacted>${3}")
	out = reUnixHomeToken.ReplaceAllString(out, "${1}<redacted>")
	out = reWinHomeToken.ReplaceAllString(out, "${1}<redacted>")
	return out
}

func trimPathPrefix(path, prefix string) (string, bool) {
	if runtime.GOOS != "windows" {
		if !strings.HasPrefix(path, prefix) {
			return "", false
		}
		if len(path) == len(prefix) {
			return "~", true
		}
		next := path[len(prefix)]
		if next == '/' || next == '\\' {
			return "~" + path[len(prefix):], true
		}
		return "", false
	}
	re, err := regexp.Compile("(?i)^" + regexp.QuoteMeta(prefix) + `([/\\]|$)`)
	if err != nil {
		return "", false
	}
	loc := re.FindStringIndex(path)
	if loc == nil {
		return "", false
	}
	matchEnd := loc[1]
	// Preserve any matched separator character at the end of the match.
	if matchEnd > 0 && (path[matchEnd-1] == '/' || path[matchEnd-1] == '\\') {
		return "~" + path[matchEnd-1:], true
	}
	return "~" + path[matchEnd:], true
}

func replacePathVariant(s, needle, repl string) string {
	if runtime.GOOS != "windows" {
		return strings.ReplaceAll(s, needle, repl)
	}
	re, err := regexp.Compile("(?i)" + regexp.QuoteMeta(needle))
	if err != nil {
		return strings.ReplaceAll(s, needle, repl)
	}
	return re.ReplaceAllLiteralString(s, repl)
}

func redactAccountLabel(label string, redact bool) string {
	clean := termsafe.Line(label)
	if !redact || clean == "" {
		return clean
	}
	if strings.Contains(clean, "@") {
		return "••••@••••"
	}
	return "••••••••"
}
