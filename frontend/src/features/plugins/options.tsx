import { useRef, useState } from "react";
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
  if (!json.trim()) return null;
  try {
    const value = JSON.parse(json);
    if (value && typeof value === "object" && !Array.isArray(value)) return value;
  } catch {}
  return null;
}

function readMapping(pairs: Pair[]) {
  const entries = new Map<string, string>();
  const invalid = new Map<number, "from" | "to">();
  for (const pair of pairs) {
    const from = pair.from.trim();
    const to = pair.to.trim();
    if (!from && !to) continue;
    if (!from || entries.has(from)) invalid.set(pair.id, "from");
    else if (!to) invalid.set(pair.id, "to");
    else entries.set(from, to);
  }
  return { mapping: Object.fromEntries(entries), invalid };
}

export function usePluginOptions(item: Listing) {
  const { t } = usePresentation();
  const slug = pluginSlug(item.package);
  const [start] = useState(() => objectValue(item.options) ?? {});
  const [example] = useState(() => objectValue(item.example) ?? {});
  const [pairs, setPairs] = useState<Pair[]>(() => {
    const list = Object.entries(start.mapping ?? {}).map(([from, to], id) => ({ from, to: String(to), id }));
    return list.length ? list : [{ from: "", to: "", id: 0 }];
  });
  const [prompt, setPrompt] = useState<string>(() => String(start.system_prompt ?? ""));
  const [mode, setMode] = useState<string>(() =>
    String(start.mode ?? (slug === "fix-tool-args" ? "repair" : "observe")),
  );
  const [raw, setRaw] = useState<string>(() => (item.options ? JSON.stringify(start, null, 2) : ""));
  const [edited, setEdited] = useState(false);
  const { mapping, invalid } = readMapping(pairs);
  const hasJSON = Object.keys(example).length > 0 || Object.keys(start).length > 0;
  let heading: string | null = null;
  let error: string | null = null;
  let options = item.options;

  // Leave the original payload untouched when only the platform settings change.
  if (slug === "model-map") {
    heading = t("模型映射");
    if (invalid.size) error = t("请填完整每一行映射，原模型不能重复");
    if (edited) options = JSON.stringify({ ...start, mapping });
  } else if (slug === "system-prompt") {
    heading = t("提示词");
    if (edited) options = JSON.stringify({ ...start, system_prompt: prompt });
  } else if (slug === "codex-image-history" || slug === "fix-tool-args") {
    heading = t("模式");
    if (edited) options = JSON.stringify({ ...start, mode });
  } else if (hasJSON) {
    heading = t("插件配置");
    if (edited) options = raw;
    if (options.trim() && !objectValue(options)) error = t("请输入有效的 JSON 对象");
  }

  return {
    heading, options, error, slug, pairs, invalid, prompt, mode, raw, example,
    addPair: () => setPairs([...pairs, { from: "", to: "", id: (pairs.at(-1)?.id ?? 0) + 1 }]),
    updatePairs(next: Pair[]) {
      setEdited(true);
      setPairs(next);
    },
    updatePrompt(value: string) {
      setEdited(true);
      setPrompt(value);
    },
    updateMode(value: string) {
      setEdited(true);
      setMode(value);
    },
    updateRaw(value: string) {
      setEdited(true);
      setRaw(value);
    },
  };
}

type PluginOptionsState = ReturnType<typeof usePluginOptions>;

export function OptionsEditor({ state, submitted }: { state: PluginOptionsState; submitted: boolean }) {
  const { t } = usePresentation();
  const { slug, pairs, updatePairs, prompt, updatePrompt, mode, updateMode, raw, updateRaw } = state;
  const lastInput = useRef<HTMLInputElement>(null);
  if (slug === "model-map")
    return (
      <div className="plugin-option">
        <div className="mapping-head caption soft">
          <span>{t("原模型")}</span>
          <span>{t("目标模型")}</span>
        </div>
        {pairs.map(({ id, from, to }, i) => (
          <div className="mapping-row" key={id}>
            <Input
              ref={i === pairs.length - 1 ? lastInput : undefined}
              aria-invalid={submitted ? state.invalid.get(id) === "from" : undefined}
              aria-label={t("原模型")}
              placeholder="fast"
              value={from}
              onChange={(e) => updatePairs(pairs.map((p, j) => (i === j ? { id, from: e.target.value, to } : p)))}
            />
            <ArrowRight size={16} />
            <Input
              aria-invalid={submitted ? state.invalid.get(id) === "to" : undefined}
              aria-label={t("目标模型")}
              placeholder="v0-pro"
              value={to}
              onChange={(e) => updatePairs(pairs.map((p, j) => (i === j ? { id, from, to: e.target.value } : p)))}
            />
            <Button
              aria-label={t("删除映射")}
              variant="ghost"
              size="sm"
              onClick={() => updatePairs(pairs.filter((p) => p.id !== id))}
            >
              <XIcon />
            </Button>
          </div>
        ))}
        <button
          type="button"
          className="add-mapping flex items-center gap-1 self-start"
          onClick={(e) => {
            const button = e.currentTarget;
            state.addPair();
            requestAnimationFrame(() => {
              lastInput.current?.focus();
              button.scrollIntoView({ block: "nearest" });
            });
          }}
        >
          <Plus size={14} />
          {t("添加映射")}
        </button>
      </div>
    );
  if (slug === "system-prompt")
    return <Textarea rows={9} aria-label={t("提示词")} value={prompt} onChange={(e) => updatePrompt(e.target.value)} />;

  if (slug === "codex-image-history" || slug === "fix-tool-args") {
    const fix = slug === "fix-tool-args";
    return (
      <div className="flex flex-col items-start gap-3">
        <SegmentedControl
          size="sm"
          aria-label={t("模式")}
          value={mode}
          onValueChange={(next) => { if (next) updateMode(next); }}
        >
          <SegmentedControlItem value={fix ? "off" : "observe"}>
            {fix ? t("关闭") : t("观察")}
          </SegmentedControlItem>
          <SegmentedControlItem value={fix ? "repair" : "enforce"}>
            {fix ? t("修复") : t("精简")}
          </SegmentedControlItem>
        </SegmentedControl>
        <p className="text-sm soft">
          {fix
            ? mode === "off" ? t("保留原始工具参数。") : t("调用工具前，自动修复格式有误的参数。")
            : mode === "observe" ? t("只检查哪些历史图片可以精简，不修改请求。") : t("保留本轮图片，将历史图片替换为文字占位。")}
        </p>
      </div>
    );
  }
  return (
    <label className="plugin-option">
      <Textarea
        className="font-mono"
        rows={8}
        aria-invalid={submitted ? !!state.error : undefined}
        aria-label={t("插件配置")}
        spellCheck={false}
        value={raw}
        placeholder={JSON.stringify(state.example, null, 2)}
        onChange={(e) => updateRaw(e.target.value)}
      />
      <span className="caption soft">{t("留空使用插件默认配置。")}</span>
    </label>
  );
}
