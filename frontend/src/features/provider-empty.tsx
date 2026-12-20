import { type FC, type ReactNode } from "react";
import { Empty, EmptyContent, EmptyHeader, EmptyMedia, EmptyTitle } from "@/components/ui/empty";
import { providerPages } from "@/lib/providers";
import { usePresentation } from "@/presentation";

export const ProviderEmpty: FC<{ page: string; children: ReactNode }> = ({ page, children }) => {
  const { t } = usePresentation();
  const meta = providerPages.find((item) => item.to === `/${page}`);
  const Icon = meta?.icon;
  return (
    <Empty className="-translate-y-8">
      <EmptyHeader>
        <EmptyMedia>{Icon ? <Icon size={40} /> : null}</EmptyMedia>
        <EmptyTitle>{t(meta?.label ?? page)}</EmptyTitle>
      </EmptyHeader>
      <EmptyContent>{children}</EmptyContent>
    </Empty>
  );
};
