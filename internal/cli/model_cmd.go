package cli

import (
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strings"

	"akproxy/internal/desktop"
	"akproxy/internal/termsafe"
	"github.com/spf13/cobra"
)

type modelPicker func(models []string, current string) (string, error)

type modelGetDTO struct {
	Model      string `json:"model"`
	Saved      bool   `json:"saved"`
	SavedModel string `json:"savedModel,omitempty"`
	Effective  bool   `json:"effective"`
	Source     string `json:"source"`
	Agent      string `json:"agent,omitempty"`
}

type modelSetDTO struct {
	Model  string `json:"model"`
	Saved  bool   `json:"saved"`
	Forced bool   `json:"forced"`
}

type modelClearDTO struct {
	Cleared       bool   `json:"cleared"`
	Existed       bool   `json:"existed"`
	PreviousModel string `json:"previousModel,omitempty"`
}

func modelCommand(ctx *cliContext, lang Lang) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "model",
		Short: tr(lang, "查看或设置默认模型", "Inspect or set the default model"),
		Args:  noArgs,
		RunE: func(*cobra.Command, []string) error {
			return runModelInteractive(ctx)
		},
	}
	cmd.AddCommand(
		modelGetCommand(ctx, lang),
		modelSetCommand(ctx, lang),
		modelClearCommand(ctx, lang),
	)
	return cmd
}

func modelGetCommand(ctx *cliContext, lang Lang) *cobra.Command {
	var effective bool
	var agent string
	cmd := &cobra.Command{
		Use:   "get",
		Short: tr(lang, "查看当前默认模型（默认离线读取）", "Print the default model (offline by default)"),
		Args:  noArgs,
		RunE: func(*cobra.Command, []string) error {
			return runModelGet(ctx, effective, agent)
		},
	}
	cmd.Flags().BoolVar(&effective, "effective", false, tr(lang, "结合实时 /v1/models 解析实际生效的启动模型", "Resolve the effective launch model against live /v1/models"))
	cmd.Flags().StringVar(&agent, "agent", "", tr(lang, "配合 --effective 指定目标工具 (claude|codex|opencode|pi)", "Target agent for --effective (claude|codex|opencode|pi)"))
	return cmd
}

func modelSetCommand(ctx *cliContext, lang Lang) *cobra.Command {
	var force bool
	cmd := &cobra.Command{
		Use:   tr(lang, "set <模型ID>", "set <id>"),
		Short: tr(lang, "非交互保存默认模型", "Save the default model non-interactively"),
		Args:  exactArg("id"),
		RunE: func(_ *cobra.Command, args []string) error {
			return runModelSet(ctx, args[0], force)
		},
	}
	cmd.Flags().BoolVar(&force, "force", false, tr(lang, "跳过实时 /v1/models 校验并离线强制写入", "Skip live /v1/models validation and save offline"))
	return cmd
}

func modelClearCommand(ctx *cliContext, lang Lang) *cobra.Command {
	return &cobra.Command{
		Use:   "clear",
		Short: tr(lang, "清除已保存的默认模型", "Clear the saved default model"),
		Args:  noArgs,
		RunE: func(*cobra.Command, []string) error {
			return runModelClear(ctx)
		},
	}
}

func runModelInteractive(ctx *cliContext) error {
	if ctx.flags.jsonOut || !ctx.isTerminal() {
		return newCLIError(ErrCodeCLINonInteractive, OutcomeUnchanged, 2, "", nil, nil)
	}
	paths, err := ctx.requireApp()
	if err != nil {
		return err
	}
	base, key, err := ctx.proxyClient(paths)
	if err != nil {
		return err
	}
	noColor := ctx.noColor()
	return selectModelWithClient(ctx.stdout, paths, base, key, func(models []string, current string) (string, error) {
		return pickWithGumOptions(models, current, noColor)
	})
}

func selectModel(stdout io.Writer, paths desktop.Paths, pick modelPicker) error {
	if _, err := requireAppPaths(paths); err != nil {
		return err
	}
	base, key, err := resolveProxyClient(paths, 0, false, "", false)
	if err != nil {
		return err
	}
	return selectModelWithClient(stdout, paths, base, key, pick)
}

func requireAppPaths(paths desktop.Paths) (desktop.Paths, error) {
	ctx := &cliContext{cfg: execConfig{hasPaths: true, paths: paths}}
	return ctx.requireApp()
}

func selectModelWithClient(stdout io.Writer, paths desktop.Paths, base, key string, pick modelPicker) error {
	models, err := fetchModels(base, key)
	if err != nil {
		return wrapWithOutcome(err, OutcomeUnchanged)
	}
	if len(models) == 0 {
		return newCLIError(ErrCodeCLINoModels, OutcomeUnchanged, 1, "", nil, nil)
	}
	current, err := ReadModelID(filepath.Join(paths.Root, "cli.json"))
	if err != nil && !errors.Is(err, errNoModel) {
		return wrapWithOutcome(err, OutcomeUnchanged)
	}
	if !slices.Contains(models, current) {
		current = ""
	}
	chosen, err := pick(models, current)
	if err != nil {
		return err
	}
	if !slices.Contains(models, chosen) {
		return newCLIError(ErrCodeCLINoModels, OutcomeUnchanged, 1, "", nil, nil)
	}
	if err := WriteModelID(filepath.Join(paths.Root, "cli.json"), chosen); err != nil {
		return err
	}
	_, err = fmt.Fprintln(stdout, termsafe.Line(chosen))
	return err
}

func runModelGet(ctx *cliContext, effective bool, rawAgent string) error {
	agent := strings.ToLower(strings.TrimSpace(rawAgent))
	if agent != "" {
		if !isLauncher(agent) {
			return usageError("invalid_agent", map[string]string{"value": rawAgent}, nil)
		}
		if !effective {
			return usageError("agent_requires_effective", nil, nil)
		}
	}

	if !effective {
		paths, err := ctx.paths()
		if err != nil {
			return err
		}
		if ctx.customConfigDir {
			if _, statErr := ctx.requireApp(); statErr != nil {
				return statErr
			}
		}
		saved, err := ReadModelID(filepath.Join(paths.Root, "cli.json"))
		if err != nil && !errors.Is(err, errNoModel) {
			return wrapWithOutcome(err, OutcomeUnchanged)
		}
		source := "none"
		if saved != "" {
			source = "saved"
		}
		if ctx.flags.jsonOut {
			return writeJSONOut(ctx.stdout, modelGetDTO{
				Model:     saved,
				Saved:     saved != "",
				Effective: false,
				Source:    source,
			})
		}
		if saved != "" {
			_, err = fmt.Fprintln(ctx.stdout, termsafe.Line(saved))
			return err
		}
		return nil
	}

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
	resolved, source := resolveEffectiveModel(agent, saved, models)
	if ctx.flags.jsonOut {
		return writeJSONOut(ctx.stdout, modelGetDTO{
			Model:      resolved,
			Saved:      saved != "",
			SavedModel: saved,
			Effective:  true,
			Source:     source,
			Agent:      agent,
		})
	}
	lang := ctx.lang(false, "", false, "")
	_, err = fmt.Fprintf(ctx.stdout, "%s (%s)\n", termsafe.Line(resolved), formatModelSource(source, agent, lang))
	return err
}

func runModelSet(ctx *cliContext, rawID string, force bool) error {
	id := strings.TrimSpace(rawID)
	if id == "" {
		return usageError("missing_arg", map[string]string{"what": "id"}, nil)
	}
	paths, err := ctx.requireApp()
	if err != nil {
		return err
	}
	if !force {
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
		if !slices.Contains(models, id) {
			return newCLIError(desktop.ErrCodeNotFound, OutcomeUnchanged, 1, "", map[string]string{
				"resource": "model",
				"model":    id,
			}, nil)
		}
	}
	if err := WriteModelID(filepath.Join(paths.Root, "cli.json"), id); err != nil {
		return err
	}
	if ctx.flags.jsonOut {
		return writeJSONOut(ctx.stdout, modelSetDTO{
			Model:  id,
			Saved:  true,
			Forced: force,
		})
	}
	_, err = fmt.Fprintln(ctx.stdout, termsafe.Line(id))
	return err
}

func runModelClear(ctx *cliContext) error {
	paths, err := ctx.paths()
	if err != nil {
		return err
	}
	if ctx.customConfigDir {
		if _, statErr := ctx.requireApp(); statErr != nil {
			return statErr
		}
	}
	existed, prev, err := ClearModelID(filepath.Join(paths.Root, "cli.json"))
	if err != nil {
		return err
	}
	if ctx.flags.jsonOut {
		return writeJSONOut(ctx.stdout, modelClearDTO{
			Cleared:       true,
			Existed:       existed,
			PreviousModel: prev,
		})
	}
	lang := ctx.lang(false, "", false, "")
	if existed {
		_, err = fmt.Fprintln(ctx.stdout, tr(lang, "已清除默认模型", "Cleared default model"))
		return err
	}
	_, err = fmt.Fprintln(ctx.stdout, tr(lang, "未设置默认模型", "No default model was set"))
	return err
}

func resolveEffectiveModel(agent, saved string, models []string) (model string, source string) {
	if len(models) == 0 {
		return "", "none"
	}
	saved = strings.TrimSpace(saved)
	if saved != "" && slices.Contains(models, saved) {
		return saved, "saved"
	}
	switch agent {
	case "claude":
		if m := firstMatching(models, "claude", "sonnet"); m != "" {
			return m, "heuristic"
		}
		if m := firstMatching(models, "claude", "opus"); m != "" {
			return m, "heuristic"
		}
		if m := firstMatching(models, "claude"); m != "" {
			return m, "heuristic"
		}
	case "codex":
		if m := firstMatching(models, "codex"); m != "" {
			return m, "heuristic"
		}
		if m := firstMatching(models, "gpt-"); m != "" {
			return m, "heuristic"
		}
	}
	return models[0], "first"
}

func formatModelSource(source, agent string, lang Lang) string {
	switch source {
	case "saved":
		return tr(lang, "已保存", "saved")
	case "heuristic":
		if agent != "" {
			return tr(lang, "默认推荐: "+agent, "heuristic: "+agent)
		}
		return tr(lang, "默认推荐", "heuristic")
	default:
		return tr(lang, "首个可用", "first")
	}
}
