package desktop

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/auth"
	coreauth "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
)

func (r *Runtime) Login(provider string) error {
	route, ok := r.subscriptions().logins[provider]
	if !ok {
		return NewAppError(ErrCodeUnsupportedProvider, "这个上游不能用浏览器登录", "", map[string]string{"reason": "browser_login"})
	}
	return r.login(route, nil)
}

// ReauthorizeAccount updates only the selected saved login.
func (r *Runtime) ReauthorizeAccount(id string) error {
	route, target, err := r.reauthorization(id)
	if err != nil {
		return err
	}
	return r.login(route, target)
}

func (r *Runtime) reauthorization(id string) (loginRoute, *reauthTarget, error) {
	if !filepath.IsLocal(id) || strings.TrimSpace(id) == "" {
		return loginRoute{}, nil, NewAppError(ErrCodeInvalidAccount, "账号无效", "", nil)
	}
	records, err := r.accountRecords()
	if err != nil {
		return loginRoute{}, nil, err
	}
	for _, record := range records {
		if record == nil || record.ID != id {
			continue
		}
		route, ok := r.subscriptions().providers[record.Provider]
		if !ok {
			return loginRoute{}, nil, NewAppError(ErrCodeUnsupportedProvider, "这个上游不能用浏览器登录", "", map[string]string{"reason": "browser_login"})
		}
		return route, &reauthTarget{ID: id, Provider: route.Provider}, nil
	}
	return loginRoute{}, nil, NewAppError(ErrCodeNotFound, "账号不存在", "", map[string]string{"resource": "account"})
}

func (r *Runtime) login(route loginRoute, target *reauthTarget) error {
	r.loginMu.Lock()
	if r.loginCancel != nil {
		r.loginMu.Unlock()
		return NewAppError(ErrCodeLoginInProgress, "已经有一个登录在进行", "", nil)
	}
	timeout := 6 * time.Minute
	if route.service.device != nil {
		timeout = 15 * time.Minute
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	r.loginCancel = cancel
	r.loginMu.Unlock()
	r.emit("server:status", mustStatus(r))

	release := func() {
		cancel()
		r.loginMu.Lock()
		r.loginCancel = nil
		r.loginMu.Unlock()
		r.emit("server:status", mustStatus(r))
	}

	type outcome struct {
		record *coreauth.Auth
		err    error
	}
	done := make(chan outcome, 1)
	go func() {
		record, err := r.loginWithSDK(ctx, route, target)
		done <- outcome{record: record, err: err}
	}()

	var result outcome
	select {
	case result = <-done:
	case <-ctx.Done():
		unblockCallbackLogin(route, nil)
		release()
		return NewAppError(ErrCodeLoginCancelled, "登录已取消", "", nil)
	}
	release()

	if result.err != nil {
		if errors.Is(result.err, context.Canceled) || errors.Is(result.err, context.DeadlineExceeded) {
			return NewAppError(ErrCodeLoginCancelled, "登录已取消", "", nil)
		}
		var appErr *AppError
		if errors.As(result.err, &appErr) && appErr != nil {
			return appErr
		}
		classified := ClassifyError(result.err)
		if classified.Code != ErrCodeUnknown {
			return classified
		}
		return WrapAppError(ErrCodeLoginFailed, "登录失败: "+result.err.Error(), "", nil, result.err)
	}
	if result.record == nil {
		return NewAppError(ErrCodeLoginFailed, "登录失败: 上游没有返回账号", "", map[string]string{"reason": "no_account"})
	}
	label := accountLabel(result.record)
	r.emit("login:done", Account{ID: result.record.ID, Provider: result.record.Provider, Label: label})
	return nil
}

// loginWithSDK runs the SDK login. Some authenticators ignore context
// cancellation, so the caller must not hold the login slot while it blocks.
func (r *Runtime) loginWithSDK(ctx context.Context, route loginRoute, target *reauthTarget) (*coreauth.Auth, error) {
	return r.authenticate(ctx, route, target, nil)
}

func (r *Runtime) authenticate(ctx context.Context, route loginRoute, target *reauthTarget, session *remoteSession) (*coreauth.Auth, error) {
	cfg, err := loadConfig(r.paths.Config)
	if err != nil {
		return nil, err
	}
	cfg.AuthDir = r.paths.Auth
	proxy, err := outboundConfig(cfg.ProxyURL)
	if err != nil {
		return nil, err
	}
	cfg.ProxyURL = proxy.HTTPSProxy
	if route.TokenHost != "" && cfg.ProxyURL != "" {
		target := &url.URL{Scheme: "https", Host: route.TokenHost}
		if u, err := proxy.ProxyFunc()(target); err != nil {
			return nil, err
		} else if u == nil {
			cfg.ProxyURL = "direct"
		}
	}
	var store coreauth.Store = r.accountStore()
	authenticator := route.Authenticator
	if device := route.service.device; device != nil {
		client := outboundClient(30*time.Second, proxy.ProxyFunc())
		defer client.CloseIdleConnections()
		emit := r.emit
		if session != nil {
			emit = session.receiveDeviceCode
		}
		authenticator = device.DeviceAuth(emit, client)
	} else if session != nil && route.service.remote != nil {
		authenticator = remoteAuthenticator{Authenticator: route.Authenticator, provider: route.service.remote, session: session}
	}
	if route.service.device != nil || session != nil {
		store = cancelCheckStore{Store: store}
	}
	if target != nil {
		store = sameAccountStore{Store: store, target: *target, authDir: r.paths.Auth}
	}
	record, _, err := auth.NewManager(store, authenticator).Login(ctx, route.Provider, cfg, &auth.LoginOptions{NoBrowser: session != nil && session.unblock == nil})
	return record, err
}

// CancelLogin stops the login that is waiting.
func (r *Runtime) CancelLogin() {
	r.loginMu.Lock()
	cancel := r.loginCancel
	r.loginMu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func unblockCallbackLogin(route loginRoute, authDone <-chan struct{}) {
	if route.CallbackPort == 0 {
		return
	}
	url := fmt.Sprintf("http://127.0.0.1:%d%s?error=login_cancelled", route.CallbackPort, route.CallbackPath)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	// Codex may still be binding its callback port when cancellation arrives.
	// finishRemote retains the login slot throughout this bounded wait.
	for {
		select {
		case <-authDone:
			return
		default:
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			return
		}
		resp, err := client.Do(req)
		if err == nil {
			resp.Body.Close()
			if authDone != nil {
				select {
				case <-authDone:
				case <-ctx.Done():
				}
			}
			return
		}
		if authDone == nil {
			return
		}
		select {
		case <-authDone:
			return
		case <-ctx.Done():
			return
		case <-time.After(50 * time.Millisecond):
		}
	}
}

type cancelCheckStore struct{ coreauth.Store }

func (s cancelCheckStore) Save(ctx context.Context, record *coreauth.Auth) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	return s.Store.Save(ctx, record)
}
