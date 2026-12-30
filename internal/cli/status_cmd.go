package cli

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"time"

	"akproxy/internal/control"
	"akproxy/internal/desktop"
	"akproxy/internal/termsafe"
	"github.com/spf13/cobra"
)

var healthcheckPollInterval = 250 * time.Millisecond

func statusCommand(ctx *cliContext, lang Lang) *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: tr(lang, "查看配置状态、代理运行状态与资源计数", "Show profile status, live proxy health, and entity counts"),
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runStatus(cmd.Context(), ctx)
		},
	}
}

func runStatus(reqCtx context.Context, ctx *cliContext) error {
	lang := ctx.lang(false, "", false, "")
	b, err := ctx.resolveBackend(reqCtx, true)
	if err != nil {
		return err
	}
	dto, err := b.Status(reqCtx, lang)
	if err != nil {
		return err
	}
	if ctx.flags.jsonOut {
		return wrapWithOutcome(writeJSONOut(ctx.stdout, dto), OutcomeUnchanged)
	}

	w := ctx.stdout
	initText := tr(lang, "否", "no")
	if dto.Initialized {
		initText = tr(lang, "是", "yes")
	}
	proxyText := tr(lang, "未运行", "stopped")
	if dto.ProxyRunning {
		proxyText = tr(lang, "运行中", "running")
	}

	rows := [][2]string{
		{tr(lang, "应用", "App"), fmt.Sprintf("%s %s", termsafe.Line(dto.AppName), termsafe.Line(dto.Version))},
		{tr(lang, "初始化", "Initialized"), initText},
		{tr(lang, "配置目录", "Config Dir"), termsafe.Line(dto.ConfigDir)},
		{tr(lang, "控制后端", "Backend"), string(dto.BackendMode)},
		{tr(lang, "后端能力", "Capabilities"), formatCapabilitiesSummary(dto.Capabilities, lang)},
		{tr(lang, "代理状态", "Proxy"), proxyText},
	}
	if dto.BoundAddress != "" {
		rows = append(rows, [2]string{tr(lang, "实时地址", "Bound Addr"), termsafe.Line(dto.BoundAddress)})
	}
	if dto.SavedAddress != "" {
		rows = append(rows, [2]string{tr(lang, "保存地址", "Saved Addr"), termsafe.Line(dto.SavedAddress)})
	}
	if dto.PublicURL != "" {
		rows = append(rows, [2]string{tr(lang, "公开地址", "Public URL"), termsafe.Line(dto.PublicURL)})
	}
	if dto.ListenMode != "" {
		rows = append(rows,
			[2]string{tr(lang, "监听模式", "Listen Mode"), termsafe.Line(dto.ListenMode)},
			[2]string{tr(lang, "出站代理", "Proxy Mode"), termsafe.Line(dto.ProxyMode)},
			[2]string{tr(lang, "路由策略", "Routing"), termsafe.Line(dto.RoutingStrategy)},
			[2]string{tr(lang, "客户端密钥", "Client Keys"), strconv.Itoa(dto.Counts.ClientKeys)},
			[2]string{tr(lang, "API 来源", "API Sources"), strconv.Itoa(dto.Counts.APISources)},
			[2]string{tr(lang, "订阅账号", "Accounts"), fmt.Sprintf("%d (OAuth: %d, Key Plan: %d)", dto.Counts.TotalAccounts, dto.Counts.OAuthAccounts, dto.Counts.KeyPlanAccounts)},
		)
	}
	for _, r := range rows {
		if _, err := fmt.Fprintf(w, "%s  %s\n", padDisplayWidth(r[0]+":", 14), r[1]); err != nil {
			return wrapWithOutcome(err, OutcomeUnchanged)
		}
	}
	if !dto.Initialized {
		if dto.ListenMode != "" {
			if _, err := fmt.Fprintln(w, tr(lang,
				fmt.Sprintf("提示：配置文件存在但校验未通过，请运行 '%s setting validate' 或 '%s doctor' 查看详情。", termsafe.Line(dto.AppName), termsafe.Line(dto.AppName)),
				fmt.Sprintf("Note: configuration file exists but failed validation; run '%s setting validate' or '%s doctor' for details.", termsafe.Line(dto.AppName), termsafe.Line(dto.AppName)),
			)); err != nil {
				return wrapWithOutcome(err, OutcomeUnchanged)
			}
		} else {
			if _, err := fmt.Fprintln(w, tr(lang,
				fmt.Sprintf("提示：尚未初始化配置，请先打开 %s。", termsafe.Line(dto.AppName)),
				fmt.Sprintf("Note: profile is not initialized yet; open %s first.", termsafe.Line(dto.AppName)),
			)); err != nil {
				return wrapWithOutcome(err, OutcomeUnchanged)
			}
		}
	}
	for _, warn := range dto.Warnings {
		_, _ = fmt.Fprintf(ctx.stderr, "%s  %s\n", tr(lang, "警告:", "Warning:"), termsafe.Line(warn))
	}
	return nil
}

func formatCapabilitiesSummary(caps Capabilities, lang Lang) string {
	var enabled []string
	if caps.CanControlService {
		enabled = append(enabled, "control-service")
	}
	if caps.CanManagePlugins {
		enabled = append(enabled, "manage-plugins")
	}
	if caps.CanRunLivePluginUsage {
		enabled = append(enabled, "live-plugin-usage")
	}
	if caps.CanImportLocal {
		enabled = append(enabled, "import-local")
	}
	if caps.CanMutateOffline {
		enabled = append(enabled, "mutate-offline")
	}
	if caps.SupportsRemoteLogin {
		enabled = append(enabled, "remote-login")
	}
	if len(enabled) == 0 {
		return tr(lang, "仅只读诊断", "read-only")
	}
	return strings.Join(enabled, ", ")
}

func versionCommand(ctx *cliContext, lang Lang) *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: tr(lang, "查看完整版本与构建元数据", "Show rich version and build metadata"),
		Args: func(cmd *cobra.Command, args []string) error {
			ctx.fastPath = true
			return noArgs(cmd, args)
		},
		RunE: func(_ *cobra.Command, _ []string) error {
			ctx.fastPath = true
			dto := VersionDTO{
				SchemaVersion: cliSchemaVersion,
				AppName:       desktop.AppName(),
				Version:       effectiveVersion(),
				Commit:        effectiveCommit(),
				Mode:          effectiveBuildMode(),
				Platform:      runtime.GOOS + "/" + runtime.GOARCH,
				GoVersion:     runtime.Version(),
				DefaultPort:   desktop.DefaultPort(),
			}
			if ctx.flags.jsonOut {
				return wrapWithOutcome(writeJSONOut(ctx.stdout, dto), OutcomeUnchanged)
			}
			lang := ctx.lang(true, "", false, "")
			rows := [][2]string{
				{tr(lang, "应用", "App"), termsafe.Line(dto.AppName)},
				{tr(lang, "版本", "Version"), termsafe.Line(dto.Version)},
			}
			if dto.Commit != "" {
				rows = append(rows, [2]string{tr(lang, "提交", "Commit"), termsafe.Line(dto.Commit)})
			}
			rows = append(rows,
				[2]string{tr(lang, "模式", "Mode"), termsafe.Line(dto.Mode)},
				[2]string{tr(lang, "平台", "Platform"), termsafe.Line(dto.Platform)},
				[2]string{tr(lang, "Go 版本", "Go"), termsafe.Line(dto.GoVersion)},
				[2]string{tr(lang, "默认端口", "Default Port"), strconv.Itoa(dto.DefaultPort)},
			)
			for _, r := range rows {
				if _, err := fmt.Fprintf(ctx.stdout, "%s  %s\n", padDisplayWidth(r[0]+":", 14), r[1]); err != nil {
					return wrapWithOutcome(err, OutcomeUnchanged)
				}
			}
			return nil
		},
	}
}

func effectiveCommit() string {
	if c := strings.TrimSpace(BuildCommit); c != "" {
		return c
	}
	if info, ok := debug.ReadBuildInfo(); ok && info != nil {
		for _, s := range info.Settings {
			if s.Key == "vcs.revision" && strings.TrimSpace(s.Value) != "" {
				return strings.TrimSpace(s.Value)
			}
		}
	}
	return ""
}

func effectiveBuildMode() string {
	if m := strings.TrimSpace(BuildMode); m != "" {
		return m
	}
	return "cli"
}

func healthcheckCommand(ctx *cliContext, lang Lang) *cobra.Command {
	var wait bool
	var timeoutRaw string
	var admin bool
	var rawURL string
	cmd := &cobra.Command{
		Use:   "healthcheck",
		Short: tr(lang, "探测代理 /healthz 或管理端 /health 健康状态", "Probe proxy /healthz or admin /health endpoint"),
		Args: func(cmd *cobra.Command, args []string) error {
			if cmd.Flags().Changed("url") || ctx.flagChanged("port") || admin {
				ctx.fastPath = true
			}
			return noArgs(cmd, args)
		},
		RunE: func(cmd *cobra.Command, _ []string) error {
			urlChanged := cmd.Flags().Changed("url")
			timeoutChanged := cmd.Flags().Changed("timeout")
			if urlChanged || ctx.flagChanged("port") || admin {
				ctx.fastPath = true
			}
			return runHealthcheck(cmd.Context(), ctx, healthcheckOpts{
				wait:           wait,
				timeoutRaw:     timeoutRaw,
				timeoutChanged: timeoutChanged,
				admin:          admin,
				rawURL:         rawURL,
				urlChanged:     urlChanged,
			})
		},
	}
	cmd.Flags().BoolVar(&wait, "wait", false, tr(lang, "持续轮询直至服务健康或超时", "Poll until healthy or timeout expires"))
	cmd.Flags().StringVar(&timeoutRaw, "timeout", "", tr(lang, "健康检查超时时长（例如 3s、15s）", "Health check timeout duration (e.g. 3s, 15s)"))
	cmd.Flags().BoolVar(&admin, "admin", false, tr(lang, "探测 Wails 服务端 /health 而非代理 /healthz", "Probe Wails server /health instead of proxy /healthz"))
	cmd.Flags().StringVar(&rawURL, "url", "", tr(lang, "显式指定探测目标 (http(s)://... 或 host:port)", "Explicit target URL or host:port (skips config lookup)"))
	return cmd
}

type healthcheckOpts struct {
	wait           bool
	timeoutRaw     string
	timeoutChanged bool
	admin          bool
	rawURL         string
	urlChanged     bool
}

func runHealthcheck(reqCtx context.Context, ctx *cliContext, opts healthcheckOpts) error {
	if reqCtx == nil {
		reqCtx = context.Background()
	}
	if reqCtx.Err() != nil {
		return interruptedError(reqCtx.Err())
	}

	// Validate --timeout before touching disk or network.
	timeout := 3 * time.Second
	if opts.wait {
		timeout = 15 * time.Second
	}
	if opts.timeoutChanged {
		trimmed := strings.TrimSpace(opts.timeoutRaw)
		if trimmed == "" {
			return usageError("empty_flag", map[string]string{"flag": "--timeout"}, nil)
		}
		parsed, err := time.ParseDuration(trimmed)
		if err != nil || parsed <= 0 {
			return usageError("invalid_timeout", map[string]string{"value": safeScalarFlagValue(trimmed)}, nil)
		}
		timeout = parsed
	}

	if opts.urlChanged && strings.TrimSpace(opts.rawURL) == "" {
		return usageError("empty_flag", map[string]string{"flag": "--url"}, nil)
	}

	targetURL, err := resolveHealthcheckURL(reqCtx, ctx, opts)
	if err != nil {
		return err
	}

	targetKind := "proxy"
	if opts.admin {
		targetKind = "admin"
	}

	dynamicTarget := opts.wait && !opts.urlChanged && !opts.admin && !ctx.flagChanged("port")

	started := time.Now()
	deadline := started.Add(timeout)
	attempts := 0
	var lastStatus int
	var lastErr error
	healthy := false

	for {
		if reqCtx.Err() != nil {
			return interruptedError(reqCtx.Err())
		}
		probeTimeout := timeout
		if opts.wait {
			remaining := time.Until(deadline)
			if remaining <= 0 {
				break
			}
			probeTimeout = min(3*time.Second, remaining)
		}
		if dynamicTarget && attempts > 0 {
			resolveBudget := min(probeTimeout, 2*time.Second)
			resolveCtx, cancelResolve := context.WithTimeout(reqCtx, resolveBudget)
			resolvedURL, resolveErr := resolveHealthcheckURL(resolveCtx, ctx, opts)
			cancelResolve()
			if reqCtx.Err() != nil {
				return interruptedError(reqCtx.Err())
			}
			if resolveErr != nil {
				if isInterruptError(resolveErr) {
					return interruptedError(resolveErr)
				}
				if !errors.Is(resolveErr, context.DeadlineExceeded) {
					return resolveErr
				}
			} else if resolvedURL != "" {
				targetURL = resolvedURL
			}
			remaining := time.Until(deadline)
			if remaining <= 0 {
				break
			}
			probeTimeout = min(3*time.Second, remaining)
		}
		attempts++
		ok, statusCode, probeErr := probeHealthURL(reqCtx, targetURL, probeTimeout, !opts.urlChanged)
		if probeErr != nil && isInterruptError(probeErr) {
			return probeErr
		}
		if reqCtx.Err() != nil {
			return interruptedError(reqCtx.Err())
		}
		lastStatus = statusCode
		lastErr = probeErr
		if ok {
			healthy = true
			break
		}
		if !opts.wait || !time.Now().Before(deadline) {
			break
		}
		sleepDur := healthcheckPollInterval
		if rem := time.Until(deadline); rem < sleepDur {
			sleepDur = rem
		}
		if sleepDur <= 0 {
			break
		}
		timer := time.NewTimer(sleepDur)
		select {
		case <-reqCtx.Done():
			timer.Stop()
			return interruptedError(reqCtx.Err())
		case <-timer.C:
		}
	}

	elapsed := time.Since(started)
	dto := HealthcheckDTO{
		SchemaVersion: cliSchemaVersion,
		Healthy:       healthy,
		Target:        targetKind,
		URL:           targetURL,
		StatusCode:    lastStatus,
		Attempts:      attempts,
		ElapsedMs:     elapsed.Milliseconds(),
	}
	if !healthy {
		lang := ctx.lang(ctx.fastPath, "", false, "")
		dto.Error = formatHealthFailure(targetURL, lastStatus, lastErr, opts.wait, lang)
	}

	if ctx.flags.jsonOut {
		if err := writeJSONOut(ctx.stdout, dto); err != nil {
			return wrapWithOutcome(err, OutcomeUnchanged)
		}
		if !healthy {
			return silentExitError{code: 1}
		}
		return nil
	}

	if !healthy {
		_, _ = fmt.Fprintln(ctx.stderr, termsafe.Line(dto.Error))
		return silentExitError{code: 1}
	}
	return nil
}

func resolveHealthcheckURL(reqCtx context.Context, ctx *cliContext, opts healthcheckOpts) (string, error) {
	probePath := "/healthz"
	if opts.admin {
		probePath = "/health"
	}

	// Fast-path 1: explicit --url never consults UserConfigDir().
	if opts.urlChanged {
		return parseHealthcheckURL(opts.rawURL, probePath)
	}

	// Fast-path 2: --admin uses WAILS_SERVER_HOST (default 127.0.0.1) + --port or WAILS_SERVER_PORT (default 8080), never UserConfigDir().
	if opts.admin {
		port := 8080
		if ctx.flagChanged("port") {
			port = int(ctx.flags.port)
		} else if rawEnv := strings.TrimSpace(os.Getenv("WAILS_SERVER_PORT")); rawEnv != "" {
			n, err := strconv.Atoi(rawEnv)
			if err != nil || n < 1 || n > 65535 {
				return "", usageError("invalid_port", map[string]string{
					"env":   "WAILS_SERVER_PORT",
					"value": safeScalarFlagValue(rawEnv),
				}, nil)
			}
			port = n
		}
		host := strings.TrimSpace(os.Getenv("WAILS_SERVER_HOST"))
		origin, hostErr := clientOriginURL(desktop.Listen{Host: host, Port: port})
		if hostErr != nil {
			return "", usageError("invalid_url", nil, nil)
		}
		return origin + probePath, nil
	}

	// Fast-path 3: explicit --port never consults UserConfigDir().
	if ctx.flagChanged("port") {
		return fmt.Sprintf("http://127.0.0.1:%d%s", int(ctx.flags.port), probePath), nil
	}

	// Otherwise resolve from AKPROXY_PORT > live Tier 1 control plane > config.yaml > desktop.DefaultPort().
	paths, err := ctx.paths()
	if err != nil {
		return "", err
	}

	envPort, envPortSet, envErr := desktop.EnvPort()
	if envPortSet && envErr != nil {
		return "", usageError("invalid_port", map[string]string{
			"env":   desktop.EnvPortKey,
			"value": safeScalarFlagValue(os.Getenv(desktop.EnvPortKey)),
		}, nil)
	}

	if !envPortSet {
		client, liveStatus, probeErr := probeLiveControl(reqCtx, paths)
		if client != nil {
			client.CloseIdleConnections()
		}
		if probeErr != nil {
			if errors.Is(probeErr, control.ErrStaleDaemon) {
				return "", newCLIError(ErrCodeCLIStaleDaemon, OutcomeUnchanged, 1, "", nil, probeErr)
			}
			if (reqCtx != nil && errors.Is(reqCtx.Err(), context.Canceled)) || isInterruptError(probeErr) {
				return "", interruptedError(probeErr)
			}
		} else if liveStatus != nil && liveStatus.ProxyRunning && strings.TrimSpace(liveStatus.ProxyAddr) != "" {
			if norm, _, normErr := normalizeLiveProxyOrigin(liveStatus.ProxyAddr, liveStatus.ProxyTLS); normErr == nil && norm != "" {
				return norm + probePath, nil
			}
		}
	}

	if info, statErr := os.Stat(paths.Config); statErr == nil && !info.IsDir() {
		cfg, cfgErr := desktop.ReadConfigQuiet(paths.Config)
		if cfgErr != nil {
			return "", wrapWithOutcome(cfgErr, OutcomeUnchanged)
		}
		listen := desktop.Listen{
			Host:       cfg.Host,
			Port:       cfg.Port,
			TLSEnabled: cfg.TLS.Enable,
			TLSCert:    cfg.TLS.Cert,
			TLSKey:     cfg.TLS.Key,
		}
		if envPortSet {
			listen.Port = envPort
		}
		base, baseErr := clientOriginURL(listen)
		if baseErr != nil {
			return "", baseErr
		}
		return base + probePath, nil
	} else if statErr != nil && !errors.Is(statErr, os.ErrNotExist) {
		return "", wrapWithOutcome(
			desktop.WrapAppError(desktop.ErrCodeConfigRead, "", "", nil, statErr),
			OutcomeUnchanged,
		)
	} else if ctx.customConfigDir {
		return "", newCLIError(ErrCodeConfigNotInitialized, OutcomeUnchanged, 2, "", map[string]string{
			"custom": "true",
			"dir":    paths.Root,
		}, nil)
	}

	port := desktop.DefaultPort()
	if envPortSet {
		port = envPort
	}
	return fmt.Sprintf("http://127.0.0.1:%d%s", port, probePath), nil
}

func parseHealthcheckURL(raw, defaultPath string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || strings.ContainsAny(trimmed, " \t\r\n?#\\") {
		return "", usageError("invalid_url", nil, nil)
	}
	if strings.Contains(trimmed, "://") {
		u, err := url.Parse(trimmed)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || strings.HasSuffix(u.Host, ":") {
			return "", usageError("invalid_url", nil, nil)
		}
		if h := u.Hostname(); strings.Contains(h, ":") || strings.ContainsAny(u.Host, "[]") {
			if !strings.HasPrefix(u.Host, "[") || !strings.Contains(h, ":") || net.ParseIP(h) == nil {
				return "", usageError("invalid_url", nil, nil)
			}
		}
		if portStr := u.Port(); portStr != "" {
			n, err := strconv.Atoi(portStr)
			if err != nil || n < 1 || n > 65535 {
				return "", usageError("invalid_url", nil, nil)
			}
		}
		host := u.Hostname()
		if host == "0.0.0.0" || host == "::" {
			if p := u.Port(); p != "" {
				u.Host = net.JoinHostPort("127.0.0.1", p)
			} else {
				u.Host = "127.0.0.1"
			}
		}
		if u.Path == "" || u.Path == "/" {
			u.Path = defaultPath
		}
		return u.String(), nil
	}

	host, portStr, err := net.SplitHostPort(trimmed)
	if err != nil || strings.TrimSpace(host) == "" || strings.ContainsAny(host, "@/\\") {
		return "", usageError("invalid_url", nil, nil)
	}
	if strings.Contains(host, ":") && net.ParseIP(host) == nil {
		return "", usageError("invalid_url", nil, nil)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port < 1 || port > 65535 {
		return "", usageError("invalid_url", nil, nil)
	}
	if host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	built := "http://" + net.JoinHostPort(host, strconv.Itoa(port)) + defaultPath
	u, parseErr := url.Parse(built)
	if parseErr != nil || u.User != nil || u.Hostname() == "" || u.Port() != strconv.Itoa(port) {
		return "", usageError("invalid_url", nil, nil)
	}
	return u.String(), nil
}

func formatHealthFailure(targetURL string, statusCode int, err error, waited bool, lang Lang) string {
	safeURL := redactSecrets(termsafe.Line(targetURL))
	if err == nil && statusCode > 0 {
		if waited {
			return tr(lang,
				fmt.Sprintf("健康检查超时：%s 返回 HTTP %d", safeURL, statusCode),
				fmt.Sprintf("Health check timed out: %s returned HTTP %d", safeURL, statusCode),
			)
		}
		return tr(lang,
			fmt.Sprintf("健康检查失败：%s 返回 HTTP %d", safeURL, statusCode),
			fmt.Sprintf("Health check failed: %s returned HTTP %d", safeURL, statusCode),
		)
	}
	if waited {
		return tr(lang,
			fmt.Sprintf("健康检查超时：无法连接 %s", safeURL),
			fmt.Sprintf("Health check timed out: could not reach %s", safeURL),
		)
	}
	if err != nil {
		return tr(lang,
			fmt.Sprintf("健康检查失败：无法连接 %s", safeURL),
			fmt.Sprintf("Health check failed: could not reach %s", safeURL),
		)
	}
	return tr(lang,
		fmt.Sprintf("健康检查失败：%s 不可用", safeURL),
		fmt.Sprintf("Health check failed: %s is unhealthy", safeURL),
	)
}
