package desktop

import (
	"context"
	"errors"
	"fmt"
	"net"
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

type fixtureLogin struct {
	provider string
	login    func(context.Context) (*coreauth.Auth, error)
}

func (fixture fixtureLogin) Provider() string    { return fixture.provider }
func (fixtureLogin) RefreshLead() *time.Duration { return nil }
func (fixture fixtureLogin) Login(ctx context.Context, _ *config.Config, _ *auth.LoginOptions) (*coreauth.Auth, error) {
	return fixture.login(ctx)
}

func fixtureAccount(provider, id string) *coreauth.Auth {
	return &coreauth.Auth{ID: id, FileName: id, Provider: provider, Metadata: map[string]any{"type": provider, "email": id + "@example.test", "access_token": "fixture-token"}}
}

type fixtureBrowser struct {
	spec   Spec
	routes []BrowserRoute
}

func (browser fixtureBrowser) Spec() Spec                    { return browser.spec }
func (browser fixtureBrowser) BrowserRoutes() []BrowserRoute { return browser.routes }

func browserFixture(login func(context.Context) (*coreauth.Auth, error)) fixtureBrowser {
	return fixtureBrowser{
		spec:   Spec{ID: "extra", Name: "Extra", Aliases: []string{"test-web"}, ExcludeTemplates: []string{"extra-plan"}, CatalogByProvider: map[string]string{"extra-sdk": "extra-catalog"}},
		routes: []BrowserRoute{{LoginID: "extra-site", Provider: "extra-sdk", LegacyProviders: []string{"extra.old"}, Authenticator: fixtureLogin{"extra-sdk", login}}},
	}
}

func fixtureRuntime(t *testing.T, adapters ...Adapter) *Runtime {
	t.Helper()
	registry, err := NewRegistry(append(builtinSubscriptions(), adapters...)...)
	if err != nil {
		t.Fatal(err)
	}
	runtime := newTestRuntimeWithCatalog(t, nil)
	runtime.catalog.subscriptions = registry
	return runtime
}

func awaitResult[Value any](t *testing.T, result <-chan Value) Value {
	t.Helper()
	select {
	case value := <-result:
		return value
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for result")
		panic("unreachable")
	}
}

func TestCancelLoginFreesSlotWhileSDKStillBlocking(t *testing.T) {
	blocked, release := make(chan struct{}), make(chan struct{})
	defer close(release)
	browser := browserFixture(func(context.Context) (*coreauth.Auth, error) { close(blocked); <-release; return nil, context.Canceled })
	browser.routes = append(browser.routes, BrowserRoute{LoginID: "second", Provider: "second", Authenticator: fixtureLogin{"second", func(context.Context) (*coreauth.Auth, error) { return nil, errors.New("boom") }}})
	runtime := fixtureRuntime(t, browser)
	done := make(chan error, 1)
	go func() { done <- runtime.Login("extra-site") }()
	awaitResult(t, blocked)
	if err := runtime.Login("second"); err == nil || err.Error() != "已经有一个登录在进行" {
		t.Fatalf("busy slot: %v", err)
	}
	runtime.CancelLogin()
	if err := awaitResult(t, done); err == nil || err.Error() != "登录已取消" {
		t.Fatalf("cancel: %v", err)
	}
	if err := runtime.Login("second"); err == nil || err.Error() != "登录失败: boom" {
		t.Fatalf("follow-up login: %v", err)
	}
}

func TestCancelLoginUnblocksCallbackServer(t *testing.T) {
	blocked, callback := make(chan struct{}), make(chan string, 1)
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, req *http.Request) { callback <- req.URL.RequestURI() }))
	defer server.Close()
	release := make(chan struct{})
	defer close(release)
	browser := browserFixture(func(ctx context.Context) (*coreauth.Auth, error) {
		close(blocked)
		<-release
		return nil, ctx.Err()
	})
	browser.routes[0].CallbackPort = server.Listener.Addr().(*net.TCPAddr).Port
	browser.routes[0].CallbackPath = "/extra/callback"
	runtime := fixtureRuntime(t, browser)
	done := make(chan error, 1)
	go func() { done <- runtime.Login("extra-site") }()
	awaitResult(t, blocked)
	runtime.CancelLogin()
	if err := awaitResult(t, done); err == nil || err.Error() != "登录已取消" {
		t.Fatalf("cancel: %v", err)
	}
	if path := awaitResult(t, callback); path != "/extra/callback?error=login_cancelled" {
		t.Fatalf("callback: %s", path)
	}
}

func TestBrowserAdapterLoginAndReauthorization(t *testing.T) {
	id := "browser.json"
	browser := browserFixture(func(ctx context.Context) (*coreauth.Auth, error) {
		if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) < 5*time.Minute || time.Until(deadline) > 6*time.Minute {
			return nil, errors.New("wrong browser deadline")
		}
		return fixtureAccount("extra-sdk", id), nil
	})
	runtime := fixtureRuntime(t, browser)
	var saved []string
	runtime.emit = func(event string, data any) {
		if event == "login:done" {
			saved = append(saved, data.(Account).ID)
		}
	}
	if err := runtime.Login("extra-site"); err != nil {
		t.Fatal(err)
	}
	if err := runtime.Login("extra.old"); err == nil {
		t.Fatal("legacy credential opened a new login")
	}
	accounts, err := runtime.SubscriptionAccounts()
	if err != nil || len(accounts["extra"]) != 1 || accounts["extra"][0].Provider != "extra-sdk" {
		t.Fatalf("groups: %+v, %v", accounts, err)
	}
	if err := runtime.ReauthorizeAccount(id); err != nil {
		t.Fatal(err)
	}
	id = "other.json"
	if err := runtime.ReauthorizeAccount("browser.json"); err == nil || !strings.Contains(err.Error(), "不是所选账号") {
		t.Fatalf("wrong-account reauth: %v", err)
	}
	if _, err := os.Stat(filepath.Join(runtime.paths.Auth, id)); !os.IsNotExist(err) || strings.Join(saved, ",") != "browser.json,browser.json" {
		t.Fatalf("saved: %v, %v", saved, err)
	}
}

func TestLegacyKimiReauthorizesOnlyInternationalAccount(t *testing.T) {
	routes := kimiSubscription{}.BrowserRoutes()
	for index, route := range routes {
		routes[index].Authenticator = fixtureLogin{route.Provider, func(context.Context) (*coreauth.Auth, error) {
			if route.LoginID != "kimi-ai" {
				return nil, fmt.Errorf("wrong login site: %s", route.LoginID)
			}
			return fixtureAccount(route.Provider, "kimi-saved.json"), nil
		}}
	}
	registry, err := NewRegistry(fixtureBrowser{kimiSubscription{}.Spec(), routes})
	if err != nil {
		t.Fatal(err)
	}
	runtime := newTestRuntimeWithCatalog(t, nil)
	runtime.catalog.subscriptions = registry
	if _, err := runtime.accountStore().Save(t.Context(), fixtureAccount("kimi.ai", "kimi-saved.json")); err != nil {
		t.Fatal(err)
	}
	if err := runtime.ReauthorizeAccount("kimi-saved.json"); err != nil {
		t.Fatal(err)
	}
	accounts, err := runtime.SubscriptionAccounts()
	if err != nil || len(accounts["kimi"]) != 1 || accounts["kimi"][0].Provider != "kimi-ai" {
		t.Fatalf("reauthorized accounts: %+v, %v", accounts, err)
	}
}
