package desktop

import (
	"context"
	"crypto/rand"
	"errors"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/auth"
	coreauth "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/config"
)

// RemoteLoginStatus is only returned through authenticated bindings. It never
// contains the device secret, PKCE verifier, callback code or account tokens.
type RemoteLoginStatus struct {
	Phase    string `json:"phase"`
	URL      string `json:"url,omitempty"`
	Code     string `json:"code,omitempty"`
	Redirect string `json:"redirect,omitempty"`
}

type DeviceLoginCode struct {
	Code string `json:"code"`
	URL  string `json:"url"`
}

type remoteLoginFunc func(context.Context, *config.Config, string, *remoteSession) (*coreauth.Auth, error)
type remoteProvider interface{ remoteLogin() remoteLoginFunc }

// Desktop CLI and Server need a pollable prompt. Native desktop login
// passes no session and keeps the SDK's interactive authenticator.
func (kimiSubscription) remoteLogin() remoteLoginFunc { return kimiGrant }
func (grokSubscription) remoteLogin() remoteLoginFunc { return workerGrant }

func kimiGrant(ctx context.Context, cfg *config.Config, provider string, s *remoteSession) (*coreauth.Auth, error) {
	domain := auth.KimiCredentialDomain(provider, nil, nil)
	svc := auth.NewKimiLogin(cfg, domain)
	grant, err := svc.StartDeviceFlow(ctx)
	if err != nil {
		return nil, err
	}
	link := grant.VerificationURIComplete
	if link == "" {
		link = grant.VerificationURI
	}
	if !s.showDevice(grant.UserCode, link) {
		return nil, errDeviceUnavailable
	}
	return auth.CompleteKimiDeviceLogin(ctx, svc, grant, provider, domain)
}

type remoteAuthenticator struct {
	auth.Authenticator
	provider remoteProvider
	session  *remoteSession
}

func (a remoteAuthenticator) Login(ctx context.Context, cfg *config.Config, _ *auth.LoginOptions) (*coreauth.Auth, error) {
	return a.provider.remoteLogin()(ctx, cfg, a.Provider(), a.session)
}

type remoteSession struct {
	id       string
	ctx      context.Context
	cancel   context.CancelFunc
	mu       sync.Mutex
	status   RemoteLoginStatus
	state    string
	callback chan string
	unblock  func()
}

func (r *Runtime) BeginRemoteLogin(id string, reauthorize bool) (string, error) {
	route := r.subscriptions().logins[id]
	var target *reauthTarget
	if reauthorize {
		var err error
		route, target, err = r.reauthorization(id)
		if err != nil {
			return "", err
		}
	}
	if route.service == nil {
		return "", NewAppError(ErrCodeUnsupportedProvider, "这个上游不能用浏览器登录", "", map[string]string{"reason": "browser_login"})
	}
	r.loginMu.Lock()
	if r.loginCancel != nil {
		r.loginMu.Unlock()
		return "", NewAppError(ErrCodeLoginInProgress, "已经有一个登录在进行", "", nil)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	s := &remoteSession{id: rand.Text(), ctx: ctx, cancel: cancel, status: RemoteLoginStatus{Phase: "pending"}, callback: make(chan string, 1)}
	r.remote = s
	r.loginCancel = func() { r.finishRemote(s, "cancelled") }
	// The desktop build uses its native browser callback listener. Device
	// adapters and remote grants publish progress on this session.
	var authDone chan struct{}
	if route.service.remote == nil && route.service.device == nil {
		if route.Provider == "codex" {
			authDone = make(chan struct{})
		}
		s.unblock = func() { unblockCallbackLogin(route, authDone) }
	}
	r.loginMu.Unlock()
	go func() {
		_, err := r.authenticate(ctx, route, target, s)
		if authDone != nil {
			close(authDone)
		}
		phase := "complete"
		switch {
		case errors.Is(ctx.Err(), context.DeadlineExceeded), errors.Is(err, context.DeadlineExceeded):
			phase = "expired"
		case errors.Is(err, errWrongAccount):
			phase = "mismatch"
		case err != nil:
			phase = "failed"
		}
		r.finishRemote(s, phase)
	}()
	context.AfterFunc(ctx, func() { r.finishRemote(s, "expired") })
	return s.id, nil
}

// Release only the slot that started this work. A cancelled SDK call can
// finish after a new sign-in has begun.
func (r *Runtime) finishRemote(s *remoteSession, phase string) {
	r.loginMu.Lock()
	if r.remote != s || s.cancel == nil {
		r.loginMu.Unlock()
		return
	}
	s.mu.Lock()
	s.cancel()
	s.cancel = nil
	s.status = RemoteLoginStatus{Phase: phase}
	s.state = ""
	s.mu.Unlock()
	if s.unblock != nil && (phase == "cancelled" || phase == "expired") {
		// Keep the slot occupied until the old callback listener has been
		// signalled. Its cancellation must never reach a subsequent login.
		r.loginMu.Unlock()
		s.unblock()
		r.loginMu.Lock()
	}
	r.loginCancel = nil
	r.loginMu.Unlock()
	if phase == "complete" {
		r.emit("login:done", nil)
	}
	r.emit("server:status", mustStatus(r))
}

func (r *Runtime) remoteSession(id string) *remoteSession {
	r.loginMu.Lock()
	defer r.loginMu.Unlock()
	if r.remote != nil && r.remote.id == id {
		return r.remote
	}
	return nil
}

func (r *Runtime) RemoteLoginStatus(id string) RemoteLoginStatus {
	s := r.remoteSession(id)
	if s == nil {
		return RemoteLoginStatus{Phase: "expired"}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.status
}

func (r *Runtime) CancelRemoteLogin(id string) {
	if s := r.remoteSession(id); s != nil {
		r.finishRemote(s, "cancelled")
	}
}

func (s *remoteSession) receiveDeviceCode(_ string, data any) {
	if code, ok := data.(DeviceLoginCode); ok {
		s.showDevice(code.Code, code.URL)
	}
}

func (s *remoteSession) showDevice(code, link string) bool {
	u, err := url.Parse(link)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || strings.TrimSpace(code) == "" {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ctx.Err() != nil {
		return false
	}
	s.status = RemoteLoginStatus{Phase: "device", URL: link, Code: code}
	return true
}

func localCallback(raw string) (*url.URL, bool) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme != "http" || u.User != nil || u.Fragment != "" || u.Port() == "" || (u.Hostname() != "localhost" && u.Hostname() != "127.0.0.1") {
		return nil, false
	}
	return u, true
}

// Never request the pasted URL. Only the SDK-generated redirect, state and
// private grant data may determine the exchange.
func (r *Runtime) SubmitRemoteCallback(id, raw string) error {
	s := r.remoteSession(id)
	if s == nil {
		return errExpiredLogin
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.status.Phase != "callback" || s.ctx.Err() != nil {
		return errExpiredLogin
	}
	actual, ok := localCallback(raw)
	want, valid := localCallback(s.status.Redirect)
	if !ok || !valid || actual.Port() != want.Port() || actual.EscapedPath() != want.EscapedPath() {
		return errInvalidCallback
	}
	q, err := url.ParseQuery(actual.RawQuery)
	code := strings.TrimSpace(q.Get("code"))
	if err != nil || len(q["code"]) != 1 || code == "" || strings.Contains(code, "#") || len(q["state"]) != 1 || q.Get("state") != s.state || q.Has("error") {
		return errInvalidCallback
	}
	s.status = RemoteLoginStatus{Phase: "submitting"}
	s.callback <- code
	return nil
}

var (
	errInvalidCallback = NewAppError(ErrCodeInvalidCallback, "请粘贴本次授权完成后的完整本机跳转地址", "", nil)
	errExpiredLogin    = NewAppError(ErrCodeLoginExpired, "本次授权链接已超时失效。", "", nil)
)
