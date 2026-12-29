import { Copy } from "kubai-icons-react/duotone";
import { Check, ChevronDownIcon } from "kubai-icons-react/line";
import { type ReactNode, useEffect, useId, useRef, useState } from "react";
import { formatAppError, resolveRawErrorDetail } from "@/lib/errors";
import { currentLocale, translate, type Locale } from "@/lib/i18n";
import { copyText } from "@/lib/runtime";
import { useUIMotion } from "@/lib/ui-motion";
import { playUiSound } from "@/lib/ui-sounds";
import { cn } from "@/lib/utils";

export interface ErrorDetailPanelProps {
  id: string;
  open: boolean;
  code?: string;
  detail: string;
  locale?: Locale;
  align?: "start" | "center";
  className?: string;
}

/**
 * Pure, restrained monospace raw-error surface with a quiet top-right copy button.
 * No technical enum header bar or extra dividers; copies `[CODE]\n<detail>` for bug reports.
 */
export function ErrorDetailPanel({
  id,
  open,
  code,
  detail,
  locale,
  align = "start",
  className,
}: ErrorDetailPanelProps) {
  const resolvedLocale = locale ?? currentLocale();
  const t = (source: string) => translate(source, resolvedLocale);
  const { reduced } = useUIMotion(0.16);
  const [copied, setCopied] = useState(false);
  const timerRef = useRef<number | null>(null);

  useEffect(() => () => {
    if (timerRef.current !== null) window.clearTimeout(timerRef.current);
  }, []);

  const handleCopy = async () => {
    const payload = code && code !== "UNKNOWN" ? `[${code}]\n${detail}` : detail;
    try {
      await copyText(payload);
      playUiSound("copy");
      setCopied(true);
      if (timerRef.current !== null) window.clearTimeout(timerRef.current);
      timerRef.current = window.setTimeout(() => setCopied(false), 1400);
    } catch {
      // Ignore clipboard failures in restricted environments.
    }
  };

  return (
    <div
      id={id}
      aria-hidden={!open}
      className={cn(
        "grid w-full",
        !reduced && "transition-[grid-template-rows,opacity] duration-160 ease-[var(--ease-out-strong)]",
        open ? "grid-rows-[1fr] opacity-100" : "pointer-events-none grid-rows-[0fr] opacity-0",
        align === "center" && "max-w-md",
        className,
      )}
    >
      <div className="min-w-0 overflow-hidden">
        <div
          onPointerDown={(e) => e.stopPropagation()}
          className="relative mt-2 w-full min-w-0 overflow-hidden rounded-lg border border-border/70 bg-muted/55 text-left"
        >
          <button
            type="button"
            data-sound="none"
            aria-label={t("复制原始错误")}
            onClick={() => void handleCopy()}
            className="absolute top-1.5 right-1.5 z-10 inline-flex size-6 cursor-pointer items-center justify-center rounded-md bg-muted/85 text-muted-foreground transition-colors hover:bg-muted hover:text-foreground select-none"
          >
            {copied ? (
              <Check size={12} trigger="none" className="text-success" />
            ) : (
              <Copy size={12} trigger="none" />
            )}
          </button>
          <pre className="m-0 max-h-28 overflow-auto py-2 pr-9 pl-2.5 font-mono text-[11px] leading-[1.55] whitespace-pre-wrap wrap-anywhere text-muted-foreground select-text cursor-text">
            {detail}
          </pre>
        </div>
      </div>
    </div>
  );
}

export interface ErrorDetailToggleProps {
  open: boolean;
  controlsId: string;
  locale?: Locale;
  onToggle: () => void;
  className?: string;
}

export function ErrorDetailToggle({
  open,
  controlsId,
  locale,
  onToggle,
  className,
}: ErrorDetailToggleProps) {
  const resolvedLocale = locale ?? currentLocale();
  const t = (source: string) => translate(source, resolvedLocale);
  const { reduced } = useUIMotion(0.16);

  return (
    <button
      type="button"
      aria-expanded={open}
      aria-controls={controlsId}
      onClick={onToggle}
      onPointerDown={(e) => e.stopPropagation()}
      className={cn(
        "inline-flex shrink-0 cursor-pointer items-center gap-0.5 text-xs font-normal text-muted-foreground/85 transition-colors hover:text-foreground select-none",
        className,
      )}
    >
      <span>{open ? t("收起") : t("详情")}</span>
      <ChevronDownIcon
        size={12}
        trigger="none"
        aria-hidden="true"
        className={cn(
          "shrink-0 opacity-75",
          !reduced && "transition-transform duration-150 ease-[var(--ease-out-strong)]",
          open && "rotate-180",
        )}
      />
    </button>
  );
}

export interface ErrorDetailDisclosureProps {
  code?: string;
  detail: string;
  locale?: Locale;
  align?: "start" | "center";
  /** Optional inline content placed on the same row as the disclosure trigger. */
  leading?: ReactNode;
  /** Optional trailing action placed beside the trigger on the same row. */
  trailing?: ReactNode;
  onOpenChange?: (open: boolean) => void;
  className?: string;
}

export function ErrorDetailDisclosure({
  code,
  detail,
  locale,
  align = "start",
  leading,
  trailing,
  onOpenChange,
  className,
}: ErrorDetailDisclosureProps) {
  const [open, setOpen] = useState(false);
  const panelId = useId();

  const toggle = () => {
    const next = !open;
    setOpen(next);
    onOpenChange?.(next);
  };

  return (
    <div
      data-slot="error-disclosure"
      data-open={open ? "" : undefined}
      className={cn(
        "flex min-w-0 flex-col",
        align === "center" ? "items-center" : "items-start",
        className,
      )}
    >
      <div
        className={cn(
          "flex flex-wrap items-center gap-x-2 gap-y-1",
          align === "center" ? "justify-center" : "justify-start",
        )}
      >
        {leading}
        <ErrorDetailToggle open={open} controlsId={panelId} locale={locale} onToggle={toggle} />
        {trailing}
      </div>
      <ErrorDetailPanel
        id={panelId}
        open={open}
        code={code}
        detail={detail}
        locale={locale}
        align={align}
      />
    </div>
  );
}

export interface ErrorMessageProps {
  error: unknown;
  locale?: Locale;
  /** Optional override for the human-readable primary line. */
  title?: string;
  /** Visual density and alignment variant. */
  variant?: "default" | "compact" | "centered";
  className?: string;
  titleClassName?: string;
  onOpenChange?: (open: boolean) => void;
}

/**
 * Progressive-disclosure error renderer: keeps default collapsed state on a single
 * calm line and reveals a quiet raw-error box with copy action only on demand.
 */
export function ErrorMessage({
  error,
  locale,
  title,
  variant = "default",
  className,
  titleClassName,
  onOpenChange,
}: ErrorMessageProps) {
  const resolvedLocale = locale ?? currentLocale();
  const formatted = formatAppError(error, resolvedLocale);
  const displayTitle = title ?? formatted.title;
  const rawDetail = resolveRawErrorDetail(error, formatted);
  const centered = variant === "centered";
  const compact = variant === "compact";

  const titleNode = (
    <p
      className={cn(
        "min-w-0 wrap-anywhere",
        compact ? "text-xs text-muted-foreground" : "text-sm text-muted-foreground",
        titleClassName,
      )}
    >
      {displayTitle}
    </p>
  );

  if (!rawDetail) {
    return (
      <div
        data-slot="error-message"
        className={cn(
          "flex min-w-0 flex-col",
          centered ? "items-center text-center" : "items-start",
          className,
        )}
      >
        {titleNode}
      </div>
    );
  }

  return (
    <ErrorDetailDisclosure
      code={formatted.code}
      detail={rawDetail}
      locale={resolvedLocale}
      align={centered ? "center" : "start"}
      leading={titleNode}
      onOpenChange={onOpenChange}
      className={cn("w-full", className)}
    />
  );
}
