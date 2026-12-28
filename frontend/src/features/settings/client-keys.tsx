import { Clipboard } from "@wailsio/runtime";
import { type FC, type FormEvent, useRef, useState } from "react";
import { ClientKeyDisplay } from "@/components/client-key-display";
import { MoreHorizontal, SquarePen, Trash } from "kubai-icons-react/duotone";
import { Plus } from "kubai-icons-react/line";
import { Button, buttonVariants } from "@/components/ui/button";
import { Menu, MenuItem, MenuPopup, MenuTrigger } from "@/components/ui/menu";
import { Popover, PopoverPopup, PopoverTrigger } from "@/components/ui/popover";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { Field, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { addSilentToast, toastManager } from "@/components/ui/toast";
import { errorText, type ClientKeyEntry } from "@/lib/desktop";
import { playUiSound } from "@/lib/ui-sounds";
import { usePresentation } from "@/presentation";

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

export const ClientKeysTable: FC<{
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
  const rowsRef = useRef(rows);
  rowsRef.current = rows;

  function handleDelete(entry: ClientKeyEntry, index: number) {
    if (rows.length <= 1) return;
    onChange(rows.filter((item) => item.key !== entry.key));
    const toastId = toastManager.add({
      title: t("已删除密钥"),
      description: entry.label || undefined,
      timeout: 5000,
      actionProps: {
        children: t("撤销"),
        onClick: () => {
          playUiSound("undo");
          const current = rowsRef.current;
          if (current.some((item) => item.key === entry.key)) {
            toastManager.close(toastId);
            return;
          }
          const restored = [...current];
          restored.splice(Math.min(index, restored.length), 0, entry);
          onChange(restored);
          toastManager.close(toastId);
        },
      },
    });
  }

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
      <Table variant="plain" className="client-keys-table">
        <colgroup>
          <col className="w-[24%]" />
          <col className="w-[38%]" />
          <col className="w-[20%]" />
          <col className="w-[18%]" />
        </colgroup>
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
                <PopoverPopup align="end" sideOffset={8} flush className="w-96">
                  <form onSubmit={handleCreate}>
                    <div className="flex flex-col gap-4 p-5">
                      <div className="card-title">{t("新建 API key")}</div>
                      <Field>
                        <FieldLabel>{t("名称")}</FieldLabel>
                        <Input
                          autoFocus
                          maxLength={80}
                          placeholder={t("例如 Claude Code、个人脚本（可选）")}
                          value={newLabel}
                          onChange={(event) => setNewLabel(event.target.value)}
                        />
                      </Field>
                    </div>
                    <div className="popover-actions">
                      <Button type="button" variant="outline" onClick={() => setCreateOpen(false)}>
                        {t("取消")}
                      </Button>
                      <Button type="submit">{t("创建")}</Button>
                    </div>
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
            rows.map((entry, index) => {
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
                            () => {
                              playUiSound("copy");
                              addSilentToast({ title: t("已复制 API key"), type: "success" });
                            },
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
                          <MenuItem
                            variant="destructive"
                            data-sound="delete"
                            disabled={rows.length <= 1}
                            onClick={() => handleDelete(entry, index)}
                          >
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
