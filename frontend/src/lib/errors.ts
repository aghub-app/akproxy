import type { ErrorCode as WireErrorCode } from "../../bindings/akproxy/internal/desktop/models";
import { currentLocale, localizeErrorMessage, translate, type Locale } from "./i18n.ts";

export type ErrorCode = Exclude<`${WireErrorCode}`, "">;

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

const knownFixes = new Set<ErrorFix>([
  "switch_free_port",
  "open_settings_service",
  "open_settings_keys",
  "start_service",
]);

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
  return "操作失败";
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
  const t = (source: string, values?: Record<string, string | number>) => translate(source, locale, values);

  let title: string;
  switch (parsed.code as ErrorCode) {
    case "PORT_IN_USE":
      title = params.port
        ? t("端口 {port} 已被其他程序占用", { port: params.port })
        : t("当前监听端口已被其他程序占用");
      break;
    case "NO_CLIENT_KEYS":
      title = t("请至少保留一把客户端密钥");
      break;
    case "INVALID_PORT":
      title = t("端口需填写 1 到 65535 之间的数字");
      break;
    case "INVALID_LISTEN_HOST":
      title = t("监听地址格式无效，请检查服务设置");
      break;
    case "INVALID_PROXY_URL":
      title = t("请填写有效的出站代理地址");
      break;
    case "REGION_BLOCKED":
      title = t("当前地区不受支持，请检查出站代理和节点地区");
      break;
    case "GITHUB_RATE_LIMIT":
      title = params.resetAt
        ? t("GitHub 请求频率受限（约 {resetAt} 恢复），可切换代理节点或登录 gh 后重试", { resetAt: params.resetAt })
        : t("GitHub 请求频率受限，可切换代理节点或登录 gh 后重试");
      break;
    case "INVALID_BASE_URL":
      title = parsed.message ? localizeErrorMessage(parsed.message, locale) : t("Base URL 格式无效");
      break;
    case "EMPTY_API_KEY":
      title = t("请先填写 API Key");
      break;
    case "AUTH_INVALID":
      title = t("API Key 无效或无权限，请检查密钥");
      break;
    case "UPSTREAM_UNREACHABLE":
      title = t("无法连接到目标服务，请检查地址与网络");
      break;
    case "UPSTREAM_TIMEOUT":
      title = t("请求超时，请检查网络连接或出站代理");
      break;
    case "TLS_ERROR":
      title = t("TLS 证书校验失败，请检查证书或代理设置");
      break;
    case "NO_MODELS_DETECTED":
      title = t("未检测到可用模型，请检查地址与密钥");
      break;
    case "DUPLICATE_SOURCE":
      title = parsed.message ? localizeErrorMessage(parsed.message, locale) : t("该来源已经添加过了");
      break;
    case "SERVICE_NOT_RUNNING":
      title = t("本机代理尚未启动");
      break;
    case "SERVICE_ALREADY_RUNNING":
      title = t("本机代理已经在运行");
      break;
    case "SERVICE_START_TIMEOUT":
      title = t("本机代理启动超时，请重试或更换端口");
      break;
    case "LOGIN_IN_PROGRESS":
      title = t("已有登录正在进行，请先完成或取消");
      break;
    case "INVALID_CALLBACK":
      title = t("请粘贴本次授权完成后的完整本机跳转地址");
      break;
    case "LOGIN_EXPIRED":
      title = t("本次授权链接已超时失效。");
      break;
    case "LOGIN_CANCELLED":
      title = t("已取消登录");
      break;
    case "NOT_FOUND":
      title = parsed.message ? localizeErrorMessage(parsed.message, locale) : t("找不到对应项目");
      break;
    case "CONFIG_READ_FAILED":
      title = t("读取本地配置失败，请重试");
      break;
    case "CONFIG_WRITE_FAILED":
      title = t("保存本地配置失败，请检查磁盘权限");
      break;
    case "CLI_INSTALL_FAILED":
      title = t("安装终端命令 akproxy 失败，请检查目录权限");
      break;
    default:
      title = localizeErrorMessage(parsed.message || rawMessage(error), locale);
  }

  return {
    code: parsed.code,
    title,
    detail: parsed.detail,
    fix,
    params: parsed.params,
  };
}
