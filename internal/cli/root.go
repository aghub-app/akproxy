package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"akproxy/internal/desktop"
	"github.com/spf13/cobra"
)

// Version is the release injected at build time. Dev builds stay "dev".
var Version = "dev"

var fetchModels = desktop.FetchModels

// Option customizes Execute behavior (used primarily in tests).
type Option func(*execConfig)

type execConfig struct {
	hasPaths   bool
	paths      desktop.Paths
	isTerminal func() bool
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

type rootFlags struct {
	jsonOut   bool
	lang      langFlagValue
	noColor   bool
	configDir nonEmptyFlagValue
	port      portFlagValue
	clientKey nonEmptyFlagValue
	verbose   bool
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
}

func (c *cliContext) isTerminal() bool {
	if c.cfg.isTerminal != nil {
		return c.cfg.isTerminal()
	}
	info, err := os.Stdin.Stat()
	if err != nil {
		return false
	}
	return info.Mode()&os.ModeCharDevice != 0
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
		dir := strings.TrimSpace(c.flags.configDir.val)
		if dir == "" {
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
	if envDir := strings.TrimSpace(os.Getenv("AKPROXY_CONFIG_DIR")); envDir != "" {
		c.resolvedPaths = desktop.ResolveDir(envDir)
		c.customConfigDir = true
		c.pathsResolved = true
		return c.resolvedPaths, nil
	}
	resolved, err := desktop.Resolve()
	if err != nil {
		return desktop.Paths{}, wrapWithOutcome(err, OutcomeUnchanged)
	}
	c.resolvedPaths = resolved
	c.pathsResolved = true
	return c.resolvedPaths, nil
}

// configRootWithoutUserConfigDir returns a config root ONLY when already known
// or explicitly configured, guaranteeing fast-path commands never invoke
// os.UserConfigDir().
func (c *cliContext) configRootWithoutUserConfigDir(hintDir string) string {
	if c.pathsResolved {
		return c.resolvedPaths.Root
	}
	if c.flagChanged("config-dir") && c.flags.configDir.val != "" {
		return desktop.ResolveDir(c.flags.configDir.val).Root
	}
	if hintDir != "" {
		return desktop.ResolveDir(hintDir).Root
	}
	if c.cfg.hasPaths {
		return c.cfg.paths.Root
	}
	if envDir := strings.TrimSpace(os.Getenv("AKPROXY_CONFIG_DIR")); envDir != "" {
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
	root := c.configRootWithoutUserConfigDir(hintConfigDir)
	if !fastPath && root == "" {
		if p, err := c.paths(); err == nil {
			root = p.Root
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
			configDir: nonEmptyFlagValue{name: "--config-dir", kind: "path"},
			clientKey: nonEmptyFlagValue{name: "--client-key", kind: "ref"},
		},
		cfg: cfg,
	}

	// Build root once with default locale to expose FlagSets for pre-parse
	// inspection without invoking os.UserConfigDir().
	root := newRoot(ctx, LangZH)
	hints := scanPreParseHints(root, args)
	initialLang := ctx.lang(true, hints.langVal, hints.langSet, hints.configDir)
	if initialLang != LangZH {
		root = newRoot(ctx, initialLang)
	}
	ctx.root = root

	sigCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	err := executeWithRoot(sigCtx, ctx, root, args)
	if err != nil {
		if sigCtx.Err() != nil && !isExecExitError(err) {
			err = interruptedError(err)
		}
		jsonOut := ctx.flags.jsonOut || hints.jsonOut
		verbose := ctx.flags.verbose || hints.verbose
		lang := ctx.lang(false, hints.langVal, hints.langSet, hints.configDir)
		renderError(stderr, err, lang, jsonOut, verbose)
	}
	return err
}

func executeWithRoot(sigCtx context.Context, ctx *cliContext, root *cobra.Command, args []string) error {
	split := splitLauncherArgs(root, args)
	if split.missingValFlag != "" {
		return usageError("missing_flag_value", map[string]string{"flag": split.missingValFlag}, nil)
	}
	if split.unknownFlag != "" {
		return usageError("unknown_flag", map[string]string{"flag": split.unknownFlag}, nil)
	}
	if split.matched {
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
		if err := root.PersistentFlags().Parse(split.leadingFlags); err != nil {
			return flagErrorToCLI(err)
		}
		if root.PersistentFlags().Changed("json") {
			return usageError("launcher_json", map[string]string{"agent": split.launcher}, nil)
		}
		return runProvider(ctx, split.launcher, split.trailingArgs)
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

	root.SetFlagErrorFunc(func(_ *cobra.Command, err error) error {
		return flagErrorToCLI(err)
	})

	root.AddCommand(
		modelCommand(ctx, lang),
		usageCommand(ctx, lang),
		providerCommand(ctx, lang, "claude"),
		providerCommand(ctx, lang, "codex"),
		providerCommand(ctx, lang, "opencode"),
		providerCommand(ctx, lang, "pi"),
	)

	// Initialize -h/--help and -v/--version so the pre-splitter derives them
	// directly from root.Flags() as a single source of truth.
	root.InitDefaultHelpFlag()
	root.InitDefaultVersionFlag()
	root.InitDefaultHelpCmd()
	return root
}

func providerCommand(ctx *cliContext, lang Lang, name string) *cobra.Command {
	return &cobra.Command{
		Use:                name + tr(lang, " [参数...]", " [args...]"),
		Short:              tr(lang, "用本机代理启动 "+name, "Launch "+name+" through the local proxy"),
		DisableFlagParsing: true,
		RunE: func(_ *cobra.Command, args []string) error {
			return runProvider(ctx, name, args)
		},
	}
}

func runProvider(ctx *cliContext, name string, args []string) error {
	paths, err := ctx.requireApp()
	if err != nil {
		return err
	}
	base, key, err := ctx.proxyClient(paths)
	if err != nil {
		return err
	}
	models, err := fetchModels(base, key)
	if err != nil {
		return wrapWithOutcome(err, OutcomeUnchanged)
	}
	if len(models) == 0 {
		return newCLIError(ErrCodeCLINoModels, OutcomeUnchanged, 1, "", nil, nil)
	}
	saved, err := ReadModelID(filepath.Join(paths.Root, "cli.json"))
	if err != nil && !errors.Is(err, errNoModel) {
		return wrapWithOutcome(err, OutcomeUnchanged)
	}
	model := defaultModelFor(name, saved, models)
	launch, err := BuildLaunch(name, base, key, model, models, args)
	if err != nil {
		return wrapWithOutcome(err, OutcomeUnchanged)
	}
	return start(launch)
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
		return fmt.Errorf("port must be 1-65535, got %q", raw)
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
		return fmt.Errorf("unsupported language %q", raw)
	}
	l.val = norm
	return nil
}

func (l *langFlagValue) Type() string { return "lang" }

type nonEmptyFlagValue struct {
	name string
	kind string
	val  string
}

func (f *nonEmptyFlagValue) String() string { return f.val }

func (f *nonEmptyFlagValue) Set(raw string) error {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return fmt.Errorf("%s cannot be empty", f.name)
	}
	f.val = trimmed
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
	reInvalidArgFlag   = regexp.MustCompile(`invalid argument "([^"]*)" for "([^"]+)" flag`)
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
		return usageError("unknown_flag", map[string]string{"flag": m[1]}, err)
	}
	if m := reUnknownShortFlag.FindStringSubmatch(msg); len(m) == 2 {
		return usageError("unknown_flag", map[string]string{"flag": "-" + m[1]}, err)
	}
	if m := reMissingLongArg.FindStringSubmatch(msg); len(m) == 2 {
		return usageError("missing_flag_value", map[string]string{"flag": m[1]}, err)
	}
	if m := reMissingShortArg.FindStringSubmatch(msg); len(m) == 2 {
		return usageError("missing_flag_value", map[string]string{"flag": "-" + m[1]}, err)
	}
	if m := reInvalidArgFlag.FindStringSubmatch(msg); len(m) == 3 {
		val, flag := m[1], m[2]
		switch {
		case strings.Contains(flag, "--port"):
			return usageError("invalid_port", map[string]string{"value": val}, err)
		case strings.Contains(flag, "--lang"):
			return usageError("invalid_lang", map[string]string{"value": val}, err)
		case strings.Contains(flag, "--config-dir") && strings.TrimSpace(val) == "":
			return usageError("empty_flag", map[string]string{"flag": "--config-dir"}, err)
		case strings.Contains(flag, "--client-key") && strings.TrimSpace(val) == "":
			return usageError("empty_flag", map[string]string{"flag": "--client-key"}, err)
		default:
			return usageError("", map[string]string{"flag": flag, "value": val}, err)
		}
	}
	return usageError("", nil, err)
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
