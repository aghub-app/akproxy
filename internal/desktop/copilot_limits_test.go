package desktop

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestParseCopilotLimitsProWithPremiumAndUnlimitedChat(t *testing.T) {
	body := []byte(`{
		"copilot_plan": "individual",
		"quota_reset_date_utc": "2026-02-01T00:00:00Z",
		"quota_snapshots": {
			"premium_interactions": {
				"entitlement": 300,
				"remaining": 225,
				"percent_remaining": 75,
				"unlimited": false,
				"overage_permitted": true,
				"overage_count": 0
			},
			"chat": {
				"entitlement": 0,
				"remaining": 0,
				"percent_remaining": 100,
				"unlimited": true
			},
			"completions": {
				"entitlement": -1,
				"remaining": -1,
				"unlimited": true
			}
		}
	}`)
	got, err := parseCopilotLimits(body)
	if err != nil {
		t.Fatalf("parseCopilotLimits failed: %v", err)
	}
	if got.Plan != "Pro" {
		t.Fatalf("Plan = %q, want Pro", got.Plan)
	}
	if len(got.Windows) != 1 {
		t.Fatalf("len(Windows) = %d, want 1 (%+v)", len(got.Windows), got.Windows)
	}
	w := got.Windows[0]
	if w.Kind != "copilot_premium" || w.Used != 25 || w.ResetsAt != "2026-02-01T00:00:00Z" || w.DurationSeconds != copilotMonthlyWindow {
		t.Fatalf("unexpected window: %+v", w)
	}
	if got.Extra != nil {
		t.Fatalf("Extra = %+v, want nil when overage_count is 0", got.Extra)
	}
}

func TestParseCopilotLimitsFreeFallbackAndDateOnlyReset(t *testing.T) {
	body := []byte(`{
		"copilot_plan": "free_limited_user",
		"limited_user_reset_date": "2026-03-01",
		"monthly_quotas": {"chat": 50, "completions": 2000},
		"limited_user_quotas": {"chat": 20, "completions": 1500}
	}`)
	got, err := parseCopilotLimits(body)
	if err != nil {
		t.Fatalf("parseCopilotLimits failed: %v", err)
	}
	if got.Plan != "免费版" {
		t.Fatalf("Plan = %q, want 免费版", got.Plan)
	}
	if len(got.Windows) != 2 {
		t.Fatalf("len(Windows) = %d, want 2 (%+v)", len(got.Windows), got.Windows)
	}
	if got.Windows[0].Kind != "copilot_chat" || got.Windows[0].Used != 60 || got.Windows[0].ResetsAt != "2026-03-01T00:00:00Z" {
		t.Fatalf("unexpected chat window: %+v", got.Windows[0])
	}
	if got.Windows[1].Kind != "copilot_completions" || got.Windows[1].Used != 25 {
		t.Fatalf("unexpected completions window: %+v", got.Windows[1])
	}
}

func TestParseCopilotLimitsOverageAndSubscriptionEnded(t *testing.T) {
	overageBody := []byte(`{
		"copilot_plan": "pro_plus",
		"quota_reset_date": "2026-04-01",
		"quota_snapshots": {
			"premium_interactions": {
				"entitlement": 1500,
				"remaining": 0,
				"percent_remaining": 0,
				"overage_permitted": true,
				"overage_count": 12.5
			}
		}
	}`)
	got, err := parseCopilotLimits(overageBody)
	if err != nil {
		t.Fatalf("parseCopilotLimits failed: %v", err)
	}
	if got.Plan != "Pro+" || got.Extra == nil || got.Extra.Amount != 12.5 || got.Extra.Currency != "credits" {
		t.Fatalf("unexpected overage result: %+v", got)
	}

	endedBody := []byte(`{"copilot_plan":"individual","access_type_sku":"subscription_ended"}`)
	if _, err := parseCopilotLimits(endedBody); err == nil {
		t.Fatal("expected error for subscription_ended")
	}
}

func TestFetchCopilotLimitsUsesRefreshTokenAndIDEHeaders(t *testing.T) {
	var authHeader, editorHeader, apiVersion string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authHeader = r.Header.Get("Authorization")
		editorHeader = r.Header.Get("Editor-Version")
		apiVersion = r.Header.Get("X-Github-Api-Version")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"copilot_plan": "business",
			"quota_reset_date_utc": "2026-05-01T00:00:00Z",
			"quota_snapshots": {
				"premium_interactions": {"entitlement": 300, "remaining": 150, "percent_remaining": 50}
			}
		}`))
	}))
	defer srv.Close()

	got, err := fetchCopilotLimitsAt(
		context.Background(),
		map[string]any{
			"access_token":  "tid=short-lived-session",
			"refresh_token": "ghu_real_oauth_token",
		},
		srv.URL,
		srv.Client(),
	)
	if err != nil {
		t.Fatalf("fetchCopilotLimitsAt failed: %v", err)
	}
	if authHeader != "token ghu_real_oauth_token" {
		t.Fatalf("Authorization = %q, want token ghu_real_oauth_token", authHeader)
	}
	if editorHeader == "" || apiVersion == "" {
		t.Fatalf("missing IDE headers: Editor-Version=%q X-Github-Api-Version=%q", editorHeader, apiVersion)
	}
	if got.Plan != "Business" || len(got.Windows) != 1 || got.Windows[0].Used != 50 {
		t.Fatalf("unexpected usage: %+v", got)
	}
}
