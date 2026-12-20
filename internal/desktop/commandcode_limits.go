package desktop

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

var (
	commandCodeCreditsURL       = "https://api.commandcode.ai/alpha/billing/credits"
	commandCodeSubscriptionsURL = "https://api.commandcode.ai/alpha/billing/subscriptions"
)

const commandCodeUserAgent = "cli"

func fetchCommandCodeLimits(ctx context.Context, apiKey string) (AccountUsage, error) {
	apiKey = strings.TrimSpace(apiKey)
	if apiKey == "" {
		return AccountUsage{}, fmt.Errorf("缺少可用 API Key")
	}

	var (
		wg          sync.WaitGroup
		creditsBody []byte
		creditsErr  error
		subsBody    []byte
		subsErr     error
	)

	wg.Add(2)
	go func() {
		defer wg.Done()
		creditsBody, _, creditsErr = doCommandCodeRequest(ctx, commandCodeCreditsURL, apiKey)
	}()
	go func() {
		defer wg.Done()
		subsBody, _, subsErr = doCommandCodeRequest(ctx, commandCodeSubscriptionsURL, apiKey)
	}()
	wg.Wait()

	if creditsErr != nil {
		return AccountUsage{}, creditsErr
	}

	usage, err := parseCommandCodeCredits(creditsBody)
	if err != nil {
		return AccountUsage{}, err
	}
	if subsErr == nil && len(subsBody) > 0 {
		if plan := parseCommandCodeSubscriptionPlan(subsBody); plan != "" {
			usage.Plan = plan
		}
	}
	return usage, nil
}

func doCommandCodeRequest(ctx context.Context, endpoint, apiKey string) ([]byte, int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, 0, fmt.Errorf("额度暂时读不到")
	}
	req.Header.Set("Authorization", "Bearer "+apiKey)
	req.Header.Set("User-Agent", commandCodeUserAgent)
	req.Header.Set("Accept", "application/json")
	client := &http.Client{Timeout: limitsTimeout}
	resp, err := client.Do(req)
	if err != nil {
		return nil, 0, fmt.Errorf("额度暂时读不到")
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, resp.StatusCode, fmt.Errorf("额度暂时读不到")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, resp.StatusCode, fmt.Errorf("额度接口返回 %d", resp.StatusCode)
	}
	return body, resp.StatusCode, nil
}

func parseCommandCodeCredits(body []byte) (AccountUsage, error) {
	var raw map[string]any
	if err := json.Unmarshal(body, &raw); err != nil {
		return AccountUsage{}, fmt.Errorf("额度数据格式无法识别")
	}

	windows := make([]UsageWindow, 0, 2)
	if limitsObj, ok := objectField(raw, "windowLimits"); ok {
		if w, ok := parseCommandCodeWindow(limitsObj, "fiveHour", "5h", 5*3600); ok {
			windows = append(windows, w)
		}
		if w, ok := parseCommandCodeWindow(limitsObj, "weekly", "weekly", 7*24*3600); ok {
			windows = append(windows, w)
		}
	}

	var extra *UsageExtra
	if creditsObj, ok := objectField(raw, "credits"); ok {
		purchased, hasPurchased := jsonNumber(creditsObj["purchasedCredits"])
		free, hasFree := jsonNumber(creditsObj["freeCredits"])
		monthly, hasMonthly := jsonNumber(creditsObj["monthlyCredits"])
		if hasPurchased || hasFree {
			total := 0.0
			if hasPurchased && purchased > 0 {
				total += purchased
			}
			if hasFree && free > 0 {
				total += free
			}
			if total > 0 {
				extra = &UsageExtra{
					Amount:   total,
					Currency: "credits",
					Kind:     "balance",
				}
			}
		}
		if extra == nil && hasMonthly && monthly > 0 {
			extra = &UsageExtra{
				Amount:   monthly,
				Currency: "credits",
				Kind:     "balance",
			}
		}
	}

	return AccountUsage{
		Windows: windows,
		Extra:   extra,
	}, nil
}

func parseCommandCodeWindow(limitsObj map[string]any, field, kind string, durationSeconds int64) (UsageWindow, bool) {
	entry, ok := objectField(limitsObj, field)
	if !ok {
		return UsageWindow{}, false
	}
	used, hasUsed := jsonNumber(entry["used"])
	capVal, hasCap := jsonNumber(entry["cap"])
	if !hasUsed || !hasCap || capVal <= 0 {
		return UsageWindow{}, false
	}
	pct := clampPercent((used / capVal) * 100)
	if exceeded, ok := entry["exceeded"].(bool); ok && exceeded && pct < 100 {
		pct = 100
	}
	resetsAt := parseFlexibleResetTimestamp(entry["resetAt"])
	if resetsAt == "" {
		resetsAt = parseFlexibleResetTimestamp(entry["resetsAt"])
	}
	return UsageWindow{
		Kind:            kind,
		Used:            pct,
		ResetsAt:        resetsAt,
		DurationSeconds: durationSeconds,
	}, true
}

func parseFlexibleResetTimestamp(value any) string {
	switch v := value.(type) {
	case string:
		return strings.TrimSpace(v)
	case float64:
		if v <= 0 {
			return ""
		}
		sec := int64(v)
		if sec > 1e12 {
			return time.UnixMilli(sec).UTC().Format(time.RFC3339)
		}
		return time.Unix(sec, 0).UTC().Format(time.RFC3339)
	default:
		return ""
	}
}

func parseCommandCodeSubscriptionPlan(body []byte) string {
	var raw any
	if err := json.Unmarshal(body, &raw); err != nil {
		return ""
	}
	switch v := raw.(type) {
	case map[string]any:
		if plan := extractCommandCodePlanFromMap(v); plan != "" {
			return formatCommandCodePlanName(plan)
		}
		for _, listKey := range []string{"subscriptions", "data", "items"} {
			if arr, ok := v[listKey].([]any); ok {
				if plan := extractCommandCodePlanFromSlice(arr); plan != "" {
					return formatCommandCodePlanName(plan)
				}
			}
		}
	case []any:
		if plan := extractCommandCodePlanFromSlice(v); plan != "" {
			return formatCommandCodePlanName(plan)
		}
	}
	return ""
}

func extractCommandCodePlanFromSlice(items []any) string {
	fallback := ""
	for _, item := range items {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		plan := extractCommandCodePlanFromMap(m)
		if plan == "" {
			continue
		}
		status := strings.ToLower(metadataString(m, "status"))
		if status == "active" || status == "trialing" {
			return plan
		}
		if fallback == "" {
			fallback = plan
		}
	}
	return fallback
}

func extractCommandCodePlanFromMap(m map[string]any) string {
	for _, key := range []string{"planId", "plan_id", "plan", "tier", "name"} {
		if val := metadataString(m, key); val != "" {
			return val
		}
	}
	if nested, ok := objectField(m, "subscription"); ok {
		return extractCommandCodePlanFromMap(nested)
	}
	return ""
}

func formatCommandCodePlanName(raw string) string {
	lower := strings.ToLower(strings.TrimSpace(raw))
	switch {
	case strings.Contains(lower, "goat"):
		return "GOAT"
	case strings.Contains(lower, "max"):
		return "Max"
	case strings.Contains(lower, "pro"):
		return "Pro"
	case strings.Contains(lower, "team"):
		return "Team"
	case strings.Contains(lower, "enterprise"):
		return "Enterprise"
	case lower == "go" || strings.HasSuffix(lower, "-go"):
		return "Go"
	default:
		return strings.TrimSpace(raw)
	}
}
