package cli

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"akproxy/internal/desktop"
)

func TestUsageRendering(t *testing.T) {
	fixedNow := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	entries := []desktop.SubscriptionUsageEntry{
		{
			Service: "codex",
			Name:    "Codex",
			Label:   "alice@example.com",
			Usage: desktop.AccountUsage{
				ID:   "codex-1.json",
				Plan: "Pro 20x",
				Windows: []desktop.UsageWindow{
					{Kind: "5h", Used: 20, ResetsAt: fixedNow.Add(2*time.Hour + 15*time.Minute).Format(time.RFC3339)},
				},
			},
		},
		{
			Service: "copilot",
			Name:    "GitHub Copilot",
			Label:   "octocat",
			Usage: desktop.AccountUsage{
				ID:   "copilot-1.json",
				Plan: "Pro",
				Windows: []desktop.UsageWindow{
					{Kind: "copilot_premium", Used: 30, ResetsAt: fixedNow.Add(48 * time.Hour).Format(time.RFC3339)},
				},
				Extra: &desktop.UsageExtra{Amount: 5, Currency: "credits", Kind: "used"},
			},
		},
	}

	var out bytes.Buffer
	if err := renderUsageEntries(&out, entries, desktop.DefaultAppPrefs(), fixedNow, false); err != nil {
		t.Fatal(err)
	}
	text := out.String()
	for _, want := range []string{
		"Codex · Pro 20x · alice@example.com",
		"5 小时",
		"████████░░",
		"80% 剩余",
		"约 2 小时 15 分钟后重置",
		"GitHub Copilot · Pro · octocat",
		"高级请求",
		"70% 剩余",
		"5 积分 已用",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("output missing %q:\n%s", want, text)
		}
	}

}
