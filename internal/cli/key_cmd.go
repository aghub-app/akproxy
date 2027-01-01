package cli

import (
	"context"
	"fmt"
	"strings"

	"akproxy/internal/desktop"
	"akproxy/internal/termsafe"
	"github.com/spf13/cobra"
)

func keyCommand(ctx *cliContext, lang Lang) *cobra.Command {
	var reveal bool
	cmd := &cobra.Command{
		Use:   "key",
		Short: tr(lang, "管理客户端 API 密钥", "Manage client API keys"),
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
			return runKeyList(cmd.Context(), ctx, reveal)
		},
	}
	cmd.Flags().BoolVar(&reveal, "reveal", false, tr(lang, "显示明文客户端密钥（默认打码）", "Reveal plaintext client API keys (masked by default)"))
	cmd.AddCommand(
		keyListCommand(ctx, lang),
		keyAddCommand(ctx, lang),
		keyLabelCommand(ctx, lang),
		keyRotateCommand(ctx, lang),
		keyRmCommand(ctx, lang),
	)
	return cmd
}

func keysCommand(ctx *cliContext, lang Lang) *cobra.Command {
	var reveal bool
	cmd := &cobra.Command{
		Use:   "keys",
		Short: tr(lang, "列出客户端 API 密钥（等同于 key list）", "List client API keys (shortcut for key list)"),
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runKeyList(cmd.Context(), ctx, reveal)
		},
	}
	cmd.Flags().BoolVar(&reveal, "reveal", false, tr(lang, "显示明文客户端密钥（默认打码）", "Reveal plaintext client API keys (masked by default)"))
	return cmd
}

func keyListCommand(ctx *cliContext, lang Lang) *cobra.Command {
	var reveal bool
	cmd := &cobra.Command{
		Use:   "list",
		Short: tr(lang, "列出全部客户端 API 密钥（默认脱敏）", "List all client API keys (masked by default)"),
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runKeyList(cmd.Context(), ctx, reveal)
		},
	}
	cmd.Flags().BoolVar(&reveal, "reveal", false, tr(lang, "显示明文客户端密钥（默认打码）", "Reveal plaintext client API keys (masked by default)"))
	return cmd
}

func keyAddCommand(ctx *cliContext, lang Lang) *cobra.Command {
	var label string
	var valueStdin bool
	var valueEnv string
	cmd := &cobra.Command{
		Use:   "add",
		Short: tr(lang, "新增客户端 API 密钥（未指定值时自动生成）", "Add a client API key (auto-generates sk-<48hex> when omitted)"),
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runKeyAdd(cmd.Context(), ctx, label, cmd.Flags().Changed("label"), valueStdin, valueEnv, cmd.Flags().Changed("value-env"))
		},
	}
	cmd.Flags().StringVar(&label, "label", "", tr(lang, "为新密钥设置易记标签", "Optional label for the new client key"))
	cmd.Flags().BoolVar(&valueStdin, "value-stdin", false, tr(lang, "从标准输入读取自定义密钥值", "Read custom key value from stdin"))
	cmd.Flags().StringVar(&valueEnv, "value-env", "", tr(lang, "从指定环境变量读取自定义密钥值", "Read custom key value from the named environment variable"))
	return cmd
}

func keyLabelCommand(ctx *cliContext, lang Lang) *cobra.Command {
	var clear bool
	cmd := &cobra.Command{
		Use:   tr(lang, "label <稳定标识> [<标签> | --clear]", "label <stable-ref> [<label> | --clear]"),
		Short: tr(lang, "为指定客户端密钥设置或清除标签（须使用 sha256 前缀或唯一标签）", "Set or clear a client key's label (requires stable sha256 prefix or unique label)"),
		Args:  cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runKeyLabel(cmd.Context(), ctx, args, clear)
		},
	}
	cmd.Flags().BoolVar(&clear, "clear", false, tr(lang, "清除该密钥的已有标签", "Clear the existing label on this key"))
	return cmd
}

func keyRotateCommand(ctx *cliContext, lang Lang) *cobra.Command {
	return &cobra.Command{
		Use:   tr(lang, "rotate <稳定标识>", "rotate <stable-ref>"),
		Short: tr(lang, "轮换指定客户端密钥并保留原标签（需确认或 --yes）", "Rotate a client key in place while keeping its label (requires confirmation or --yes)"),
		Args:  exactArg("stable-ref"),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runKeyRotate(cmd.Context(), ctx, args[0])
		},
	}
}

func keyRmCommand(ctx *cliContext, lang Lang) *cobra.Command {
	return &cobra.Command{
		Use:   tr(lang, "rm <稳定标识>", "rm <stable-ref>"),
		Short: tr(lang, "删除指定客户端密钥（至少保留一把，需确认或 --yes）", "Delete a client key (keeps at least one key; requires confirmation or --yes)"),
		Args:  exactArg("stable-ref"),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runKeyRm(cmd.Context(), ctx, args[0])
		},
	}
}

func clientKeyRecordToDTO(rec desktop.ClientKeyRecord, includePlain bool) ClientKeyItemDTO {
	dto := ClientKeyItemDTO{
		Index:     rec.Index,
		ID:        rec.ID,
		Label:     rec.Label,
		KeyMask:   sanitizeKeyMaskForCLI(rec),
		CreatedAt: rec.CreatedAt,
	}
	if includePlain {
		dto.APIKey = rec.PlainKey
	}
	return dto
}

func runKeyList(reqCtx context.Context, ctx *cliContext, reveal bool) error {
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
	records, err := b.ListClientKeys(reqCtx, reveal)
	if err != nil {
		return err
	}
	items := make([]ClientKeyItemDTO, 0, len(records))
	for _, rec := range records {
		items = append(items, clientKeyRecordToDTO(rec, reveal))
	}
	if ctx.flags.jsonOut {
		return wrapWithOutcome(writeJSONOut(ctx.stdout, ClientKeyListDTO{
			SchemaVersion: cliSchemaVersion,
			BackendMode:   b.Capabilities().Mode,
			Revealed:      reveal,
			Keys:          items,
		}), OutcomeUnchanged)
	}
	lang := ctx.lang(false, "", false, "")
	if len(items) == 0 {
		_, err := fmt.Fprintln(ctx.stdout, tr(lang, "暂无客户端密钥。", "No client API keys configured."))
		return wrapWithOutcome(err, OutcomeUnchanged)
	}
	if _, err := fmt.Fprintf(ctx.stdout, "%-5s  %-10s  %-16s  %-22s  %s\n",
		"INDEX", "ID", "LABEL", "KEY", "CREATED"); err != nil {
		return wrapWithOutcome(err, OutcomeUnchanged)
	}
	for _, item := range items {
		label := "-"
		if item.Label != "" {
			label = termsafe.Line(item.Label)
		}
		keyDisplay := termsafe.Line(item.KeyMask)
		if reveal && item.APIKey != "" {
			keyDisplay = termsafe.Line(item.APIKey)
		}
		created := "-"
		if item.CreatedAt != "" {
			created = termsafe.Line(item.CreatedAt)
		}
		if _, err := fmt.Fprintf(ctx.stdout, "%-5d  %-10s  %-16s  %-22s  %s\n",
			item.Index, termsafe.Line(item.ID), label, keyDisplay, created); err != nil {
			return wrapWithOutcome(err, OutcomeUnchanged)
		}
	}
	return nil
}

func runKeyAdd(reqCtx context.Context, ctx *cliContext, label string, labelChanged, valueStdin bool, valueEnv string, valueEnvSet bool) error {
	if reqCtx == nil {
		reqCtx = context.Background()
	}
	if reqCtx.Err() != nil {
		return interruptedError(reqCtx.Err())
	}
	if labelChanged && strings.TrimSpace(label) == "" {
		return usageError("empty_flag", map[string]string{"flag": "--label"}, nil)
	}
	lang := ctx.lang(false, "", false, "")
	val, _, err := readSecretInput(reqCtx, ctx, lang, secretInputOptions{
		StdinFlag:  "--value-stdin",
		EnvFlag:    "--value-env",
		FromStdin:  valueStdin,
		EnvVarName: valueEnv,
		EnvFlagSet: valueEnvSet,
		Required:   false,
	})
	if err != nil {
		return err
	}
	b, err := ctx.resolveBackend(reqCtx, true)
	if err != nil {
		return err
	}
	rec, err := b.AddClientKey(reqCtx, val, label)
	if err != nil {
		return err
	}
	item := clientKeyRecordToDTO(rec, true)
	if ctx.flags.jsonOut {
		return wrapPostMutationOutputError(writeJSONOut(ctx.stdout, ClientKeyMutationDTO{
			SchemaVersion: cliSchemaVersion,
			Action:        "add",
			BackendMode:   b.Capabilities().Mode,
			Key:           item,
		}), OutcomeApplied)
	}
	if _, err := fmt.Fprintf(ctx.stdout, "%s  id=%s", tr(lang, "已新增客户端密钥:", "Added client API key:"), termsafe.Line(item.ID)); err != nil {
		return wrapPostMutationOutputError(err, OutcomeApplied)
	}
	if item.Label != "" {
		if _, err := fmt.Fprintf(ctx.stdout, "  label=%s", termsafe.Line(item.Label)); err != nil {
			return wrapPostMutationOutputError(err, OutcomeApplied)
		}
	}
	if _, err := fmt.Fprintf(ctx.stdout, "\n%s\n", termsafe.Line(item.APIKey)); err != nil {
		return wrapPostMutationOutputError(err, OutcomeApplied)
	}
	_, _ = fmt.Fprintln(ctx.stderr, tr(lang,
		"提示：完整密钥仅在此次显示一次，请妥善保存。",
		"Note: the full API key is shown only once; save it now.",
	))
	return nil
}

func runKeyLabel(reqCtx context.Context, ctx *cliContext, args []string, clear bool) error {
	if reqCtx == nil {
		reqCtx = context.Background()
	}
	if reqCtx.Err() != nil {
		return interruptedError(reqCtx.Err())
	}
	if len(args) == 0 {
		return usageError("missing_arg", map[string]string{"what": "stable-ref"}, nil)
	}
	if err := notFlag(args[0], "stable-ref"); err != nil {
		return err
	}
	if clear {
		if len(args) > 1 {
			return usageError("conflicting_flags", map[string]string{"flag": "--clear", "other": "<label>"}, nil)
		}
	} else {
		if len(args) < 2 {
			return usageError("missing_arg", map[string]string{"what": "label"}, nil)
		}
		if len(args) > 2 {
			return usageError("unexpected_args", map[string]string{"got": strings.Join(args[2:], " ")}, nil)
		}
		if err := notFlag(args[1], "label"); err != nil {
			return err
		}
		if strings.TrimSpace(args[1]) == "" {
			return usageError("empty_label", nil, nil)
		}
	}

	ref := strings.TrimSpace(args[0])
	if isAllDigits(ref) && len(ref) < 6 {
		return usageError("client_key_numeric_index", nil, nil)
	}
	label := ""
	if !clear {
		label = args[1]
	}

	b, err := ctx.resolveBackend(reqCtx, true)
	if err != nil {
		return err
	}
	rec, err := b.LabelClientKey(reqCtx, ref, label, clear)
	if err != nil {
		return err
	}
	item := clientKeyRecordToDTO(rec, false)
	if ctx.flags.jsonOut {
		return wrapPostMutationOutputError(writeJSONOut(ctx.stdout, ClientKeyMutationDTO{
			SchemaVersion: cliSchemaVersion,
			Action:        "label",
			BackendMode:   b.Capabilities().Mode,
			Key:           item,
		}), OutcomeApplied)
	}
	lang := ctx.lang(false, "", false, "")
	if clear {
		_, err = fmt.Fprintln(ctx.stdout, tr(lang,
			fmt.Sprintf("已清除密钥 %s 的标签。", termsafe.Line(item.ID)),
			fmt.Sprintf("Cleared label on key %s.", termsafe.Line(item.ID)),
		))
	} else {
		_, err = fmt.Fprintln(ctx.stdout, tr(lang,
			fmt.Sprintf("已更新密钥 %s 的标签为 %s。", termsafe.Line(item.ID), termsafe.Line(item.Label)),
			fmt.Sprintf("Updated label on key %s to %s.", termsafe.Line(item.ID), termsafe.Line(item.Label)),
		))
	}
	return wrapPostMutationOutputError(err, OutcomeApplied)
}

func runKeyRotate(reqCtx context.Context, ctx *cliContext, stableRef string) error {
	if reqCtx == nil {
		reqCtx = context.Background()
	}
	if reqCtx.Err() != nil {
		return interruptedError(reqCtx.Err())
	}
	if trimmed := strings.TrimSpace(stableRef); isAllDigits(trimmed) && len(trimmed) < 6 {
		return usageError("client_key_numeric_index", nil, nil)
	}
	if err := requireInteractiveOrYes(ctx, "key rotate"); err != nil {
		return err
	}
	lang := ctx.lang(false, "", false, "")
	if !ctx.flags.yes {
		appName := termsafe.Line(desktop.AppName())
		summary := tr(lang,
			fmt.Sprintf("即将轮换客户端密钥 %s：旧密钥将立即失效，使用该密钥的客户端会中断连接（零停机轮换推荐先 '%s key add' 再迁移后 '%s key rm'）。", termsafe.Line(stableRef), appName, appName),
			fmt.Sprintf("This will rotate client key %s: the old key will stop working immediately (for zero-downtime rotation, prefer '%s key add', migrate clients, then '%s key rm').", termsafe.Line(stableRef), appName, appName),
		)
		if err := requireConfirmation(reqCtx, ctx, lang, "key rotate", summary); err != nil {
			return err
		}
	}

	b, err := ctx.resolveBackend(reqCtx, true)
	if err != nil {
		return err
	}
	rec, err := b.RotateClientKey(reqCtx, stableRef)
	if err != nil {
		return err
	}
	item := clientKeyRecordToDTO(rec, true)
	if ctx.flags.jsonOut {
		return wrapPostMutationOutputError(writeJSONOut(ctx.stdout, ClientKeyMutationDTO{
			SchemaVersion: cliSchemaVersion,
			Action:        "rotate",
			BackendMode:   b.Capabilities().Mode,
			Key:           item,
		}), OutcomeApplied)
	}
	if _, err := fmt.Fprintf(ctx.stdout, "%s  id=%s", tr(lang, "已轮换客户端密钥，新密钥:", "Rotated client API key; new key:"), termsafe.Line(item.ID)); err != nil {
		return wrapPostMutationOutputError(err, OutcomeApplied)
	}
	if item.Label != "" {
		if _, err := fmt.Fprintf(ctx.stdout, "  label=%s", termsafe.Line(item.Label)); err != nil {
			return wrapPostMutationOutputError(err, OutcomeApplied)
		}
	}
	if _, err := fmt.Fprintf(ctx.stdout, "\n%s\n", termsafe.Line(item.APIKey)); err != nil {
		return wrapPostMutationOutputError(err, OutcomeApplied)
	}
	_, _ = fmt.Fprintln(ctx.stderr, tr(lang,
		"提示：完整新密钥仅在此次显示一次，请及时更新调用方配置。",
		"Note: the new API key is shown only once; update your clients now.",
	))
	return nil
}

func runKeyRm(reqCtx context.Context, ctx *cliContext, stableRef string) error {
	if reqCtx == nil {
		reqCtx = context.Background()
	}
	if reqCtx.Err() != nil {
		return interruptedError(reqCtx.Err())
	}
	if trimmed := strings.TrimSpace(stableRef); isAllDigits(trimmed) && len(trimmed) < 6 {
		return usageError("client_key_numeric_index", nil, nil)
	}
	if err := requireInteractiveOrYes(ctx, "key rm"); err != nil {
		return err
	}
	lang := ctx.lang(false, "", false, "")
	if !ctx.flags.yes {
		summary := tr(lang,
			fmt.Sprintf("即将永久删除客户端密钥 %s，正在使用该密钥的客户端将失去访问权限。", termsafe.Line(stableRef)),
			fmt.Sprintf("This will permanently remove client key %s; clients using it will lose access.", termsafe.Line(stableRef)),
		)
		if err := requireConfirmation(reqCtx, ctx, lang, "key rm", summary); err != nil {
			return err
		}
	}

	b, err := ctx.resolveBackend(reqCtx, true)
	if err != nil {
		return err
	}
	rec, err := b.DeleteClientKey(reqCtx, stableRef)
	if err != nil {
		return err
	}
	item := clientKeyRecordToDTO(rec, false)
	if ctx.flags.jsonOut {
		return wrapPostMutationOutputError(writeJSONOut(ctx.stdout, ClientKeyMutationDTO{
			SchemaVersion: cliSchemaVersion,
			Action:        "rm",
			BackendMode:   b.Capabilities().Mode,
			Key:           item,
		}), OutcomeApplied)
	}
	_, err = fmt.Fprintln(ctx.stdout, tr(lang,
		fmt.Sprintf("已删除客户端密钥 %s（%s）。", termsafe.Line(item.ID), termsafe.Line(item.KeyMask)),
		fmt.Sprintf("Deleted client API key %s (%s).", termsafe.Line(item.ID), termsafe.Line(item.KeyMask)),
	))
	return wrapPostMutationOutputError(err, OutcomeApplied)
}
