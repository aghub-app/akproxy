//go:build !server

package desktop

import (
	"context"
	"net"
	"net/http"
	"testing"
	"time"

	coreauth "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
)

func TestCancelDuringCodexCallbackStartup(t *testing.T) {
	r := fixtureRuntime(t)
	route := r.subscriptions().logins["codex"]
	reserved, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := reserved.Addr().String()
	route.CallbackPort = reserved.Addr().(*net.TCPAddr).Port
	reserved.Close()
	started := make(chan bool, 1)
	stopped := make(chan error, 1)
	// Like the SDK callback waiter, wait for the callback rather than ctx.
	// Force cancellation to land after Login starts but before it binds.
	route.Authenticator = fixtureLogin{route.Provider, func(ctx context.Context) (*coreauth.Auth, error) {
		started <- true
		<-ctx.Done()
		time.Sleep(100 * time.Millisecond)
		ln, err := net.Listen("tcp4", addr)
		if err != nil {
			stopped <- err
			return nil, err
		}
		callback := make(chan struct{}, 1)
		srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			if req.URL.RequestURI() == "/auth/callback?error=login_cancelled" {
				callback <- struct{}{}
			}
		})}
		go srv.Serve(ln)
		select {
		case <-callback:
		case <-time.After(2 * time.Second):
			err = context.DeadlineExceeded
		}
		srv.Shutdown(context.Background())
		stopped <- err
		return nil, ctx.Err()
	}}
	r.subscriptions().logins["codex"] = route
	id, err := r.BeginRemoteLogin("codex", false)
	if err != nil {
		t.Fatal(err)
	}
	awaitResult(t, started)
	r.CancelRemoteLogin(id)
	if err := awaitResult(t, stopped); err != nil {
		t.Fatal("late callback listener missed cancellation", err)
	}
	ln, err := net.Listen("tcp4", addr)
	if err != nil {
		t.Fatal(err)
	}
	ln.Close()
}
