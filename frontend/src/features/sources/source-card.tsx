import { Card } from "@/components/ui/card";
import { SourceIcon } from "@/features/source-icon";
import type { APISource } from "@/lib/desktop";
import { maskAccountLabel, sourceKeyLabel } from "@/lib/livestream";
import { usePresentation } from "@/presentation";
import { CardActions, type useRefreshModels } from "../card-actions";

export function SourceCard({ source, livestream, hidden, refresh, onOpen, onDelete }: {
  source: APISource;
  livestream: boolean;
  hidden: boolean;
  refresh: ReturnType<typeof useRefreshModels>;
  onOpen: () => void;
  onDelete: () => void;
}) {
  const { t } = usePresentation();
  const keyLabel = sourceKeyLabel(source.keyMask, livestream);
  const titleText = maskAccountLabel(source.label || t("API 来源"), livestream);
  return (
    <Card
      data-morph-card={source.id}
      className={hidden ? "invisible" : undefined}
    >
      <button
        type="button"
        data-sound="none"
        aria-label={t("查看 {name} 的详情", { name: [titleText, keyLabel].filter(Boolean).join(" · ") })}
        className="source-open focus-outline"
        onClick={onOpen}
      />
      <div className="card-head-aligned" data-slot="card-header">
        <span aria-hidden data-morph-icon={source.id} className="card-head-icon">
          <SourceIcon size={24} templateId={source.templateId} />
        </span>
        <div className="min-w-0">
          <div className="card-title truncate">
            <span data-morph-title={source.id} className="inline-block max-w-full truncate align-bottom">
              {titleText}
            </span>
          </div>
          <div className="caption soft mt-0.5 truncate tabular-nums">
            {source.modelCount === 1 ? t("1 个模型") : t("{count} 个模型", { count: source.modelCount })}
          </div>
        </div>
        <div className="card-head-action-optical relative" data-slot="card-action">
          <CardActions source={source} refresh={refresh} onDelete={onDelete} />
        </div>
      </div>
    </Card>
  );
}
