import ClaudeColor from "@lobehub/icons/es/Claude/components/Color";
import CodexColor from "@lobehub/icons/es/Codex/components/Color";
import OpenCodeMono from "@lobehub/icons/es/OpenCode/components/Mono";
import PiMono from "@lobehub/icons/es/Pi/components/Mono";
import { Code, Copy, Cpu, Eye, EyeOff, Gauge, Plug, Terminal } from "kubai-icons-react/duotone";
import { ArrowUpRight, Check } from "kubai-icons-react/line";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { copyText, openExternalURL, isServer } from "@/lib/runtime";
import { motion } from "motion/react";
import { type FC, useEffect, useRef, useState } from "react";
import { Link, useLocation, useSearchParams } from "react-router";
import { ErrorDetailDisclosure } from "@/components/error-message";
import { PageHeader, ReadStatus } from "@/components/page";
import { maskClientKey } from "@/components/client-key-display";
import { Button, buttonVariants } from "@/components/ui/button";
import { Empty, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle } from "@/components/ui/empty";
import { ScrollArea } from "@/components/ui/scroll-area";
import { Select, SelectItem, SelectPopup, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Tabs, TabsList, TabsPanel, TabsTab } from "@/components/ui/tabs";
import { addSilentToast } from "@/components/ui/toast";
import { curlCommands, openaiEnv } from "@/lib/curl";
import { fixActionLabel, notifyAppError, runErrorFix } from "@/lib/error-toast";
import { formatAppError, resolveRawErrorDetail, type ErrorFix } from "@/lib/errors";
import { highlightCommand, highlightSnippet } from "@/lib/highlight-command";
import { sdkExample, type SdkId } from "@/lib/sdk-examples";
import { api } from "@/lib/desktop";
import { currentLocale, translate } from "@/lib/i18n";
import { playUiSound } from "@/lib/ui-sounds";
import { usePresentation } from "@/presentation";
import { homeModelsQueryOptions, homeQueryOptions } from "@/requests/home";
import { useUIMotion } from "@/lib/ui-motion";
import { shouldStartPageTransition } from "@/lib/view-transition";

type ConnectTab = "cli" | "api";

const storageKeys = {
  connectTab: "akproxy-connect-tab",
  apiExample: "akproxy-connect-api-example",
} as const;

function readStored<T extends string>(key: string, guard: (value: unknown) => value is T, fallback: T): T {
  try {
    const raw = localStorage.getItem(key);
    return guard(raw) ? raw : fallback;
  } catch {
    return fallback;
  }
}

function writeStored(key: string, value: string): void {
  try {
    localStorage.setItem(key, value);
  } catch {
    // Ignore storage write errors in restricted webviews.
  }
}

function isConnectTab(value: unknown): value is ConnectTab {
  return value === "cli" || value === "api";
}

function resolveConnectTab(raw: string | null, fallback: ConnectTab = "cli"): ConnectTab {
  return isConnectTab(raw) ? raw : fallback;
}

const cliTools = [
  { id: "claude", label: "Claude Code", icon: ClaudeColor },
  { id: "codex", label: "Codex", icon: CodexColor },
  { id: "opencode", label: "OpenCode", icon: OpenCodeMono },
  { id: "pi", label: "Pi", icon: PiMono },
] as const;

const apiExampleTabs = [
  { id: "env", label: ".env" },
  { id: "openai-python", label: "Python", lang: "python" },
  { id: "openai-node", label: "Node.js", lang: "typescript" },
  { id: "ai-sdk", label: "AI SDK", lang: "typescript" },
  { id: "xsai", label: "xsAI", lang: "typescript" },
  { id: "litellm", label: "LiteLLM", lang: "python" },
  { id: "curl", label: "cURL" },
] as const;

type ApiExampleTabId = (typeof apiExampleTabs)[number]["id"];

function isApiExampleTabId(value: unknown): value is ApiExampleTabId {
  return apiExampleTabs.some((item) => item.id === value);
}

async function copyWithFeedback(value: string, title: string): Promise<boolean> {
  try {
    await copyText(value);
    playUiSound("copy");
    addSilentToast({ title, type: "success" });
    return true;
  } catch {
    addSilentToast({ title: translate("复制失败，请重试", currentLocale()), type: "error" });
    return false;
  }
}

const CopyButton: FC<{
  value: string;
  toastTitle: string;
  ariaLabel?: string;
  disabled?: boolean;
}> = ({ value, toastTitle, ariaLabel, disabled }) => {
  const { t } = usePresentation();
  const [copied, setCopied] = useState(false);
  const timer = useRef<number | null>(null);
  useEffect(() => () => {
    if (timer.current !== null) window.clearTimeout(timer.current);
  }, []);
  const handleCopy = async () => {
    const ok = await copyWithFeedback(value, toastTitle);
    if (!ok) return;
    setCopied(true);
    if (timer.current !== null) window.clearTimeout(timer.current);
    timer.current = window.setTimeout(() => setCopied(false), 1400);
  };
  return (
    <Button
      type="button"
      variant="ghost"
      size="sm"
      className="stable-inline-btn"
      data-sound="none"
      disabled={disabled}
      aria-label={ariaLabel}
      onClick={() => void handleCopy()}
    >
      {copied ? <Check size={14} trigger="none" /> : <Copy size={14} trigger="auto" />}
      {copied ? t("已复制") : t("复制")}
    </Button>
  );
};

export const HomePage: FC = () => {
  const { t, locale } = usePresentation();
  const client = useQueryClient();
  const location = useLocation();
  const [searchParams, setSearchParams] = useSearchParams();
  const [savedTab, setSavedTab] = useState<ConnectTab>(() =>
    readStored(storageKeys.connectTab, isConnectTab, isServer ? "api" : "cli"),
  );
  const urlTab = searchParams.get("tab");
  const connectTab = resolveConnectTab(urlTab, savedTab);

  const home = useQuery(homeQueryOptions());
  const retryStart = useMutation({
    mutationFn: () => api.start(),
    onSuccess: async () => {
      await client.invalidateQueries({ queryKey: ["status"] });
      await client.invalidateQueries({ queryKey: ["home"] });
    },
  });
  const applyFix = useMutation({
    mutationFn: (fix: ErrorFix) => runErrorFix(fix, { client, locale }),
  });

  const [apiExampleTab, setApiExampleTab] = useState<ApiExampleTabId>(() =>
    readStored(storageKeys.apiExample, isApiExampleTabId, "env"),
  );
  const [copiedToolId, setCopiedToolId] = useState<string | null>(null);
  const [showAllAgents, setShowAllAgents] = useState(false);
  const [selectedKey, setSelectedKey] = useState("");
  const [revealedKey, setRevealedKey] = useState<string | null>(null);
  const toolCopyTimer = useRef<number | null>(null);

  useEffect(() => () => {
    if (toolCopyTimer.current !== null) window.clearTimeout(toolCopyTimer.current);
  }, []);

  useEffect(() => {
    if (isConnectTab(urlTab) && urlTab !== savedTab) {
      setSavedTab(urlTab);
      writeStored(storageKeys.connectTab, urlTab);
    }
  }, [urlTab, savedTab]);

  const data = home.data;
  const state = data ? !data.hasCredentials ? "empty" : data.status.running ? "running" : "stopped" : null;
  const lastState = useRef<string | null>(null);
  const enteredState = useRef<string | null>(null);
  if (state !== lastState.current) {
    enteredState.current = lastState.current === null ? null : state;
    lastState.current = state;
  }
  const animateState = enteredState.current === state;
  const { reduced, transition } = useUIMotion(0.18);
  const enter = animateState ? { opacity: 0, transform: reduced ? "translateY(0px)" : "translateY(6px)" } : false;
  const models = useQuery(homeModelsQueryOptions(
    !home.isError && data?.hasCredentials && data.status.running ? data.status.address : null,
  ));
  const available = !models.isError ? (models.data ?? []) : [];

  if (home.isError) {
    return <ReadStatus page error={home.error} retry={() => void home.refetch()} />;
  }
  if (!data) return <ReadStatus page>{t("正在读取接入信息…")}</ReadStatus>;
  if (!data.hasCredentials) {
    return (
      <motion.section className="flex flex-1 flex-col" initial={enter} animate={{ opacity: 1, transform: "translateY(0px)" }} transition={transition}>
        <Empty>
          <EmptyHeader>
            <EmptyMedia><Plug size={40} trigger="none" /></EmptyMedia>
            <EmptyTitle>{t("接入提供商")}</EmptyTitle>
          </EmptyHeader>
          <div className="empty-actions">
            <Link
              to="/subscriptions?add=1"
              viewTransition={shouldStartPageTransition(location, "/subscriptions?add=1")}
              className={buttonVariants()}
            >
              {t("添加订阅")}
            </Link>
            <Link
              to="/custom"
              viewTransition={shouldStartPageTransition(location, "/custom")}
              className={buttonVariants({ variant: "outline" })}
            >
              {t("接入 API")}
            </Link>
          </div>
        </Empty>
      </motion.section>
    );
  }

  if (!data.status.running) {
    if (data.status.errorDetail || data.status.error) {
      const statusError = data.status.errorDetail ?? data.status.error;
      const formatted = formatAppError(statusError, locale);
      const rawDetail = resolveRawErrorDetail(statusError, formatted);
      if (formatted.fix) {
        return (
          <motion.section className="flex flex-1 flex-col" initial={enter} animate={{ opacity: 1, transform: "translateY(0px)" }} transition={transition}>
            <Empty>
              <EmptyHeader>
                <EmptyMedia><Plug size={40} trigger="none" /></EmptyMedia>
                <EmptyTitle>{formatted.title}</EmptyTitle>
                {rawDetail ? (
                  <EmptyDescription>
                    <ErrorDetailDisclosure code={formatted.code} detail={rawDetail} locale={locale} align="center" />
                  </EmptyDescription>
                ) : null}
              </EmptyHeader>
              <div className="empty-actions">
                <Button loading={applyFix.isPending} onClick={() => applyFix.mutate(formatted.fix!)}>
                  {fixActionLabel(formatted.fix, locale)}
                </Button>
                <Button variant="outline" loading={retryStart.isPending} onClick={() => retryStart.mutate()}>
                  {t("重试")}
                </Button>
              </div>
            </Empty>
          </motion.section>
        );
      }
      return <ReadStatus page error={statusError} retry={() => retryStart.mutate()} />;
    }
    return (
      <motion.section className="flex flex-1 flex-col" initial={enter} animate={{ opacity: 1, transform: "translateY(0px)" }} transition={transition}>
        <Empty>
          <EmptyHeader>
            <EmptyMedia><Plug size={40} trigger="none" /></EmptyMedia>
            <EmptyTitle>{t("服务已停止")}</EmptyTitle>
          </EmptyHeader>
          <div className="empty-actions">
            <Button loading={retryStart.isPending} onClick={() => retryStart.mutate()}>{t("启动")}</Button>
          </div>
        </Empty>
      </motion.section>
    );
  }

  let address = data.status.address.replace(/\/$/, "");
  if (isServer && data.publicUrl) {
    address = data.publicUrl;
  } else if (isServer && address && data.status.allInterfaces) {
    const proxy = new URL(address);
    proxy.hostname = window.location.hostname;
    address = proxy.origin;
  }
  const baseUrl = address ? `${address}/v1` : "";
  const docsUrl = address ? `${address}/docs` : "";
  const clientKeyEntries = (data.clientKeyEntries && data.clientKeyEntries.length > 0)
    ? data.clientKeyEntries
    : (data.clientKeys ?? []).map((key) => ({ key, label: "", createdAt: "" }));
  const clientKeys = clientKeyEntries.map((item) => item.key);
  const clientKey = clientKeys.includes(selectedKey) ? selectedKey : (clientKeys[0] ?? "");
  const activeKeyEntry = clientKeyEntries.find((item) => item.key === clientKey) ?? clientKeyEntries[0];
  const showKey = clientKey !== "" && revealedKey === clientKey;
  const visibleKey = showKey && clientKey ? clientKey : "••••••••";
  const realKey = clientKey || "<API_KEY>";

  const model = available[0] ?? "<MODEL_ID>";
  const cliCommand = data.cliCommand || "akproxy";
  const installedAgentSet = !isServer && data.installedAgents ? new Set(data.installedAgents) : null;
  const installedCliTools = installedAgentSet
    ? cliTools.filter((item) => installedAgentSet.has(item.id))
    : [...cliTools];
  const missingCliTools = installedAgentSet
    ? cliTools.filter((item) => !installedAgentSet.has(item.id))
    : [];
  const displayedCliTools = showAllAgents ? [...cliTools] : installedCliTools;

  let sdkCopyPayload = "";
  let sdkCopyToast = t("已复制示例");
  let highlightedSdk = "";
  if (apiExampleTab === "env") {
    sdkCopyPayload = openaiEnv(address, realKey);
    sdkCopyToast = t("已复制环境变量");
    highlightedSdk = highlightCommand(openaiEnv(address, visibleKey));
  } else if (apiExampleTab === "curl") {
    sdkCopyPayload = curlCommands(address, realKey, model)[1].command;
    sdkCopyToast = t("已复制命令");
    highlightedSdk = highlightCommand(curlCommands(address, visibleKey, model)[1].command);
  } else {
    const tabMeta = apiExampleTabs.find((item) => item.id === apiExampleTab);
    const sdkId = apiExampleTab as SdkId;
    const lang = tabMeta && "lang" in tabMeta ? tabMeta.lang : "typescript";
    sdkCopyPayload = sdkExample(sdkId, address, realKey, model);
    highlightedSdk = highlightSnippet(sdkExample(sdkId, address, visibleKey, model), lang);
  }

  const keySelector = clientKeys.length > 1 ? (
    <Select
      value={String(clientKeys.indexOf(clientKey))}
      onValueChange={(index) => {
        if (typeof index !== "string") return;
        const key = clientKeys[Number(index)];
        if (key) {
          setRevealedKey(null);
          setSelectedKey(key);
        }
      }}
    >
      <SelectTrigger size="sm" className="w-52" aria-label={t("选择客户端密钥")}>
        <SelectValue>
          {activeKeyEntry?.label ? activeKeyEntry.label : maskClientKey(clientKey)}
        </SelectValue>
      </SelectTrigger>
      <SelectPopup>
        {clientKeyEntries.map((entry, index) => (
          <SelectItem key={entry.key} value={String(index)}>
            {entry.label ? `${entry.label} · ${maskClientKey(entry.key)}` : maskClientKey(entry.key)}
          </SelectItem>
        ))}
      </SelectPopup>
    </Select>
  ) : null;

  return (
    <motion.section
      aria-labelledby="home-title"
      className="flex flex-1 flex-col"
      initial={enter}
      animate={{ opacity: 1, transform: "translateY(0px)" }}
      transition={transition}
    >
      <h1 className="sr-only" id="home-title">{t("接入")}</h1>
      <Tabs
        className="connect-page gap-0"
        value={connectTab}
        onValueChange={(value) => {
          const next = resolveConnectTab(String(value));
          setSavedTab(next);
          writeStored(storageKeys.connectTab, next);
          setSearchParams({ tab: next }, { replace: true });
        }}
      >
        <PageHeader>
          <TabsList aria-label={t("接入方式")}>
            <TabsTab value="cli">
              <Terminal size={16} trigger="auto" />
              {t("终端")}
            </TabsTab>
            <TabsTab value="api">
              <Code size={16} trigger="auto" />
              API
            </TabsTab>
          </TabsList>
        </PageHeader>

        <TabsPanel value="cli" className="doc-flow">
          <section className="doc-section" aria-labelledby="doc-cli-title">
            <div className="doc-section-intro">
              <h2 id="doc-cli-title" className="card-title">{t("用 Coding Agent 启动")}</h2>
              <p className="caption soft">
                {t(isServer ? "仅供命令参考。请在客户端安装并配置 akproxy CLI。" : "仅对当次启动生效，不改动原有配置，并自动载入全部可用模型。")}
              </p>
            </div>

            <div className="doc-panel">
              {displayedCliTools.length === 0 ? (
                <div className="cli-empty-panel">
                  <div className="min-w-0">
                    <div className="field-label">{t("未检测到已安装的 Coding Agent")}</div>
                    <p className="caption soft mt-0.5">
                      {t("支持 {names}", { names: cliTools.map((item) => item.label).join(" · ") })}
                    </p>
                  </div>
                  <Button type="button" variant="outline" size="sm" onClick={() => setShowAllAgents(true)}>
                    {t("查看命令")}
                  </Button>
                </div>
              ) : (
                <>
                  <div
                    className={displayedCliTools.length === 1 ? "cli-panel-grid cli-panel-grid-single" : "cli-panel-grid"}
                    role="list"
                    aria-label={t("启动命令")}
                  >
                    {displayedCliTools.map((item) => {
                      const command = `${cliCommand} ${item.id}`;
                      const Icon = item.icon;
                      const copied = copiedToolId === item.id;
                      return (
                        <button
                          key={item.id}
                          type="button"
                          role="listitem"
                          data-sound="none"
                          data-copied={copied || undefined}
                          className="cli-cmd-cell focus-outline"
                          onClick={() => {
                            void copyWithFeedback(command, t("已复制命令")).then((ok) => {
                              if (!ok) return;
                              setCopiedToolId(item.id);
                              if (toolCopyTimer.current !== null) window.clearTimeout(toolCopyTimer.current);
                              toolCopyTimer.current = window.setTimeout(() => setCopiedToolId(null), 1400);
                            });
                          }}
                        >
                          <span aria-hidden className="cli-cmd-icon">
                            <Icon size={18} />
                          </span>
                          <span className="cli-cmd-body">
                            <span className="cli-cmd-cell-head">
                              <span className="field-label min-w-0 flex-1 truncate">{item.label}</span>
                              <span className="cli-cmd-copy caption soft">
                                {copied ? <Check size={14} trigger="none" className="text-success-foreground" /> : <Copy size={14} trigger="none" />}
                                <span>{copied ? t("已复制") : t("复制")}</span>
                              </span>
                            </span>
                            <span className="cli-cmd-line">
                              <span aria-hidden className="cli-prompt">$</span>
                              <code className="sh-code code-value truncate" dangerouslySetInnerHTML={{ __html: highlightCommand(command) }} />
                            </span>
                          </span>
                        </button>
                      );
                    })}
                  </div>
                  {missingCliTools.length > 0 ? (
                    <div className="cli-panel-foot">
                      <span className="caption soft min-w-0 truncate">
                        {showAllAgents
                          ? installedCliTools.length > 0
                            ? t("本机已检测到 {count} 个", { count: installedCliTools.length })
                            : t("未检测到已安装的 Coding Agent")
                          : t("同样支持 {names}", { names: missingCliTools.map((item) => item.label).join(" · ") })}
                      </span>
                      <button
                        type="button"
                        className="palette-footer-action caption shrink-0"
                        onClick={() => setShowAllAgents((prev) => !prev)}
                      >
                        {showAllAgents
                          ? installedCliTools.length > 0 ? t("仅看已安装") : t("收起")
                          : t("显示全部")}
                      </button>
                    </div>
                  ) : null}
                </>
              )}
            </div>
          </section>

          <section className="doc-section" aria-labelledby="doc-cli-model-title">
            <div className="doc-section-intro">
              <h2 id="doc-cli-model-title" className="card-title">{t("常用命令")}</h2>
              <p className="caption soft">
                {t("在终端切换默认模型，或查看各订阅账号的实时额度。")}
              </p>
            </div>
            <div className="doc-panel">
              <div className="cli-panel-grid" role="list" aria-label={t("常用命令")}>
                <button
                  type="button"
                  role="listitem"
                  data-sound="none"
                  data-copied={copiedToolId === "model" || undefined}
                  className="cli-cmd-cell focus-outline"
                  onClick={() => {
                    void copyWithFeedback(`${cliCommand} model`, t("已复制命令")).then((ok) => {
                      if (!ok) return;
                      setCopiedToolId("model");
                      if (toolCopyTimer.current !== null) window.clearTimeout(toolCopyTimer.current);
                      toolCopyTimer.current = window.setTimeout(() => setCopiedToolId(null), 1400);
                    });
                  }}
                >
                  <span aria-hidden className="cli-cmd-icon">
                    <Cpu size={17} trigger="none" />
                  </span>
                  <span className="cli-cmd-body">
                    <span className="cli-cmd-cell-head">
                      <span className="field-label min-w-0 flex-1 truncate">{t("默认模型")}</span>
                      <span className="cli-cmd-copy caption soft">
                        {copiedToolId === "model" ? <Check size={14} trigger="none" className="text-success-foreground" /> : <Copy size={14} trigger="none" />}
                        <span>{copiedToolId === "model" ? t("已复制") : t("复制")}</span>
                      </span>
                    </span>
                    <span className="cli-cmd-line">
                      <span aria-hidden className="cli-prompt">$</span>
                      <code className="sh-code code-value truncate" dangerouslySetInnerHTML={{ __html: highlightCommand(`${cliCommand} model`) }} />
                    </span>
                  </span>
                </button>
                <button
                  type="button"
                  role="listitem"
                  data-sound="none"
                  data-copied={copiedToolId === "usage" || undefined}
                  className="cli-cmd-cell focus-outline"
                  onClick={() => {
                    void copyWithFeedback(`${cliCommand} usage`, t("已复制命令")).then((ok) => {
                      if (!ok) return;
                      setCopiedToolId("usage");
                      if (toolCopyTimer.current !== null) window.clearTimeout(toolCopyTimer.current);
                      toolCopyTimer.current = window.setTimeout(() => setCopiedToolId(null), 1400);
                    });
                  }}
                >
                  <span aria-hidden className="cli-cmd-icon">
                    <Gauge size={17} trigger="none" />
                  </span>
                  <span className="cli-cmd-body">
                    <span className="cli-cmd-cell-head">
                      <span className="field-label min-w-0 flex-1 truncate">{t("查看用量")}</span>
                      <span className="cli-cmd-copy caption soft">
                        {copiedToolId === "usage" ? <Check size={14} trigger="none" className="text-success-foreground" /> : <Copy size={14} trigger="none" />}
                        <span>{copiedToolId === "usage" ? t("已复制") : t("复制")}</span>
                      </span>
                    </span>
                    <span className="cli-cmd-line">
                      <span aria-hidden className="cli-prompt">$</span>
                      <code className="sh-code code-value truncate" dangerouslySetInnerHTML={{ __html: highlightCommand(`${cliCommand} usage`) }} />
                    </span>
                  </span>
                </button>
              </div>
            </div>
          </section>
        </TabsPanel>

        <TabsPanel value="api" className="doc-flow">
          <section className="doc-section" aria-labelledby="doc-conn-title">
            <div className="doc-section-head">
              <div className="doc-section-intro">
                <h2 id="doc-conn-title" className="card-title">{t("连接信息")}</h2>
                <p className="caption soft">
                  {t("同时兼容 OpenAI 与 Anthropic 两种接口格式。")}
                </p>
              </div>
              {keySelector}
            </div>
            <div className="doc-panel">
              <div className="doc-kv-list">
                <div className="doc-kv-row">
                  <span className="doc-kv-key field-label">Base URL</span>
                  <span className="code-value min-w-0 flex-1 truncate">{baseUrl || t("还没有地址")}</span>
                  <div className="doc-kv-actions">
                    <CopyButton value={baseUrl} toastTitle={t("已复制地址")} disabled={!baseUrl} />
                  </div>
                </div>
                <div className="doc-kv-row">
                  <span className="doc-kv-key field-label">API Key</span>
                  <span className="code-value min-w-0 flex-1 wrap-anywhere">{visibleKey}</span>
                  <div className="doc-kv-actions">
                    <Button
                      type="button"
                      variant="ghost"
                      size="sm"
                      className="stable-inline-btn"
                      aria-pressed={showKey}
                      aria-label={showKey ? t("隐藏密钥") : t("显示密钥")}
                      disabled={!clientKey}
                      onClick={() => setRevealedKey(showKey ? null : clientKey)}
                    >
                      {showKey ? <EyeOff size={14} trigger="auto" /> : <Eye size={14} trigger="auto" />}
                      {showKey ? t("隐藏") : t("显示")}
                    </Button>
                    <CopyButton value={clientKey} toastTitle={t("已复制 API key")} disabled={!clientKey} />
                  </div>
                </div>
              </div>
            </div>
          </section>

          <section className="doc-section" aria-labelledby="doc-sdk-title">
            <div className="doc-section-head">
              <h2 id="doc-sdk-title" className="card-title">{t("代码示例")}</h2>
              <Button
                type="button"
                variant="ghost"
                size="sm"
                disabled={!docsUrl}
                onClick={() => {
                  if (!docsUrl) return;
                  void openExternalURL(docsUrl).catch((error: unknown) =>
                    notifyAppError(error, { client, locale }),
                  );
                }}
              >
                {t("API 文档")}
                <ArrowUpRight size={14} trigger="auto" />
              </Button>
            </div>
            <div className="doc-panel">
              <Tabs
                className="gap-0"
                value={apiExampleTab}
                onValueChange={(value) => {
                  if (isApiExampleTabId(value)) {
                    setApiExampleTab(value);
                    writeStored(storageKeys.apiExample, value);
                  }
                }}
              >
                <div className="doc-bar">
                  <TabsList size="sm" aria-label={t("示例语言")}>
                    {apiExampleTabs.map((item) => (
                      <TabsTab key={item.id} value={item.id}>{item.label}</TabsTab>
                    ))}
                  </TabsList>
                  <CopyButton value={sdkCopyPayload} toastTitle={sdkCopyToast} disabled={!address || !clientKey} />
                </div>
                <TabsPanel value={apiExampleTab} className="doc-code-body">
                  <ScrollArea className="w-full" scrollFade clampContentMinWidth={false} overscrollContain>
                    <pre className="sh-code code-block"><code dangerouslySetInnerHTML={{ __html: highlightedSdk }} /></pre>
                  </ScrollArea>
                </TabsPanel>
              </Tabs>
            </div>
          </section>
        </TabsPanel>
      </Tabs>
    </motion.section>
  );
};
