import { useQuery } from "@tanstack/react-query";
import type { FC } from "react";
import { useSearchParams } from "react-router";
import { PageHeader, ReadStatus } from "@/components/page";
import { Info, KeyRound, Server, Sliders } from "kubai-icons-react/duotone";
import { Tabs, TabsList, TabsPanel, TabsTab } from "@/components/ui/tabs";
import { AboutTab } from "@/features/about";
import { api, type ServiceSettings } from "@/lib/desktop";
import { usePresentation } from "@/presentation";
import { ServiceForm, useServiceSettings } from "./settings/service-form";
import { ClientKeysTable } from "./settings/client-keys";
import { GeneralSettings } from "./settings/general";

function resolveSettingsTab(raw: string | null): "service" | "clients" | "general" | "about" {
  switch (raw) {
    case "clients":
      return "clients";
    case "general":
    case "appearance":
    case "usage":
      return "general";
    case "about":
      return "about";
    default:
      return "service";
  }
}

const AboutTabContainer: FC = () => {
  const build = useQuery({ queryKey: ["build-info"], queryFn: api.buildInfo });
  return <AboutTab build={build.data} />;
};

export const ServicePage: FC = () => {
  const { t } = usePresentation();
  const query = useQuery({ queryKey: ["service"], queryFn: api.service });
  if (query.isError && !query.data) {
    return <ReadStatus page retry={() => void query.refetch()}>{t("设置暂时读不到")}</ReadStatus>;
  }
  if (!query.data) return <ReadStatus page>{t("正在读取设置…")}</ReadStatus>;
  return <SettingsTabs key={JSON.stringify(query.data)} initial={query.data} />;
};

function SettingsTabs({ initial }: { initial: ServiceSettings }) {
  const { t } = usePresentation();
  const [searchParams, setSearchParams] = useSearchParams();
  const tab = resolveSettingsTab(searchParams.get("tab"));
  const settings = useServiceSettings(initial);
  const { form, edit } = settings;

  return (
    <Tabs
      className="settings gap-0"
      value={tab}
      onValueChange={(value) => setSearchParams(value ? { tab: String(value) } : {})}
    >
      <PageHeader>
        <TabsList aria-label={t("设置")}>
          <TabsTab value="service">
            <Server size={16} trigger="auto" />
            {t("服务")}
          </TabsTab>
          <TabsTab value="clients">
            <KeyRound size={16} trigger="auto" />
            {t("密钥")}
          </TabsTab>
          <TabsTab value="general">
            <Sliders size={16} trigger="auto" />
            {t("通用")}
          </TabsTab>
          <TabsTab value="about">
            <Info size={16} trigger="auto" />
            {t("关于")}
          </TabsTab>
        </TabsList>
      </PageHeader>
      <ServiceForm settings={settings} active={tab === "service"} />
      <TabsPanel value="clients">
        <ClientKeysTable
          entries={form.clientKeyEntries}
          onChange={(clientKeyEntries) =>
            edit({ clientKeyEntries, clientApiKeys: clientKeyEntries.map((item) => item.key) }, true)
          }
        />
      </TabsPanel>
      <TabsPanel value="general">
        <GeneralSettings />
      </TabsPanel>
      <TabsPanel value="about">
        <AboutTabContainer />
      </TabsPanel>
    </Tabs>
  );
}
