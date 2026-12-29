package desktop

import (
	"context"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"strings"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/auth"
	coreauth "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
)

type copilotSubscription struct{}

func (copilotSubscription) Spec() Spec {
	return Spec{ID: "copilot", Name: "GitHub Copilot", Aliases: []string{"github-copilot", "github"},
		ExcludeTemplates: []string{"github-copilot"}}
}

func (copilotSubscription) DeviceEvent() string { return "login:copilot-code" }
func (copilotSubscription) DeviceAuth(emit Emit, client *http.Client) auth.Authenticator {
	return copilotAuthenticator{emit: emit, client: client}
}

const (
	copilotLimitsURL     = "https://api.github.com/copilot_internal/user"
	copilotMonthlyWindow = 30 * 24 * 3600
)

type copilotUserResponse struct {
	CopilotPlan          string                 `json:"copilot_plan"`
	AccessTypeSKU        string                 `json:"access_type_sku"`
	TokenBasedBilling    bool                   `json:"token_based_billing"`
	QuotaResetDate       string                 `json:"quota_reset_date"`
	QuotaResetDateUTC    string                 `json:"quota_reset_date_utc"`
	LimitedUserResetDate string                 `json:"limited_user_reset_date"`
	QuotaSnapshots       *copilotQuotaSnapshots `json:"quota_snapshots"`
	MonthlyQuotas        *copilotQuotaCounts    `json:"monthly_quotas"`
	LimitedUserQuotas    *copilotQuotaCounts    `json:"limited_user_quotas"`
}

type copilotQuotaSnapshots struct {
	PremiumInteractions *copilotQuotaSnapshot `json:"premium_interactions"`
	Chat                *copilotQuotaSnapshot `json:"chat"`
	Completions         *copilotQuotaSnapshot `json:"completions"`
}

type copilotQuotaSnapshot struct {
	Entitlement      *float64 `json:"entitlement"`
	Remaining        *float64 `json:"remaining"`
	PercentRemaining *float64 `json:"percent_remaining"`
	Unlimited        bool     `json:"unlimited"`
	OveragePermitted bool     `json:"overage_permitted"`
	OverageCount     *float64 `json:"overage_count"`
	CreditsUsed      *float64 `json:"credits_used"`
}

type copilotQuotaCounts struct {
	Chat        *float64 `json:"chat"`
	Completions *float64 `json:"completions"`
}

func copilotPlanName(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	switch strings.ToLower(raw) {
	case "free", "free_limited_user", "free_educational_quota":
		return "免费版"
	case "individual", "individual_pro", "pro":
		return "Pro"
	case "pro_plus", "individual_pro_plus":
		return "Pro+"
	case "business":
		return "Business"
	case "enterprise":
		return "Enterprise"
	}
	words := strings.FieldsFunc(strings.ToLower(raw), func(r rune) bool {
		return r == '_' || r == '-' || r == ' '
	})
	for i, word := range words {
		if word != "" {
			words[i] = strings.ToUpper(word[:1]) + word[1:]
		}
	}
	return strings.Join(words, " ")
}

func copilotGitHubToken(metadata map[string]any) string {
	for _, key := range []string{"refresh_token", "github_token"} {
		if token := metadataString(metadata, key); token != "" {
			return token
		}
	}
	if nested, ok := objectField(metadata, "token"); ok {
		for _, key := range []string{"refresh_token", "github_token"} {
			if token := metadataString(nested, key); token != "" {
				return token
			}
		}
	}
	return ""
}

func (copilotSubscription) AccountUsage(ctx context.Context, record *coreauth.Auth) (AccountUsage, error) {
	return fetchCopilotLimitsAt(ctx, record.Metadata, copilotLimitsURL, nil)
}

func fetchCopilotLimitsAt(ctx context.Context, metadata map[string]any, endpoint string, client *http.Client) (AccountUsage, error) {
	token := copilotGitHubToken(metadata)
	if token == "" {
		return AccountUsage{}, NewAppError(ErrCodeQuotaNoToken, "缺少 GitHub Copilot 授权令牌", "", map[string]string{"provider": "GitHub Copilot"})
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return AccountUsage{}, err
	}
	// GitHub's /copilot_internal/user accepts the GitHub OAuth token using the `token` scheme.
	req.Header.Set("Authorization", "token "+token)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Editor-Version", "vscode/1.96.2")
	req.Header.Set("Editor-Plugin-Version", "copilot-chat/0.26.7")
	req.Header.Set("User-Agent", "GitHubCopilotChat/0.26.7")
	req.Header.Set("X-Github-Api-Version", "2025-04-01")

	var body []byte
	if client == nil {
		body, err = doLimits(req)
	} else {
		resp, doErr := client.Do(req)
		if doErr != nil {
			return AccountUsage{}, WrapAppError(ErrCodeQuotaUnavailable, "额度暂时读不到", "", nil, doErr)
		}
		defer resp.Body.Close()
		body, err = io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		if err != nil {
			return AccountUsage{}, WrapAppError(ErrCodeQuotaUnavailable, "额度暂时读不到", "", nil, err)
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return AccountUsage{}, quotaStatusError(resp.StatusCode)
		}
	}
	if err != nil {
		return AccountUsage{}, err
	}
	return parseCopilotLimits(body)
}

func parseCopilotResetDate(candidates ...string) string {
	for _, raw := range candidates {
		text := strings.TrimSpace(raw)
		if text == "" {
			continue
		}
		if parsed, err := time.Parse(time.RFC3339Nano, text); err == nil {
			return parsed.UTC().Format(time.RFC3339)
		}
		if parsed, err := time.Parse("2006-01-02", text); err == nil {
			return parsed.UTC().Format(time.RFC3339)
		}
	}
	return ""
}

func copilotSnapshotUsed(s *copilotQuotaSnapshot) (float64, bool) {
	if s == nil || s.Unlimited {
		return 0, false
	}
	if s.Entitlement != nil && (*s.Entitlement == -1 || *s.Entitlement == 0) {
		return 0, false
	}
	if s.Remaining != nil && *s.Remaining == -1 {
		return 0, false
	}
	if s.PercentRemaining != nil && !math.IsNaN(*s.PercentRemaining) && !math.IsInf(*s.PercentRemaining, 0) {
		return clampPercent(100 - *s.PercentRemaining), true
	}
	if s.Entitlement != nil && *s.Entitlement > 0 && s.Remaining != nil {
		rem := math.Max(0, *s.Remaining)
		return clampPercent(100 - (rem / *s.Entitlement)*100), true
	}
	return 0, false
}

func copilotHasContradictoryZeroUsage(s *copilotQuotaSnapshot) bool {
	if s == nil {
		return false
	}
	hasOverage := s.OverageCount != nil && *s.OverageCount > 0
	zeroCredits := s.CreditsUsed != nil && *s.CreditsUsed == 0
	fullPercent := s.PercentRemaining != nil && *s.PercentRemaining >= 100
	return hasOverage && zeroCredits && fullPercent
}

func parseCopilotLimits(body []byte) (AccountUsage, error) {
	var payload copilotUserResponse
	if err := json.Unmarshal(body, &payload); err != nil {
		return AccountUsage{}, NewAppError(ErrCodeQuotaParseFailed, "额度数据格式无法识别", "", nil)
	}
	if strings.EqualFold(strings.TrimSpace(payload.AccessTypeSKU), "subscription_ended") {
		return AccountUsage{}, NewAppError(ErrCodeSubscriptionExpired, "Copilot 订阅已过期", "", map[string]string{"provider": "GitHub Copilot"})
	}

	resetsAt := parseCopilotResetDate(
		payload.QuotaResetDateUTC,
		payload.QuotaResetDate,
		payload.LimitedUserResetDate,
	)
	plan := copilotPlanName(payload.CopilotPlan)

	var windows []UsageWindow
	var extra *UsageExtra
	hasUnlimited := false

	var premiumSnap, chatSnap, completionsSnap *copilotQuotaSnapshot
	if payload.QuotaSnapshots != nil {
		premiumSnap = payload.QuotaSnapshots.PremiumInteractions
		chatSnap = payload.QuotaSnapshots.Chat
		completionsSnap = payload.QuotaSnapshots.Completions
		if (premiumSnap != nil && premiumSnap.Unlimited) ||
			(chatSnap != nil && chatSnap.Unlimited) ||
			(completionsSnap != nil && completionsSnap.Unlimited) {
			hasUnlimited = true
		}
	}

	premiumContradictory := payload.TokenBasedBilling && copilotHasContradictoryZeroUsage(premiumSnap)
	if !premiumContradictory {
		if used, ok := copilotSnapshotUsed(premiumSnap); ok {
			windows = append(windows, UsageWindow{
				Kind:            "copilot_premium",
				Used:            used,
				ResetsAt:        resetsAt,
				DurationSeconds: copilotMonthlyWindow,
			})
		}
	}
	if used, ok := copilotSnapshotUsed(chatSnap); ok {
		windows = append(windows, UsageWindow{
			Kind:            "copilot_chat",
			Used:            used,
			ResetsAt:        resetsAt,
			DurationSeconds: copilotMonthlyWindow,
		})
	}
	if used, ok := copilotSnapshotUsed(completionsSnap); ok {
		windows = append(windows, UsageWindow{
			Kind:            "copilot_completions",
			Used:            used,
			ResetsAt:        resetsAt,
			DurationSeconds: copilotMonthlyWindow,
		})
	}

	// Copilot Free fallback: monthly_quotas + limited_user_quotas when quota_snapshots are absent/empty.
	if len(windows) == 0 && payload.MonthlyQuotas != nil && payload.LimitedUserQuotas != nil {
		if payload.MonthlyQuotas.Chat != nil && *payload.MonthlyQuotas.Chat > 0 && payload.LimitedUserQuotas.Chat != nil {
			rem := math.Max(0, *payload.LimitedUserQuotas.Chat)
			windows = append(windows, UsageWindow{
				Kind:            "copilot_chat",
				Used:            clampPercent(100 - (rem / *payload.MonthlyQuotas.Chat)*100),
				ResetsAt:        resetsAt,
				DurationSeconds: copilotMonthlyWindow,
			})
		}
		if payload.MonthlyQuotas.Completions != nil && *payload.MonthlyQuotas.Completions > 0 && payload.LimitedUserQuotas.Completions != nil {
			rem := math.Max(0, *payload.LimitedUserQuotas.Completions)
			windows = append(windows, UsageWindow{
				Kind:            "copilot_completions",
				Used:            clampPercent(100 - (rem / *payload.MonthlyQuotas.Completions)*100),
				ResetsAt:        resetsAt,
				DurationSeconds: copilotMonthlyWindow,
			})
		}
	}

	if premiumSnap != nil && !premiumContradictory {
		if premiumSnap.OveragePermitted && premiumSnap.OverageCount != nil && *premiumSnap.OverageCount > 0 {
			extra = &UsageExtra{Amount: *premiumSnap.OverageCount, Currency: "credits", Kind: "used"}
		} else if payload.TokenBasedBilling && premiumSnap.CreditsUsed != nil && *premiumSnap.CreditsUsed > 0 {
			extra = &UsageExtra{Amount: *premiumSnap.CreditsUsed, Currency: "credits", Kind: "used"}
		}
	}

	if len(windows) == 0 && extra == nil && !payload.TokenBasedBilling && !hasUnlimited {
		return AccountUsage{}, NewAppError(ErrCodeQuotaNoWindows, "额度响应里没有可用的窗口", "", nil)
	}

	return AccountUsage{
		Plan:    plan,
		Windows: windows,
		Extra:   extra,
	}, nil
}
