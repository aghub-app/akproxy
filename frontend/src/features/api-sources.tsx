import { Cube, Download, Search, SquarePen, Trash } from "kubai-icons-react/duotone";
import { Plus } from "kubai-icons-react/line";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { type FC, useRef, useState } from "react";
import {
  AlertDialog,
  AlertDialogClose,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogPopup,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog";
import { Button } from "@/components/ui/button";
import { Dialog, DialogHeader, DialogPopup, DialogTitle } from "@/components/ui/dialog";
import { useCardMorph } from "@/hooks/use-card-morph";
import { Input } from "@/components/ui/input";
import { toastManager } from "@/components/ui/toast";
import { useDirectory } from "@/app/directory";
import { Empty, EmptyHeader, EmptyMedia, EmptyTitle } from "@/components/ui/empty";
import { PageHeader, ReadStatus } from "@/components/page";
import { SourceDetails } from "@/features/source-details";
import { matchesSource } from "@/lib/navigation";
import { api, errorText, type APISource, type LocalImportBatchResult } from "@/lib/desktop";
import { maskAccountLabel, sourceKeyLabel } from "@/lib/livestream";
import { isServer } from "@/lib/runtime";
import { usePresentation } from "@/presentation";
import { useRefreshModels } from "./card-actions";
import { useLocalImport } from "./sources/local-import";
import { useManualForm } from "./sources/manual-form";
import { SourceCard } from "./sources/source-card";
import { useTemplatePicker } from "./sources/template-picker";

export const APISourcesPanel: FC = () => {
  const { t, locale } = usePresentation();
  const client = useQueryClient();
  const { sources, prefs } = useDirectory();
  const rows = sources.data?.custom;
  const [search, setSearch] = useState("");
  const [pendingDelete, setPendingDelete] = useState<APISource | null>(null);
  const details = useCardMorph<string>((id) => id);
  const addedId = useRef<string | null>(null);

  const livestream = prefs.data?.prefs.livestream ?? true;

  const refreshModels = useRefreshModels("source");

  async function onCreated(created: APISource) {
    addedId.current = created.id;
    setSearch("");
    await client.refetchQueries({ queryKey: ["api-sources"] });
    await client.invalidateQueries({ queryKey: ["home"] });
    await client.invalidateQueries({ queryKey: ["status"] });
    toastManager.add({
      title: t("添加成功，已同步 {count} 个模型", { count: created.modelCount }),
      type: "success",
    });
  }

  async function onImported(batch: LocalImportBatchResult) {
    if (batch.imported > 0) {
      const first = (batch.items ?? []).find((item) => item.status === "imported" && item.source)?.source;
      if (first) {
        addedId.current = first.id;
      }
      setSearch("");
      await client.refetchQueries({ queryKey: ["api-sources"] });
      await client.invalidateQueries({ queryKey: ["home"] });
      await client.invalidateQueries({ queryKey: ["status"] });
      if (batch.failed > 0) {
        toastManager.add({
          title: t("已导入 {imported} 个供应商，{failed} 个失败", {
            imported: batch.imported,
            failed: batch.failed,
          }),
          type: "warning",
        });
      } else {
        toastManager.add({
          title: t("已导入 {count} 个供应商", { count: batch.imported }),
          type: "success",
        });
      }
    }
  }

  // Keep all drafts in the page when the list changes between empty and populated.
  const manual = useManualForm(onCreated);
  const picker = useTemplatePicker(rows, onCreated, manual.open);
  const localImport = useLocalImport(livestream, onImported);

  const removeSource = useMutation({
    mutationFn: (id: string) => api.deleteAPISource(id),
    onSuccess: async () => {
      setPendingDelete(null);
      await client.invalidateQueries({ queryKey: ["api-sources"] });
      await client.invalidateQueries({ queryKey: ["home"] });
      await client.invalidateQueries({ queryKey: ["status"] });
    },
  });

  const actions = (
    <>
      <Button onClick={picker.open}>
        <Plus size={15} trigger="auto" />
        {t("从模板添加")}
      </Button>
      <Button variant={rows?.length ? "ghost" : "outline"} onClick={manual.open}>
        <SquarePen size={15} trigger="auto" />
        {t("手动添加")}
      </Button>
      {!isServer && (
        <Button variant={rows?.length ? "ghost" : "outline"} onClick={localImport.open}>
          <Download size={15} trigger="auto" />
          {t("从本地导入")}
        </Button>
      )}
    </>
  );

  if (sources.isError && !rows?.length) {
    return <ReadStatus page retry={() => void sources.refetch()}>{errorText(sources.error, locale)}</ReadStatus>;
  }
  if (!rows) {
    return <ReadStatus page>{t("正在读取 API 来源…")}</ReadStatus>;
  }
  if (rows.length === 0) {
    return (
      <>
        <Empty>
          <EmptyHeader>
            <EmptyMedia><Cube size={40} trigger="none" /></EmptyMedia>
            <EmptyTitle>{t("接入 API")}</EmptyTitle>
          </EmptyHeader>
          <div className="empty-actions">{actions}</div>
        </Empty>
        {picker.dialog}
        {manual.dialog}
        {!isServer && localImport.dialog}
      </>
    );
  }

  const searchable = rows.length > 6;
  const visible = searchable ? rows.filter((item) => matchesSource(item, search)) : rows;

  return (
    <section className="flex flex-col">
      <PageHeader>
        {actions}
        {searchable && (
          <div className="relative ml-auto w-72 shrink-0">
            <Search size={15} trigger="none" className="pointer-events-none absolute top-1/2 left-3 z-10 -translate-y-1/2 text-muted-foreground" />
            <Input type="search" autoComplete="off" value={search}
              aria-label={t("搜索名称、域名或密钥尾号")} placeholder={t("搜索名称、域名或密钥尾号")}
              onChange={(event) => {
                setSearch(event.target.value);
                event.target.closest('[data-slot="scroll-area-viewport"]')?.scrollTo(0, 0);
              }} />
          </div>
        )}
      </PageHeader>
      {sources.isError && <ReadStatus retry={() => void sources.refetch()}>{errorText(sources.error, locale)}</ReadStatus>}
      {visible.length === 0 && (
        <Empty size="panel" role="status" aria-live="polite">
          <EmptyHeader>
            <EmptyTitle className="soft">
              {search.trim()
                ? t("没有匹配「{query}」的结果", { query: search.trim() })
                : t("没有匹配的结果")}
            </EmptyTitle>
          </EmptyHeader>
          <Button variant="outline" size="sm" onClick={() => setSearch("")}>{t("清除搜索")}</Button>
        </Empty>
      )}
      <ul className="content-grid source-list">
        {visible.map((source) => (
          <li className="min-w-0" key={source.id} onFocus={(event) => {
            // Native focus scrolling can leave a partially visible row under the sticky header.
            const row = event.currentTarget;
            if (row.contains(event.target) && event.target.matches(":focus-visible")) {
              row.scrollIntoView({ block: "nearest" });
            }
          }} ref={(item) => {
            if (item && addedId.current === source.id) {
              item.scrollIntoView({ block: "nearest" });
              addedId.current = null;
            }
          }}>
            <SourceCard
              source={source}
              livestream={livestream}
              hidden={details.canMorph && details.activeKey === source.id}
              refresh={refreshModels}
              onOpen={() => details.open(source.id)}
              onDelete={() => setPendingDelete(source)}
            />
          </li>
        ))}
      </ul>
      <Dialog
        open={details.active !== null}
        onOpenChange={(open) => {
          if (!open) details.close();
        }}
      >
        {details.active ? (() => {
          const source = rows.find((row) => row.id === details.active);
          return (
            <DialogPopup
              morph={details.canMorph}
              className="h-144 max-w-4xl overflow-hidden"
              closeProps={{ "aria-label": t("关闭") }}
            >
              {source ? (
                <SourceDetails
                  key={source.id}
                  source={source}
                  livestream={livestream}
                  refreshing={refreshModels.isPending && refreshModels.variables === source.id}
                  refreshFailed={refreshModels.isError && refreshModels.variables === source.id}
                  onRefresh={() => refreshModels.mutate(source.id)}
                />
              ) : (
                <DialogHeader><DialogTitle>{t("来源不存在")}</DialogTitle></DialogHeader>
              )}
            </DialogPopup>
          );
        })() : null}
      </Dialog>
      {picker.dialog}
      {manual.dialog}
      {!isServer && localImport.dialog}
      <AlertDialog
        open={pendingDelete !== null}
        onOpenChange={(open) => {
          if (!open) {
            setPendingDelete(null);
          }
        }}
      >
        <AlertDialogPopup>
          <AlertDialogHeader>
            <AlertDialogTitle>{t("删除这个来源？")}</AlertDialogTitle>
            <AlertDialogDescription>
              {t("{account} 会从配置中移除。正在运行的服务也不再使用它。", {
                account: maskAccountLabel(
                  pendingDelete ? `${pendingDelete.label} · ${sourceKeyLabel(pendingDelete.keyMask, livestream)}` : "",
                  livestream,
                ),
              })}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogClose render={<Button variant="outline" />}>{t("取消")}</AlertDialogClose>
            <Button
              variant="destructive"
              data-sound="delete"
              loading={removeSource.isPending}
              onClick={() => {
                if (pendingDelete) {
                  removeSource.mutate(pendingDelete.id);
                }
              }}
            >
              <Trash size={15} trigger="auto" />
              {t("删除")}
            </Button>
          </AlertDialogFooter>
        </AlertDialogPopup>
      </AlertDialog>
    </section>
  );
};
