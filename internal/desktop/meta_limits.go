package desktop

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/auth"
	coreauth "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
)

type metaSubscription struct{}

func (metaSubscription) Spec() Spec {
	return Spec{ID: "meta", Name: "Meta",
		ExcludeTemplates: []string{"meta"}}
}

func (metaSubscription) DeviceEvent() string { return "login:meta-code" }
func (metaSubscription) DeviceAuth(emit Emit, client *http.Client) auth.Authenticator {
	return metaAuthenticator{emit: emit, client: client}
}

type metaQuotaWindow struct {
	UsedPercent        *float64 `json:"used_percent"`
	ResetsAt           any      `json:"resets_at"`
	WindowDurationMins *float64 `json:"window_duration_mins"`
}

type metaQuotaResponse struct {
	Plan   string `json:"subs_tier_name"`
	PlanID string `json:"subs_tier_id"`
	Usage  struct {
		Window *metaQuotaWindow `json:"window"`
		Weekly *metaQuotaWindow `json:"weekly"`
	} `json:"subs_usage"`
}

func (metaSubscription) AccountUsage(ctx context.Context, record *coreauth.Auth) (AccountUsage, error) {
	return fetchMetaLimitsAt(ctx, record.Metadata, metaKeyURL, limitsClient(ctx))
}

func fetchMetaLimitsAt(ctx context.Context, metadata map[string]any, endpoint string, client *http.Client) (AccountUsage, error) {
	token := metadataString(metadata, "dca_token")
	if token == "" {
		return AccountUsage{}, NewAppError(ErrCodeQuotaNoToken, "这个账号没有可用的 Meta 授权令牌", "", map[string]string{"provider": "Meta"})
	}
	body, _ := json.Marshal(map[string]string{"dca_token": token})
	var response metaQuotaResponse
	if err := metaPost(ctx, client, endpoint, string(body), "application/json", token, &response, false); err != nil {
		return AccountUsage{}, WrapAppError(ErrCodeQuotaUnavailable, "Meta 额度暂时读不到", "", map[string]string{"provider": "Meta"}, err)
	}
	usage := AccountUsage{Plan: response.Plan, Windows: []UsageWindow{}}
	if usage.Plan == "" {
		usage.Plan = response.PlanID
	}
	if window, ok := parseMetaQuotaWindow("rolling", response.Usage.Window); ok {
		usage.Windows = append(usage.Windows, window)
	}
	if window, ok := parseMetaQuotaWindow("weekly", response.Usage.Weekly); ok {
		usage.Windows = append(usage.Windows, window)
	}
	return usage, nil
}

func parseMetaQuotaWindow(kind string, input *metaQuotaWindow) (UsageWindow, bool) {
	if input == nil || input.UsedPercent == nil || math.IsNaN(*input.UsedPercent) || math.IsInf(*input.UsedPercent, 0) || *input.UsedPercent < 0 {
		return UsageWindow{}, false
	}
	duration := int64(7 * 24 * time.Hour / time.Second)
	if kind == "rolling" {
		duration = 0
		if input.WindowDurationMins != nil && *input.WindowDurationMins > 0 {
			duration = int64(*input.WindowDurationMins * 60)
		}
	}
	window := UsageWindow{Kind: kind, Used: clampPercent(*input.UsedPercent), DurationSeconds: duration}
	switch reset := input.ResetsAt.(type) {
	case string:
		if date, err := time.Parse(time.RFC3339, reset); err == nil {
			window.ResetsAt = date.UTC().Format(time.RFC3339)
		}
	case float64:
		if reset > 0 {
			window.ResetsAt = time.Unix(int64(reset), 0).UTC().Format(time.RFC3339)
		}
	}
	return window, true
}
