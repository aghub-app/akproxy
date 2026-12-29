package cli

import (
	"errors"
	"io"
	"path/filepath"

	"akproxy/internal/desktop"
	"github.com/spf13/cobra"
)

// Version is the release injected at build time. Dev builds stay "dev".
var Version = "dev"

var fetchModels = desktop.FetchModels

// Execute parses args with cobra and runs the command. Help is written to stdout.
func Execute(stdout io.Writer, paths desktop.Paths, args []string) error {
	root := newRoot(stdout, paths)
	root.SetOut(stdout)
	root.SetErr(stdout)
	root.SetArgs(args)
	return root.Execute()
}

func newRoot(stdout io.Writer, paths desktop.Paths) *cobra.Command {
	root := &cobra.Command{
		Use:               desktop.AppName(),
		Short:             "把本机代理接到终端",
		SilenceUsage:      true,
		SilenceErrors:     true,
		Version:           Version,
		CompletionOptions: cobra.CompletionOptions{DisableDefaultCmd: true},
	}
	root.SetVersionTemplate("{{.Version}}\n")
	root.AddCommand(
		modelCommand(stdout, paths),
		usageCommand(stdout, paths),
		providerCommand(paths, "claude"),
		providerCommand(paths, "codex"),
		providerCommand(paths, "opencode"),
		providerCommand(paths, "pi"),
	)
	return root
}

func modelCommand(stdout io.Writer, paths desktop.Paths) *cobra.Command {
	return &cobra.Command{
		Use:   "model",
		Short: "从本机代理选择一个模型",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			return selectModel(stdout, paths, pickWithGum)
		},
	}
}

func providerCommand(paths desktop.Paths, name string) *cobra.Command {
	command := &cobra.Command{
		Use:                name + " [参数...]",
		Short:              "用本机代理启动 " + name,
		DisableFlagParsing: true,
		RunE: func(_ *cobra.Command, args []string) error {
			return runProvider(paths, name, args)
		},
	}
	return command
}

func runProvider(paths desktop.Paths, name string, args []string) error {
	if err := requireApp(paths.Config); err != nil {
		return err
	}
	base, key, err := desktop.ClientCredential(paths.Config)
	if err != nil {
		return err
	}
	models, err := fetchModels(base, key)
	if err != nil {
		return err
	}
	if len(models) == 0 {
		return errors.New("暂无可选模型，请先在 akproxy 中添加订阅或 API 来源")
	}
	saved, err := ReadModelID(filepath.Join(paths.Root, "cli.json"))
	if err != nil && !errors.Is(err, errNoModel) {
		return err
	}
	model := defaultModelFor(name, saved, models)
	launch, err := BuildLaunch(name, base, key, model, models, args)
	if err != nil {
		return err
	}
	return start(launch)
}
