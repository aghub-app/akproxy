package desktop

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
)

type openCodeGoSubscription struct{}

const pageOpenCodeGo = "opencode-go"

func (openCodeGoSubscription) Spec() Spec {
	return Spec{ID: pageOpenCodeGo, Name: "OpenCode Go", Aliases: []string{"opencode"}}
}

func (openCodeGoSubscription) CatalogID() string { return pageOpenCodeGo }

func (plan openCodeGoSubscription) ValidateKey(ctx context.Context, client *http.Client, apiKey string, catalog CatalogProvider) error {
	return validateUsageKey(ctx, client, apiKey, catalog.API, plan.Spec().Name, openCodeGoUsageURL, "")
}

var (
	openCodeGoUsageURL         = "https://opencode.ai/zen/go/v1/usage"
	openCodeGoFallbackUsageURL = "https://opencode.ai/inference/go/v1/usage"
)

func (openCodeGoSubscription) KeyUsage(ctx context.Context, apiKey string) (AccountUsage, error) {
	apiKey = strings.TrimSpace(apiKey)
	if apiKey == "" {
		return AccountUsage{}, NewAppError(ErrCodeEmptyAPIKey, "缺少可用 API Key", "", nil)
	}

	body, statusCode, err := keyLimits(ctx, openCodeGoUsageURL, apiKey, "")
	if err != nil && statusCode == http.StatusNotFound && openCodeGoFallbackUsageURL != "" {
		body, _, err = keyLimits(ctx, openCodeGoFallbackUsageURL, apiKey, "")
	}
	if err != nil {
		return AccountUsage{}, err
	}
	return parseOpenCodeGoUsage(body)
}

func parseOpenCodeGoUsage(body []byte) (AccountUsage, error) {
	var raw map[string]any
	if err := json.Unmarshal(body, &raw); err != nil {
		return AccountUsage{}, NewAppError(ErrCodeQuotaParseFailed, "额度数据格式无法识别", "", nil)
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
