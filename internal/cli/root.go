package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"akproxy/internal/control"
	"akproxy/internal/desktop"
	"github.com/spf13/cobra"
)

// Version is the release injected at build time. Dev builds stay "dev".
var Version = "dev"

// BuildCommit is the git revision injected at build time (empty when unset).
var BuildCommit = ""

// BuildMode identifies the binary entrypoint ("cli" or "server").
var BuildMode = "cli"

// fetchModels may be set by tests to override live HTTP /v1/models fetching.
var fetchModels func(address, apiKey string) ([]string, error)

// resolveUserPaths may be overridden in tests to prove fast-path commands
// never invoke desktop.Resolve() / os.UserConfigDir().
var resolveUserPaths = desktop.Resolve

// Option customizes Execute behavior (used primarily in tests).
type Option func(*execConfig)

type execConfig struct {
	hasPaths   bool
	paths      desktop.Paths
	isTerminal func() bool
	ctx        context.Context
	stdin      io.Reader
}

// WithPaths injects explicit desktop.Paths instead of calling desktop.Resolve().
// An explicit --config-dir flag still takes precedence over WithPaths.
func WithPaths(paths desktop.Paths) Option {
	return func(cfg *execConfig) {
		cfg.hasPaths = true
		cfg.paths = paths
	}
}

// WithIsTerminal overrides TTY detection for interactive commands such as `model`.
func WithIsTerminal(fn func() bool) Option {
	return func(cfg *execConfig) {
		cfg.isTerminal = fn
	}
}

// WithContext sets the parent context for cancellation/interrupt testing.
func WithContext(ctx context.Context) Option {
	return func(cfg *execConfig) {
		cfg.ctx = ctx
	}
}

// WithStdin overrides the input stream used by interactive confirmation prompts.
func WithStdin(r io.Reader) Option {
	return func(cfg *execConfig) {
		cfg.stdin = r
	}
}

type rootFlags struct {
	jsonOut   bool
	lang      langFlagValue
	noColor   bool
	configDir nonEmptyFlagValue
	port      portFlagValue
	clientKey nonEmptyFlagValue
	verbose   bool
	yes       bool
}

type cliContext struct {
	stdout          io.Writer
	stderr          io.Writer
	root            *cobra.Command
	flags           *rootFlags
	cfg             execConfig
	resolvedPaths   desktop.Paths
	pathsResolved   bool
	customConfigDir bool
	fastPath        bool
	flagsParsed     bool
	activeBackend   Backend
	probedLive      bool
	ipcBackend      *localIPCBackend
	stdinBuf        *bufio.Reader
}

func (c *cliContext) stdinReader() io.Reader {
	if c.cfg.stdin != nil {
		return c.cfg.stdin
	}
	return os.Stdin
}

func (c *cliContext) stdinBufReader() *bufio.Reader {
	if c.stdinBuf == nil {
		r := c.stdinReader()
		if r == nil {
			r = strings.NewReader("")
		}
		c.stdinBuf = bufio.NewReader(r)
	}
	return c.stdinBuf
}

func (c *cliContext) close() {
	if c.ipcBackend != nil {
		c.ipcBackend.Close()
		c.ipcBackend = nil
	}
}

func (c *cliContext) backend() Backend {
	if c.activeBackend == nil {
		c.activeBackend = newLocalOfflineBackend(c)
	}
	return c.activeBackend
}

func (c *cliContext) resolveBackend(reqCtx context.Context, probeLive bool) (Backend, error) {
	if !probeLive {
		return newLocalOfflineBackend(c), nil
	}
	if c.probedLive && c.activeBackend != nil {
		return c.activeBackend, nil
	}
	paths, err := c.paths()
	if err != nil {
		// Let the backend method translate path resolution errors consistently.
		return newLocalOfflineBackend(c), nil
	}
	client, liveStatus, probeErr := probeLiveControl(reqCtx, paths)
	if probeErr != nil {
		if client != nil {
			client.CloseIdleConnections()
		}
		if errors.Is(probeErr, control.ErrStaleDaemon) {
			return nil, newCLIError(ErrCodeCLIStaleDaemon, OutcomeUnchanged, 1, "", nil, probeErr)
		}
		if (reqCtx != nil && reqCtx.Err() != nil) || isInterruptError(probeErr) {
			return nil, interruptedError(probeErr)
		}
		c.probedLive = true
		c.activeBackend = newLocalOfflineBackend(c)
		return c.activeBackend, nil
	}
	ipc := newLocalIPCBackend(c, client, liveStatus)
	c.probedLive = true
	c.ipcBackend = ipc
	c.activeBackend = ipc
	return ipc, nil
}

func (c *cliContext) isTerminal() bool {
	if c.cfg.isTerminal != nil {
		return c.cfg.isTerminal()
	}
	return isTerminalFile(os.Stdin)
}

func (c *cliContext) noColor() bool {
	if c.flags != nil && c.flags.noColor {
		return true
	}
	if strings.TrimSpace(os.Getenv("NO_COLOR")) != "" {
		return true
	}
	if strings.EqualFold(strings.TrimSpace(os.Getenv("TERM")), "dumb") {
		return true
	}
	return !c.isTerminal()
}

func (c *cliContext) flagChanged(name string) bool {
	if c.root == nil {
		return false
	}
	return c.root.PersistentFlags().Changed(name)
}

func (c *cliContext) paths() (desktop.Paths, error) {
	if c.pathsResolved {
		return c.resolvedPaths, nil
	}
	if c.flagChanged("config-dir") {
		dir := c.flags.configDir.val
		if strings.TrimSpace(dir) == "" {
			return desktop.Paths{}, usageError("empty_flag", map[string]string{"flag": "--config-dir"}, nil)
		}
		c.resolvedPaths = desktop.ResolveDir(dir)
		c.customConfigDir = true
		c.pathsResolved = true
		return c.resolvedPaths, nil
	}
	if c.cfg.hasPaths {
		c.resolvedPaths = c.cfg.paths
		c.pathsResolved = true
		return c.resolvedPaths, nil
	}
	if envDir := os.Getenv("AKPROXY_CONFIG_DIR"); strings.TrimSpace(envDir) != "" {
		c.resolvedPaths = desktop.ResolveDir(envDir)
		c.customConfigDir = true
		c.pathsResolved = true
		return c.resolvedPaths, nil
	}
	resolved, err := resolveUserPaths()
	if err != nil {
		return desktop.Paths{}, wrapWithOutcome(err, OutcomeUnchanged)
	}
	c.resolvedPaths = resolved
	c.pathsResolved = true
	return c.resolvedPaths, nil
}

// configRootWithoutUserConfigDir returns a config root ONLY when already known
// or explicitly configured, without calling os.UserConfigDir().
func (c *cliContext) configRootWithoutUserConfigDir(hintDir string) string {
	if c.pathsResolved {
		return c.resolvedPaths.Root
	}
	if c.flagChanged("config-dir") && strings.TrimSpace(c.flags.configDir.val) != "" {
		return desktop.ResolveDir(c.flags.configDir.val).Root
	}
	if strings.TrimSpace(hintDir) != "" {
		return desktop.ResolveDir(hintDir).Root
	}
	if c.cfg.hasPaths {
		return c.cfg.paths.Root
	}
	if envDir := os.Getenv("AKPROXY_CONFIG_DIR"); strings.TrimSpace(envDir) != "" {
		return desktop.ResolveDir(envDir).Root
	}
	return ""
}

func (c *cliContext) lang(fastPath bool, hintLang string, hintLangSet bool, hintConfigDir string) Lang {
	flagVal := ""
	flagSet := false
	if c.flags != nil && c.flagChanged("lang") {
		flagVal = c.flags.lang.val
		flagSet = true
	} else if hintLangSet {
		flagVal = hintLang
		flagSet = true
	}
	root := ""
	if !fastPath {
		root = c.configRootWithoutUserConfigDir(hintConfigDir)
		if root == "" {
			if p, err := c.paths(); err == nil {
				root = p.Root
			}
		}
	}
	return resolveLang(flagVal, flagSet, root)
}

func (c *cliContext) requireApp() (desktop.Paths, error) {
	paths, err := c.paths()
	if err != nil {
		return desktop.Paths{}, err
	}
	if _, err := os.Stat(paths.Config); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			params := map[string]string{}
			if c.customConfigDir {
				params["custom"] = "true"
				params["dir"] = paths.Root
			}
			return desktop.Paths{}, newCLIError(ErrCodeConfigNotInitialized, OutcomeUnchanged, 2, "", params, nil)
		}
		return desktop.Paths{}, wrapWithOutcome(
			desktop.WrapAppError(desktop.ErrCodeConfigRead, "", "", nil, err),
			OutcomeUnchanged,
		)
	}
	return paths, nil
}

func (c *cliContext) proxyClient(paths desktop.Paths) (string, string, error) {
	return resolveProxyClient(
		paths,
		int(c.flags.port),
		c.flagChanged("port"),
		c.flags.clientKey.val,
		c.flagChanged("client-key"),
	)
}

func (c *cliContext) proxyClientDetailed(paths desktop.Paths) (resolvedProxyClient, error) {
	return resolveProxyClientDetailed(
		paths,
		int(c.flags.port),
		c.flagChanged("port"),
		c.flags.clientKey.val,
		c.flagChanged("client-key"),
	)
}

func (c *cliContext) proxyClientDetailedWithLive(paths desktop.Paths, live *control.StatusPayload) (resolvedProxyClient, error) {
	return resolveProxyClientWithLive(
		paths,
		live,
		int(c.flags.port),
		c.flagChanged("port"),
		c.flags.clientKey.val,
		c.flagChanged("client-key"),
	)
}

func (c *cliContext) proxyClientWithLive(reqCtx context.Context, paths desktop.Paths) (string, string, error) {
	var live *control.StatusPayload
	if !c.flagChanged("port") {
		if _, envSet, _ := desktop.EnvPort(); !envSet {
			b, err := c.resolveBackend(reqCtx, true)
			if err != nil {
				return "", "", err
			}
			if ipc, ok := b.(*localIPCBackend); ok {
				live = ipc.status
			}
		}
	}
	resolved, err := c.proxyClientDetailedWithLive(paths, live)
	if err != nil {
		return "", "", err
	}
	return resolved.BaseURL, resolved.Key.Key, nil
}

func effectiveVersion() string {
	if v := strings.TrimSpace(Version); v != "" {
		return v
	}
	return "dev"
}

// Execute parses args with Cobra and runs the selected command, strictly
// separating command output (stdout) from errors and prompts (stderr).
func Execute(stdout, stderr io.Writer, args []string, opts ...Option) error {
	if stdout == nil {
		stdout = io.Discard
	}
	if stderr == nil {
		stderr = io.Discard
	}
	var cfg execConfig
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	ctx := &cliContext{
		stdout: stdout,
		stderr: stderr,
		flags: &rootFlags{
			configDir: nonEmptyFlagValue{name: "--config-dir", kind: "path", preserveSpace: true},
			clientKey: nonEmptyFlagValue{name: "--client-key", kind: "ref"},
		},
		cfg: cfg,
	}

	// Build root once with default locale to expose FlagSets for pre-parse
	// inspection without invoking os.UserConfigDir() or reading app.json.
	root := newRoot(ctx, LangZH)
	hints := scanPreParseHints(root, args)
	initialLang := ctx.lang(true, hints.langVal, hints.langSet, hints.configDir)
	if initialLang != LangZH {
		root = newRoot(ctx, initialLang)
	}
	ctx.root = root

	defer ctx.close()

	baseCtx := cfg.ctx
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	sigCtx, stop := signal.NotifyContext(baseCtx, os.Interrupt, syscall.SIGTERM)
	defer stop()

	err := executeWithRoot(sigCtx, ctx, root, args)
	if err != nil {
		if sigCtx.Err() != nil && !isExecExitError(err) {
			_, isSilent := err.(silentExitError)
			var ce *CLIError
			if !isSilent && !(errors.As(err, &ce) && ce != nil && ce.Outcome != "" && ce.Outcome != OutcomeUnchanged) {
				err = interruptedError(err)
			}
		}
		jsonOut := ctx.flags.jsonOut
		verbose := ctx.flags.verbose
		if !ctx.flagsParsed && !root.PersistentFlags().Parsed() {
			jsonOut = jsonOut || hints.jsonOut
			verbose = verbose || hints.verbose
		}
		lang := ctx.lang(ctx.fastPath, hints.langVal, hints.langSet, hints.configDir)
		renderError(stderr, err, lang, jsonOut, verbose)
	}
	return err
}

func executeWithRoot(sigCtx context.Context, ctx *cliContext, root *cobra.Command, args []string) error {
	if isFastPathInvocation(root, args) {
		ctx.fastPath = true
	}
	split := splitLauncherArgs(root, args)
	if split.invalidFlag != "" {
		return usageError("", map[string]string{
			"flag":  split.invalidFlag,
			"value": safeScalarFlagValue(split.invalidVal),
		}, nil)
	}
	if split.missingValFlag != "" {
		return usageError("missing_flag_value", map[string]string{"flag": split.missingValFlag}, nil)
	}
	if split.unknownFlag != "" {
		return usageError("unknown_flag", map[string]string{"flag": split.unknownFlag}, nil)
	}
	if split.hasFirstPos && (split.firstPos == "" || split.firstPos == "-") {
		return usageError("unknown_command", map[string]string{"command": split.firstPos}, nil)
	}
	if split.matched {
		if err := root.PersistentFlags().Parse(split.leadingFlags); err != nil {
			return flagErrorToCLI(err)
		}
		if root.PersistentFlags().Changed("json") {
			return usageError("launcher_json", map[string]string{"agent": split.launcher}, nil)
		}
		if root.PersistentFlags().Changed("yes") {
			return usageError("launcher_yes", map[string]string{"agent": split.launcher}, nil)
		}
		if split.sawHelp {
			if sub, _, findErr := root.Find([]string{split.launcher}); findErr == nil && sub != nil {
				return sub.Help()
			}
			return root.Help()
		}
		if split.sawVersion {
			_, err := fmt.Fprintf(ctx.stdout, "%s\n", effectiveVersion())
			return err
		}
		return runProvider(sigCtx, ctx, split.launcher, split.trailingArgs)
	}

	if badTestFlag := findUnconsumedTestFlag(root, args); badTestFlag != "" {
		return usageError("unknown_flag", map[string]string{"flag": badTestFlag}, nil)
	}

	root.SetArgs(args)
	err := root.ExecuteContext(sigCtx)
	if err == nil {
		return nil
	}
	return translateCobraError(err)
}

func newRoot(ctx *cliContext, lang Lang) *cobra.Command {
	appName := desktop.AppName()
	root := &cobra.Command{
		Use:                        appName,
		Short:                      tr(lang, "把本机代理接到终端", "Connect your local proxy to the terminal"),
		SilenceUsage:               true,
		SilenceErrors:              true,
		SuggestionsMinimumDistance: 2,
		Version:                    effectiveVersion(),
		CompletionOptions:          cobra.CompletionOptions{DisableDefaultCmd: true},
		PersistentPreRun: func(*cobra.Command, []string) {
			ctx.flagsParsed = true
		},
	}
	root.SetOut(ctx.stdout)
	root.SetErr(ctx.stderr)
	root.SetVersionTemplate("{{.Version}}\n")

	pf := root.PersistentFlags()
	pf.BoolVar(&ctx.flags.jsonOut, "json", false, tr(lang, "以结构化 JSON 格式输出", "Output structured JSON"))
	pf.Var(&ctx.flags.lang, "lang", tr(lang, "输出语言 (zh-CN|en|system)", "Output language (zh-CN|en|system)"))
	pf.BoolVar(&ctx.flags.noColor, "no-color", false, tr(lang, "禁用终端着色", "Disable ANSI color output"))
	pf.Var(&ctx.flags.configDir, "config-dir", tr(lang, "覆盖应用配置目录", "Override configuration directory"))
	pf.Var(&ctx.flags.port, "port", tr(lang, "覆盖本机代理端口 (1-65535)", "Override local proxy port (1-65535)"))
	pf.Var(&ctx.flags.clientKey, "client-key", tr(lang, "选择客户端密钥 (序号 / sha256 前缀 / 唯一标签)", "Select client key (index / sha256 prefix / unique label)"))
	pf.BoolVar(&ctx.flags.verbose, "verbose", false, tr(lang, "人类错误输出展示脱敏诊断详情", "Show sanitized diagnostic detail on human errors"))
	pf.BoolVarP(&ctx.flags.yes, "yes", "y", false, tr(lang, "跳过交互确认提示（用于非交互环境）", "Skip interactive confirmation prompts"))

	root.SetFlagErrorFunc(func(_ *cobra.Command, err error) error {
		return flagErrorToCLI(err)
	})

	root.AddCommand(
		initCommand(ctx, lang),
		serveCommand(ctx, lang),
		startCommand(ctx, lang),
		stopCommand(ctx, lang),
		restartCommand(ctx, lang),
		portFixCommand(ctx, lang),
		logCommand(ctx, lang),
		logsCommand(ctx, lang),
		modelCommand(ctx, lang),
		modelsCommand(ctx, lang),
		agentCommand(ctx, lang),
		agentsCommand(ctx, lang),
		statusCommand(ctx, lang),
		usageCommand(ctx, lang),
		doctorCommand(ctx, lang),
		healthcheckCommand(ctx, lang),
		connectCommand(ctx, lang),
		envCommand(ctx, lang),
		settingCommand(ctx, lang),
		keyCommand(ctx, lang),
		keysCommand(ctx, lang),
		sourceCommand(ctx, lang),
		sourcesCommand(ctx, lang),
		loginCommand(ctx, lang),
		accountCommand(ctx, lang),
		accountsCommand(ctx, lang),
		versionCommand(ctx, lang),
		completionCommand(ctx, lang),
		providerCommand(lang, "claude"),
		providerCommand(lang, "codex"),
		providerCommand(lang, "opencode"),
		providerCommand(lang, "pi"),
	)

	// Initialize -h/--help and -v/--version so the pre-splitter derives them
	// directly from root.Flags() as a single source of truth.
	root.InitDefaultHelpFlag()
	root.InitDefaultVersionFlag()
	root.InitDefaultHelpCmd()
	var defaultHelpValidArgs cobra.CompletionFunc
	for _, sub := range root.Commands() {
		if sub.Name() == "help" {
			defaultHelpValidArgs = sub.ValidArgsFunction
			root.RemoveCommand(sub)
			break
		}
	}
	root.SetHelpCommand(helpCommand(root, lang, defaultHelpValidArgs))
	return root
}

func helpCommand(root *cobra.Command, lang Lang, validArgsFn cobra.CompletionFunc) *cobra.Command {
	return &cobra.Command{
		Use:               tr(lang, "help [命令]", "help [command]"),
		Short:             tr(lang, "查看任意命令的帮助信息", "Help about any command"),
		ValidArgsFunction: validArgsFn,
		RunE: func(_ *cobra.Command, args []string) error {
			if len(args) == 0 {
				return root.Help()
			}
			cmd, extra, err := root.Find(args)
			if err != nil || cmd == nil || len(extra) > 0 {
				topic := strings.Join(args, " ")
				if len(extra) > 0 {
					topic = extra[0]
				}
				return usageError("unknown_command", map[string]string{"command": topic}, err)
			}
			if !cmd.DisableFlagParsing {
				cmd.InitDefaultHelpFlag()
			}
			return cmd.Help()
		},
	}
}

func providerCommand(lang Lang, name string) *cobra.Command {
	return &cobra.Command{
		Use:                name + tr(lang, " [参数...]", " [args...]"),
		Short:              tr(lang, "用本机代理启动 "+name, "Launch "+name+" through the local proxy"),
		DisableFlagParsing: true,
		// Launchers are always dispatched via splitLauncherArgs -> runProvider.
		// Refusing direct Cobra invocation prevents Cobra's stripFlags from
		// bypassing leading-flag validation.
		RunE: func(_ *cobra.Command, _ []string) error {
			return usageError("unknown_command", map[string]string{"command": name}, nil)
		},
	}
}

func runProvider(reqCtx context.Context, ctx *cliContext, name string, args []string) error {
	if reqCtx == nil {
		reqCtx = context.Background()
	}
	if reqCtx.Err() != nil {
		return interruptedError(reqCtx.Err())
	}
	paths, err := ctx.requireApp()
	if err != nil {
		return err
	}
	base, key, err := ctx.proxyClientWithLive(reqCtx, paths)
	if err != nil {
		return err
	}
	models, err := fetchModelsWithContext(reqCtx, base, key)
	if err != nil {
		return wrapWithOutcome(err, OutcomeUnchanged)
	}
	if reqCtx.Err() != nil {
		return interruptedError(reqCtx.Err())
	}
	if len(models) == 0 {
		return newCLIError(ErrCodeCLINoModels, OutcomeUnchanged, 1, "", nil, nil)
	}
	saved, err := ReadModelID(filepath.Join(paths.Root, "cli.json"))
	if err != nil && !errors.Is(err, errNoModel) {
		return wrapWithOutcome(err, OutcomeUnchanged)
	}
	model := defaultModelFor(name, saved, models)
	if reqCtx.Err() != nil {
		return interruptedError(reqCtx.Err())
	}
	launch, err := BuildLaunch(name, base, key, model, models, args)
	if err != nil {
		return wrapWithOutcome(err, OutcomeUnchanged)
	}
	if reqCtx.Err() != nil {
		if launch.Dir != "" {
			_ = os.RemoveAll(launch.Dir)
		}
		return interruptedError(reqCtx.Err())
	}
	return startWithContext(reqCtx, launch)
}

func fetchModelsWithContext(ctx context.Context, address, apiKey string) ([]string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if ctx.Err() != nil {
		return nil, interruptedError(ctx.Err())
	}
	if fetchModels != nil {
		type res struct {
			models []string
			err    error
		}
		ch := make(chan res, 1)
		go func() {
			m, err := fetchModels(address, apiKey)
			ch <- res{models: m, err: err}
		}()
		select {
		case <-ctx.Done():
			return nil, interruptedError(ctx.Err())
		case r := <-ch:
			if ctx.Err() != nil {
				return nil, interruptedError(ctx.Err())
			}
			return r.models, r.err
		}
	}
	return fetchModelsHTTP(ctx, address, apiKey)
}

func fetchModelsHTTP(ctx context.Context, address, apiKey string) ([]string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address+"/v1/models", nil)
	if err != nil {
		return nil, desktop.NewAppError(desktop.ErrCodeInvalidListenHost, "", desktop.FixOpenSettingsService, nil)
	}
	req.Header.Set("Authorization", "Bearer "+apiKey)
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	defer transport.CloseIdleConnections()
	client := &http.Client{
		Timeout:   5 * time.Second,
		Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	response, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil || errors.Is(err, context.Canceled) {
			return nil, interruptedError(err)
		}
		return nil, desktop.WrapAppError(desktop.ErrCodeModelsReadFailed, "", "", map[string]string{"reason": "connect"}, err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		status := strconv.Itoa(response.StatusCode)
		if response.StatusCode == http.StatusUnauthorized || response.StatusCode == http.StatusForbidden {
			return nil, desktop.NewAppError(desktop.ErrCodeAuthInvalid, "", "", map[string]string{"status": status})
		}
		return nil, desktop.NewAppError(desktop.ErrCodeModelsReadFailed, "", "", map[string]string{"status": status})
	}
	const maxBody = 4 << 20
	body, err := io.ReadAll(io.LimitReader(response.Body, maxBody+1))
	if err != nil {
		if ctx.Err() != nil || errors.Is(err, context.Canceled) {
			return nil, interruptedError(err)
		}
		return nil, desktop.NewAppError(desktop.ErrCodeModelsReadFailed, "", "", map[string]string{"reason": "size"})
	}
	if len(body) > maxBody {
		return nil, desktop.NewAppError(desktop.ErrCodeModelsReadFailed, "", "", map[string]string{"reason": "size"})
	}
	var payload struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &payload); err != nil || payload.Data == nil {
		return nil, desktop.NewAppError(desktop.ErrCodeModelsReadFailed, "", "", map[string]string{"reason": "format"})
	}
	models := make([]string, 0, len(payload.Data))
	for _, model := range payload.Data {
		if strings.TrimSpace(model.ID) != "" {
			models = append(models, model.ID)
		}
	}
	slices.Sort(models)
	return slices.Compact(models), nil
}

// --- Custom flag values (satisfy pflag.Value implicitly without importing pflag) ---

type portFlagValue int

func (p *portFlagValue) String() string {
	if p == nil || *p == 0 {
		return ""
	}
	return strconv.Itoa(int(*p))
}

func (p *portFlagValue) Set(raw string) error {
	trimmed := strings.TrimSpace(raw)
	n, err := strconv.Atoi(trimmed)
	if err != nil || n < 1 || n > 65535 {
		return errors.New("port must be 1-65535")
	}
	*p = portFlagValue(n)
	return nil
}

func (p *portFlagValue) Type() string { return "port" }

type langFlagValue struct {
	val string
}

func (l *langFlagValue) String() string { return l.val }

func (l *langFlagValue) Set(raw string) error {
	norm, ok := normalizeLangChoice(raw)
	if !ok {
		return errors.New("unsupported language")
	}
	l.val = norm
	return nil
}

func (l *langFlagValue) Type() string { return "lang" }

type nonEmptyFlagValue struct {
	name          string
	kind          string
	preserveSpace bool
	val           string
}

func (f *nonEmptyFlagValue) String() string { return f.val }

func (f *nonEmptyFlagValue) Set(raw string) error {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return errors.New("flag value cannot be empty")
	}
	if f.preserveSpace {
		f.val = raw
	} else {
		f.val = trimmed
	}
	return nil
}

func (f *nonEmptyFlagValue) Type() string {
	if f.kind != "" {
		return f.kind
	}
	return "string"
}

// --- Cobra / pflag error translation ---

var (
	reUnknownLongFlag  = regexp.MustCompile(`unknown flag:\s*(\S+)`)
	reUnknownShortFlag = regexp.MustCompile(`unknown shorthand flag:\s*'([^']+)'`)
	reMissingLongArg   = regexp.MustCompile(`flag needs an argument:\s*(--\S+)`)
	reMissingShortArg  = regexp.MustCompile(`flag needs an argument:\s*'([^']+)'`)
	reInvalidArgFlag   = regexp.MustCompile(`invalid argument "((?:\\.|[^"\\])*)" for "([^"]+)" flag`)
	reUnknownCommand   = regexp.MustCompile(`unknown command "([^"]+)"`)
)

func flagErrorToCLI(err error) *CLIError {
	if err == nil {
		return nil
	}
	var ce *CLIError
	if errors.As(err, &ce) && ce != nil {
		return ce
	}
	msg := err.Error()
	if m := reUnknownLongFlag.FindStringSubmatch(msg); len(m) == 2 {
		return usageError("unknown_flag", map[string]string{"flag": m[1]}, nil)
	}
	if m := reUnknownShortFlag.FindStringSubmatch(msg); len(m) == 2 {
		return usageError("unknown_flag", map[string]string{"flag": "-" + m[1]}, nil)
	}
	if m := reMissingLongArg.FindStringSubmatch(msg); len(m) == 2 {
		return usageError("missing_flag_value", map[string]string{"flag": m[1]}, nil)
	}
	if m := reMissingShortArg.FindStringSubmatch(msg); len(m) == 2 {
		return usageError("missing_flag_value", map[string]string{"flag": "-" + m[1]}, nil)
	}
	if m := reInvalidArgFlag.FindStringSubmatch(msg); len(m) == 3 {
		rawVal, flag := m[1], m[2]
		if unq, err := strconv.Unquote(`"` + rawVal + `"`); err == nil {
			rawVal = unq
		}
		val := safeScalarFlagValue(rawVal)
		switch {
		case strings.Contains(flag, "--port"):
			return usageError("invalid_port", map[string]string{"value": val}, nil)
		case strings.Contains(flag, "--lang"):
			return usageError("invalid_lang", map[string]string{"value": val}, nil)
		case strings.Contains(flag, "--lines"):
			return usageError("invalid_lines", map[string]string{"value": val, "max": strconv.Itoa(desktop.MaxLogTailLines)}, nil)
		case strings.Contains(flag, "--config-dir") && strings.TrimSpace(rawVal) == "":
			return usageError("empty_flag", map[string]string{"flag": "--config-dir"}, nil)
		case strings.Contains(flag, "--client-key") && strings.TrimSpace(rawVal) == "":
			return usageError("empty_flag", map[string]string{"flag": "--client-key"}, nil)
		default:
			return usageError("", map[string]string{"flag": flag, "value": val}, nil)
		}
	}
	return usageError("", nil, nil)
}

func translateCobraError(err error) error {
	if err == nil {
		return nil
	}
	var ce *CLIError
	if errors.As(err, &ce) && ce != nil {
		return ce
	}
	var app *desktop.AppError
	if errors.As(err, &app) && app != nil {
		return err
	}
	if isExecExitError(err) || isInterruptError(err) {
		return err
	}
	msg := err.Error()
	if m := reUnknownCommand.FindStringSubmatch(msg); len(m) == 2 {
		params := map[string]string{"command": m[1]}
		if idx := strings.Index(msg, "Did you mean this?"); idx >= 0 {
			for line := range strings.SplitSeq(msg[idx:], "\n") {
				trimmed := strings.TrimSpace(line)
				if trimmed != "" && trimmed != "Did you mean this?" {
					params["suggestion"] = trimmed
					break
				}
			}
		}
		return usageError("unknown_command", params, err)
	}
	if strings.Contains(msg, "unknown flag") || strings.Contains(msg, "unknown shorthand flag") || strings.Contains(msg, "flag needs an argument") {
		return flagErrorToCLI(err)
	}
	return err
}

func isExecExitError(err error) bool {
	var exitErr *exec.ExitError
	return errors.As(err, &exitErr)
}

// --- Positional arg validators returning structured CLI_USAGE_ERROR ---

func noArgs(_ *cobra.Command, args []string) error {
	if len(args) > 0 {
		return usageError("unexpected_args", map[string]string{"got": strings.Join(args, " ")}, nil)
	}
	return nil
}

func exactArg(what string) cobra.PositionalArgs {
	return func(_ *cobra.Command, args []string) error {
		if len(args) == 0 {
			return usageError("missing_arg", map[string]string{"what": what}, nil)
		}
		if len(args) > 1 {
			return usageError("unexpected_args", map[string]string{"got": strings.Join(args[1:], " ")}, nil)
		}
		return notFlag(args[0], what)
	}
}

func maxOneArg(what string) cobra.PositionalArgs {
	return func(_ *cobra.Command, args []string) error {
		if len(args) > 1 {
			return usageError("unexpected_args", map[string]string{"got": strings.Join(args[1:], " ")}, nil)
		}
		if len(args) == 1 {
			return notFlag(args[0], what)
		}
		return nil
	}
}
