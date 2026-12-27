import type { ReactNode } from "react";
import { Button } from "@/components/ui/button";
import { usePresentation } from "@/presentation";

// Both rows stay in the same sticky surface so cards never show through the gap.
export function PageHeader({ navigation, children }: { navigation?: ReactNode; children: ReactNode }) {
  return (
    <div className="sticky top-0 z-10 flex shrink-0 flex-col gap-4 bg-background pt-3 pb-4">
      {navigation && <div className="page-row">{navigation}</div>}
      <div className={navigation ? "page-row flex-wrap" : "page-row"}>{children}</div>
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
    <div role={retry ? "alert" : "status"} className={page ? "page-row mt-3" : "flex items-center gap-2"}>
      <p className="min-w-0 text-sm wrap-anywhere text-muted-foreground">{children}</p>
      {retry && <Button variant="outline" size="sm" onClick={retry}>{t("重试")}</Button>}
    </div>
  );
}
