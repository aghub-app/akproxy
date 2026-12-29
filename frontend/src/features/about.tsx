import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { GitBranch } from "kubai-icons-react/duotone";
import { openExternalURL, isServer } from "@/lib/runtime";
import type { FC, MouseEvent } from "react";
import { ReadStatus } from "@/components/page";
import { Button } from "@/components/ui/button";
import { Field, FieldDescription, FieldLabel } from "@/components/ui/field";
import { SegmentedControl, SegmentedControlItem } from "@/components/ui/segmented-control";
import { Switch } from "@/components/ui/switch";
import appIcon from "@/assets/images/appicon.png";
import { useUpdateActions } from "@/features/updates";
import { api, UpdateState, type AppPrefs, type BuildInfo, type UpdatePrefsStatus } from "@/lib/desktop";
import { notifyAppError } from "@/lib/error-toast";
import { usePresentation } from "@/presentation";

function openExternalLink(event: MouseEvent<HTMLAnchorElement>) {
  event.preventDefault();
  void openExternalURL(event.currentTarget.href).catch((error: unknown) => notifyAppError(error));
}

export const AboutTab: FC<{ build: BuildInfo | undefined }> = ({ build }) => {
  const { t, locale } = usePresentation();
  const client = useQueryClient();
  const status = useQuery({ queryKey: ["update-prefs"], queryFn: api.updatePrefStatus });
  const updates = useUpdateActions();
  const save = useMutation({
    mutationFn: (prefs: AppPrefs) => api.saveUpdatePrefs(prefs),
    onMutate: async (prefs) => {
      await client.cancelQueries({ queryKey: ["update-prefs"] });
      const previous = client.getQueryData<UpdatePrefsStatus>(["update-prefs"]);
      if (previous) {
        const switched = prefs.updateChannel !== previous.prefs.updateChannel;
        client.setQueryData<UpdatePrefsStatus>(["update-prefs"], {
          ...previous,
          prefs,
          ...(switched && {
            state: UpdateState.UpdateIdle, readyVersion: "", latestVersion: "",
            releaseNotes: "", lastCheckAt: "", lastCheckResult: "", lastError: null,
          }),
        });
      }
      return { previous };
    },
    onSettled: () => client.invalidateQueries({ queryKey: ["update-prefs"] }),
    onError: (_error, _prefs, context) => {
      if (context?.previous) {
        client.setQueryData(["update-prefs"], context.previous);
      }
    },
  });

  if (status.isError && !status.data) {
    return <ReadStatus retry={() => void status.refetch()}>{t("设置暂时读不到")}</ReadStatus>;
  }
  if (!status.data) {
    return <ReadStatus>{t("正在读取关于信息…")}</ReadStatus>;
  }

  const current = status.data;
  const downloading = current.state === "downloading" || current.state === "silent";
  const dev = build?.version === "dev";
  const autoUpdateEnabled = current.prefs.autoUpdate && current.prefs.autoCheck;
  return (
    <div className="flex flex-col gap-5">
      <div className="about-hero">
        <div className="flex min-w-0 items-center gap-4">
          <img src={appIcon} alt={t("akproxy 图标")} className="size-14 shrink-0" />
          <div className="flex min-w-0 flex-col gap-0.5">
            <div className="flex items-baseline gap-2">
              <span className="brand-wordmark">akproxy</span>
              {build ? (
                <span className="caption soft" title={dev ? build.revision || undefined : undefined}>
                  {build.version}{dev ? ` · ${build.revision ? build.revision.slice(0, 8) : t("不可用")}` : ""}
                </span>
              ) : null}
            </div>
            <span className="caption soft">{isServer && "Server · "}{current.platform}</span>
            {isServer ? null : downloading ? (
              <span className="caption soft">{t("正在更新到 v{version}", { version: current.latestVersion })}</span>
            ) : current.latestVersion ? (
              <button
                type="button"
                className="cursor-pointer text-left text-sm text-primary underline-offset-4 hover:underline focus-visible:underline"
                onClick={updates.show}
              >
                {t("发现新版本 v{version}，查看详情", { version: current.latestVersion })}
              </button>
            ) : current.lastCheckAt ? (
              <span className="caption soft tabular-nums">
                {t(current.lastCheckResult || "检查完成")} · {t("上次检查 {time}", { time: new Intl.DateTimeFormat(locale, { dateStyle: "short", timeStyle: "short" }).format(new Date(current.lastCheckAt.replace(" ", "T"))) })}
              </span>
            ) : null}
          </div>
        </div>
        {isServer ? null : current.readyVersion ? (
          <Button size="sm" loading={updates.pending === "restart"} disabled={save.isPending} onClick={() => updates.run("restart")}>
            {t("重启以更新到 v{version}", { version: current.readyVersion })}
          </Button>
        ) : (
          <Button
            variant="outline"
            size="sm"
            data-sound="refresh"
            loading={updates.pending === "check" || current.state === "checking"}
            disabled={downloading || save.isPending}
            onClick={() => updates.run("check")}
          >
            {t("检查更新")}
          </Button>
        )}
      </div>
      {!isServer && <div className="settings-section">
        <Field className="setting-row">
          <div className="setting-row-copy">
            <FieldLabel>{t("自动更新")}</FieldLabel>
            <FieldDescription>{t("有新版本时自动检查并下载，就绪后提示重启。")}</FieldDescription>
          </div>
          <div className="setting-row-control">
            <Switch
              disabled={save.isPending}
              checked={autoUpdateEnabled}
              onCheckedChange={(enabled) =>
                save.mutate({
                  ...current.prefs,
                  autoUpdate: enabled,
                  autoCheck: enabled,
                  checkIntervalHours: 24,
                })
              }
            />
          </div>
        </Field>
        <Field className="setting-row">
          <div className="setting-row-copy">
            <FieldLabel>{t("更新通道")}</FieldLabel>
            <FieldDescription>{t("预览版可提前试用新功能，也会收到正式版更新。")}</FieldDescription>
          </div>
          <div className="setting-row-control">
            <SegmentedControl
              size="sm"
              aria-label={t("更新通道")}
              value={current.prefs.updateChannel}
              disabled={save.isPending || updates.pending === "restart"}
              onValueChange={(updateChannel) => {
                if (updateChannel === "stable" || updateChannel === "rc") {
                  save.mutate({ ...current.prefs, updateChannel });
                }
              }}
            >
              <SegmentedControlItem value="stable" aria-labelledby="update-channel-stable">
                <span id="update-channel-stable">{t("正式版")}</span>
              </SegmentedControlItem>
              <SegmentedControlItem value="rc" aria-labelledby="update-channel-rc">
                <span id="update-channel-rc">{t("预览版 (RC)")}</span>
              </SegmentedControlItem>
            </SegmentedControl>
          </div>
        </Field>
      </div>}
      <div className="about-footer caption soft">
        <span className="flex items-center gap-1.5 font-medium">
          <GitBranch size={15} trigger="auto" />
          MIT
        </span>
        <div className="flex items-center gap-5">
          <a className="focus-outline rounded-sm underline-offset-4 hover:text-foreground hover:underline" href="https://github.com/aghub-app/akproxy" onClick={openExternalLink}>
            {t("源代码")}
          </a>
          <a className="focus-outline rounded-sm underline-offset-4 hover:text-foreground hover:underline" href="https://github.com/aghub-app/akproxy/issues" onClick={openExternalLink}>
            {t("问题反馈")}
          </a>
        </div>
      </div>
    </div>
  );
};
