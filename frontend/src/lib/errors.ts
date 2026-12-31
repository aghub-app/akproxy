import type { ErrorCode as WireErrorCode } from "../../bindings/akproxy/internal/desktop/models";
import { currentLocale, localizeErrorMessage, translator, type Locale, type TranslateFn, type TranslationKey } from "./i18n.ts";

export type ErrorCode = Exclude<`${WireErrorCode}`, "">;
export type KnownErrorCode = Exclude<ErrorCode, "UNKNOWN">;

export type ErrorFix =
  | "switch_free_port"
  | "open_settings_service"
  | "open_settings_keys"
  | "start_service";

export type AppErrorPayload = {
  code: string;
  message?: string;
  detail?: string;
  params?: Record<string, string | undefined> | null;
  fix?: string;
};

export type FormattedAppError = {
  code: string;
  title: string;
  detail?: string;
  fix?: ErrorFix;
  params?: Record<string, string | undefined> | null;
};

type ErrorParams = Record<string, string | undefined>;
type CodeFormatter = (params: ErrorParams, t: TranslateFn) => string;

const knownFixes = new Set<ErrorFix>([
  "switch_free_port",
  "open_settings_service",
  "open_settings_keys",
  "start_service",
]);

/**
 * Exhaustive formatter table keyed by every generated Go ErrorCode (excluding UNKNOWN).
 * Adding, renaming, or removing an ErrorCode in Go and running `wails3 task bindings`
 * causes `tsc --noEmit` to fail until this table is updated.
 */
const codeFormatters: Record<KnownErrorCode, CodeFormatter> = {
  // Service & listener errors
  PORT_IN_USE: (params, t) =>
    params.port
      ? t("端口 {port} 已被其他程序占用", { port: params.port })
      : t("当前监听端口已被其他程序占用"),
  NO_AVAILABLE_PORT: (_params, t) => t("找不到可用端口"),
  NO_CLIENT_KEYS: (_params, t) => t("请至少保留一把客户端密钥"),
  DUPLICATE_CLIENT_KEY: (_params, t) => t("客户端密钥不能重复"),
  INVALID_PORT: (params, t) =>
    params.env
      ? t("{env} 需填写 1 到 65535 之间的端口", { env: params.env })
      : t("端口需填写 1 到 65535 之间的数字"),
  INVALID_LISTEN_HOST: (params, t) =>
    params.reason === "empty"
      ? t("请填写自定义监听地址")
      : t("监听地址格式无效，请检查服务设置"),
  INVALID_LISTEN_SCOPE: (_params, t) => t("监听范围无效"),
  INVALID_PROXY_URL: (_params, t) => t("请填写有效的出站代理地址"),
  INVALID_ROUTING_STRATEGY: (_params, t) => t("路由策略无效"),
  TLS_CERT_REQUIRED: (_params, t) => t("打开 TLS 时要填写证书和私钥路径"),
  INVALID_AUTH_DIR: (_params, t) => t("账号目录必须留在这个应用里"),
  SERVICE_NOT_RUNNING: (_params, t) => t("本机代理尚未启动"),
  SERVICE_ALREADY_RUNNING: (_params, t) => t("本机代理已经在运行"),
  SERVICE_START_FAILED: (params, t) => {
    if (params.reason === "create") return t("服务无法创建");
    if (params.reason === "exited") return t("服务启动后立即退出");
    return t("服务启动失败");
  },
  SERVICE_START_TIMEOUT: (_params, t) => t("本机代理启动超时，请重试或更换端口"),
  SERVICE_STOP_TIMEOUT: (_params, t) => t("停止服务超时"),

  // Upstream, network & probe errors
  REGION_BLOCKED: (_params, t) => t("当前地区不受支持，请检查出站代理和节点地区"),
  GITHUB_RATE_LIMIT: (params, t) =>
    params.resetAt
      ? t("GitHub 请求频率受限（约 {resetAt} 恢复），可切换代理节点或登录 gh 后重试", { resetAt: params.resetAt })
      : t("GitHub 请求频率受限，可切换代理节点或登录 gh 后重试"),
  INVALID_BASE_URL: (params, t) => {
    if (params.reason === "empty") return t("Base URL 不能为空");
    if (params.reason === "scheme") return t("Base URL 仅支持 http 或 https");
    if (params.reason === "host") return t("Base URL 缺少主机名");
    return t("Base URL 格式无效");
  },
  EMPTY_API_KEY: (_params, t) => t("请先填写 API Key"),
  AUTH_INVALID: (params, t) =>
    params.status
      ? t("API Key 无效或无权限（HTTP {status}）", { status: params.status })
      : t("API Key 无效或无权限，请检查密钥"),
  UPSTREAM_UNREACHABLE: (_params, t) => t("无法连接到目标服务，请检查地址与网络"),
  UPSTREAM_TIMEOUT: (_params, t) => t("请求超时，请检查网络连接或出站代理"),
  TLS_ERROR: (_params, t) => t("TLS 证书校验失败，请检查证书或代理设置"),
  NO_MODELS_DETECTED: (_params, t) => t("未检测到可用模型，请检查地址与密钥"),
  MODELS_READ_FAILED: (params, t) => {
    if (params.status) return t("读取模型列表失败（HTTP {status}）", { status: params.status });
    if (params.reason === "size") return t("模型列表响应无法读取或过大");
    if (params.reason === "format") return t("模型列表格式无效");
    return t("无法读取模型列表，请检查服务连接与 TLS 证书");
  },
  DUPLICATE_SOURCE: (params, t) => {
    if (params.kind === "account") return t("该账号已添加");
    if (params.kind === "custom") return t("该自定义 API 已添加");
    return t("该来源已经添加过了");
  },
  UNSUPPORTED_PROVIDER: (params, t) => {
    if (params.reason === "browser_login") return t("这个上游不能用浏览器登录");
    if (params.provider) return t("不支持的提供商：{provider}", { provider: params.provider });
    return t("不支持的上游类型");
  },
  TEMPLATE_NOT_SELECTED: (_params, t) => t("未选择提供商模板"),
  TEMPLATE_NOT_PROXYABLE: (_params, t) => t("该提供商模板不支持反代"),
  CATALOG_UNAVAILABLE: (params, t) => {
    if (params.status) return t("拉取提供商目录失败（HTTP {status}）", { status: params.status });
    if (params.provider) return t("目录中未找到 {provider}", { provider: params.provider });
    return t("提供商目录暂时不可用，请检查网络后重试");
  },
  KEY_VALIDATION_FAILED: (params, t) =>
    params.provider
      ? t("校验 {provider} API Key 失败，请检查密钥与网络", { provider: params.provider })
      : t("校验 API Key 失败，请检查密钥与网络"),

  // Account & login errors
  INVALID_CALLBACK: (_params, t) => t("请粘贴本次授权完成后的完整本机跳转地址"),
  LOGIN_EXPIRED: (_params, t) => t("本次授权链接已超时失效。"),
  LOGIN_IN_PROGRESS: (_params, t) => t("已有登录正在进行，请先完成或取消"),
  LOGIN_CANCELLED: (_params, t) => t("已取消登录"),
  PLUGIN_ERROR: (params,t) => {
    switch(params.reason) {
      case "plugin_engine_missing": return t("缺少插件运行库，请安装包含运行库的桌面版");
      case "plugin_engine_abi": return t("插件运行库版本不匹配，请重新安装应用");
      case "plugin_storage": return t("无法访问插件文件，请检查插件目录、缓存目录及其权限后重试");
      case "plugin_invalid":return t("插件格式或配置无效");
      case "plugin_not_published": return t("插件尚未发布此版本，请稍后刷新目录");
      case "plugin_download_failed": return t("无法下载插件，请检查网络或代理后重试");
      case "plugin_verification_failed": return t("插件包校验失败，已停止安装");
      case "plugin_unavailable":return t("服务暂不可用，请检查插件状态后重试");
      case "plugin_denied": return t("插件操作被拒绝，请检查来源或访问目标");
      case "plugin_bad_input": return t("登录信息未通过插件校验，请检查输入");
      case "plugin_network": return t("插件无法连接上游，请检查网络或代理");
      case "plugin_timeout":return t("插件请求超时，请重试");
      case "plugin_conflict":return t("插件状态已变化，请重新打开后再试");
      default:return t("插件操作失败，请检查网络或配置后重试");
    }
  },
  LOGIN_FAILED: (params, t) => {
    if (params.reason === "no_account") return t("上游没有返回账号");
    if (params.provider) {
      const provider = { provider: params.provider };
      switch (params.reason) {
        case "config":
          return t("{provider} 配置不可用", provider);
        case "code_request":
          return t("获取 {provider} 验证码失败", provider);
        case "invalid_code":
          return t("{provider} 没有返回有效的验证码或验证链接", provider);
        case "invalid_url":
          return t("{provider} 返回了无效的验证链接", provider);
        case "no_token":
          return t("{provider} 没有返回登录令牌", provider);
        case "key_issue":
          return t("{provider} 订阅密钥签发失败", provider);
        case "no_key":
          return t("{provider} 没有返回可用的订阅密钥", provider);
        default:
          return t("{provider} 授权失败", provider);
      }
    }
    return t("登录失败");
  },
  DEVICE_CODE_EXPIRED: (params, t) =>
    params.provider
      ? t("{provider} 验证码已过期", { provider: params.provider })
      : t("验证码已过期"),
  DEVICE_AUTH_DENIED: (params, t) =>
    params.provider
      ? t("{provider} 授权已拒绝", { provider: params.provider })
      : t("授权已拒绝"),
  ACCOUNT_MISMATCH: (_params, t) => t("重新授权得到的不是所选账号，请在浏览器中选择原账号"),
  INVALID_ACCOUNT: (params, t) =>
    params.reason === "empty" ? t("没有指定账号") : t("账号无效"),
  ACCOUNT_READ_FAILED: (_params, t) => t("读取账号失败"),
  ACCOUNT_DELETE_FAILED: (_params, t) => t("删除账号失败"),
  NOT_FOUND: (params, t) => {
    if (params.resource === "account") return t("账号不存在");
    if (params.resource === "original_account") return t("原账号已不存在");
    if (params.resource === "source") return t("来源不存在");
    return t("找不到对应项目");
  },

  // Quota errors
  QUOTA_NO_TOKEN: (params, t) =>
    params.provider
      ? t("这个账号没有可用的 {provider} 授权令牌", { provider: params.provider })
      : t("这个账号没有可用的登录令牌"),
  QUOTA_UNAVAILABLE: (params, t) => {
    if (params.status) return t("额度接口返回 {status}", { status: params.status });
    if (params.provider) return t("{provider} 额度暂时读不到", { provider: params.provider });
    return t("额度暂时读不到");
  },
  QUOTA_NO_WINDOWS: (_params, t) => t("额度响应里没有可用的窗口"),
  QUOTA_PARSE_FAILED: (_params, t) => t("额度响应无法解析"),
  SUBSCRIPTION_EXPIRED: (params, t) => {
    if (params.provider === "Meta") return t("Meta 账号没有可用的 Muse 订阅");
    if (params.provider) return t("{provider} 订阅已过期", { provider: params.provider });
    return t("订阅不可用或已过期");
  },

  // App, config, CLI & updater errors
  APP_NOT_READY: (_params, t) => t("应用还没有准备好"),
  INVALID_LANGUAGE: (_params, t) => t("界面语言无效"),
  INVALID_CHECK_INTERVAL: (params, t) =>
    params.maxHours
      ? t("间隔要填 1 到 {maxHours} 之间的小时数", { maxHours: params.maxHours })
      : t("检查间隔无效"),
  UPDATE_DEV_BUILD: (_params, t) => t("开发版本不执行更新，请使用正式安装包"),
  UPDATE_BUSY: (_params, t) => t("更新正在进行中"),
  UPDATE_MISSING_CHECKSUM: (_params, t) => t("更新缺少有效的 SHA-256 校验信息"),
  CONFIG_READ_FAILED: (params, t) =>
    params.resource === "sources"
      ? t("读取 API 上游列表失败")
      : t("读取本地配置失败，请重试"),
  CONFIG_WRITE_FAILED: (_params, t) => t("保存本地配置失败，请检查磁盘权限"),
  CLI_INSTALL_FAILED: (params, t) => {
    switch (params.reason) {
      case "home":
        return t("找不到用户目录");
      case "missing_cli":
        return t("找不到随附的命令行程序");
      case "mkdir":
        return t("无法创建命令目录");
      case "replace":
        return t("无法替换已有的 akproxy 命令");
      case "remove":
        return t("无法移除 akproxy 命令");
      case "path":
        return t("无法写入终端 PATH");
      default:
        return t("安装终端命令 akproxy 失败，请检查目录权限");
    }
  },
};

export const knownErrorCodes = Object.keys(codeFormatters) as KnownErrorCode[];

function isAppErrorObject(value: unknown): value is AppErrorPayload {
  return (
    typeof value === "object"
    && value !== null
    && "code" in value
    && typeof (value as { code?: unknown }).code === "string"
    && (value as { code: string }).code.length > 0
  );
}

function tryParseJSON(text: string): unknown {
  const trimmed = text.trim();
  if (!trimmed.startsWith("{")) return null;
  try {
    return JSON.parse(trimmed);
  } catch {
    return null;
  }
}

export function parseAppError(error: unknown): AppErrorPayload | null {
  if (isAppErrorObject(error)) {
    return error;
  }
  if (typeof error === "object" && error !== null && "cause" in error) {
    const cause = (error as { cause?: unknown }).cause;
    if (isAppErrorObject(cause)) {
      return cause;
    }
    if (typeof cause === "string") {
      const parsed = tryParseJSON(cause);
      if (isAppErrorObject(parsed)) {
        return parsed;
      }
    }
  }
  if (typeof error === "string") {
    const parsed = tryParseJSON(error);
    if (isAppErrorObject(parsed)) {
      return parsed;
    }
  }
  return null;
}

function rawMessage(error: unknown): string {
  if (error instanceof Error && error.message) return error.message;
  if (typeof error === "string" && error) return error;
  if (isAppErrorObject(error) && error.message) return error.message;
  return "操作失败" satisfies TranslationKey;
}

function asFix(fix: string | undefined): ErrorFix | undefined {
  return fix && knownFixes.has(fix as ErrorFix) ? (fix as ErrorFix) : undefined;
}

export function formatAppError(error: unknown, locale: Locale = currentLocale()): FormattedAppError {
  const parsed = parseAppError(error);
  if (!parsed || parsed.code === "UNKNOWN") {
    const fallback = parsed?.message || rawMessage(error);
    return {
      code: parsed?.code ?? "UNKNOWN",
      title: localizeErrorMessage(fallback, locale),
      detail: parsed?.detail,
      fix: asFix(parsed?.fix),
      params: parsed?.params,
    };
  }

  const params = parsed.params ?? {};
  const fix = asFix(parsed.fix);
  const t = translator(locale);
  const formatter = Object.prototype.hasOwnProperty.call(codeFormatters, parsed.code)
    ? codeFormatters[parsed.code as KnownErrorCode]
    : undefined;
  const title = formatter
    ? formatter(params, t)
    : localizeErrorMessage(parsed.message || rawMessage(error), locale);

  return {
    code: parsed.code,
    title,
    detail: parsed.detail,
    fix,
    params: parsed.params,
  };
}

const credentialPatterns: Array<[RegExp, string]> = [
  [/\b(Bearer|Basic)\s+[A-Za-z0-9._~+/=-]{8,}/gi, "$1 [REDACTED]"],
  [/(https?:\/\/)([^/\s:@]+):([^/\s@]+)@/gi, "$1[REDACTED]@"],
  [/\b(?:sk|pk|rk)-[A-Za-z0-9_-]{12,}\b/g, "[REDACTED]"],
  [/\bgh[opsu]_[A-Za-z0-9_]{12,}\b/g, "[REDACTED]"],
  [
    /(\b(?:api[_-]?key|access[_-]?token|refresh[_-]?token|id[_-]?token|client[_-]?secret|password|token)\s*[:=]\s*["']?)([^"'\s&,;}]+)/gi,
    "$1[REDACTED]",
  ],
];

/**
 * Redacts obvious secrets and suppresses empty or duplicate details so progressive
 * disclosure only appears when genuine diagnostic detail is available.
 */
export function sanitizeErrorDetail(raw: string | undefined | null, title = ""): string | null {
  if (!raw) return null;
  let cleaned = raw.trim();
  if (!cleaned) return null;
  for (const [pattern, replacement] of credentialPatterns) {
    cleaned = cleaned.replace(pattern, replacement);
  }
  const normalizedTitle = title.trim();
  if (normalizedTitle && cleaned === normalizedTitle) {
    return null;
  }
  return cleaned;
}

export function resolveRawErrorDetail(error: unknown, formatted: FormattedAppError): string | null {
  const fromFormatted = sanitizeErrorDetail(formatted.detail, formatted.title);
  if (fromFormatted) {
    return fromFormatted;
  }
  if (error instanceof Error) {
    return sanitizeErrorDetail(error.stack || error.message, formatted.title);
  }
  return null;
}
