package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode"

	"akproxy/internal/desktop"
	"akproxy/internal/termsafe"
)

// Lang is a resolved CLI display language.
type Lang string

const (
	LangZH Lang = "zh-CN"
	LangEN Lang = "en"
)

// normalizeLangChoice validates a --lang flag value ("zh-CN", "en", or "system").
func normalizeLangChoice(raw string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "zh-cn":
		return "zh-CN", true
	case "en":
		return "en", true
	case "system":
		return "system", true
	default:
		return "", false
	}
}

func parseLocaleTag(raw string) (Lang, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", false
	}
	if i := strings.IndexAny(trimmed, ".@"); i >= 0 {
		trimmed = trimmed[:i]
	}
	code := strings.ToLower(strings.ReplaceAll(trimmed, "_", "-"))
	if code == "en" || strings.HasPrefix(code, "en-") {
		return LangEN, true
	}
	if code == "zh" || strings.HasPrefix(code, "zh-") {
		return LangZH, true
	}
	return "", false
}

var osLocaleDetector = detectOSLocale

func detectSystemLang() Lang {
	for _, key := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
		raw := strings.TrimSpace(os.Getenv(key))
		if raw == "" {
			continue
		}
		if lang, ok := parseLocaleTag(raw); ok {
			return lang
		}
		return LangZH
	}
	if osLoc := strings.TrimSpace(osLocaleDetector()); osLoc != "" {
		if lang, ok := parseLocaleTag(osLoc); ok {
			return lang
		}
	}
	return LangZH
}

// resolveLang applies the documented precedence:
// --lang > AKPROXY_LANG > app.json language > OS locale > zh-CN.
// When configRoot is empty, app.json is skipped (preserving fast-path isolation).
func resolveLang(flagVal string, flagSet bool, configRoot string) Lang {
	if flagSet {
		if choice, ok := normalizeLangChoice(flagVal); ok {
			switch choice {
			case "zh-CN":
				return LangZH
			case "en":
				return LangEN
			case "system":
				return detectSystemLang()
			}
		}
	}
	if env := strings.TrimSpace(os.Getenv("AKPROXY_LANG")); env != "" {
		if choice, ok := normalizeLangChoice(env); ok {
			switch choice {
			case "zh-CN":
				return LangZH
			case "en":
				return LangEN
			case "system":
				return detectSystemLang()
			}
		}
		if lang, ok := parseLocaleTag(env); ok {
			return lang
		}
	}
	if strings.TrimSpace(configRoot) != "" {
		if info, err := os.Stat(filepath.Join(configRoot, "app.json")); err == nil && info.Mode().IsRegular() {
			prefs := desktop.ReadAppPrefs(configRoot)
			switch prefs.Language {
			case "zh-CN":
				return LangZH
			case "en":
				return LangEN
			}
		}
	}
	return detectSystemLang()
}

func containsHan(s string) bool {
	for _, r := range s {
		if unicode.Is(unicode.Han, r) {
			return true
		}
	}
	return false
}

func paramSafe(params map[string]string, key string) string {
	if len(params) == 0 {
		return ""
	}
	return redactSecrets(termsafe.Line(params[key]))
}

func tr(lang Lang, zh, en string) string {
	if lang == LangEN {
		return en
	}
	return zh
}

// allKnownErrorCodes lists every structured desktop and CLI error code covered
// by formatErrorMessage.
func allKnownErrorCodes() []desktop.ErrorCode {
	return []desktop.ErrorCode{
		// desktop service & listener errors
		desktop.ErrCodePortInUse,
		desktop.ErrCodeNoAvailablePort,
		desktop.ErrCodeNoClientKeys,
		desktop.ErrCodeDuplicateClientKey,
		desktop.ErrCodeInvalidPort,
		desktop.ErrCodeInvalidListenHost,
		desktop.ErrCodeInvalidListenScope,
		desktop.ErrCodeInvalidProxyURL,
		desktop.ErrCodeInvalidRouting,
		desktop.ErrCodeTLSCertRequired,
		desktop.ErrCodeInvalidAuthDir,
		desktop.ErrCodeServiceNotRunning,
		desktop.ErrCodeServiceAlreadyUp,
		desktop.ErrCodeServiceStartFailed,
		desktop.ErrCodeServiceStartTimeout,
		desktop.ErrCodeServiceStopTimeout,

		// desktop upstream, network & probe errors
		desktop.ErrCodeRegionBlocked,
		desktop.ErrCodeGitHubRateLimit,
		desktop.ErrCodeInvalidBaseURL,
		desktop.ErrCodeEmptyAPIKey,
		desktop.ErrCodeAuthInvalid,
		desktop.ErrCodeUpstreamUnreachable,
		desktop.ErrCodeUpstreamTimeout,
		desktop.ErrCodeTLSError,
		desktop.ErrCodeNoModelsDetected,
		desktop.ErrCodeModelsReadFailed,
		desktop.ErrCodeDuplicateSource,
		desktop.ErrCodeUnsupportedProvider,
		desktop.ErrCodeTemplateNotSelected,
		desktop.ErrCodeTemplateNotProxy,
		desktop.ErrCodeCatalogUnavailable,
		desktop.ErrCodeKeyValidationFailed,

		// desktop account & login errors
		desktop.ErrCodeInvalidCallback,
		desktop.ErrCodeLoginExpired,
		desktop.ErrCodeLoginInProgress,
		desktop.ErrCodeLoginCancelled,
		desktop.ErrCodeLoginFailed,
		desktop.ErrCodeDeviceCodeExpired,
		desktop.ErrCodeDeviceAuthDenied,
		desktop.ErrCodeAccountMismatch,
		desktop.ErrCodeInvalidAccount,
		desktop.ErrCodeAccountReadFailed,
		desktop.ErrCodeAccountDelFailed,
		desktop.ErrCodeNotFound,

		// desktop quota errors
		desktop.ErrCodeQuotaNoToken,
		desktop.ErrCodeQuotaUnavailable,
		desktop.ErrCodeQuotaNoWindows,
		desktop.ErrCodeQuotaParseFailed,
		desktop.ErrCodeSubscriptionExpired,

		// desktop app, config, CLI & updater errors
		desktop.ErrCodeAppNotReady,
		desktop.ErrCodeInvalidLanguage,
		desktop.ErrCodeInvalidCheckInterval,
		desktop.ErrCodeUpdateDevBuild,
		desktop.ErrCodeUpdateBusy,
		desktop.ErrCodeUpdateMissingChecksum,
		desktop.ErrCodeConfigRead,
		desktop.ErrCodeConfigWrite,
		desktop.ErrCodeCLIInstallFailed,
		desktop.ErrCodeUnknown,

		// CLI-local errors
		ErrCodeCLIUsage,
		ErrCodeCLINonInteractive,
		ErrCodeCLIConfirmRequired,
		ErrCodeCLIAgentNotFound,
		ErrCodeCLINoModels,
		ErrCodeCLIRemoteUnsupported,
		ErrCodeRemoteAPIDisabled,
		ErrCodeConfigNotInitialized,
		ErrCodeCLIMigrationRequired,
		ErrCodeCLIDaemonConflict,
		ErrCodeCLIStaleDaemon,
		ErrCodeCLIInterrupted,
	}
}

// formatErrorMessage renders a localized error message strictly from
// (appErr.Code, appErr.Params, lang), never leaking untranslated Chinese
// desktop.AppError.Message strings under --lang en.
func formatErrorMessage(appErr *desktop.AppError, lang Lang) string {
	if appErr == nil {
		return tr(lang, "操作失败", "Operation failed")
	}
	p := appErr.Params
	appName := termsafe.Line(desktop.AppName())

	switch appErr.Code {
	// --- CLI-local error codes ---
	case ErrCodeCLIUsage:
		return formatUsageErrorMessage(p, lang)
	case ErrCodeCLINonInteractive:
		switch paramSafe(p, "reason") {
		case "secret_required":
			return tr(lang, "当前为非交互终端或启用了 --json，无法提示输入密钥", "Cannot prompt for secret in non-interactive or --json mode")
		case "device_login_json":
			if svc := paramSafe(p, "service"); svc != "" {
				return tr(lang, fmt.Sprintf("%s 使用交互式设备码登录，不支持 --json 模式", svc), fmt.Sprintf("Interactive device-code sign-in for %s does not support --json mode", svc))
			}
			return tr(lang, "交互式设备码登录不支持 --json 模式", "Interactive device-code sign-in does not support --json mode")
		}
		return tr(lang, "当前为非交互终端或启用了 --json，无法打开交互选择器", "Interactive picker is unavailable in non-interactive or --json mode")
	case ErrCodeCLIConfirmRequired:
		return tr(lang, "此操作需要确认，请在非交互模式下传入 --yes", "Confirmation is required; pass --yes in non-interactive mode")
	case ErrCodeCLIAgentNotFound:
		if agent := paramSafe(p, "agent"); agent != "" {
			return tr(lang, fmt.Sprintf("找不到 %s", agent), fmt.Sprintf("Could not find %s on PATH", agent))
		}
		return tr(lang, "找不到目标 Coding Agent 程序", "Could not find target coding agent binary")
	case ErrCodeCLINoModels:
		return tr(lang, "暂无可选模型", "No available models")
	case ErrCodeCLIRemoteUnsupported:
		return tr(lang, "远程 --server 模式不支持此操作", "This operation is not supported over remote --server")
	case ErrCodeRemoteAPIDisabled:
		return tr(lang, "服务端未配置 AKPROXY_WEB_TOKEN，远程管理 API 已禁用", "Remote management API is disabled because AKPROXY_WEB_TOKEN is not set")
	case ErrCodeConfigNotInitialized:
		if paramSafe(p, "custom") == "true" {
			if dir := paramSafe(p, "dir"); dir != "" {
				return tr(lang, fmt.Sprintf("配置目录尚未初始化: %s", dir), fmt.Sprintf("Configuration directory is not initialized: %s", dir))
			}
			return tr(lang, "指定的配置目录尚未初始化", "Configuration directory is not initialized")
		}
		return tr(lang, fmt.Sprintf("配置尚未初始化，请先打开 %s", appName), fmt.Sprintf("Configuration is not initialized; open %s first", appName))
	case ErrCodeCLIMigrationRequired:
		return tr(lang, "旧版配置目录需要先完成锁协议迁移", "Legacy configuration profile requires ownership lock migration first")
	case ErrCodeCLIDaemonConflict:
		return tr(lang, "配置目录正被其他进程占用且控制面不可达", "Configuration directory is locked by another process and its control plane is unreachable")
	case ErrCodeCLIStaleDaemon:
		return tr(lang, "运行中的宿主版本过旧，不支持此命令", "Running host is too old for this command")
	case ErrCodeCLIInterrupted:
		return tr(lang, "操作已取消", "Operation canceled")

	// --- Desktop service & listener errors ---
	case desktop.ErrCodePortInUse:
		if port := paramSafe(p, "port"); port != "" {
			return tr(lang, fmt.Sprintf("端口 %s 已被其他程序占用", port), fmt.Sprintf("Port %s is already in use", port))
		}
		return tr(lang, "当前监听端口已被其他程序占用", "Listen port is already in use")
	case desktop.ErrCodeNoAvailablePort:
		return tr(lang, "找不到可用端口", "No available port found")
	case desktop.ErrCodeNoClientKeys:
		return tr(lang, "没有可用的客户端密钥", "No client API key is configured")
	case desktop.ErrCodeDuplicateClientKey:
		return tr(lang, "客户端密钥不能重复", "Client API keys must be unique")
	case desktop.ErrCodeInvalidPort:
		if env := paramSafe(p, "env"); env != "" {
			return tr(lang, fmt.Sprintf("%s 需填写 1 到 65535 之间的端口", env), fmt.Sprintf("%s must be a port between 1 and 65535", env))
		}
		return tr(lang, "端口需填写 1 到 65535 之间的数字", "Port must be between 1 and 65535")
	case desktop.ErrCodeInvalidListenHost:
		if paramSafe(p, "reason") == "empty" {
			return tr(lang, "请填写自定义监听地址", "Enter a custom listen host")
		}
		return tr(lang, "监听地址格式无效", "Invalid listen address")
	case desktop.ErrCodeInvalidListenScope:
		return tr(lang, "监听范围无效", "Invalid listen scope")
	case desktop.ErrCodeInvalidProxyURL:
		return tr(lang, "出站代理地址无效", "Invalid outbound proxy URL")
	case desktop.ErrCodeInvalidRouting:
		return tr(lang, "路由策略无效", "Invalid routing strategy")
	case desktop.ErrCodeTLSCertRequired:
		return tr(lang, "打开 TLS 时必须提供证书和私钥路径", "TLS requires certificate and private key paths")
	case desktop.ErrCodeInvalidAuthDir:
		return tr(lang, "账号目录必须留在这个应用里", "Account directory must belong to this app")
	case desktop.ErrCodeServiceNotRunning:
		return tr(lang, "本机代理尚未启动", "Local proxy is not running")
	case desktop.ErrCodeServiceAlreadyUp:
		return tr(lang, "本机代理已经在运行", "Local proxy is already running")
	case desktop.ErrCodeServiceStartFailed:
		switch paramSafe(p, "reason") {
		case "create":
			return tr(lang, "服务无法创建", "Could not create the service")
		case "exited":
			return tr(lang, "服务启动后立即退出", "Service exited immediately after starting")
		default:
			return tr(lang, "服务启动失败", "Could not start the service")
		}
	case desktop.ErrCodeServiceStartTimeout:
		return tr(lang, "本机代理启动超时", "Local proxy timed out starting")
	case desktop.ErrCodeServiceStopTimeout:
		return tr(lang, "停止服务超时", "Timed out stopping the service")

	// --- Desktop upstream, network & probe errors ---
	case desktop.ErrCodeRegionBlocked:
		return tr(lang, "当前地区不受支持，请检查出站代理和节点地区", "This region is unsupported; check your outbound proxy and exit region")
	case desktop.ErrCodeGitHubRateLimit:
		if resetAt := paramSafe(p, "resetAt"); resetAt != "" {
			return tr(lang, fmt.Sprintf("GitHub 请求频率受限（约 %s 恢复）", resetAt), fmt.Sprintf("GitHub rate limit reached (resets around %s)", resetAt))
		}
		return tr(lang, "GitHub 请求频率受限", "GitHub rate limit reached")
	case desktop.ErrCodeInvalidBaseURL:
		switch paramSafe(p, "reason") {
		case "empty":
			return tr(lang, "Base URL 不能为空", "Base URL cannot be empty")
		case "scheme":
			return tr(lang, "Base URL 仅支持 http 或 https", "Base URL must use http or https")
		case "host":
			return tr(lang, "Base URL 缺少主机名", "Base URL is missing a hostname")
		default:
			return tr(lang, "Base URL 格式无效", "Invalid Base URL format")
		}
	case desktop.ErrCodeEmptyAPIKey:
		return tr(lang, "API Key 不能为空", "API key cannot be empty")
	case desktop.ErrCodeAuthInvalid:
		if status := paramSafe(p, "status"); status != "" {
			return tr(lang, fmt.Sprintf("API Key 无效或无权限（HTTP %s）", status), fmt.Sprintf("Invalid API key or insufficient permissions (HTTP %s)", status))
		}
		return tr(lang, "API Key 无效或无权限", "Invalid API key or insufficient permissions")
	case desktop.ErrCodeUpstreamUnreachable:
		return tr(lang, "无法连接到目标服务，请检查地址与网络", "Could not connect to the target service; check the URL and network")
	case desktop.ErrCodeUpstreamTimeout:
		return tr(lang, "请求超时，请检查网络连接或出站代理", "Request timed out; check your network or outbound proxy")
	case desktop.ErrCodeTLSError:
		return tr(lang, "TLS 证书校验失败，请检查证书或代理设置", "TLS certificate verification failed; check certificate or proxy settings")
	case desktop.ErrCodeNoModelsDetected:
		return tr(lang, "未检测到可用模型，请检查地址与密钥", "No available models detected; check the URL and API key")
	case desktop.ErrCodeModelsReadFailed:
		if status := paramSafe(p, "status"); status != "" {
			return tr(lang, fmt.Sprintf("读取模型列表失败（HTTP %s）", status), fmt.Sprintf("Model list request failed (HTTP %s)", status))
		}
		switch paramSafe(p, "reason") {
		case "size":
			return tr(lang, "模型列表响应无法读取或过大", "Model list response could not be read or is too large")
		case "format":
			return tr(lang, "模型列表格式无效", "Invalid model list format")
		default:
			return tr(lang, "无法读取模型列表，请检查服务连接与 TLS 证书", "Could not read the model list; check proxy connection and TLS certificate")
		}
	case desktop.ErrCodeDuplicateSource:
		switch paramSafe(p, "kind") {
		case "account":
			return tr(lang, "该账号已添加", "This account has already been added")
		case "custom":
			return tr(lang, "该自定义 API 已添加", "This custom API source has already been added")
		default:
			return tr(lang, "该来源已经添加过了", "This source has already been added")
		}
	case desktop.ErrCodeUnsupportedProvider:
		switch paramSafe(p, "reason") {
		case "browser_login":
			return tr(lang, "该提供商不支持浏览器登录", "This provider does not support browser sign-in")
		case "refresh":
			return tr(lang, "该账号类型不支持目录刷新", "This account type does not support catalog refresh")
		}
		if provider := paramSafe(p, "provider"); provider != "" {
			return tr(lang, fmt.Sprintf("不支持的提供商: %s", provider), fmt.Sprintf("Unsupported provider: %s", provider))
		}
		return tr(lang, "不支持的上游类型", "Unsupported provider type")
	case desktop.ErrCodeTemplateNotSelected:
		return tr(lang, "未选择提供商模板", "No provider template selected")
	case desktop.ErrCodeTemplateNotProxy:
		return tr(lang, "该提供商模板不支持反代", "This provider template cannot be proxied")
	case desktop.ErrCodeCatalogUnavailable:
		if status := paramSafe(p, "status"); status != "" {
			return tr(lang, fmt.Sprintf("拉取提供商目录失败（HTTP %s）", status), fmt.Sprintf("Failed to fetch provider catalog (HTTP %s)", status))
		}
		if provider := paramSafe(p, "provider"); provider != "" {
			return tr(lang, fmt.Sprintf("目录中未找到 %s", provider), fmt.Sprintf("%s was not found in the provider catalog", provider))
		}
		return tr(lang, "提供商目录暂时不可用", "Provider catalog is unavailable")
	case desktop.ErrCodeKeyValidationFailed:
		if provider := paramSafe(p, "provider"); provider != "" {
			return tr(lang, fmt.Sprintf("校验 %s API Key 失败，请检查密钥与网络", provider), fmt.Sprintf("Failed to verify %s API key; check your key and network", provider))
		}
		return tr(lang, "校验 API Key 失败，请检查密钥与网络", "Failed to verify API key; check your key and network")

	// --- Desktop account & login errors ---
	case desktop.ErrCodeInvalidCallback:
		return tr(lang, "请粘贴本次授权完成后的完整本机跳转地址", "Paste the full localhost callback URL from this sign-in")
	case desktop.ErrCodeLoginExpired:
		return tr(lang, "本次授权链接已超时失效", "This sign-in link has expired")
	case desktop.ErrCodeLoginInProgress:
		return tr(lang, "已有登录正在进行，请先完成或取消", "A sign-in is already in progress; finish or cancel it first")
	case desktop.ErrCodeLoginCancelled:
		return tr(lang, "已取消登录", "Sign-in was canceled")
	case desktop.ErrCodeLoginFailed:
		if paramSafe(p, "reason") == "no_account" {
			return tr(lang, "上游没有返回账号", "Provider returned no account")
		}
		if provider := paramSafe(p, "provider"); provider != "" {
			switch paramSafe(p, "reason") {
			case "config":
				return tr(lang, fmt.Sprintf("%s 配置不可用", provider), fmt.Sprintf("%s configuration is unavailable", provider))
			case "code_request":
				return tr(lang, fmt.Sprintf("获取 %s 验证码失败", provider), fmt.Sprintf("Failed to request %s verification code", provider))
			case "invalid_code":
				return tr(lang, fmt.Sprintf("%s 没有返回有效的验证码或验证链接", provider), fmt.Sprintf("%s did not return a valid verification code or link", provider))
			case "invalid_url":
				return tr(lang, fmt.Sprintf("%s 返回了无效的验证链接", provider), fmt.Sprintf("%s returned an invalid verification link", provider))
			case "no_token":
				return tr(lang, fmt.Sprintf("%s 没有返回登录令牌", provider), fmt.Sprintf("%s did not return a sign-in token", provider))
			case "key_issue":
				return tr(lang, fmt.Sprintf("%s 订阅密钥签发失败", provider), fmt.Sprintf("Failed to issue %s subscription key", provider))
			case "no_key":
				return tr(lang, fmt.Sprintf("%s 没有返回可用的订阅密钥", provider), fmt.Sprintf("%s did not return a usable subscription key", provider))
			default:
				return tr(lang, fmt.Sprintf("%s 授权失败", provider), fmt.Sprintf("%s authorization failed", provider))
			}
		}
		return tr(lang, "登录失败", "Sign-in failed")
	case desktop.ErrCodeDeviceCodeExpired:
		if provider := paramSafe(p, "provider"); provider != "" {
			return tr(lang, fmt.Sprintf("%s 验证码已过期", provider), fmt.Sprintf("%s verification code expired", provider))
		}
		return tr(lang, "验证码已过期", "Verification code expired")
	case desktop.ErrCodeDeviceAuthDenied:
		if provider := paramSafe(p, "provider"); provider != "" {
			return tr(lang, fmt.Sprintf("%s 授权已拒绝", provider), fmt.Sprintf("%s authorization was denied", provider))
		}
		return tr(lang, "授权已拒绝", "Authorization was denied")
	case desktop.ErrCodeAccountMismatch:
		if paramSafe(p, "reason") == "legacy_kimi_timestamp" {
			return tr(lang, "旧版 Kimi 时间戳账号缺少稳定身份标识，无法原地重新授权", "Legacy timestamp-based Kimi account lacks a stable identity and cannot be reauthorized in place")
		}
		return tr(lang, "重新授权得到的不是所选账号，请在浏览器中选择原账号", "Signed-in account does not match the original account")
	case desktop.ErrCodeInvalidAccount:
		if paramSafe(p, "reason") == "empty" {
			return tr(lang, "没有指定账号", "No account was specified")
		}
		return tr(lang, "账号无效", "Invalid account")
	case desktop.ErrCodeAccountReadFailed:
		return tr(lang, "读取账号失败", "Could not read accounts")
	case desktop.ErrCodeAccountDelFailed:
		return tr(lang, "删除账号失败", "Could not delete account")
	case desktop.ErrCodeNotFound:
		switch paramSafe(p, "resource") {
		case "account":
			return tr(lang, "账号不存在", "Account not found")
		case "original_account":
			return tr(lang, "原账号已不存在", "Original account no longer exists")
		case "source":
			return tr(lang, "来源不存在", "Source not found")
		case "client_key":
			return tr(lang, "找不到匹配的客户端密钥", "Client key not found")
		case "setting":
			if k := paramSafe(p, "key"); k != "" {
				return tr(lang, fmt.Sprintf("未知的设置项: %s", k), fmt.Sprintf("Unknown setting key: %s", k))
			}
			return tr(lang, "未知的设置项", "Unknown setting key")
		case "model":
			if m := paramSafe(p, "model"); m != "" {
				return tr(lang, fmt.Sprintf("实时模型列表中不存在模型: %s", m), fmt.Sprintf("Model not found in live catalog: %s", m))
			}
			return tr(lang, "模型不存在", "Model not found")
		default:
			return tr(lang, "找不到对应项目", "Item not found")
		}

	// --- Desktop quota errors ---
	case desktop.ErrCodeQuotaNoToken:
		if provider := paramSafe(p, "provider"); provider != "" {
			return tr(lang, fmt.Sprintf("这个账号没有可用的 %s 授权令牌", provider), fmt.Sprintf("This account has no usable %s authorization token", provider))
		}
		return tr(lang, "这个账号没有可用的登录令牌", "This account has no usable sign-in token")
	case desktop.ErrCodeQuotaUnavailable:
		if status := paramSafe(p, "status"); status != "" {
			return tr(lang, fmt.Sprintf("额度接口返回 %s", status), fmt.Sprintf("Quota API returned HTTP %s", status))
		}
		if provider := paramSafe(p, "provider"); provider != "" {
			return tr(lang, fmt.Sprintf("%s 额度暂时读不到", provider), fmt.Sprintf("%s quota is unavailable right now", provider))
		}
		return tr(lang, "额度暂时读不到", "Quota is unavailable right now")
	case desktop.ErrCodeQuotaNoWindows:
		return tr(lang, "额度响应里没有可用的窗口", "Quota response contains no usable windows")
	case desktop.ErrCodeQuotaParseFailed:
		return tr(lang, "额度响应无法解析", "Could not parse quota response")
	case desktop.ErrCodeSubscriptionExpired:
		if provider := paramSafe(p, "provider"); provider != "" {
			if provider == "Meta" {
				return tr(lang, "Meta 账号没有可用的 Muse 订阅", "This Meta account has no active Muse subscription")
			}
			return tr(lang, fmt.Sprintf("%s 订阅已过期", provider), fmt.Sprintf("%s subscription ended", provider))
		}
		return tr(lang, "订阅不可用或已过期", "Subscription is unavailable or expired")

	// --- Desktop app, config, CLI & updater errors ---
	case desktop.ErrCodeAppNotReady:
		return tr(lang, "应用还没有准备好", "Application is not ready yet")
	case desktop.ErrCodeInvalidLanguage:
		return tr(lang, "界面语言无效", "Invalid language")
	case desktop.ErrCodeInvalidCheckInterval:
		if maxHours := paramSafe(p, "maxHours"); maxHours != "" {
			return tr(lang, fmt.Sprintf("检查间隔需填写 1 到 %s 之间的小时数", maxHours), fmt.Sprintf("Check interval must be between 1 and %s hours", maxHours))
		}
		return tr(lang, "检查间隔无效", "Invalid check interval")
	case desktop.ErrCodeUpdateDevBuild:
		return tr(lang, "开发版本不执行更新", "Development builds do not self-update")
	case desktop.ErrCodeUpdateBusy:
		return tr(lang, "更新正在进行中", "An update is already in progress")
	case desktop.ErrCodeUpdateMissingChecksum:
		return tr(lang, "更新缺少有效的 SHA-256 校验信息", "Update is missing a valid SHA-256 checksum")
	case desktop.ErrCodeConfigRead:
		if paramSafe(p, "resource") == "sources" {
			return tr(lang, "读取 API 上游列表失败", "Could not read API sources")
		}
		if paramSafe(p, "resource") == "model" {
			return tr(lang, "读取默认模型选择失败", "Could not read saved default model")
		}
		return tr(lang, "读取本地配置失败", "Could not read local configuration")
	case desktop.ErrCodeConfigWrite:
		if paramSafe(p, "resource") == "model" {
			return tr(lang, "保存默认模型选择失败", "Could not save default model")
		}
		if paramSafe(p, "resource") == "launch" {
			if agent := paramSafe(p, "agent"); agent != "" {
				return tr(lang, fmt.Sprintf("准备 %s 临时启动配置失败", agent), fmt.Sprintf("Could not prepare temporary launch config for %s", agent))
			}
			return tr(lang, "准备临时启动配置失败", "Could not prepare temporary launch configuration")
		}
		return tr(lang, "保存本地配置失败，请检查磁盘权限", "Could not write local configuration; check file permissions")
	case desktop.ErrCodeCLIInstallFailed:
		switch paramSafe(p, "reason") {
		case "home":
			return tr(lang, "找不到用户目录", "Could not find user home directory")
		case "missing_cli":
			return tr(lang, "找不到随附的命令行程序", "Bundled CLI binary is missing")
		case "mkdir":
			return tr(lang, "无法创建命令目录", "Could not create CLI install directory")
		case "replace":
			return tr(lang, fmt.Sprintf("无法替换已有的 %s 命令", appName), fmt.Sprintf("Could not replace existing %s command", appName))
		case "remove":
			return tr(lang, fmt.Sprintf("无法移除 %s 命令", appName), fmt.Sprintf("Could not remove %s command", appName))
		case "path":
			return tr(lang, "无法写入终端 PATH", "Could not update terminal PATH")
		default:
			return tr(lang, fmt.Sprintf("安装终端命令 %s 失败", appName), fmt.Sprintf("Could not install %s CLI command", appName))
		}

	default:
		// Never leak raw Chinese desktop.AppError.Message under --lang en.
		raw := redactSecrets(termsafe.Line(appErr.Message))
		if lang == LangEN {
			if raw != "" && !containsHan(raw) {
				return raw
			}
			return "Operation failed"
		}
		if raw != "" {
			return raw
		}
		return "操作失败"
	}
}

func formatUsageErrorMessage(p map[string]string, lang Lang) string {
	switch paramSafe(p, "reason") {
	case "unknown_flag":
		if flag := paramSafe(p, "flag"); flag != "" {
			return tr(lang, fmt.Sprintf("未知参数: %s", flag), fmt.Sprintf("Unknown flag: %s", flag))
		}
		return tr(lang, "包含未知参数", "Unknown flag")
	case "missing_flag_value":
		if flag := paramSafe(p, "flag"); flag != "" {
			return tr(lang, fmt.Sprintf("参数缺少取值: %s", flag), fmt.Sprintf("Flag needs an argument: %s", flag))
		}
		return tr(lang, "参数缺少取值", "Flag needs an argument")
	case "unknown_command":
		if cmd := paramSafe(p, "command"); cmd != "" {
			return tr(lang, fmt.Sprintf("未知命令: %s", cmd), fmt.Sprintf("Unknown command: %s", cmd))
		}
		return tr(lang, "未知命令", "Unknown command")
	case "unexpected_args":
		if got := paramSafe(p, "got"); got != "" {
			return tr(lang, fmt.Sprintf("多余的位置参数: %s", got), fmt.Sprintf("Unexpected positional argument(s): %s", got))
		}
		return tr(lang, "包含多余的位置参数", "Unexpected positional arguments")
	case "missing_arg":
		if what := paramSafe(p, "what"); what != "" {
			return tr(lang, fmt.Sprintf("缺少必需参数: <%s>", what), fmt.Sprintf("Missing required argument: <%s>", what))
		}
		return tr(lang, "缺少必需的位置参数", "Missing required positional argument")
	case "flag_as_arg":
		val := paramSafe(p, "value")
		what := paramSafe(p, "what")
		if val != "" && what != "" {
			return tr(lang, fmt.Sprintf("参数 <%s> 不能是标志形式: %s", what, val), fmt.Sprintf("Expected <%s> value, got flag-like argument %s", what, val))
		}
		if val != "" {
			return tr(lang, fmt.Sprintf("位置参数不能是标志形式: %s", val), fmt.Sprintf("Positional argument looks like a flag: %s", val))
		}
		return tr(lang, "位置参数格式无效", "Invalid positional argument")
	case "launcher_json":
		if agent := paramSafe(p, "agent"); agent != "" {
			return tr(lang, fmt.Sprintf("启动器 %s 不支持 --json 参数", agent), fmt.Sprintf("Flag --json cannot be used with launcher %s", agent))
		}
		return tr(lang, "透传启动器不支持 --json 参数", "Flag --json cannot be used with pass-through launchers")
	case "launcher_yes":
		if agent := paramSafe(p, "agent"); agent != "" {
			return tr(lang, fmt.Sprintf("启动器 %s 不支持 -y/--yes 参数", agent), fmt.Sprintf("Flag -y/--yes cannot be used with launcher %s", agent))
		}
		return tr(lang, "透传启动器不支持 -y/--yes 参数", "Flag -y/--yes cannot be used with pass-through launchers")
	case "conflicting_flags":
		f1 := paramSafe(p, "flag")
		f2 := paramSafe(p, "other")
		if f1 != "" && f2 != "" {
			return tr(lang, fmt.Sprintf("参数 %s 与 %s 不能同时使用", f1, f2), fmt.Sprintf("Flags %s and %s cannot be used together", f1, f2))
		}
		return tr(lang, "存在互斥的命令行参数", "Conflicting flags cannot be combined")
	case "invalid_host":
		if env := paramSafe(p, "env"); env != "" {
			return tr(lang, fmt.Sprintf("%s 监听地址无效", env), fmt.Sprintf("Invalid listen host in %s", env))
		}
		if val := paramSafe(p, "value"); val != "" {
			return tr(lang, fmt.Sprintf("监听地址无效: %s", val), fmt.Sprintf("Invalid listen host: %s", val))
		}
		return tr(lang, "监听地址格式无效", "Invalid listen host")
	case "invalid_drain":
		if env := paramSafe(p, "env"); env != "" {
			return tr(lang, fmt.Sprintf("%s 排空时长无效（需为正数时长，例如 7s、15s）", env), fmt.Sprintf("Invalid drain duration in %s (expected a positive duration such as 7s or 15s)", env))
		}
		if val := paramSafe(p, "value"); val != "" {
			return tr(lang, fmt.Sprintf("排空时长无效: %s（需为正数时长，例如 7s、15s）", val), fmt.Sprintf("Invalid --drain duration %s (expected a positive duration such as 7s or 15s)", val))
		}
		return tr(lang, "排空时长无效（需为正数时长，例如 7s、15s）", "Invalid --drain duration (expected a positive duration such as 7s or 15s)")
	case "timeout_requires_wait":
		return tr(lang, "--timeout 必须与 --wait 一起使用", "--timeout requires --wait")
	case "invalid_lines":
		maxVal := paramSafe(p, "max")
		val := paramSafe(p, "value")
		if val != "" && maxVal != "" {
			return tr(lang, fmt.Sprintf("日志行数无效: %s（需为 1 到 %s 之间的整数）", val, maxVal), fmt.Sprintf("Invalid line count %s (must be an integer between 1 and %s)", val, maxVal))
		}
		if maxVal != "" {
			return tr(lang, fmt.Sprintf("日志行数需为 1 到 %s 之间的整数", maxVal), fmt.Sprintf("Line count must be an integer between 1 and %s", maxVal))
		}
		return tr(lang, "日志行数无效（需为正整数）", "Invalid line count (must be a positive integer)")
	case "invalid_port":
		env := paramSafe(p, "env")
		val := paramSafe(p, "value")
		if env != "" {
			if val != "" {
				return tr(lang, fmt.Sprintf("%s 端口无效: %s（需为 1 到 65535 之间的整数）", env, val), fmt.Sprintf("Invalid port in %s: %s (must be an integer between 1 and 65535)", env, val))
			}
			return tr(lang, fmt.Sprintf("%s 需填写 1 到 65535 之间的端口", env), fmt.Sprintf("%s must be a port between 1 and 65535", env))
		}
		if val != "" {
			return tr(lang, fmt.Sprintf("端口无效: %s（需为 1 到 65535 之间的整数）", val), fmt.Sprintf("Invalid port %s (must be an integer between 1 and 65535)", val))
		}
		return tr(lang, "端口需为 1 到 65535 之间的整数", "Port must be an integer between 1 and 65535")
	case "invalid_lang":
		if val := paramSafe(p, "value"); val != "" {
			return tr(lang, fmt.Sprintf("不支持的语言参数: %s（可选 zh-CN、en、system）", val), fmt.Sprintf("Unsupported --lang value %s (expected zh-CN, en, or system)", val))
		}
		return tr(lang, "不支持的语言参数（可选 zh-CN、en、system）", "Unsupported --lang value (expected zh-CN, en, or system)")
	case "invalid_agent":
		if paramSafe(p, "positional") == "true" {
			if val := paramSafe(p, "value"); val != "" {
				return tr(lang, fmt.Sprintf("不支持的 Coding Agent: %s（可选 claude、codex、opencode、pi）", val), fmt.Sprintf("Unsupported coding agent %s (expected claude, codex, opencode, or pi)", val))
			}
			return tr(lang, "不支持的 Coding Agent（可选 claude、codex、opencode、pi）", "Unsupported coding agent (expected claude, codex, opencode, or pi)")
		}
		if val := paramSafe(p, "value"); val != "" {
			return tr(lang, fmt.Sprintf("不支持的 Agent 名称: %s（可选 claude、codex、opencode、pi）", val), fmt.Sprintf("Unsupported --agent value %s (expected claude, codex, opencode, or pi)", val))
		}
		return tr(lang, "不支持的 Agent 名称（可选 claude、codex、opencode、pi）", "Unsupported --agent value (expected claude, codex, opencode, or pi)")
	case "agent_requires_effective":
		return tr(lang, "--agent 必须与 --effective 一起使用", "--agent requires --effective")
	case "empty_flag":
		if flag := paramSafe(p, "flag"); flag != "" {
			return tr(lang, fmt.Sprintf("参数 %s 不能为空", flag), fmt.Sprintf("Flag %s cannot be empty", flag))
		}
		return tr(lang, "参数值不能为空", "Flag value cannot be empty")
	case "client_key_hash_prefix":
		if ref := paramSafe(p, "ref"); ref != "" {
			return tr(lang, fmt.Sprintf("客户端密钥引用无效: %s", ref), fmt.Sprintf("Invalid client key reference: %s", ref))
		}
		return tr(lang, "客户端密钥引用不能以 '#' 开头", "Client key reference must not start with '#'")
	case "client_key_short_sha256":
		if ref := paramSafe(p, "ref"); ref != "" {
			return tr(lang, fmt.Sprintf("sha256 客户端密钥前缀过短: %s（至少需要 6 位十六进制字符）", ref), fmt.Sprintf("Client key sha256 prefix is too short: %s (need at least 6 hex chars)", ref))
		}
		return tr(lang, "sha256 客户端密钥前缀至少需要 6 位十六进制字符", "Client key sha256 prefix needs at least 6 hex chars")
	case "client_key_ambiguous":
		if ref := paramSafe(p, "ref"); ref != "" {
			return tr(lang, fmt.Sprintf("客户端密钥引用 %s 匹配到多把密钥，请提供更长的 sha256 前缀", ref), fmt.Sprintf("Client key reference %s is ambiguous; provide a longer sha256 prefix", ref))
		}
		return tr(lang, "客户端密钥引用存在歧义，请提供更长的 sha256 前缀", "Client key reference is ambiguous; provide a longer sha256 prefix")
	case "client_key_not_found":
		if ref := paramSafe(p, "ref"); ref != "" {
			return tr(lang, fmt.Sprintf("找不到指定的客户端密钥: %s", ref), fmt.Sprintf("Client key not found: %s", ref))
		}
		return tr(lang, "找不到指定的客户端密钥", "Client key not found")
	case "incomplete_launch":
		return tr(lang, "启动环境不完整", "Incomplete launch environment")
	case "invalid_filter":
		if pat := paramSafe(p, "pattern"); pat != "" {
			return tr(lang, fmt.Sprintf("过滤模式语法无效: %s", pat), fmt.Sprintf("Invalid filter glob pattern: %s", pat))
		}
		return tr(lang, "过滤模式语法无效", "Invalid filter glob pattern")
	case "invalid_shell":
		if val := paramSafe(p, "value"); val != "" {
			return tr(lang, fmt.Sprintf("不支持的 Shell 类型: %s", val), fmt.Sprintf("Unsupported shell: %s", val))
		}
		return tr(lang, "不支持的 Shell 类型", "Unsupported shell")
	case "invalid_format":
		if val := paramSafe(p, "value"); val != "" {
			return tr(lang, fmt.Sprintf("不支持的环境变量格式: %s（可选 openai、anthropic、all）", val), fmt.Sprintf("Unsupported --format value %s (expected openai, anthropic, or all)", val))
		}
		return tr(lang, "不支持的环境变量格式（可选 openai、anthropic、all）", "Unsupported --format value (expected openai, anthropic, or all)")
	case "invalid_timeout":
		if val := paramSafe(p, "value"); val != "" {
			return tr(lang, fmt.Sprintf("超时时长无效: %s（需为正数时长，例如 5s、15s）", val), fmt.Sprintf("Invalid --timeout duration %s (expected a positive duration such as 5s or 15s)", val))
		}
		return tr(lang, "超时时长无效（需为正数时长，例如 5s、15s）", "Invalid --timeout duration (expected a positive duration such as 5s or 15s)")
	case "invalid_url":
		return tr(lang, "目标地址无效（需为 http(s):// URL 或 host:port，且不能包含凭据）", "Invalid target URL (expected http(s):// URL or host:port without credentials)")
	case "invalid_public_url":
		if env := paramSafe(p, "env"); env != "" {
			return tr(lang, fmt.Sprintf("%s 无效（需为不含凭据、查询参数与片段的绝对 http(s) URL）", env), fmt.Sprintf("Invalid %s (must be an absolute http(s) URL without credentials, query, or fragment)", env))
		}
		return tr(lang, "公开地址无效（需为不含凭据、查询参数与片段的绝对 http(s) URL）", "Invalid public URL (must be an absolute http(s) URL without credentials, query, or fragment)")
	case "completion_json":
		return tr(lang, "completion 命令输出 Shell 补全脚本，不支持 --json", "The completion command outputs a shell script and does not support --json")
	case "unknown_setting_key":
		if k := paramSafe(p, "key"); k != "" {
			return tr(lang, fmt.Sprintf("未知的设置项: %s", k), fmt.Sprintf("Unknown setting key: %s", k))
		}
		return tr(lang, "未知的设置项", "Unknown setting key")
	case "invalid_setting_value":
		k := paramSafe(p, "key")
		exp := paramSafe(p, "expected")
		if k != "" && exp != "" {
			return tr(lang, fmt.Sprintf("设置项 %s 的值无效（可选: %s）", k, exp), fmt.Sprintf("Invalid value for setting %s (expected: %s)", k, exp))
		}
		if k != "" {
			return tr(lang, fmt.Sprintf("设置项 %s 的值无效", k), fmt.Sprintf("Invalid value for setting %s", k))
		}
		return tr(lang, "设置项的值无效", "Invalid setting value")
	case "missing_setting_value":
		if k := paramSafe(p, "key"); k != "" {
			return tr(lang, fmt.Sprintf("设置项 %s 缺少取值（请使用 key=value 或 key value）", k), fmt.Sprintf("Missing value for setting %s (use key=value or key value)", k))
		}
		return tr(lang, "缺少设置项取值（请使用 key=value 或 key value）", "Missing setting value (use key=value or key value)")
	case "duplicate_setting_key":
		if k := paramSafe(p, "key"); k != "" {
			return tr(lang, fmt.Sprintf("重复指定的设置项: %s", k), fmt.Sprintf("Duplicate setting key in the same command: %s", k))
		}
		return tr(lang, "同一命令中不能重复指定相同的设置项", "Duplicate setting key in the same command")
	case "invalid_setting_pair":
		return tr(lang, "多键设置时每个参数都必须为 key=value 格式", "All arguments must use key=value syntax when setting multiple keys")
	case "client_key_numeric_index":
		return tr(lang, "修改、轮换或删除客户端密钥不能使用数字序号，请使用至少 6 位 sha256 前缀或唯一标签", "Numeric index is not allowed when mutating client keys; use a >=6-char sha256 prefix or unique label")
	case "empty_label":
		return tr(lang, "标签不能为空（如需清除请使用 --clear）", "Label cannot be empty (use --clear to remove an existing label)")
	case "empty_secret_env":
		env := paramSafe(p, "env")
		flag := paramSafe(p, "flag")
		if env != "" {
			return tr(lang, fmt.Sprintf("环境变量 %s 未设置或为空", env), fmt.Sprintf("Environment variable %s is unset or empty", env))
		}
		if flag != "" {
			return tr(lang, fmt.Sprintf("由 %s 指定的环境变量未设置或为空", flag), fmt.Sprintf("Environment variable specified by %s is unset or empty", flag))
		}
		return tr(lang, "指定的密钥环境变量未设置或为空", "Specified secret environment variable is unset or empty")
	case "empty_secret_stdin":
		if flag := paramSafe(p, "flag"); flag != "" {
			return tr(lang, fmt.Sprintf("通过 %s 从标准输入读取到的密钥为空", flag), fmt.Sprintf("Secret read from stdin via %s was empty", flag))
		}
		return tr(lang, "从标准输入读取到的密钥为空", "Secret read from stdin was empty")
	case "invalid_secret":
		if flag := paramSafe(p, "flag"); flag != "" {
			return tr(lang, fmt.Sprintf("由 %s 提供的密钥包含无效控制字符", flag), fmt.Sprintf("Secret provided via %s contains invalid control characters", flag))
		}
		return tr(lang, "密钥包含无效控制字符", "Secret contains invalid control characters")
	case "missing_source_target":
		return tr(lang, "请提供模板 ID 或通过 --url 指定自定义 Base URL", "Provide a template ID or specify --url <base-url>")
	case "invalid_site":
		val := paramSafe(p, "value")
		svc := paramSafe(p, "service")
		if svc != "" && svc != "kimi" {
			return tr(lang, fmt.Sprintf("服务 %s 不支持 --site 参数（仅 kimi 支持 kimi 或 kimi-ai）", svc), fmt.Sprintf("Flag --site is not supported for service %s (only kimi supports kimi or kimi-ai)", svc))
		}
		if val != "" {
			return tr(lang, fmt.Sprintf("无效的 --site 取值: %s（仅支持 kimi 或 kimi-ai）", val), fmt.Sprintf("Invalid --site value %s (expected kimi or kimi-ai)", val))
		}
		return tr(lang, "无效的 --site 取值（仅支持 kimi 或 kimi-ai）", "Invalid --site value (expected kimi or kimi-ai)")
	case "unsupported_service":
		if svc := paramSafe(p, "service"); svc != "" {
			return tr(lang, fmt.Sprintf("不支持的订阅服务: %s", svc), fmt.Sprintf("Unsupported subscription service: %s", svc))
		}
		return tr(lang, "不支持的订阅服务", "Unsupported subscription service")
	case "api_key_not_supported":
		if svc := paramSafe(p, "service"); svc != "" {
			return tr(lang, fmt.Sprintf("服务 %s 使用浏览器或设备码登录，不支持 API Key 参数", svc), fmt.Sprintf("Service %s uses browser or device sign-in and does not accept API key flags", svc))
		}
		return tr(lang, "该服务不支持 API Key 登录参数", "This service does not accept API key login flags")
	default:
		if flag := paramSafe(p, "flag"); flag != "" {
			return tr(lang, fmt.Sprintf("参数用法无效: %s", flag), fmt.Sprintf("Invalid flag usage: %s", flag))
		}
		return tr(lang, "命令或参数用法无效", "Invalid command or flag usage")
	}
}

// formatErrorHint derives actionable CLI recovery hints strictly from
// (appErr.Code, appErr.Params, appErr.Fix, outcome, lang) using desktop.AppName().
func formatErrorHint(appErr *desktop.AppError, outcome Outcome, lang Lang) string {
	if appErr == nil {
		return ""
	}
	appName := termsafe.Line(desktop.AppName())
	p := appErr.Params

	// Fix-driven hints first for known desktop recovery actions.
	switch appErr.Fix {
	case desktop.FixSwitchFreePort:
		return tr(lang,
			fmt.Sprintf("运行 '%s port-fix' 自动切换可用端口，或通过 --port / AKPROXY_PORT 指定其他端口", appName),
			fmt.Sprintf("Run '%s port-fix' to switch to an available port, or override with --port / AKPROXY_PORT", appName),
		)
	case desktop.FixOpenSettingsService:
		return tr(lang,
			fmt.Sprintf("请在 %s「设置 -> 服务」中检查监听与代理配置", appName),
			fmt.Sprintf("Check listen and proxy settings in %s (Settings -> Service)", appName),
		)
	case desktop.FixOpenSettingsKeys:
		return tr(lang,
			fmt.Sprintf("请在 %s「设置 -> 密钥」中检查客户端密钥配置", appName),
			fmt.Sprintf("Check client API keys in %s (Settings -> Keys)", appName),
		)
	case desktop.FixStartService:
		return tr(lang,
			fmt.Sprintf("请先打开并启动 %s 代理服务", appName),
			fmt.Sprintf("Open and start the %s proxy service first", appName),
		)
	}

	switch appErr.Code {
	case ErrCodeConfigNotInitialized:
		if paramSafe(p, "custom") == "true" {
			return tr(lang,
				fmt.Sprintf("请确认 --config-dir / AKPROXY_CONFIG_DIR 路径，或运行 '%s init'（或 '%s serve --init'）初始化", appName, appName),
				fmt.Sprintf("Check --config-dir / AKPROXY_CONFIG_DIR, or run '%s init' (or '%s serve --init')", appName, appName),
			)
		}
		return tr(lang,
			fmt.Sprintf("请先打开 %s 或运行 '%s init' 完成初始化", appName, appName),
			fmt.Sprintf("Open %s or run '%s init' first to initialize configuration", appName, appName),
		)
	case ErrCodeCLIConfirmRequired:
		return tr(lang,
			"请附加 -y / --yes 参数以在非交互模式下确认",
			"Re-run with -y / --yes to confirm non-interactively",
		)
	case ErrCodeCLIDaemonConflict:
		return tr(lang,
			"另一个宿主进程正持有配置锁，请等待其启动完成或先停止冲突进程",
			"Another host holds the profile lock; wait for it to finish starting or stop the conflicting process",
		)
	case ErrCodeCLIStaleDaemon:
		return tr(lang,
			fmt.Sprintf("请重启正在运行的 %s 宿主以匹配当前 CLI 版本", appName),
			fmt.Sprintf("Restart the running %s host so it matches this CLI version", appName),
		)
	case ErrCodeCLIMigrationRequired:
		return tr(lang,
			fmt.Sprintf("请启动一次 %s 或运行 '%s init --migrate-lock' 完成锁协议迁移", appName, appName),
			fmt.Sprintf("Start %s once or run '%s init --migrate-lock' to upgrade profile ownership", appName, appName),
		)
	case desktop.ErrCodeServiceNotRunning:
		return tr(lang,
			fmt.Sprintf("请先打开 %s 或运行 '%s serve'", appName, appName),
			fmt.Sprintf("Open %s or run '%s serve'", appName, appName),
		)
	case ErrCodeCLINonInteractive:
		switch paramSafe(p, "reason") {
		case "secret_required":
			stdinFlag := paramSafe(p, "stdinFlag")
			envFlag := paramSafe(p, "envFlag")
			if stdinFlag != "" && envFlag != "" {
				return tr(lang,
					fmt.Sprintf("请通过 %s 或 %s <VAR> 提供密钥", stdinFlag, envFlag),
					fmt.Sprintf("Provide the secret via %s or %s <VAR>", stdinFlag, envFlag),
				)
			}
			return tr(lang,
				"请通过 --api-key-stdin 或 --api-key-env <VAR> 提供密钥",
				"Provide the secret via --api-key-stdin or --api-key-env <VAR>",
			)
		case "device_login_json":
			return tr(lang,
				"请移除 --json 后重试，以便在终端查看设备验证码与验证链接",
				"Re-run without --json to complete interactive device-code sign-in",
			)
		}
		return tr(lang,
			fmt.Sprintf("请使用 '%s model set <id>' 或 '%s model get'", appName, appName),
			fmt.Sprintf("Use '%s model set <id>' or '%s model get'", appName, appName),
		)
	case ErrCodeCLINoModels:
		return tr(lang,
			fmt.Sprintf("请先在 %s 中添加订阅或 API 来源", appName),
			fmt.Sprintf("Add a subscription or API source in %s first", appName),
		)
	case ErrCodeCLIAgentNotFound:
		if agent := paramSafe(p, "agent"); agent != "" {
			return tr(lang,
				fmt.Sprintf("请先安装 %s 并确保其位于 PATH 中", agent),
				fmt.Sprintf("Install %s and make sure it is available on PATH", agent),
			)
		}
	case ErrCodeCLIUsage:
		if suggestion := paramSafe(p, "suggestion"); suggestion != "" {
			if paramSafe(p, "reason") == "unknown_setting_key" {
				return tr(lang,
					fmt.Sprintf("你是不是想输入 '%s'？运行 '%s setting list' 查看全部设置项", suggestion, appName),
					fmt.Sprintf("Did you mean '%s'? Run '%s setting list' to see all settings", suggestion, appName),
				)
			}
			return tr(lang,
				fmt.Sprintf("你是不是想输入 '%s'？运行 '%s --help' 查看用法", suggestion, appName),
				fmt.Sprintf("Did you mean '%s'? Run '%s --help' for usage", suggestion, appName),
			)
		}
		switch paramSafe(p, "reason") {
		case "unknown_setting_key":
			return tr(lang,
				fmt.Sprintf("运行 '%s setting list' 查看全部 9 个规范设置项", appName),
				fmt.Sprintf("Run '%s setting list' to list all 9 canonical settings", appName),
			)
		case "client_key_numeric_index":
			return tr(lang,
				fmt.Sprintf("运行 '%s key list' 查看密钥的 8 位 sha256 ID 或唯一标签后再重试", appName),
				fmt.Sprintf("Run '%s key list' to inspect each key's 8-char sha256 ID or unique label", appName),
			)
		case "client_key_hash_prefix", "client_key_short_sha256", "client_key_not_found":
			return tr(lang,
				"请使用 1 起始序号（如 1）、至少 6 位 sha256 前缀或唯一标签（不要带 '#' 前缀）",
				"Use a 1-based index (e.g. 1), a >=6-char sha256 prefix, or a unique label (without a '#' prefix)",
			)
		case "launcher_json":
			return tr(lang,
				"透传启动器不支持 --json，请移除 --json 后重试",
				"Remove --json when invoking a pass-through coding agent launcher",
			)
		case "launcher_yes":
			return tr(lang,
				"透传启动器不支持 -y/--yes，若要传给目标工具请放在工具名之后",
				"Remove -y/--yes before a pass-through launcher; place child flags after the agent name",
			)
		case "timeout_requires_wait":
			return tr(lang,
				"请同时传入 --wait 与 --timeout",
				"Pass --wait together with --timeout",
			)
		case "invalid_shell":
			if paramSafe(p, "kind") == "env" {
				return tr(lang,
					"请使用 --shell sh|fish|pwsh|dotenv",
					"Use --shell sh|fish|pwsh|dotenv",
				)
			}
			return tr(lang,
				"请指定 bash、zsh、fish 或 powershell",
				"Specify bash, zsh, fish, or powershell",
			)
		case "invalid_filter":
			return tr(lang,
				"请检查通配符语法（如 *claude*、gpt-?），未闭合的 '[' 会导致匹配无效",
				"Check glob syntax (e.g. *claude*, gpt-?); unclosed '[' patterns are invalid",
			)
		case "completion_json":
			return tr(lang,
				"请移除 --json 后重新生成补全脚本",
				"Remove --json to print the shell completion script",
			)
		default:
			return tr(lang,
				fmt.Sprintf("运行 '%s --help' 查看可用命令与参数", appName),
				fmt.Sprintf("Run '%s --help' for available commands and flags", appName),
			)
		}
	case desktop.ErrCodeModelsReadFailed:
		return tr(lang,
			fmt.Sprintf("请确认 %s 代理服务正在运行，或通过 --port / AKPROXY_PORT 指定端口", appName),
			fmt.Sprintf("Ensure the %s proxy service is running, or specify the port with --port / AKPROXY_PORT", appName),
		)
	case desktop.ErrCodeAccountMismatch:
		if paramSafe(p, "reason") == "legacy_kimi_timestamp" {
			return tr(lang,
				fmt.Sprintf("请运行 '%s login kimi'（或 '--site kimi-ai'）重新登录并删除旧账号", appName),
				fmt.Sprintf("Run '%s login kimi' (or '--site kimi-ai') to sign in fresh and remove the legacy account", appName),
			)
		}
	case desktop.ErrCodeNotFound:
		if paramSafe(p, "resource") == "model" {
			return tr(lang,
				fmt.Sprintf("运行 '%s model' 查看实时模型，或传 --force 离线强制写入", appName),
				fmt.Sprintf("Run '%s model' to inspect live models, or pass --force to save offline", appName),
			)
		}
	}

	switch outcome {
	case OutcomePersisted:
		return tr(lang,
			"配置已写入磁盘，但运行中服务尚未生效，请检查当前状态",
			"Changes were persisted to disk, but the running service did not apply them; check current status",
		)
	case OutcomePartial:
		return tr(lang,
			"操作仅部分完成，请检查当前状态后再修复",
			"Operation partially succeeded; inspect current state before retrying",
		)
	case OutcomeUnknown:
		return tr(lang,
			"操作结果未知，请先确认当前状态再决定是否重试",
			"Operation outcome is unknown; verify current state before retrying",
		)
	default:
		return ""
	}
}
