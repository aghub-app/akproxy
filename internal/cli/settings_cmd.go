package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"akproxy/internal/desktop"
	"akproxy/internal/termsafe"
	"github.com/spf13/cobra"
)

func settingCommand(ctx *cliContext, lang Lang) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "setting",
		Aliases: []string{"settings", "config"},
		Short:   tr(lang, "检查或管理应用配置", "Inspect or validate application settings"),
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
		settingValidateCommand(ctx, lang),
	)
	return cmd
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
	cfgResult, initialized := validateConfigYAMLFile(paths, lang)
	dto.Initialized = initialized
	dto.Files = append(dto.Files, cfgResult)

	// 2. sources.json (optional; pure read-only v1/v2 decode)
	dto.Files = append(dto.Files, validateSourcesFile(paths, lang))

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

func validateConfigYAMLFile(paths desktop.Paths, lang Lang) (FileValidationDTO, bool) {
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
			return item, false
		}
		appErr := desktop.WrapAppError(desktop.ErrCodeConfigRead, "", "", nil, err)
		item.Exists = true
		item.Valid = false
		item.Status = CheckFail
		item.Code = string(appErr.Code)
		item.Message = formatErrorMessage(appErr, lang)
		item.Detail = sanitizeErrorDetail(appErr.Detail, item.Message)
		return item, false
	}
	if info.IsDir() {
		item.Exists = true
		item.Valid = false
		item.Status = CheckFail
		item.Code = string(desktop.ErrCodeConfigRead)
		item.Message = tr(lang, "config.yaml 是目录而非文件", "config.yaml is a directory, not a regular file")
		return item, false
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
		return item, false
	}

	// Semantic invariants matching desktop startup & service rules.
	if err := desktop.ValidateSavedConfig(cfg, paths.Auth); err != nil {
		appErr := desktop.ClassifyError(err)
		item.Valid = false
		item.Status = CheckFail
		item.Code = string(appErr.Code)
		item.Message = formatErrorMessage(appErr, lang)
		item.Detail = sanitizeErrorDetail(appErr.Detail, item.Message)
		return item, false
	}

	item.Valid = true
	item.Status = CheckOK
	item.Message = tr(lang, "有效", "Valid")
	return item, true
}

func validateSourcesFile(paths desktop.Paths, lang Lang) FileValidationDTO {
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
		return item
	}
	if !snap.Present {
		item.Valid = true
		item.Status = CheckOK
		item.Message = tr(lang, "未创建（可选）", "Not present (optional)")
		return item
	}
	if snap.LegacyV1 {
		item.Valid = true
		item.Status = CheckWarn
		item.Message = tr(lang,
			fmt.Sprintf("遗留 v1 格式（已纯只读解码，%d 个来源）", snap.TotalCount),
			fmt.Sprintf("Legacy v1 format (decoded read-only, %d sources)", snap.TotalCount),
		)
		return item
	}
	item.Valid = true
	item.Status = CheckOK
	item.Message = tr(lang,
		fmt.Sprintf("有效 v2（%d 个来源）", snap.TotalCount),
		fmt.Sprintf("Valid v2 (%d sources)", snap.TotalCount),
	)
	return item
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
