import { ArrowLeft, ArrowUpRight, Check } from "kubai-icons-react/line";
import { useState, type FormEvent } from "react";
import { useDirectory } from "@/app/directory";
import { Button } from "@/components/ui/button";
import { Dialog, DialogDescription, DialogFooter, DialogHeader, DialogPopup, DialogTitle } from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { addSilentToast } from "@/components/ui/toast";
import { api, errorText } from "@/lib/desktop";
import { maskAccountLabel } from "@/lib/livestream";
import { subscriptions } from "@/lib/providers";
import { copyText, openExternalURL } from "@/lib/runtime";
import { playUiSound } from "@/lib/ui-sounds";
import { usePresentation } from "@/presentation";
import type { LoginSession } from "./use-login-session";
import type { CallbackLogin } from "./use-remote-login";

export function CallbackDialog({ login, session }: { login: CallbackLogin; session: LoginSession }) {
  const { t, locale } = usePresentation();
  const { accounts, prefs } = useDirectory();
  const [opened, setOpened] = useState(false);
  const [address, setAddress] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const { loginId, serviceId, reauthorize, failure } = login;
  const service = subscriptions.find((entry) => entry.id === serviceId)!;
  const label = accounts.data?.[serviceId]?.find((entry) => entry.id === loginId)?.label;
  const disabled = !!failure || busy;

  async function submit(event: FormEvent) {
    event.preventDefault();
    if (disabled || !address.trim()) return;
    setBusy(true);
    setError("");
    try {
      const code = await api.submitRemoteCallback(login.id, address.trim());
      if (code) {
        setError(errorText({ code }, locale));
        setBusy(false);
      }
    } catch (err) {
      setError(errorText(err, locale));
      setBusy(false);
    }
  }

  async function copyLink() {
    try {
      await copyText(login.url);
      playUiSound("copy");
      addSilentToast({ title: t("已复制授权链接"), type: "success" });
    } catch {
      addSilentToast({ title: t("复制失败"), type: "error" });
    }
  }

  return (
    <Dialog open onOpenChange={(open) => { if (!open) session.closeDeviceDialog(); }}>
      <DialogPopup className="max-w-md" closeProps={{ "aria-label": t("关闭") }}>
        <form onSubmit={submit} className="overflow-y-auto">
          <DialogHeader>
            <DialogTitle className="flex items-center gap-2">
              <service.icon size={24} />
              {t(reauthorize ? "重新授权 {name} 账号" : "添加 {name} 账号", { name: service.name })}
            </DialogTitle>
            <DialogDescription>
              {reauthorize
                ? t("请使用原账号 {label} 打开授权页完成登录，再把跳转后的地址粘回这里。", { label: maskAccountLabel(label ?? "", prefs.data?.prefs.livestream ?? true) })
                : t("在浏览器打开授权页完成登录后，把跳转后的完整地址粘回这里即可。")}
            </DialogDescription>
          </DialogHeader>
          <div className="dialog-body flex flex-col gap-5">
            {failure && (
              <div role="alert" className="flex items-center justify-between gap-2 rounded-lg bg-muted p-3 text-sm">
                {failure}
                <Button type="button" variant="outline" size="sm" loading={session.signingIn}
                  onClick={() => void session.runLogin(loginId, serviceId, reauthorize)}>
                  {t("重新生成")}
                </Button>
              </div>
            )}
            <div className="flex flex-col gap-2">
              <div className="field-label flex items-center gap-2">
                {opened && !failure
                  ? <span className="grid size-5 place-items-center rounded-full bg-success text-success-foreground"><Check size={14} trigger="none" /></span>
                  : <span className="caption grid size-5 place-items-center rounded-full bg-muted">1</span>}
                {t("打开授权页并登录")}
              </div>
              <div className="flex gap-2">
                <Button type="button" variant="outline" disabled={disabled}
                  onClick={() => { void openExternalURL(login.url); setOpened(true); }}>
                  {t("打开授权页")} <ArrowUpRight size={15} trigger="auto" />
                </Button>
                <Button type="button" variant="ghost" disabled={disabled} data-sound="none" onClick={copyLink}>
                  {t("复制链接")}
                </Button>
              </div>
            </div>
            <div className="flex flex-col gap-2">
              <label className="field-label flex items-center gap-2" htmlFor="callback-address">
                <span className="caption grid size-5 place-items-center rounded-full bg-muted">2</span>
                {t("粘贴跳转后的地址")}
              </label>
              <Input id="callback-address" autoComplete="off" spellCheck={false} disabled={disabled}
                aria-invalid={!!error} aria-describedby="callback-hint" placeholder={login.redirect + "?code=…"}
                value={address} onChange={(event) => { setAddress(event.target.value); setError(""); }} />
              {error && !failure
                ? <p id="callback-hint" role="alert" className="text-xs text-destructive-foreground">{error}</p>
                : <p id="callback-hint" className="caption soft">{t("登录确认后会跳到一个无法访问的本机页面，这属于正常现象，直接复制地址栏的完整链接粘进来即可。")}</p>}
            </div>
          </div>
          <DialogFooter className="sm:justify-between">
            {reauthorize ? <span /> : (
              <Button type="button" variant="ghost" onClick={session.backToPicker}>
                <ArrowLeft size={15} trigger="auto" />{t("返回")}
              </Button>
            )}
            <div className="flex gap-2">
              <Button type="button" variant="outline" onClick={session.closeDeviceDialog}>{t("取消")}</Button>
              <Button type="submit" disabled={disabled || !address.trim()} loading={busy && !failure}>{t("完成登录")}</Button>
            </div>
          </DialogFooter>
        </form>
      </DialogPopup>
    </Dialog>
  );
}
