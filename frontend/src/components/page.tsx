import type { ReactNode } from "react";
import { ErrorMessage } from "@/components/error-message";
import { Button } from "@/components/ui/button";
import { usePresentation } from "@/presentation";

export function PageHeader({ children }: { children: ReactNode }) {
  return (
    <div className="page-header">
      <div className="page-row">{children}</div>
    </div>
  );
}

export function ReadStatus({ children, error, title, retry, page = false }: {
  children?: ReactNode;
  error?: unknown;
  title?: string;
  retry?: () => void;
  page?: boolean;
}) {
  const { t, locale } = usePresentation();
  const hasError = error !== undefined && error !== null;
  return (
    <div
      role={retry || hasError ? "alert" : "status"}
      className={page ? "page-row page-start items-start" : "flex items-start gap-2"}
    >
      {hasError ? (
        <ErrorMessage error={error} title={title} locale={locale} className="min-w-0 flex-1" />
      ) : (
        <p className="min-w-0 text-sm wrap-anywhere text-muted-foreground">{children}</p>
      )}
      {retry && <Button variant="outline" size="sm" className="shrink-0" onClick={retry}>{t("重试")}</Button>}
    </div>
  );
}
