import messages from "../../../internal/i18n/errors.json" with { type: "json" };
import type { ErrorCode as WireErrorCode } from "../../bindings/akproxy/internal/desktop/models";
import { currentLocale, localizeErrorMessage, translate, type Locale, type TranslationKey } from "./i18n.ts";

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

const knownFixes = new Set<ErrorFix>([
  "switch_free_port",
  "open_settings_service",
  "open_settings_keys",
  "start_service",
]);

type Rule = { when: Record<string, string | undefined>; text: string };
// A generated enum addition must be accompanied by a shared translation.
const rules: Record<KnownErrorCode, Rule[]> = messages.rules;
export const knownErrorCodes = Object.keys(rules) as KnownErrorCode[];

function errorTitle(code: string, params: NonNullable<AppErrorPayload["params"]>, locale: Locale) {
  if (!Object.hasOwn(rules, code)) return;
  const rule = rules[code as KnownErrorCode].find(({ when }) =>
    Object.entries(when).every(([key, value]) => value === "*" ? !!params[key] : params[key] === value),
  );
  if (!rule) return;
  const template = translate(rule.text as TranslationKey, locale);
  return template.replace(/\{(\w+)\}/g, (whole, key: string) => params[key] ?? whole);
}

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
  const title = errorTitle(parsed.code, params, locale)
    ?? localizeErrorMessage(parsed.message || rawMessage(error), locale);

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
