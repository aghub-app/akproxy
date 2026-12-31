import { MoreHorizontal, Trash } from "kubai-icons-react/duotone";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Button, buttonVariants } from "@/components/ui/button";
import { toastManager } from "@/components/ui/toast";
import { Menu, MenuItem, MenuPopup, MenuTrigger } from "@/components/ui/menu";
import { Tooltip, TooltipPopup, TooltipTrigger } from "@/components/ui/tooltip";
import { RefreshIcon } from "@/components/refresh-button";
import { api, type APISource } from "@/lib/desktop";
import { usePresentation } from "@/presentation";

export function useRefreshModels(target: "source" | "subscription") {
  const { t } = usePresentation();
  const client = useQueryClient();
  return useMutation({
    mutationFn: api.refreshAPISource,
    onSuccess: async (updated) => {
      await client.refetchQueries({ queryKey: ["api-sources"] });
      const detailKey = target === "source" ? ["api-source-detail", updated.id] : ["subscription-account-detail"];
      void client.invalidateQueries({ queryKey: detailKey });
      void client.invalidateQueries({ queryKey: ["home", "models"] });
      toastManager.add({
        title: t("模型已更新（{count} 个）", { count: updated.modelCount }),
        type: "success",
      });
    },
  });
}

export function CardActions({ source, refresh, onDelete }: {
  source?: APISource;
  refresh?: ReturnType<typeof useRefreshModels>;
  onDelete: () => void;
}) {
  const { t } = usePresentation();
  const label = source?.page === "custom" && !source.templateId ? t("重新探测模型") : t("刷新模型");
  return (
    <>
      {source && refresh && (
        <Tooltip>
          <TooltipTrigger
            render={
              <Button
                type="button"
                variant="ghost"
                size="icon-sm"
                data-sound="refresh"
                aria-label={label}
                disabled={refresh.isPending}
                onClick={() => refresh.mutate(source.id)}
              />
            }
          >
            <RefreshIcon
              size={15}
              refreshing={refresh.isPending && refresh.variables === source.id}
              failed={refresh.isError && refresh.variables === source.id}
            />
          </TooltipTrigger>
          <TooltipPopup>{label}</TooltipPopup>
        </Tooltip>
      )}
      <Menu>
        <MenuTrigger aria-label={t("更多")} className={buttonVariants({ variant: "ghost", size: "icon-sm" })}>
          <MoreHorizontal size={16} trigger="auto" />
        </MenuTrigger>
        <MenuPopup align="end">
          <MenuItem variant="destructive" data-sound="none" onClick={onDelete}>
            <Trash size={15} trigger="auto" />{t("删除")}
          </MenuItem>
        </MenuPopup>
      </Menu>
    </>
  );
}
