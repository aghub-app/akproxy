package cli

import (
	"context"
	"fmt"
	"strings"
	"time"

	"akproxy/internal/desktop"
	"akproxy/internal/termsafe"
	"github.com/spf13/cobra"
)

func loginCommand(ctx *cliContext, lang Lang) *cobra.Command {
	return buildLoginCommand(ctx, lang, "login", tr(lang, "登录内置订阅服务（OAuth、设备码或 API Key 套餐）", "Sign in to a built-in subscription service (OAuth, device code, or key plan)"))
}

func accountCommand(ctx *cliContext, lang Lang) *cobra.Command {
	var unredacted bool
	cmd := &cobra.Command{
		Use:   "account",
		Short: tr(lang, "管理十家内置订阅账号", "Manage built-in subscription accounts"),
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
			return runAccountList(cmd.Context(), ctx, "", unredacted)
		},
	}
	cmd.Flags().BoolVar(&unredacted, "unredacted", false, tr(lang, "忽略直播模式打码并显示完整账号标识", "Show full account labels even when livestream mode is enabled"))
	cmd.AddCommand(
		accountListCommand(ctx, lang),
		accountShowCommand(ctx, lang),
		buildLoginCommand(ctx, lang, "login", tr(lang, "登录内置订阅服务（等同于 login <service>）", "Sign in to a built-in subscription service (same as login <service>)")),
		accountReauthCommand(ctx, lang),
		accountRefreshCommand(ctx, lang),
		accountRmCommand(ctx, lang),
	)
	return cmd
}

func accountsCommand(ctx *cliContext, lang Lang) *cobra.Command {
	var unredacted bool
	cmd := &cobra.Command{
		Use:   tr(lang, "accounts [服务]", "accounts [service]"),
		Short: tr(lang, "列出已接入的订阅账号（等同于 account list）", "List connected subscription accounts (shortcut for account list)"),
		Args:  maxOneArg("service"),
		RunE: func(cmd *cobra.Command, args []string) error {
			filter := ""
			if len(args) == 1 {
				filter = args[0]
			}
			return runAccountList(cmd.Context(), ctx, filter, unredacted)
		},
	}
	cmd.Flags().BoolVar(&unredacted, "unredacted", false, tr(lang, "忽略直播模式打码并显示完整账号标识", "Show full account labels even when livestream mode is enabled"))
	return cmd
}

func accountListCommand(ctx *cliContext, lang Lang) *cobra.Command {
	var unredacted bool
	cmd := &cobra.Command{
		Use:   tr(lang, "list [服务]", "list [service]"),
		Short: tr(lang, "列出十家内置订阅的已接入账号", "List connected accounts across the 10 built-in subscription services"),
		Args:  maxOneArg("service"),
		RunE: func(cmd *cobra.Command, args []string) error {
			filter := ""
			if len(args) == 1 {
				filter = args[0]
			}
			return runAccountList(cmd.Context(), ctx, filter, unredacted)
		},
	}
	cmd.Flags().BoolVar(&unredacted, "unredacted", false, tr(lang, "忽略直播模式打码并显示完整账号标识", "Show full account labels even when livestream mode is enabled"))
	return cmd
}

func accountShowCommand(ctx *cliContext, lang Lang) *cobra.Command {
	var unredacted bool
	cmd := &cobra.Command{
		Use:   tr(lang, "show <账号ID>", "show <id>"),
		Short: tr(lang, "纯只读查看订阅账号快照与本地模型（零网络探测）", "Show a pure read-only snapshot of one subscription account (zero network probes)"),
		Args:  exactArg("id"),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runAccountShow(cmd.Context(), ctx, args[0], unredacted)
		},
	}
	cmd.Flags().BoolVar(&unredacted, "unredacted", false, tr(lang, "忽略直播模式打码并显示完整账号标识", "Show full account labels even when livestream mode is enabled"))
	return cmd
}

func buildLoginCommand(ctx *cliContext, lang Lang, name, short string) *cobra.Command {
	var site string
	var apiKeyStdin bool
	var apiKeyEnv string
	var noOpen bool
	var timeoutRaw string
	cmd := &cobra.Command{
		Use:   name + tr(lang, " <服务>", " <service>"),
		Short: short,
		Args:  exactArg("service"),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runAccountLogin(cmd.Context(), ctx, accountLoginOpts{
				service:        args[0],
				site:           site,
				siteChanged:    cmd.Flags().Changed("site"),
				apiKeyStdin:    apiKeyStdin,
				apiKeyEnv:      apiKeyEnv,
				apiKeyEnvSet:   cmd.Flags().Changed("api-key-env"),
				noOpen:         noOpen,
				timeoutRaw:     timeoutRaw,
				timeoutChanged: cmd.Flags().Changed("timeout"),
			})
		},
	}
	cmd.Flags().StringVar(&site, "site", "", tr(lang, "Kimi 登录站点（kimi 或 kimi-ai）", "Kimi login site (kimi or kimi-ai)"))
	cmd.Flags().BoolVar(&apiKeyStdin, "api-key-stdin", false, tr(lang, "从标准输入读取 Key 订阅的 API Key", "Read key-plan API key from stdin"))
	cmd.Flags().StringVar(&apiKeyEnv, "api-key-env", "", tr(lang, "从指定环境变量读取 Key 订阅的 API Key", "Read key-plan API key from the named environment variable"))
	cmd.Flags().BoolVar(&noOpen, "no-open", false, tr(lang, "不自动打开系统浏览器", "Do not automatically open the system browser"))
	cmd.Flags().StringVar(&timeoutRaw, "timeout", "", tr(lang, "登录等待超时时长（例如 5m、10m）", "Login timeout duration (e.g. 5m, 10m)"))
	return cmd
}

func accountReauthCommand(ctx *cliContext, lang Lang) *cobra.Command {
	var noOpen bool
	var timeoutRaw string
	cmd := &cobra.Command{
		Use:   tr(lang, "reauth <账号ID>", "reauth <id>"),
		Short: tr(lang, "原地重新授权指定 OAuth/设备码账号（仅允许原账号原站点）", "Reauthorize an existing OAuth/device account in place (same account & site only)"),
		Args:  exactArg("id"),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runAccountReauth(cmd.Context(), ctx, args[0], noOpen, timeoutRaw, cmd.Flags().Changed("timeout"))
		},
	}
	cmd.Flags().BoolVar(&noOpen, "no-open", false, tr(lang, "不自动打开系统浏览器", "Do not automatically open the system browser"))
	cmd.Flags().StringVar(&timeoutRaw, "timeout", "", tr(lang, "重新授权等待超时时长（例如 5m、10m）", "Reauthorization timeout duration (e.g. 5m, 10m)"))
	return cmd
}

func accountRefreshCommand(ctx *cliContext, lang Lang) *cobra.Command {
	return &cobra.Command{
		Use:   tr(lang, "refresh <账号ID>", "refresh <id>"),
		Short: tr(lang, "刷新 Key 订阅账号的模型目录", "Refresh the model catalog for a key-plan account"),
		Args:  exactArg("id"),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runAccountRefresh(cmd.Context(), ctx, args[0])
		},
	}
}

func accountRmCommand(ctx *cliContext, lang Lang) *cobra.Command {
	return &cobra.Command{
		Use:   tr(lang, "rm <账号ID>", "rm <id>"),
		Short: tr(lang, "删除指定订阅账号（需确认或 --yes）", "Remove a subscription account (requires confirmation or --yes)"),
		Args:  exactArg("id"),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runAccountRm(cmd.Context(), ctx, args[0])
		},
	}
}

type accountLoginOpts struct {
	service        string
	site           string
	siteChanged    bool
	apiKeyStdin    bool
	apiKeyEnv      string
	apiKeyEnvSet   bool
	noOpen         bool
	timeoutRaw     string
	timeoutChanged bool
}

func isKeyPlanService(canonicalService string) bool {
	return canonicalService == "opencode-go" || canonicalService == "commandcode"
}

func parsePositiveTimeoutFlag(raw string, changed bool) (time.Duration, error) {
	if !changed {
		return 0, nil
	}
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return 0, usageError("empty_flag", map[string]string{"flag": "--timeout"}, nil)
	}
	d, err := time.ParseDuration(trimmed)
	if err != nil || d <= 0 {
		return 0, usageError("invalid_timeout", map[string]string{"value": safeScalarFlagValue(trimmed)}, nil)
	}
	return d, nil
}

func accountRecordToDTO(rec desktop.AccountRecord, redact bool) AccountItemDTO {
	label := rec.Label
	keyMask := rec.KeyMask
	if redact {
		label = redactUsageLabel(rec.Service, label, true, false)
		if keyMask != "" {
			keyMask = "••••••••"
		}
	}
	return AccountItemDTO{
		ID:                   rec.ID,
		Service:              rec.Service,
		ServiceName:          rec.ServiceName,
		Provider:             rec.Provider,
		Label:                label,
		AuthKind:             rec.AuthKind,
		NeedsReauthorization: rec.NeedsReauthorization,
		KeyMask:              keyMask,
		UpdatedAt:            rec.UpdatedAt,
		ModelCount:           rec.ModelCount,
		Capabilities: AccountCapabilitiesDTO{
			CanReauth:  rec.Capabilities.CanReauth,
			CanRefresh: rec.Capabilities.CanRefresh,
			CanDelete:  rec.Capabilities.CanDelete,
		},
	}
}

func formatAccountCapabilities(c AccountCapabilitiesDTO) string {
	var caps []string
	if c.CanReauth {
		caps = append(caps, "reauth")
	}
	if c.CanRefresh {
		caps = append(caps, "refresh")
	}
	if c.CanDelete {
		caps = append(caps, "rm")
	}
	if len(caps) == 0 {
		return "-"
	}
	return strings.Join(caps, ",")
}

func runAccountList(reqCtx context.Context, ctx *cliContext, serviceFilter string, unredacted bool) error {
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
	accounts, err := b.ListAccounts(reqCtx, serviceFilter)
	if err != nil {
		return err
	}
	redact := isLivestreamRedacted(ctx, unredacted)
	items := make([]AccountItemDTO, 0, len(accounts))
	for _, acct := range accounts {
		items = append(items, accountRecordToDTO(acct, redact))
	}
	if ctx.flags.jsonOut {
		return wrapWithOutcome(writeJSONOut(ctx.stdout, AccountListDTO{
			SchemaVersion: cliSchemaVersion,
			BackendMode:   b.Capabilities().Mode,
			Service:       strings.TrimSpace(serviceFilter),
			Redacted:      redact,
			Accounts:      items,
		}), OutcomeUnchanged)
	}
	lang := ctx.lang(false, "", false, "")
	if len(items) == 0 {
		_, err := fmt.Fprintln(ctx.stdout, tr(lang, "暂无已接入的订阅账号。", "No connected subscription accounts."))
		return wrapWithOutcome(err, OutcomeUnchanged)
	}
	if _, err := fmt.Fprintf(ctx.stdout, "%-14s  %-28s  %-22s  %-8s  %-10s  %s\n",
		"SERVICE", "ID", "LABEL", "KIND", "STATUS", "CAPABILITIES"); err != nil {
		return wrapWithOutcome(err, OutcomeUnchanged)
	}
	for _, item := range items {
		status := "ok"
		if item.NeedsReauthorization {
			status = "reauth"
		}
		if _, err := fmt.Fprintf(ctx.stdout, "%-14s  %-28s  %-22s  %-8s  %-10s  %s\n",
			termsafe.Line(item.Service),
			termsafe.Line(item.ID),
			termsafe.Line(item.Label),
			termsafe.Line(item.AuthKind),
			status,
			formatAccountCapabilities(item.Capabilities),
		); err != nil {
			return wrapWithOutcome(err, OutcomeUnchanged)
		}
	}
	return nil
}

func runAccountShow(reqCtx context.Context, ctx *cliContext, id string, unredacted bool) error {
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
	detail, err := b.ShowAccount(reqCtx, id)
	if err != nil {
		return err
	}
	redact := isLivestreamRedacted(ctx, unredacted)
	models := detail.Models
	if models == nil {
		models = []string{}
	}
	dto := AccountShowDTO{
		SchemaVersion: cliSchemaVersion,
		BackendMode:   b.Capabilities().Mode,
		Redacted:      redact,
		Account:       accountRecordToDTO(detail.Account, redact),
		Models:        models,
		ModelDetails:  sourceModelsToDTO(detail.ModelDetails),
	}
	if ctx.flags.jsonOut {
		return wrapWithOutcome(writeJSONOut(ctx.stdout, dto), OutcomeUnchanged)
	}
	lang := ctx.lang(false, "", false, "")
	status := tr(lang, "正常", "ok")
	if dto.Account.NeedsReauthorization {
		status = tr(lang, "需要重新授权", "reauthorization required")
	}
	rows := [][2]string{
		{"ID", termsafe.Line(dto.Account.ID)},
		{tr(lang, "服务", "Service"), fmt.Sprintf("%s (%s)", termsafe.Line(dto.Account.ServiceName), termsafe.Line(dto.Account.Service))},
		{tr(lang, "提供商", "Provider"), termsafe.Line(dto.Account.Provider)},
		{tr(lang, "标识", "Label"), termsafe.Line(dto.Account.Label)},
		{tr(lang, "认证方式", "Auth Kind"), termsafe.Line(dto.Account.AuthKind)},
		{tr(lang, "状态", "Status"), status},
		{tr(lang, "支持操作", "Capabilities"), formatAccountCapabilities(dto.Account.Capabilities)},
	}
	if dto.Account.UpdatedAt != "" {
		rows = append(rows, [2]string{tr(lang, "更新时间", "Updated"), termsafe.Line(dto.Account.UpdatedAt)})
	}
	for _, r := range rows {
		if _, err := fmt.Fprintf(ctx.stdout, "%s  %s\n", padDisplayWidth(r[0]+":", 14), r[1]); err != nil {
			return wrapWithOutcome(err, OutcomeUnchanged)
		}
	}
	if _, err := fmt.Fprintf(ctx.stdout, "%s (%d):\n", tr(lang, "本地模型", "Models"), len(dto.Models)); err != nil {
		return wrapWithOutcome(err, OutcomeUnchanged)
	}
	for _, m := range dto.Models {
		if _, err := fmt.Fprintf(ctx.stdout, "  - %s\n", termsafe.Line(m)); err != nil {
			return wrapWithOutcome(err, OutcomeUnchanged)
		}
	}
	return nil
}

func runAccountLogin(reqCtx context.Context, ctx *cliContext, opts accountLoginOpts) error {
	if reqCtx == nil {
		reqCtx = context.Background()
	}
	if reqCtx.Err() != nil {
		return interruptedError(reqCtx.Err())
	}

	// 1. Validate --timeout and secret flag conflicts upfront before any I/O or lock.
	timeout, err := parsePositiveTimeoutFlag(opts.timeoutRaw, opts.timeoutChanged)
	if err != nil {
		return err
	}
	secretOpts := secretInputOptions{
		StdinFlag:  "--api-key-stdin",
		EnvFlag:    "--api-key-env",
		FromStdin:  opts.apiKeyStdin,
		EnvVarName: opts.apiKeyEnv,
		EnvFlagSet: opts.apiKeyEnvSet,
		Required:   true,
		PromptZH:   "请输入订阅 API Key: ",
		PromptEN:   "Enter subscription API key: ",
	}
	if err := validateSecretInputFlags(secretOpts); err != nil {
		return err
	}

	// 2. Resolve canonical built-in subscription service upfront.
	canonicalSvc, _, ok := desktop.ResolveSubscriptionFilter(opts.service)
	if !ok {
		return usageError("unsupported_service", map[string]string{
			"service": safeScalarFlagValue(opts.service),
		}, nil)
	}

	// 3. Validate --site upfront: ONLY valid for kimi service and kimi / kimi-ai values.
	site := ""
	if opts.siteChanged {
		site = strings.ToLower(strings.TrimSpace(opts.site))
		if site == "" {
			return usageError("empty_flag", map[string]string{"flag": "--site"}, nil)
		}
		if canonicalSvc != "kimi" || (site != "kimi" && site != "kimi-ai") {
			return usageError("invalid_site", map[string]string{
				"value":   safeScalarFlagValue(site),
				"service": canonicalSvc,
			}, nil)
		}
	}

	// 4. Reject --json for interactive device-code services to preserve --json stream purity.
	if ctx.flags != nil && ctx.flags.jsonOut && (canonicalSvc == "copilot" || canonicalSvc == "meta") {
		return newCLIError(ErrCodeCLINonInteractive, OutcomeUnchanged, 2, "", map[string]string{
			"reason":  "device_login_json",
			"service": canonicalSvc,
		}, nil)
	}

	// 5. Ingest API key for key plans, or reject API key flags for OAuth/device services.
	lang := ctx.lang(false, "", false, "")
	apiKey := ""
	if isKeyPlanService(canonicalSvc) {
		apiKey, _, err = readSecretInput(reqCtx, ctx, lang, secretOpts)
		if err != nil {
			return err
		}
	} else if opts.apiKeyStdin || opts.apiKeyEnvSet {
		return usageError("api_key_not_supported", map[string]string{"service": canonicalSvc}, nil)
	}

	loginReq := desktop.LoginRequest{
		Service: strings.TrimSpace(opts.service),
		Site:    site,
		APIKey:  apiKey,
		NoOpen:  opts.noOpen,
		Timeout: timeout,
		OnDeviceCode: func(code desktop.DeviceLoginCode) {
			printDeviceLoginCode(ctx, lang, code)
		},
	}

	b, err := ctx.resolveBackend(reqCtx, true)
	if err != nil {
		return err
	}
	res, err := b.LoginAccount(reqCtx, loginReq)
	if err != nil {
		return err
	}
	return renderAccountMutation(ctx, "login", b.Capabilities().Mode, res.Account)
}

func runAccountReauth(reqCtx context.Context, ctx *cliContext, id string, noOpen bool, timeoutRaw string, timeoutChanged bool) error {
	if reqCtx == nil {
		reqCtx = context.Background()
	}
	if reqCtx.Err() != nil {
		return interruptedError(reqCtx.Err())
	}
	timeout, err := parsePositiveTimeoutFlag(timeoutRaw, timeoutChanged)
	if err != nil {
		return err
	}
	lang := ctx.lang(false, "", false, "")
	loginReq := desktop.LoginRequest{
		NoOpen:  noOpen,
		Timeout: timeout,
		OnDeviceCode: func(code desktop.DeviceLoginCode) {
			printDeviceLoginCode(ctx, lang, code)
		},
	}
	b, err := ctx.resolveBackend(reqCtx, true)
	if err != nil {
		return err
	}
	if ctx.flags != nil && ctx.flags.jsonOut {
		if detail, showErr := b.ShowAccount(reqCtx, id); showErr == nil && detail.Account.AuthKind == "device" {
			return newCLIError(ErrCodeCLINonInteractive, OutcomeUnchanged, 2, "", map[string]string{
				"reason":  "device_login_json",
				"service": detail.Account.Service,
			}, nil)
		}
	}
	res, err := b.ReauthorizeAccount(reqCtx, id, loginReq)
	if err != nil {
		return err
	}
	return renderAccountMutation(ctx, "reauth", b.Capabilities().Mode, res.Account)
}

func runAccountRefresh(reqCtx context.Context, ctx *cliContext, id string) error {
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
	rec, err := b.RefreshAccount(reqCtx, id)
	if err != nil {
		return err
	}
	return renderAccountMutation(ctx, "refresh", b.Capabilities().Mode, rec)
}

func runAccountRm(reqCtx context.Context, ctx *cliContext, id string) error {
	if reqCtx == nil {
		reqCtx = context.Background()
	}
	if reqCtx.Err() != nil {
		return interruptedError(reqCtx.Err())
	}
	if err := requireInteractiveOrYes(ctx, "account rm"); err != nil {
		return err
	}
	lang := ctx.lang(false, "", false, "")
	if !ctx.flags.yes {
		summary := tr(lang,
			fmt.Sprintf("即将删除订阅账号 %s 的本地凭据。", termsafe.Line(id)),
			fmt.Sprintf("This will remove local credentials for subscription account %s.", termsafe.Line(id)),
		)
		if err := requireConfirmation(reqCtx, ctx, lang, "account rm", summary); err != nil {
			return err
		}
	}
	b, err := ctx.resolveBackend(reqCtx, true)
	if err != nil {
		return err
	}
	rec, err := b.DeleteAccount(reqCtx, id)
	if err != nil {
		return err
	}
	return renderAccountMutation(ctx, "rm", b.Capabilities().Mode, rec)
}

func printDeviceLoginCode(ctx *cliContext, lang Lang, code desktop.DeviceLoginCode) {
	if ctx == nil || ctx.stderr == nil || (ctx.flags != nil && ctx.flags.jsonOut) {
		return
	}
	u := termsafe.Line(code.URL)
	c := termsafe.Line(code.Code)
	if u != "" {
		_, _ = fmt.Fprintf(ctx.stderr, "%s %s\n", tr(lang, "请在浏览器打开验证链接:", "Open verification URL:"), u)
	}
	if c != "" {
		_, _ = fmt.Fprintf(ctx.stderr, "%s %s\n", tr(lang, "输入设备验证码:", "Enter user code:"), c)
	}
}

func renderAccountMutation(ctx *cliContext, action string, mode BackendMode, rec desktop.AccountRecord) error {
	item := accountRecordToDTO(rec, false)
	if ctx.flags.jsonOut {
		return wrapPostMutationOutputError(writeJSONOut(ctx.stdout, AccountMutationDTO{
			SchemaVersion: cliSchemaVersion,
			Action:        action,
			BackendMode:   mode,
			Account:       item,
		}), OutcomeApplied)
	}
	lang := ctx.lang(false, "", false, "")
	var msg string
	switch action {
	case "login":
		msg = tr(lang,
			fmt.Sprintf("已登录 %s 账号 %s（%s）。", termsafe.Line(item.ServiceName), termsafe.Line(item.ID), termsafe.Line(item.Label)),
			fmt.Sprintf("Signed in to %s account %s (%s).", termsafe.Line(item.ServiceName), termsafe.Line(item.ID), termsafe.Line(item.Label)),
		)
	case "reauth":
		msg = tr(lang,
			fmt.Sprintf("已重新授权 %s 账号 %s（%s）。", termsafe.Line(item.ServiceName), termsafe.Line(item.ID), termsafe.Line(item.Label)),
			fmt.Sprintf("Reauthorized %s account %s (%s).", termsafe.Line(item.ServiceName), termsafe.Line(item.ID), termsafe.Line(item.Label)),
		)
	case "refresh":
		msg = tr(lang,
			fmt.Sprintf("已刷新 %s 账号 %s（模型=%d）。", termsafe.Line(item.ServiceName), termsafe.Line(item.ID), item.ModelCount),
			fmt.Sprintf("Refreshed %s account %s (models=%d).", termsafe.Line(item.ServiceName), termsafe.Line(item.ID), item.ModelCount),
		)
	case "rm":
		msg = tr(lang,
			fmt.Sprintf("已删除 %s 账号 %s。", termsafe.Line(item.ServiceName), termsafe.Line(item.ID)),
			fmt.Sprintf("Deleted %s account %s.", termsafe.Line(item.ServiceName), termsafe.Line(item.ID)),
		)
	}
	_, err := fmt.Fprintln(ctx.stdout, msg)
	return wrapPostMutationOutputError(err, OutcomeApplied)
}
