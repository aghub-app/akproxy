package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"strings"
	"time"
	"unicode/utf8"

	"akproxy/internal/desktop"
	"github.com/spf13/cobra"
)

var fetchSubscriptionUsage = desktop.FetchAllSubscriptionUsage
var usageNow = time.Now

func usageCommand(stdout io.Writer, paths desktop.Paths) *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "usage [服务]",
		Short: "查看各订阅账号的实时额度",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			filter := ""
			if len(args) > 0 {
				filter = args[0]
			}
			return runUsage(cmd.Context(), stdout, paths, filter, asJSON)
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "以 JSON 格式输出")
	return cmd
}

func runUsage(ctx context.Context, stdout io.Writer, paths desktop.Paths, filter string, asJSON bool) error {
	if err := requireApp(paths.Config); err != nil {
		return err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	entries, err := fetchSubscriptionUsage(ctx, paths, filter)
	if err != nil {
		return err
	}
	if asJSON {
		body, err := json.MarshalIndent(entries, "", "  ")
		if err != nil {
			return err
		}
		_, err = fmt.Fprintf(stdout, "%s\n", body)
		return err
	}
	if len(entries) == 0 {
		if _, name, ok := desktop.ResolveSubscriptionFilter(filter); ok && name != "" {
			_, err = fmt.Fprintf(stdout, "还没有接入 %s 账号，请先在 akproxy 中添加订阅。\n", name)
			return err
		}
		_, err = fmt.Fprintln(stdout, "还没有接入任何订阅账号，请先在 akproxy 中添加订阅。")
		return err
	}
	prefs := desktop.ReadAppPrefs(paths.Root)
	return renderUsageEntries(stdout, entries, prefs, usageNow())
}

func renderUsageEntries(w io.Writer, entries []desktop.SubscriptionUsageEntry, prefs desktop.AppPrefs, now time.Time) error {
	percentMode := prefs.UsagePercentMode
	if percentMode != "used" {
		percentMode = "left"
	}
	resetMode := prefs.UsageResetMode
	if resetMode != "exact" {
		resetMode = "countdown"
	}

	for i, entry := range entries {
		if i > 0 {
			if _, err := fmt.Fprintln(w); err != nil {
				return err
			}
		}
		header := []string{entry.Name}
		if plan := strings.TrimSpace(entry.Usage.Plan); plan != "" {
			header = append(header, plan)
		}
		if label := strings.TrimSpace(entry.Label); label != "" {
			header = append(header, label)
		}
		if _, err := fmt.Fprintln(w, strings.Join(header, " · ")); err != nil {
			return err
		}

		if entry.Usage.Error != "" && len(entry.Usage.Windows) == 0 && entry.Usage.Extra == nil && entry.Usage.ResetCredits == nil {
			if _, err := fmt.Fprintf(w, "  读取失败: %s\n", entry.Usage.Error); err != nil {
				return err
			}
			continue
		}
		if entry.Usage.Error != "" {
			if _, err := fmt.Fprintf(w, "  提示: %s\n", entry.Usage.Error); err != nil {
				return err
			}
		}
		if len(entry.Usage.Windows) == 0 && entry.Usage.Extra == nil && entry.Usage.ResetCredits == nil {
			msg := "暂无额度窗口"
			if entry.Usage.Plan == "免费版" {
				msg = "没有 5 小时和每周额度"
			}
			if _, err := fmt.Fprintf(w, "  %s\n", msg); err != nil {
				return err
			}
			continue
		}

		for _, win := range entry.Usage.Windows {
			label := usageWindowLabel(win)
			pct := 100 - win.Used
			pctSuffix := "剩余"
			if percentMode == "used" {
				pct = win.Used
				pctSuffix = "已用"
			}
			bar := renderUsageBar(pct, 10)
			reset := formatUsageReset(win.ResetsAt, resetMode, now)
			line := fmt.Sprintf("  %s  %s  %3d%% %s", padDisplayWidth(label, 14), bar, int(math.Round(pct)), pctSuffix)
			if reset != "" {
				line += "  " + reset
			}
			if _, err := fmt.Fprintln(w, line); err != nil {
				return err
			}
		}
		if entry.Usage.Extra != nil {
			extraTitle := "额外额度"
			if entry.Usage.Extra.Kind == "cap" || entry.Usage.Extra.Kind == "disabled" {
				extraTitle = "按量付费"
			}
			if _, err := fmt.Fprintf(w, "  %s  %s\n", padDisplayWidth(extraTitle, 14), formatUsageExtra(entry.Usage.Extra)); err != nil {
				return err
			}
		}
		if entry.Usage.ResetCredits != nil {
			if _, err := fmt.Fprintf(w, "  %s  %d 次可用\n", padDisplayWidth("额度重置次数", 14), *entry.Usage.ResetCredits); err != nil {
				return err
			}
		}
	}
	return nil
}

func usageWindowLabel(win desktop.UsageWindow) string {
	switch win.Kind {
	case "5h", "gemini_5h":
		return "5 小时"
	case "daily":
		return "每日"
	case "weekly", "gemini_weekly":
		return "每周"
	case "monthly":
		return "每月"
	case "weekly_opus":
		return "每周 Opus"
	case "weekly_sonnet":
		return "每周 Sonnet"
	case "claude_5h":
		return "Claude 5 小时"
	case "claude_weekly":
		return "Claude 每周"
	case "copilot_premium":
		return "高级请求"
	case "copilot_chat":
		return "Chat"
	case "copilot_completions":
		return "代码补全"
	case "rolling":
		if win.DurationSeconds > 0 {
			if win.DurationSeconds%3600 == 0 {
				return fmt.Sprintf("%d 小时滚动", win.DurationSeconds/3600)
			}
			return fmt.Sprintf("%d 分钟滚动", int(math.Round(float64(win.DurationSeconds)/60)))
		}
		return "滚动窗口"
	default:
		return win.Kind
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

func formatUsageReset(raw, mode string, now time.Time) string {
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
			return local.Format("15:04") + " 重置"
		}
		return local.Format("1/2 15:04") + " 重置"
	}
	diff := target.Sub(now)
	minutes := int(math.Ceil(diff.Minutes()))
	if minutes <= 0 {
		return "即将重置"
	}
	days := minutes / 1440
	hours := (minutes % 1440) / 60
	rest := minutes % 60
	var parts []string
	if days > 0 {
		parts = append(parts, fmt.Sprintf("%d 天", days))
	}
	if hours > 0 {
		parts = append(parts, fmt.Sprintf("%d 小时", hours))
	}
	if days == 0 && rest > 0 {
		parts = append(parts, fmt.Sprintf("%d 分钟", rest))
	}
	return "约 " + strings.Join(parts, " ") + "后重置"
}

func formatUsageExtra(extra *desktop.UsageExtra) string {
	if extra == nil {
		return ""
	}
	if extra.Kind == "disabled" {
		return "未启用"
	}
	var amount string
	if extra.Currency == "credits" {
		if math.Mod(extra.Amount, 1) == 0 {
			amount = fmt.Sprintf("%.0f 积分", extra.Amount)
		} else {
			amount = fmt.Sprintf("%.1f 积分", extra.Amount)
		}
	} else if extra.Currency == "USD" {
		amount = fmt.Sprintf("$%.2f", extra.Amount)
	} else {
		amount = fmt.Sprintf("%s %.2f", extra.Currency, extra.Amount)
	}
	switch extra.Kind {
	case "cap":
		return amount + " 上限"
	case "used":
		return amount + " 已用"
	default:
		return amount + " 余额"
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
