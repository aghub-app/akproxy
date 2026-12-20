package desktop

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
)

var (
	openCodeGoUsageURL         = "https://opencode.ai/zen/go/v1/usage"
	openCodeGoFallbackUsageURL = "https://opencode.ai/inference/go/v1/usage"
)

func fetchOpenCodeGoLimits(ctx context.Context, apiKey string) (AccountUsage, error) {
	apiKey = strings.TrimSpace(apiKey)
	if apiKey == "" {
		return AccountUsage{}, fmt.Errorf("缺少可用 API Key")
	}

	body, statusCode, err := doOpenCodeGoUsageRequest(ctx, openCodeGoUsageURL, apiKey)
	if err != nil && statusCode == http.StatusNotFound && openCodeGoFallbackUsageURL != "" {
		body, _, err = doOpenCodeGoUsageRequest(ctx, openCodeGoFallbackUsageURL, apiKey)
	}
	if err != nil {
		return AccountUsage{}, err
	}
	return parseOpenCodeGoUsage(body)
}

func doOpenCodeGoUsageRequest(ctx context.Context, endpoint, apiKey string) ([]byte, int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, 0, fmt.Errorf("额度暂时读不到")
	}
	req.Header.Set("Authorization", "Bearer "+apiKey)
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

func parseOpenCodeGoUsage(body []byte) (AccountUsage, error) {
	var raw map[string]any
	if err := json.Unmarshal(body, &raw); err != nil {
		return AccountUsage{}, fmt.Errorf("额度数据格式无法识别")
	}

	usageObj := raw
	if nested, ok := objectField(raw, "usage"); ok {
		usageObj = nested
	}

	plan := strings.TrimSpace(metadataString(raw, "plan"))
	if plan == "" {
		plan = strings.TrimSpace(metadataString(usageObj, "plan"))
	}
	if plan == "" {
		plan = "Go"
	}

	type windowSpec struct {
		keys            []string
		kind            string
		durationSeconds int64
	}
	specs := []windowSpec{
		{keys: []string{"rolling", "fiveHour", "five_hour", "5h"}, kind: "5h", durationSeconds: 5 * 3600},
		{keys: []string{"weekly", "week"}, kind: "weekly", durationSeconds: 7 * 24 * 3600},
		{keys: []string{"monthly", "month"}, kind: "monthly", durationSeconds: 30 * 24 * 3600},
	}

	windows := make([]UsageWindow, 0, len(specs))
	for _, spec := range specs {
		var entry map[string]any
		for _, k := range spec.keys {
			if obj, ok := objectField(usageObj, k); ok {
				entry = obj
				break
			}
		}
		if entry == nil {
			continue
		}
		pct, ok := jsonNumber(entry["percent"])
		if !ok {
			pct, ok = jsonNumber(entry["usedPercent"])
		}
		if !ok {
			if used, okUsed := jsonNumber(entry["used"]); okUsed {
				if limit, okLimit := jsonNumber(entry["limit"]); okLimit && limit > 0 {
					pct = (used / limit) * 100
					ok = true
				}
			}
		}
		if !ok {
			continue
		}
		resetsAt := metadataString(entry, "resetsAt")
		if resetsAt == "" {
			resetsAt = metadataString(entry, "resetAt")
		}
		if resetsAt == "" {
			resetsAt = metadataString(entry, "resets_at")
		}
		windows = append(windows, UsageWindow{
			Kind:            spec.kind,
			Used:            clampPercent(pct),
			ResetsAt:        resetsAt,
			DurationSeconds: spec.durationSeconds,
		})
	}

	return AccountUsage{
		Plan:    plan,
		Windows: windows,
	}, nil
}
