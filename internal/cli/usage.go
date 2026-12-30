package cli

import (
	"context"
	"fmt"
	"io"
	"math"
	"strings"
	"time"
	"unicode/utf8"

	"akproxy/internal/desktop"
	"akproxy/internal/termsafe"
	"github.com/spf13/cobra"
)

var fetchSubscriptionUsage = desktop.FetchAllSubscriptionUsage
var usageNow = time.Now

func usageCommand(ctx *cliContext, lang Lang) *cobra.Command {
	var unredacted bool
	cmd := &cobra.Command{
		Use:   tr(lang, "usage [服务]", "usage [service]"),
		Short: tr(lang, "查看各订阅账号的实时额度", "Show live quota usage for connected subscriptions"),
		Args:  maxOneArg("service"),
		RunE: func(cmd *cobra.Command, args []string) error {
			filter := ""
			if len(args) > 0 {
				filter = args[0]
			}
			return runUsage(cmd.Context(), ctx, filter, unredacted)
		},
	}
	cmd.Flags().BoolVar(&unredacted, "unredacted", false, tr(lang, "忽略直播模式打码并显示完整账号标识", "Show full account labels even when livestream mode is enabled"))
	return cmd
}

func runUsage(reqCtx context.Context, ctx *cliContext, filter string, unredacted bool) error {
	paths, err := ctx.requireApp()
	if err != nil {
		return err
	}
	if reqCtx == nil {
		reqCtx = context.Background()
	}
	if reqCtx.Err() != nil {
		return interruptedError(reqCtx.Err())
	}
	entries, err := fetchSubscriptionUsage(reqCtx, paths, filter)
	if reqCtx.Err() != nil {
		return interruptedError(reqCtx.Err())
	}
	if err != nil {
		return wrapWithOutcome(err, OutcomeUnchanged)
	}
	if ctx.flags.jsonOut {
		if entries == nil {
			entries = []desktop.SubscriptionUsageEntry{}
		}
		return writeJSONOut(ctx.stdout, entries)
	}
	lang := ctx.lang(false, "", false, "")
	appName := termsafe.Line(desktop.AppName())
	if len(entries) == 0 {
		if _, name, ok := desktop.ResolveSubscriptionFilter(filter); ok && name != "" {
			cleanName := termsafe.Line(name)
			_, err = fmt.Fprintln(ctx.stdout, tr(lang,
				fmt.Sprintf("还没有接入 %s 账号，请先在 %s 中添加订阅。", cleanName, appName),
				fmt.Sprintf("No %s accounts connected yet. Add a subscription in %s first.", cleanName, appName),
			))
			return err
		}
		_, err = fmt.Fprintln(ctx.stdout, tr(lang,
			fmt.Sprintf("还没有接入任何订阅账号，请先在 %s 中添加订阅。", appName),
			fmt.Sprintf("No subscription accounts connected yet. Add a subscription in %s first.", appName),
		))
		return err
	}
	prefs := desktop.ReadAppPrefs(paths.Root)
	return renderUsageEntries(ctx.stdout, entries, prefs, usageNow(), lang, unredacted)
}

func renderUsageEntries(w io.Writer, entries []desktop.SubscriptionUsageEntry, prefs desktop.AppPrefs, now time.Time, lang Lang, unredacted bool) error {
	percentMode := prefs.UsagePercentMode
	if percentMode != "used" {
		percentMode = "left"
	}
	resetMode := prefs.UsageResetMode
	if resetMode != "exact" {
		resetMode = "countdown"
	}
	labelWidth := 14
	if lang == LangEN {
		labelWidth = 17
	}

	for i, entry := range entries {
		if i > 0 {
			if _, err := fmt.Fprintln(w); err != nil {
				return err
			}
		}
		header := []string{termsafe.Line(entry.Name)}
		if plan := formatUsagePlan(entry.Usage.Plan, lang); plan != "" {
			header = append(header, plan)
		}
		if label := redactUsageLabel(entry.Service, entry.Label, prefs.Livestream, unredacted); label != "" {
			header = append(header, label)
		}
		if _, err := fmt.Fprintln(w, strings.Join(header, " · ")); err != nil {
			return err
		}

		showExtra := prefs.UsageShowExtra && entry.Usage.Extra != nil
		showResets := prefs.UsageShowResets && entry.Usage.ResetCredits != nil
		hasData := len(entry.Usage.Windows) > 0 || showExtra || showResets
		entryErr := formatUsageEntryError(entry.Usage, lang)

		if entryErr != "" && !hasData {
			if _, err := fmt.Fprintf(w, "  %s: %s\n", tr(lang, "读取失败", "Error"), entryErr); err != nil {
				return err
			}
			continue
		}
		if entryErr != "" {
			if _, err := fmt.Fprintf(w, "  %s: %s\n", tr(lang, "提示", "Note"), entryErr); err != nil {
				return err
			}
		}
		if !hasData {
			msg := tr(lang, "暂无额度窗口", "No quota windows available")
			if strings.TrimSpace(entry.Usage.Plan) == "免费版" {
				msg = tr(lang, "没有 5 小时和每周额度", "No 5-hour or weekly quota")
			}
			if _, err := fmt.Fprintf(w, "  %s\n", msg); err != nil {
				return err
			}
			continue
		}

		for _, win := range entry.Usage.Windows {
			label := usageWindowLabel(win, lang)
			pct := 100 - win.Used
			pctSuffix := tr(lang, "剩余", "left")
			if percentMode == "used" {
				pct = win.Used
				pctSuffix = tr(lang, "已用", "used")
			}
			bar := renderUsageBar(pct, 10)
			reset := formatUsageReset(win.ResetsAt, resetMode, now, lang)
			line := fmt.Sprintf("  %s  %s  %3d%% %s", padDisplayWidth(label, labelWidth), bar, int(math.Round(pct)), pctSuffix)
			if reset != "" {
				line += "  " + reset
			}
			if _, err := fmt.Fprintln(w, line); err != nil {
				return err
			}
		}
		if showExtra {
			extraTitle := tr(lang, "额外额度", "Extra allowance")
			if entry.Usage.Extra.Kind == "cap" || entry.Usage.Extra.Kind == "disabled" {
				extraTitle = tr(lang, "按量付费", "Pay as you go")
			}
			if _, err := fmt.Fprintf(w, "  %s  %s\n", padDisplayWidth(extraTitle, labelWidth), formatUsageExtra(entry.Usage.Extra, lang)); err != nil {
				return err
			}
		}
		if showResets {
			resetText := tr(lang,
				fmt.Sprintf("%d 次可用", *entry.Usage.ResetCredits),
				fmt.Sprintf("%d available", *entry.Usage.ResetCredits),
			)
			if _, err := fmt.Fprintf(w, "  %s  %s\n", padDisplayWidth(tr(lang, "额度重置次数", "Reset credits"), labelWidth), resetText); err != nil {
				return err
			}
		}
	}
	return nil
}

func formatUsagePlan(plan string, lang Lang) string {
	clean := termsafe.Line(plan)
	if clean == "" {
		return ""
	}
	if clean == "免费版" {
		return tr(lang, "免费版", "Free")
	}
	return clean
}

func redactUsageLabel(service, label string, livestream, unredacted bool) string {
	clean := termsafe.Line(label)
	if clean == "" || !livestream || unredacted {
		return clean
	}
	if strings.Contains(clean, "@") {
		return "••••@••••"
	}
	if service == "opencode-go" || service == "commandcode" {
		return "••••••••"
	}
	return clean
}

func formatUsageEntryError(u desktop.AccountUsage, lang Lang) string {
	if u.ErrorDetail != nil {
		return termsafe.Line(formatErrorMessage(u.ErrorDetail, lang))
	}
	clean := termsafe.Line(u.Error)
	if clean == "" {
		return ""
	}
	if lang == LangEN && containsHan(clean) {
		return "Quota is unavailable right now"
	}
	return clean
}

func usageWindowLabel(win desktop.UsageWindow, lang Lang) string {
	switch win.Kind {
	case "5h", "gemini_5h":
		return tr(lang, "5 小时", "5 hours")
	case "daily":
		return tr(lang, "每日", "Daily")
	case "weekly", "gemini_weekly":
		return tr(lang, "每周", "Weekly")
	case "monthly":
		return tr(lang, "每月", "Monthly")
	case "weekly_opus":
		return tr(lang, "每周 Opus", "Weekly Opus")
	case "weekly_sonnet":
		return tr(lang, "每周 Sonnet", "Weekly Sonnet")
	case "claude_5h":
		return tr(lang, "Claude 5 小时", "Claude 5 hours")
	case "claude_weekly":
		return tr(lang, "Claude 每周", "Claude weekly")
	case "copilot_premium":
		return tr(lang, "高级请求", "Premium requests")
	case "copilot_chat":
		return "Chat"
	case "copilot_completions":
		return tr(lang, "代码补全", "Completions")
	case "rolling":
		if win.DurationSeconds > 0 {
			if win.DurationSeconds%3600 == 0 {
				h := win.DurationSeconds / 3600
				return tr(lang, fmt.Sprintf("%d 小时滚动", h), fmt.Sprintf("%d-hour rolling", h))
			}
			m := int(math.Round(float64(win.DurationSeconds) / 60))
			return tr(lang, fmt.Sprintf("%d 分钟滚动", m), fmt.Sprintf("%d-minute rolling", m))
		}
		return tr(lang, "滚动窗口", "Rolling window")
	default:
		return termsafe.Line(win.Kind)
	}
}

func renderUsageBar(percent float64, width int) string {
	if percent < 0 {
		percent = 0
	}
	if percent > 100 {
		percent = 100
	}
	filled := int(math.Round((percent / 100) * float64(width)))
	if filled < 0 {
		filled = 0
	}
	if filled > width {
		filled = width
	}
	return strings.Repeat("█", filled) + strings.Repeat("░", width-filled)
}

func formatUsageReset(raw, mode string, now time.Time, lang Lang) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	target, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		return ""
	}
	if mode == "exact" {
		local := target.In(now.Location())
		if local.Year() == now.Year() && local.YearDay() == now.YearDay() {
			t := local.Format("15:04")
			return tr(lang, t+" 重置", "Resets at "+t)
		}
		dt := local.Format("1/2 15:04")
		return tr(lang, dt+" 重置", "Resets on "+dt)
	}
	diff := target.Sub(now)
	minutes := int(math.Ceil(diff.Minutes()))
	if minutes <= 0 {
		return tr(lang, "即将重置", "Resets soon")
	}
	days := minutes / 1440
	hours := (minutes % 1440) / 60
	rest := minutes % 60
	var parts []string
	if days > 0 {
		parts = append(parts, tr(lang, fmt.Sprintf("%d 天", days), fmt.Sprintf("%dd", days)))
	}
	if hours > 0 {
		parts = append(parts, tr(lang, fmt.Sprintf("%d 小时", hours), fmt.Sprintf("%dh", hours)))
	}
	if days == 0 && rest > 0 {
		parts = append(parts, tr(lang, fmt.Sprintf("%d 分钟", rest), fmt.Sprintf("%dm", rest)))
	}
	joined := strings.Join(parts, " ")
	return tr(lang, "约 "+joined+"后重置", "Resets in ~"+joined)
}

func formatUsageExtra(extra *desktop.UsageExtra, lang Lang) string {
	if extra == nil {
		return ""
	}
	if extra.Kind == "disabled" {
		return tr(lang, "未启用", "Disabled")
	}
	var amount string
	currency := termsafe.Line(extra.Currency)
	if currency == "credits" {
		if math.Mod(extra.Amount, 1) == 0 {
			amount = tr(lang, fmt.Sprintf("%.0f 积分", extra.Amount), fmt.Sprintf("%.0f credits", extra.Amount))
		} else {
			amount = tr(lang, fmt.Sprintf("%.1f 积分", extra.Amount), fmt.Sprintf("%.1f credits", extra.Amount))
		}
	} else if currency == "USD" {
		amount = fmt.Sprintf("$%.2f", extra.Amount)
	} else {
		amount = fmt.Sprintf("%s %.2f", currency, extra.Amount)
	}
	switch extra.Kind {
	case "cap":
		return tr(lang, amount+" 上限", amount+" limit")
	case "used":
		return tr(lang, amount+" 已用", amount+" used")
	default:
		return tr(lang, amount+" 余额", amount+" balance")
	}
}

func displayWidth(s string) int {
	width := 0
	for len(s) > 0 {
		r, size := utf8.DecodeRuneInString(s)
		s = s[size:]
		if r > 0x7f {
			width += 2
		} else {
			width++
		}
	}
	return width
}

func padDisplayWidth(s string, target int) string {
	w := displayWidth(s)
	if w >= target {
		return s
	}
	return s + strings.Repeat(" ", target-w)
}
