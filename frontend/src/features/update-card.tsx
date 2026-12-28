import { Events } from "@wailsio/runtime";
import { motion } from "motion/react";
import { useEffect, useState } from "react";
import Markdown from "react-markdown";
import remarkGfm from "remark-gfm";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Progress } from "@/components/ui/progress";
import { ScrollArea } from "@/components/ui/scroll-area";
import { fixActionLabel, notifyAppError, runErrorFix } from "@/lib/error-toast";
import { type AppErrorPayload, formatAppError } from "@/lib/errors";
import { useUIMotion } from "@/lib/ui-motion";
import { downloadPercent, type UpdateAction, type updatePrompt } from "@/lib/update-prompt";
import { usePresentation } from "@/presentation";

function DownloadProgress() {
  const { t } = usePresentation();
  const { transition } = useUIMotion(0.15);
  const [percent, setPercent] = useState<number | null>(null);
  const [stage, setStage] = useState("正在下载");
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
  notes: string;
  error?: AppErrorPayload | null;
  pending: UpdateAction | null;
  run: (action: UpdateAction) => void;
  dismiss: () => void;
};

export function UpdateCard({ prompt, version, notes, error, pending, run, dismiss }: CardProps) {
  const { t, locale } = usePresentation();
  const { reduced, transition } = useUIMotion(0.18);
  const [expanded, setExpanded] = useState(false);
  const { action } = prompt;
  const hasNotes = !!notes.trim();
  const formattedError = error && error.code && error.code !== "UNKNOWN" ? formatAppError(error, locale) : null;
  const detailText = formattedError ? formattedError.title : t(prompt.detail);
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
        <div aria-live="polite" className="flex items-center gap-2">
          <h2 className="card-title wrap-anywhere">{t(prompt.title, { version })}</h2>
          {version.includes("-rc.") ? <Badge variant="secondary">RC</Badge> : null}
        </div>
        {action ? <p className="caption soft">{detailText}</p> : <DownloadProgress />}
      </motion.div>
      {hasNotes && expanded ? (
        <ScrollArea className="h-auto max-h-36 [&_[data-slot=scroll-area-viewport]]:max-h-36" scrollFade scrollbarGutter overscrollContain>
          <div id="update-notes" className="body-copy wrap-anywhere [&_a]:underline [&_li]:ml-5 [&_ol]:list-decimal [&_p]:my-1 [&_pre]:whitespace-pre-wrap [&_ul]:list-disc">
            <Markdown
              remarkPlugins={[remarkGfm]}
              components={{ a: ({ href, children }) => <a href={href} target="_blank" rel="noreferrer">{children}</a> }}
            >
              {notes}
            </Markdown>
          </div>
        </ScrollArea>
      ) : null}
      <div className="flex flex-wrap items-center justify-end gap-1">
        {hasNotes ? (
          <button
            type="button"
            className="caption soft mr-auto cursor-pointer py-1 underline-offset-4 hover:underline focus-visible:underline"
            aria-expanded={expanded}
            aria-controls={expanded ? "update-notes" : undefined}
            onClick={() => setExpanded(!expanded)}
          >
            {expanded ? t("收起更新说明") : t("查看更新说明")}
          </button>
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
            onClick={() => {
              setExpanded(false);
              run(action);
            }}
          >
            {t(prompt.button)}
          </Button>
        ) : null}
      </div>
    </motion.aside>
  );
}
