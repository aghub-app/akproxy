import type { ReactNode } from "react";
import { Button } from "@/components/ui/button";
import { usePresentation } from "@/presentation";

export function PageHeader({ children }: { children: ReactNode }) {
  return (
    <div className="page-header">
      <div className="page-row">{children}</div>
    </div>
  );
}

export function ReadStatus({ children, retry, page = false }: {
  children: ReactNode;
  retry?: () => void;
  page?: boolean;
}) {
  const { t } = usePresentation();
  return (
    <div role={retry ? "alert" : "status"} className={page ? "page-row page-start" : "flex items-center gap-2"}>
      <p className="min-w-0 text-sm wrap-anywhere text-muted-foreground">{children}</p>
      {retry && <Button variant="outline" size="sm" onClick={retry}>{t("重试")}</Button>}
    </div>
  );
}
