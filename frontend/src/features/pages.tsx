import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Clipboard } from "@wailsio/runtime";
import { AnimatePresence } from "motion/react";
import { type FC, type FormEvent, useEffect, useRef, useState } from "react";
import { ClientKeyDisplay } from "@/components/client-key-display";
import { AnimatedField } from "@/components/animated-field";
import { useSearchParams } from "react-router";
import { PageHeader, ReadStatus } from "@/components/page";
import { MoreHorizontal, SquarePen, Trash } from "kubai-icons-react/duotone";
import { Plus } from "kubai-icons-react/line";
import { Button, buttonVariants } from "@/components/ui/button";
import { Menu, MenuItem, MenuPopup, MenuTrigger } from "@/components/ui/menu";
import { Popover, PopoverPopup, PopoverTrigger } from "@/components/ui/popover";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { Field, FieldDescription, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import {
  Select,
  SelectItem,
  SelectPopup,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Switch } from "@/components/ui/switch";
import { Tabs, TabsList, TabsPanel, TabsTab } from "@/components/ui/tabs";
import { addSilentToast, toastManager } from "@/components/ui/toast";
import { AboutTab } from "@/features/about";
import { api, errorText, type AppPrefs, type ClientKeyEntry, type ServiceSettings } from "@/lib/desktop";
import { notifyAppError } from "@/lib/error-toast";
import { setUiSoundsEnabled } from "@/lib/ui-sounds";
import { usePresentation } from "@/presentation";

const strategies = [
  { value: "round-robin", label: "轮询" },
  { value: "weighted-round-robin", label: "加权轮询" },
  { value: "fill-first", label: "填满优先" },
];

const listenLabels: Record<string, string> = {
  local: "只本机",
  all: "所有网络接口",
  custom: "自定义地址",
};

const strategyLabels = Object.fromEntries(strategies.map((item) => [item.value, item.label]));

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

const GeneralSettings: FC = () => {
  const { t } = usePresentation();
  const client = useQueryClient();
  const status = useQuery({ queryKey: ["update-prefs"], queryFn: api.updatePrefStatus });
  const save = useMutation({
    mutationFn: (prefs: AppPrefs) => api.saveUpdatePrefs(prefs),
    onSuccess: (next) => {
      client.setQueryData(["update-prefs"], next);
      void client.invalidateQueries({ queryKey: ["account-usage"] });
    },
  });
  if (status.isError && !status.data) {
    return <ReadStatus retry={() => void status.refetch()}>{t("设置暂时读不到")}</ReadStatus>;
  }
  if (!status.data) return <ReadStatus>{t("正在读取设置…")}</ReadStatus>;
  const prefs = status.data.prefs;
  return (
    <div className="flex flex-col gap-5">
      <div className="settings-section">
        <Field className="setting-row">
          <div className="setting-row-copy">
            <FieldLabel>{t("界面语言")}</FieldLabel>
          </div>
          <div className="setting-row-control">
            <Select disabled={save.isPending} value={prefs.language} onValueChange={(language) => {
              if (language === "system" || language === "zh-CN" || language === "en") save.mutate({ ...prefs, language });
            }}>
              <SelectTrigger className="setting-control-select"><SelectValue>{(value) => value === "zh-CN" ? t("简体中文") : value === "en" ? "English" : t("跟随系统")}</SelectValue></SelectTrigger>
              <SelectPopup>
                <SelectItem value="system">{t("跟随系统")}</SelectItem>
                <SelectItem value="zh-CN">{t("简体中文")}</SelectItem>
                <SelectItem value="en">English</SelectItem>
              </SelectPopup>
            </Select>
          </div>
        </Field>
        <Field className="setting-row">
          <div className="setting-row-copy">
            <FieldLabel>{t("明暗模式")}</FieldLabel>
          </div>
          <div className="setting-row-control">
            <Select disabled={save.isPending} value={prefs.theme} onValueChange={(theme) => {
              if (theme === "system" || theme === "light" || theme === "dark") save.mutate({ ...prefs, theme });
            }}>
              <SelectTrigger className="setting-control-select"><SelectValue>{(value) => value === "light" ? t("浅色") : value === "dark" ? t("深色") : t("跟随系统")}</SelectValue></SelectTrigger>
              <SelectPopup>
                <SelectItem value="system">{t("跟随系统")}</SelectItem>
                <SelectItem value="light">{t("浅色")}</SelectItem>
                <SelectItem value="dark">{t("深色")}</SelectItem>
              </SelectPopup>
            </Select>
          </div>
        </Field>
        <Field className="setting-row">
          <div className="setting-row-copy">
            <FieldLabel>{t("直播模式")}</FieldLabel>
            <FieldDescription>{t("隐藏邮箱与密钥尾号。")}</FieldDescription>
          </div>
          <div className="setting-row-control">
            <Switch
              disabled={save.isPending}
              checked={prefs.livestream}
              onCheckedChange={(checked) => save.mutate({ ...prefs, livestream: checked })}
            />
          </div>
        </Field>
        <Field className="setting-row">
          <div className="setting-row-copy">
            <FieldLabel>{t("界面音效")}</FieldLabel>
          </div>
          <div className="setting-row-control">
            <Switch
              disabled={save.isPending}
              checked={prefs.soundEnabled}
              onCheckedChange={(checked) => {
                setUiSoundsEnabled(checked);
                save.mutate({ ...prefs, soundEnabled: checked });
              }}
            />
          </div>
        </Field>
      </div>
      <div className="settings-section">
        <Field className="setting-row">
          <div className="setting-row-copy">
            <FieldLabel>{t("额度显示")}</FieldLabel>
          </div>
          <div className="setting-row-control">
            <Switch
              disabled={save.isPending}
              checked={prefs.usageEnabled}
              onCheckedChange={(checked) => save.mutate({ ...prefs, usageEnabled: checked })}
            />
          </div>
        </Field>
        <fieldset disabled={!prefs.usageEnabled} className="settings-group disabled:opacity-50">
          <Field className="setting-row">
            <div className="setting-row-copy">
              <FieldLabel>{t("百分比显示")}</FieldLabel>
            </div>
            <div className="setting-row-control">
              <Select disabled={!prefs.usageEnabled || save.isPending} value={prefs.usagePercentMode} onValueChange={(value) => {
                if (value === "left" || value === "used") save.mutate({ ...prefs, usagePercentMode: value });
              }}>
                <SelectTrigger className="setting-control-select"><SelectValue>{(value) => value === "used" ? t("已用") : t("剩余")}</SelectValue></SelectTrigger>
                <SelectPopup>
                  <SelectItem value="left">{t("剩余")}</SelectItem>
                  <SelectItem value="used">{t("已用")}</SelectItem>
                </SelectPopup>
              </Select>
            </div>
          </Field>
          <Field className="setting-row">
            <div className="setting-row-copy">
              <FieldLabel>{t("重置时间")}</FieldLabel>
            </div>
            <div className="setting-row-control">
              <Select disabled={!prefs.usageEnabled || save.isPending} value={prefs.usageResetMode} onValueChange={(value) => {
                if (value === "countdown" || value === "exact") save.mutate({ ...prefs, usageResetMode: value });
              }}>
                <SelectTrigger className="setting-control-select"><SelectValue>{(value) => value === "exact" ? t("具体时间") : t("倒计时")}</SelectValue></SelectTrigger>
                <SelectPopup>
                  <SelectItem value="countdown">{t("倒计时")}</SelectItem>
                  <SelectItem value="exact">{t("具体时间")}</SelectItem>
                </SelectPopup>
              </Select>
            </div>
          </Field>
        </fieldset>
      </div>
    </div>
  );
};

function canPersistService(next: ServiceSettings) {
  if (next.port < 1 || next.port > 65535) {
    return false;
  }
  if (next.listenMode === "custom" && next.customHost.trim() === "") {
    return false;
  }
  return next.clientApiKeys.some((key) => key.trim() !== "");
}

export const ServicePage: FC = () => {
  const { t } = usePresentation();
  const query = useQuery({ queryKey: ["service"], queryFn: api.service });
  if (query.isError && !query.data) {
    return <ReadStatus page retry={() => void query.refetch()}>{t("设置暂时读不到")}</ReadStatus>;
  }
  if (!query.data) return <ReadStatus page>{t("正在读取设置…")}</ReadStatus>;
  return <ServiceForm key={JSON.stringify(query.data)} initial={query.data} />;
};

function createClientKey(): string {
  const bytes = new Uint8Array(24);
  crypto.getRandomValues(bytes);
  return `sk-${[...bytes].map((byte) => byte.toString(16).padStart(2, "0")).join("")}`;
}

function formatKeyCreatedAt(iso: string, locale: string): string {
  if (!iso) return "";
  const date = new Date(iso);
  if (Number.isNaN(date.getTime())) return "";
  return new Intl.DateTimeFormat(locale, {
    year: "numeric",
    month: "2-digit",
    day: "2-digit",
    hour: "2-digit",
    minute: "2-digit",
  }).format(date);
}

const ClientKeysTable: FC<{
  entries: ClientKeyEntry[];
  onChange: (entries: ClientKeyEntry[]) => void;
}> = ({ entries, onChange }) => {
  const { t, locale } = usePresentation();
  const [visible, setVisible] = useState<Record<string, boolean>>({});
  const [flashed, setFlashed] = useState<string | null>(null);
  const [createOpen, setCreateOpen] = useState(false);
  const [newLabel, setNewLabel] = useState("");
  const [editingKey, setEditingKey] = useState<string | null>(null);
  const [editingLabel, setEditingLabel] = useState("");
  const rows = entries
    .map((entry) => ({ ...entry, key: entry.key.trim(), label: entry.label.trim() }))
    .filter((entry) => entry.key !== "");

  function handleCreate(event: FormEvent) {
    event.preventDefault();
    let key = createClientKey();
    while (rows.some((item) => item.key === key)) {
      key = createClientKey();
    }
    onChange([...rows, { key, label: newLabel.trim(), createdAt: new Date().toISOString() }]);
    setNewLabel("");
    setCreateOpen(false);
    setFlashed(key);
    toastManager.add({ title: t("创建成功"), type: "success" });
  }

  function startRename(entry: ClientKeyEntry) {
    setEditingKey(entry.key);
    setEditingLabel(entry.label);
  }

  function commitRename(key: string) {
    if (editingKey !== key) return;
    const trimmed = editingLabel.trim();
    const current = rows.find((item) => item.key === key)?.label ?? "";
    setEditingKey(null);
    if (trimmed === current) return;
    onChange(rows.map((item) => (item.key === key ? { ...item, label: trimmed } : item)));
    toastManager.add({ title: t("已保存"), type: "success" });
  }

  return (
    <div className="w-full">
      <Table variant="plain">
        <TableHeader>
          <TableRow>
            <TableHead>{t("名称")}</TableHead>
            <TableHead>API Key</TableHead>
            <TableHead>{t("创建时间")}</TableHead>
            <TableHead className="text-right">
              <Popover
                open={createOpen}
                onOpenChange={(open) => {
                  setCreateOpen(open);
                  if (open) setNewLabel("");
                }}
              >
                <PopoverTrigger render={<Button type="button" size="sm" />}>
                  <Plus size={15} trigger="auto" />
                  {t("新建 API key")}
                </PopoverTrigger>
                <PopoverPopup align="end" sideOffset={6} className="w-72">
                  <form className="flex items-center gap-2" onSubmit={handleCreate}>
                    <Input
                      autoFocus
                      size="sm"
                      className="min-w-0 flex-1"
                      maxLength={80}
                      aria-label={t("名称")}
                      placeholder={t("输入密钥名称（可选）")}
                      value={newLabel}
                      onChange={(event) => setNewLabel(event.target.value)}
                    />
                    <Button type="submit" size="sm">{t("创建")}</Button>
                  </form>
                </PopoverPopup>
              </Popover>
            </TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {rows.length === 0 ? (
            <TableRow>
              <TableCell className="text-muted-foreground" colSpan={4}>
                {t("还没有客户端密钥。至少保留一把，否则不能启动。")}
              </TableCell>
            </TableRow>
          ) : (
            rows.map((entry) => {
              const created = formatKeyCreatedAt(entry.createdAt, locale);
              const isEditing = editingKey === entry.key;
              return (
                <TableRow
                  key={entry.key}
                  className={entry.key === flashed ? "animate-[client-key-flash_900ms_ease-out]" : undefined}
                  onAnimationEnd={() => {
                    if (entry.key === flashed) {
                      setFlashed(null);
                    }
                  }}
                >
                  <TableCell className="max-w-44">
                    {isEditing ? (
                      <Input
                        autoFocus
                        size="sm"
                        className="w-40"
                        maxLength={80}
                        aria-label={t("名称")}
                        placeholder={t("未命名密钥")}
                        value={editingLabel}
                        onChange={(event) => setEditingLabel(event.target.value)}
                        onBlur={() => commitRename(entry.key)}
                        onKeyDown={(event) => {
                          if (event.key === "Enter") {
                            event.preventDefault();
                            commitRename(entry.key);
                          } else if (event.key === "Escape") {
                            event.preventDefault();
                            setEditingKey(null);
                          }
                        }}
                      />
                    ) : (
                      <span
                        className={entry.label ? "field-label block truncate" : "soft block truncate"}
                        title={entry.label || undefined}
                        onDoubleClick={() => startRename(entry)}
                      >
                        {entry.label || t("未命名密钥")}
                      </span>
                    )}
                  </TableCell>
                  <TableCell className="max-w-60 font-mono">
                    <ClientKeyDisplay
                      value={entry.key}
                      visible={!!visible[entry.key]}
                      onToggle={() => setVisible((current) => ({ ...current, [entry.key]: !current[entry.key] }))}
                    />
                  </TableCell>
                  <TableCell className="caption soft tabular-nums">
                    {created || "—"}
                  </TableCell>
                  <TableCell className="text-right">
                    <div className="inline-flex items-center justify-end gap-1">
                      <Button
                        type="button"
                        size="sm"
                        variant="ghost"
                        data-sound="none"
                        onClick={() => {
                          void Clipboard.SetText(entry.key).then(
                            () => addSilentToast({ title: t("已复制 API key"), type: "success" }),
                            (error: unknown) => addSilentToast({ title: errorText(error), type: "error" }),
                          );
                        }}
                      >
                        {t("复制")}
                      </Button>
                      <Menu>
                        <MenuTrigger aria-label={t("更多")} className={buttonVariants({ variant: "ghost", size: "icon-sm" })}>
                          <MoreHorizontal size={16} trigger="auto" />
                        </MenuTrigger>
                        <MenuPopup align="end">
                          <MenuItem onClick={() => startRename(entry)}>
                            <SquarePen size={15} trigger="auto" />{t("重命名")}
                          </MenuItem>
                          <MenuItem variant="destructive" onClick={() => onChange(rows.filter((item) => item.key !== entry.key))}>
                            <Trash size={15} trigger="auto" />{t("删除")}
                          </MenuItem>
                        </MenuPopup>
                      </Menu>
                    </div>
                  </TableCell>
                </TableRow>
              );
            })
          )}
        </TableBody>
      </Table>
    </div>
  );
};

const ServiceForm: FC<{ initial: ServiceSettings }> = ({ initial }) => {
  const { t } = usePresentation();
  const client = useQueryClient();
  const [form, setForm] = useState(initial);
  const latest = useRef(initial);
  const seq = useRef(0);
  const timer = useRef<number | null>(null);
  const writes = useRef(Promise.resolve());
  const [searchParams, setSearchParams] = useSearchParams();
  const tab = resolveSettingsTab(searchParams.get("tab"));

  function write(snapshot: ServiceSettings) {
    if (!canPersistService(snapshot)) {
      return;
    }
    const id = ++seq.current;
    writes.current = writes.current
      .then(() => api.saveService(snapshot))
      .then(async () => {
        if (id === seq.current) {
          await client.invalidateQueries({ queryKey: ["status"] });
          await client.invalidateQueries({ queryKey: ["home"] });
        }
      })
      .catch((error: unknown) => notifyAppError(error, { client }));
  }

  useEffect(() => () => {
    if (timer.current !== null) {
      window.clearTimeout(timer.current);
      timer.current = null;
      write(latest.current);
    }
  }, []);
  function persist(next: ServiceSettings, immediate: boolean) {
    latest.current = next;
    if (timer.current !== null) {
      window.clearTimeout(timer.current);
      timer.current = null;
    }
    const run = () => {
      timer.current = null;
      write(latest.current);
    };
    if (immediate) {
      run();
      return;
    }
    timer.current = window.setTimeout(run, 300);
  }

  function edit(patch: Partial<ServiceSettings>, immediate = false) {
    const next = { ...latest.current, ...patch };
    if (patch.clientApiKeys && !next.clientApiKeys.some((key) => key.trim() !== "")) {
      toastManager.add({ title: t("至少保留一把客户端密钥"), type: "error" });
      return;
    }
    latest.current = next;
    setForm(next);
    persist(next, immediate);
  }
  return (
    <Tabs
      className="settings gap-0"
      value={tab}
      onValueChange={(value) => setSearchParams(value ? { tab: String(value) } : {})}
    >
      <PageHeader>
        <TabsList aria-label={t("设置")}>
          <TabsTab value="service">{t("服务")}</TabsTab>
          <TabsTab value="clients">{t("密钥")}</TabsTab>
          <TabsTab value="general">{t("通用")}</TabsTab>
          <TabsTab value="about">{t("关于")}</TabsTab>
        </TabsList>
      </PageHeader>
      <TabsPanel value="service" className="flex flex-col gap-5">
        <div className="settings-section">
          <Field className="setting-row-column">
            <div className="setting-row-main">
              <div className="setting-row-copy">
                <FieldLabel>{t("监听范围")}</FieldLabel>
                {form.listenMode === "all" ? (
                  <FieldDescription>
                    {t("同一网络上的其他设备也能连接。")}
                  </FieldDescription>
                ) : null}
              </div>
              <div className="setting-row-control">
                <Select
                  value={form.listenMode}
                  onValueChange={(value) => {
                    if (value === "local" || value === "all" || value === "custom") {
                      edit({ listenMode: value }, true);
                    }
                  }}
                >
                  <SelectTrigger className="setting-control-select">
                    <SelectValue>
                      {(value) => (typeof value === "string" ? t(listenLabels[value]) : null)}
                    </SelectValue>
                  </SelectTrigger>
                  <SelectPopup>
                    <SelectItem value="local">{t("只本机")}</SelectItem>
                    <SelectItem value="all">{t("所有网络接口")}</SelectItem>
                    <SelectItem value="custom">{t("自定义地址")}</SelectItem>
                  </SelectPopup>
                </Select>
              </div>
            </div>
            <AnimatePresence initial={false}>
              {form.listenMode === "custom" ? (
                <AnimatedField key="custom-host">
                  {(present) => <Input
                    value={form.customHost}
                    placeholder="192.168.1.8"
                    disabled={!present}
                    onChange={(event) => edit({ customHost: event.target.value })}
                  />}
                </AnimatedField>
              ) : null}
            </AnimatePresence>
          </Field>
          <Field className="setting-row">
            <div className="setting-row-copy">
              <FieldLabel>{t("端口")}</FieldLabel>
            </div>
            <div className="setting-row-control">
              <Input
                type="number"
                className="setting-control-port"
                min={1}
                max={65535}
                step={1}
                value={form.port || ""}
                onChange={(event) => {
                  const raw = event.target.value;
                  edit({ port: raw === "" ? 0 : Number(raw) });
                }}
              />
            </div>
          </Field>
        </div>
        <div className="settings-section">
          <Field className="setting-row">
            <div className="setting-row-copy">
              <FieldLabel>{t("出站代理")}</FieldLabel>
            </div>
            <div className="setting-row-control">
              <Input
                className="setting-control-url"
                value={form.proxyUrl}
                placeholder="http://127.0.0.1:7890"
                onChange={(event) => edit({ proxyUrl: event.target.value })}
              />
            </div>
          </Field>
          <Field className="setting-row">
            <div className="setting-row-copy">
              <FieldLabel>{t("路由")}</FieldLabel>
            </div>
            <div className="setting-row-control">
              <Select
                value={form.routingStrategy}
                onValueChange={(value) => {
                  if (typeof value === "string") {
                    edit({ routingStrategy: value }, true);
                  }
                }}
              >
                <SelectTrigger className="setting-control-select">
                  <SelectValue>
                    {(value) => (typeof value === "string" ? t(strategyLabels[value]) : null)}
                  </SelectValue>
                </SelectTrigger>
                <SelectPopup>
                  {strategies.map((item) => (
                    <SelectItem key={item.value} value={item.value}>
                      {t(item.label)}
                    </SelectItem>
                  ))}
                </SelectPopup>
              </Select>
            </div>
          </Field>
          <Field className="setting-row">
            <div className="setting-row-copy">
              <FieldLabel>{t("调试日志")}</FieldLabel>
            </div>
            <div className="setting-row-control">
              <Switch checked={form.debug} onCheckedChange={(checked) => edit({ debug: checked }, true)} />
            </div>
          </Field>
        </div>
      </TabsPanel>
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
};
