package desktop

import (
	"crypto/sha256"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/config"
)

func newTestRuntimeWithCatalog(t *testing.T, catalogSrv *httptest.Server) *Runtime {
	t.Helper()
	root := t.TempDir()
	paths := Paths{
		Root:   root,
		Config: filepath.Join(root, "config.yaml"),
		Auth:   filepath.Join(root, "auths"),
	}
	if err := Ensure(paths); err != nil {
		t.Fatalf("Ensure failed: %v", err)
	}
	cat := paths.newModelsCatalog(filepath.Join(root, modelsCatalogCacheFilename))
	if catalogSrv != nil {
		cat.sourceURL = catalogSrv.URL
		cat.client = catalogSrv.Client()
	}
	return &Runtime{
		paths:   paths,
		catalog: cat,
		emit:    func(string, any) {},
	}
}

func stubKeyValidation(t *testing.T, endpoint string) {
	oldOpenCode, oldCommand := openCodeGoUsageURL, commandCodeCreditsURL
	openCodeGoUsageURL, commandCodeCreditsURL = endpoint, endpoint
	t.Cleanup(func() { openCodeGoUsageURL, commandCodeCreditsURL = oldOpenCode, oldCommand })
}

func TestKeyPlansOnlyProbeModelsAfterNonAuthFailures(t *testing.T) {
	for _, id := range []string{pageOpenCodeGo, pageCommandCode} {
		t.Run(id, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, req *http.Request) {
				if id == pageCommandCode && req.UserAgent() != "cli" {
					t.Errorf("%s: unexpected user agent %q", req.URL.Path, req.UserAgent())
				}
				switch req.Header.Get("Authorization") {
				case "Bearer denied":
					if req.URL.Path != "/usage" {
						t.Error("retried a rejected credential")
					}
					writer.WriteHeader(http.StatusForbidden)
				case "Bearer accepted":
					if req.URL.Path == "/v1/models" {
						writer.Write([]byte(`{"data":[{"id":"test"}]}`))
						return
					}
					writer.WriteHeader(http.StatusNotFound)
				default:
					t.Error("missing bearer token")
				}
			}))
			defer server.Close()
			stubKeyValidation(t, server.URL+"/usage")
			plan := defaultRegistry.byID[id].keyPlan
			catalog := CatalogProvider{API: server.URL + "/v1/"}
			if err := plan.ValidateKey(t.Context(), server.Client(), "denied", catalog); err == nil || !strings.Contains(err.Error(), "403") {
				t.Fatalf("expected rejection, got %v", err)
			}
			if err := plan.ValidateKey(t.Context(), server.Client(), "accepted", catalog); err != nil {
				t.Fatalf("models fallback: %v", err)
			}
		})
	}
}

func TestAPISourcesLifecycleAndConfigPreservation(t *testing.T) {
	catalogSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(sampleModelsDevJSON))
	}))
	defer catalogSrv.Close()

	customSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "Bearer sk-custom-secret-123456" {
			_, _ = w.Write([]byte(`{"data":[{"id":"deepseek-r1"},{"id":"qwen-max"}]}`))
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer customSrv.Close()

	rt := newTestRuntimeWithCatalog(t, catalogSrv)
	rt.httpClient = customSrv.Client()
	stubKeyValidation(t, catalogSrv.URL)

	// Pre-populate a manual OpenAI-compatible entry in config.yaml to verify preservation.
	if err := rt.edit(func(cfg *config.Config) error {
		cfg.OpenAICompatibility = append(cfg.OpenAICompatibility, config.OpenAICompatibility{
			Name:          "manual-user-provider",
			BaseURL:       "https://manual.example.com/v1",
			APIKeyEntries: []config.OpenAICompatibilityAPIKey{{APIKey: "sk-manual"}},
			Models:        []config.OpenAICompatibilityModel{{Name: "m1", Alias: "m1"}},
		})
		return nil
	}); err != nil {
		t.Fatalf("seed manual config failed: %v", err)
	}

	before := sha256.Sum256(sourceBytes(t, rt.paths.Config))
	// 1. Add custom source.
	customDTO, err := rt.AddCustomSource("sk-custom-secret-123456", customSrv.URL)
	if err != nil {
		t.Fatalf("AddCustomSource failed: %v", err)
	}
	if customDTO.Protocol != protocolOpenAI || customDTO.ModelCount != 2 {
		t.Fatalf("unexpected custom DTO: %+v", customDTO)
	}
	if strings.Contains(customDTO.KeyMask, "secret") || strings.Contains(customDTO.Label, "secret") {
		t.Fatalf("plaintext key leaked in DTO: %+v", customDTO)
	}

	// 2. Add OpenCode Go (multi-protocol: OpenAI + Anthropic + Gemini).
	ocDTO, err := rt.AddCatalogSource(pageOpenCodeGo, "oc_live_1234567890abcd")
	if err != nil {
		t.Fatalf("AddCatalogSource(opencode-go) failed: %v", err)
	}
	if ocDTO.Protocol != protocolMulti || ocDTO.ModelCount != 3 {
		t.Fatalf("unexpected opencode-go DTO: %+v", ocDTO)
	}

	// 3. Add Command Code Goat (multi-protocol: OpenAI + Anthropic).
	ccDTO, err := rt.AddCatalogSource(pageCommandCode, "cmd_live_9876543210wxyz")
	if err != nil {
		t.Fatalf("AddCatalogSource(commandcode) failed: %v", err)
	}
	if ccDTO.Protocol != protocolMulti || ccDTO.ModelCount != 2 {
		t.Fatalf("unexpected commandcode DTO: %+v", ccDTO)
	}

	if sha256.Sum256(sourceBytes(t, rt.paths.Config)) != before {
		t.Fatal("manual or catalog source rewrote config.yaml")
	}
	// 4. Verify Home() reports credentials and SaveService preserves all entries.
	home, err := rt.Home()
	if err != nil || !home.HasCredentials {
		t.Fatalf("expected Home().HasCredentials=true, got %+v, err=%v", home, err)
	}
	svc, err := rt.ServiceSettings()
	if err != nil {
		t.Fatalf("ServiceSettings failed: %v", err)
	}
	svc.Debug = true
	if err := rt.SaveService(svc); err != nil {
		t.Fatalf("SaveService failed: %v", err)
	}

	_, cfg, err := rt.projectLocked()
	if err != nil {
		t.Fatalf("loadConfig failed: %v", err)
	}
	// Expect manual + custom + opencode-go + commandcode = 4 OpenAI entries, 2 Claude entries, 1 Gemini entry.
	if len(cfg.OpenAICompatibility) != 4 {
		t.Fatalf("expected 4 OpenAICompatibility entries, got %d", len(cfg.OpenAICompatibility))
	}
	if len(cfg.ClaudeKey) != 2 {
		t.Fatalf("expected 2 ClaudeKey entries, got %d", len(cfg.ClaudeKey))
	}
	if len(cfg.GeminiKey) != 1 {
		t.Fatalf("expected 1 GeminiKey entry, got %d", len(cfg.GeminiKey))
	}

	// 5. Delete all 3 managed sources; manual entry must survive.
	for _, id := range []string{customDTO.ID, ocDTO.ID, ccDTO.ID} {
		if err := rt.DeleteAPISource(id); err != nil {
			t.Fatalf("DeleteAPISource(%s) failed: %v", id, err)
		}
	}
	cfgAfter, err := loadConfig(rt.paths.Config)
	if err != nil {
		t.Fatalf("loadConfig after delete failed: %v", err)
	}
	if len(cfgAfter.OpenAICompatibility) != 1 || cfgAfter.OpenAICompatibility[0].Name != "manual-user-provider" {
		t.Fatalf("expected manual entry preserved, got %+v", cfgAfter.OpenAICompatibility)
	}
	if len(cfgAfter.ClaudeKey) != 0 || len(cfgAfter.GeminiKey) != 0 {
		t.Fatalf("expected managed Claude/Gemini entries removed, got claude=%d gemini=%d", len(cfgAfter.ClaudeKey), len(cfgAfter.GeminiKey))
	}
}

func TestOpenCodeGoAndCommandCodeUsageParsingAndIsolation(t *testing.T) {
	// Test OpenCode Go parsing (including missing windows -> no fake zeros).
	ocUsage, err := parseOpenCodeGoUsage([]byte(`{
		"usage": {
			"rolling": { "status": "ok", "percent": 15, "resetsAt": "2026-12-20T15:00:00Z" },
			"weekly": { "status": "ok", "percent": 42, "resetsAt": "2026-12-21T00:00:00Z" }
		}
	}`))
	if err != nil {
		t.Fatalf("parseOpenCodeGoUsage failed: %v", err)
	}
	if ocUsage.Plan != "Go" || len(ocUsage.Windows) != 2 {
		t.Fatalf("unexpected OpenCode Go usage: %+v", ocUsage)
	}
	if ocUsage.Windows[0].Kind != "5h" || ocUsage.Windows[0].Used != 15 {
		t.Fatalf("unexpected 5h window: %+v", ocUsage.Windows[0])
	}
	if ocUsage.Windows[1].Kind != "weekly" || ocUsage.Windows[1].Used != 42 {
		t.Fatalf("unexpected weekly window: %+v", ocUsage.Windows[1])
	}

	// Empty object -> 0 windows, no fake zero window.
	ocEmpty, err := parseOpenCodeGoUsage([]byte(`{"usage":{}}`))
	if err != nil {
		t.Fatalf("parseOpenCodeGoUsage empty failed: %v", err)
	}
	if len(ocEmpty.Windows) != 0 {
		t.Fatalf("expected 0 windows for empty response, got %+v", ocEmpty.Windows)
	}

	// Test Command Code Goat credits + subscriptions parsing + per-account failure isolation.
	usageSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.UserAgent(); got != "cli" {
			t.Errorf("%s: expected User-Agent 'cli', got %q", r.URL.Path, got)
		}
		if r.Header.Get("Authorization") == "Bearer cmd_fail_key" {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		switch r.URL.Path {
		case "/alpha/billing/credits":
			_, _ = w.Write([]byte(`{
				"credits": { "monthlyCredits": 0, "purchasedCredits": 12.5, "freeCredits": 0 },
				"windowLimits": {
					"limited": true,
					"fiveHour": { "used": 7, "cap": 14, "exceeded": false, "resetAt": 1797724800 },
					"weekly": { "used": 35, "cap": 100, "exceeded": false, "resetAt": 1798243200 }
				}
			}`))
		case "/alpha/billing/subscriptions":
			_, _ = w.Write([]byte(`{"subscriptions":[{"planId":"individual-goat","status":"active"}]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer usageSrv.Close()

	prevCredits := commandCodeCreditsURL
	prevSubs := commandCodeSubscriptionsURL
	commandCodeCreditsURL = usageSrv.URL + "/alpha/billing/credits"
	commandCodeSubscriptionsURL = usageSrv.URL + "/alpha/billing/subscriptions"
	defer func() {
		commandCodeCreditsURL = prevCredits
		commandCodeSubscriptionsURL = prevSubs
	}()

	catalogSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(sampleModelsDevJSON))
	}))
	defer catalogSrv.Close()

	rt := newTestRuntimeWithCatalog(t, catalogSrv)
	commandCodeCreditsURL = catalogSrv.URL

	okSrc, err := rt.AddCatalogSource(pageCommandCode, "cmd_ok_key_123456")
	if err != nil {
		t.Fatalf("add ok source failed: %v", err)
	}
	failSrc, err := rt.AddCatalogSource(pageCommandCode, "cmd_fail_key")
	if err != nil {
		t.Fatalf("add fail source failed: %v", err)
	}

	commandCodeCreditsURL = usageSrv.URL + "/alpha/billing/credits"
	items, err := rt.AccountUsage(pageCommandCode)
	if err != nil {
		t.Fatalf("AccountUsage(commandcode) should not fail whole page: %v", err)
	}
	if len(items) != 2 {
		t.Fatalf("expected 2 usage items, got %d", len(items))
	}

	byID := map[string]AccountUsage{}
	for _, it := range items {
		byID[it.ID] = it
	}
	okUsage := byID[okSrc.ID]
	if okUsage.Error != "" || okUsage.Plan != "GOAT" || len(okUsage.Windows) != 2 {
		t.Fatalf("unexpected ok usage: %+v", okUsage)
	}
	if okUsage.Windows[0].Kind != "5h" || okUsage.Windows[0].Used != 50 {
		t.Fatalf("unexpected 5h window: %+v", okUsage.Windows[0])
	}
	if okUsage.Extra == nil || okUsage.Extra.Amount != 12.5 || okUsage.Extra.Currency != "credits" {
		t.Fatalf("unexpected extra credits: %+v", okUsage.Extra)
	}

	failUsage := byID[failSrc.ID]
	if failUsage.Error == "" {
		t.Fatalf("expected error on failed account, got none: %+v", failUsage)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func TestAddAndRefreshTemplateSourceProbeAndCatalogFallback(t *testing.T) {
	catalogSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(sampleTemplateModelsDevJSON))
	}))
	defer catalogSrv.Close()

	rt := newTestRuntimeWithCatalog(t, catalogSrv)
	var deepSeekProbedModels []string
	deepSeekProbedModels = []string{"deepseek-chat", "deepseek-reasoner"}

	rt.httpClient = &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			rec := httptest.NewRecorder()
			switch req.URL.Host {
			case "api.deepseek.com":
				auth := req.Header.Get("Authorization")
				if auth != "Bearer ds-valid-key-123456" && auth != "Bearer ds-second-key-987654" {
					rec.WriteHeader(http.StatusUnauthorized)
				} else if req.URL.Path == "/v1/models" || req.URL.Path == "/models" {
					var items []string
					for _, m := range deepSeekProbedModels {
						items = append(items, `{"id":"`+m+`"}`)
					}
					rec.WriteHeader(http.StatusOK)
					_, _ = rec.WriteString(`{"data":[` + strings.Join(items, ",") + `]}`)
				} else {
					rec.WriteHeader(http.StatusNotFound)
				}
			case "api.minimax.cn":
				// Simulate an Anthropic-only upstream that does not expose /v1/models (returns 404).
				rec.WriteHeader(http.StatusNotFound)
			case "api.alpha.example":
				// Simulate completely unreachable host.
				return nil, http.ErrHandlerTimeout
			default:
				rec.WriteHeader(http.StatusNotFound)
			}
			return rec.Result(), nil
		}),
	}

	before := sha256.Sum256(sourceBytes(t, rt.paths.Config))
	// 1. 401 auth failure must be rejected (no silent fallback).
	if _, err := rt.AddTemplateSource("deepseek", "ds-bad-key"); err == nil || !strings.Contains(err.Error(), "401") {
		t.Fatalf("expected 401 error for bad DeepSeek key, got %v", err)
	}

	// 2. Unreachable host must be rejected (no silent fallback).
	if _, err := rt.AddTemplateSource("alpha-ai", "alpha-key-123456"); err == nil {
		t.Fatalf("expected unreachable error for alpha-ai, got nil")
	}

	// 3. Probe succeeds -> uses probed models and enriches metadata from models.dev.
	dsDTO, err := rt.AddTemplateSource("deepseek", "ds-valid-key-123456")
	if err != nil {
		t.Fatalf("AddTemplateSource(deepseek) failed: %v", err)
	}
	if dsDTO.Label != "DeepSeek" || dsDTO.TemplateID != "deepseek" || dsDTO.ModelCount != 2 {
		t.Fatalf("unexpected DeepSeek DTO: %+v", dsDTO)
	}

	// Duplicate same template + same key rejected; different key allowed.
	if _, err := rt.AddTemplateSource("deepseek", "ds-valid-key-123456"); err == nil {
		t.Fatalf("expected duplicate rejection for same template + key")
	}
	dsDTO2, err := rt.AddTemplateSource("deepseek", "ds-second-key-987654")
	if err != nil {
		t.Fatalf("expected second key for same template to succeed, got %v", err)
	}

	_, cfg, err := rt.projectLocked()
	if err != nil {
		t.Fatalf("loadConfig failed: %v", err)
	}
	var foundEnriched bool
	for _, entry := range cfg.OpenAICompatibility {
		for _, m := range entry.Models {
			if m.Name == "deepseek-chat" && m.DisplayName == "DeepSeek Chat" && m.MaxContextLength == 128000 {
				foundEnriched = true
			}
		}
	}
	if !foundEnriched {
		t.Fatalf("expected deepseek-chat metadata enriched from models.dev, got %+v", cfg.OpenAICompatibility)
	}

	// 4. Server responds 404 on /models -> falls back to models.dev Anthropic catalog.
	mmDTO, err := rt.AddTemplateSource("minimax-cn", "mm-valid-key-123456")
	if err != nil {
		t.Fatalf("AddTemplateSource(minimax-cn) fallback failed: %v", err)
	}
	if mmDTO.Label != "MiniMax (minimax.cn)" || mmDTO.Protocol != protocolAnthropic || mmDTO.ModelCount != 1 {
		t.Fatalf("unexpected MiniMax DTO: %+v", mmDTO)
	}
	_, cfg, err = rt.projectLocked()
	if err != nil {
		t.Fatalf("loadConfig after minimax failed: %v", err)
	}
	if len(cfg.ClaudeKey) != 1 || cfg.ClaudeKey[0].BaseURL != "https://api.minimax.cn/anthropic" {
		t.Fatalf("expected stripped /v1 ClaudeKey base URL, got %+v", cfg.ClaudeKey)
	}

	// 5. Refresh template card updates models cleanly.
	deepSeekProbedModels = []string{"deepseek-chat"}
	refreshed, err := rt.RefreshAPISource(dsDTO.ID)
	if err != nil {
		t.Fatalf("RefreshAPISource(deepseek) failed: %v", err)
	}
	if refreshed.ModelCount != 1 || refreshed.Label != "DeepSeek" {
		t.Fatalf("unexpected refreshed DeepSeek DTO: %+v", refreshed)
	}

	// Cleanup both cards.
	for _, id := range []string{dsDTO.ID, dsDTO2.ID, mmDTO.ID} {
		if err := rt.DeleteAPISource(id); err != nil {
			t.Fatalf("DeleteAPISource(%s) failed: %v", id, err)
		}
	}
	if sha256.Sum256(sourceBytes(t, rt.paths.Config)) != before {
		t.Fatal("template mutations rewrote config.yaml")
	}
}

func TestManagedDirectoryKeepsKeySubscriptionsSeparate(t *testing.T) {
	catalog := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(sampleModelsDevJSON))
	}))
	defer catalog.Close()
	rt := newTestRuntimeWithCatalog(t, catalog)
	stubKeyValidation(t, catalog.URL)
	first, err := rt.AddCatalogSource(pageOpenCodeGo, "example-secret-first")
	if err != nil {
		t.Fatal(err)
	}
	second, err := rt.AddCatalogSource(pageOpenCodeGo, "example-secret-second")
	if err != nil {
		t.Fatal(err)
	}
	goat, err := rt.AddCatalogSource(pageCommandCode, "example-secret-third")
	if err != nil {
		t.Fatal(err)
	}
	if first.ID == second.ID {
		t.Fatal("second key replaced the first")
	}
	rows, err := rt.APISources("all")
	if err != nil || len(rows) != 3 {
		t.Fatalf("directory = %+v, %v", rows, err)
	}
	for _, row := range rows {
		if strings.Contains(row.Label+row.KeyMask, "secret") {
			t.Fatal("unmasked key in source directory")
		}
	}
	for _, id := range []string{first.ID, goat.ID} {
		if err := rt.DeleteAPISource(id); err != nil {
			t.Fatal(err)
		}
	}
	rows, err = rt.APISources("all")
	if err != nil || len(rows) != 1 || rows[0].ID != second.ID || rows[0].Page != pageOpenCodeGo {
		t.Fatalf("expected second subscription only, got %+v, %v", rows, err)
	}
	home, err := rt.Home()
	if err != nil || !home.HasCredentials {
		t.Fatalf("remaining key missing from home: %v", err)
	}
	if err := rt.DeleteAPISource(second.ID); err != nil {
		t.Fatal(err)
	}
	home, err = rt.Home()
	if err != nil || home.HasCredentials || len(home.ClientKeys) == 0 {
		t.Fatalf("last key did not restore first-use state: %v", err)
	}
}
