//go:build server

package desktop

import (
	"context"
	"crypto/rand"
	"errors"
	"net/http"
	"net/url"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/auth"
	coreauth "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/config"
)

func (claudeSubscription) remoteLogin() remoteLoginFunc { return browserGrant }
func (geminiSubscription) remoteLogin() remoteLoginFunc { return browserGrant }
func (devinSubscription) remoteLogin() remoteLoginFunc  { return browserGrant }
func (kimiSubscription) remoteLogin() remoteLoginFunc   { return kimiGrant }
func (grokSubscription) remoteLogin() remoteLoginFunc   { return workerGrant }
func (codexSubscription) remoteLogin() remoteLoginFunc {
	return func(ctx context.Context, cfg *config.Config, provider string, s *remoteSession) (*coreauth.Auth, error) {
		record, err := workerGrant(ctx, cfg, provider, s)
		if errors.Is(err, errDeviceUnavailable) && ctx.Err() == nil {
			return browserGrant(ctx, cfg, provider, s)
		}
		return record, err
	}
}

func browserGrant(ctx context.Context, cfg *config.Config, provider string, s *remoteSession) (*coreauth.Auth, error) {
	return browserGrantWithClient(ctx, cfg, provider, s, nil)
}

func browserGrantWithClient(ctx context.Context, cfg *config.Config, provider string, s *remoteSession, client *http.Client) (*coreauth.Auth, error) {
	state := rand.Text()
	grant, err := auth.BeginBrowserLogin(ctx, cfg, provider, state, false)
	if err != nil {
		return nil, err
	}
	link, err := url.Parse(grant.URL)
	if err != nil || link.Scheme != "https" || link.Host == "" || link.User != nil || link.Query().Get("state") != state {
		return nil, errors.New("invalid authorization link")
	}
	redirect := link.Query().Get("redirect_uri")
	if _, ok := localCallback(redirect); !ok {
		return nil, errInvalidCallback
	}
	limit := 6 * time.Minute
	if grant.Lifetime > 0 {
		limit = min(limit, grant.Lifetime)
	}
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	s.mu.Lock()
	if ctx.Err() != nil {
		s.mu.Unlock()
		return nil, ctx.Err()
	}
	s.state = state
	s.status = RemoteLoginStatus{Phase: "callback", URL: grant.URL, Redirect: redirect}
	s.mu.Unlock()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case code := <-s.callback:
		return auth.CompleteBrowserLogin(ctx, cfg, grant.SessionProvider, state, code, grant.SessionData, client)
	}
}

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
