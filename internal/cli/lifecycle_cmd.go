package cli

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
	"time"

	"akproxy/internal/control"
	"akproxy/internal/desktop"
	"akproxy/internal/termsafe"
	"github.com/spf13/cobra"
)

const (
	defaultServeDrain   = 7 * time.Second
	defaultServiceWait  = 15 * time.Second
	envServeDrainKey    = "AKPROXY_DRAIN"
	envServeHostKey     = "AKPROXY_HOST"
	envPublicURLKey     = "AKPROXY_PUBLIC_URL"
)

func initCommand(ctx *cliContext, lang Lang) *cobra.Command {
	var host string
	var migrateLock bool
	cmd := &cobra.Command{
		Use:   "init",
		Short: tr(lang, "初始化配置目录或迁移旧版锁协议", "Initialize a profile directory or migrate a legacy profile lock"),
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runInit(cmd.Context(), ctx, host, cmd.Flags().Changed("host"), migrateLock)
		},
	}
	cmd.Flags().StringVar(&host, "host", "", tr(lang, "首次初始化写入 config.yaml 的监听地址或 IP（默认 127.0.0.1）", "Initial listen host/IP written to config.yaml (default 127.0.0.1)"))
	cmd.Flags().BoolVar(&migrateLock, "migrate-lock", false, tr(lang, "为已存在的旧版无锁配置写入所有权锁协议标记", "Migrate an existing legacy profile to ownership protocol v1"))
	return cmd
}

func runInit(reqCtx context.Context, ctx *cliContext, rawHost string, hostChanged, migrateLock bool) error {
	if reqCtx != nil && reqCtx.Err() != nil {
		return interruptedError(reqCtx.Err())
	}
	if migrateLock && hostChanged {
		return usageError("conflicting_flags", map[string]string{
			"flag":  "--migrate-lock",
			"other": "--host",
		}, nil)
	}

	initialHost := ""
	if hostChanged {
		trimmed := strings.TrimSpace(rawHost)
		if trimmed == "" {
			return usageError("empty_flag", map[string]string{"flag": "--host"}, nil)
		}
		validHost, err := validateListenHostFlag(trimmed, "")
		if err != nil {
			return err
		}
		initialHost = validHost
	}

	paths, err := ctx.paths()
	if err != nil {
		return err
	}
	lang := ctx.lang(false, "", false, "")

	prevProto, _ := desktop.ReadOwnershipProtocol(paths)
	wasInitialized, _ := desktop.IsProfileInitialized(paths)

	if migrateLock {
		if err := desktop.MigrateProfileLock(paths); err != nil {
			if errors.Is(err, desktop.ErrProfileLocked) {
				return newCLIError(ErrCodeCLIDaemonConflict, OutcomeUnchanged, 1, "", nil, err)
			}
			if errors.Is(err, desktop.ErrProfileNotInitialized) {
				params := map[string]string{}
				if ctx.customConfigDir {
					params["custom"] = "true"
					params["dir"] = paths.Root
				}
				return newCLIError(ErrCodeConfigNotInitialized, OutcomeUnchanged, 2, "", params, err)
			}
			return wrapWithOutcome(err, OutcomeUnchanged)
		}
		proto, _ := desktop.ReadOwnershipProtocol(paths)
		if proto <= 0 {
			proto = desktop.OwnershipProtocolVersion
		}
		migrated := prevProto < desktop.OwnershipProtocolVersion
		outOutcome := OutcomeUnchanged
		if migrated {
			outOutcome = OutcomeApplied
		}
		dto := InitDTO{
			SchemaVersion:     cliSchemaVersion,
			ConfigDir:         paths.Root,
			ConfigPath:        paths.Config,
			Initialized:       true,
			Created:           false,
			Migrated:          migrated,
			OwnershipProtocol: proto,
		}
		if ctx.flags.jsonOut {
			return wrapPostMutationOutputError(writeJSONOut(ctx.stdout, dto), outOutcome)
		}
		if migrated {
			_, writeErr := fmt.Fprintln(ctx.stdout, tr(lang,
				fmt.Sprintf("已迁移配置目录所有权协议（ownershipProtocol=%d）：%s", proto, termsafe.Line(paths.Root)),
				fmt.Sprintf("Migrated profile ownership protocol (ownershipProtocol=%d): %s", proto, termsafe.Line(paths.Root)),
			))
			return wrapPostMutationOutputError(writeErr, outOutcome)
		}
		_, writeErr := fmt.Fprintln(ctx.stdout, tr(lang,
			fmt.Sprintf("配置目录所有权协议已是最新（ownershipProtocol=%d）：%s", proto, termsafe.Line(paths.Root)),
			fmt.Sprintf("Profile ownership protocol is already migrated (ownershipProtocol=%d): %s", proto, termsafe.Line(paths.Root)),
		))
		return wrapPostMutationOutputError(writeErr, outOutcome)
	}

	created, err := desktop.InitializeProfile(paths, initialHost)
	if err != nil {
		if errors.Is(err, desktop.ErrProfileLocked) {
			return newCLIError(ErrCodeCLIDaemonConflict, OutcomeUnchanged, 1, "", nil, err)
		}
		return wrapWithOutcome(err, OutcomeUnchanged)
	}

	proto, _ := desktop.ReadOwnershipProtocol(paths)
	if proto <= 0 {
		proto = desktop.OwnershipProtocolVersion
	}
	savedHost := initialHost
	if cfg, cfgErr := desktop.ReadConfigQuiet(paths.Config); cfgErr == nil && cfg != nil {
		if strings.TrimSpace(cfg.Host) != "" {
			savedHost = strings.TrimSpace(cfg.Host)
		} else {
			savedHost = "0.0.0.0"
		}
	}
	if savedHost == "" {
		savedHost = "127.0.0.1"
	}

	migrated := !created && wasInitialized && prevProto < desktop.OwnershipProtocolVersion && proto >= desktop.OwnershipProtocolVersion
	dto := InitDTO{
		SchemaVersion:     cliSchemaVersion,
		ConfigDir:         paths.Root,
		ConfigPath:        paths.Config,
		Initialized:       true,
		Created:           created,
		Migrated:          migrated,
		OwnershipProtocol: proto,
		Host:              savedHost,
	}
	outOutcome := OutcomeUnchanged
	if created || migrated {
		outOutcome = OutcomeApplied
	}
	if ctx.flags.jsonOut {
		return wrapPostMutationOutputError(writeJSONOut(ctx.stdout, dto), outOutcome)
	}
	if created {
		_, writeErr := fmt.Fprintln(ctx.stdout, tr(lang,
			fmt.Sprintf("已初始化配置目录（host=%s，ownershipProtocol=%d）：%s", termsafe.Line(savedHost), proto, termsafe.Line(paths.Root)),
			fmt.Sprintf("Initialized profile (host=%s, ownershipProtocol=%d): %s", termsafe.Line(savedHost), proto, termsafe.Line(paths.Root)),
		))
		return wrapPostMutationOutputError(writeErr, outOutcome)
	}
	if migrated {
		_, writeErr := fmt.Fprintln(ctx.stdout, tr(lang,
			fmt.Sprintf("配置目录已初始化并已迁移所有权协议（ownershipProtocol=%d）：%s", proto, termsafe.Line(paths.Root)),
			fmt.Sprintf("Profile already initialized; migrated ownership protocol (ownershipProtocol=%d): %s", proto, termsafe.Line(paths.Root)),
		))
		return wrapPostMutationOutputError(writeErr, outOutcome)
	}
	_, writeErr := fmt.Fprintln(ctx.stdout, tr(lang,
		fmt.Sprintf("配置目录已初始化（ownershipProtocol=%d）：%s", proto, termsafe.Line(paths.Root)),
		fmt.Sprintf("Profile already initialized (ownershipProtocol=%d): %s", proto, termsafe.Line(paths.Root)),
	))
	return wrapPostMutationOutputError(writeErr, outOutcome)
}

func serveCommand(ctx *cliContext, lang Lang) *cobra.Command {
	var initFlag bool
	var host string
	var publicURL string
	var drainRaw string
	cmd := &cobra.Command{
		Use:   "serve",
		Short: tr(lang, "前台运行无头代理与本机 Tier 1 控制面（无 Web 界面）", "Run the headless foreground proxy and local Tier 1 control plane"),
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runServe(cmd.Context(), ctx, serveOpts{
				initProfile:      initFlag,
				host:             host,
				hostChanged:      cmd.Flags().Changed("host"),
				publicURL:        publicURL,
				publicURLChanged: cmd.Flags().Changed("public-url"),
				drainRaw:         drainRaw,
				drainChanged:     cmd.Flags().Changed("drain"),
			})
		},
	}
	cmd.Flags().BoolVar(&initFlag, "init", false, tr(lang, "在自定义 --config-dir 尚未初始化时自动初始化配置", "Initialize an uninitialized custom --config-dir before starting"))
	cmd.Flags().StringVar(&host, "host", "", tr(lang, "首次初始化写入 config.yaml 的监听地址或 IP", "Initial listen host/IP when creating a new profile"))
	cmd.Flags().StringVar(&publicURL, "public-url", "", tr(lang, "对外展示的 HTTP(S) 根地址（默认读取 AKPROXY_PUBLIC_URL）", "Advertised external HTTP(S) root URL (defaults to AKPROXY_PUBLIC_URL)"))
	cmd.Flags().StringVar(&drainRaw, "drain", "", tr(lang, "优雅停机排空时长（覆盖 AKPROXY_DRAIN，默认 7s）", "Graceful shutdown drain timeout (overrides AKPROXY_DRAIN, default 7s)"))
	return cmd
}

type serveOpts struct {
	initProfile      bool
	host             string
	hostChanged      bool
	publicURL        string
	publicURLChanged bool
	drainRaw         string
	drainChanged     bool
}

func runServe(reqCtx context.Context, ctx *cliContext, opts serveOpts) error {
	if reqCtx == nil {
		reqCtx = context.Background()
	}
	if reqCtx.Err() != nil {
		return interruptedError(reqCtx.Err())
	}

	// 1. Validate ALL flags and env vars BEFORE acquiring lock or creating files.
	initialHost := ""
	if opts.hostChanged {
		trimmed := strings.TrimSpace(opts.host)
		if trimmed == "" {
			return usageError("empty_flag", map[string]string{"flag": "--host"}, nil)
		}
		validHost, err := validateListenHostFlag(trimmed, "")
		if err != nil {
			return err
		}
		initialHost = validHost
	} else if envHost := strings.TrimSpace(os.Getenv(envServeHostKey)); envHost != "" {
		validHost, err := validateListenHostFlag(envHost, envServeHostKey)
		if err != nil {
			return err
		}
		initialHost = validHost
	}

	portFlagSet := ctx.flagChanged("port")
	if !portFlagSet {
		if _, set, envErr := desktop.EnvPort(); set && envErr != nil {
			return usageError("invalid_port", map[string]string{
				"env":   desktop.EnvPortKey,
				"value": safeScalarFlagValue(os.Getenv(desktop.EnvPortKey)),
			}, nil)
		}
	}

	publicURL := ""
	if opts.publicURLChanged {
		trimmed := strings.TrimSpace(opts.publicURL)
		if trimmed == "" {
			return usageError("empty_flag", map[string]string{"flag": "--public-url"}, nil)
		}
		if containsControlRune(trimmed) {
			return usageError("invalid_public_url", nil, nil)
		}
		parsed, err := desktop.ParsePublicURL(trimmed)
		if err != nil {
			return usageError("invalid_public_url", nil, nil)
		}
		publicURL = parsed
	} else if rawEnvPub := strings.TrimSpace(os.Getenv(envPublicURLKey)); rawEnvPub != "" {
		if containsControlRune(rawEnvPub) {
			return usageError("invalid_public_url", map[string]string{"env": envPublicURLKey}, nil)
		}
		parsed, err := desktop.ParsePublicURL(rawEnvPub)
		if err != nil {
			return usageError("invalid_public_url", map[string]string{"env": envPublicURLKey}, nil)
		}
		publicURL = parsed
	}

	// Deterministic drain timeout: --drain > AKPROXY_DRAIN > 7s (zero hidden env magic).
	drainDur := defaultServeDrain
	if opts.drainChanged {
		trimmed := strings.TrimSpace(opts.drainRaw)
		if trimmed == "" {
			return usageError("empty_flag", map[string]string{"flag": "--drain"}, nil)
		}
		parsed, err := time.ParseDuration(trimmed)
		if err != nil || parsed <= 0 {
			return usageError("invalid_drain", map[string]string{"value": safeScalarFlagValue(trimmed)}, nil)
		}
		drainDur = parsed
	} else if rawEnvDrain := strings.TrimSpace(os.Getenv(envServeDrainKey)); rawEnvDrain != "" {
		parsed, err := time.ParseDuration(rawEnvDrain)
		if err != nil || parsed <= 0 {
			return usageError("invalid_drain", map[string]string{
				"env":   envServeDrainKey,
				"value": safeScalarFlagValue(rawEnvDrain),
			}, nil)
		}
		drainDur = parsed
	}

	paths, err := ctx.paths()
	if err != nil {
		return err
	}
	lang := ctx.lang(false, "", false, "")

	// Pre-check corrupt existing config or profile.json before touching .akproxy.lock.
	if _, statErr := os.Stat(paths.Config); statErr == nil {
		if _, initErr := desktop.IsProfileInitialized(paths); initErr != nil {
			return wrapWithOutcome(initErr, OutcomeUnchanged)
		}
	} else if !errors.Is(statErr, os.ErrNotExist) {
		return wrapWithOutcome(
			desktop.WrapAppError(desktop.ErrCodeConfigRead, "", "", nil, statErr),
			OutcomeUnchanged,
		)
	}
	if _, protoErr := desktop.ReadOwnershipProtocol(paths); protoErr != nil {
		return wrapWithOutcome(protoErr, OutcomeUnchanged)
	}

	// Avoid creating .akproxy.lock or missing dirs when a custom --config-dir
	// is uninitialized without --init and no lock file exists yet.
	lockPath := desktop.ProfileLockPath(paths.Root)
	if ctx.customConfigDir && !opts.initProfile {
		if _, statErr := os.Stat(lockPath); errors.Is(statErr, os.ErrNotExist) {
			initialized, initCheckErr := desktop.IsProfileInitialized(paths)
			if initCheckErr != nil {
				return wrapWithOutcome(initCheckErr, OutcomeUnchanged)
			}
			if !initialized {
				return newCLIError(ErrCodeConfigNotInitialized, OutcomeUnchanged, 2, "", map[string]string{
					"custom": "true",
					"dir":    paths.Root,
				}, nil)
			}
		}
	}

	// 2. Acquire host-lifetime exclusive .akproxy.lock (with brief bounded retry to avoid
	// false startup conflicts from transient sub-millisecond CLI lock probes).
	lockCtx, lockCancel := context.WithTimeout(reqCtx, 250*time.Millisecond)
	lock, err := desktop.AcquireProfileLockContext(lockCtx, paths.Root)
	lockCancel()
	if err != nil {
		if reqCtx.Err() != nil {
			return interruptedError(reqCtx.Err())
		}
		if errors.Is(err, desktop.ErrProfileLocked) {
			return newCLIError(ErrCodeCLIDaemonConflict, OutcomeUnchanged, 1, "", nil, err)
		}
		return wrapWithOutcome(err, OutcomeUnchanged)
	}
	defer func() {
		_ = lock.Release()
	}()

	// 3. Check profile initialization under the lock and track disk persistence honestly.
	persisted := false
	initialized, err := desktop.IsProfileInitialized(paths)
	if err != nil {
		return wrapWithOutcome(err, OutcomeUnchanged)
	}
	if !initialized {
		if ctx.customConfigDir && !opts.initProfile {
			return newCLIError(ErrCodeConfigNotInitialized, OutcomeUnchanged, 2, "", map[string]string{
				"custom": "true",
				"dir":    paths.Root,
			}, nil)
		}
		created, initErr := desktop.InitializeProfileLocked(lock, paths, initialHost)
		if initErr != nil {
			return wrapWithOutcome(initErr, OutcomeUnchanged)
		}
		if created {
			persisted = true
		}
	} else {
		proto, protoErr := desktop.ReadOwnershipProtocol(paths)
		if protoErr != nil {
			return wrapWithOutcome(protoErr, OutcomeUnchanged)
		}
		if proto < desktop.OwnershipProtocolVersion {
			if err := desktop.WriteOwnershipProtocol(paths); err != nil {
				return wrapWithOutcome(err, OutcomeUnchanged)
			}
			persisted = true
		}
	}

	startupOutcome := OutcomeUnchanged
	if persisted {
		startupOutcome = OutcomePersisted
	}

	// 4. Apply process-only --port override (without rewriting config.yaml).
	if portFlagSet {
		prevVal, hadPrev := os.LookupEnv(desktop.EnvPortKey)
		if err := os.Setenv(desktop.EnvPortKey, strconv.Itoa(int(ctx.flags.port))); err != nil {
			return wrapWithOutcome(err, startupOutcome)
		}
		defer func() {
			if hadPrev {
				_ = os.Setenv(desktop.EnvPortKey, prevVal)
			} else {
				_ = os.Unsetenv(desktop.EnvPortKey)
			}
		}()
	}

	// 5. Construct and start headless desktop.Runtime.
	rt, err := desktop.NewRuntimeWithOptions(desktop.RuntimeOptions{
		Paths:              paths,
		InitialHost:        initialHost,
		PublicURL:          publicURL,
		SkipEnsure:         true,
		DisableAgentDetect: true,
		DrainTimeout:       drainDur,
	})
	if err != nil {
		return wrapWithOutcome(err, startupOutcome)
	}
	defer rt.Shutdown()

	if err := rt.Start(); err != nil {
		return wrapWithOutcome(err, startupOutcome)
	}

	// 6. Start Tier 1 loopback control plane and publish runtime.json.
	ctrlSrv, err := control.NewServer(control.ServerConfig{
		Version: effectiveVersion(),
		Mode:    desktop.RuntimeModeHeadless,
		Runtime: rt,
	})
	if err != nil {
		_ = rt.Stop()
		return wrapWithOutcome(err, startupOutcome)
	}
	disc, err := ctrlSrv.Discovery()
	if err != nil {
		closeCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = ctrlSrv.Close(closeCtx)
		cancel()
		_ = rt.Stop()
		return wrapWithOutcome(err, startupOutcome)
	}
	if err := desktop.WriteRuntimeDiscovery(paths, disc); err != nil {
		closeCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = ctrlSrv.Close(closeCtx)
		cancel()
		_ = rt.Stop()
		return wrapWithOutcome(err, startupOutcome)
	}

	bound, _ := rt.BoundListen()
	boundAddr, _ := desktop.ClientURL(bound)
	appName := termsafe.Line(desktop.AppName())

	startLog := fmt.Sprintf("serve: started app=%s version=%s proxy=%s control=%s drain=%s",
		appName, effectiveVersion(), boundAddr, ctrlSrv.Addr(), drainDur)
	if publicURL != "" {
		startLog += " public_url=" + publicURL
	}
	_ = desktop.AppendLog(paths, startLog)

	if !ctx.flags.jsonOut {
		_, _ = fmt.Fprintln(ctx.stderr, tr(lang,
			fmt.Sprintf("%s 无头服务已启动：proxy=%s（control=%s，drain=%s）", appName, termsafe.Line(boundAddr), termsafe.Line(ctrlSrv.Addr()), drainDur),
			fmt.Sprintf("%s headless proxy listening on %s (control=%s, drain=%s)", appName, termsafe.Line(boundAddr), termsafe.Line(ctrlSrv.Addr()), drainDur),
		))
		if publicURL != "" {
			_, _ = fmt.Fprintf(ctx.stderr, "  public-url: %s\n", termsafe.Line(publicURL))
		}
	}

	// 7. Block until SIGINT/SIGTERM (or context cancel), then drain cleanly.
	<-reqCtx.Done()

	rt.BeginDrain()
	_ = desktop.AppendLog(paths, fmt.Sprintf("serve: draining proxy (timeout=%s)", drainDur))
	if !ctx.flags.jsonOut {
		_, _ = fmt.Fprintln(ctx.stderr, tr(lang,
			fmt.Sprintf("%s 收到退出信号，正在排空代理请求（最长 %s）...", appName, drainDur),
			fmt.Sprintf("%s received shutdown signal; draining proxy (up to %s)...", appName, drainDur),
		))
	}

	ctrlCloseCtx, ctrlCancel := context.WithTimeout(context.Background(), 2*time.Second)
	_ = ctrlSrv.Close(ctrlCloseCtx)
	ctrlCancel()
	_ = desktop.RemoveRuntimeDiscoveryIfMine(paths, disc)

	drainCtx, drainCancel := context.WithTimeout(context.Background(), drainDur)
	drainErr := rt.DrainAndStop(drainCtx)
	drainCancel()

	if drainErr != nil {
		_ = desktop.AppendLog(paths, fmt.Sprintf("serve: drain stop error: %v", drainErr))
		return wrapWithOutcome(drainErr, OutcomeApplied)
	}
	_ = desktop.AppendLog(paths, "serve: stopped cleanly")
	return nil
}

func startCommand(ctx *cliContext, lang Lang) *cobra.Command {
	var wait bool
	var timeoutRaw string
	cmd := &cobra.Command{
		Use:   "start",
		Short: tr(lang, "经本机 Tier 1 控制面启动内嵌代理服务", "Start the embedded proxy service on the running local host"),
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runServiceStartOrRestart(cmd.Context(), ctx, "start", wait, timeoutRaw, cmd.Flags().Changed("timeout"))
		},
	}
	cmd.Flags().BoolVar(&wait, "wait", false, tr(lang, "等待代理 /healthz 就绪", "Wait until proxy /healthz responds healthy"))
	cmd.Flags().StringVar(&timeoutRaw, "timeout", "", tr(lang, "配合 --wait 使用的等待超时时长（默认 15s）", "Wait timeout duration when --wait is set (default 15s)"))
	return cmd
}

func restartCommand(ctx *cliContext, lang Lang) *cobra.Command {
	var wait bool
	var timeoutRaw string
	cmd := &cobra.Command{
		Use:   "restart",
		Short: tr(lang, "经本机 Tier 1 控制面重启内嵌代理服务", "Restart the embedded proxy service on the running local host"),
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runServiceStartOrRestart(cmd.Context(), ctx, "restart", wait, timeoutRaw, cmd.Flags().Changed("timeout"))
		},
	}
	cmd.Flags().BoolVar(&wait, "wait", false, tr(lang, "重启后等待代理 /healthz 就绪", "Wait until proxy /healthz responds healthy after restart"))
	cmd.Flags().StringVar(&timeoutRaw, "timeout", "", tr(lang, "配合 --wait 使用的等待超时时长（默认 15s）", "Wait timeout duration when --wait is set (default 15s)"))
	return cmd
}

func stopCommand(ctx *cliContext, lang Lang) *cobra.Command {
	return &cobra.Command{
		Use:   "stop",
		Short: tr(lang, "经本机 Tier 1 控制面停止内嵌代理服务（需确认或 --yes）", "Stop the embedded proxy service on the running local host (requires confirmation or --yes)"),
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runServiceStop(cmd.Context(), ctx)
		},
	}
}

func portFixCommand(ctx *cliContext, lang Lang) *cobra.Command {
	return &cobra.Command{
		Use:   "port-fix",
		Short: tr(lang, "经本机 Tier 1 控制面自动切换到可用端口并启动代理", "Switch to an available port and start the proxy via the local host"),
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runServicePortFix(cmd.Context(), ctx)
		},
	}
}

func parseWaitTimeout(wait bool, raw string, timeoutChanged bool) (time.Duration, error) {
	if timeoutChanged && !wait {
		return 0, usageError("timeout_requires_wait", nil, nil)
	}
	if !wait {
		return 0, nil
	}
	if !timeoutChanged {
		return defaultServiceWait, nil
	}
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return 0, usageError("empty_flag", map[string]string{"flag": "--timeout"}, nil)
	}
	parsed, err := time.ParseDuration(trimmed)
	if err != nil || parsed <= 0 {
		return 0, usageError("invalid_timeout", map[string]string{"value": safeScalarFlagValue(trimmed)}, nil)
	}
	return parsed, nil
}

func runServiceStartOrRestart(reqCtx context.Context, ctx *cliContext, action string, wait bool, timeoutRaw string, timeoutChanged bool) error {
	if reqCtx == nil {
		reqCtx = context.Background()
	}
	if reqCtx.Err() != nil {
		return interruptedError(reqCtx.Err())
	}
	timeout, err := parseWaitTimeout(wait, timeoutRaw, timeoutChanged)
	if err != nil {
		return err
	}

	b, err := ctx.resolveBackend(reqCtx, true)
	if err != nil {
		return err
	}

	started := time.Now()
	var st *control.StatusPayload
	if action == "restart" {
		st, err = b.RestartService(reqCtx)
	} else {
		st, err = b.StartService(reqCtx)
	}
	if err != nil {
		return err
	}

	dto := serviceActionDTOFromStatus(action, b.Capabilities().Mode, st)
	if wait {
		dto.Waited = true
		targetOrigin := dto.BoundAddress
		if targetOrigin == "" {
			targetOrigin = dto.SavedAddress
		}
		if targetOrigin == "" {
			return newCLIError(desktop.ErrCodeServiceStartTimeout, OutcomeUnknown, 1, "", nil, nil)
		}
		healthy, waitErr := waitForProxyHealthy(reqCtx, strings.TrimRight(targetOrigin, "/")+"/healthz", timeout)
		if waitErr != nil {
			return waitErr
		}
		dto.Healthy = &healthy
		dto.ElapsedMs = time.Since(started).Milliseconds()
		if !healthy {
			return newCLIError(desktop.ErrCodeServiceStartTimeout, OutcomeApplied, 1, desktop.FixOpenSettingsService, nil, nil)
		}
	}

	return renderServiceAction(ctx, dto)
}

func runServiceStop(reqCtx context.Context, ctx *cliContext) error {
	if reqCtx == nil {
		reqCtx = context.Background()
	}
	if reqCtx.Err() != nil {
		return interruptedError(reqCtx.Err())
	}

	// Fail fast in non-TTY / --json mode when -y/--yes is missing.
	if err := requireInteractiveOrYes(ctx, "stop"); err != nil {
		return err
	}

	b, err := ctx.resolveBackend(reqCtx, true)
	if err != nil {
		return err
	}

	// If no live host is present, fail immediately with CLI_DAEMON_CONFLICT or SERVICE_NOT_RUNNING
	// instead of prompting on TTY for a stopped host.
	ipc, isIPC := b.(*localIPCBackend)
	if !isIPC {
		_, err := b.StopService(reqCtx)
		return err
	}

	lang := ctx.lang(false, "", false, "")
	if !ctx.flags.yes {
		target := ""
		if ipc.status != nil && strings.TrimSpace(ipc.status.ProxyAddr) != "" {
			target = ipc.status.ProxyAddr
		}
		summary := tr(lang,
			"即将停止本机代理服务，当前连接与 Coding Agent 请求将中断。",
			"This will stop the local proxy service and interrupt active client requests.",
		)
		if target != "" {
			summary = tr(lang,
				fmt.Sprintf("即将停止本机代理服务 (%s)，当前连接与 Coding Agent 请求将中断。", termsafe.Line(target)),
				fmt.Sprintf("This will stop the local proxy service at %s and interrupt active client requests.", termsafe.Line(target)),
			)
		}
		if err := requireConfirmation(reqCtx, ctx, lang, "stop", summary); err != nil {
			return err
		}
	}

	st, err := b.StopService(reqCtx)
	if err != nil {
		return err
	}
	dto := serviceActionDTOFromStatus("stop", b.Capabilities().Mode, st)
	return renderServiceAction(ctx, dto)
}

func runServicePortFix(reqCtx context.Context, ctx *cliContext) error {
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
	st, err := b.PortFix(reqCtx)
	if err != nil {
		return err
	}
	dto := serviceActionDTOFromStatus("port-fix", b.Capabilities().Mode, st)
	return renderServiceAction(ctx, dto)
}

func serviceActionDTOFromStatus(action string, mode BackendMode, st *control.StatusPayload) ServiceActionDTO {
	dto := ServiceActionDTO{
		SchemaVersion: cliSchemaVersion,
		Action:        action,
		BackendMode:   mode,
	}
	if st == nil {
		return dto
	}
	dto.Running = st.ProxyRunning
	dto.SavedAddress = st.SavedAddress
	dto.PublicURL = st.PublicURL
	dto.Port = st.Port
	if strings.TrimSpace(st.ProxyAddr) != "" {
		if norm, _, err := normalizeLiveProxyOrigin(st.ProxyAddr, st.ProxyTLS); err == nil {
			dto.BoundAddress = norm
		} else {
			dto.BoundAddress = st.ProxyAddr
		}
	}
	return dto
}

func renderServiceAction(ctx *cliContext, dto ServiceActionDTO) error {
	if ctx.flags.jsonOut {
		return wrapPostMutationOutputError(writeJSONOut(ctx.stdout, dto), OutcomeApplied)
	}
	lang := ctx.lang(false, "", false, "")
	addr := dto.BoundAddress
	if addr == "" {
		addr = dto.SavedAddress
	}

	var line string
	switch dto.Action {
	case "start":
		if addr != "" {
			line = tr(lang, fmt.Sprintf("代理服务已启动：%s", termsafe.Line(addr)), fmt.Sprintf("Proxy service started: %s", termsafe.Line(addr)))
		} else {
			line = tr(lang, "代理服务已启动", "Proxy service started")
		}
	case "stop":
		line = tr(lang, "代理服务已停止", "Proxy service stopped")
	case "restart":
		if addr != "" {
			line = tr(lang, fmt.Sprintf("代理服务已重启：%s", termsafe.Line(addr)), fmt.Sprintf("Proxy service restarted: %s", termsafe.Line(addr)))
		} else {
			line = tr(lang, "代理服务已重启", "Proxy service restarted")
		}
	case "port-fix":
		if dto.Port > 0 && addr != "" {
			line = tr(lang,
				fmt.Sprintf("已切换至可用端口 %d 并启动代理：%s", dto.Port, termsafe.Line(addr)),
				fmt.Sprintf("Switched to available port %d and started proxy: %s", dto.Port, termsafe.Line(addr)),
			)
		} else if addr != "" {
			line = tr(lang, fmt.Sprintf("已切换至可用端口并启动代理：%s", termsafe.Line(addr)), fmt.Sprintf("Switched to an available port and started proxy: %s", termsafe.Line(addr)))
		} else {
			line = tr(lang, "已切换至可用端口并启动代理", "Switched to an available port and started proxy")
		}
	}
	_, err := fmt.Fprintln(ctx.stdout, line)
	return wrapPostMutationOutputError(err, OutcomeApplied)
}

func waitForProxyHealthy(reqCtx context.Context, healthURL string, timeout time.Duration) (bool, error) {
	deadline := time.Now().Add(timeout)
	for {
		if reqCtx.Err() != nil {
			return false, interruptedError(reqCtx.Err())
		}
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return false, nil
		}
		probeTimeout := min(3*time.Second, remaining)
		ok, _, probeErr := probeHealthURL(reqCtx, healthURL, probeTimeout, true)
		if probeErr != nil && isInterruptError(probeErr) {
			return false, probeErr
		}
		if reqCtx.Err() != nil {
			return false, interruptedError(reqCtx.Err())
		}
		if ok {
			return true, nil
		}
		if !time.Now().Before(deadline) {
			return false, nil
		}
		sleepDur := healthcheckPollInterval
		if rem := time.Until(deadline); rem < sleepDur {
			sleepDur = rem
		}
		if sleepDur <= 0 {
			return false, nil
		}
		timer := time.NewTimer(sleepDur)
		select {
		case <-reqCtx.Done():
			timer.Stop()
			return false, interruptedError(reqCtx.Err())
		case <-timer.C:
		}
	}
}

func validateListenHostFlag(raw, envKey string) (string, error) {
	host := strings.TrimSpace(raw)
	if host == "" {
		return "127.0.0.1", nil
	}
	bad := func() error {
		params := map[string]string{}
		if envKey != "" {
			params["env"] = envKey
		} else {
			params["value"] = safeScalarFlagValue(host)
		}
		return usageError("invalid_host", params, nil)
	}
	if containsControlRune(host) || strings.Contains(host, "://") || strings.ContainsAny(host, " \t\r\n/@?#\\") {
		return "", bad()
	}
	if host == "0.0.0.0" {
		return host, nil
	}
	if host == "::" || host == "[::]" {
		return "[::]", nil
	}
	if strings.HasPrefix(host, "[") || strings.HasSuffix(host, "]") {
		if !strings.HasPrefix(host, "[") || !strings.HasSuffix(host, "]") {
			return "", bad()
		}
		inner := host[1 : len(host)-1]
		if !strings.Contains(inner, ":") || net.ParseIP(inner) == nil {
			return "", bad()
		}
		return "[" + net.ParseIP(inner).String() + "]", nil
	}
	if strings.Contains(host, ":") {
		ip := net.ParseIP(host)
		if ip == nil {
			return "", bad()
		}
		return "[" + ip.String() + "]", nil
	}
	return host, nil
}
