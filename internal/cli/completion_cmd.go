package cli

import (
	"strings"

	"github.com/spf13/cobra"
)

func completionCommand(ctx *cliContext, lang Lang) *cobra.Command {
	return &cobra.Command{
		Use:       tr(lang, "completion <bash|zsh|fish|powershell>", "completion <bash|zsh|fish|powershell>"),
		Aliases:   []string{"completions"},
		Short:     tr(lang, "生成终端自动补全脚本", "Generate shell completion script"),
		ValidArgs: []string{"bash", "zsh", "fish", "powershell"},
		Args: func(cmd *cobra.Command, args []string) error {
			ctx.fastPath = true
			return exactArg("shell")(cmd, args)
		},
		RunE: func(_ *cobra.Command, args []string) error {
			ctx.fastPath = true
			if ctx.flags.jsonOut {
				return usageError("completion_json", nil, nil)
			}
			shell := strings.ToLower(strings.TrimSpace(args[0]))
			switch shell {
			case "bash":
				return ctx.root.GenBashCompletionV2(ctx.stdout, true)
			case "zsh":
				return ctx.root.GenZshCompletion(ctx.stdout)
			case "fish":
				return ctx.root.GenFishCompletion(ctx.stdout, true)
			case "powershell", "pwsh":
				return ctx.root.GenPowerShellCompletionWithDesc(ctx.stdout)
			default:
				return usageError("invalid_shell", map[string]string{
					"value": safeScalarFlagValue(args[0]),
					"kind":  "completion",
				}, nil)
			}
		},
	}
}
