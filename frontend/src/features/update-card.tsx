import { Events } from "@wailsio/runtime";
import { ArrowUpRight } from "kubai-icons-react/line";
import { motion } from "motion/react";
import { useEffect, useState } from "react";
import { ErrorMessage } from "@/components/error-message";
import { Button } from "@/components/ui/button";
import { Progress } from "@/components/ui/progress";
import { fixActionLabel, notifyAppError, runErrorFix } from "@/lib/error-toast";
import { type AppErrorPayload, formatAppError } from "@/lib/errors";
import type { TranslationKey } from "@/lib/i18n";
import { openExternalURL } from "@/lib/runtime";
import { useUIMotion } from "@/lib/ui-motion";
import { downloadPercent, releaseTagURL, type UpdateAction, type updatePrompt, versionTransition } from "@/lib/update-prompt";
import { usePresentation } from "@/presentation";

function DownloadProgress() {
  const { t } = usePresentation();
  const { transition } = useUIMotion(0.15);
  const [percent, setPercent] = useState<number | null>(null);
  const [stage, setStage] = useState<TranslationKey>("正在下载");
  useEffect(() => {
    const progress = Events.On("wails:updater:download-progress", ({ data }) => {
      const notice = (Array.isArray(data) ? data[0] : data) as { written?: number; total?: number };
      setPercent(downloadPercent(notice?.written ?? 0, notice?.total ?? 0));
    });
    const verify = Events.On("wails:updater:verifying", () => setStage("正在校验下载的文件。"));
    const install = Events.On("wails:updater:installing", () => setStage("正在准备安装。"));
    return () => { progress(); verify(); install(); };
  }, []);
  return (
    <div className="flex flex-col gap-2">
      <div className="caption soft flex justify-between tabular-nums">
        <motion.span key={stage} initial={{ opacity: 0 }} animate={{ opacity: 1 }} transition={transition}>
          {t(stage)}
        </motion.span>
        {stage === "正在下载" && percent !== null ? <span>{percent}%</span> : null}
      </div>
      <Progress aria-label={t(stage)} value={stage === "正在下载" ? percent : 100} />
    </div>
  );
}

type CardProps = {
  prompt: NonNullable<ReturnType<typeof updatePrompt>>;
  version: string;
  currentVersion?: string;
  showChangelog?: boolean;
  error?: AppErrorPayload | null;
  pending: UpdateAction | null;
  run: (action: UpdateAction) => void;
  dismiss: () => void;
};

export function UpdateCard({
  prompt,
  version,
  currentVersion = "",
  showChangelog = false,
  error,
  pending,
  run,
  dismiss,
}: CardProps) {
  const { t, locale } = usePresentation();
  const { reduced, transition } = useUIMotion(0.18);
  const { action } = prompt;
  const formattedError = error && error.code && error.code !== "UNKNOWN" ? formatAppError(error, locale) : null;
  const errorDetailText = formattedError ? formattedError.title : (prompt.detail ? t(prompt.detail) : "");
  const span = showChangelog ? versionTransition(currentVersion, version) : "";
  const subtitleText = [span, prompt.detail ? t(prompt.detail) : ""].filter(Boolean).join(" · ");
  const changelogURL = showChangelog ? releaseTagURL(version) : "";
  const fix = formattedError?.fix;

  return (
    <motion.aside
      aria-label={t("应用更新")}
      data-slot="update-card"
      className="card-surface fixed right-5 bottom-5 z-30 flex w-84 max-w-[calc(100vw-2.5rem)] flex-col gap-3 p-4"
      initial={{ opacity: 0, y: reduced ? 0 : 8 }}
      animate={{ opacity: 1, y: 0 }}
      transition={transition}
    >
      <motion.div key={prompt.title} initial={{ opacity: 0 }} animate={{ opacity: 1 }} transition={transition} className="flex flex-col gap-1">
        <div aria-live="polite">
          <h2 className="card-title wrap-anywhere">{t(prompt.title, { version })}</h2>
        </div>
        {action ? (
          error ? (
            <ErrorMessage
              error={error}
              title={errorDetailText}
              locale={locale}
              variant="compact"
              titleClassName="caption soft"
            />
          ) : subtitleText ? (
            <p className="caption soft tabular-nums">{subtitleText}</p>
          ) : null
        ) : <DownloadProgress />}
      </motion.div>
      <div className="flex flex-wrap items-center justify-end gap-1">
        {changelogURL ? (
          <a
            href={changelogURL}
            className="caption soft focus-outline mr-auto inline-flex items-center gap-0.5 rounded-sm py-1 underline-offset-4 hover:text-foreground hover:underline"
            onClick={(event) => {
              event.preventDefault();
              void openExternalURL(changelogURL).catch((openError: unknown) => notifyAppError(openError, { locale }));
            }}
          >
            {t("更新日志")}
            <ArrowUpRight size={13} trigger="auto" />
          </a>
        ) : null}
        <Button size="sm" variant="ghost" disabled={pending === "restart"} onClick={dismiss}>{t(prompt.dismiss)}</Button>
        {fix ? (
          <Button
            size="sm"
            variant="outline"
            disabled={!!pending}
            onClick={() => {
              void runErrorFix(fix, { locale }).catch((fixError: unknown) => notifyAppError(fixError, { locale }));
            }}
          >
            {fixActionLabel(fix, locale)}
          </Button>
        ) : null}
        {action ? (
          <Button
            size="sm"
            loading={pending === action}
            disabled={!!pending}
            onClick={() => run(action)}
          >
            {t(prompt.button)}
          </Button>
        ) : null}
      </div>
    </motion.aside>
  );
}
