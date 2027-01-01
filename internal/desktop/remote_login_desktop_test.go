//go:build !server

package desktop

import (
	"context"
	"errors"
	"strings"
	"testing"

	coreauth "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/config"
)

type desktopGrantFixture struct{ grant remoteLoginFunc }

func (f desktopGrantFixture) remoteLogin() remoteLoginFunc { return f.grant }

func TestDesktopCLIDeviceLogin(t *testing.T) {
	for _, tc := range []struct{ service, site, want string }{
		{"kimi", "kimi", "kimi"},
		{"kimi", "kimi-ai", "kimi-ai"},
		{"kimi.ai", "", "kimi-ai"},
		{"grok", "grok", "grok"},
	} {
		t.Run(tc.service+"/"+tc.site, func(t *testing.T) {
			r := fixtureRuntime(t)
			t.Cleanup(r.CancelLogin)
			registry := r.subscriptions()
			route := registry.logins[tc.want]
			if route.service.remote == nil || route.service.remote.remoteLogin() == nil {
				t.Fatal("missing desktop CLI device grant")
			}
			_, worker := route.service.remote.(workerDevice)
			if worker != (tc.want == "grok") {
				t.Fatal("wrong device grant")
			}
			// Neither path may invoke a real SDK login, even on regression.
			native := make(chan bool, 1)
			route.Authenticator = fixtureLogin{route.Provider, func(context.Context) (*coreauth.Auth, error) {
				native <- true
				return nil, errors.New("native fixture")
			}}
			registry.logins[tc.want] = route
			shown := make(chan string, 1)
			route.service.remote = desktopGrantFixture{func(ctx context.Context, _ *config.Config, provider string, s *remoteSession) (*coreauth.Auth, error) {
				if worker {
					readDevicePrompt(strings.NewReader("https://example.test/verify\nThen enter this code: TEST-1234\n"), s)
				} else {
					s.showDevice("TEST-1234", "https://example.test/verify")
				}
				shown <- provider
				<-ctx.Done()
				return nil, ctx.Err()
			}}
			start, err := r.StartLogin(tc.service, tc.site, "", "")
			if err != nil || start.Session == "" || awaitResult(t, shown) != route.Provider {
				t.Fatal("start device login", err)
			}
			if got := r.RemoteLoginStatus(start.Session); got != (RemoteLoginStatus{Phase: "device", Code: "TEST-1234", URL: "https://example.test/verify"}) {
				t.Fatal("missing device prompt")
			}
			r.CancelRemoteLogin(start.Session)
			if r.RemoteLoginStatus(start.Session) != (RemoteLoginStatus{Phase: "cancelled"}) {
				t.Fatal("cancel retained the device prompt")
			}
			if _, err := r.loginWithSDK(t.Context(), route, nil); err == nil || !awaitResult(t, native) {
				t.Fatal("native desktop login did not use the interactive authenticator")
			}
		})
	}
}
