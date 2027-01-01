package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"akproxy/internal/desktop"
	"akproxy/internal/termsafe"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/config"
	"github.com/spf13/cobra"
)

func settingCommand(ctx *cliContext, lang Lang) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "setting",
		Aliases: []string{"settings", "config"},
		Short:   tr(lang, "查看、修改或校验应用核心设置", "Inspect, update, reset, or validate application settings"),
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
			return wrapWithOutcome(cmd.Help(), OutcomeUnchanged)
		},
	}
	cmd.AddCommand(
		settingListCommand(ctx, lang),
		settingGetCommand(ctx, lang),
		settingSetCommand(ctx, lang),
		settingResetCommand(ctx, lang),
		settingValidateCommand(ctx, lang),
	)
	return cmd
}

func settingListCommand(ctx *cliContext, lang Lang) *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: tr(lang, "列出全部 9 项核心设置及其当前值与默认值", "List all 9 canonical settings with current values and defaults"),
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runSettingList(cmd.Context(), ctx)
		},
	}
}

func settingGetCommand(ctx *cliContext, lang Lang) *cobra.Command {
	return &cobra.Command{
		Use:   tr(lang, "get <设置键>", "get <key>"),
		Short: tr(lang, "读取单个核心设置项的当前值", "Get the current value of one canonical setting"),
		Args:  exactArg("key"),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runSettingGet(cmd.Context(), ctx, args[0])
		},
	}
}

func settingSetCommand(ctx *cliContext, lang Lang) *cobra.Command {
	return &cobra.Command{
		Use:   tr(lang, "set <键=值>... | <键> <值>", "set <key=value>... | <key> <value>"),
		Short: tr(lang, "更新一个或多个核心设置项（全部先校验再落盘）", "Set one or more canonical settings (validated upfront before writing)"),
		Args:  cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runSettingSet(cmd.Context(), ctx, args)
		},
	}
}

func settingResetCommand(ctx *cliContext, lang Lang) *cobra.Command {
	return &cobra.Command{
		Use:   tr(lang, "reset <设置键>", "reset <key>"),
		Short: tr(lang, "将指定核心设置项恢复为默认值", "Reset one canonical setting to its default value"),
		Args:  exactArg("key"),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runSettingReset(cmd.Context(), ctx, args[0])
		},
	}
}

func settingValueToDTO(v desktop.SettingValue) SettingItemDTO {
	return SettingItemDTO{
		Key:             v.Key,
		Value:           v.Value,
		Default:         v.Default,
		IsDefault:       v.IsDefault,
		Store:           v.Store,
		Type:            v.Type,
		Choices:         slices.Clone(v.Choices),
		RequiresRestart: v.RequiresRestart,
		Redacted:        v.Redacted,
	}
}

func settingValuesToDTO(vals []desktop.SettingValue) []SettingItemDTO {
	out := make([]SettingItemDTO, 0, len(vals))
	for _, v := range vals {
		out = append(out, settingValueToDTO(v))
	}
	return out
}

func runSettingList(reqCtx context.Context, ctx *cliContext) error {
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
	vals, err := b.ListSettings(reqCtx)
	if err != nil {
		return err
	}
	items := settingValuesToDTO(vals)
	if ctx.flags.jsonOut {
		return wrapWithOutcome(writeJSONOut(ctx.stdout, SettingsListDTO{
			SchemaVersion: cliSchemaVersion,
			BackendMode:   b.Capabilities().Mode,
			Settings:      items,
		}), OutcomeUnchanged)
	}
	lang := ctx.lang(false, "", false, "")
	if _, err := fmt.Fprintf(ctx.stdout, "%-26s  %-22s  %-14s  %s\n",
		tr(lang, "KEY", "KEY"),
		tr(lang, "VALUE", "VALUE"),
		tr(lang, "DEFAULT", "DEFAULT"),
		tr(lang, "TYPE / CHOICES", "TYPE / CHOICES"),
	); err != nil {
		return wrapWithOutcome(err, OutcomeUnchanged)
	}
	for _, item := range items {
		typeInfo := item.Type
		if len(item.Choices) > 0 {
			typeInfo = strings.Join(item.Choices, "|")
		}
		var tags []string
		if item.RequiresRestart {
			tags = append(tags, tr(lang, "需重启监听", "restart"))
		}
		if item.Redacted {
			tags = append(tags, tr(lang, "已脱敏", "redacted"))
		}
		if len(tags) > 0 {
			typeInfo += " (" + strings.Join(tags, ", ") + ")"
		}
		if _, err := fmt.Fprintf(ctx.stdout, "%-26s  %-22s  %-14s  %s\n",
			termsafe.Line(item.Key),
			termsafe.Line(item.Value),
			termsafe.Line(item.Default),
			termsafe.Line(typeInfo),
		); err != nil {
			return wrapWithOutcome(err, OutcomeUnchanged)
		}
	}
	return nil
}

func runSettingGet(reqCtx context.Context, ctx *cliContext, rawKey string) error {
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
	val, err := b.GetSetting(reqCtx, rawKey)
	if err != nil {
		return err
	}
	item := settingValueToDTO(val)
	if ctx.flags.jsonOut {
		return wrapWithOutcome(writeJSONOut(ctx.stdout, SettingGetDTO{
			SchemaVersion: cliSchemaVersion,
			BackendMode:   b.Capabilities().Mode,
			Setting:       item,
		}), OutcomeUnchanged)
	}
	_, err = fmt.Fprintln(ctx.stdout, termsafe.Line(item.Value))
	return wrapWithOutcome(err, OutcomeUnchanged)
}

func parseSettingSetArgs(args []string) (map[string]string, error) {
	if len(args) == 0 {
		return nil, usageError("missing_arg", map[string]string{"what": "key=value"}, nil)
	}

	// Single "<key> <value>" pair form when len==2 and first arg has no '='.
	if len(args) == 2 && !strings.Contains(args[0], "=") {
		if err := notFlag(args[0], "key"); err != nil {
			return nil, err
		}
		if err := notFlag(args[1], "value"); err != nil {
			return nil, err
		}
		k := strings.TrimSpace(args[0])
		if k == "" {
			return nil, usageError("missing_arg", map[string]string{"what": "key"}, nil)
		}
		return map[string]string{k: args[1]}, nil
	}

	updates := make(map[string]string, len(args))
	for _, arg := range args {
		if err := notFlag(arg, "key=value"); err != nil {
			return nil, err
		}
		eq := strings.IndexByte(arg, '=')
		if eq < 0 {
			if len(args) == 1 {
				return nil, usageError("missing_setting_value", map[string]string{"key": safeScalarFlagValue(arg)}, nil)
			}
			return nil, usageError("invalid_setting_pair", nil, nil)
		}
		k := strings.TrimSpace(arg[:eq])
		v := arg[eq+1:]
		if k == "" {
			return nil, usageError("invalid_setting_pair", nil, nil)
		}
		if _, dup := updates[k]; dup {
			return nil, usageError("duplicate_setting_key", map[string]string{"key": safeScalarFlagValue(k)}, nil)
		}
		updates[k] = v
	}
	return updates, nil
}

func runSettingSet(reqCtx context.Context, ctx *cliContext, args []string) error {
	if reqCtx == nil {
		reqCtx = context.Background()
	}
	if reqCtx.Err() != nil {
		return interruptedError(reqCtx.Err())
	}
	updates, err := parseSettingSetArgs(args)
	if err != nil {
		return err
	}
	b, err := ctx.resolveBackend(reqCtx, true)
	if err != nil {
		return err
	}
	res, err := b.ApplySettings(reqCtx, updates)
	if err != nil {
		return err
	}
	return renderSettingsApply(ctx, "set", b.Capabilities().Mode, res)
}

func runSettingReset(reqCtx context.Context, ctx *cliContext, rawKey string) error {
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
	res, err := b.ResetSetting(reqCtx, rawKey)
	if err != nil {
		return err
	}
	return renderSettingsApply(ctx, "reset", b.Capabilities().Mode, res)
}

func renderSettingsApply(ctx *cliContext, action string, mode BackendMode, res desktop.SettingsApplyResult) error {
	changed := res.ChangedKeys
	if changed == nil {
		changed = []string{}
	}
	outcome := parseDesktopOutcome(res.Outcome, OutcomeApplied)
	outOutcome := outcome
	if len(changed) == 0 {
		outcome = OutcomeUnchanged
		outOutcome = OutcomeUnchanged
	}
	dto := SettingsApplyDTO{
		SchemaVersion: cliSchemaVersion,
		Action:        action,
		BackendMode:   mode,
		ChangedKeys:   changed,
		Restarted:     res.Restarted,
		Outcome:       outcome,
		Settings:      settingValuesToDTO(res.Values),
	}
	if ctx.flags.jsonOut {
		return wrapPostMutationOutputError(writeJSONOut(ctx.stdout, dto), outOutcome)
	}
	lang := ctx.lang(false, "", false, "")
	if len(changed) == 0 {
		_, err := fmt.Fprintln(ctx.stdout, tr(lang, "设置未发生变化。", "No settings changed."))
		return wrapPostMutationOutputError(err, OutcomeUnchanged)
	}
	valByKey := make(map[string]SettingItemDTO, len(dto.Settings))
	for _, s := range dto.Settings {
		valByKey[s.Key] = s
	}
	for _, k := range changed {
		val := ""
		if item, ok := valByKey[k]; ok {
			val = item.Value
		}
		if _, err := fmt.Fprintf(ctx.stdout, "%s = %s\n", termsafe.Line(k), termsafe.Line(val)); err != nil {
			return wrapPostMutationOutputError(err, outOutcome)
		}
	}
	if dto.Restarted {
		if _, err := fmt.Fprintln(ctx.stdout, tr(lang, "已平滑重启本机代理监听使变更生效。", "Restarted local proxy listener to apply listen settings.")); err != nil {
			return wrapPostMutationOutputError(err, outOutcome)
		}
	}
	return nil
}

func settingValidateCommand(ctx *cliContext, lang Lang) *cobra.Command {
	return &cobra.Command{
		Use:   "validate",
		Short: tr(lang, "纯只读校验配置文件与状态文件完整性", "Validate config and profile files read-only"),
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runSettingValidate(cmd.Context(), ctx)
		},
	}
}

func runSettingValidate(reqCtx context.Context, ctx *cliContext) error {
	if reqCtx == nil {
		reqCtx = context.Background()
	}
	if reqCtx.Err() != nil {
		return interruptedError(reqCtx.Err())
	}
	lang := ctx.lang(false, "", false, "")
	dto, err := ctx.backend().ValidateSettings(reqCtx, lang)
	if err != nil {
		return err
	}
	if ctx.flags.jsonOut {
		if err := writeJSONOut(ctx.stdout, dto); err != nil {
			return wrapWithOutcome(err, OutcomeUnchanged)
		}
	} else {
		for _, f := range dto.Files {
			badge := formatCheckBadge(f.Status)
			if _, err := fmt.Fprintf(ctx.stdout, "%s  %-18s  %s\n", badge, termsafe.Line(f.File), termsafe.Line(f.Message)); err != nil {
				return wrapWithOutcome(err, OutcomeUnchanged)
			}
			if ctx.flags.verbose && f.Detail != "" {
				if _, err := fmt.Fprintf(ctx.stdout, "        %s %s\n", tr(lang, "详情:", "detail:"), termsafe.Line(f.Detail)); err != nil {
					return wrapWithOutcome(err, OutcomeUnchanged)
				}
			}
		}
	}
	if !dto.Valid {
		return silentExitError{code: 1}
	}
	return nil
}

func buildSettingsValidation(paths desktop.Paths, lang Lang) SettingsValidateDTO {
	dto := SettingsValidateDTO{
		SchemaVersion: cliSchemaVersion,
		ConfigDir:     paths.Root,
		Valid:         true,
		Files:         make([]FileValidationDTO, 0, 5),
	}

	// 1. config.yaml (required for initialized profile)
	cfgResult, cfg := validateConfigYAMLFile(paths, lang)
	dto.Initialized = cfg != nil && cfgResult.Valid
	dto.Files = append(dto.Files, cfgResult)

	// 2. sources.json (optional; pure read-only v1/v2 decode)
	sourcesResult, _ := validateSourcesFile(paths, lang)
	dto.Files = append(dto.Files, sourcesResult)

	// 3. app.json (optional)
	dto.Files = append(dto.Files, validateAppJSONFile(paths.Root, lang))

	// 4. client_keys.json (optional)
	dto.Files = append(dto.Files, validateClientKeysJSONFile(paths.Root, lang))

	// 5. cli.json (optional)
	dto.Files = append(dto.Files, validateCLIJSONFile(paths.Root, lang))

	for _, f := range dto.Files {
		if !f.Valid {
			dto.Valid = false
			break
		}
	}
	return dto
}

func validateConfigYAMLFile(paths desktop.Paths, lang Lang) (FileValidationDTO, *config.Config) {
	item := FileValidationDTO{
		File: "config.yaml",
		Path: paths.Config,
	}
	info, err := os.Stat(paths.Config)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			item.Exists = false
			item.Valid = false
			item.Status = CheckFail
			item.Code = string(ErrCodeConfigNotInitialized)
			item.Message = tr(lang, "配置文件不存在（尚未初始化）", "Configuration file does not exist (not initialized)")
			return item, nil
		}
		appErr := desktop.WrapAppError(desktop.ErrCodeConfigRead, "", "", nil, err)
		item.Exists = true
		item.Valid = false
		item.Status = CheckFail
		item.Code = string(appErr.Code)
		item.Message = formatErrorMessage(appErr, lang)
		item.Detail = sanitizeErrorDetail(appErr.Detail, item.Message)
		return item, nil
	}
	if info.IsDir() {
		item.Exists = true
		item.Valid = false
		item.Status = CheckFail
		item.Code = string(desktop.ErrCodeConfigRead)
		item.Message = tr(lang, "config.yaml 是目录而非文件", "config.yaml is a directory, not a regular file")
		return item, nil
	}
	item.Exists = true

	cfg, err := desktop.ReadConfigQuiet(paths.Config)
	if err != nil {
		appErr := desktop.ClassifyError(err)
		item.Valid = false
		item.Status = CheckFail
		item.Code = string(appErr.Code)
		item.Message = formatErrorMessage(appErr, lang)
		item.Detail = sanitizeErrorDetail(appErr.Detail, item.Message)
		return item, nil
	}

	// Semantic invariants matching desktop startup & service rules.
	if err := desktop.ValidateSavedConfig(cfg, paths.Auth); err != nil {
		appErr := desktop.ClassifyError(err)
		item.Valid = false
		item.Status = CheckFail
		item.Code = string(appErr.Code)
		item.Message = formatErrorMessage(appErr, lang)
		item.Detail = sanitizeErrorDetail(appErr.Detail, item.Message)
		return item, cfg
	}

	item.Valid = true
	item.Status = CheckOK
	item.Message = tr(lang, "有效", "Valid")
	return item, cfg
}

func validateSourcesFile(paths desktop.Paths, lang Lang) (FileValidationDTO, desktop.SourcesReadOnlySnapshot) {
	path := filepath.Join(paths.Root, "sources.json")
	item := FileValidationDTO{
		File: "sources.json",
		Path: path,
	}
	snap, err := desktop.ReadSourcesSnapshot(paths)
	item.Exists = snap.Present
	if err != nil {
		appErr := desktop.ClassifyError(err)
		item.Valid = false
		item.Status = CheckFail
		item.Code = string(appErr.Code)
		item.Message = formatErrorMessage(appErr, lang)
		item.Detail = sanitizeErrorDetail(appErr.Detail, item.Message)
		return item, snap
	}
	if !snap.Present {
		item.Valid = true
		item.Status = CheckOK
		item.Message = tr(lang, "未创建（可选）", "Not present (optional)")
		return item, snap
	}
	if snap.LegacyV1 {
		item.Valid = true
		item.Status = CheckWarn
		item.Message = tr(lang,
			fmt.Sprintf("遗留 v1 格式（已纯只读解码，%d 个来源）", snap.TotalCount),
			fmt.Sprintf("Legacy v1 format (decoded read-only, %d sources)", snap.TotalCount),
		)
		return item, snap
	}
	item.Valid = true
	item.Status = CheckOK
	item.Message = tr(lang,
		fmt.Sprintf("有效 v2（%d 个来源）", snap.TotalCount),
		fmt.Sprintf("Valid v2 (%d sources)", snap.TotalCount),
	)
	return item, snap
}

func validateAppJSONFile(root string, lang Lang) FileValidationDTO {
	path := filepath.Join(root, "app.json")
	item := FileValidationDTO{
		File: "app.json",
		Path: path,
	}
	present, _, err := desktop.ValidateAppPrefsFile(root)
	item.Exists = present
	if err != nil {
		appErr := desktop.ClassifyError(err)
		item.Valid = false
		item.Status = CheckFail
		item.Code = string(appErr.Code)
		item.Message = formatErrorMessage(appErr, lang)
		item.Detail = sanitizeErrorDetail(appErr.Detail, item.Message)
		return item
	}
	item.Valid = true
	item.Status = CheckOK
	if !present {
		item.Message = tr(lang, "未创建（可选）", "Not present (optional)")
	} else {
		item.Message = tr(lang, "有效", "Valid")
	}
	return item
}

func validateClientKeysJSONFile(root string, lang Lang) FileValidationDTO {
	path := filepath.Join(root, "client_keys.json")
	item := FileValidationDTO{
		File: "client_keys.json",
		Path: path,
	}
	present, count, err := desktop.ValidateClientKeysFile(root)
	item.Exists = present
	if err != nil {
		appErr := desktop.ClassifyError(err)
		item.Valid = false
		item.Status = CheckFail
		item.Code = string(appErr.Code)
		item.Message = formatErrorMessage(appErr, lang)
		item.Detail = sanitizeErrorDetail(appErr.Detail, item.Message)
		return item
	}
	item.Valid = true
	item.Status = CheckOK
	if !present {
		item.Message = tr(lang, "未创建（可选）", "Not present (optional)")
	} else {
		item.Message = tr(lang,
			fmt.Sprintf("有效（%d 条密钥元数据）", count),
			fmt.Sprintf("Valid (%d key metadata entries)", count),
		)
	}
	return item
}

func validateCLIJSONFile(root string, lang Lang) FileValidationDTO {
	path := filepath.Join(root, "cli.json")
	item := FileValidationDTO{
		File: "cli.json",
		Path: path,
	}
	exists, valid, modelID, err := validateCLIJSONReadOnly(root)
	item.Exists = exists
	if !valid {
		appErr := desktop.WrapAppError(desktop.ErrCodeConfigRead, "", "", map[string]string{"resource": "model"}, err)
		item.Valid = false
		item.Status = CheckFail
		item.Code = string(appErr.Code)
		item.Message = formatErrorMessage(appErr, lang)
		item.Detail = sanitizeErrorDetail(appErr.Detail, item.Message)
		return item
	}
	item.Valid = true
	item.Status = CheckOK
	if !exists {
		item.Message = tr(lang, "未创建（可选）", "Not present (optional)")
	} else if modelID != "" {
		item.Message = tr(lang,
			fmt.Sprintf("有效（默认模型: %s）", termsafe.Line(modelID)),
			fmt.Sprintf("Valid (default model: %s)", termsafe.Line(modelID)),
		)
	} else {
		item.Message = tr(lang, "有效（未设置默认模型）", "Valid (no default model set)")
	}
	return item
}

func formatCheckBadge(status DoctorCheckStatus) string {
	switch status {
	case CheckOK:
		return "[OK]  "
	case CheckWarn:
		return "[WARN]"
	case CheckFail:
		return "[FAIL]"
	case CheckSkipped:
		return "[SKIP]"
	default:
		return "[----]"
	}
}
