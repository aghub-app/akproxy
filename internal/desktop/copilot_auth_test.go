package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/auth"
	sdkcopilot "github.com/router-for-me/CLIProxyAPI/v8/sdk/auth/copilot"
	coreauth "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/config"
)

type rewriteTransport struct {
	target *url.URL
	base   http.RoundTripper
}

func (t rewriteTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	clone.URL.Scheme = t.target.Scheme
	clone.URL.Host = t.target.Host
	clone.Host = t.target.Host
	return t.base.RoundTrip(clone)
}

func copilotTestClient(t *testing.T, server *httptest.Server) *http.Client {
	t.Helper()
	parsed, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	return &http.Client{
		Timeout:   5 * time.Second,
		Transport: rewriteTransport{target: parsed, base: server.Client().Transport},
	}
}

func TestCopilotDeviceLoginEmitsCodeAndPersistsAccount(t *testing.T) {
	var polls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/login/device/code":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"device_code":      "gh-device-secret",
				"user_code":        "WXYZ-5678",
				"verification_uri": "https://github.com/login/device",
				"expires_in":       900,
				"interval":         1,
			})
		case "/login/oauth/access_token":
			if polls.Add(1) == 1 {
				_ = json.NewEncoder(w).Encode(map[string]string{"error": "authorization_pending"})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]string{"access_token": "ghu_secret_token"})
		case "/user":
			if r.Header.Get("Authorization") != "Bearer ghu_secret_token" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"id": 1001, "login": "octocat"})
		case "/copilot_internal/v2/token":
			if r.Header.Get("Authorization") != "Bearer ghu_secret_token" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"token":      "tid=copilot-session-token",
				"expires_at": time.Now().Add(time.Hour).Unix(),
				"endpoints":  map[string]string{"api": "https://api.individual.githubcopilot.com"},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	var emitted CopilotLoginCode
	provider := copilotAuthenticator{
		client: copilotTestClient(t, server),
		emit: func(name string, data any) {
			if name == "login:copilot-code" {
				emitted = data.(CopilotLoginCode)
			}
		},
	}

	dir := t.TempDir()
	store := auth.NewFileTokenStore()
	store.SetBaseDir(dir)
	manager := auth.NewManager(cancelCheckStore{Store: store}, provider)

	record, _, err := manager.Login(context.Background(), "copilot", &config.Config{AuthDir: dir}, &auth.LoginOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if emitted.Code != "WXYZ-5678" || emitted.URL != "https://github.com/login/device" {
		t.Fatalf("unexpected device dialog event: %+v", emitted)
	}
	if record.ID != "copilot-1001.json" || record.Provider != "copilot" {
		t.Fatalf("unexpected Copilot record: %+v", record)
	}
	if _, err := os.Stat(filepath.Join(dir, record.ID)); err != nil {
		t.Fatalf("credential file missing: %v", err)
	}

	runtime := &Runtime{paths: Paths{Auth: dir}, emit: func(string, any) {}}
	groups, err := runtime.SubscriptionAccounts()
	if err != nil {
		t.Fatal(err)
	}
	accounts := groups["copilot"]
	if len(accounts) != 1 || accounts[0].ID != "copilot-1001.json" || accounts[0].Label != "octocat" || accounts[0].Provider != "copilot" {
		t.Fatalf("unexpected accounts list: %+v", accounts)
	}
}

func TestCopilotCancelBeforeSave(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/login/device/code":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"device_code":      "gh-device",
				"user_code":        "CANC-1234",
				"verification_uri": "https://github.com/login/device",
				"expires_in":       900,
				"interval":         1,
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	dir := t.TempDir()
	store := auth.NewFileTokenStore()
	store.SetBaseDir(dir)
	manager := auth.NewManager(cancelCheckStore{Store: store}, copilotAuthenticator{
		client: copilotTestClient(t, server),
		emit:   func(string, any) { cancel() },
	})

	if _, _, err := manager.Login(ctx, "copilot", &config.Config{AuthDir: dir}, nil); err == nil {
		t.Fatal("canceled Copilot login succeeded")
	}
	accounts, err := store.List(context.Background())
	if err != nil || len(accounts) != 0 {
		t.Fatalf("canceled Copilot login saved accounts: %v, %v", accounts, err)
	}
}

func TestCopilotTimeoutDeniedAndExchangeFailureNeverSave(t *testing.T) {
	t.Run("timeout", func(t *testing.T) {
		dir := t.TempDir()
		store := auth.NewFileTokenStore()
		store.SetBaseDir(dir)
		provider := copilotAuthenticator{
			start: func(context.Context, *http.Client) (sdkcopilot.DeviceCode, error) {
				return sdkcopilot.DeviceCode{
					DeviceCode:      "gh-device",
					UserCode:        "TIME-0001",
					VerificationURI: "https://github.com/login/device",
					ExpiresIn:       1,
					Interval:        1,
				}, nil
			},
			complete: func(ctx context.Context, _ *http.Client, _ sdkcopilot.DeviceCode) (*coreauth.Auth, error) {
				<-ctx.Done()
				return nil, ctx.Err()
			},
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
		defer cancel()
		manager := auth.NewManager(cancelCheckStore{Store: store}, provider)
		if _, _, err := manager.Login(ctx, "copilot", &config.Config{AuthDir: dir}, nil); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("err = %v, want context.DeadlineExceeded", err)
		}
		accounts, err := store.List(context.Background())
		if err != nil || len(accounts) != 0 {
			t.Fatalf("timed out Copilot login saved accounts: %v, %v", accounts, err)
		}
	})

	for _, failure := range []string{"denied", "expired", "exchange"} {
		t.Run(failure, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/login/device/code":
					_ = json.NewEncoder(w).Encode(map[string]any{
						"device_code":      "gh-device",
						"user_code":        "FAIL-0001",
						"verification_uri": "https://github.com/login/device",
						"expires_in":       900,
						"interval":         1,
					})
				case "/login/oauth/access_token":
					switch failure {
					case "denied":
						_ = json.NewEncoder(w).Encode(map[string]string{"error": "access_denied"})
					case "expired":
						_ = json.NewEncoder(w).Encode(map[string]string{"error": "expired_token"})
					default:
						_ = json.NewEncoder(w).Encode(map[string]string{"access_token": "ghu_secret"})
					}
				case "/user":
					_ = json.NewEncoder(w).Encode(map[string]any{"id": 1001, "login": "octocat"})
				case "/copilot_internal/v2/token":
					w.WriteHeader(http.StatusForbidden)
				default:
					w.WriteHeader(http.StatusNotFound)
				}
			}))
			defer server.Close()

			dir := t.TempDir()
			store := auth.NewFileTokenStore()
			store.SetBaseDir(dir)
			manager := auth.NewManager(cancelCheckStore{Store: store}, copilotAuthenticator{
				client: copilotTestClient(t, server),
			})
			if _, _, err := manager.Login(context.Background(), "copilot", &config.Config{AuthDir: dir}, nil); err == nil {
				t.Fatalf("failed Copilot login (%s) succeeded", failure)
			}
			accounts, err := store.List(context.Background())
			if err != nil || len(accounts) != 0 {
				t.Fatalf("failed Copilot login (%s) saved accounts: %v, %v", failure, accounts, err)
			}
		})
	}
}

func TestCopilotReauthorizationRejectsDifferentAccountAndUpdatesSameAccount(t *testing.T) {
	if provider, ok := defaultRegistry.providers["copilot"]; !ok || provider.Provider != "copilot" {
		t.Fatalf("reauthProvider(copilot) = (%v, %v), want (copilot, true)", provider, ok)
	}

	dir := t.TempDir()
	originalID := "copilot-1001.json"
	originalPath := filepath.Join(dir, originalID)
	originalBody := `{"type":"copilot","account_id":"1001","username":"octocat","access_token":"old-token","refresh_token":"old-ghu"}`
	if err := os.WriteFile(originalPath, []byte(originalBody), 0o600); err != nil {
		t.Fatal(err)
	}

	baseStore := auth.NewFileTokenStore()
	baseStore.SetBaseDir(dir)
	reauthStore := sameAccountStore{
		Store:   baseStore,
		target:  reauthTarget{ID: originalID, Provider: "copilot"},
		authDir: dir,
	}

	makeProvider := func(accountID string, username string, token string) copilotAuthenticator {
		return copilotAuthenticator{
			start: func(context.Context, *http.Client) (sdkcopilot.DeviceCode, error) {
				return sdkcopilot.DeviceCode{
					DeviceCode:      "gh-device",
					UserCode:        "REAU-1234",
					VerificationURI: "https://github.com/login/device",
					ExpiresIn:       900,
					Interval:        1,
				}, nil
			},
			complete: func(context.Context, *http.Client, sdkcopilot.DeviceCode) (*coreauth.Auth, error) {
				id := "copilot-" + accountID + ".json"
				return &coreauth.Auth{
					ID:       id,
					FileName: id,
					Provider: "copilot",
					Label:    username,
					Metadata: map[string]any{
						"type":          "copilot",
						"account_id":    accountID,
						"username":      username,
						"access_token":  token,
						"refresh_token": "ghu-" + accountID,
					},
				}, nil
			},
		}
	}

	// Logging in with a different GitHub account must fail without touching the original file or creating a new file.
	wrongManager := auth.NewManager(reauthStore, makeProvider("2002", "other-user", "wrong-token"))
	if _, _, err := wrongManager.Login(context.Background(), "copilot", &config.Config{AuthDir: dir}, nil); err == nil {
		t.Fatal("reauthorization accepted a different Copilot account")
	}
	if _, err := os.Stat(filepath.Join(dir, "copilot-2002.json")); !os.IsNotExist(err) {
		t.Fatalf("unexpected new account file created: %v", err)
	}
	raw, err := os.ReadFile(originalPath)
	if err != nil || string(raw) != originalBody {
		t.Fatalf("original file was modified on mismatch: %q, %v", string(raw), err)
	}

	// Logging in with the same GitHub account must succeed and update the existing file.
	sameManager := auth.NewManager(reauthStore, makeProvider("1001", "octocat", "new-token"))
	if _, _, err := sameManager.Login(context.Background(), "copilot", &config.Config{AuthDir: dir}, nil); err != nil {
		t.Fatalf("reauthorization with same Copilot account failed: %v", err)
	}
	accounts, err := baseStore.List(context.Background())
	if err != nil || len(accounts) != 1 || accounts[0].Metadata["access_token"] != "new-token" {
		t.Fatalf("reauthorized account was not updated: %+v, %v", accounts, err)
	}
}
