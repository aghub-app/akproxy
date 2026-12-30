package cli

import (
	"context"
	"fmt"
	"net/url"
	"slices"
	"strings"

	"akproxy/internal/desktop"
	"akproxy/internal/termsafe"
	"github.com/spf13/cobra"
)

func sourceCommand(ctx *cliContext, lang Lang) *cobra.Command {
	var search string
	var unredacted bool
	cmd := &cobra.Command{
		Use:   "source",
		Short: tr(lang, "管理自定义与模板 API 来源", "Manage custom and template API sources"),
		Args: func(cmd *cobra.Command, args []string) error {
			if len(args) > 0 {
				params := map[string]string{"command": args[0]}
				if suggestions := cmd.SuggestionsFor(args[0]); len(suggestions) > 0 {
					params["suggestion"] = suggestions[0]
				}
				return usageError("unknown_command", params, nil)
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runSourceList(cmd.Context(), ctx, search, unredacted)
		},
	}
	cmd.Flags().StringVar(&search, "search", "", tr(lang, "按名称、模板 ID、域名或协议筛选来源", "Filter sources by label, template ID, base URL, or protocol"))
	cmd.Flags().BoolVar(&unredacted, "unredacted", false, tr(lang, "忽略直播模式打码", "Disable livestream redaction"))
	cmd.AddCommand(
		sourceListCommand(ctx, lang),
		sourceShowCommand(ctx, lang),
		sourceTemplatesCommand(ctx, lang),
		sourceAddCommand(ctx, lang),
		sourceRefreshCommand(ctx, lang),
		sourceRmCommand(ctx, lang),
	)
	return cmd
}

func sourcesCommand(ctx *cliContext, lang Lang) *cobra.Command {
	var search string
	var unredacted bool
	cmd := &cobra.Command{
		Use:   "sources",
		Short: tr(lang, "列出自定义 API 来源（等同于 source list）", "List custom API sources (shortcut for source list)"),
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runSourceList(cmd.Context(), ctx, search, unredacted)
		},
	}
	cmd.Flags().StringVar(&search, "search", "", tr(lang, "按名称、模板 ID、域名或协议筛选来源", "Filter sources by label, template ID, base URL, or protocol"))
	cmd.Flags().BoolVar(&unredacted, "unredacted", false, tr(lang, "忽略直播模式打码", "Disable livestream redaction"))
	return cmd
}

func sourceListCommand(ctx *cliContext, lang Lang) *cobra.Command {
	var search string
	var unredacted bool
	cmd := &cobra.Command{
		Use:   "list",
		Short: tr(lang, "列出全部自定义与模板 API 来源", "List custom and template API sources"),
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runSourceList(cmd.Context(), ctx, search, unredacted)
		},
	}
	cmd.Flags().StringVar(&search, "search", "", tr(lang, "按名称、模板 ID、域名或协议筛选来源", "Filter sources by label, template ID, base URL, or protocol"))
	cmd.Flags().BoolVar(&unredacted, "unredacted", false, tr(lang, "忽略直播模式打码", "Disable livestream redaction"))
	return cmd
}

func sourceShowCommand(ctx *cliContext, lang Lang) *cobra.Command {
	var unredacted bool
	cmd := &cobra.Command{
		Use:   tr(lang, "show <来源ID>", "show <id>"),
		Short: tr(lang, "纯只读查看 API 来源快照与本地模型清单（零上游探测）", "Show a read-only local snapshot of one API source (zero upstream probes)"),
		Args:  exactArg("id"),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runSourceShow(cmd.Context(), ctx, args[0], unredacted)
		},
	}
	cmd.Flags().BoolVar(&unredacted, "unredacted", false, tr(lang, "忽略直播模式打码", "Disable livestream redaction"))
	return cmd
}

func sourceTemplatesCommand(ctx *cliContext, lang Lang) *cobra.Command {
	var refresh bool
	var search string
	cmd := &cobra.Command{
		Use:   "templates",
		Short: tr(lang, "浏览或刷新 models.dev 可反代提供商模板", "List or refresh proxyable models.dev provider templates"),
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runSourceTemplates(cmd.Context(), ctx, refresh, search)
		},
	}
	cmd.Flags().BoolVar(&refresh, "refresh", false, tr(lang, "强制从 models.dev 刷新最新模板目录", "Force refresh templates from models.dev"))
	cmd.Flags().StringVar(&search, "search", "", tr(lang, "按 ID、名称或地址搜索模板", "Filter templates by ID, name, or base URL"))
	return cmd
}

func sourceAddCommand(ctx *cliContext, lang Lang) *cobra.Command {
	var baseURL string
	var apiKeyStdin bool
	var apiKeyEnv string
	cmd := &cobra.Command{
		Use:   tr(lang, "add [<模板ID> | --url <BaseURL>]", "add [<template-id> | --url <base-url>]"),
		Short: tr(lang, "通过模板或自定义 Base URL 添加 API 来源（探测通过后保存）", "Add an API source from a template or custom Base URL (probes upstream before saving)"),
		Args:  maxOneArg("template-id"),
		RunE: func(cmd *cobra.Command, args []string) error {
			templateID := ""
			if len(args) == 1 {
				templateID = args[0]
			}
			return runSourceAdd(cmd.Context(), ctx, templateID, baseURL, cmd.Flags().Changed("url"), apiKeyStdin, apiKeyEnv, cmd.Flags().Changed("api-key-env"))
		},
	}
	cmd.Flags().StringVar(&baseURL, "url", "", tr(lang, "手动添加自定义上游的 Base URL", "Custom upstream Base URL"))
	cmd.Flags().BoolVar(&apiKeyStdin, "api-key-stdin", false, tr(lang, "从标准输入读取上游 API Key", "Read upstream API key from stdin"))
	cmd.Flags().StringVar(&apiKeyEnv, "api-key-env", "", tr(lang, "从指定环境变量读取上游 API Key", "Read upstream API key from the named environment variable"))
	return cmd
}

func sourceRefreshCommand(ctx *cliContext, lang Lang) *cobra.Command {
	return &cobra.Command{
		Use:   tr(lang, "refresh <来源ID>", "refresh <id>"),
		Short: tr(lang, "重新探测指定 API 来源的可用模型并热重载", "Re-probe upstream models for an API source and reload"),
		Args:  exactArg("id"),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runSourceRefresh(cmd.Context(), ctx, args[0])
		},
	}
}

func sourceRmCommand(ctx *cliContext, lang Lang) *cobra.Command {
	return &cobra.Command{
		Use:   tr(lang, "rm <来源ID>", "rm <id>"),
		Short: tr(lang, "删除指定自定义 API 来源（需确认或 --yes）", "Remove a custom API source (requires confirmation or --yes)"),
		Args:  exactArg("id"),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runSourceRm(cmd.Context(), ctx, args[0])
		},
	}
}

func isLivestreamRedacted(ctx *cliContext, unredacted bool) bool {
	if unredacted || ctx == nil {
		return false
	}
	paths, err := ctx.paths()
	if err != nil || strings.TrimSpace(paths.Root) == "" {
		return false
	}
	return desktop.ReadAppPrefs(paths.Root).Livestream
}

func apiSourceToDTO(src desktop.APISource, redact bool) SourceItemDTO {
	keyMask := src.KeyMask
	if redact && keyMask != "" {
		keyMask = "••••••••"
	}
	baseURL := src.BaseURL
	if strings.TrimSpace(baseURL) != "" {
		baseURL = redactSourceBaseURL(baseURL)
	}
	return SourceItemDTO{
		ID:         src.ID,
		TemplateID: src.TemplateID,
		Label:      src.Label,
		KeyMask:    keyMask,
		BaseURL:    baseURL,
		Protocol:   src.Protocol,
		ModelCount: src.ModelCount,
		UpdatedAt:  src.UpdatedAt,
	}
}

// redactSourceBaseURL strips query/fragment and redacts userinfo from an HTTP(S)
// API source URL while preserving valid API paths such as /v1 or /….
func redactSourceBaseURL(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	u, err := url.Parse(trimmed)
	if err != nil || u.Host == "" {
		return ""
	}
	scheme := strings.ToLower(strings.TrimSpace(u.Scheme))
	if scheme != "http" && scheme != "https" {
		return ""
	}
	if containsControlRune(u.Host) || containsControlRune(u.Path) {
		return ""
	}
	if u.User != nil {
		return scheme + "://[REDACTED]@" + u.Host + u.Path
	}
	return scheme + "://" + u.Host + u.Path
}

func sourceModelsToDTO(models []desktop.APISourceModel) []SourceModelDTO {
	if len(models) == 0 {
		return nil
	}
	out := make([]SourceModelDTO, 0, len(models))
	for _, m := range models {
		out = append(out, SourceModelDTO{
			ID:              m.ID,
			Name:            m.Name,
			ContextLimit:    m.ContextLimit,
			OutputLimit:     m.OutputLimit,
			Reasoning:       m.Reasoning,
			InputModalities: slices.Clone(m.InputModalities),
		})
	}
	return out
}

func runSourceList(reqCtx context.Context, ctx *cliContext, search string, unredacted bool) error {
	if reqCtx == nil {
		reqCtx = context.Background()
	}
	if reqCtx.Err() != nil {
		return interruptedError(reqCtx.Err())
	}
	b, err := ctx.resolveBackend(reqCtx, true)
	if err != nil {
		return err
	}
	sources, err := b.ListCustomSources(reqCtx, search)
	if err != nil {
		return err
	}
	redact := isLivestreamRedacted(ctx, unredacted)
	items := make([]SourceItemDTO, 0, len(sources))
	for _, src := range sources {
		items = append(items, apiSourceToDTO(src, redact))
	}
	if ctx.flags.jsonOut {
		return wrapWithOutcome(writeJSONOut(ctx.stdout, SourceListDTO{
			SchemaVersion: cliSchemaVersion,
			BackendMode:   b.Capabilities().Mode,
			Search:        strings.TrimSpace(search),
			Redacted:      redact,
			Sources:       items,
		}), OutcomeUnchanged)
	}
	lang := ctx.lang(false, "", false, "")
	if len(items) == 0 {
		_, err := fmt.Fprintln(ctx.stdout, tr(lang, "暂无自定义 API 来源。", "No custom API sources configured."))
		return wrapWithOutcome(err, OutcomeUnchanged)
	}
	if _, err := fmt.Fprintf(ctx.stdout, "%-16s  %-18s  %-10s  %-14s  %-6s  %s\n",
		"ID", "LABEL", "PROTOCOL", "KEY", "MODELS", "BASE URL"); err != nil {
		return wrapWithOutcome(err, OutcomeUnchanged)
	}
	for _, item := range items {
		if _, err := fmt.Fprintf(ctx.stdout, "%-16s  %-18s  %-10s  %-14s  %-6d  %s\n",
			termsafe.Line(item.ID),
			termsafe.Line(item.Label),
			termsafe.Line(item.Protocol),
			termsafe.Line(item.KeyMask),
			item.ModelCount,
			termsafe.Line(item.BaseURL),
		); err != nil {
			return wrapWithOutcome(err, OutcomeUnchanged)
		}
	}
	return nil
}

func runSourceShow(reqCtx context.Context, ctx *cliContext, id string, unredacted bool) error {
	if reqCtx == nil {
		reqCtx = context.Background()
	}
	if reqCtx.Err() != nil {
		return interruptedError(reqCtx.Err())
	}
	b, err := ctx.resolveBackend(reqCtx, true)
	if err != nil {
		return err
	}
	detail, err := b.ShowCustomSource(reqCtx, id)
	if err != nil {
		return err
	}
	redact := isLivestreamRedacted(ctx, unredacted)
	models := detail.Models
	if models == nil {
		models = []string{}
	}
	dto := SourceShowDTO{
		SchemaVersion: cliSchemaVersion,
		BackendMode:   b.Capabilities().Mode,
		Redacted:      redact,
		Source:        apiSourceToDTO(detail.Source, redact),
		Doc:           detail.Doc,
		Models:        models,
		ModelDetails:  sourceModelsToDTO(detail.ModelDetails),
	}
	if ctx.flags.jsonOut {
		return wrapWithOutcome(writeJSONOut(ctx.stdout, dto), OutcomeUnchanged)
	}
	lang := ctx.lang(false, "", false, "")
	rows := [][2]string{
		{"ID", termsafe.Line(dto.Source.ID)},
		{tr(lang, "名称", "Label"), termsafe.Line(dto.Source.Label)},
		{tr(lang, "协议", "Protocol"), termsafe.Line(dto.Source.Protocol)},
		{"Base URL", termsafe.Line(dto.Source.BaseURL)},
		{"API Key", termsafe.Line(dto.Source.KeyMask)},
	}
	if dto.Source.TemplateID != "" {
		rows = append(rows, [2]string{tr(lang, "模板 ID", "Template"), termsafe.Line(dto.Source.TemplateID)})
	}
	if dto.Source.UpdatedAt != "" {
		rows = append(rows, [2]string{tr(lang, "更新时间", "Updated"), termsafe.Line(dto.Source.UpdatedAt)})
	}
	if dto.Doc != "" {
		rows = append(rows, [2]string{tr(lang, "文档", "Docs"), termsafe.Line(dto.Doc)})
	}
	for _, r := range rows {
		if _, err := fmt.Fprintf(ctx.stdout, "%s  %s\n", padDisplayWidth(r[0]+":", 12), r[1]); err != nil {
			return wrapWithOutcome(err, OutcomeUnchanged)
		}
	}
	if _, err := fmt.Fprintf(ctx.stdout, "%s (%d):\n", tr(lang, "模型列表", "Models"), len(dto.Models)); err != nil {
		return wrapWithOutcome(err, OutcomeUnchanged)
	}
	for _, m := range dto.Models {
		if _, err := fmt.Fprintf(ctx.stdout, "  - %s\n", termsafe.Line(m)); err != nil {
			return wrapWithOutcome(err, OutcomeUnchanged)
		}
	}
	return nil
}

func runSourceTemplates(reqCtx context.Context, ctx *cliContext, refresh bool, search string) error {
	if reqCtx == nil {
		reqCtx = context.Background()
	}
	if reqCtx.Err() != nil {
		return interruptedError(reqCtx.Err())
	}
	b, err := ctx.resolveBackend(reqCtx, true)
	if err != nil {
		return err
	}
	templates, err := b.ListProviderTemplates(reqCtx, refresh, search)
	if err != nil {
		return err
	}
	items := make([]ProviderTemplateItemDTO, 0, len(templates))
	for _, tpl := range templates {
		items = append(items, ProviderTemplateItemDTO{
			ID:             tpl.ID,
			Name:           tpl.Name,
			BaseURL:        tpl.BaseURL,
			Doc:            tpl.Doc,
			KeyPlaceholder: tpl.KeyPlaceholder,
			ModelCount:     tpl.ModelCount,
		})
	}
	if ctx.flags.jsonOut {
		return wrapWithOutcome(writeJSONOut(ctx.stdout, ProviderTemplateListDTO{
			SchemaVersion: cliSchemaVersion,
			BackendMode:   b.Capabilities().Mode,
			Refreshed:     refresh,
			Search:        strings.TrimSpace(search),
			Templates:     items,
		}), OutcomeUnchanged)
	}
	lang := ctx.lang(false, "", false, "")
	if len(items) == 0 {
		_, err := fmt.Fprintln(ctx.stdout, tr(lang, "没有匹配的提供商模板。", "No matching provider templates found."))
		return wrapWithOutcome(err, OutcomeUnchanged)
	}
	if _, err := fmt.Fprintf(ctx.stdout, "%-20s  %-22s  %-6s  %s\n", "ID", "NAME", "MODELS", "BASE URL"); err != nil {
		return wrapWithOutcome(err, OutcomeUnchanged)
	}
	for _, item := range items {
		if _, err := fmt.Fprintf(ctx.stdout, "%-20s  %-22s  %-6d  %s\n",
			termsafe.Line(item.ID),
			termsafe.Line(item.Name),
			item.ModelCount,
			termsafe.Line(item.BaseURL),
		); err != nil {
			return wrapWithOutcome(err, OutcomeUnchanged)
		}
	}
	return nil
}

func runSourceAdd(reqCtx context.Context, ctx *cliContext, templateID, baseURL string, urlChanged, apiKeyStdin bool, apiKeyEnv string, apiKeyEnvSet bool) error {
	if reqCtx == nil {
		reqCtx = context.Background()
	}
	if reqCtx.Err() != nil {
		return interruptedError(reqCtx.Err())
	}
	templateID = strings.TrimSpace(templateID)
	if templateID != "" && urlChanged {
		return usageError("conflicting_flags", map[string]string{
			"flag":  "<template-id>",
			"other": "--url",
		}, nil)
	}
	if templateID == "" && !urlChanged {
		return usageError("missing_source_target", nil, nil)
	}
	if urlChanged {
		if strings.TrimSpace(baseURL) == "" {
			return usageError("empty_flag", map[string]string{"flag": "--url"}, nil)
		}
		if _, err := desktop.NormalizeCustomBaseURL(baseURL); err != nil {
			return wrapWithOutcome(err, OutcomeUnchanged)
		}
	}
	secretOpts := secretInputOptions{
		StdinFlag:  "--api-key-stdin",
		EnvFlag:    "--api-key-env",
		FromStdin:  apiKeyStdin,
		EnvVarName: apiKeyEnv,
		EnvFlagSet: apiKeyEnvSet,
		Required:   true,
		PromptZH:   "请输入上游 API Key: ",
		PromptEN:   "Enter upstream API key: ",
	}
	if err := validateSecretInputFlags(secretOpts); err != nil {
		return err
	}
	lang := ctx.lang(false, "", false, "")
	apiKey, _, err := readSecretInput(reqCtx, ctx, lang, secretOpts)
	if err != nil {
		return err
	}

	b, err := ctx.resolveBackend(reqCtx, true)
	if err != nil {
		return err
	}
	var src desktop.APISource
	if templateID != "" {
		src, err = b.AddTemplateSource(reqCtx, templateID, apiKey)
	} else {
		src, err = b.AddCustomSource(reqCtx, apiKey, baseURL)
	}
	if err != nil {
		return err
	}
	item := apiSourceToDTO(src, false)
	if ctx.flags.jsonOut {
		return wrapPostMutationOutputError(writeJSONOut(ctx.stdout, SourceMutationDTO{
			SchemaVersion: cliSchemaVersion,
			Action:        "add",
			BackendMode:   b.Capabilities().Mode,
			Source:        item,
		}), OutcomeApplied)
	}
	_, err = fmt.Fprintln(ctx.stdout, tr(lang,
		fmt.Sprintf("已添加 API 来源 %s（id=%s，协议=%s，模型=%d，密钥=%s）。",
			termsafe.Line(item.Label), termsafe.Line(item.ID), termsafe.Line(item.Protocol), item.ModelCount, termsafe.Line(item.KeyMask)),
		fmt.Sprintf("Added API source %s (id=%s, protocol=%s, models=%d, key=%s).",
			termsafe.Line(item.Label), termsafe.Line(item.ID), termsafe.Line(item.Protocol), item.ModelCount, termsafe.Line(item.KeyMask)),
	))
	return wrapPostMutationOutputError(err, OutcomeApplied)
}

func runSourceRefresh(reqCtx context.Context, ctx *cliContext, id string) error {
	if reqCtx == nil {
		reqCtx = context.Background()
	}
	if reqCtx.Err() != nil {
		return interruptedError(reqCtx.Err())
	}
	b, err := ctx.resolveBackend(reqCtx, true)
	if err != nil {
		return err
	}
	src, err := b.RefreshCustomSource(reqCtx, id)
	if err != nil {
		return err
	}
	item := apiSourceToDTO(src, false)
	if ctx.flags.jsonOut {
		return wrapPostMutationOutputError(writeJSONOut(ctx.stdout, SourceMutationDTO{
			SchemaVersion: cliSchemaVersion,
			Action:        "refresh",
			BackendMode:   b.Capabilities().Mode,
			Source:        item,
		}), OutcomeApplied)
	}
	lang := ctx.lang(false, "", false, "")
	_, err = fmt.Fprintln(ctx.stdout, tr(lang,
		fmt.Sprintf("已刷新 API 来源 %s（id=%s，模型=%d）。",
			termsafe.Line(item.Label), termsafe.Line(item.ID), item.ModelCount),
		fmt.Sprintf("Refreshed API source %s (id=%s, models=%d).",
			termsafe.Line(item.Label), termsafe.Line(item.ID), item.ModelCount),
	))
	return wrapPostMutationOutputError(err, OutcomeApplied)
}

func runSourceRm(reqCtx context.Context, ctx *cliContext, id string) error {
	if reqCtx == nil {
		reqCtx = context.Background()
	}
	if reqCtx.Err() != nil {
		return interruptedError(reqCtx.Err())
	}
	if err := requireInteractiveOrYes(ctx, "source rm"); err != nil {
		return err
	}
	lang := ctx.lang(false, "", false, "")
	if !ctx.flags.yes {
		summary := tr(lang,
			fmt.Sprintf("即将删除自定义 API 来源 %s 及其注册模型。", termsafe.Line(id)),
			fmt.Sprintf("This will remove custom API source %s and its registered models.", termsafe.Line(id)),
		)
		if err := requireConfirmation(reqCtx, ctx, lang, "source rm", summary); err != nil {
			return err
		}
	}
	b, err := ctx.resolveBackend(reqCtx, true)
	if err != nil {
		return err
	}
	if err := b.DeleteCustomSource(reqCtx, id); err != nil {
		return err
	}
	cleanID := strings.TrimSpace(id)
	if ctx.flags.jsonOut {
		return wrapPostMutationOutputError(writeJSONOut(ctx.stdout, SourceDeleteDTO{
			SchemaVersion: cliSchemaVersion,
			Action:        "rm",
			BackendMode:   b.Capabilities().Mode,
			ID:            cleanID,
			Deleted:       true,
		}), OutcomeApplied)
	}
	_, err = fmt.Fprintln(ctx.stdout, tr(lang,
		fmt.Sprintf("已删除 API 来源 %s。", termsafe.Line(cleanID)),
		fmt.Sprintf("Deleted API source %s.", termsafe.Line(cleanID)),
	))
	return wrapPostMutationOutputError(err, OutcomeApplied)
}
