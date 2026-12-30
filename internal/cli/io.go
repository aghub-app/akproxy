package cli

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"strings"

	"akproxy/internal/termsafe"
)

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

	in := ctx.stdinReader()
	line, err := readConfirmLine(reqCtx, in)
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

func readConfirmLine(reqCtx context.Context, r io.Reader) (string, error) {
	if r == nil {
		return "", io.EOF
	}
	if reqCtx == nil || reqCtx.Done() == nil {
		return bufio.NewReader(r).ReadString('\n')
	}
	// If reading from an injected in-memory reader (non-*os.File), read directly
	// after checking cancellation to avoid leaking a goroutine.
	if _, isFile := r.(*os.File); !isFile {
		if reqCtx.Err() != nil {
			return "", reqCtx.Err()
		}
		return bufio.NewReader(r).ReadString('\n')
	}

	type readRes struct {
		line string
		err  error
	}
	ch := make(chan readRes, 1)
	go func() {
		line, err := bufio.NewReader(r).ReadString('\n')
		ch <- readRes{line: line, err: err}
	}()
	select {
	case <-reqCtx.Done():
		return "", reqCtx.Err()
	case res := <-ch:
		return res.line, res.err
	}
}
