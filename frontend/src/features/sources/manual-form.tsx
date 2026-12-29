import { useMutation } from "@tanstack/react-query";
import { type FormEvent, useState } from "react";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogPopup,
  DialogTitle,
} from "@/components/ui/dialog";
import { Field, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { api, errorText, type APISource } from "@/lib/desktop";
import { usePresentation } from "@/presentation";

export function useManualForm(onCreated: (source: APISource) => Promise<void>) {
  const [open, setOpen] = useState(false);
  const { t, locale } = usePresentation();
  const [apiKey, setApiKey] = useState("");
  const [baseURL, setBaseURL] = useState("");
  const [formError, setFormError] = useState("");

  const closeAdd = () => {
    setOpen(false);
    setApiKey("");
    setBaseURL("");
    setFormError("");
  };

  const addSource = useMutation({
    meta: { suppressErrorToast: true },
    mutationFn: () => api.addCustomSource(apiKey, baseURL),
    onSuccess: (created) => {
      closeAdd();
      return onCreated(created);
    },
    onError: (error) => setFormError(errorText(error, locale)),
  });

  function handleSubmit(event: FormEvent) {
    event.preventDefault();
    setFormError("");
    addSource.mutate();
  }

  const dialog = (
    <Dialog
      open={open}
      onOpenChange={(open) => {
        if (!open && !addSource.isPending) {
          closeAdd();
        }
      }}
    >
      <DialogPopup closeProps={{ "aria-label": t("关闭") }}>
        <form onSubmit={handleSubmit}>
          <DialogHeader>
            <DialogTitle>{t("手动添加")}</DialogTitle>
            <DialogDescription>
              {t("akproxy 会自动探测模型及其能力")}
            </DialogDescription>
          </DialogHeader>
          <div className="field-stack dialog-body">
            <Field>
              <FieldLabel>API Key</FieldLabel>
              <Input
                type="password"
                autoComplete="off"
                placeholder="sk-..."
                value={apiKey}
                disabled={addSource.isPending}
                onChange={(event) => setApiKey(event.target.value)}
              />
            </Field>
            <Field>
              <FieldLabel>Base URL</FieldLabel>
              <Input
                type="text"
                autoComplete="off"
                placeholder="https://api.example.com/v1"
                value={baseURL}
                disabled={addSource.isPending}
                onChange={(event) => setBaseURL(event.target.value)}
              />
            </Field>
            {formError ? (
              <p role="alert" className="text-xs wrap-anywhere text-destructive-foreground">
                {formError}
              </p>
            ) : null}
          </div>
          <DialogFooter>
            <Button
              type="button"
              variant="outline"
              disabled={addSource.isPending}
              onClick={closeAdd}
            >
              {t("取消")}
            </Button>
            <Button
              type="submit"
              loading={addSource.isPending}
              disabled={!apiKey.trim() || !baseURL.trim()}
            >
              {t("探测并添加")}
            </Button>
          </DialogFooter>
        </form>
      </DialogPopup>
    </Dialog>
  );

  return { open: () => setOpen(true), dialog };
}
