package cli

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"strings"

	"akproxy/internal/desktop"
	"akproxy/internal/termsafe"
	"golang.org/x/term"
)

// readPasswordTTYHook allows tests to intercept hidden TTY password input without
// requiring a real OS console handle.
var readPasswordTTYHook func(fd int) ([]byte, error)

// requireConfirmation enforces the global -y/--yes safety gate for destructive
// or service-stopping operations.
//   - When -y/--yes is set, it returns nil immediately.
//   - In --json or non-TTY mode without --yes, it fails fast with CLI_CONFIRM_REQUIRED
//     (exit 2, outcome: unchanged) without prompting.
//   - In interactive TTY mode, it prints summary + [y/N] prompt strictly to stderr
//     and requires an explicit "y" or "yes" answer; anything else returns CLI_INTERRUPTED.
func requireConfirmation(reqCtx context.Context, ctx *cliContext, lang Lang, action, summary string) error {
	if ctx.flags != nil && ctx.flags.yes {
		return nil
	}
	if err := requireInteractiveOrYes(ctx, action); err != nil {
		return err
	}
	if reqCtx != nil && reqCtx.Err() != nil {
		return interruptedError(reqCtx.Err())
	}

	if s := strings.TrimSpace(summary); s != "" {
		_, _ = fmt.Fprintln(ctx.stderr, termsafe.Line(s))
	}
	prompt := tr(lang, "确认继续吗？[y/N]: ", "Continue? [y/N]: ")
	_, _ = fmt.Fprint(ctx.stderr, prompt)

	line, err := readLineContext(reqCtx, ctx.stdinReader(), ctx.stdinBufReader())
	if err != nil {
		if reqCtx != nil && reqCtx.Err() != nil {
			return interruptedError(reqCtx.Err())
		}
		if err == io.EOF && strings.TrimSpace(line) == "" {
			return interruptedError(nil)
		}
		if err != io.EOF {
			return wrapWithOutcome(err, OutcomeUnchanged)
		}
	}

	ans := strings.ToLower(strings.TrimSpace(line))
	if ans == "y" || ans == "yes" {
		return nil
	}
	return interruptedError(nil)
}

// requireInteractiveOrYes fails fast with CLI_CONFIRM_REQUIRED (exit 2, unchanged)
// when --yes is not provided and either --json or a non-TTY stdin is active.
func requireInteractiveOrYes(ctx *cliContext, action string) error {
	if ctx.flags != nil && ctx.flags.yes {
		return nil
	}
	if (ctx.flags != nil && ctx.flags.jsonOut) || !ctx.isTerminal() {
		params := map[string]string{}
		if action != "" {
			params["action"] = action
		}
		return newCLIError(ErrCodeCLIConfirmRequired, OutcomeUnchanged, 2, "", params, nil)
	}
	return nil
}

type secretInputOptions struct {
	StdinFlag  string // e.g. "--api-key-stdin" or "--value-stdin"
	EnvFlag    string // e.g. "--api-key-env" or "--value-env"
	FromStdin  bool
	EnvVarName string
	EnvFlagSet bool
	Required   bool // true for `source add` and key-plan `login`; false for `key add`
	PromptZH   string
	PromptEN   string
}

// validateSecretInputFlags validates secret flag combinations upfront before any
// I/O, lock acquisition, or interactive prompt.
func validateSecretInputFlags(opts secretInputOptions) error {
	if opts.FromStdin && opts.EnvFlagSet {
		return usageError("conflicting_flags", map[string]string{
			"flag":  opts.StdinFlag,
			"other": opts.EnvFlag,
		}, nil)
	}
	if opts.EnvFlagSet && strings.TrimSpace(opts.EnvVarName) == "" {
		return usageError("empty_flag", map[string]string{"flag": opts.EnvFlag}, nil)
	}
	return nil
}

// readSecretInput reads a secret from --*-env, --*-stdin (via a shared lazy
// bufio.Reader so piped stdin never loses bytes), or a hidden TTY prompt written
// strictly to stderr. Returns (secret, provided, err).
func readSecretInput(reqCtx context.Context, ctx *cliContext, lang Lang, opts secretInputOptions) (string, bool, error) {
	if err := validateSecretInputFlags(opts); err != nil {
		return "", false, err
	}
	if reqCtx != nil && reqCtx.Err() != nil {
		return "", false, interruptedError(reqCtx.Err())
	}

	if opts.EnvFlagSet {
		envName := strings.TrimSpace(opts.EnvVarName)
		rawVal, ok := os.LookupEnv(envName)
		val := strings.TrimSpace(rawVal)
		if !ok || val == "" {
			return "", false, usageError("empty_secret_env", map[string]string{
				"flag": opts.EnvFlag,
				"env":  safeScalarFlagValue(envName),
			}, nil)
		}
		if containsControlRune(val) {
			return "", false, usageError("invalid_secret", map[string]string{"flag": opts.EnvFlag}, nil)
		}
		return val, true, nil
	}

	if opts.FromStdin {
		line, err := readLineContext(reqCtx, ctx.stdinReader(), ctx.stdinBufReader())
		if err != nil {
			if reqCtx != nil && reqCtx.Err() != nil {
				return "", false, interruptedError(reqCtx.Err())
			}
			if err != io.EOF {
				return "", false, wrapWithOutcome(err, OutcomeUnchanged)
			}
		}
		val := strings.TrimSpace(strings.TrimRight(line, "\r\n"))
		if val == "" {
			return "", false, usageError("empty_secret_stdin", map[string]string{"flag": opts.StdinFlag}, nil)
		}
		if containsControlRune(val) {
			return "", false, usageError("invalid_secret", map[string]string{"flag": opts.StdinFlag}, nil)
		}
		return val, true, nil
	}

	if !opts.Required {
		return "", false, nil
	}

	if (ctx.flags != nil && ctx.flags.jsonOut) || !ctx.isTerminal() {
		return "", false, newCLIError(ErrCodeCLINonInteractive, OutcomeUnchanged, 2, "", map[string]string{
			"reason":    "secret_required",
			"stdinFlag": opts.StdinFlag,
			"envFlag":   opts.EnvFlag,
		}, nil)
	}

	prompt := tr(lang, opts.PromptZH, opts.PromptEN)
	if prompt == "" {
		prompt = tr(lang, "请输入 API Key: ", "Enter API key: ")
	}
	_, _ = fmt.Fprint(ctx.stderr, prompt)

	rawSecret, err := readHiddenSecretTTY(reqCtx, ctx)
	_, _ = fmt.Fprintln(ctx.stderr)
	if err != nil {
		if reqCtx != nil && reqCtx.Err() != nil {
			return "", false, interruptedError(reqCtx.Err())
		}
		if err == io.EOF {
			return "", false, interruptedError(nil)
		}
		return "", false, wrapWithOutcome(err, OutcomeUnchanged)
	}

	val := strings.TrimSpace(strings.TrimRight(rawSecret, "\r\n"))
	if val == "" {
		return "", false, wrapWithOutcome(desktop.NewAppError(desktop.ErrCodeEmptyAPIKey, "", "", nil), OutcomeUnchanged)
	}
	if containsControlRune(val) {
		return "", false, usageError("invalid_secret", nil, nil)
	}
	return val, true, nil
}

func readHiddenSecretTTY(reqCtx context.Context, ctx *cliContext) (string, error) {
	if reqCtx != nil && reqCtx.Err() != nil {
		return "", reqCtx.Err()
	}
	if readPasswordTTYHook != nil {
		fd := 0
		if f, ok := ctx.stdinReader().(*os.File); ok && f != nil {
			fd = int(f.Fd())
		}
		b, err := readPasswordTTYHook(fd)
		return string(b), err
	}
	if f, ok := ctx.stdinReader().(*os.File); ok && f != nil {
		fd := int(f.Fd())
		if reqCtx == nil || reqCtx.Done() == nil {
			b, err := term.ReadPassword(fd)
			return string(b), err
		}
		var origState *term.State
		if term.IsTerminal(fd) {
			origState, _ = term.GetState(fd)
		}
		type res struct {
			b   []byte
			err error
		}
		ch := make(chan res, 1)
		go func() {
			b, err := term.ReadPassword(fd)
			ch <- res{b: b, err: err}
		}()
		select {
		case <-reqCtx.Done():
			if origState != nil {
				_ = term.Restore(fd, origState)
			}
			return "", reqCtx.Err()
		case r := <-ch:
			return string(r.b), r.err
		}
	}
	return readLineContext(reqCtx, ctx.stdinReader(), ctx.stdinBufReader())
}

func readLineContext(reqCtx context.Context, raw io.Reader, br *bufio.Reader) (string, error) {
	if br == nil {
		if raw == nil {
			return "", io.EOF
		}
		br = bufio.NewReader(raw)
	}
	if reqCtx == nil || reqCtx.Done() == nil {
		return br.ReadString('\n')
	}
	// If reading from an injected in-memory reader (non-*os.File), read directly
	// after checking cancellation to avoid leaking a goroutine.
	if _, isFile := raw.(*os.File); !isFile {
		if reqCtx.Err() != nil {
			return "", reqCtx.Err()
		}
		return br.ReadString('\n')
	}

	type readRes struct {
		line string
		err  error
	}
	ch := make(chan readRes, 1)
	go func() {
		line, err := br.ReadString('\n')
		ch <- readRes{line: line, err: err}
	}()
	select {
	case <-reqCtx.Done():
		return "", reqCtx.Err()
	case res := <-ch:
		return res.line, res.err
	}
}
