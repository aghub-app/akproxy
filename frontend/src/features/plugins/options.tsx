import { useState, type ReactNode } from "react";
import { ArrowRight, Plus, XIcon } from "kubai-icons-react/line";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Textarea } from "@/components/ui/textarea";
import { SegmentedControl, SegmentedControlItem } from "@/components/ui/segmented-control";
import { usePresentation } from "@/presentation";
import type { Listing } from "@/lib/plugins";
import { pluginSlug } from "./common";

type Pair = { from: string; to: string; id: number };
function objectValue(json: string) {
  try {
    const x = JSON.parse(json);
    if (x && typeof x === "object" && !Array.isArray(x)) return x;
  } catch {}
  return {};
}

export function OptionsEditor({ item, onChange, children }: {
  item: Listing;
  onChange: (text: string | null) => void;
  children?: ReactNode;
}) {
  const { t } = usePresentation();
  const slug = pluginSlug(item.package);
  const [start] = useState(() => objectValue(item.options));
  const [pairs, setPairs] = useState<Pair[]>(() => {
    const list = Object.entries(start.mapping ?? {}).map(([from, to], id) => ({ from, to: String(to), id }));
    return list.length ? list : [{ from: "", to: "", id: 0 }];
  });
  function change(next: Pair[]) {
    setPairs(next);
    const mapping = Object.fromEntries(
      next.filter((x) => x.from.trim() && x.to.trim()).map((x) => [x.from.trim(), x.to.trim()]),
    );
    const invalid =
      next.some((x) => Boolean(x.from.trim()) !== Boolean(x.to.trim())) ||
      Object.keys(mapping).length !== next.filter((x) => x.from.trim()).length;
    onChange(invalid ? null : JSON.stringify({ ...start, mapping }));
  }
  if (slug === "model-map")
    return (
      <div className="plugin-option">
        <div className="field-label">{t("模型映射")}</div>
        {pairs.map(({ id, from, to }, i) => (
          <div className="flex items-center gap-2" key={id}>
            <Input
              aria-label={t("原模型")}
              placeholder="fast"
              value={from}
              onChange={(e) => change(pairs.map((p, j) => (i === j ? { id, from: e.target.value, to } : p)))}
            />
            <ArrowRight size={16} className="shrink-0" />
            <Input
              aria-label={t("目标模型")}
              placeholder="v0-pro"
              value={to}
              onChange={(e) => change(pairs.map((p, j) => (i === j ? { id, from, to: e.target.value } : p)))}
            />
            <Button
              aria-label={t("删除映射")}
              variant="ghost"
              size="sm"
              onClick={() => change(pairs.filter((p) => p.id !== id))}
            >
              <XIcon />
            </Button>
          </div>
        ))}
        <button
          className="caption soft flex items-center gap-1 self-start"
          onClick={() => setPairs([...pairs, { from: "", to: "", id: (pairs.at(-1)?.id ?? 0) + 1 }])}
        >
          <Plus size={14} />
          {t("添加映射")}
        </button>
      </div>
    );
  if (slug === "system-prompt")
    return (
      <label className="plugin-option field-label">
        {t("提示词")}
        <Textarea
          rows={3}
          defaultValue={start.system_prompt ?? ""}
          onChange={(e) => onChange(JSON.stringify({ ...start, system_prompt: e.target.value }))}
        />
      </label>
    );
  if (slug === "codex-image-history" || slug === "fix-tool-args") {
    const fix = slug === "fix-tool-args";
    return (
      <div className="plugin-option flex-row justify-between items-center">
        <span className="field-label">{t("模式")}</span>
        <SegmentedControl
          size="sm"
          aria-label={t("模式")}
          defaultValue={start.mode ?? (fix ? "repair" : "observe")}
          onValueChange={(mode) => onChange(JSON.stringify({ ...start, mode }))}
        >
          <SegmentedControlItem value={fix ? "off" : "observe"}>
            {fix ? t("关闭") : t("观察")}
          </SegmentedControlItem>
          <SegmentedControlItem value={fix ? "repair" : "enforce"}>
            {fix ? t("修复") : t("精简")}
          </SegmentedControlItem>
        </SegmentedControl>
      </div>
    );
  }
  return (
    <details className="mt-4">
      <summary className="field-label cursor-pointer">{t("高级配置")}</summary>
      {children}
      {children && <div className="field-label mt-4">{t("插件配置")}</div>}
      <Textarea
        className="font-mono mt-2"
        rows={5}
        aria-label={t("插件配置")}
        defaultValue={item.options ? JSON.stringify(start, null, 2) : ""}
        placeholder={item.example ? JSON.stringify(objectValue(item.example), null, 2) : "{}"}
        onChange={(e) => onChange(e.target.value)}
      />
    </details>
  );
}
