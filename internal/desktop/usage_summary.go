package desktop

import (
	"context"
	"fmt"
	"strings"
	"sync"
)

// SubscriptionUsageEntry pairs one saved subscription account with its live usage reading.
type SubscriptionUsageEntry struct {
	Service string       `json:"service"`
	Name    string       `json:"name"`
	Label   string       `json:"label"`
	Usage   AccountUsage `json:"usage"`
}

type subscriptionServiceSpec struct {
	id    string
	name  string
	isKey bool
}

var subscriptionServiceOrder = []subscriptionServiceSpec{
	{id: "codex", name: "Codex"},
	{id: "grok", name: "Grok"},
	{id: "claude", name: "Claude"},
	{id: "gemini", name: "Gemini"},
	{id: "kimi", name: "Kimi"},
	{id: "devin", name: "Devin"},
	{id: "meta", name: "Meta"},
	{id: "copilot", name: "GitHub Copilot"},
	{id: pageOpenCodeGo, name: "OpenCode Go", isKey: true},
	{id: pageCommandCode, name: "Command Code Goat", isKey: true},
}

// ResolveSubscriptionFilter normalizes a user-supplied service name (e.g. "xai",
// "github-copilot", "opencode") to its canonical subscription service ID.
func ResolveSubscriptionFilter(raw string) (string, string, bool) {
	key := strings.ToLower(strings.TrimSpace(raw))
	if key == "" {
		return "", "", true
	}
	aliases := map[string]string{
		"codex":             "codex",
		"openai":            "codex",
		"grok":              "grok",
		"xai":               "grok",
		"claude":            "claude",
		"anthropic":         "claude",
		"gemini":            "gemini",
		"antigravity":       "gemini",
		"kimi":              "kimi",
		"kimi-ai":           "kimi",
		"kimi.ai":           "kimi",
		"devin":             "devin",
		"meta":              "meta",
		"copilot":           "copilot",
		"github-copilot":    "copilot",
		"github":            "copilot",
		"opencode-go":       pageOpenCodeGo,
		"opencode":          pageOpenCodeGo,
		"commandcode":       pageCommandCode,
		"command-code":      pageCommandCode,
		"command-code-goat": pageCommandCode,
		"goat":              pageCommandCode,
	}
	id, ok := aliases[key]
	if !ok {
		return "", "", false
	}
	for _, spec := range subscriptionServiceOrder {
		if spec.id == id {
			return spec.id, spec.name, true
		}
	}
	return "", "", false
}

// FetchAllSubscriptionUsage queries live session-limit usage across all saved
// subscription accounts (or one service when filter is non-empty) concurrently.
func FetchAllSubscriptionUsage(ctx context.Context, paths Paths, filter string) ([]SubscriptionUsageEntry, error) {
	return fetchAllSubscriptionUsage(ctx, &Runtime{paths: paths}, filter)
}

// AllSubscriptionUsage queries live session-limit usage across all saved
// subscription accounts managed by this desktop runtime.
func (r *Runtime) AllSubscriptionUsage(ctx context.Context) ([]SubscriptionUsageEntry, error) {
	return fetchAllSubscriptionUsage(ctx, r, "")
}

func fetchAllSubscriptionUsage(ctx context.Context, rt *Runtime, filter string) ([]SubscriptionUsageEntry, error) {
	targetID, _, ok := ResolveSubscriptionFilter(filter)
	if !ok {
		return nil, fmt.Errorf("不支持的订阅服务: %s", strings.TrimSpace(filter))
	}

	type usageJob struct {
		service string
		name    string
		id      string
		label   string
		run     func(ctx context.Context) (AccountUsage, error)
	}

	var jobs []usageJob
	records, err := rt.accountRecords()
	if err != nil {
		return nil, err
	}
	rt.sourcesMu.Lock()
	sources, srcErr := rt.loadSourcesLocked()
	rt.sourcesMu.Unlock()
	if srcErr != nil {
		return nil, srcErr
	}

	for _, spec := range subscriptionServiceOrder {
		if targetID != "" && spec.id != targetID {
			continue
		}
		if spec.isKey {
			for _, rec := range sources {
				if rec.Page != spec.id {
					continue
				}
				rec := rec
				page := spec.id
				jobs = append(jobs, usageJob{
					service: spec.id,
					name:    spec.name,
					id:      rec.ID,
					label:   MaskAPIKey(rec.APIKey),
					run: func(ctx context.Context) (AccountUsage, error) {
						switch page {
						case pageOpenCodeGo:
							return fetchOpenCodeGoLimits(ctx, rec.APIKey)
						case pageCommandCode:
							return fetchCommandCodeLimits(ctx, rec.APIKey)
						default:
							return AccountUsage{}, fmt.Errorf("这个平台没有额度接口")
						}
					},
				})
			}
			continue
		}

		providers := accountProviders[spec.id]
		for _, record := range records {
			if record == nil || !providers[record.Provider] || !supportsSessionLimit(record.Provider) {
				continue
			}
			record := record
			jobs = append(jobs, usageJob{
				service: spec.id,
				name:    spec.name,
				id:      record.ID,
				label:   accountLabel(record),
				run: func(ctx context.Context) (AccountUsage, error) {
					return sessionLimits(ctx, record.Provider, record.Metadata)
				},
			})
		}
	}

	out := make([]SubscriptionUsageEntry, len(jobs))
	var wg sync.WaitGroup
	for i, job := range jobs {
		wg.Add(1)
		go func(i int, job usageJob) {
			defer wg.Done()
			jobCtx, cancel := context.WithTimeout(ctx, limitsTimeout)
			defer cancel()
			usage, fetchErr := job.run(jobCtx)
			if usage.Windows == nil {
				usage.Windows = []UsageWindow{}
			}
			usage.ID = job.id
			if fetchErr != nil {
				usage.Error = fetchErr.Error()
			}
			out[i] = SubscriptionUsageEntry{
				Service: job.service,
				Name:    job.name,
				Label:   job.label,
				Usage:   usage,
			}
		}(i, job)
	}
	wg.Wait()
	return out, nil
}
