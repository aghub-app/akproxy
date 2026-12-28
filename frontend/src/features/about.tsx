import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { GitBranch } from "kubai-icons-react/duotone";
import { Browser } from "@wailsio/runtime";
import type { FC, MouseEvent } from "react";
import { ReadStatus } from "@/components/page";
import { Button } from "@/components/ui/button";
import { Field, FieldDescription, FieldLabel } from "@/components/ui/field";
import { Switch } from "@/components/ui/switch";
import appIcon from "@/assets/images/appicon.png";
import { beginManualUpdateCheck, finishManualUpdateCheck, showNewRelease } from "@/features/update-dialog";
import { api, type AppPrefs, type BuildInfo, type UpdatePrefsStatus } from "@/lib/desktop";
import { notifyAppError } from "@/lib/error-toast";
import { usePresentation } from "@/presentation";

function openExternalLink(event: MouseEvent<HTMLAnchorElement>) {
  event.preventDefault();
  void Browser.OpenURL(event.currentTarget.href).catch((error: unknown) => notifyAppError(error));
}

export const AboutTab: FC<{ build: BuildInfo | undefined }> = ({ build }) => {
  const { t, locale } = usePresentation();
  const client = useQueryClient();
  const status = useQuery({ queryKey: ["update-prefs"], queryFn: api.updatePrefStatus });
  const check = useMutation({
    mutationFn: api.checkUpdates,
    onError: () => {
      finishManualUpdateCheck();
    },
  });
  const save = useMutation({
    mutationFn: (prefs: AppPrefs) => api.saveUpdatePrefs(prefs),
    onMutate: async (prefs) => {
      await client.cancelQueries({ queryKey: ["update-prefs"] });
      const previous = client.getQueryData<UpdatePrefsStatus>(["update-prefs"]);
      if (previous) {
        client.setQueryData<UpdatePrefsStatus>(["update-prefs"], { ...previous, prefs });
      }
      return { previous };
    },
    onSuccess: (next) => {
      client.setQueryData(["update-prefs"], next);
    },
    onError: (_error, _prefs, context) => {
      if (context?.previous) {
        client.setQueryData(["update-prefs"], context.previous);
      } else {
        void client.invalidateQueries({ queryKey: ["update-prefs"] });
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
            <span className="caption soft">{current.platform}</span>
            {current.latestVersion ? (
              <button
                type="button"
                className="focus-outline rounded-sm text-left text-sm text-primary underline-offset-4 hover:underline"
                onClick={() => showNewRelease({ version: current.latestVersion })}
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
        <Button
          variant="outline"
          size="sm"
          data-sound="refresh"
          loading={check.isPending}
          onClick={() => {
            beginManualUpdateCheck();
            check.mutate();
          }}
        >
          {t("检查更新")}
        </Button>
      </div>
      <div className="settings-section">
        <Field className="setting-row">
          <div className="setting-row-copy">
            <FieldLabel>{t("自动更新")}</FieldLabel>
            <FieldDescription>{t("有新版本时自动检查并下载，就绪后提示重启。")}</FieldDescription>
          </div>
          <div className="setting-row-control">
            <Switch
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
      </div>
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
