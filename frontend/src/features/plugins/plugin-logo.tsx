import Antigravity from "@lobehub/icons/es/Antigravity/components/Color";
import Cline from "@lobehub/icons/es/Cline/components/Mono";
import WorkersAI from "@lobehub/icons/es/WorkersAI/components/Color";
import Colab from "@lobehub/icons/es/Colab/components/Color";
import Cursor from "@lobehub/icons/es/Cursor/components/Mono";
import Doubao from "@lobehub/icons/es/Doubao/components/Color";
import ElevenLabs from "@lobehub/icons/es/ElevenLabs/components/Mono";
import GoogleCloud from "@lobehub/icons/es/GoogleCloud/components/Color";
import Kimi from "@lobehub/icons/es/Kimi/components/Color";
import Kiro from "@lobehub/icons/es/Kiro/components/Color";
import Minimax from "@lobehub/icons/es/Minimax/components/Color";
import Mistral from "@lobehub/icons/es/Mistral/components/Color";
import XiaomiMiMo from "@lobehub/icons/es/XiaomiMiMo/components/Mono";
import NousResearch from "@lobehub/icons/es/NousResearch/components/Mono";
import Qoder from "@lobehub/icons/es/Qoder/components/Color";
import Qwen from "@lobehub/icons/es/Qwen/components/Color";
import Sakana from "@lobehub/icons/es/Sakana/components/Color";
import SenseNova from "@lobehub/icons/es/SenseNova/components/Color";
import Stepfun from "@lobehub/icons/es/Stepfun/components/Mono";
import Trae from "@lobehub/icons/es/Trae/components/Color";
import V0 from "@lobehub/icons/es/V0/components/Mono";
import XAI from "@lobehub/icons/es/XAI/components/Mono";
import OpenCode from "@lobehub/icons/es/OpenCode/components/Mono";
import GithubCopilot from "@lobehub/icons/es/GithubCopilot/components/Mono";
import {
  Archive,
  Battery,
  Bell,
  Book,
  Braces,
  Building,
  Clipboard,
  Compass,
  Database,
  EyeOff,
  Focus,
  Gauge,
  Heading,
  History,
  Images,
  Layers,
  ListChecks,
  Lock,
  MailCheck,
  MessageSquare,
  Rewind,
  Scissors,
  Shield,
  Shuffle,
  Sliders,
  Tag,
  TextQuote,
  Workflow,
  Wrench,
} from "kubai-icons-react/duotone";
import { useState, type FC } from "react";
import { subscriptions } from "@/lib/providers";
import type { Listing } from "@/lib/plugins";

const brands = new Map<string, FC<{ size?: number }>>([
  ["antigravity", Antigravity],
  ["cline", Cline],
  ["cloudflare-workers-ai", WorkersAI],
  ["colab", Colab],
  ["cursor", Cursor],
  ["doubao", Doubao],
  ["elevenlabs", ElevenLabs],
  ["gcp-ai", GoogleCloud],
  ["kimi", Kimi],
  ["kiro", Kiro],
  ["minimax", Minimax],
  ["minimax-design", Minimax],
  ["mistral", Mistral],
  ["mimocode", XiaomiMiMo],
  ["nousresearch", NousResearch],
  ["qoder", Qoder],
  ["qwen-token-plan-cookie", Qwen],
  ["sakana", Sakana],
  ["sensenova", SenseNova],
  ["stepfun", Stepfun],
  ["trae", Trae],
  ["v0", V0],
  ["xai", XAI],
  ["opencode", OpenCode],
  ["githubcopilot", GithubCopilot],
]);
const gateways = new Map<string, typeof Shuffle>([
  ["model-map", Shuffle],
  ["codex-image-history", Images],
  ["system-prompt", TextQuote],
  ["fix-tool-args", Braces],
  ["gateway-aelios", Database],
  ["gateway-hindsight", History],
  ["gateway-notify", Bell],
  ["gateway-nowledge-mem", Book],
  ["antigravity-cloak", EyeOff],
  ["codex-history", Rewind],
  ["company-guard", Building],
  ["empty-reply", MessageSquare],
  ["history-trim", Scissors],
  ["output-strategy", Workflow],
  ["param-override", Sliders],
  ["required-array", ListChecks],
  ["reserve", Battery],
  ["service-tier", Gauge],
  ["think-tags", Tag],
  ["tool-choice", Wrench],
  ["tool-summary", Clipboard],
  ["word-guard", Shield],
  ["session-title", Heading],
  ["gateway-agentcompass", Compass],
  ["privacy-gate", Lock],
  ["fovea", Focus],
  ["hooks-mail-watch", MailCheck],
  ["gateway-powercontext", Layers],
  ["gateway-respire-memory", Archive],
]);

export function pluginSlug(pkg: string) {
  return pkg
    .split("/")
    .at(-1)!
    .replace(/^(opencode-|middleware-)/, "")
    .replace(/-auth$/, "");
}
// Render publisher artwork only as an image. Never inject SVG into the
// document or let a manifest address the local network or Wails origin.
const imageHosts = new Set([
  "raw.githubusercontent.com",
  "www.agnes-ai.com",
  "atomgit.com",
  "bailucode.com",
  "s3plus.meituan.net",
  "www.gumloop.com",
  "loomy.xunfei.cn",
  "yun.139.com",
  "gw.alicdn.com",
  "open-design.ai",
  "river.ai",
  "docs.subq.ai",
  "web.tabbit.com",
]);
// Magpie icon IDs that have no equivalent in the local brand set.
// Only these fixed filenames may resolve against this revision.
const namedImages = new Map([
  ["deveco-color", "deveco-color.svg"],
  ["factory", "factory.svg"],
  ["workbuddy-color", "workbuddy-color.svg"],
  ["zcode", "zcode.png"],
  ["zed", "zed.svg"],
]);
function imageURL(value: string) {
  const file = namedImages.get(value);
  if (file)
    return "https://raw.githubusercontent.com/yetone/magpie/80b2e789c065c686a5526a3b380f54eae0a954a1/internal/gui/assets/icons/" + file;
  if (/^data:image\/(svg\+xml|png|webp|jpeg|x-icon|gif)[;,]/i.test(value)) return value;
  if (!value.startsWith("https://")) return;
  try {
    const url = new URL(value);
    if (!url.username && !url.password && !url.port && imageHosts.has(url.hostname)) return url.href;
  } catch {
    return;
  }
}

function Artwork({ item, slug, size }: { item: Listing; slug: string; size: number }) {
  const [failed, setFailed] = useState("");
  const key = (item.icon || "").toLowerCase().replace(/-color$/, "");
  const Brand =
    brands.get(key) ?? brands.get(slug) ?? subscriptions.find((s) => s.id === key || s.id === slug)?.icon;
  if (Brand) return <Brand size={size} />;
  const src = imageURL(item.icon || "");
  if (src && src !== failed)
    return (
      <img
        src={src}
        alt=""
        width={size}
        height={size}
        className="object-contain"
        loading="lazy"
        referrerPolicy="no-referrer"
        onError={() => setFailed(src)}
      />
    );
  const Glyph = gateways.get(slug);
  if (Glyph) return <Glyph size={size} trigger="none" />;
  const initial = Array.from(item.name.trim())[0]?.toUpperCase() || "?";
  return (
    <span aria-hidden className="field-label">
      {initial}
    </span>
  );
}

export function PluginLogo({
  item,
  size = 22,
  tile = true,
  morph,
}: {
  item: Listing;
  size?: number;
  tile?: boolean;
  morph?: "card" | "dialog";
}) {
  const slug = pluginSlug(item.package);
  const icon = <Artwork item={item} size={size} slug={slug} />;
  return tile ? (
    <span
      aria-hidden
      className="picker-icon-tile plugin-tile"
      data-kind={slug}
      data-morph-icon={morph === "card" ? item.package : undefined}
      data-morph-modal-icon={morph === "dialog" ? "" : undefined}
    >
      {icon}
    </span>
  ) : (
    icon
  );
}
