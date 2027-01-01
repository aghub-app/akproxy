package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"akproxy/internal/control"
	"akproxy/internal/desktop"
	"akproxy/internal/termsafe"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/config"
	"github.com/spf13/cobra"
)

func doctorCommand(ctx *cliContext, lang Lang) *cobra.Command {
	var unredacted bool
	var accounts bool
	var offline bool
	cmd := &cobra.Command{
		Use:   "doctor",
		Short: tr(lang, "零写入诊断本地配置、出站代理、服务连通性与 CLI 环境", "Run zero-mutation diagnostics across config, proxy, CLI PATH, and coding agents"),
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runDoctor(cmd.Context(), ctx, DoctorOptions{
				Offline:    offline,
				Unredacted: unredacted || accounts,
			})
		},
	}
	cmd.Flags().BoolVar(&unredacted, "unredacted", false, tr(lang, "显示未脱敏的账号标识与路径中的用户名", "Show unredacted account labels and home usernames in paths"))
	cmd.Flags().BoolVar(&accounts, "accounts", false, tr(lang, "等同于 --unredacted，显示完整账号与路径信息", "Alias for --unredacted to include full account labels and paths"))
	cmd.Flags().BoolVar(&offline, "offline", false, tr(lang, "纯离线检查，跳过实时代理连通性与 /v1/models 探测", "Run offline only; skip live proxy reachability and /v1/models checks"))
	return cmd
}

func runDoctor(reqCtx context.Context, ctx *cliContext, opts DoctorOptions) error {
	if reqCtx == nil {
		reqCtx = context.Background()
	}
	if reqCtx.Err() != nil {
		return interruptedError(reqCtx.Err())
	}
	opts.Lang = ctx.lang(false, "", false, "")
	b, err := ctx.resolveBackend(reqCtx, !opts.Offline)
	if err != nil {
		return err
	}
	dto, err := b.Doctor(reqCtx, opts)
	if err != nil {
		return err
	}
	if ctx.flags.jsonOut {
		if err := writeJSONOut(ctx.stdout, dto); err != nil {
			return wrapWithOutcome(err, OutcomeUnchanged)
		}
	} else {
		if err := renderDoctorHuman(ctx.stdout, dto, opts.Lang, ctx.flags.verbose); err != nil {
			return wrapWithOutcome(err, OutcomeUnchanged)
		}
	}
	if dto.Summary.Fail > 0 {
		return silentExitError{code: 1}
	}
	return nil
}

func runLocalDoctor(reqCtx context.Context, ctx *cliContext, opts DoctorOptions, live *control.StatusPayload) (DoctorDTO, error) {
	if reqCtx == nil {
		reqCtx = context.Background()
	}
	if reqCtx.Err() != nil {
		return DoctorDTO{}, interruptedError(reqCtx.Err())
	}

	paths, err := ctx.paths()
	if err != nil {
		// Unable to resolve config root -> exit 2 per doctor contract.
		var ce *CLIError
		if errors.As(err, &ce) && ce != nil && ce.ExitCode == 2 {
			return DoctorDTO{}, ce
		}
		return DoctorDTO{}, newCLIError(desktop.ErrCodeConfigRead, OutcomeUnchanged, 2, "", nil, err)
	}

	// Validate AKPROXY_PORT upfront when --port is not set; invalid env prevents checking -> exit 2.
	if !ctx.flagChanged("port") {
		if _, set, envErr := desktop.EnvPort(); set && envErr != nil {
			return DoctorDTO{}, usageError("invalid_port", map[string]string{
				"env":   desktop.EnvPortKey,
				"value": safeScalarFlagValue(os.Getenv(desktop.EnvPortKey)),
			}, nil)
		}
	}

	lang := opts.Lang
	redact := !opts.Unredacted
	appName := desktop.AppName()
	dto := DoctorDTO{
		SchemaVersion: cliSchemaVersion,
		AppName:       appName,
		Offline:       opts.Offline,
		Redacted:      redact,
		ConfigDir:     redactHomePath(paths.Root, redact),
		Checks:        make([]DoctorCheckDTO, 0, 10),
	}

	// 1. Profile & config.yaml check
	var cfg *config.Config
	var configOK bool
	cfgCheck, parsedCfg, initialized, cfgFileExists, ok := doctorConfigCheck(paths, lang, redact)
	dto.Initialized = initialized
	cfg = parsedCfg
	configOK = ok
	dto.Checks = append(dto.Checks, cfgCheck)

	// 2. Client keys check (>=1 invariant + client_keys.json)
	var keyEntries []clientKeyEntry
	if cfg != nil {
		keyEntries = loadClientKeyEntries(paths.Root, cfg.APIKeys)
	}
	dto.Checks = append(dto.Checks, doctorClientKeysCheck(paths, cfgFileExists, cfg != nil, keyEntries, lang))

	// 3. sources.json pure read-only v1/v2 decode
	sourcesCheck, sourcesSnap := doctorSourcesCheck(paths, lang)
	dto.Checks = append(dto.Checks, sourcesCheck)

	// 4. Accounts (auths/ + key plans)
	dto.Checks = append(dto.Checks, doctorAccountsCheck(paths, sourcesSnap, lang, redact))

	// 5. app.json
	dto.Checks = append(dto.Checks, doctorAppPrefsCheck(paths.Root, lang))

	// 6. cli.json
	dto.Checks = append(dto.Checks, doctorCLIJSONCheck(paths.Root, lang))

	// 7. Outbound proxy config
	rawProxyURL := ""
	if cfg != nil {
		rawProxyURL = cfg.ProxyURL
	}
	dto.Checks = append(dto.Checks, doctorOutboundProxyCheck(cfgFileExists, cfg != nil, rawProxyURL, lang))

	// 8. Live proxy reachability & /v1/models auth check
	liveCheck, liveErr := doctorLiveProxyCheck(reqCtx, ctx, paths, live, initialized, configOK && len(keyEntries) > 0, opts.Offline, lang)
	if liveErr != nil {
		return DoctorDTO{}, liveErr
	}
	dto.Checks = append(dto.Checks, liveCheck)

	// 9. CLI PATH install check
	dto.Checks = append(dto.Checks, doctorCLIPathCheck(lang, redact))

	// 10. Installed coding agents check
	dto.Checks = append(dto.Checks, doctorAgentsCheck(lang, redact))

	if redact {
		for i := range dto.Checks {
			if dto.Checks[i].Detail != "" {
				dto.Checks[i].Detail = redactHomePath(dto.Checks[i].Detail, true)
			}
		}
	}

	dto.Summary = summarizeDoctorChecks(dto.Checks)
	return dto, nil
}

func doctorConfigCheck(paths desktop.Paths, lang Lang, redact bool) (DoctorCheckDTO, *config.Config, bool, bool, bool) {
	name := tr(lang, "主配置 (config.yaml)", "Config (config.yaml)")
	info, err := os.Stat(paths.Config)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			appName := termsafe.Line(desktop.AppName())
			return DoctorCheckDTO{
				ID:      "config",
				Name:    name,
				Status:  CheckWarn,
				Summary: tr(lang, "配置尚未初始化", "Profile is not initialized yet"),
				Detail:  redactHomePath(paths.Config, redact),
				Hint: tr(lang,
					fmt.Sprintf("请先打开 %s 完成初始化", appName),
					fmt.Sprintf("Open %s first to initialize configuration", appName),
				),
			}, nil, false, false, false
		}
		appErr := desktop.WrapAppError(desktop.ErrCodeConfigRead, "", "", nil, err)
		return DoctorCheckDTO{
			ID:      "config",
			Name:    name,
			Status:  CheckFail,
			Summary: formatErrorMessage(appErr, lang),
			Detail:  sanitizeErrorDetail(appErr.Detail, ""),
		}, nil, false, true, false
	}
	if info.IsDir() {
		return DoctorCheckDTO{
			ID:      "config",
			Name:    name,
			Status:  CheckFail,
			Summary: tr(lang, "config.yaml 是目录而非文件", "config.yaml is a directory instead of a file"),
		}, nil, false, true, false
	}

	cfg, err := desktop.ReadConfigQuiet(paths.Config)
	if err != nil {
		appErr := desktop.ClassifyError(err)
		return DoctorCheckDTO{
			ID:      "config",
			Name:    name,
			Status:  CheckFail,
			Summary: formatErrorMessage(appErr, lang),
			Detail:  sanitizeErrorDetail(appErr.Detail, ""),
		}, nil, false, true, false
	}

	fileRes, _ := validateConfigYAMLFile(paths, lang)
	if !fileRes.Valid {
		return DoctorCheckDTO{
			ID:      "config",
			Name:    name,
			Status:  CheckFail,
			Summary: fileRes.Message,
			Detail:  fileRes.Detail,
		}, cfg, false, true, false
	}

	svc := desktop.ReadService(cfg)
	tlsLabel := tr(lang, "关闭", "off")
	if cfg.TLS.Enable {
		tlsLabel = tr(lang, "开启", "on")
	}
	return DoctorCheckDTO{
		ID:     "config",
		Name:   name,
		Status: CheckOK,
		Summary: tr(lang,
			fmt.Sprintf("有效（监听 %s，端口 %d，TLS %s，策略 %s）", svc.ListenMode, cfg.Port, tlsLabel, svc.RoutingStrategy),
			fmt.Sprintf("Valid (listen %s, port %d, TLS %s, routing %s)", svc.ListenMode, cfg.Port, tlsLabel, svc.RoutingStrategy),
		),
	}, cfg, true, true, true
}

func doctorClientKeysCheck(paths desktop.Paths, cfgFileExists, cfgParsed bool, entries []clientKeyEntry, lang Lang) DoctorCheckDTO {
	name := tr(lang, "客户端密钥", "Client Keys")
	metaPresent, _, metaErr := desktop.ValidateClientKeysFile(paths.Root)
	if metaErr != nil {
		appErr := desktop.ClassifyError(metaErr)
		return DoctorCheckDTO{
			ID:      "client_keys",
			Name:    name,
			Status:  CheckFail,
			Summary: tr(lang, "client_keys.json 损坏或格式无效", "client_keys.json is corrupt or invalid"),
			Detail:  sanitizeErrorDetail(appErr.Detail, ""),
		}
	}
	if !cfgFileExists {
		return DoctorCheckDTO{
			ID:      "client_keys",
			Name:    name,
			Status:  CheckSkipped,
			Summary: tr(lang, "配置未初始化，已跳过", "Skipped (profile not initialized)"),
		}
	}
	if !cfgParsed {
		return DoctorCheckDTO{
			ID:      "client_keys",
			Name:    name,
			Status:  CheckSkipped,
			Summary: tr(lang, "主配置无效，已跳过", "Skipped (config.yaml is invalid)"),
		}
	}
	if len(entries) == 0 {
		return DoctorCheckDTO{
			ID:      "client_keys",
			Name:    name,
			Status:  CheckFail,
			Summary: formatErrorMessage(desktop.NewAppError(desktop.ErrCodeNoClientKeys, "", "", nil), lang),
			Hint:    formatErrorHint(desktop.NewAppError(desktop.ErrCodeNoClientKeys, "", desktop.FixOpenSettingsKeys, nil), OutcomeUnchanged, lang),
		}
	}
	seen := make(map[string]struct{}, len(entries))
	for _, e := range entries {
		if _, dup := seen[e.Hash]; dup {
			dupErr := desktop.NewAppError(desktop.ErrCodeDuplicateClientKey, "", desktop.FixOpenSettingsKeys, nil)
			return DoctorCheckDTO{
				ID:      "client_keys",
				Name:    name,
				Status:  CheckFail,
				Summary: formatErrorMessage(dupErr, lang),
				Hint:    formatErrorHint(dupErr, OutcomeUnchanged, lang),
			}
		}
		seen[e.Hash] = struct{}{}
	}
	masks := make([]string, 0, len(entries))
	for _, e := range entries {
		masks = append(masks, maskClientKeyForCLI(e.Key))
	}
	metaNote := ""
	if metaPresent {
		metaNote = tr(lang, "，client_keys.json 有效", ", client_keys.json valid")
	}
	return DoctorCheckDTO{
		ID:     "client_keys",
		Name:   name,
		Status: CheckOK,
		Summary: tr(lang,
			fmt.Sprintf("已配置 %d 把密钥 (%s)%s", len(entries), strings.Join(masks, ", "), metaNote),
			fmt.Sprintf("%d key(s) configured (%s)%s", len(entries), strings.Join(masks, ", "), metaNote),
		),
	}
}

func doctorSourcesCheck(paths desktop.Paths, lang Lang) (DoctorCheckDTO, desktop.SourcesReadOnlySnapshot) {
	name := tr(lang, "API 来源 (sources.json)", "API Sources (sources.json)")
	snap, err := desktop.ReadSourcesSnapshot(paths)
	if err != nil {
		appErr := desktop.ClassifyError(err)
		return DoctorCheckDTO{
			ID:      "sources",
			Name:    name,
			Status:  CheckFail,
			Summary: formatErrorMessage(appErr, lang),
			Detail:  sanitizeErrorDetail(appErr.Detail, ""),
		}, snap
	}
	if !snap.Present {
		return DoctorCheckDTO{
			ID:      "sources",
			Name:    name,
			Status:  CheckOK,
			Summary: tr(lang, "未创建（0 个托管来源）", "Not present (0 managed sources)"),
		}, snap
	}
	if snap.LegacyV1 {
		return DoctorCheckDTO{
			ID:     "sources",
			Name:   name,
			Status: CheckWarn,
			Summary: tr(lang,
				fmt.Sprintf("遗留 v1 格式（纯只读解码：%d 自定义，%d 密钥订阅）", snap.CustomCount, snap.KeyPlanCount),
				fmt.Sprintf("Legacy v1 format (read-only view: %d custom, %d key-plan)", snap.CustomCount, snap.KeyPlanCount),
			),
		}, snap
	}
	return DoctorCheckDTO{
		ID:     "sources",
		Name:   name,
		Status: CheckOK,
		Summary: tr(lang,
			fmt.Sprintf("有效 v2（%d 自定义，%d 密钥订阅）", snap.CustomCount, snap.KeyPlanCount),
			fmt.Sprintf("Valid v2 (%d custom, %d key-plan)", snap.CustomCount, snap.KeyPlanCount),
		),
	}, snap
}

func doctorAccountsCheck(paths desktop.Paths, sourcesSnap desktop.SourcesReadOnlySnapshot, lang Lang, redact bool) DoctorCheckDTO {
	name := tr(lang, "订阅账号", "Accounts")
	acctSnap, err := desktop.ReadAccountsSnapshot(paths)
	if err != nil {
		appErr := desktop.ClassifyError(err)
		return DoctorCheckDTO{
			ID:      "accounts",
			Name:    name,
			Status:  CheckFail,
			Summary: formatErrorMessage(appErr, lang),
			Detail:  sanitizeErrorDetail(appErr.Detail, ""),
		}
	}
	total := acctSnap.OAuthCount + sourcesSnap.KeyPlanCount
	if total == 0 && sourcesSnap.CustomCount == 0 {
		return DoctorCheckDTO{
			ID:      "accounts",
			Name:    name,
			Status:  CheckWarn,
			Summary: tr(lang, "尚未添加任何订阅账号或自定义 API 来源", "No subscription accounts or custom API sources configured"),
			Hint: tr(lang,
				fmt.Sprintf("请在 %s 中添加订阅账号或自定义 API", termsafe.Line(desktop.AppName())),
				fmt.Sprintf("Add a subscription account or custom API source in %s", termsafe.Line(desktop.AppName())),
			),
		}
	}
	var detailParts []string
	for _, a := range acctSnap.Accounts {
		detailParts = append(detailParts, fmt.Sprintf("%s:%s", termsafe.Line(a.Service), redactAccountLabel(a.Label, redact)))
	}
	slices.Sort(detailParts)
	return DoctorCheckDTO{
		ID:     "accounts",
		Name:   name,
		Status: CheckOK,
		Summary: tr(lang,
			fmt.Sprintf("共 %d 个订阅账号（OAuth: %d，密钥订阅: %d）", total, acctSnap.OAuthCount, sourcesSnap.KeyPlanCount),
			fmt.Sprintf("%d subscription account(s) (OAuth: %d, key-plan: %d)", total, acctSnap.OAuthCount, sourcesSnap.KeyPlanCount),
		),
		Detail: strings.Join(detailParts, ", "),
	}
}

func doctorAppPrefsCheck(root string, lang Lang) DoctorCheckDTO {
	name := tr(lang, "应用偏好 (app.json)", "App Prefs (app.json)")
	res := validateAppJSONFile(root, lang)
	return DoctorCheckDTO{
		ID:      "app_prefs",
		Name:    name,
		Status:  res.Status,
		Summary: res.Message,
		Detail:  res.Detail,
	}
}

func doctorCLIJSONCheck(root string, lang Lang) DoctorCheckDTO {
	name := tr(lang, "CLI 默认模型 (cli.json)", "CLI State (cli.json)")
	res := validateCLIJSONFile(root, lang)
	return DoctorCheckDTO{
		ID:      "cli_prefs",
		Name:    name,
		Status:  res.Status,
		Summary: res.Message,
		Detail:  res.Detail,
	}
}

func doctorOutboundProxyCheck(cfgFileExists, cfgParsed bool, rawProxyURL string, lang Lang) DoctorCheckDTO {
	name := tr(lang, "出站代理", "Outbound Proxy")
	if cfgFileExists && !cfgParsed {
		return DoctorCheckDTO{
			ID:      "outbound_proxy",
			Name:    name,
			Status:  CheckSkipped,
			Summary: tr(lang, "主配置无效，已跳过", "Skipped (config.yaml is invalid)"),
		}
	}
	snap := desktop.InspectOutboundProxy(rawProxyURL, true)
	if !snap.Valid {
		return DoctorCheckDTO{
			ID:      "outbound_proxy",
			Name:    name,
			Status:  CheckFail,
			Summary: formatErrorMessage(desktop.NewAppError(desktop.ErrCodeInvalidProxyURL, "", "", nil), lang),
			Hint:    formatErrorHint(desktop.NewAppError(desktop.ErrCodeInvalidProxyURL, "", desktop.FixOpenSettingsService, nil), OutcomeUnchanged, lang),
		}
	}
	if snap.Mode == "custom" {
		return DoctorCheckDTO{
			ID:     "outbound_proxy",
			Name:   name,
			Status: CheckOK,
			Summary: tr(lang,
				fmt.Sprintf("自定义代理 %s（回环直连）", termsafe.Line(snap.ConfiguredURL)),
				fmt.Sprintf("Custom proxy %s (loopback direct)", termsafe.Line(snap.ConfiguredURL)),
			),
		}
	}
	if snap.Direct {
		return DoctorCheckDTO{
			ID:      "outbound_proxy",
			Name:    name,
			Status:  CheckOK,
			Summary: tr(lang, "系统模式（当前直连，回环直连）", "System mode (direct, loopback direct)"),
		}
	}
	eff := snap.EffectiveHTTPS
	if eff == "" {
		eff = snap.EffectiveHTTP
	}
	return DoctorCheckDTO{
		ID:     "outbound_proxy",
		Name:   name,
		Status: CheckOK,
		Summary: tr(lang,
			fmt.Sprintf("系统模式（有效代理 %s，回环直连）", termsafe.Line(eff)),
			fmt.Sprintf("System mode (effective %s, loopback direct)", termsafe.Line(eff)),
		),
	}
}

func doctorLiveProxyCheck(reqCtx context.Context, ctx *cliContext, paths desktop.Paths, live *control.StatusPayload, initialized, canProbe, offline bool, lang Lang) (DoctorCheckDTO, error) {
	name := tr(lang, "实时代理与鉴权", "Live Proxy & Auth")
	if offline {
		return DoctorCheckDTO{
			ID:      "live_proxy",
			Name:    name,
			Status:  CheckSkipped,
			Summary: tr(lang, "离线模式（--offline），已跳过", "Skipped in --offline mode"),
		}, nil
	}
	if !initialized {
		return DoctorCheckDTO{
			ID:      "live_proxy",
			Name:    name,
			Status:  CheckSkipped,
			Summary: tr(lang, "配置未初始化，已跳过", "Skipped (profile not initialized)"),
		}, nil
	}
	if !canProbe {
		return DoctorCheckDTO{
			ID:      "live_proxy",
			Name:    name,
			Status:  CheckSkipped,
			Summary: tr(lang, "配置或客户端密钥无效，已跳过", "Skipped (invalid config or missing client keys)"),
		}, nil
	}

	if live != nil && !live.ProxyRunning && !ctx.flagChanged("port") {
		if _, envSet, _ := desktop.EnvPort(); !envSet {
			appName := termsafe.Line(desktop.AppName())
			return DoctorCheckDTO{
				ID:      "live_proxy",
				Name:    name,
				Status:  CheckFail,
				Summary: tr(lang, "宿主运行中 (local-ipc)，但代理服务未启动", "Host is running (local-ipc), but proxy service is stopped"),
				Hint: tr(lang,
					fmt.Sprintf("运行 '%s start' 启动代理，或使用 --offline 跳过在线检查", appName),
					fmt.Sprintf("Run '%s start' to start the proxy, or pass --offline to skip live checks", appName),
				),
			}, nil
		}
	}

	client, err := ctx.proxyClientDetailedWithLive(paths, live)
	if err != nil {
		if ExitCode(err) == 2 {
			return DoctorCheckDTO{}, err
		}
		return DoctorCheckDTO{
			ID:      "live_proxy",
			Name:    name,
			Status:  CheckFail,
			Summary: formatErrorMessage(desktop.ClassifyError(err), lang),
		}, nil
	}
	tlsText := tr(lang, "TLS 关闭", "TLS off")
	if client.Listen.TLSEnabled {
		tlsText = tr(lang, "TLS 开启", "TLS on")
	}

	healthy, statusCode, probeErr := probeHealthURL(reqCtx, client.BaseURL+"/healthz", 3*time.Second, true)
	if probeErr != nil && isInterruptError(probeErr) {
		return DoctorCheckDTO{}, probeErr
	}
	if !healthy {
		summary := tr(lang,
			fmt.Sprintf("代理不可达 (%s, %s)", termsafe.Line(client.BaseURL), tlsText),
			fmt.Sprintf("Proxy unreachable (%s, %s)", termsafe.Line(client.BaseURL), tlsText),
		)
		if probeErr == nil && statusCode > 0 {
			summary = tr(lang,
				fmt.Sprintf("健康检查返回 HTTP %d (%s, %s)", statusCode, termsafe.Line(client.BaseURL), tlsText),
				fmt.Sprintf("/healthz returned HTTP %d (%s, %s)", statusCode, termsafe.Line(client.BaseURL), tlsText),
			)
		}
		appName := termsafe.Line(desktop.AppName())
		return DoctorCheckDTO{
			ID:      "live_proxy",
			Name:    name,
			Status:  CheckFail,
			Summary: summary,
			Hint: tr(lang,
				fmt.Sprintf("请确认 %s 已启动代理，或使用 --offline 跳过在线检查", appName),
				fmt.Sprintf("Ensure the %s proxy is running, or pass --offline to skip live checks", appName),
			),
		}, nil
	}

	models, modelsErr := fetchModelsWithContext(reqCtx, client.BaseURL, client.Key.Key)
	if modelsErr != nil {
		if isInterruptError(modelsErr) {
			return DoctorCheckDTO{}, modelsErr
		}
		appErr := desktop.ClassifyError(modelsErr)
		return DoctorCheckDTO{
			ID:     "live_proxy",
			Name:   name,
			Status: CheckFail,
			Summary: tr(lang,
				fmt.Sprintf("健康检查通过，但 /v1/models 失败：%s", formatErrorMessage(appErr, lang)),
				fmt.Sprintf("/healthz ok, but /v1/models failed: %s", formatErrorMessage(appErr, lang)),
			),
			Detail: sanitizeErrorDetail(appErr.Detail, ""),
		}, nil
	}

	if len(models) == 0 {
		return DoctorCheckDTO{
			ID:     "live_proxy",
			Name:   name,
			Status: CheckWarn,
			Summary: tr(lang,
				fmt.Sprintf("运行中 (%s, %s)，鉴权通过，但当前可用模型为 0", termsafe.Line(client.BaseURL), tlsText),
				fmt.Sprintf("Running (%s, %s), auth ok, 0 models available", termsafe.Line(client.BaseURL), tlsText),
			),
			Hint: formatErrorHint(desktop.NewAppError(ErrCodeCLINoModels, "", "", nil), OutcomeUnchanged, lang),
		}, nil
	}
	return DoctorCheckDTO{
		ID:     "live_proxy",
		Name:   name,
		Status: CheckOK,
		Summary: tr(lang,
			fmt.Sprintf("运行中 (%s, %s)，/v1/models 鉴权通过（%d 个模型）", termsafe.Line(client.BaseURL), tlsText, len(models)),
			fmt.Sprintf("Running (%s, %s), /v1/models auth ok (%d models)", termsafe.Line(client.BaseURL), tlsText, len(models)),
		),
	}, nil
}

func doctorCLIPathCheck(lang Lang, redact bool) DoctorCheckDTO {
	home, _ := userHomeDir()
	return evalCLIPathCheck(desktop.InspectCLIInstall(home), lang, redact)
}

func evalCLIPathCheck(snap desktop.CLIInstallSnapshot, lang Lang, redact bool) DoctorCheckDTO {
	name := tr(lang, "CLI PATH 安装", "CLI PATH Install")
	appName := termsafe.Line(snap.AppName)

	if snap.BrokenSymlink {
		return DoctorCheckDTO{
			ID:      "cli_path",
			Name:    name,
			Status:  CheckWarn,
			Summary: tr(lang, fmt.Sprintf("检测到失效软链: %s", redactHomePath(snap.CommandPath, redact)), fmt.Sprintf("Broken symlink detected at %s", redactHomePath(snap.CommandPath, redact))),
			Hint:    tr(lang, fmt.Sprintf("请重新打开 %s 以修复终端命令安装", appName), fmt.Sprintf("Reopen %s to repair the CLI installation", appName)),
		}
	}
	if snap.NotExecutable {
		return DoctorCheckDTO{
			ID:      "cli_path",
			Name:    name,
			Status:  CheckWarn,
			Summary: tr(lang, fmt.Sprintf("已找到命令文件但缺少执行权限: %s", redactHomePath(snap.CommandPath, redact)), fmt.Sprintf("CLI file lacks execute permission: %s", redactHomePath(snap.CommandPath, redact))),
			Hint:    tr(lang, fmt.Sprintf("请检查权限或重新打开 %s 桌面应用修复安装", appName), fmt.Sprintf("Check file permissions or reopen the %s desktop app to repair installation", appName)),
		}
	}
	if snap.Shadowed {
		return DoctorCheckDTO{
			ID:      "cli_path",
			Name:    name,
			Status:  CheckWarn,
			Summary: tr(lang, fmt.Sprintf("已安装 (%s)，但 PATH 优先命中了另一可执行文件 (%s)", redactHomePath(snap.CommandPath, redact), redactHomePath(snap.ResolvedOnPATH, redact)), fmt.Sprintf("Installed at %s, but shadowed earlier in PATH by %s", redactHomePath(snap.CommandPath, redact), redactHomePath(snap.ResolvedOnPATH, redact))),
			Hint:    tr(lang, "请调整 PATH 顺序使 ~/.local/bin 靠前，或移除冲突命令", "Adjust PATH order so ~/.local/bin comes first, or remove the conflicting binary"),
		}
	}
	if snap.Installed && snap.InPATH && snap.ResolvedOnPATH != "" {
		return DoctorCheckDTO{
			ID:      "cli_path",
			Name:    name,
			Status:  CheckOK,
			Summary: tr(lang, fmt.Sprintf("已安装并位于 PATH (%s)", redactHomePath(snap.CommandPath, redact)), fmt.Sprintf("Installed and on PATH (%s)", redactHomePath(snap.CommandPath, redact))),
		}
	}
	if snap.Installed && snap.InPATH && snap.ResolvedOnPATH == "" {
		return DoctorCheckDTO{
			ID:      "cli_path",
			Name:    name,
			Status:  CheckWarn,
			Summary: tr(lang, fmt.Sprintf("命令已安装 (%s) 且目录位于 PATH，但无法解析可执行命令 %s", redactHomePath(snap.CommandPath, redact), appName), fmt.Sprintf("Installed at %s and directory is in PATH, but %s could not be resolved on PATH", redactHomePath(snap.CommandPath, redact), appName)),
			Hint:    tr(lang, "请检查文件权限或 PATHEXT 设置", "Check executable permissions or PATHEXT settings"),
		}
	}
	if snap.Installed && !snap.InPATH {
		return DoctorCheckDTO{
			ID:      "cli_path",
			Name:    name,
			Status:  CheckWarn,
			Summary: tr(lang, fmt.Sprintf("命令已安装 (%s)，但 %s 不在当前 PATH 中", redactHomePath(snap.CommandPath, redact), redactHomePath(snap.BinDir, redact)), fmt.Sprintf("Installed at %s, but %s is not in current PATH", redactHomePath(snap.CommandPath, redact), redactHomePath(snap.BinDir, redact))),
			Hint:    tr(lang, "请重启终端或将 ~/.local/bin 加入 PATH", "Restart your shell or add ~/.local/bin to PATH"),
		}
	}
	if snap.ResolvedOnPATH != "" {
		return DoctorCheckDTO{
			ID:      "cli_path",
			Name:    name,
			Status:  CheckOK,
			Summary: tr(lang, fmt.Sprintf("已在 PATH 中找到 %s (%s)", appName, redactHomePath(snap.ResolvedOnPATH, redact)), fmt.Sprintf("Found %s on PATH (%s)", appName, redactHomePath(snap.ResolvedOnPATH, redact))),
		}
	}
	return DoctorCheckDTO{
		ID:      "cli_path",
		Name:    name,
		Status:  CheckWarn,
		Summary: tr(lang, fmt.Sprintf("未在 ~/.local/bin 或 PATH 中检测到 %s", appName), fmt.Sprintf("%s was not found in ~/.local/bin or PATH", appName)),
		Hint:    tr(lang, fmt.Sprintf("打开 %s 桌面应用以自动安装终端命令", appName), fmt.Sprintf("Open the %s desktop app to install the CLI command automatically", appName)),
	}
}

func doctorAgentsCheck(lang Lang, redact bool) DoctorCheckDTO {
	name := tr(lang, "Coding Agents", "Coding Agents")
	supported := desktop.SupportedCodingAgents()
	var found []string
	var pathsDetail []string
	for _, agent := range supported {
		if p, ok := findAgentBin(agent); ok {
			found = append(found, agent)
			pathsDetail = append(pathsDetail, agent+"="+redactHomePath(p, redact))
		}
	}
	if len(found) == 0 {
		return DoctorCheckDTO{
			ID:      "agents",
			Name:    name,
			Status:  CheckWarn,
			Summary: tr(lang, "未检测到已安装的 Coding Agent (claude/codex/opencode/pi)", "No supported coding agents found (claude/codex/opencode/pi)"),
		}
	}
	return DoctorCheckDTO{
		ID:     "agents",
		Name:   name,
		Status: CheckOK,
		Summary: tr(lang,
			fmt.Sprintf("已检测到 %d/%d 个 (%s)", len(found), len(supported), strings.Join(found, ", ")),
			fmt.Sprintf("Detected %d/%d (%s)", len(found), len(supported), strings.Join(found, ", ")),
		),
		Detail: strings.Join(pathsDetail, ", "),
	}
}

func summarizeDoctorChecks(checks []DoctorCheckDTO) DoctorSummaryDTO {
	var s DoctorSummaryDTO
	for _, c := range checks {
		switch c.Status {
		case CheckOK:
			s.OK++
		case CheckWarn:
			s.Warn++
		case CheckFail:
			s.Fail++
		case CheckSkipped:
			s.Skipped++
		}
	}
	switch {
	case s.Fail > 0:
		s.Status = "fail"
	case s.Warn > 0:
		s.Status = "warn"
	default:
		s.Status = "ok"
	}
	return s
}

func renderDoctorHuman(w interface{ Write([]byte) (int, error) }, dto DoctorDTO, lang Lang, verbose bool) error {
	if _, err := fmt.Fprintf(w, "%s %s (%s)\n",
		termsafe.Line(dto.AppName),
		tr(lang, "诊断报告", "doctor"),
		termsafe.Line(dto.ConfigDir),
	); err != nil {
		return err
	}
	for _, c := range dto.Checks {
		if _, err := fmt.Fprintf(w, "%s  %s  %s\n",
			formatCheckBadge(c.Status),
			padDisplayWidth(termsafe.Line(c.Name), 24),
			termsafe.Line(c.Summary),
		); err != nil {
			return err
		}
		if c.Hint != "" && (c.Status == CheckFail || c.Status == CheckWarn) {
			if _, err := fmt.Fprintf(w, "        %s %s\n", tr(lang, "建议:", "hint:"), termsafe.Line(c.Hint)); err != nil {
				return err
			}
		}
		if c.Detail != "" && (verbose || c.ID == "accounts" && !dto.Redacted) {
			if _, err := fmt.Fprintf(w, "        %s %s\n", tr(lang, "详情:", "detail:"), termsafe.Line(c.Detail)); err != nil {
				return err
			}
		}
	}
	_, err := fmt.Fprintf(w, "\n%s ok=%s warn=%s fail=%s skipped=%s\n",
		tr(lang, "汇总:", "Summary:"),
		strconv.Itoa(dto.Summary.OK),
		strconv.Itoa(dto.Summary.Warn),
		strconv.Itoa(dto.Summary.Fail),
		strconv.Itoa(dto.Summary.Skipped),
	)
	return err
}
