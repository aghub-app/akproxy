//go:build !server

package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"akproxy/internal/desktop"
	"akproxy/internal/plugins"
)

// Keep plugin installation out of the Wails server build. Never bind the
// underlying service (which also provides trusted local-file operations).
func pluginCall[T any](a *App, fn func(context.Context, *plugins.Service) (T, error)) (T, error) {
	var zero T
	if a.desktop == nil {
		return zero, errNotReady
	}
	s, err := a.desktop.Plugins()
	if err != nil {
		return zero, pluginError(err)
	}
	ctx, cancel := context.WithTimeout(a.ctx, 45*time.Second)
	defer cancel()
	v, err := fn(ctx, s)
	return v, pluginError(err)
}

func pluginError(err error) error {
	if err == nil {
		return nil
	}
	var code plugins.Code
	if errors.Is(err, context.DeadlineExceeded) {
		code = plugins.Timeout
	} else if !errors.As(err, &code) {
		code = plugins.Failed
	}
	return desktop.NewAppError(desktop.ErrCodePlugin, "Plugin operation failed", "", map[string]string{"reason": string(code)})
}

func (a *App) PluginDirectory(refresh bool) ([]plugins.Listing, error) {
	return pluginCall(a, func(ctx context.Context, s *plugins.Service) ([]plugins.Listing, error) {
		if refresh {
			if err := s.RefreshCatalog(ctx); err != nil {
				return nil, err
			}
		}
		return s.Directory(), nil
	})
}

func (a *App) ReviewPlugin(name string) (plugins.Approval, error) {
	return pluginCall(a, func(ctx context.Context, s *plugins.Service) (plugins.Approval, error) { return s.Review(ctx, name) })
}
func (a *App) InstallPlugin(grant plugins.Approval) error {
	_, err := pluginCall(a, func(ctx context.Context, s *plugins.Service) (struct{}, error) {
		return struct{}{}, s.Approve(ctx, grant)
	})
	return err
}

func (a *App) SavePlugin(name, options string, auto bool) error {
	_, err := pluginCall(a, func(ctx context.Context, s *plugins.Service) (struct{}, error) {
		return struct{}{}, s.SaveSettings(ctx, name, options, auto)
	})
	return err
}
func (a *App) EnablePlugin(name string, on bool) error {
	_, err := pluginCall(a, func(ctx context.Context, s *plugins.Service) (struct{}, error) {
		return struct{}{}, s.Enable(ctx, name, on)
	})
	return err
}
func (a *App) RemovePlugin(name string) error {
	_, err := pluginCall(a, func(ctx context.Context, s *plugins.Service) (struct{}, error) {
		return struct{}{}, s.Remove(ctx, name)
	})
	return err
}
func (a *App) ForgetPluginAccount(name, id string) error {
	_, err := pluginCall(a, func(ctx context.Context, s *plugins.Service) (struct{}, error) {
		return struct{}{}, s.Forget(ctx, name, id)
	})
	return err
}
func signedProvider(s *plugins.Service, name, id string) (plugins.Provider, error) {
	p, ok := s.Snapshot().Provider(id)
	if !ok || p.Package != name || !p.SignedIn {
		return plugins.Provider{}, plugins.Unavailable
	}
	return p, nil
}
func (a *App) DiscoverPluginModels(name, id string) ([]string, error) {
	return pluginCall(a, func(ctx context.Context, s *plugins.Service) ([]string, error) {
		p, err := signedProvider(s, name, id)
		if err != nil {
			return nil, err
		}
		return p.Discover(ctx)
	})
}

func (a *App) PluginLoginFields(name, id string, method int, inputs map[string]string) (string, error) {
	return pluginCall(a, func(ctx context.Context, s *plugins.Service) (string, error) {
		p, ok := s.Snapshot().Provider(id)
		if !ok || p.Package != name {
			return "", plugins.Unavailable
		}
		return p.LoginFields(ctx, method, inputs)
	})
}

func (a *App) PluginAccountUsage(name, id string) (desktop.AccountUsage, error) {
	return pluginCall(a, func(ctx context.Context, s *plugins.Service) (desktop.AccountUsage, error) {
		var out desktop.AccountUsage
		p, err := signedProvider(s, name, id)
		if err != nil || !p.Usage {
			return out, plugins.Unavailable
		}
		raw, err := p.ReadUsage(ctx)
		if err != nil {
			return out, err
		}
		var u struct {
			Plan    string
			Windows []struct {
				Name, ResetsAt, Display, BalanceText, Unit string
				Balance                                    *float64
				Used                                       *float64
			}
		}
		if json.Unmarshal(raw, &u) != nil {
			return out, plugins.Invalid
		}
		out.ID, out.Plan = id, u.Plan
		for _, w := range u.Windows {
			window := desktop.UsageWindow{Kind: w.Name, ResetsAt: w.ResetsAt, Display: w.Display, DisplayOnly: w.Used == nil}
			if w.Used != nil {
				window.Used = *w.Used
			}
			if window.Display == "" {
				window.Display = w.BalanceText
			}
			if window.Display == "" && w.Balance != nil {
				window.Display = strings.TrimSpace(strconv.FormatFloat(*w.Balance, 'f', -1, 64) + " " + w.Unit)
			}
			if !window.DisplayOnly || window.Display != "" {
				out.Windows = append(out.Windows, window)
			}
		}
		if len(out.Windows) == 0 {
			return out, plugins.Unavailable
		}
		return out, nil
	})
}

type pluginLoginSlot struct {
	mu     sync.Mutex
	active *pluginAttempt
}
type pluginAttempt struct {
	id     string
	cancel context.CancelFunc
	finish plugins.Complete
}

func (a *App) CancelPluginLogin(token string) {
	l := &a.pluginLogin
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.active != nil && l.active.id == token {
		l.active.cancel()
		l.active = nil
	}
}

// The callback and VM stay in Go. A closed modal can only cancel its own
// attempt, even if a newer login is already underway.
func (a *App) BeginPluginLogin(token, name, id string, method int, key string, inputs map[string]string) (plugins.Authorization, error) {
	var zero plugins.Authorization
	if a.desktop == nil {
		return zero, errNotReady
	}
	s, err := a.desktop.Plugins()
	if err != nil {
		return zero, pluginError(err)
	}
	p, ok := s.Snapshot().Provider(id)
	if token == "" || !ok || p.Package != name || method < 0 || method >= len(p.Methods) {
		return zero, pluginError(plugins.Unavailable)
	}
	ctx, cancel := context.WithTimeout(a.ctx, 15*time.Minute)
	attempt := &pluginAttempt{id: token, cancel: cancel}
	l := &a.pluginLogin
	l.mu.Lock()
	if l.active != nil {
		l.active.cancel()
	}
	l.active = attempt
	l.mu.Unlock()
	context.AfterFunc(ctx, func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		if l.active == attempt {
			l.active = nil
		}
	})
	auth, finish, err := p.Login(ctx, method, key, inputs)
	if err != nil || finish == nil {
		cancel()
		return zero, pluginError(err)
	}
	if auth.URL != "" {
		u, e := url.Parse(auth.URL)
		if e != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" || u.User != nil {
			cancel()
			return zero, pluginError(plugins.Denied)
		}
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.active != attempt || ctx.Err() != nil {
		cancel()
		return zero, pluginError(plugins.Unavailable)
	}
	attempt.finish = finish
	return auth, nil
}
func (a *App) CompletePluginLogin(token, code string) error {
	l := &a.pluginLogin
	l.mu.Lock()
	current := l.active
	if current == nil || current.id != token || current.finish == nil {
		l.mu.Unlock()
		return pluginError(plugins.Unavailable)
	}
	finish := current.finish
	current.finish = nil
	l.mu.Unlock()
	defer current.cancel()
	_, err := finish(code)
	return pluginError(err)
}
