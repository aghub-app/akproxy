package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path"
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

func modelsCommand(ctx *cliContext, lang Lang) *cobra.Command {
	var filterPattern string
	cmd := &cobra.Command{
		Use:   "models",
		Short: tr(lang, "列出实时 /v1/models 可用模型目录", "List live available models from /v1/models"),
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if cmd.Flags().Changed("filter") && strings.TrimSpace(filterPattern) == "" {
				return usageError("empty_flag", map[string]string{"flag": "--filter"}, nil)
			}
			return runModelsList(cmd.Context(), ctx, filterPattern)
		},
	}
	cmd.Flags().StringVar(&filterPattern, "filter", "", tr(lang, "按子串或通配符过滤模型（大小写不敏感）", "Filter models by case-insensitive substring or glob pattern"))
	return cmd
}

func validateModelFilter(raw string) (string, bool, error) {
	pat := strings.TrimSpace(raw)
	if pat == "" {
		return "", false, nil
	}
	lower := strings.ToLower(pat)
	if _, err := path.Match(lower, ""); err != nil {
		return "", false, usageError("invalid_filter", map[string]string{"pattern": termsafe.Line(pat)}, nil)
	}
	isGlob := strings.ContainsAny(pat, "*?[\\")
	return lower, isGlob, nil
}

func filterModelIDs(models []string, lowerPattern string, isGlob bool) []string {
	if lowerPattern == "" {
		out := make([]string, len(models))
		copy(out, models)
		return out
	}
	out := make([]string, 0, len(models))
	for _, id := range models {
		lowerID := strings.ToLower(id)
		matched := false
		if isGlob {
			matched, _ = path.Match(lowerPattern, lowerID)
		} else {
			matched = strings.Contains(lowerID, lowerPattern)
		}
		if matched {
			out = append(out, id)
		}
	}
	return out
}

func runModelsList(reqCtx context.Context, ctx *cliContext, rawFilter string) error {
	// Validate glob syntax strictly before touching disk or network.
	lowerPat, isGlob, err := validateModelFilter(rawFilter)
	if err != nil {
		return err
	}
	snap, err := ctx.backend().ListModels(reqCtx)
	if err != nil {
		return err
	}
	filtered := filterModelIDs(snap.Models, lowerPat, isGlob)
	if filtered == nil {
		filtered = []string{}
	}
	dto := ModelsDTO{
		SchemaVersion: cliSchemaVersion,
		ProxyURL:      snap.ProxyURL,
		Filter:        strings.TrimSpace(rawFilter),
		DefaultModel:  snap.DefaultModel,
		Total:         len(snap.Models),
		Count:         len(filtered),
		Models:        filtered,
	}
	if ctx.flags.jsonOut {
		return writeJSONOut(ctx.stdout, dto)
	}

	lang := ctx.lang(false, "", false, "")
	if len(filtered) == 0 {
		if dto.Filter != "" {
			_, err = fmt.Fprintln(ctx.stdout, tr(lang,
				fmt.Sprintf("没有匹配 %q 的模型（总计 %d 个）", termsafe.Line(dto.Filter), dto.Total),
				fmt.Sprintf("No models match %q (total: %d)", termsafe.Line(dto.Filter), dto.Total),
			))
			return err
		}
		_, err = fmt.Fprintln(ctx.stdout, tr(lang, "暂无可用模型", "No available models"))
		return err
	}

	maxWidth := 0
	cleanIDs := make([]string, len(filtered))
	for i, id := range filtered {
		clean := termsafe.Line(id)
		cleanIDs[i] = clean
		if w := displayWidth(clean); w > maxWidth {
			maxWidth = w
		}
	}
	for i, id := range filtered {
		line := cleanIDs[i]
		if snap.DefaultModel != "" && id == snap.DefaultModel {
			line = fmt.Sprintf("%s  %s", padDisplayWidth(line, maxWidth), tr(lang, "(默认)", "(default)"))
		}
		if _, err := fmt.Fprintln(ctx.stdout, line); err != nil {
			return err
		}
	}
	return nil
}

func modelCommand(ctx *cliContext, lang Lang) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "model",
		Short: tr(lang, "查看或设置默认模型", "Inspect or set the default model"),
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runModelInteractive(cmd.Context(), ctx)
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
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runModelGet(cmd.Context(), ctx, effective, agent)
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
		RunE: func(cmd *cobra.Command, args []string) error {
			return runModelSet(cmd.Context(), ctx, args[0], force)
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
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runModelClear(cmd.Context(), ctx)
		},
	}
}

func runModelInteractive(reqCtx context.Context, ctx *cliContext) error {
	if ctx.flags.jsonOut || !ctx.isTerminal() {
		return newCLIError(ErrCodeCLINonInteractive, OutcomeUnchanged, 2, "", nil, nil)
	}
	if reqCtx == nil {
		reqCtx = context.Background()
	}
	if reqCtx.Err() != nil {
		return interruptedError(reqCtx.Err())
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
	return selectModelWithClient(reqCtx, ctx.stdout, paths, base, key, func(models []string, current string) (string, error) {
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
	return selectModelWithClient(context.Background(), stdout, paths, base, key, pick)
}

func requireAppPaths(paths desktop.Paths) (desktop.Paths, error) {
	ctx := &cliContext{cfg: execConfig{hasPaths: true, paths: paths}}
	return ctx.requireApp()
}

func selectModelWithClient(reqCtx context.Context, stdout io.Writer, paths desktop.Paths, base, key string, pick modelPicker) error {
	if reqCtx == nil {
		reqCtx = context.Background()
	}
	if reqCtx.Err() != nil {
		return interruptedError(reqCtx.Err())
	}
	models, err := fetchModelsWithContext(reqCtx, base, key)
	if err != nil {
		return wrapWithOutcome(err, OutcomeUnchanged)
	}
	if reqCtx.Err() != nil {
		return interruptedError(reqCtx.Err())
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
	if reqCtx.Err() != nil {
		return interruptedError(reqCtx.Err())
	}
	chosen, err := pick(models, current)
	if err != nil {
		return err
	}
	if reqCtx.Err() != nil {
		return interruptedError(reqCtx.Err())
	}
	if !slices.Contains(models, chosen) {
		return newCLIError(ErrCodeCLINoModels, OutcomeUnchanged, 1, "", nil, nil)
	}
	if err := WriteModelIDContext(reqCtx, filepath.Join(paths.Root, "cli.json"), chosen); err != nil {
		return err
	}
	if _, err := fmt.Fprintln(stdout, termsafe.Line(chosen)); err != nil {
		return wrapPostMutationOutputError(err, OutcomeApplied)
	}
	return nil
}

func runModelGet(reqCtx context.Context, ctx *cliContext, effective bool, rawAgent string) error {
	agent := strings.ToLower(strings.TrimSpace(rawAgent))
	if agent != "" {
		if !isLauncher(agent) {
			return usageError("invalid_agent", map[string]string{"value": rawAgent}, nil)
		}
		if !effective {
			return usageError("agent_requires_effective", nil, nil)
		}
	}
	if reqCtx == nil {
		reqCtx = context.Background()
	}
	if reqCtx.Err() != nil {
		return interruptedError(reqCtx.Err())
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
	models, err := fetchModelsWithContext(reqCtx, base, key)
	if err != nil {
		return wrapWithOutcome(err, OutcomeUnchanged)
	}
	if reqCtx.Err() != nil {
		return interruptedError(reqCtx.Err())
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

func runModelSet(reqCtx context.Context, ctx *cliContext, rawID string, force bool) error {
	id := strings.TrimSpace(rawID)
	if id == "" {
		return usageError("missing_arg", map[string]string{"what": "id"}, nil)
	}
	if reqCtx == nil {
		reqCtx = context.Background()
	}
	if reqCtx.Err() != nil {
		return interruptedError(reqCtx.Err())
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
		models, err := fetchModelsWithContext(reqCtx, base, key)
		if err != nil {
			return wrapWithOutcome(err, OutcomeUnchanged)
		}
		if reqCtx.Err() != nil {
			return interruptedError(reqCtx.Err())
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
	if reqCtx.Err() != nil {
		return interruptedError(reqCtx.Err())
	}
	if err := WriteModelIDContext(reqCtx, filepath.Join(paths.Root, "cli.json"), id); err != nil {
		return err
	}
	if ctx.flags.jsonOut {
		if err := writeJSONOut(ctx.stdout, modelSetDTO{
			Model:  id,
			Saved:  true,
			Forced: force,
		}); err != nil {
			return wrapPostMutationOutputError(err, OutcomeApplied)
		}
		return nil
	}
	if _, err := fmt.Fprintln(ctx.stdout, termsafe.Line(id)); err != nil {
		return wrapPostMutationOutputError(err, OutcomeApplied)
	}
	return nil
}

func runModelClear(reqCtx context.Context, ctx *cliContext) error {
	if reqCtx == nil {
		reqCtx = context.Background()
	}
	if reqCtx.Err() != nil {
		return interruptedError(reqCtx.Err())
	}
	paths, err := ctx.paths()
	if err != nil {
		return err
	}
	if ctx.customConfigDir {
		if _, statErr := ctx.requireApp(); statErr != nil {
			return statErr
		}
	}
	if reqCtx.Err() != nil {
		return interruptedError(reqCtx.Err())
	}
	existed, prev, err := ClearModelIDContext(reqCtx, filepath.Join(paths.Root, "cli.json"))
	if err != nil {
		return err
	}
	outOutcome := OutcomeUnchanged
	if existed {
		outOutcome = OutcomeApplied
	}
	if ctx.flags.jsonOut {
		if err := writeJSONOut(ctx.stdout, modelClearDTO{
			Cleared:       true,
			Existed:       existed,
			PreviousModel: prev,
		}); err != nil {
			return wrapPostMutationOutputError(err, outOutcome)
		}
		return nil
	}
	lang := ctx.lang(false, "", false, "")
	if existed {
		if _, err := fmt.Fprintln(ctx.stdout, tr(lang, "已清除默认模型", "Cleared default model")); err != nil {
			return wrapPostMutationOutputError(err, outOutcome)
		}
		return nil
	}
	if _, err := fmt.Fprintln(ctx.stdout, tr(lang, "未设置默认模型", "No default model was set")); err != nil {
		return wrapPostMutationOutputError(err, outOutcome)
	}
	return nil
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
