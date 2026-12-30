package control

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"akproxy/internal/desktop"
)

func newTestCRUDServer(t *testing.T) (desktop.Paths, *desktop.Runtime, *Server, *Client) {
	t.Helper()
	paths := desktop.ResolveDir(t.TempDir())
	if _, err := desktop.InitializeProfile(paths, "127.0.0.1"); err != nil {
		t.Fatalf("InitializeProfile() error = %v", err)
	}
	freePort := reserveTestPort(t)
	if _, err := desktop.ApplySettingsOffline(paths, map[string]string{
		"service.port": strconv.Itoa(freePort),
	}, false); err != nil {
		t.Fatalf("ApplySettingsOffline(port) error = %v", err)
	}

	rt, err := desktop.NewRuntimeWithOptions(desktop.RuntimeOptions{
		Paths:              paths,
		SkipEnsure:         true,
		DisableAgentDetect: true,
	})
	if err != nil {
		t.Fatalf("NewRuntimeWithOptions() error = %v", err)
	}
	t.Cleanup(func() { rt.Shutdown() })

	srv, err := NewServer(ServerConfig{
		Version: "1.0.5",
		Mode:    desktop.RuntimeModeHeadless,
		Runtime: rt,
	})
	if err != nil {
		t.Fatalf("NewServer() error = %v", err)
	}
	t.Cleanup(func() { _ = srv.Close(context.Background()) })

	client, err := NewClient(srv.Addr(), srv.Token())
	if err != nil {
		t.Fatalf("NewClient() error = %v", err)
	}
	t.Cleanup(func() { client.CloseIdleConnections() })

	return paths, rt, srv, client
}

func reserveTestPort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	return port
}

func TestControlCRUDSettingsRoundTripAndOutcomes(t *testing.T) {
	_, rt, srv, client := newTestCRUDServer(t)
	ctx := context.Background()

	// 1. GET /_akproxy/v1/settings returns 9 canonical settings.
	vals, err := client.ListSettings(ctx)
	if err != nil || len(vals) != 9 {
		t.Fatalf("ListSettings() = (%d, %v)", len(vals), err)
	}

	// 2. Apply proxy-url with credentials + app.language; verify credentials redacted on response and GET.
	res, err := client.ApplySettings(ctx, map[string]string{
		"service.proxy-url": "http://bob:topsecret@127.0.0.1:8088",
		"app.language":      "en",
	})
	if err != nil || res.Outcome != desktop.OutcomeApplied || res.Restarted {
		t.Fatalf("ApplySettings() = (%+v, %v)", res, err)
	}
	proxySetting, err := client.GetSetting(ctx, "service.proxy-url")
	if err != nil {
		t.Fatalf("GetSetting(proxy-url) error = %v", err)
	}
	if proxySetting.Value != "http://[REDACTED]@127.0.0.1:8088" || !proxySetting.Redacted || strings.Contains(proxySetting.Value, "topsecret") {
		t.Fatalf("proxy setting leaked or unredacted: %+v", proxySetting)
	}

	// 3. Invalid or empty ?key= returns NOT_FOUND (not ErrStaleDaemon and not ListSettings fallback!) with outcome="unchanged".
	for _, badKey := range []string{"service.prot", "", "   "} {
		if _, err := client.GetSetting(ctx, badKey); err == nil || errors.Is(err, ErrStaleDaemon) {
			t.Fatalf("GetSetting(%q) err = %v, want domain NOT_FOUND", badKey, err)
		} else {
			var appErr *desktop.AppError
			if !errors.As(err, &appErr) || appErr.Code != desktop.ErrCodeNotFound || appErr.Params["resource"] != "setting" {
				t.Fatalf("GetSetting(%q) appErr = %#v", badKey, appErr)
			}
			if badKey == "service.prot" && appErr.Params["suggestion"] != "service.port" {
				t.Fatalf("GetSetting(%q) suggestion = %q, want service.port", badKey, appErr.Params["suggestion"])
			}
			if desktop.ErrorOutcome(err) != desktop.OutcomeUnchanged {
				t.Fatalf("GetSetting(%q) outcome = %q, want unchanged", badKey, desktop.ErrorOutcome(err))
			}
		}
	}

	// 4. Start proxy, switch port to an occupied port -> PORT_IN_USE + outcome="persisted".
	if err := rt.Start(); err != nil {
		t.Fatalf("rt.Start() error = %v", err)
	}
	busyLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer busyLn.Close()
	busyPort := busyLn.Addr().(*net.TCPAddr).Port

	applyRes, err := client.ApplySettings(ctx, map[string]string{
		"service.port": strconv.Itoa(busyPort),
	})
	if err == nil {
		t.Fatal("expected PORT_IN_USE error")
	}
	var appErr *desktop.AppError
	if !errors.As(err, &appErr) || appErr.Code != desktop.ErrCodePortInUse {
		t.Fatalf("PORT_IN_USE err = %#v", err)
	}
	if applyRes.Outcome != desktop.OutcomePersisted || desktop.ErrorOutcome(err) != desktop.OutcomePersisted {
		t.Fatalf("PORT_IN_USE outcome = (%q, %q), want persisted", applyRes.Outcome, desktop.ErrorOutcome(err))
	}

	// 5. Reset app.language back to system.
	resetRes, err := client.ResetSetting(ctx, "app.language")
	if err != nil || resetRes.Outcome != desktop.OutcomeApplied {
		t.Fatalf("ResetSetting() = (%+v, %v)", resetRes, err)
	}

	// 6. Security middleware applies to CRUD endpoints (Origin rejected with 403).
	rawClient := &http.Client{Transport: &http.Transport{Proxy: nil}}
	req, _ := http.NewRequest(http.MethodGet, "http://"+srv.Addr()+PathSettings, nil)
	req.Header.Set("Authorization", "Bearer "+srv.Token())
	req.Header.Set("Origin", "http://evil.example")
	resp, err := rawClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("Origin on %s returned %d (%s), want 403", PathSettings, resp.StatusCode, string(body))
	}
}

func TestControlCRUDKeysRoundTripAndSecretHygiene(t *testing.T) {
	_, _, srv, client := newTestCRUDServer(t)
	ctx := context.Background()

	// 1. Default GET /_akproxy/v1/keys NEVER includes plaintext keys.
	masked, err := client.ListClientKeys(ctx, false)
	if err != nil || len(masked) != 1 || masked[0].PlainKey != "" {
		t.Fatalf("ListClientKeys(false) = (%+v, %v)", masked, err)
	}
	// Verify raw JSON body literally omits "plainKey".
	rawClient := &http.Client{Transport: &http.Transport{Proxy: nil}}
	req, _ := http.NewRequest(http.MethodGet, "http://"+srv.Addr()+PathKeys, nil)
	req.Header.Set("Authorization", "Bearer "+srv.Token())
	resp, err := rawClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	rawBody, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if strings.Contains(string(rawBody), "plainKey") {
		t.Fatalf("GET /keys leaked plainKey without ?reveal=1: %s", string(rawBody))
	}

	// 2. ?reveal=1 explicitly returns PlainKey.
	revealed, err := client.ListClientKeys(ctx, true)
	if err != nil || len(revealed) != 1 || !strings.HasPrefix(revealed[0].PlainKey, "sk-") {
		t.Fatalf("ListClientKeys(true) = (%+v, %v)", revealed, err)
	}

	// 3. Add -> Label -> Rotate -> Delete round-trip.
	added, err := client.AddClientKey(ctx, "", "deploy")
	if err != nil || added.PlainKey == "" || added.Label != "deploy" {
		t.Fatalf("AddClientKey() = (%+v, %v)", added, err)
	}
	labeled, err := client.LabelClientKey(ctx, added.ID, "deploy-v2", false)
	if err != nil || labeled.Label != "deploy-v2" || labeled.PlainKey != "" {
		t.Fatalf("LabelClientKey() = (%+v, %v)", labeled, err)
	}
	rotated, err := client.RotateClientKey(ctx, "deploy-v2")
	if err != nil || rotated.PlainKey == "" || rotated.PlainKey == added.PlainKey || rotated.Label != "deploy-v2" {
		t.Fatalf("RotateClientKey() = (%+v, %v)", rotated, err)
	}

	// Numeric ref must be rejected cleanly with outcome="unchanged".
	if _, err := client.DeleteClientKey(ctx, "1"); err == nil || desktop.ErrorOutcome(err) != desktop.OutcomeUnchanged {
		t.Fatalf("DeleteClientKey(\"1\") err = %v (outcome=%q), want unchanged error", err, desktop.ErrorOutcome(err))
	}

	deleted, err := client.DeleteClientKey(ctx, rotated.ID)
	if err != nil || deleted.ID != rotated.ID || deleted.PlainKey != "" {
		t.Fatalf("DeleteClientKey() = (%+v, %v)", deleted, err)
	}

	// Short (<16-rune) custom key must be masked opaquely over Tier 1 IPC.
	shortAdded, err := client.AddClientKey(ctx, "short-key-12", "short-ipc")
	if err != nil || shortAdded.KeyMask != "••••••••" || shortAdded.PlainKey != "short-key-12" {
		t.Fatalf("AddClientKey(short) = (%+v, %v)", shortAdded, err)
	}
	shortList, err := client.ListClientKeys(ctx, false)
	if err != nil || len(shortList) != 2 || shortList[1].KeyMask != "••••••••" || shortList[1].PlainKey != "" {
		t.Fatalf("ListClientKeys(short, masked) = (%+v, %v)", shortList, err)
	}
	if _, err := client.DeleteClientKey(ctx, shortAdded.ID); err != nil {
		t.Fatalf("DeleteClientKey(short) error = %v", err)
	}

	// Last key deletion fails with NO_CLIENT_KEYS + outcome="unchanged".
	if _, err := client.DeleteClientKey(ctx, masked[0].ID); err == nil {
		t.Fatal("expected last key deletion to fail")
	} else {
		var appErr *desktop.AppError
		if !errors.As(err, &appErr) || appErr.Code != desktop.ErrCodeNoClientKeys || desktop.ErrorOutcome(err) != desktop.OutcomeUnchanged {
			t.Fatalf("last key delete err = %#v (outcome=%q)", appErr, desktop.ErrorOutcome(err))
		}
	}
}

func TestControlCRUDSourcesAndAccountsRoundTrip(t *testing.T) {
	paths, _, _, client := newTestCRUDServer(t)
	ctx := context.Background()

	// Seed a cached template catalog and two OAuth accounts (1 normal Codex, 1 legacy timestamp Kimi).
	cache := desktop.ModelsCatalogCache{
		FetchedAt:        time.Now().UTC().Format(time.RFC3339),
		TemplatesVersion: 1,
		Providers: map[string]desktop.CatalogProvider{
			"deepseek": {
				ID:   "deepseek",
				Name: "DeepSeek",
				API:  "https://api.deepseek.com/v1",
				NPM:  "@ai-sdk/openai-compatible",
				Models: []desktop.CatalogModel{
					{ID: "deepseek-chat", Name: "DeepSeek Chat"},
				},
			},
		},
	}
	cacheRaw, _ := json.Marshal(cache)
	if err := os.WriteFile(filepath.Join(paths.Root, "models-dev-cache.json"), cacheRaw, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(paths.Auth, "codex-live.json"), []byte(`{"type":"codex","email":"live@example.test"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(paths.Auth, "kimi-1735550000000.json"), []byte(`{"type":"kimi"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	// Mock upstream for custom source add & refresh.
	modelList := []string{"model-a"}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer sk-custom-live" || r.URL.Path != "/v1/models" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var data []map[string]string
		for _, m := range modelList {
			data = append(data, map[string]string{"id": m})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
	}))
	defer upstream.Close()

	// Templates endpoint (cached, filtered).
	templates, err := client.ListProviderTemplates(ctx, false, "deep")
	if err != nil || len(templates) != 1 || templates[0].ID != "deepseek" {
		t.Fatalf("ListProviderTemplates() = (%+v, %v)", templates, err)
	}

	// Sources add -> list -> show -> refresh -> delete.
	src, err := client.AddSource(ctx, SourceAddRequest{
		BaseURL: upstream.URL,
		APIKey:  "sk-custom-live",
	})
	if err != nil || src.ModelCount != 1 {
		t.Fatalf("AddSource() = (%+v, %v)", src, err)
	}
	sources, err := client.ListCustomSources(ctx, "")
	if err != nil || len(sources) != 1 || sources[0].ID != src.ID {
		t.Fatalf("ListCustomSources() = (%+v, %v)", sources, err)
	}
	detail, err := client.ShowCustomSource(ctx, src.ID)
	if err != nil || len(detail.Models) != 1 || detail.Models[0] != "model-a" {
		t.Fatalf("ShowCustomSource() = (%+v, %v)", detail, err)
	}
	modelList = []string{"model-a", "model-b"}
	refreshed, err := client.RefreshCustomSource(ctx, src.ID)
	if err != nil || refreshed.ModelCount != 2 {
		t.Fatalf("RefreshCustomSource() = (%+v, %v)", refreshed, err)
	}
	if err := client.DeleteCustomSource(ctx, src.ID); err != nil {
		t.Fatalf("DeleteCustomSource() error = %v", err)
	}
	// Missing source 404 decodes as ErrCodeNotFound (NOT ErrStaleDaemon!).
	if _, err := client.ShowCustomSource(ctx, src.ID); err == nil || errors.Is(err, ErrStaleDaemon) {
		t.Fatalf("ShowCustomSource(missing) = %v, want domain NOT_FOUND", err)
	} else {
		var appErr *desktop.AppError
		if !errors.As(err, &appErr) || appErr.Code != desktop.ErrCodeNotFound {
			t.Fatalf("ShowCustomSource(missing) appErr = %#v", appErr)
		}
	}

	// Accounts list -> show -> legacy Kimi reauth reject -> delete.
	accounts, err := client.ListAccounts(ctx, "")
	if err != nil || len(accounts) != 2 {
		t.Fatalf("ListAccounts() = (%+v, %v)", accounts, err)
	}
	acctDetail, err := client.ShowAccount(ctx, "codex-live.json")
	if err != nil || acctDetail.Account.Label != "live@example.test" {
		t.Fatalf("ShowAccount() = (%+v, %v)", acctDetail, err)
	}
	if _, err := client.ReauthorizeAccount(ctx, AccountReauthRequest{ID: "kimi-1735550000000.json"}); err == nil {
		t.Fatal("expected legacy Kimi reauth to fail")
	} else {
		var appErr *desktop.AppError
		if !errors.As(err, &appErr) || appErr.Code != desktop.ErrCodeAccountMismatch || desktop.ErrorOutcome(err) != desktop.OutcomeUnchanged {
			t.Fatalf("legacy Kimi reauth err = %#v (outcome=%q)", appErr, desktop.ErrorOutcome(err))
		}
	}
	delAcct, err := client.DeleteAccount(ctx, "codex-live.json")
	if err != nil || delAcct.ID != "codex-live.json" {
		t.Fatalf("DeleteAccount() = (%+v, %v)", delAcct, err)
	}
	afterAccounts, err := client.ListAccounts(ctx, "codex")
	if err != nil || len(afterAccounts) != 0 {
		t.Fatalf("ListAccounts(codex) after delete = (%+v, %v)", afterAccounts, err)
	}
}

type deviceStreamStubCRUD struct {
	CRUDController
	loginFn  func(ctx context.Context, req desktop.LoginRequest) (desktop.LoginResult, error)
	reauthFn func(ctx context.Context, id string, req desktop.LoginRequest) (desktop.LoginResult, error)
}

func (d *deviceStreamStubCRUD) LoginAccount(ctx context.Context, req desktop.LoginRequest) (desktop.LoginResult, error) {
	return d.loginFn(ctx, req)
}

func (d *deviceStreamStubCRUD) ReauthorizeAccount(ctx context.Context, id string, req desktop.LoginRequest) (desktop.LoginResult, error) {
	return d.reauthFn(ctx, id, req)
}

func TestControlCRUDAccountAuthNDJSONDeviceCodeStreaming(t *testing.T) {
	fc := &fakeController{port: 8317, running: true}
	codeAck := make(chan struct{}, 1)
	stub := &deviceStreamStubCRUD{}

	// 1. Streaming login: server emits device_code frame and waits for client ack BEFORE returning final result.
	stub.loginFn = func(_ context.Context, req desktop.LoginRequest) (desktop.LoginResult, error) {
		if req.OnDeviceCode == nil {
			return desktop.LoginResult{}, errors.New("expected OnDeviceCode callback when Accept: application/x-ndjson")
		}
		req.OnDeviceCode(desktop.DeviceLoginCode{
			Code: "ABCD-1234",
			URL:  "https://github.com/login/device",
		})
		select {
		case <-codeAck:
		case <-time.After(3 * time.Second):
			return desktop.LoginResult{}, errors.New("client did not receive streamed device_code before login completed")
		}
		return desktop.LoginResult{
			Account: desktop.AccountRecord{
				ID:       "copilot-octocat.json",
				Service:  "copilot",
				Provider: "copilot",
				Label:    "octocat",
				AuthKind: "device",
			},
		}, nil
	}

	// 2. Streaming reauth that emits device_code and then fails with a structured AppError + outcome.
	stub.reauthFn = func(_ context.Context, id string, req desktop.LoginRequest) (desktop.LoginResult, error) {
		if req.OnDeviceCode != nil {
			req.OnDeviceCode(desktop.DeviceLoginCode{
				Code: "WXYZ-9876",
				URL:  "https://github.com/login/device",
			})
		}
		return desktop.LoginResult{}, desktop.WrapOutcomeError(
			desktop.OutcomeUnchanged,
			desktop.NewAppError(desktop.ErrCodeDeviceAuthDenied, "authorization denied", "", map[string]string{"id": id}),
		)
	}

	srv, err := NewServer(ServerConfig{
		Version:    "1.0.5",
		Mode:       desktop.RuntimeModeHeadless,
		Controller: fc,
		CRUD:       stub,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Close(context.Background()) })

	client, err := NewClient(srv.Addr(), srv.Token())
	if err != nil {
		t.Fatal(err)
	}
	defer client.CloseIdleConnections()

	var gotLoginCode desktop.DeviceLoginCode
	res, err := client.LoginAccount(context.Background(), AccountLoginRequest{
		Service: "copilot",
		OnDeviceCode: func(code desktop.DeviceLoginCode) {
			gotLoginCode = code
			codeAck <- struct{}{}
		},
	})
	if err != nil {
		t.Fatalf("LoginAccount(NDJSON stream) error = %v", err)
	}
	if gotLoginCode.Code != "ABCD-1234" || gotLoginCode.URL != "https://github.com/login/device" {
		t.Fatalf("streamed login device code = %+v", gotLoginCode)
	}
	if res.Account.ID != "copilot-octocat.json" {
		t.Fatalf("streamed login result = %+v", res)
	}

	var gotReauthCode desktop.DeviceLoginCode
	_, err = client.ReauthorizeAccount(context.Background(), AccountReauthRequest{
		ID: "copilot-octocat.json",
		OnDeviceCode: func(code desktop.DeviceLoginCode) {
			gotReauthCode = code
		},
	})
	if err == nil {
		t.Fatal("expected streamed reauth error")
	}
	if gotReauthCode.Code != "WXYZ-9876" {
		t.Fatalf("streamed reauth device code = %+v", gotReauthCode)
	}
	var appErr *desktop.AppError
	if !errors.As(err, &appErr) || appErr.Code != desktop.ErrCodeDeviceAuthDenied || desktop.ErrorOutcome(err) != desktop.OutcomeUnchanged {
		t.Fatalf("streamed reauth err = %#v (outcome=%q), want DEVICE_AUTH_DENIED + unchanged", appErr, desktop.ErrorOutcome(err))
	}

	// 3. Non-streaming fallback when OnDeviceCode never fires even though client supplied a callback.
	stub.loginFn = func(_ context.Context, _ desktop.LoginRequest) (desktop.LoginResult, error) {
		return desktop.LoginResult{
			Account: desktop.AccountRecord{ID: "codex-plain.json", Service: "codex", AuthKind: "oauth"},
		}, nil
	}
	plainRes, err := client.LoginAccount(context.Background(), AccountLoginRequest{
		Service:      "codex",
		OnDeviceCode: func(desktop.DeviceLoginCode) { t.Fatal("unexpected device code callback") },
	})
	if err != nil || plainRes.Account.ID != "codex-plain.json" {
		t.Fatalf("non-streaming fallback = (%+v, %v)", plainRes, err)
	}

	// 4. Late OnDeviceCode callback fired after handler exit must be ignored safely (no panic/race).
	var lateCB func(desktop.DeviceLoginCode)
	stub.loginFn = func(_ context.Context, req desktop.LoginRequest) (desktop.LoginResult, error) {
		lateCB = req.OnDeviceCode
		return desktop.LoginResult{
			Account: desktop.AccountRecord{ID: "codex-fast.json", Service: "codex", AuthKind: "oauth"},
		}, nil
	}
	fastRes, err := client.LoginAccount(context.Background(), AccountLoginRequest{
		Service:      "codex",
		OnDeviceCode: func(desktop.DeviceLoginCode) { t.Fatal("unexpected late device code delivery") },
	})
	if err != nil || fastRes.Account.ID != "codex-fast.json" {
		t.Fatalf("fast login = (%+v, %v)", fastRes, err)
	}
	if lateCB == nil {
		t.Fatal("expected server to wire OnDeviceCode callback when Accept: application/x-ndjson")
	}
	// Invoking captured callback after handler return must be a safe no-op.
	lateCB(desktop.DeviceLoginCode{Code: "LATE-0000", URL: "https://github.com/login/device"})
}

func TestAccountAuthClientTimeoutDerivedFromTimeoutSeconds(t *testing.T) {
	if got := accountAuthClientTimeout(0); got != defaultLongOpTimeout {
		t.Fatalf("accountAuthClientTimeout(0) = %v, want %v", got, defaultLongOpTimeout)
	}
	if got := accountAuthClientTimeout(-5); got != defaultLongOpTimeout {
		t.Fatalf("accountAuthClientTimeout(-5) = %v, want %v", got, defaultLongOpTimeout)
	}
	if got := accountAuthClientTimeout(1800); got != 30*time.Minute+30*time.Second {
		t.Fatalf("accountAuthClientTimeout(1800) = %v, want 30m30s", got)
	}
	if got := accountAuthClientTimeout(10); got != 40*time.Second {
		t.Fatalf("accountAuthClientTimeout(10) = %v, want 40s", got)
	}
}
