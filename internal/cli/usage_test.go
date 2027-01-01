package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"akproxy/internal/desktop"
)

func TestUsageCommandRendersPrettyAndJSON(t *testing.T) {
	t.Setenv("AKPROXY_LANG", "zh-CN")
	dir := t.TempDir()
	paths := desktop.Paths{Root: dir, Config: filepath.Join(dir, "config.yaml"), Auth: filepath.Join(dir, "auths")}
	if err := desktop.Ensure(paths); err != nil {
		t.Fatal(err)
	}

	prevFetch := fetchSubscriptionUsage
	prevNow := usageNow
	t.Cleanup(func() {
		fetchSubscriptionUsage = prevFetch
		usageNow = prevNow
	})

	fixedNow := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	usageNow = func() time.Time { return fixedNow }

	var gotFilter string
	fetchSubscriptionUsage = func(_ context.Context, _ desktop.Paths, filter string) ([]desktop.SubscriptionUsageEntry, error) {
		gotFilter = filter
		return []desktop.SubscriptionUsageEntry{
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
		}, nil
	}

	var out, errOut bytes.Buffer
	if err := Execute(&out, &errOut, []string{"usage"}, WithPaths(paths)); err != nil {
		t.Fatalf("usage failed: %v (stderr=%q)", err, errOut.String())
	}
	if errOut.Len() != 0 {
		t.Fatalf("usage wrote unexpected stderr: %q", errOut.String())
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

	out.Reset()
	errOut.Reset()
	if err := Execute(&out, &errOut, []string{"usage", "copilot", "--json"}, WithPaths(paths)); err != nil {
		t.Fatalf("usage --json failed: %v (stderr=%q)", err, errOut.String())
	}
	if errOut.Len() != 0 {
		t.Fatalf("usage --json wrote unexpected stderr: %q", errOut.String())
	}
	if gotFilter != "copilot" {
		t.Fatalf("filter = %q, want copilot", gotFilter)
	}
	var decoded []desktop.SubscriptionUsageEntry
	if err := json.Unmarshal(out.Bytes(), &decoded); err != nil {
		t.Fatalf("invalid json output: %v\n%s", err, out.String())
	}
	if len(decoded) != 2 || decoded[1].Service != "copilot" {
		t.Fatalf("decoded = %+v", decoded)
	}
}
