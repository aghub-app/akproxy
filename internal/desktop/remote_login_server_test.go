//go:build server

package desktop

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	coreauth "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/config"
)

type fixtureRemote struct{ grant remoteLoginFunc }

func (f fixtureRemote) remoteLogin() remoteLoginFunc { return f.grant }

func remoteRuntime(t *testing.T) *Runtime {
	t.Helper()
	r := fixtureRuntime(t)
	r.emit = func(name string, data any) {
		if strings.Contains(name, "code") {
			t.Error("device code broadcast")
		}
	}
	t.Cleanup(r.CancelLogin)
	return r
}

func waitLogin(t *testing.T, r *Runtime, id, phase string) RemoteLoginStatus {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		status := r.RemoteLoginStatus(id)
		if status.Phase == phase {
			return status
		}
		if time.Now().After(deadline) || status.Phase == "failed" || status.Phase == "mismatch" || status.Phase == "expired" {
			t.Fatalf("wanted %s, got %s", phase, status.Phase)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func beginLogin(t *testing.T, r *Runtime, login string, reauth bool) string {
	t.Helper()
	id, err := r.BeginRemoteLogin(login, reauth)
	if err != nil || id == "" {
		t.Fatal("begin remote login", err)
	}
	return id
}

func callbackAddress(t *testing.T, p RemoteLoginStatus) string {
	t.Helper()
	link, err := url.Parse(p.URL)
	if err != nil || link.Scheme != "https" || link.Query().Get("code_challenge") == "" || link.Query().Get("state") == "" || link.Query().Get("redirect_uri") != p.Redirect {
		t.Fatal("invalid OAuth prompt")
	}
	return p.Redirect + "?code=example&state=" + url.QueryEscape(link.Query().Get("state"))
}

func TestRemoteBrowserGrants(t *testing.T) {
	for _, login := range []string{"claude", "gemini", "devin"} {
		t.Run(login, func(t *testing.T) {
			r := remoteRuntime(t)
			service := r.subscriptions().logins[login].service
			if service.remote == nil {
				t.Fatal("missing adapter")
			}
			// Only replace the transport. The SDK generates the grant and consumes
			// the callback using its own PKCE verifier, identity and account format.
			otherAccount := false
			client := &http.Client{Transport: xaiTestTransport(func(req *http.Request) (*http.Response, error) {
				if strings.Contains(req.URL.Path, "token") {
					body, _ := io.ReadAll(req.Body)
					if !strings.Contains(string(body), "code_verifier") || !strings.Contains(string(body), "example") {
						t.Error("bad code exchange")
					}
				}
				data := `{
					"access_token":"fixture", "refresh_token":"refresh", "expires_in":3600, "token_type":"Bearer",
					"account":{"email_address":"person@example.test","email":"person@example.test","uuid":"aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"},
					"organization":{"uuid":"bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb"},
					"token":"fixture", "user_id":"user1", "user_name":"one", "org_id":"org1",
					"id":"10001", "email":"person@example.test", "verified_email":true,
					"cloudaicompanionProject":"cogent-snow-4mnnp", "currentTier":{"id":"free-tier"}
				}`
				if otherAccount {
					data = strings.NewReplacer("person@", "other@", "10001", "20002", "user1", "user2", "one", "two", "aaaaaaaa-", "dddddddd-").Replace(data)
				}
				return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(data)), Request: req}, nil
			})}
			service.remote = fixtureRemote{func(ctx context.Context, cfg *config.Config, provider string, s *remoteSession) (*coreauth.Auth, error) {
				record, err := browserGrantWithClient(ctx, cfg, provider, s, client)
				if err != nil {
					t.Errorf("SDK exchange: %v", err)
				}
				return record, err
			}}
			id := beginLogin(t, r, login, false)
			prompt := waitLogin(t, r, id, "callback")
			if _, err := r.BeginRemoteLogin(login, false); err == nil {
				t.Fatal("second session acquired lock")
			}
			valid := callbackAddress(t, prompt)
			for _, bad := range []string{"invalid", prompt.Redirect, "https://example.org/", valid + "&code=again", valid + "&error=denied", valid + "wrong", strings.Replace(valid, "://", "://other@", 1), strings.Replace(valid, "?", "/extra?", 1)} {
				if !errors.Is(r.SubmitRemoteCallback(id, bad), errInvalidCallback) || r.RemoteLoginStatus(id) != prompt {
					t.Fatal("bad callback consumed grant")
				}
			}
			if err := r.SubmitRemoteCallback(id, valid); err != nil {
				t.Fatal(err)
			}
			if !errors.Is(r.SubmitRemoteCallback(id, valid), errExpiredLogin) {
				t.Fatal("accepted replay")
			}
			if waitLogin(t, r, id, "complete") != (RemoteLoginStatus{Phase: "complete"}) {
				t.Fatal("prompt retained")
			}
			accounts, err := r.SubscriptionAccounts()
			if err != nil || len(accounts[login]) != 1 {
				t.Fatal("account not persisted", err)
			}
			original := accounts[login][0]
			file := filepath.Join(r.paths.Auth, original.ID)
			same := beginLogin(t, r, original.ID, true)
			if err := r.SubmitRemoteCallback(same, callbackAddress(t, waitLogin(t, r, same, "callback"))); err != nil {
				t.Fatal(err)
			}
			waitLogin(t, r, same, "complete")
			before, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			otherAccount = true
			reauth := beginLogin(t, r, original.ID, true)
			if err := r.SubmitRemoteCallback(reauth, callbackAddress(t, waitLogin(t, r, reauth, "callback"))); err != nil {
				t.Fatal(err)
			}
			waitLogin(t, r, reauth, "mismatch")
			after, err := os.ReadFile(file)
			entries, _ := os.ReadDir(r.paths.Auth)
			if err != nil || string(after) != string(before) || len(entries) != 1 {
				t.Fatal("wrong account persisted")
			}
		})
	}
}

func TestRemoteCancelExpireAndRegenerate(t *testing.T) {
	r := remoteRuntime(t)
	id := beginLogin(t, r, "claude", false)
	old := callbackAddress(t, waitLogin(t, r, id, "callback"))
	r.CancelRemoteLogin(id)
	if r.RemoteLoginStatus(id).Phase != "cancelled" {
		t.Fatal("cancel did not release slot")
	}
	next := beginLogin(t, r, "claude", false)
	waitLogin(t, r, next, "callback")
	r.CancelRemoteLogin(id)
	if !errors.Is(r.SubmitRemoteCallback(next, old), errInvalidCallback) {
		t.Fatal("old grant reused")
	}
	r.finishRemote(r.remoteSession(next), "expired")
	if r.RemoteLoginStatus(next) != (RemoteLoginStatus{Phase: "expired"}) {
		t.Fatal("expired grant retained")
	}
	fresh := beginLogin(t, r, "claude", false)
	if callbackAddress(t, waitLogin(t, r, fresh, "callback")) == old {
		t.Fatal("stale state")
	}
	r.CancelLogin()
}

func TestDeviceWorkerFixture(t *testing.T) {
	provider := os.Getenv("AKPROXY_FIXTURE_DEVICE")
	if provider == "" {
		return
	}
	if provider == "codex" {
		fmt.Println("Codex device URL: https://example.test/verify\nCodex device code: TEST-1234")
	} else {
		fmt.Println("To authenticate, please visit:\nhttps://example.test/verify\n\nThen enter this code: TEST-1234")
	}
	time.Sleep(120 * time.Millisecond)
	pipe := os.NewFile(3, "result")
	defer pipe.Close()
	fmt.Fprintf(pipe, `{"id":"fixture.json","provider":%q,"metadata":{"access_token":"fixture","type":%q}}`, provider, provider)
}

func TestRemoteDeviceGrants(t *testing.T) {
	for _, login := range []string{"meta", "copilot", "grok", "kimi", "kimi-ai", "codex"} {
		t.Run(login, func(t *testing.T) {
			r := remoteRuntime(t)
			route := r.subscriptions().logins[login]
			service := route.service
			if service.remote == nil && service.device == nil {
				t.Fatal("missing adapter")
			}
			worker, isWorker := service.remote.(workerDevice)
			if isWorker && !worker.deviceOptions().NoBrowser {
				t.Fatal("worker could open browser")
			}
			service.device = nil
			service.remote = fixtureRemote{func(ctx context.Context, _ *config.Config, p string, s *remoteSession) (*coreauth.Auth, error) {
				if isWorker {
					cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestDeviceWorkerFixture$")
					cmd.Env = append(os.Environ(), "AKPROXY_FIXTURE_DEVICE="+p)
					return runDeviceCommand(cmd, p, s)
				}
				s.receiveDeviceCode("code", DeviceLoginCode{Code: "TEST-1234", URL: "https://example.test/verify"})
				time.Sleep(100 * time.Millisecond)
				return fixtureAccount(p, "fixture.json"), nil
			}}
			id := beginLogin(t, r, login, false)
			if code := waitLogin(t, r, id, "device"); code.Code != "TEST-1234" || code.URL != "https://example.test/verify" {
				t.Fatal("missing device prompt")
			}
			waitLogin(t, r, id, "complete")
			accounts, err := r.SubscriptionAccounts()
			if err != nil || len(accounts[service.id]) != 1 || accounts[service.id][0].Provider != route.Provider {
				t.Fatal("device login not saved", err)
			}
		})
	}
}

func TestCodexDeviceFallback(t *testing.T) {
	r := remoteRuntime(t)
	// The Go test executable has no --device-login entry point.
	id := beginLogin(t, r, "codex", false)
	callbackAddress(t, waitLogin(t, r, id, "callback"))
	r.CancelRemoteLogin(id)
}

func TestRemoteLateGrantCannotOverwriteNewLogin(t *testing.T) {
	r := remoteRuntime(t)
	started, release, returned := make(chan bool), make(chan bool), make(chan bool)
	r.subscriptions().logins["grok"].service.remote = fixtureRemote{func(_ context.Context, _ *config.Config, p string, _ *remoteSession) (*coreauth.Auth, error) {
		close(started)
		<-release
		defer close(returned)
		return fixtureAccount(p, "stale.json"), nil
	}}
	old := beginLogin(t, r, "grok", false)
	awaitResult(t, started)
	r.CancelRemoteLogin(old)
	fresh := beginLogin(t, r, "claude", false)
	close(release)
	awaitResult(t, returned)
	waitLogin(t, r, fresh, "callback")
	if _, err := r.BeginRemoteLogin("devin", false); err == nil {
		t.Fatal("stale cleanup released the new slot")
	}
	if files, err := os.ReadDir(r.paths.Auth); err != nil || len(files) != 0 {
		t.Fatal("cancelled grant reached disk", err)
	}
}
