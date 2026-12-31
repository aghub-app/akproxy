import { CircleAlert } from "kubai-icons-react/duotone";
import { ErrorMessage } from "@/components/error-message";
import { Button } from "@/components/ui/button";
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

export function PluginError({ error, retry }: { error: unknown; retry?: () => void }) {
  const { t, locale } = usePresentation();
  return (
    <div role="alert" className="flex items-start gap-2 not-first:mt-4">
      <CircleAlert size={18} trigger="none" className="mt-px shrink-0 text-destructive-foreground" />
      <ErrorMessage
        error={error}
        locale={locale}
        className="min-w-0 flex-1"
        titleClassName="text-destructive-foreground"
      />
      {retry && <Button variant="outline" size="sm" onClick={retry}>{t("重试")}</Button>}
    </div>
  );
}
