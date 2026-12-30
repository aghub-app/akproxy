package cli

import (
	"context"
	"fmt"
	"strings"

	"akproxy/internal/desktop"
	"akproxy/internal/termsafe"
	"github.com/spf13/cobra"
)

func connectCommand(ctx *cliContext, lang Lang) *cobra.Command {
	var reveal bool
	var withCurl bool
	cmd := &cobra.Command{
		Use:   "connect",
		Short: tr(lang, "查看接入代理的地址、文档链接与客户端密钥", "Show proxy base URL, OpenAPI docs URL, and client key"),
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runConnect(cmd.Context(), ctx, ConnectOptions{
				Reveal: reveal,
				Curl:   withCurl,
			})
		},
	}
	cmd.Flags().BoolVar(&reveal, "reveal", false, tr(lang, "显示明文客户端密钥（默认打码）", "Reveal plaintext client API key (masked by default)"))
	cmd.Flags().BoolVar(&withCurl, "curl", false, tr(lang, "输出示例 curl 调用命令", "Include a sample curl command"))
	return cmd
}

func envCommand(ctx *cliContext, lang Lang) *cobra.Command {
	var reveal bool
	var shell string
	var format string
	cmd := &cobra.Command{
		Use:   "env",
		Short: tr(lang, "输出供终端导入的代理环境变量（默认不含密钥）", "Print shell environment variables for the proxy (omits secrets unless --reveal)"),
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runEnv(cmd.Context(), ctx, reveal, shell, format)
		},
	}
	cmd.Flags().BoolVar(&reveal, "reveal", false, tr(lang, "一并导出明文 *_API_KEY（默认仅导出 *_BASE_URL）", "Also emit plaintext *_API_KEY variables (default emits only *_BASE_URL)"))
	cmd.Flags().StringVar(&shell, "shell", "sh", tr(lang, "目标 Shell 格式 (sh|fish|pwsh|dotenv)", "Target shell syntax (sh|fish|pwsh|dotenv)"))
	cmd.Flags().StringVar(&format, "format", "all", tr(lang, "导出变量集合 (openai|anthropic|all)", "Variable set to emit (openai|anthropic|all)"))
	return cmd
}

func runConnect(reqCtx context.Context, ctx *cliContext, opts ConnectOptions) error {
	b, err := ctx.resolveBackend(reqCtx, true)
	if err != nil {
		return err
	}
	dto, err := b.Connect(reqCtx, opts)
	if err != nil {
		return err
	}
	if ctx.flags.jsonOut {
		return wrapWithOutcome(writeJSONOut(ctx.stdout, dto), OutcomeUnchanged)
	}
	lang := ctx.lang(false, "", false, "")
	keyDisplay := termsafe.Line(dto.Key.KeyMask)
	if dto.Revealed {
		keyDisplay = termsafe.Text(dto.Key.APIKey)
	}
	keyMeta := fmt.Sprintf("index %d, id %s", dto.Key.Index, termsafe.Line(dto.Key.ID))
	if dto.Key.Label != "" {
		keyMeta += ", " + termsafe.Line(dto.Key.Label)
	}

	rows := [][2]string{
		{tr(lang, "OpenAI Base URL", "OpenAI Base URL"), termsafe.Line(dto.BaseURL)},
		{tr(lang, "Anthropic Base URL", "Anthropic Base URL"), termsafe.Line(dto.AnthropicBaseURL)},
		{tr(lang, "OpenAPI 文档", "OpenAPI Docs"), termsafe.Line(dto.DocsURL)},
		{tr(lang, "客户端密钥", "Client Key"), fmt.Sprintf("%s (%s)", keyDisplay, keyMeta)},
	}
	for _, r := range rows {
		if _, err := fmt.Fprintf(ctx.stdout, "%s  %s\n", padDisplayWidth(r[0]+":", 20), r[1]); err != nil {
			return wrapWithOutcome(err, OutcomeUnchanged)
		}
	}
	if dto.Curl != "" {
		if _, err := fmt.Fprintf(ctx.stdout, "\n%s\n%s\n", tr(lang, "示例 curl:", "Sample curl:"), termsafe.Text(dto.Curl)); err != nil {
			return wrapWithOutcome(err, OutcomeUnchanged)
		}
	}
	if !dto.Revealed {
		if _, err := fmt.Fprintln(ctx.stdout, tr(lang,
			fmt.Sprintf("提示：传入 --reveal 可显示完整客户端密钥（例如 %s connect --reveal）。", termsafe.Line(desktop.AppName())),
			fmt.Sprintf("Note: pass --reveal to show the plaintext client key (e.g. %s connect --reveal).", termsafe.Line(desktop.AppName())),
		)); err != nil {
			return wrapWithOutcome(err, OutcomeUnchanged)
		}
	}
	return nil
}

func runEnv(reqCtx context.Context, ctx *cliContext, reveal bool, rawShell, rawFormat string) error {
	shell := strings.ToLower(strings.TrimSpace(rawShell))
	switch shell {
	case "sh", "fish", "pwsh", "dotenv":
	default:
		return usageError("invalid_shell", map[string]string{
			"value": safeScalarFlagValue(rawShell),
			"kind":  "env",
		}, nil)
	}
	format := strings.ToLower(strings.TrimSpace(rawFormat))
	switch format {
	case "openai", "anthropic", "all":
	default:
		return usageError("invalid_format", map[string]string{
			"value": safeScalarFlagValue(rawFormat),
		}, nil)
	}

	b, err := ctx.resolveBackend(reqCtx, true)
	if err != nil {
		return err
	}
	conn, err := b.Connect(reqCtx, ConnectOptions{Reveal: reveal})
	if err != nil {
		return err
	}

	type envPair struct {
		key string
		val string
	}
	var pairs []envPair
	var omitted []string
	if format == "openai" || format == "all" {
		pairs = append(pairs, envPair{key: "OPENAI_BASE_URL", val: conn.BaseURL})
		if reveal {
			pairs = append(pairs, envPair{key: "OPENAI_API_KEY", val: conn.Key.APIKey})
		} else {
			omitted = append(omitted, "OPENAI_API_KEY")
		}
	}
	if format == "anthropic" || format == "all" {
		pairs = append(pairs, envPair{key: "ANTHROPIC_BASE_URL", val: conn.AnthropicBaseURL})
		if reveal {
			pairs = append(pairs, envPair{key: "ANTHROPIC_API_KEY", val: conn.Key.APIKey})
		} else {
			omitted = append(omitted, "ANTHROPIC_API_KEY")
		}
	}

	lang := ctx.lang(false, "", false, "")
	appName := termsafe.Line(desktop.AppName())
	hint := ""
	if !reveal {
		hint = tr(lang,
			fmt.Sprintf("出于安全考虑未导出 *_API_KEY；如需同时导出密钥请运行 '%s env --reveal'。", appName),
			fmt.Sprintf("*_API_KEY variables were omitted by default; pass --reveal (e.g. '%s env --reveal') to include them.", appName),
		)
	}

	if ctx.flags.jsonOut {
		vars := make(map[string]string, len(pairs))
		for _, p := range pairs {
			vars[p.key] = p.val
		}
		return wrapWithOutcome(writeJSONOut(ctx.stdout, EnvDTO{
			SchemaVersion:  cliSchemaVersion,
			Shell:          shell,
			Format:         format,
			Origin:         conn.Origin,
			Revealed:       reveal,
			Vars:           vars,
			OmittedSecrets: omitted,
			Hint:           hint,
		}), OutcomeUnchanged)
	}

	for _, p := range pairs {
		if _, err := fmt.Fprintln(ctx.stdout, formatEnvLine(shell, p.key, p.val)); err != nil {
			return wrapWithOutcome(err, OutcomeUnchanged)
		}
	}
	if hint != "" {
		_, _ = fmt.Fprintln(ctx.stderr, hint)
	}
	return nil
}

func formatEnvLine(shell, key, val string) string {
	switch shell {
	case "fish":
		return fmt.Sprintf("set -gx %s %s", key, quoteShellFish(val))
	case "pwsh":
		return fmt.Sprintf("$env:%s = %s", key, quoteShellPwsh(val))
	case "dotenv":
		return fmt.Sprintf("%s=%s", key, quoteDotenv(val))
	default:
		return fmt.Sprintf("export %s=%s", key, quoteShellSh(val))
	}
}

func quoteShellSh(val string) string {
	return "'" + strings.ReplaceAll(val, "'", `'\''`) + "'"
}

func quoteShellFish(val string) string {
	escaped := strings.ReplaceAll(val, `\`, `\\`)
	escaped = strings.ReplaceAll(escaped, `'`, `\'`)
	return "'" + escaped + "'"
}

func quoteShellPwsh(val string) string {
	replacer := strings.NewReplacer(
		"'", "''",
		"\u2018", "\u2018\u2018",
		"\u2019", "\u2019\u2019",
		"\u201a", "\u201a\u201a",
		"\u201b", "\u201b\u201b",
	)
	return "'" + replacer.Replace(val) + "'"
}

func quoteDotenv(val string) string {
	if isPlainDotenvValue(val) {
		return val
	}
	replacer := strings.NewReplacer(
		`\`, `\\`,
		`"`, `\"`,
		`$`, `\$`,
		"`", "\\`",
		"\n", `\n`,
		"\r", `\r`,
	)
	return `"` + replacer.Replace(val) + `"`
}

func isPlainDotenvValue(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		ok := (c >= 'a' && c <= 'z') ||
			(c >= 'A' && c <= 'Z') ||
			(c >= '0' && c <= '9') ||
			c == '.' || c == '_' || c == ':' || c == '/' || c == '@' || c == '-'
		if !ok {
			return false
		}
	}
	return true
}
