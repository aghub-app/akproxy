package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"regexp"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"akproxy/internal/desktop"
	"akproxy/internal/termsafe"
)

// CLI-local error codes keep shell and transport concepts inside internal/cli
// without altering internal/desktop's Wails error enum.
const (
	ErrCodeCLIUsage             desktop.ErrorCode = "CLI_USAGE_ERROR"
	ErrCodeCLINonInteractive    desktop.ErrorCode = "CLI_NON_INTERACTIVE"
	ErrCodeCLIConfirmRequired   desktop.ErrorCode = "CLI_CONFIRM_REQUIRED"
	ErrCodeCLIAgentNotFound     desktop.ErrorCode = "CLI_AGENT_NOT_FOUND"
	ErrCodeCLINoModels          desktop.ErrorCode = "CLI_NO_MODELS"
	ErrCodeCLIRemoteUnsupported desktop.ErrorCode = "CLI_REMOTE_UNSUPPORTED"
	ErrCodeRemoteAPIDisabled    desktop.ErrorCode = "REMOTE_API_DISABLED"
	ErrCodeConfigNotInitialized desktop.ErrorCode = "CONFIG_NOT_INITIALIZED"
	ErrCodeCLIMigrationRequired desktop.ErrorCode = "CLI_MIGRATION_REQUIRED"
	ErrCodeCLIDaemonConflict    desktop.ErrorCode = "CLI_DAEMON_CONFLICT"
	ErrCodeCLIStaleDaemon       desktop.ErrorCode = "CLI_STALE_DAEMON"
	ErrCodeCLIInterrupted       desktop.ErrorCode = "CLI_INTERRUPTED"
)

// Outcome honestly reports the side-effect state of a failed CLI operation.
type Outcome string

const (
	OutcomeUnchanged Outcome = "unchanged"
	OutcomePersisted Outcome = "persisted"
	OutcomeApplied   Outcome = "applied"
	OutcomePartial   Outcome = "partial"
	OutcomeUnknown   Outcome = "unknown"
)

// CLIError wraps a structured desktop.AppError with honest side-effect outcome
// and typed process exit code semantics.
type CLIError struct {
	App      *desktop.AppError
	Outcome  Outcome
	ExitCode int
}

func (e *CLIError) Error() string {
	if e == nil {
		return ""
	}
	if e.App != nil {
		if msg := formatErrorMessage(e.App, LangEN); msg != "" {
			return msg
		}
		return e.App.Error()
	}
	return string(desktop.ErrCodeUnknown)
}

func (e *CLIError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.App
}

func newCLIError(code desktop.ErrorCode, outcome Outcome, exitCode int, fix string, params map[string]string, cause error) *CLIError {
	if outcome == "" {
		outcome = OutcomeUnchanged
	}
	if exitCode == 0 {
		exitCode = exitCodeForErrorCode(code)
	}
	var app *desktop.AppError
	if techCause := technicalErrorCause(cause); techCause != nil {
		app = desktop.WrapAppError(code, "", fix, nonEmptyMap(params), techCause)
	} else {
		app = desktop.NewAppError(code, "", fix, nonEmptyMap(params))
	}
	return &CLIError{
		App:      app,
		Outcome:  outcome,
		ExitCode: exitCode,
	}
}

// technicalErrorCause avoids copying a localized desktop.AppError.Message
// (Chinese fallback text) into CLI diagnostic detail when wrapping an error.
func technicalErrorCause(cause error) error {
	if cause == nil {
		return nil
	}
	var appErr *desktop.AppError
	if errors.As(cause, &appErr) && appErr != nil {
		if d := strings.TrimSpace(appErr.Detail); d != "" {
			return errors.New(d)
		}
		if inner := appErr.Unwrap(); inner != nil {
			return technicalErrorCause(inner)
		}
		return nil
	}
	return cause
}

func wrapWithOutcome(err error, outcome Outcome) error {
	if err == nil {
		return nil
	}
	var ce *CLIError
	if errors.As(err, &ce) && ce != nil {
		return ce
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return err
	}
	if isInterruptError(err) {
		return interruptedError(err)
	}
	app := desktop.ClassifyError(err)
	return &CLIError{
		App:      app,
		Outcome:  outcome,
		ExitCode: exitCodeForErrorCode(app.Code),
	}
}

// wrapPostMutationOutputError preserves an applied/persisted outcome when an
// output write fails (or is cancelled) after disk state was already mutated.
func wrapPostMutationOutputError(err error, outcome Outcome) error {
	if err == nil {
		return nil
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return err
	}
	if isInterruptError(err) {
		return newCLIError(ErrCodeCLIInterrupted, outcome, 130, "", nil, err)
	}
	var ce *CLIError
	if errors.As(err, &ce) && ce != nil {
		out := *ce
		if outcome != "" {
			out.Outcome = outcome
		}
		return &out
	}
	app := desktop.ClassifyError(err)
	return &CLIError{
		App:      app,
		Outcome:  outcome,
		ExitCode: exitCodeForErrorCode(app.Code),
	}
}

func usageError(reason string, params map[string]string, cause error) *CLIError {
	merged := make(map[string]string, len(params)+1)
	for k, v := range params {
		if v != "" {
			merged[k] = v
		}
	}
	if reason != "" {
		merged["reason"] = reason
	}
	return newCLIError(ErrCodeCLIUsage, OutcomeUnchanged, 2, "", merged, cause)
}

func interruptedError(cause error) *CLIError {
	return newCLIError(ErrCodeCLIInterrupted, OutcomeUnchanged, 130, "", nil, cause)
}

func isInterruptError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, tea.ErrInterrupted) || errors.Is(err, context.Canceled) {
		return true
	}
	var ce *CLIError
	if errors.As(err, &ce) && ce != nil && ce.App != nil && ce.App.Code == ErrCodeCLIInterrupted {
		return true
	}
	return false
}

// silentExitError signals a typed non-zero exit code for diagnostic commands
// (doctor, healthcheck, setting validate) that already wrote their own output.
type silentExitError struct {
	code int
}

func (e silentExitError) Error() string {
	return fmt.Sprintf("exit status %d", e.code)
}

// ExitCode maps any CLI error to the documented process exit status:
//   - 0: ok
//   - 2: usage/confirm/non-interactive/remote-unsupported/uninitialized/migration
//   - 130: interrupt (SIGINT)
//   - child exit code for pass-through launchers
//   - 1: default runtime/domain/network error
func ExitCode(err error) int {
	if err == nil {
		return 0
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return exitStatusFromExecError(exitErr)
	}
	var ce *CLIError
	if errors.As(err, &ce) && ce != nil {
		if ce.ExitCode > 0 {
			return ce.ExitCode
		}
		if ce.App != nil {
			return exitCodeForErrorCode(ce.App.Code)
		}
		return 1
	}
	if isInterruptError(err) {
		return 130
	}
	var silent silentExitError
	if errors.As(err, &silent) {
		if silent.code > 0 {
			return silent.code
		}
		return 1
	}
	var app *desktop.AppError
	if errors.As(err, &app) && app != nil {
		return exitCodeForErrorCode(app.Code)
	}
	return 1
}

func exitCodeForErrorCode(code desktop.ErrorCode) int {
	switch code {
	case ErrCodeCLIUsage,
		ErrCodeCLINonInteractive,
		ErrCodeCLIConfirmRequired,
		ErrCodeCLIRemoteUnsupported,
		ErrCodeRemoteAPIDisabled,
		ErrCodeConfigNotInitialized,
		ErrCodeCLIMigrationRequired:
		return 2
	case ErrCodeCLIInterrupted:
		return 130
	default:
		return 1
	}
}

func normalizeCLIError(err error) *CLIError {
	if err == nil {
		return nil
	}
	var ce *CLIError
	if errors.As(err, &ce) && ce != nil {
		out := *ce
		if out.App == nil {
			out.App = desktop.NewAppError(desktop.ErrCodeUnknown, "", "", nil)
		}
		if out.Outcome == "" {
			out.Outcome = OutcomeUnknown
		}
		if out.ExitCode == 0 {
			out.ExitCode = exitCodeForErrorCode(out.App.Code)
		}
		return &out
	}
	if isInterruptError(err) {
		return interruptedError(err)
	}
	app := desktop.ClassifyError(err)
	outcome := OutcomeUnknown
	if exitCodeForErrorCode(app.Code) == 2 {
		outcome = OutcomeUnchanged
	}
	return &CLIError{
		App:      app,
		Outcome:  outcome,
		ExitCode: exitCodeForErrorCode(app.Code),
	}
}

// notFlag rejects flag-shaped positional values while permitting bare "-" and
// negative numeric literals (e.g. "-1", "-3.14").
func notFlag(val, what string) error {
	trimmed := strings.TrimSpace(val)
	if trimmed == "" || trimmed == "-" {
		return nil
	}
	if !strings.HasPrefix(trimmed, "-") {
		return nil
	}
	if _, err := strconv.ParseFloat(trimmed, 64); err == nil {
		return nil
	}
	return usageError("flag_as_arg", map[string]string{
		"value": termsafe.Line(trimmed),
		"what":  what,
	}, nil)
}

type errorEnvelope struct {
	Error errorPayload `json:"error"`
}

type errorPayload struct {
	Code    string            `json:"code"`
	Message string            `json:"message"`
	Detail  string            `json:"detail,omitempty"`
	Params  map[string]string `json:"params,omitempty"`
	Fix     string            `json:"fix,omitempty"`
	Hint    string            `json:"hint,omitempty"`
	Outcome Outcome           `json:"outcome"`
}

func renderError(w io.Writer, err error, lang Lang, jsonOut, verbose bool) {
	if err == nil || w == nil {
		return
	}
	// Pass-through child processes and self-rendered diagnostic commands already wrote their output.
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return
	}
	if _, ok := err.(silentExitError); ok {
		return
	}
	ce := normalizeCLIError(err)
	app := ce.App
	code := string(app.Code)
	if code == "" {
		code = string(desktop.ErrCodeUnknown)
	}
	msg := redactSecrets(termsafe.Line(formatErrorMessage(app, lang)))
	hint := redactSecrets(termsafe.Line(formatErrorHint(app, ce.Outcome, lang)))
	detail := sanitizeErrorDetail(app.Detail, msg)
	safeParams := sanitizeParams(app.Params)

	if jsonOut {
		payload := errorEnvelope{
			Error: errorPayload{
				Code:    code,
				Message: msg,
				Detail:  detail,
				Params:  safeParams,
				Fix:     termsafe.Line(app.Fix),
				Hint:    hint,
				Outcome: ce.Outcome,
			},
		}
		_ = writeJSONOut(w, payload)
		return
	}

	appName := termsafe.Line(desktop.AppName())
	line := fmt.Sprintf("%s: [%s] %s", appName, code, msg)
	if ce.Outcome == OutcomeUnchanged {
		if lang == LangEN {
			line += ": nothing was changed"
		} else {
			line += "：未做任何更改"
		}
	}
	_, _ = fmt.Fprintln(w, line)
	if hint != "" {
		_, _ = fmt.Fprintf(w, "  hint: %s\n", hint)
	}
	if detail != "" {
		if verbose {
			indented := strings.ReplaceAll(detail, "\n", "\n    ")
			_, _ = fmt.Fprintf(w, "  detail: %s\n", indented)
		} else if lang == LangEN {
			_, _ = fmt.Fprintln(w, "  (re-run with --verbose for raw diagnostic detail)")
		} else {
			_, _ = fmt.Fprintln(w, "  （附加 --verbose 可查看脱敏诊断详情）")
		}
	}
}

func writeJSONOut(w io.Writer, v any) error {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return err
	}
	_, err := w.Write(escapeJSONC1Controls(buf.Bytes()))
	return err
}

// escapeJSONC1Controls escapes UTF-8 C1 control runes (U+0080..U+009F) as
// \u0080..\u009f so raw 8-bit CSI/OSC sequences cannot reach terminals via JSON.
func escapeJSONC1Controls(in []byte) []byte {
	hasC1 := false
	for i := 0; i+1 < len(in); i++ {
		if in[i] == 0xc2 && in[i+1] >= 0x80 && in[i+1] <= 0x9f {
			hasC1 = true
			break
		}
	}
	if !hasC1 {
		return in
	}
	out := make([]byte, 0, len(in)+16)
	const hexDigits = "0123456789abcdef"
	for i := 0; i < len(in); i++ {
		if in[i] == 0xc2 && i+1 < len(in) && in[i+1] >= 0x80 && in[i+1] <= 0x9f {
			b := in[i+1]
			out = append(out, '\\', 'u', '0', '0', hexDigits[b>>4], hexDigits[b&0x0f])
			i++
			continue
		}
		out = append(out, in[i])
	}
	return out
}

func sanitizeParams(in map[string]string) map[string]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		cleanKey := termsafe.Line(k)
		cleanVal := redactSecrets(termsafe.Line(v))
		if cleanKey != "" && cleanVal != "" {
			out[cleanKey] = cleanVal
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

var credentialPatterns = []struct {
	re   *regexp.Regexp
	repl string
}{
	{regexp.MustCompile(`(?i)\b(Bearer|Basic)\s+[A-Za-z0-9._~+/=-]{8,}`), "$1 [REDACTED]"},
	{regexp.MustCompile("(?i)(cannot unmarshal [^`\\r\\n]*`)[^`\\r\\n]*(`)"), "${1}[REDACTED]${2}"},
	{regexp.MustCompile(`(?i)(https?://)([^/\s:@]+):([^/\s@]+)@`), "$1[REDACTED]@"},
	{regexp.MustCompile(`\b(?:sk|pk|rk)-[A-Za-z0-9_-]{8,}\b`), "[REDACTED]"},
	{regexp.MustCompile(`\bgh[opsu]_[A-Za-z0-9_]{12,}\b`), "[REDACTED]"},
	{regexp.MustCompile(`(?i)(\\"(?:api[_-]?key|access[_-]?token|refresh[_-]?token|id[_-]?token|client[_-]?secret|secret|password|token|authorization)\\"\s*[:=]\s*\\")((?:\\[^"]|[^"\\])*)(\\")`), `${1}[REDACTED]${3}`},
	{regexp.MustCompile(`(?i)("?(?:api[_-]?key|access[_-]?token|refresh[_-]?token|id[_-]?token|client[_-]?secret|secret|password|token|authorization)"?\s*[:=]\s*")((?:\\.|[^"\\])*)(")`), `${1}[REDACTED]${3}`},
	{regexp.MustCompile(`(?i)('?(?:api[_-]?key|access[_-]?token|refresh[_-]?token|id[_-]?token|client[_-]?secret|secret|password|token|authorization)'?\s*[:=]\s*')((?:\\.|[^'\\])*)(')`), `${1}[REDACTED]${3}`},
	{regexp.MustCompile(`(?i)(["']?(?:api[_-]?key|access[_-]?token|refresh[_-]?token|id[_-]?token|client[_-]?secret|secret|password|token|authorization)["']?\s*[:=]\s*\\?["'])([^"'\r\n]{4,})`), `${1}[REDACTED]`},
	{regexp.MustCompile(`(?i)(\b(?:api[_-]?key|access[_-]?token|refresh[_-]?token|id[_-]?token|client[_-]?secret|secret|password|token|authorization)\s*[:=]\s*)([^\s"'&,;}\\]{4,})`), "${1}[REDACTED]"},
}

// safeScalarFlagValue returns raw only when it is a short, safe ASCII scalar
// suitable for echoing in usage diagnostics. Complex, structured, or
// secret-shaped payloads return "" so callers omit them from error output.
func safeScalarFlagValue(raw string) string {
	if len(raw) == 0 || len(raw) > 24 {
		return ""
	}
	lower := strings.ToLower(raw)
	if strings.HasPrefix(lower, "sk-") || strings.HasPrefix(lower, "pk-") || strings.HasPrefix(lower, "rk-") {
		return ""
	}
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		isAlphaNum := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
		if !isAlphaNum && c != '.' && c != '_' && c != '-' {
			return ""
		}
	}
	return raw
}

func redactSecrets(s string) string {
	if s == "" {
		return ""
	}
	cleaned := s
	for _, p := range credentialPatterns {
		cleaned = p.re.ReplaceAllString(cleaned, p.repl)
	}
	return cleaned
}

func sanitizeErrorDetail(raw, msg string) string {
	cleaned := strings.TrimSpace(redactSecrets(termsafe.Text(raw)))
	if cleaned == "" {
		return ""
	}
	if msg != "" && cleaned == strings.TrimSpace(msg) {
		return ""
	}
	return cleaned
}

func nonEmptyMap(m map[string]string) map[string]string {
	if len(m) == 0 {
		return nil
	}
	out := make(map[string]string, len(m))
	for k, v := range m {
		if k != "" && v != "" {
			out[k] = v
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
