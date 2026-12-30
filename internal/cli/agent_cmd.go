package cli

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"akproxy/internal/termsafe"
	"github.com/spf13/cobra"
)

func agentCommand(ctx *cliContext, lang Lang) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "agent",
		Short: tr(lang, "检测本地 Coding Agent 或预演启动配置", "Detect installed coding agents or inspect launch configuration"),
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runAgentList(cmd.Context(), ctx)
		},
	}
	cmd.AddCommand(
		agentListCommand(ctx, lang),
		agentInspectCommand(ctx, lang),
	)
	return cmd
}

func agentsCommand(ctx *cliContext, lang Lang) *cobra.Command {
	return &cobra.Command{
		Use:   "agents",
		Short: tr(lang, "列出已安装的 Coding Agent（等同于 agent list）", "List installed coding agents (shortcut for agent list)"),
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runAgentList(cmd.Context(), ctx)
		},
	}
}

func agentListCommand(ctx *cliContext, lang Lang) *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: tr(lang, "离线检测本机已安装的 Coding Agent", "Detect installed coding agents offline"),
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runAgentList(cmd.Context(), ctx)
		},
	}
}

func agentInspectCommand(ctx *cliContext, lang Lang) *cobra.Command {
	var modelOverride string
	var reveal bool
	cmd := &cobra.Command{
		Use:   tr(lang, "inspect <工具>", "inspect <agent>"),
		Short: tr(lang, "零写入预演指定 Coding Agent 的启动配置与解析链路", "Dry-run preview of launching a coding agent with full resolution trace"),
		Args:  exactArg("agent"),
		RunE: func(cmd *cobra.Command, args []string) error {
			if cmd.Flags().Changed("model") && strings.TrimSpace(modelOverride) == "" {
				return usageError("empty_flag", map[string]string{"flag": "--model"}, nil)
			}
			return runAgentInspect(cmd.Context(), ctx, args[0], AgentInspectOptions{
				ModelOverride: modelOverride,
				Reveal:        reveal,
			})
		},
	}
	cmd.Flags().StringVar(&modelOverride, "model", "", tr(lang, "预演时覆盖目标模型 ID", "Override the model ID for this preview"))
	cmd.Flags().BoolVar(&reveal, "reveal", false, tr(lang, "显示明文客户端密钥（默认打码）", "Reveal plaintext client API key (masked by default)"))
	return cmd
}

func runAgentList(reqCtx context.Context, ctx *cliContext) error {
	if reqCtx == nil {
		reqCtx = context.Background()
	}
	if reqCtx.Err() != nil {
		return interruptedError(reqCtx.Err())
	}
	agents, err := ctx.backend().ListAgents(reqCtx)
	if err != nil {
		return err
	}
	if ctx.flags.jsonOut {
		return wrapWithOutcome(writeJSONOut(ctx.stdout, AgentListDTO{
			SchemaVersion: cliSchemaVersion,
			Agents:        agents,
		}), OutcomeUnchanged)
	}
	lang := ctx.lang(false, "", false, "")
	for _, a := range agents {
		status := tr(lang, "未安装", "not installed")
		if a.Installed {
			status = tr(lang, "已安装", "installed")
		}
		pathText := "-"
		if a.Path != "" {
			pathText = termsafe.Line(a.Path)
		}
		if _, err := fmt.Fprintf(ctx.stdout, "%-10s  %s  %s\n", termsafe.Line(a.Name), padDisplayWidth(status, 13), pathText); err != nil {
			return wrapWithOutcome(err, OutcomeUnchanged)
		}
	}
	return nil
}

func runAgentInspect(reqCtx context.Context, ctx *cliContext, rawAgent string, opts AgentInspectOptions) error {
	agent := strings.ToLower(strings.TrimSpace(rawAgent))
	if !isLauncher(agent) {
		return usageError("invalid_agent", map[string]string{
			"value":      safeScalarFlagValue(rawAgent),
			"positional": "true",
		}, nil)
	}
	lang := ctx.lang(false, "", false, "")
	opts.Lang = lang
	b, err := ctx.resolveBackend(reqCtx, true)
	if err != nil {
		return err
	}
	dto, err := b.InspectAgent(reqCtx, agent, opts)
	if err != nil {
		return err
	}
	if ctx.flags.jsonOut {
		return wrapWithOutcome(writeJSONOut(ctx.stdout, dto), OutcomeUnchanged)
	}
	w := ctx.stdout

	binSummary := tr(lang, "未找到", "not found")
	if dto.Installed {
		binSummary = termsafe.Line(dto.BinaryPath)
	}
	keySummary := fmt.Sprintf("index %d  id %s  %s", dto.ClientKey.Index, termsafe.Line(dto.ClientKey.ID), termsafe.Line(dto.ClientKey.KeyMask))
	if dto.Revealed {
		keySummary = fmt.Sprintf("index %d  id %s  %s", dto.ClientKey.Index, termsafe.Line(dto.ClientKey.ID), termsafe.Line(dto.ClientKey.APIKey))
	}
	if dto.ClientKey.Label != "" {
		keySummary += fmt.Sprintf("  (%s)", termsafe.Line(dto.ClientKey.Label))
	}
	keySummary += fmt.Sprintf("  [%s]", formatInspectKeySource(dto.ClientKey.Source, lang))

	modelReason := formatInspectModelSource(dto.Model.Source, dto.Agent, lang)
	if !dto.Model.InCatalog {
		modelReason += ", " + tr(lang, "不在实时目录中", "not in live catalog")
	}

	rows := [][2]string{
		{tr(lang, "Agent", "Agent"), termsafe.Line(dto.Agent)},
		{tr(lang, "程序路径", "Binary"), binSummary},
		{tr(lang, "生效模型", "Model"), fmt.Sprintf("%s (%s; %s %d)", termsafe.Line(dto.Model.Effective), modelReason, tr(lang, "目录模型数", "catalog"), dto.Model.CatalogCount)},
		{tr(lang, "代理地址", "Proxy URL"), fmt.Sprintf("%s (%s)", termsafe.Line(dto.Proxy.URL), termsafe.Line(dto.Proxy.Source))},
		{tr(lang, "客户端密钥", "Client Key"), keySummary},
		{tr(lang, "启动命令", "Command"), termsafe.Line(strings.Join(dto.Argv, " "))},
	}
	for _, r := range rows {
		if _, err := fmt.Fprintf(w, "%s  %s\n", padDisplayWidth(r[0]+":", 14), r[1]); err != nil {
			return wrapWithOutcome(err, OutcomeUnchanged)
		}
	}

	envKeys := make([]string, 0, len(dto.Env))
	for k := range dto.Env {
		envKeys = append(envKeys, k)
	}
	slices.Sort(envKeys)
	if len(envKeys) > 0 {
		if _, err := fmt.Fprintln(w, tr(lang, "注入环境变量:", "Injected Env:")); err != nil {
			return wrapWithOutcome(err, OutcomeUnchanged)
		}
		for _, k := range envKeys {
			if _, err := fmt.Fprintf(w, "  %s=%s\n", termsafe.Line(k), termsafe.Line(dto.Env[k])); err != nil {
				return wrapWithOutcome(err, OutcomeUnchanged)
			}
		}
	}
	if len(dto.ClearEnv) > 0 {
		cleaned := make([]string, len(dto.ClearEnv))
		for i, k := range dto.ClearEnv {
			cleaned[i] = termsafe.Line(k)
		}
		if _, err := fmt.Fprintf(w, "%s  %s\n", padDisplayWidth(tr(lang, "清除环境变量:", "Cleared Env:"), 14), strings.Join(cleaned, ", ")); err != nil {
			return wrapWithOutcome(err, OutcomeUnchanged)
		}
	}
	if len(dto.VirtualFiles) > 0 {
		if _, err := fmt.Fprintln(w, tr(lang, "虚拟临时文件（未写入磁盘）:", "Virtual Temp Files (not written to disk):")); err != nil {
			return wrapWithOutcome(err, OutcomeUnchanged)
		}
		for _, vf := range dto.VirtualFiles {
			if _, err := fmt.Fprintf(w, "  - %s (%d bytes)\n", termsafe.Line(vf.Path), len(vf.Content)); err != nil {
				return wrapWithOutcome(err, OutcomeUnchanged)
			}
		}
	}
	for _, note := range dto.Notes {
		if _, err := fmt.Fprintf(w, "%s  %s\n", tr(lang, "说明:", "Note:"), termsafe.Line(note)); err != nil {
			return wrapWithOutcome(err, OutcomeUnchanged)
		}
	}
	if !dto.Revealed {
		if _, err := fmt.Fprintln(w, tr(lang, "提示：密钥默认已打码，传入 --reveal 可查看完整明文。", "Note: API key is masked by default; pass --reveal to show plaintext.")); err != nil {
			return wrapWithOutcome(err, OutcomeUnchanged)
		}
	}
	return nil
}

func formatInspectModelSource(source, agent string, lang Lang) string {
	switch source {
	case "--model":
		return "--model"
	case "cli.json":
		return tr(lang, "来自 cli.json", "from cli.json")
	case "heuristic":
		return tr(lang, "按 "+agent+" 推荐", "heuristic for "+agent)
	default:
		return tr(lang, "首个可用模型", "first available")
	}
}

func formatInspectKeySource(source string, lang Lang) string {
	switch source {
	case "default":
		return tr(lang, "默认", "default")
	default:
		return termsafe.Line(source)
	}
}
