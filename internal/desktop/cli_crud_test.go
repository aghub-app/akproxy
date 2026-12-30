package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/auth"
	coreauth "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/config"
)

func TestWithOfflineWriteLockGates(t *testing.T) {
	// 1. Uninitialized custom root (allowDefaultAutoInit=false) -> ErrProfileNotInitialized with ZERO files created.
	customRoot := filepath.Join(t.TempDir(), "custom-empty")
	customPaths := ResolveDir(customRoot)
	called := false
	err := WithOfflineWriteLock(context.Background(), customPaths, false, func() error {
		called = true
		return nil
	})
	if !errors.Is(err, ErrProfileNotInitialized) || called {
		t.Fatalf("uninitialized custom root = (%v, called=%v), want ErrProfileNotInitialized", err, called)
	}
	if _, statErr := os.Stat(customRoot); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("uninitialized custom root was created on disk: %v", statErr)
	}

	// 2. Uninitialized default root (allowDefaultAutoInit=true) -> auto-initializes with ownershipProtocol >= 1.
	defaultPaths := ResolveDir(filepath.Join(t.TempDir(), "default-root"))
	err = WithOfflineWriteLock(context.Background(), defaultPaths, true, func() error {
		called = true
		return nil
	})
	if err != nil || !called {
		t.Fatalf("default auto-init = (%v, called=%v)", err, called)
	}
	if proto, err := ReadOwnershipProtocol(defaultPaths); err != nil || proto < OwnershipProtocolVersion {
		t.Fatalf("ownership protocol after auto-init = (%d, %v)", proto, err)
	}

	// 3. Legacy profile (initialized config.yaml, missing profile.json) -> ErrProfileMigrationRequired, zero writes.
	legacyPaths := ResolveDir(t.TempDir())
	if err := Ensure(legacyPaths); err != nil {
		t.Fatal(err)
	}
	called = false
	err = WithOfflineWriteLock(context.Background(), legacyPaths, false, func() error {
		called = true
		return nil
	})
	if !errors.Is(err, ErrProfileMigrationRequired) || called {
		t.Fatalf("legacy profile = (%v, called=%v), want ErrProfileMigrationRequired", err, called)
	}
	if _, statErr := os.Stat(ProfileLockPath(legacyPaths.Root)); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("legacy profile rejection created lock file: %v", statErr)
	}
	if _, statErr := os.Stat(ProfileMetaPath(legacyPaths.Root)); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("legacy profile rejection created profile.json: %v", statErr)
	}

	// 4. Corrupt config.yaml -> ErrCodeConfigRead, zero writes.
	corruptPaths := ResolveDir(t.TempDir())
	if err := os.WriteFile(corruptPaths.Config, []byte("port: [corrupt"), 0o600); err != nil {
		t.Fatal(err)
	}
	err = WithOfflineWriteLock(context.Background(), corruptPaths, true, func() error {
		called = true
		return nil
	})
	var appErr *AppError
	if !errors.As(err, &appErr) || appErr.Code != ErrCodeConfigRead || called {
		t.Fatalf("corrupt config = (%#v, called=%v), want CONFIG_READ_FAILED", err, called)
	}

	// 5. Exclusive lock held by live host -> bounded 250ms wait -> ErrProfileLocked.
	livePaths := initMigratedTestProfile(t)
	heldLock, err := AcquireProfileLock(livePaths.Root)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = heldLock.Release() }()

	start := time.Now()
	err = WithOfflineWriteLock(context.Background(), livePaths, false, func() error {
		called = true
		return nil
	})
	elapsed := time.Since(start)
	if !errors.Is(err, ErrProfileLocked) || called {
		t.Fatalf("held lock = (%v, called=%v), want ErrProfileLocked", err, called)
	}
	if elapsed < 150*time.Millisecond || elapsed > 3*time.Second {
		t.Fatalf("lock wait elapsed = %v, expected ~250ms bounded wait", elapsed)
	}
}

func TestResolveStableClientKeyRules(t *testing.T) {
	k1 := "sk-111111111111111111111111111111111111111111111111"
	k2 := "sk-222222222222222222222222222222222222222222222222"
	h1 := clientKeyHash(k1)
	h2 := clientKeyHash(k2)
	meta := map[string]ClientKeyMeta{
		h1: {Label: "prod"},
		h2: {Label: "staging"},
	}
	keys := []string{k1, k2}

	// 6+ char sha256 prefix works with or without "sha256:".
	idx, id, err := ResolveStableClientKey(keys, meta, h1[:6])
	if err != nil || idx != 0 || id != h1[:8] {
		t.Fatalf("Resolve(6-char prefix) = (%d, %q, %v)", idx, id, err)
	}
	idx, id, err = ResolveStableClientKey(keys, meta, "sha256:"+strings.ToUpper(h2[:10]))
	if err != nil || idx != 1 || id != h2[:8] {
		t.Fatalf("Resolve(sha256: prefix) = (%d, %q, %v)", idx, id, err)
	}

	// Short (<6) sha256: prefix rejected.
	if _, _, err := ResolveStableClientKey(keys, meta, "sha256:"+h1[:5]); err == nil {
		t.Fatal("expected short sha256: prefix to be rejected")
	}

	// Unique label works.
	idx, id, err = ResolveStableClientKey(keys, meta, "staging")
	if err != nil || idx != 1 || id != h2[:8] {
		t.Fatalf("Resolve(label) = (%d, %q, %v)", idx, id, err)
	}

	// Mutable numeric indices MUST be rejected.
	for _, numRef := range []string{"1", "2", "0"} {
		if _, _, err := ResolveStableClientKey(keys, meta, numRef); !errors.Is(err, ErrNumericClientKeyRef) {
			t.Fatalf("Resolve(%q) err = %v, want ErrNumericClientKeyRef", numRef, err)
		}
	}

	// Duplicate label fails on ambiguity.
	dupMeta := map[string]ClientKeyMeta{
		h1: {Label: "shared"},
		h2: {Label: "shared"},
	}
	if _, _, err := ResolveStableClientKey(keys, dupMeta, "shared"); !errors.Is(err, ErrAmbiguousClientKeyRef) {
		t.Fatalf("Resolve(duplicate label) err = %v, want ErrAmbiguousClientKeyRef", err)
	}
}

func TestClientKeyCRUDOfflinePreservesCommentsAndLastKeyInvariant(t *testing.T) {
	paths := initMigratedTestProfile(t)

	// List masked by default (PlainKey empty), revealed only when reveal=true.
	masked, err := ListClientKeysReadOnly(paths, false)
	if err != nil || len(masked) != 1 || masked[0].PlainKey != "" || masked[0].ID == "" || masked[0].Index != 1 {
		t.Fatalf("ListClientKeysReadOnly(false) = %+v, %v", masked, err)
	}
	revealed, err := ListClientKeysReadOnly(paths, true)
	if err != nil || len(revealed) != 1 || !strings.HasPrefix(revealed[0].PlainKey, "sk-") {
		t.Fatalf("ListClientKeysReadOnly(true) = %+v, %v", revealed, err)
	}

	// Deleting the last key MUST fail with ErrCodeNoClientKeys.
	if _, err := DeleteClientKeyOffline(context.Background(), paths, false, masked[0].ID); err == nil {
		t.Fatal("expected deleting last key to fail")
	} else {
		var appErr *AppError
		if !errors.As(err, &appErr) || appErr.Code != ErrCodeNoClientKeys {
			t.Fatalf("delete last key err = %#v, want NO_CLIENT_KEYS", err)
		}
	}

	// Add key (auto-generated) with label.
	added, err := AddClientKeyOffline(context.Background(), paths, false, "", "ci-runner")
	if err != nil {
		t.Fatalf("AddClientKeyOffline() error = %v", err)
	}
	if !strings.HasPrefix(added.PlainKey, "sk-") || len(added.PlainKey) != 51 || added.Label != "ci-runner" || added.Index != 2 {
		t.Fatalf("added key = %+v", added)
	}

	// Label update by unique label, then clear by sha256 prefix.
	relabeled, err := LabelClientKeyOffline(context.Background(), paths, false, "ci-runner", "prod-runner", false)
	if err != nil || relabeled.Label != "prod-runner" || relabeled.PlainKey != "" {
		t.Fatalf("LabelClientKeyOffline(set) = %+v, %v", relabeled, err)
	}

	// Rotate preserves label and changes key value & ID.
	rotated, err := RotateClientKeyOffline(context.Background(), paths, false, "prod-runner")
	if err != nil {
		t.Fatalf("RotateClientKeyOffline() error = %v", err)
	}
	if rotated.PlainKey == "" || rotated.PlainKey == added.PlainKey || rotated.ID == added.ID || rotated.Label != "prod-runner" {
		t.Fatalf("rotated key = %+v (prev %+v)", rotated, added)
	}

	// Clear label using sha256 prefix.
	cleared, err := LabelClientKeyOffline(context.Background(), paths, false, "sha256:"+rotated.ID, "", true)
	if err != nil || cleared.Label != "" {
		t.Fatalf("LabelClientKeyOffline(clear) = %+v, %v", cleared, err)
	}

	// Delete the rotated key by ID; initial key remains.
	deleted, err := DeleteClientKeyOffline(context.Background(), paths, false, rotated.ID)
	if err != nil || deleted.ID != rotated.ID || deleted.PlainKey != "" {
		t.Fatalf("DeleteClientKeyOffline() = %+v, %v", deleted, err)
	}

	// Short (<16-rune) custom key must be masked completely opaquely across add/list/label/delete.
	shortAdded, err := AddClientKeyOffline(context.Background(), paths, false, "short-key-12", "short")
	if err != nil {
		t.Fatalf("AddClientKeyOffline(short) error = %v", err)
	}
	if shortAdded.KeyMask != "••••••••" || shortAdded.PlainKey != "short-key-12" {
		t.Fatalf("short added key = %+v, want opaque KeyMask", shortAdded)
	}
	shortList, err := ListClientKeysReadOnly(paths, false)
	if err != nil || len(shortList) != 2 || shortList[1].KeyMask != "••••••••" || shortList[1].PlainKey != "" {
		t.Fatalf("short listed key = %+v, %v, want opaque KeyMask and empty PlainKey", shortList, err)
	}
	shortLabeled, err := LabelClientKeyOffline(context.Background(), paths, false, shortAdded.ID, "short-v2", false)
	if err != nil || shortLabeled.KeyMask != "••••••••" || shortLabeled.PlainKey != "" {
		t.Fatalf("short labeled key = %+v, %v", shortLabeled, err)
	}
	shortDeleted, err := DeleteClientKeyOffline(context.Background(), paths, false, shortAdded.ID)
	if err != nil || shortDeleted.KeyMask != "••••••••" || shortDeleted.PlainKey != "" {
		t.Fatalf("short deleted key = %+v, %v", shortDeleted, err)
	}

	remaining, err := ListClientKeysReadOnly(paths, false)
	if err != nil || len(remaining) != 1 || remaining[0].ID != masked[0].ID {
		t.Fatalf("remaining keys = %+v, %v", remaining, err)
	}

	// Verify config.yaml header comment was preserved across add/rotate/delete.
	rawCfg, err := os.ReadFile(paths.Config)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(rawCfg), "# akproxy") {
		t.Fatalf("config.yaml comment lost after key CRUD:\n%s", string(rawCfg))
	}
}

func TestCustomSourcesCRUDOfflineAndReadOnly(t *testing.T) {
	paths := initMigratedTestProfile(t)

	// Local OpenAI-compatible mock upstream serving /v1/models.
	models := []string{"gpt-4.1-mini", "o4-mini"}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer sk-upstream-secret" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.URL.Path != "/v1/models" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		var data []map[string]string
		for _, m := range models {
			data = append(data, map[string]string{"id": m})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
	}))
	defer upstream.Close()

	// Add custom source offline (probes upstream before committing).
	src, err := AddCustomSourceOffline(context.Background(), paths, false, "sk-upstream-secret", upstream.URL)
	if err != nil {
		t.Fatalf("AddCustomSourceOffline() error = %v", err)
	}
	if src.ID == "" || src.Page != pageCustom || src.ModelCount != 2 || strings.Contains(src.KeyMask, "upstream-secret") {
		t.Fatalf("added source = %+v", src)
	}

	// List & search.
	all, err := ListCustomSourcesReadOnly(paths, "")
	if err != nil || len(all) != 1 || all[0].ID != src.ID {
		t.Fatalf("ListCustomSourcesReadOnly() = %+v, %v", all, err)
	}
	filtered, err := ListCustomSourcesReadOnly(paths, "no-such-host-match")
	if err != nil || len(filtered) != 0 {
		t.Fatalf("ListCustomSourcesReadOnly(filtered) = %+v, %v", filtered, err)
	}

	// Show snapshot is pure read-only (works even after upstream is mutated without hitting network).
	models = []string{"gpt-4.1-mini", "o4-mini", "gpt-5"}
	detail, err := ShowCustomSourceReadOnly(paths, src.ID)
	if err != nil || len(detail.Models) != 2 {
		t.Fatalf("ShowCustomSourceReadOnly() = %+v, %v (expected cached 2 models, zero probe)", detail, err)
	}

	// Refresh re-probes upstream and picks up the 3rd model.
	refreshed, err := RefreshCustomSourceOffline(context.Background(), paths, false, src.ID)
	if err != nil || refreshed.ModelCount != 3 {
		t.Fatalf("RefreshCustomSourceOffline() = %+v, %v", refreshed, err)
	}

	// Delete custom source.
	if err := DeleteCustomSourceOffline(context.Background(), paths, false, src.ID); err != nil {
		t.Fatalf("DeleteCustomSourceOffline() error = %v", err)
	}
	afterDel, err := ListCustomSourcesReadOnly(paths, "")
	if err != nil || len(afterDel) != 0 {
		t.Fatalf("sources after delete = %+v, %v", afterDel, err)
	}
}

func TestListProviderTemplatesReadOnlyZeroWrites(t *testing.T) {
	mockCatalog := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{
			"deepseek": {
				"id": "deepseek",
				"name": "DeepSeek",
				"api": "https://api.deepseek.com/v1",
				"npm": "@ai-sdk/openai-compatible",
				"models": {
					"deepseek-chat": {"id": "deepseek-chat", "name": "DeepSeek Chat"}
				}
			}
		}`))
	}))
	defer mockCatalog.Close()

	prev := offlineCatalogSourceURL
	offlineCatalogSourceURL = mockCatalog.URL
	t.Cleanup(func() { offlineCatalogSourceURL = prev })

	missingRoot := filepath.Join(t.TempDir(), "uninitialized-custom-root")
	missingPaths := ResolveDir(missingRoot)

	// Cold refresh on an uninitialized missing directory must succeed in-memory with ZERO disk writes.
	templates, err := ListProviderTemplatesReadOnly(context.Background(), missingPaths, true, "deep")
	if err != nil {
		t.Fatalf("ListProviderTemplatesReadOnly(refresh=true) error = %v", err)
	}
	if len(templates) != 1 || templates[0].ID != "deepseek" {
		t.Fatalf("templates = %+v, want [deepseek]", templates)
	}
	if _, statErr := os.Stat(missingRoot); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("ListProviderTemplatesReadOnly created missing dir %q: %v", missingRoot, statErr)
	}
}

func TestAccountsUnifiedListShowKeyPlanLoginReauthAndDelete(t *testing.T) {
	paths := initMigratedTestProfile(t)

	// Seed one Codex OAuth file and one legacy timestamp Kimi file.
	if err := os.WriteFile(filepath.Join(paths.Auth, "codex-alice.json"), []byte(`{"type":"codex","email":"alice@example.test"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(paths.Auth, "kimi-1735550000000.json"), []byte(`{"type":"kimi"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	// Seed cached catalog for opencode-go and mock usage validation endpoint.
	usageSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer sk-opencode-key" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{"plan":"Go","usage":{"rolling":{"percent":10}}}`))
	}))
	defer usageSrv.Close()
	prevUsageURL := openCodeGoUsageURL
	openCodeGoUsageURL = usageSrv.URL
	t.Cleanup(func() { openCodeGoUsageURL = prevUsageURL })

	cache := ModelsCatalogCache{
		FetchedAt:        time.Now().UTC().Format(time.RFC3339),
		TemplatesVersion: modelsCatalogTemplatesVersion,
		Providers: map[string]CatalogProvider{
			pageOpenCodeGo: {
				ID:   pageOpenCodeGo,
				Name: "OpenCode Go",
				API:  "https://opencode.ai/zen/go/v1",
				NPM:  "@ai-sdk/openai-compatible",
				Models: []CatalogModel{
					{ID: "glm-5", Name: "GLM-5"},
					{ID: "kimi-k2.5", Name: "Kimi K2.5"},
				},
			},
		},
	}
	cacheRaw, err := json.Marshal(cache)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(paths.Root, modelsCatalogCacheFilename), cacheRaw, 0o600); err != nil {
		t.Fatal(err)
	}

	// Key-plan login via alias "opencode" -> "opencode-go".
	loginRes, err := LoginAccountOffline(context.Background(), paths, false, LoginRequest{
		Service: "opencode",
		APIKey:  "sk-opencode-key",
	})
	if err != nil {
		t.Fatalf("LoginAccountOffline(opencode-go) error = %v", err)
	}
	kpID := loginRes.Account.ID
	if loginRes.Account.Service != pageOpenCodeGo || loginRes.Account.AuthKind != "api-key" ||
		!loginRes.Account.Capabilities.CanRefresh || loginRes.Account.Capabilities.CanReauth || !loginRes.Account.Capabilities.CanDelete {
		t.Fatalf("key-plan login account = %+v", loginRes.Account)
	}

	// Unified list returns Codex + Kimi + OpenCode Go.
	all, err := ListAccountsReadOnly(paths, "")
	if err != nil || len(all) != 3 {
		t.Fatalf("ListAccountsReadOnly() = %+v, %v", all, err)
	}
	var foundLegacyKimi bool
	for _, a := range all {
		if a.ID == "kimi-1735550000000.json" {
			foundLegacyKimi = true
			if a.Capabilities.CanReauth {
				t.Fatalf("legacy timestamp Kimi should have CanReauth=false: %+v", a)
			}
		}
		if a.ID == "codex-alice.json" && !a.Capabilities.CanReauth {
			t.Fatalf("codex account should have CanReauth=true: %+v", a)
		}
	}
	if !foundLegacyKimi {
		t.Fatal("legacy Kimi account missing from unified list")
	}

	// Service filter by alias works.
	filtered, err := ListAccountsReadOnly(paths, "opencode")
	if err != nil || len(filtered) != 1 || filtered[0].ID != kpID {
		t.Fatalf("ListAccountsReadOnly(opencode) = %+v, %v", filtered, err)
	}

	// ShowAccountReadOnly works for both key-plan and OAuth accounts (zero network probe).
	kpDetail, err := ShowAccountReadOnly(paths, kpID)
	if err != nil || len(kpDetail.Models) != 2 {
		t.Fatalf("ShowAccountReadOnly(key-plan) = %+v, %v", kpDetail, err)
	}
	oauthDetail, err := ShowAccountReadOnly(paths, "codex-alice.json")
	if err != nil || oauthDetail.Account.Label != "alice@example.test" {
		t.Fatalf("ShowAccountReadOnly(oauth) = %+v, %v", oauthDetail, err)
	}

	// Legacy timestamp Kimi file MUST be rejected upfront by ReauthorizeAccountOffline.
	if _, err := ReauthorizeAccountOffline(context.Background(), paths, false, "kimi-1735550000000.json", LoginRequest{}); err == nil {
		t.Fatal("expected legacy timestamp Kimi reauth to be rejected")
	} else {
		var appErr *AppError
		if !errors.As(err, &appErr) || appErr.Code != ErrCodeAccountMismatch {
			t.Fatalf("legacy Kimi reauth err = %#v, want ACCOUNT_MISMATCH", err)
		}
	}

	// RefreshAccount works for key-plan, rejects OAuth account cleanly.
	if _, err := RefreshAccountOffline(context.Background(), paths, false, kpID); err != nil {
		t.Fatalf("RefreshAccountOffline(key-plan) error = %v", err)
	}
	if _, err := RefreshAccountOffline(context.Background(), paths, false, "codex-alice.json"); err == nil {
		t.Fatal("expected RefreshAccountOffline(oauth) to fail")
	}

	// DeleteManagedAccount deletes both key-plan records and OAuth files.
	if _, err := DeleteManagedAccountOffline(context.Background(), paths, false, kpID); err != nil {
		t.Fatalf("DeleteManagedAccountOffline(key-plan) error = %v", err)
	}
	if _, err := DeleteManagedAccountOffline(context.Background(), paths, false, "codex-alice.json"); err != nil {
		t.Fatalf("DeleteManagedAccountOffline(oauth) error = %v", err)
	}
	remaining, err := ListAccountsReadOnly(paths, "")
	if err != nil || len(remaining) != 1 || remaining[0].ID != "kimi-1735550000000.json" {
		t.Fatalf("remaining accounts = %+v, %v", remaining, err)
	}
}

func TestRuntimeLoginAccountWithSiteNoOpenAndSameAccountReauth(t *testing.T) {
	var seenNoBrowser bool
	var seenSite string
	returnedID := "kimi-stable.json"
	routes := kimiSubscription{}.BrowserRoutes()
	for i, route := range routes {
		r := route
		routes[i].Authenticator = fixtureLoginWithOpts{
			provider: r.Provider,
			login: func(_ context.Context, opts bool) (*coreauth.Auth, error) {
				seenNoBrowser = opts
				seenSite = r.LoginID
				return fixtureAccount(r.Provider, returnedID), nil
			},
		}
	}
	registry, err := NewRegistry(fixtureBrowser{kimiSubscription{}.Spec(), routes})
	if err != nil {
		t.Fatal(err)
	}
	rt := newTestRuntimeWithCatalog(t, nil)
	rt.catalog.subscriptions = registry

	res, err := rt.LoginAccount(context.Background(), LoginRequest{
		Service: "kimi",
		Site:    "kimi-ai",
		NoOpen:  true,
		Timeout: 30 * time.Second,
	})
	if err != nil {
		t.Fatalf("LoginAccount(kimi-ai) error = %v", err)
	}
	if !seenNoBrowser || seenSite != "kimi-ai" || res.Account.ID != "kimi-stable.json" || res.Account.Provider != "kimi-ai" {
		t.Fatalf("login result = %+v (noBrowser=%v site=%q)", res, seenNoBrowser, seenSite)
	}

	// Same-account reauth succeeds.
	reauthRes, err := rt.ReauthorizeAccountWithOptions(context.Background(), "kimi-stable.json", LoginRequest{NoOpen: true})
	if err != nil || reauthRes.Account.ID != "kimi-stable.json" {
		t.Fatalf("reauth same account = (%+v, %v)", reauthRes, err)
	}

	// Mismatched account ID rejected by sameAccountStore.
	returnedID = "kimi-other.json"
	if _, err := rt.ReauthorizeAccountWithOptions(context.Background(), "kimi-stable.json", LoginRequest{NoOpen: true}); err == nil {
		t.Fatal("expected ACCOUNT_MISMATCH on different account ID")
	} else {
		var appErr *AppError
		if !errors.As(err, &appErr) || appErr.Code != ErrCodeAccountMismatch {
			t.Fatalf("mismatch err = %#v, want ACCOUNT_MISMATCH", err)
		}
	}
}

type fixtureLoginWithOpts struct {
	provider string
	login    func(ctx context.Context, noBrowser bool) (*coreauth.Auth, error)
}

func (f fixtureLoginWithOpts) Provider() string            { return f.provider }
func (fixtureLoginWithOpts) RefreshLead() *time.Duration   { return nil }
func (f fixtureLoginWithOpts) Login(ctx context.Context, _ *config.Config, opts *auth.LoginOptions) (*coreauth.Auth, error) {
	noBrowser := opts != nil && opts.NoBrowser
	return f.login(ctx, noBrowser)
}

func TestClientKeyMetadataFailureLeavesConfigUnchanged(t *testing.T) {
	paths := initMigratedTestProfile(t)
	origCfg, err := os.ReadFile(paths.Config)
	if err != nil {
		t.Fatal(err)
	}
	masked, err := ListClientKeysReadOnly(paths, false)
	if err != nil || len(masked) != 1 {
		t.Fatalf("ListClientKeysReadOnly() = (%+v, %v)", masked, err)
	}

	// Replace client_keys.json with a directory so metadata writes fail upfront.
	metaPath := filepath.Join(paths.Root, clientKeysMetaFile)
	_ = os.Remove(metaPath)
	if err := os.Mkdir(metaPath, 0o700); err != nil {
		t.Fatal(err)
	}

	if _, err := AddClientKeyOffline(context.Background(), paths, false, "", "blocked"); err == nil {
		t.Fatal("expected AddClientKeyOffline to fail when client_keys.json is a directory")
	} else if ErrorOutcome(err) != OutcomeUnchanged {
		t.Fatalf("AddClientKeyOffline outcome = %q, want unchanged", ErrorOutcome(err))
	}

	if _, err := RotateClientKeyOffline(context.Background(), paths, false, masked[0].ID); err == nil {
		t.Fatal("expected RotateClientKeyOffline to fail when client_keys.json is a directory")
	} else if ErrorOutcome(err) != OutcomeUnchanged {
		t.Fatalf("RotateClientKeyOffline outcome = %q, want unchanged", ErrorOutcome(err))
	}

	afterCfg, err := os.ReadFile(paths.Config)
	if err != nil {
		t.Fatal(err)
	}
	if string(afterCfg) != string(origCfg) {
		t.Fatal("config.yaml was modified despite metadata write failure")
	}
}

func TestNormalizeCustomBaseURLRejectsUserinfo(t *testing.T) {
	_, err := NormalizeCustomBaseURL("https://alice:supersecret@api.example.test/v1")
	if err == nil {
		t.Fatal("expected userinfo in base URL to be rejected")
	}
	var appErr *AppError
	if !errors.As(err, &appErr) || appErr.Code != ErrCodeInvalidBaseURL {
		t.Fatalf("err = %#v, want INVALID_BASE_URL", err)
	}
	if strings.Contains(err.Error(), "alice") || strings.Contains(err.Error(), "supersecret") ||
		strings.Contains(appErr.Detail, "supersecret") {
		t.Fatalf("userinfo leaked into error: %#v", appErr)
	}
}

func TestBrowserOAuthCanceledBeforeSaveWritesZeroAuthFiles(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	routes := kimiSubscription{}.BrowserRoutes()
	routes[0].Authenticator = fixtureLoginWithOpts{
		provider: routes[0].Provider,
		login: func(_ context.Context, _ bool) (*coreauth.Auth, error) {
			cancel()
			return fixtureAccount(routes[0].Provider, "kimi-late.json"), nil
		},
	}
	registry, err := NewRegistry(fixtureBrowser{kimiSubscription{}.Spec(), routes})
	if err != nil {
		t.Fatal(err)
	}
	rt := newTestRuntimeWithCatalog(t, nil)
	rt.catalog.subscriptions = registry

	_, err = rt.authenticateWithOptions(ctx, registry.logins["kimi"], nil, true, nil)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("authenticateWithOptions() err = %v, want context.Canceled", err)
	}
	if _, statErr := os.Stat(filepath.Join(rt.paths.Auth, "kimi-late.json")); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("canceled browser login wrote auth file: %v", statErr)
	}
}
