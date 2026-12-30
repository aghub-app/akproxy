package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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
// P0b ships localOfflineBackend; P1 plugs in Tier 1 localIPCBackend and P2 plugs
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
}

// Test hooks for local inspection helpers.
var (
	probeHealthURL = probeHTTPHealth
	findAgentBin   = desktop.FindBinary
	userHomeDir    = os.UserHomeDir
)

type localOfflineBackend struct {
	ctx *cliContext
}

func newLocalOfflineBackend(ctx *cliContext) Backend {
	return &localOfflineBackend{ctx: ctx}
}

func (b *localOfflineBackend) Capabilities() Capabilities {
	return Capabilities{
		Mode:                  BackendModeLocalOffline,
		CanControlService:     false,
		CanManagePlugins:      false,
		CanRunLivePluginUsage: false,
		CanImportLocal:        false,
		CanMutateOffline:      true,
		SupportsRemoteLogin:   false,
	}
}

func (b *localOfflineBackend) ListModels(reqCtx context.Context) (ModelsSnapshot, error) {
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
	base, key, err := b.ctx.proxyClient(paths)
	if err != nil {
		return ModelsSnapshot{}, err
	}
	models, err := fetchModelsWithContext(reqCtx, base, key)
	if err != nil {
		return ModelsSnapshot{}, wrapWithOutcome(err, OutcomeUnchanged)
	}
	if reqCtx.Err() != nil {
		return ModelsSnapshot{}, interruptedError(reqCtx.Err())
	}
	saved, _ := ReadModelID(filepath.Join(paths.Root, "cli.json"))
	return ModelsSnapshot{
		ProxyURL:     base,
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
	client, err := b.ctx.proxyClientDetailed(paths)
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

	var effectiveModel, modelSource string
	var inCatalog bool
	if override := strings.TrimSpace(opts.ModelOverride); override != "" {
		effectiveModel = override
		modelSource = "--model"
		inCatalog = slices.Contains(models, effectiveModel)
	} else {
		var rawSource string
		effectiveModel, rawSource = resolveEffectiveModel(agent, saved, models)
		if rawSource == "saved" {
			modelSource = "cli.json"
		} else {
			modelSource = rawSource
		}
		inCatalog = slices.Contains(models, effectiveModel)
	}

	displayKey := desktop.MaskAPIKey(client.Key.Key)
	if opts.Reveal {
		displayKey = client.Key.Key
	}
	preview, err := previewLaunch(agent, client.BaseURL, displayKey, effectiveModel, models)
	if err != nil {
		return AgentInspectDTO{}, err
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
		ClientKey:    client.Key.toDTO(opts.Reveal, client.KeyRefSource, client.KeyRefSafe),
		Argv:         preview.Argv,
		Env:          preview.Env,
		ClearEnv:     preview.Clear,
		VirtualFiles: preview.VirtualFiles,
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
		pub, pubErr := desktop.ParsePublicURL(rawPub)
		if pubErr != nil {
			dto.Warnings = append(dto.Warnings, tr(lang,
				"AKPROXY_PUBLIC_URL 格式无效，已忽略",
				"AKPROXY_PUBLIC_URL is invalid and was ignored",
			))
		} else {
			dto.PublicURL = pub
		}
	}

	statInfo, statErr := os.Stat(paths.Config)
	if statErr != nil {
		if errors.Is(statErr, os.ErrNotExist) {
			dto.Initialized = false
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
	dto.Initialized = true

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
	if envPort, set, envErr := desktop.EnvPort(); set {
		if envErr != nil {
			return StatusDTO{}, usageError("invalid_port", map[string]string{
				"env":   desktop.EnvPortKey,
				"value": safeScalarFlagValue(os.Getenv(desktop.EnvPortKey)),
			}, nil)
		}
		savedListen.Port = envPort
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
	if b.ctx.flagChanged("port") {
		probeListen.Port = int(b.ctx.flags.port)
	}
	if probeListen.Port >= 1 && probeListen.Port <= 65535 {
		if probeAddr, addrErr := clientOriginURL(probeListen); addrErr == nil {
			healthy, _, probeErr := probeHealthURL(reqCtx, probeAddr+"/healthz", 1500*time.Millisecond)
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

func (b *localOfflineBackend) Connect(_ context.Context, opts ConnectOptions) (ConnectDTO, error) {
	paths, err := b.ctx.requireApp()
	if err != nil {
		return ConnectDTO{}, err
	}
	client, err := b.ctx.proxyClientDetailed(paths)
	if err != nil {
		return ConnectDTO{}, err
	}

	origin := client.BaseURL
	originSource := client.ProxySource
	publicURL := ""
	if rawPub := strings.TrimSpace(os.Getenv("AKPROXY_PUBLIC_URL")); rawPub != "" {
		parsed, pubErr := desktop.ParsePublicURL(rawPub)
		if pubErr != nil {
			return ConnectDTO{}, usageError("invalid_public_url", map[string]string{"env": "AKPROXY_PUBLIC_URL"}, nil)
		}
		if parsed != "" {
			publicURL = parsed
			origin = parsed
			originSource = "AKPROXY_PUBLIC_URL"
		}
	}

	origin = strings.TrimRight(origin, "/")
	keyDTO := client.Key.toDTO(opts.Reveal, client.KeyRefSource, client.KeyRefSafe)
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
		return SettingsValidateDTO{}, err
	}
	return buildSettingsValidation(paths, lang), nil
}

func (b *localOfflineBackend) Doctor(reqCtx context.Context, opts DoctorOptions) (DoctorDTO, error) {
	return runLocalDoctor(reqCtx, b.ctx, opts)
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

func probeHTTPHealth(ctx context.Context, targetURL string, timeout time.Duration) (healthy bool, statusCode int, err error) {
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
	if isLoopbackURL(u) {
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
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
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
	reUnixHomePath = regexp.MustCompile(`(/(?:Users|home)/)([^/\s]+)`)
	reWinHomePath  = regexp.MustCompile(`(?i)([A-Z]:\\Users\\)([^\\\s]+)`)
	reWinHomeSlash = regexp.MustCompile(`(?i)([A-Z]:/Users/)([^/\s]+)`)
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
		if samePathPrefix(clean, home, sep) {
			rest := clean[len(home):]
			if rest == "" {
				return "~"
			}
			return "~" + rest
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
	out = reUnixHomePath.ReplaceAllString(out, "${1}<redacted>")
	out = reWinHomePath.ReplaceAllString(out, "${1}<redacted>")
	out = reWinHomeSlash.ReplaceAllString(out, "${1}<redacted>")
	return out
}

func replacePathVariant(s, needle, repl string) string {
	if runtime.GOOS != "windows" {
		return strings.ReplaceAll(s, needle, repl)
	}
	lowerS := strings.ToLower(s)
	lowerNeedle := strings.ToLower(needle)
	var b strings.Builder
	start := 0
	for {
		idx := strings.Index(lowerS[start:], lowerNeedle)
		if idx < 0 {
			b.WriteString(s[start:])
			return b.String()
		}
		b.WriteString(s[start : start+idx])
		b.WriteString(repl)
		start += idx + len(needle)
	}
}

func samePathPrefix(path, prefix, sep string) bool {
	if len(path) < len(prefix) {
		return false
	}
	head := path[:len(prefix)]
	match := head == prefix
	if runtime.GOOS == "windows" {
		match = strings.EqualFold(head, prefix)
	}
	if !match {
		return false
	}
	if len(path) == len(prefix) {
		return true
	}
	next := path[len(prefix)]
	return string(next) == sep || next == '/' || next == '\\'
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
