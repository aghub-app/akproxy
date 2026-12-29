import { Search, XIcon } from "kubai-icons-react/line";
import { usePresentation } from "@/presentation";
import type { Listing } from "@/lib/plugins";
import "./plugins.css";
export { PluginLogo, pluginSlug } from "./plugin-logo";

export function SearchBox({
  value,
  onChange,
  placeholder,
  focus = false,
}: {
  value: string;
  onChange: (q: string) => void;
  placeholder: string;
  focus?: boolean;
}) {
  const { t } = usePresentation();
  return (
    <div className="plugin-find field-control">
      <Search size={16} trigger="none" />
      <input
        type="search"
        autoFocus={focus}
        value={value}
        placeholder={placeholder}
        aria-label={placeholder}
        onChange={(e) => onChange(e.target.value)}
      />
      {value && (
        <button type="button" aria-label={t("清空")} onClick={() => onChange("")}>
          <XIcon size={14} />
        </button>
      )}
    </div>
  );
}

export function useSummary(item: Listing) {
  const { locale } = usePresentation();
  return locale === "en" ? item.descriptionEN || item.description : item.description || item.descriptionEN;
}
