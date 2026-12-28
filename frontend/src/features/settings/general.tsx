import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import type { FC } from "react";
import { ReadStatus } from "@/components/page";
import { Field, FieldDescription, FieldLabel } from "@/components/ui/field";
import { SegmentedControl, SegmentedControlItem } from "@/components/ui/segmented-control";
import { Select, SelectItem, SelectPopup, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Switch } from "@/components/ui/switch";
import { api, type AppPrefs, type UpdatePrefsStatus } from "@/lib/desktop";
import { setUiSoundsEnabled } from "@/lib/ui-sounds";
import { usePresentation } from "@/presentation";

export const GeneralSettings: FC = () => {
  const { t } = usePresentation();
  const client = useQueryClient();
  const status = useQuery({ queryKey: ["update-prefs"], queryFn: api.updatePrefStatus });
  const save = useMutation({
    mutationFn: (prefs: AppPrefs) => api.saveUpdatePrefs(prefs),
    onMutate: async (prefs) => {
      await client.cancelQueries({ queryKey: ["update-prefs"] });
      const previous = client.getQueryData<UpdatePrefsStatus>(["update-prefs"]);
      if (previous) {
        client.setQueryData<UpdatePrefsStatus>(["update-prefs"], { ...previous, prefs });
      }
      return { previous };
    },
    onError: (_error, _prefs, context) => {
      if (context?.previous) {
        setUiSoundsEnabled(context.previous.prefs.soundEnabled);
        client.setQueryData(["update-prefs"], context.previous);
      }
    },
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
            <Select value={prefs.language} onValueChange={(language) => {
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
            <SegmentedControl
              size="sm"
              aria-label={t("明暗模式")}
              value={prefs.theme}
              onValueChange={(theme) => {
                if (theme === "system" || theme === "light" || theme === "dark") save.mutate({ ...prefs, theme });
              }}
            >
              <SegmentedControlItem value="system">{t("跟随系统")}</SegmentedControlItem>
              <SegmentedControlItem value="light" data-sound="theme-light">{t("浅色")}</SegmentedControlItem>
              <SegmentedControlItem value="dark" data-sound="theme-dark">{t("深色")}</SegmentedControlItem>
            </SegmentedControl>
          </div>
        </Field>
        <Field className="setting-row">
          <div className="setting-row-copy">
            <FieldLabel>{t("直播模式")}</FieldLabel>
            <FieldDescription>{t("隐藏邮箱与密钥尾号。")}</FieldDescription>
          </div>
          <div className="setting-row-control">
            <Switch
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
              <SegmentedControl
                size="sm"
                aria-label={t("百分比显示")}
                disabled={!prefs.usageEnabled}
                value={prefs.usagePercentMode}
                onValueChange={(value) => {
                  if (value === "left" || value === "used") save.mutate({ ...prefs, usagePercentMode: value });
                }}
              >
                <SegmentedControlItem value="left">{t("剩余")}</SegmentedControlItem>
                <SegmentedControlItem value="used">{t("已用")}</SegmentedControlItem>
              </SegmentedControl>
            </div>
          </Field>
          <Field className="setting-row">
            <div className="setting-row-copy">
              <FieldLabel>{t("重置时间")}</FieldLabel>
            </div>
            <div className="setting-row-control">
              <SegmentedControl
                size="sm"
                aria-label={t("重置时间")}
                disabled={!prefs.usageEnabled}
                value={prefs.usageResetMode}
                onValueChange={(value) => {
                  if (value === "countdown" || value === "exact") save.mutate({ ...prefs, usageResetMode: value });
                }}
              >
                <SegmentedControlItem value="countdown">{t("倒计时")}</SegmentedControlItem>
                <SegmentedControlItem value="exact">{t("具体时间")}</SegmentedControlItem>
              </SegmentedControl>
            </div>
          </Field>
        </fieldset>
      </div>
    </div>
  );
};
