import { useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { useMutation, useQuery } from "@tanstack/react-query";
import { Shield } from "kubai-icons-react/duotone";
import { ArrowLeft } from "kubai-icons-react/line";
import { Button } from "@/components/ui/button";
import { DialogHeader, DialogTitle, DialogDescription, DialogFooter } from "@/components/ui/dialog";
import { Tooltip, TooltipTrigger, TooltipPopup } from "@/components/ui/tooltip";
import { Switch } from "@/components/ui/switch";
import { Textarea } from "@/components/ui/textarea";
import { ReadStatus } from "@/components/page";
import { usePresentation } from "@/presentation";
import { pluginAPI, useReloadPlugins, type Listing } from "@/lib/plugins";
import { PluginError, PluginLogo, useSummary } from "./common";
import { OptionsEditor } from "./options";

function PluginDetails({ item, title, children }: { item: Listing; title: string; children: ReactNode }) {
  const desc = useSummary(item);
  return (
    <>
      <DialogHeader className={desc ? "pb-2" : undefined}>
        <DialogTitle className="flex items-center gap-3">
          <PluginLogo item={item} />
          {title}
        </DialogTitle>
      </DialogHeader>
      <div className="dialog-body">
        {desc && <DialogDescription className="mb-6">{desc}</DialogDescription>}
        {children}
      </div>
    </>
  );
}
function HostList({ hosts }: { hosts: string[] }) {
  const { t } = usePresentation();
  const ref = useRef<HTMLElement>(null);
  const [overflow, setOverflow] = useState(false);
  const text = hosts.join(", ") || t("不允许联网");
  useLayoutEffect(() => {
    const el = ref.current!;
    const measure = () => setOverflow(el.scrollWidth > el.clientWidth);
    measure();
    const observer = new ResizeObserver(measure);
    observer.observe(el);
    return () => observer.disconnect();
  }, [text]);
  return (
    <Tooltip disabled={!overflow}>
      <TooltipTrigger
        render={<code ref={ref} />}
        className="block truncate"
        tabIndex={overflow ? 0 : undefined}
      >
        {text}
      </TooltipTrigger>
      <TooltipPopup>
        <div className="max-h-[min(45vh,var(--available-height)-1rem)] w-max max-w-80 overflow-auto overscroll-contain py-1 font-mono whitespace-pre-line text-wrap wrap-anywhere">
          {hosts.join("\n")}
        </div>
      </TooltipPopup>
    </Tooltip>
  );
}

function Source({ item, version, hosts }: { item: Listing; version: string; hosts?: string[] }) {
  const { t } = usePresentation();
  return (
    <dl className="plugin-source">
      <dt>{t("来源")}</dt>
      <dd>
        {item.local ? t("本地") : t("Magpie 社区")} · v{version}
      </dd>
      <dt>{t("包名")}</dt>
      <dd>
        <code>{item.package}</code>
      </dd>
      {hosts && (
        <>
          <dt>{t("访问范围")}</dt>
          <dd><HostList hosts={hosts} /></dd>
        </>
      )}
    </dl>
  );
}

function HostEditor({ hosts, change }: { hosts: string[]; change: (v: string) => void }) {
  const { t } = usePresentation();
  return (
    <label className="plugin-option field-label">
      {t("允许访问")}
      <Textarea
        rows={Math.min(4, Math.max(2, hosts.length))}
        defaultValue={hosts.join("\n")}
        className="font-mono"
        spellCheck={false}
        placeholder="api.example.com"
        onChange={(e) => change(e.target.value)}
      />
      <span className="caption soft">{t("每行一个域名，留空则不允许联网。")}</span>
    </label>
  );
}
const splitHosts = (value: string) =>
  Array.from(
    new Set(
      value
        .toLowerCase()
        .split(/[\s,]+/)
        .filter(Boolean),
    ),
  );
const inline = { suppressErrorToast: true };

export function Review({
  item,
  back,
  done,
  add = false,
  fromGateway = false,
}: {
  item: Listing;
  back: () => void;
  done: (v: Listing) => void;
  add?: boolean;
  fromGateway?: boolean;
}) {
  const { t } = usePresentation();
  const reload = useReloadPlugins();
  const [hosts, setHosts] = useState<string[]>();
  const review = useQuery({
    queryKey: ["plugin-review", item.package],
    queryFn: () => pluginAPI.ReviewPlugin(item.package),
    retry: false,
    meta: inline,
    gcTime: 0,
    refetchOnWindowFocus: false,
    refetchOnReconnect: false,
  });
  const grant = review.data;
  const install = useMutation({
    meta: inline,
    mutationFn: async () => {
      if (!grant) throw new Error(t("请重新确认安装信息"));
      await pluginAPI.InstallPlugin({
        ...grant,
        hosts: hosts ?? grant.hosts,
      });
      const found = (await reload()).find((x) => x.package === item.package && x.installed);
      if (!found) throw new Error(t("请重新读取插件状态"));
      return found;
    },
    onSuccess: done,
  });
  const unsupported =
    grant &&
    (item.kind === "middleware" && grant.kind === "provider"
      ? t("此插件没有可用的网关重写入口。")
      : grant.requiresLocalService
        ? t("此插件需要读取本机文件并连接本地服务，akproxy 暂不支持。")
        : null);
  const gateway = grant?.kind === "middleware" || grant?.kind === "dual";
  return (
    <>
      <PluginDetails item={item} title={t("安装 {name}？", { name: item.name })}>
        {review.isError ? (
          <PluginError error={review.error} retry={() => void review.refetch()} />
        ) : !grant ? (
          <ReadStatus>{t("正在核对插件信息…")}</ReadStatus>
        ) : (
          <>
            <Source
              item={item}
              version={grant.version}
              hosts={unsupported || grant.kind === "middleware" ? undefined : hosts ?? grant.hosts ?? []}
            />
            {unsupported ? (
              <p className="plugin-advice">{unsupported}</p>
            ) : (
              <>
                {!fromGateway && grant.kind !== "middleware" && !grant.hosts?.length && (
                  <details className="mt-4">
                    <summary className="field-label cursor-pointer">{t("高级配置")}</summary>
                    <HostEditor hosts={[]} change={(value) => setHosts(splitHosts(value))} />
                  </details>
                )}
                <div className="plugin-advice">
                  <Shield size={18} trigger="none" />
                  <span>
                    {grant.kind !== "middleware" && t("插件可读取你提供的登录信息和发送给该服务的请求。")}
                    {gateway && t("此插件可读取和修改经过代理的请求与回复。")}
                    {t("只安装你信任的插件。")}
                  </span>
                </div>
              </>
            )}
          </>
        )}
        {install.isError && <PluginError error={install.error} />}
      </PluginDetails>
      <DialogFooter className={add ? "sm:justify-between" : undefined}>
        <Button variant="outline" disabled={install.isPending} onClick={back}>
          {add && <ArrowLeft />}
          {add ? t("返回") : t("取消")}
        </Button>
        <Button
          loading={install.isPending}
          disabled={!grant || review.isFetching || !!unsupported}
          onClick={() => install.mutate()}
        >
          {add ? t("安装并继续") : t("安装并启用")}
        </Button>
      </DialogFooter>
    </>
  );
}

export function Configure({ item, remove, close }: { item: Listing; remove: () => void; close: () => void }) {
  const { t } = usePresentation();
  const reload = useReloadPlugins();
  const [auto, setAuto] = useState(item.auto);
  const [hosts, setHosts] = useState<string[]>();
  const [options, setOptions] = useState<string | null>(item.options);
  const save = useMutation({
    meta: inline,
    mutationFn: async () => {
      if (options === null) throw new Error(t("请填完整每一行映射，原模型不能重复"));
      if (options.trim()) {
        let value: unknown;
        try {
          value = JSON.parse(options);
        } catch {
          value = null;
        }
        if (!value || typeof value !== "object" || Array.isArray(value))
          throw new Error(t("请输入有效的 JSON 对象"));
      }
      await pluginAPI.SavePlugin(
        item.package,
        options.trim(),
        hosts ?? item.hosts,
        auto,
      );
      await reload();
    },
    onSuccess: close,
  });
  return (
    <>
      <PluginDetails item={item} title={item.name}>
        <Source
          item={item}
          version={item.version}
          hosts={item.kind === "middleware" ? undefined : hosts ?? item.hosts ?? []}
        />
        {item.error && <PluginError error={{ code: "PLUGIN_ERROR", params: { reason: item.error } }} />}
        <OptionsEditor item={item} onChange={setOptions}>
          {item.kind !== "middleware" && (
            <HostEditor hosts={item.hosts ?? []} change={(value) => setHosts(splitHosts(value))} />
          )}
        </OptionsEditor>
        {!item.local && (
          <>
            <div className="plugin-option field-label flex-row items-center justify-between">
              <span>{t("自动更新")}</span>
              <Switch
                aria-label={t("自动更新")}
                disabled={!item.enabled}
                checked={auto}
                onCheckedChange={setAuto}
              />
            </div>
            {auto && !item.auto && (
              <p className="caption soft mt-2">{t("开启后将信任此包后续发布的版本。")}</p>
            )}
          </>
        )}
        {save.isError && <PluginError error={save.error} />}
      </PluginDetails>
      <DialogFooter className="sm:justify-between">
        <Button variant="destructive" disabled={save.isPending} onClick={remove}>
          {t("卸载")}
        </Button>
        <Button loading={save.isPending} onClick={() => save.mutate()}>
          {t("保存")}
        </Button>
      </DialogFooter>
    </>
  );
}

export function ConfirmChange({
  item,
  mode,
  close,
  done,
}: {
  item: Listing;
  mode: "disable" | "remove" | "enable";
  close: () => void;
  done?: (v: Listing) => void;
}) {
  const { t } = usePresentation();
  const reload = useReloadPlugins();
  const action = useMutation({
    meta: inline,
    mutationFn: async () => {
      if (mode === "remove") await pluginAPI.RemovePlugin(item.package);
      else await pluginAPI.EnablePlugin(item.package, mode === "enable");
      return (await reload()).find((x) => x.package === item.package);
    },
    onSuccess: (fresh) => {
      if (done && fresh) done(fresh);
      else close();
    },
  });
  const label = mode === "enable" ? t("启用") : mode === "remove" ? t("卸载") : t("停用");
  return (
    <>
      <DialogHeader>
        <DialogTitle>{t("{action} {name}？", { action: label, name: item.name })}</DialogTitle>
        <DialogDescription>
          {mode === "enable"
            ? t("启用后即可继续使用此服务。")
            : item.services?.some((s) => s.account)
              ? t("已接入的账号将暂停使用，登录信息会保留。")
              : t("配置会保留，重新安装后可以继续使用。")}
        </DialogDescription>
      </DialogHeader>
      {action.isError && (
        <div className="dialog-body">
          <PluginError error={action.error} />
        </div>
      )}
      <DialogFooter>
        <Button variant="outline" disabled={action.isPending} onClick={close}>
          {t("取消")}
        </Button>
        <Button
          variant={mode === "enable" ? "default" : "destructive"}
          loading={action.isPending}
          onClick={() => action.mutate()}
        >
          {label}
        </Button>
      </DialogFooter>
    </>
  );
}
