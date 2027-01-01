package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"akproxy/internal/control"
	"akproxy/internal/desktop"
	"akproxy/internal/i18n"
	"akproxy/internal/termsafe"
	"github.com/spf13/cobra"
	"golang.org/x/term"
)

var Version = "dev"
var BuildCommit string
var BuildMode = "cli"
var agents = []string{"claude", "codex", "opencode", "pi"}

type commandLine struct {
	ctx                                        context.Context
	out, diagnostics                           io.Writer
	in                                         *bufio.Reader
	client                                     *control.Client
	dir, server, tokenEnv, clientKey, lang     string
	json, yes, tokenStdin, insecure, connected bool
}

func tr(english bool, zh, en string) string {
	if english {
		return en
	}
	return zh
}

func (c *commandLine) english() bool {
	if c.lang != "" && c.lang != "system" {
		return c.lang == "en"
	}
	for _, name := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
		if v := os.Getenv(name); v != "" {
			return strings.HasPrefix(strings.ToLower(v), "en")
		}
	}
	return false
}

func failure(code desktop.ErrorCode) error { return desktop.NewAppError(code, string(code), "", nil) }
func usageError() error                    { return failure("CLI_USAGE") }

func ExitCode(err error) int {
	if err == nil {
		return 0
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		if code := exitErr.ExitCode(); code >= 0 {
			return code
		}
		return 130
	}
	if errors.Is(err, context.Canceled) {
		return 130
	}
	switch desktop.ClassifyError(err).Code {
	case "CLI_USAGE", "CLI_CONFIRM", "CLI_TTY", "HTTPS_REQUIRED":
		return 2
	case "CLI_INTERRUPTED":
		return 130
	}
	return 1
}

func Execute(stdout, stderr io.Writer, args []string) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	c := &commandLine{ctx: ctx, out: stdout, diagnostics: stderr, in: bufio.NewReader(os.Stdin)}
	err := c.execute(args)
	if c.client != nil {
		c.client.Close()
	}
	// The agent owns its diagnostics, even when an interrupt caused its exit.
	var exitErr *exec.ExitError
	if err == nil || errors.As(err, &exitErr) {
		return err
	}
	if ctx.Err() != nil || errors.Is(err, context.Canceled) {
		err = failure("CLI_INTERRUPTED")
	}
	var appErr *desktop.AppError
	if !errors.As(err, &appErr) && !c.connected {
		err = usageError()
	}
	e := i18n.Error(err, c.english())
	if c.json {
		_ = json.NewEncoder(stderr).Encode(e)
	} else {
		fmt.Fprintf(stderr, "%s  %s\n", termsafe.Line(string(e.Code)), termsafe.Line(e.Message))
	}
	return e
}

func (c *commandLine) execute(args []string) error {
	root := &cobra.Command{Use: desktop.AppName(), Short: "Manage a running akproxy host and launch coding agents", SilenceErrors: true, SilenceUsage: true, Version: Version}
	root.SetOut(c.out)
	root.SetErr(c.diagnostics)
	root.SetVersionTemplate("{{.Version}}\n")
	root.CompletionOptions.DisableDefaultCmd = true
	f := root.PersistentFlags()
	f.BoolVar(&c.json, "json", false, "Print structured JSON")
	f.BoolVarP(&c.yes, "yes", "y", false, "Confirm the requested operation")
	f.StringVar(&c.lang, "lang", os.Getenv("AKPROXY_LANG"), "Error language (system, en, zh-CN)")
	f.StringVar(&c.dir, "config-dir", os.Getenv("AKPROXY_CONFIG_DIR"), "Local host and terminal preferences directory")
	f.StringVar(&c.clientKey, "client-key", os.Getenv("AKPROXY_CLIENT_KEY"), "Client key index, digest or label")
	f.StringVar(&c.server, "server", os.Getenv("AKPROXY_SERVER"), "Server management URL")
	f.StringVar(&c.tokenEnv, "token-env", "AKPROXY_WEB_TOKEN", "Read management password from this variable")
	f.BoolVar(&c.tokenStdin, "token-stdin", false, "Read management password from stdin")
	f.BoolVar(&c.insecure, "allow-insecure-http", false, "Allow HTTP to a non-loopback host")
	// Cobra includes flag defaults in help and completions. Environment values
	// may contain credentials, including an invalid management URL.
	for _, name := range []string{"server", "client-key", "config-dir", "lang"} {
		f.Lookup(name).DefValue = ""
	}
	root.InitDefaultHelpFlag()
	root.InitDefaultVersionFlag()
	// Parse just the prefix so the launcher's entire tail belongs to the agent.
	root.Flags().SetInterspersed(false)
	if err := root.ParseFlags(args); err != nil {
		return usageError()
	}
	args = root.Flags().Args()
	if v, _ := root.Flags().GetBool("version"); v {
		_, err := fmt.Fprintln(c.out, Version)
		return err
	}
	root.AddCommand(c.version(), c.completion(root))
	c.management(root)
	c.accessCommands(root)
	for _, name := range agents {
		cmd := command(name+" [args...]", "Launch "+name, cobra.ArbitraryArgs, func(a []string) error { return c.launch(name, a) })
		cmd.DisableFlagParsing = true
		root.AddCommand(cmd)
	}
	if help, _ := root.Flags().GetBool("help"); help || len(args) == 0 {
		return root.Help()
	}
	root.PersistentPreRunE = func(cmd *cobra.Command, _ []string) error {
		switch cmd.Name() {
		case "version", "completion", "help", cobra.ShellCompRequestCmd:
			return nil
		}
		if !slices.Contains([]string{"", "system", "zh-CN", "en"}, c.lang) {
			return usageError()
		}
		if c.tokenStdin && f.Changed("token-env") {
			return usageError()
		}
		if c.json && slices.Contains(agents, cmd.Name()) {
			return usageError()
		}
		return c.connect()
	}
	root.SetArgs(args)
	return root.ExecuteContext(c.ctx)
}

func (c *commandLine) localDir() (string, error) {
	if c.dir != "" {
		return filepath.Abs(c.dir)
	}
	p, err := desktop.Resolve()
	return p.Root, err
}

func (c *commandLine) connect() error {
	var err error
	if c.server != "" {
		c.server = strings.TrimSpace(c.server)
		token := os.Getenv(c.tokenEnv)
		if c.tokenStdin {
			token, err = c.readLine(c.ctx)
			if err != nil {
				return err
			}
		}
		c.client, err = control.Remote(c.server, token, c.insecure)
	} else {
		root, e := c.localDir()
		if e != nil {
			return failure(desktop.ErrCodeServiceNotRunning)
		}
		c.client, err = control.Local(root)
	}
	if err != nil {
		return err
	}
	// Even terminal-only actions (agent detection and cli.json) require a host.
	ctx, cancel := context.WithTimeout(c.ctx, 5*time.Second)
	defer cancel()
	var name string
	if err = c.client.Call(ctx, "ping", nil, &name); err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return desktop.NewAppError(desktop.ErrCodeServiceNotRunning, "Host unavailable", "", map[string]string{"reason": "host"})
		}
		return err
	}
	if name == "" {
		return failure(desktop.ErrCodeServiceNotRunning)
	}
	c.connected = true
	return nil
}

func command(use, short string, args cobra.PositionalArgs, run func([]string) error) *cobra.Command {
	return &cobra.Command{Use: use, Short: short, Args: args, RunE: func(_ *cobra.Command, args []string) error { return run(args) }}
}

func (c *commandLine) version() *cobra.Command {
	return command("version", "Print build information", cobra.NoArgs, func([]string) error {
		return c.print(map[string]string{"appName": desktop.AppName(), "version": Version, "commit": BuildCommit, "mode": BuildMode, "os": runtime.GOOS, "arch": runtime.GOARCH})
	})
}

func (c *commandLine) completion(root *cobra.Command) *cobra.Command {
	return command("completion <bash|zsh|fish|powershell>", "Generate shell completions", cobra.ExactArgs(1), func(a []string) error {
		switch a[0] {
		case "bash":
			return root.GenBashCompletionV2(c.out, true)
		case "zsh":
			return root.GenZshCompletion(c.out)
		case "fish":
			return root.GenFishCompletion(c.out, true)
		case "powershell":
			return root.GenPowerShellCompletionWithDesc(c.out)
		}
		return usageError()
	})
}

func (c *commandLine) readLine(ctx context.Context) (string, error) {
	// A terminal read may block indefinitely. Let interrupts and login
	// deadlines return control to the caller so it can cancel the session.
	lines := make(chan string, 1)
	go func() {
		line, err := c.in.ReadString('\n')
		if err != nil && err != io.EOF {
			line = ""
		}
		lines <- strings.TrimSpace(line)
	}()
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case line := <-lines:
		if line == "" {
			return "", usageError()
		}
		return line, nil
	}
}

func (c *commandLine) interactive() bool {
	return !c.json && term.IsTerminal(int(os.Stdin.Fd())) && term.IsTerminal(int(os.Stderr.Fd()))
}

func (c *commandLine) confirm(action string) error {
	if c.yes {
		return nil
	}
	if !c.interactive() {
		return failure("CLI_CONFIRM")
	}
	fmt.Fprintf(c.diagnostics, "%s %s [y/N] ", termsafe.Line(action), tr(c.english(), "确认执行？", "Continue?"))
	answer, _ := c.readLine(c.ctx)
	if !strings.EqualFold(answer, "y") && !strings.EqualFold(answer, "yes") {
		return failure("CLI_CONFIRM")
	}
	return nil
}

type secretInput struct {
	env   string
	stdin bool
}

func (s *secretInput) flags(cmd *cobra.Command, prefix string) {
	cmd.Flags().StringVar(&s.env, prefix+"-env", "", "Read a secret from this variable")
	cmd.Flags().BoolVar(&s.stdin, prefix+"-stdin", false, "Read a secret from stdin")
}

func (s secretInput) read(c *commandLine) (string, error) {
	if s.stdin {
		if s.env != "" {
			return "", usageError()
		}
		return c.readLine(c.ctx)
	}
	if s.env == "" {
		return "", nil
	}
	value := strings.TrimSpace(os.Getenv(s.env))
	if value == "" {
		return "", usageError()
	}
	return value, nil
}

func (c *commandLine) print(value any) error {
	if !c.json {
		switch v := value.(type) {
		case string:
			_, err := fmt.Fprintln(c.out, termsafe.Line(v))
			return err
		case map[string]string:
			for _, key := range slices.Sorted(maps.Keys(v)) {
				if _, err := fmt.Fprintf(c.out, "%s  %s\n", termsafe.Line(key), termsafe.Line(v[key])); err != nil {
					return err
				}
			}
			return nil
		case []string:
			for _, line := range v {
				if err := c.print(line); err != nil {
					return err
				}
			}
			return nil
		default:
			return printTerminalJSON(c.out, value)
		}
	}
	return json.NewEncoder(c.out).Encode(value)
}

func printTerminalJSON(out io.Writer, value any) error {
	raw, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	// encoding/json leaves DEL and C1 controls literal. Escape each one so
	// an unterminated OSC cannot hide subsequent fields during sanitization.
	var text strings.Builder
	text.Grow(len(raw) + 1)
	for _, r := range string(raw) {
		if r >= 0x7f && r <= 0x9f {
			fmt.Fprintf(&text, `\u%04x`, r)
		} else {
			text.WriteRune(r)
		}
	}
	text.WriteByte('\n')
	_, err = io.WriteString(out, text.String())
	return err
}

// Forward domain results directly, without a parallel CLI response schema.
func (c *commandLine) request(path string, input any) error {
	var result json.RawMessage
	if err := c.client.Call(c.ctx, path, input, &result); err != nil {
		return err
	}
	return c.print(result)
}
