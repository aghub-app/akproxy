package desktop

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/auth"
	sdkcopilot "github.com/router-for-me/CLIProxyAPI/v8/sdk/auth/copilot"
	coreauth "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/config"
)

type CopilotLoginCode = DeviceLoginCode

type copilotAuthenticator struct {
	emit     func(string, any)
	client   *http.Client
	start    func(context.Context, *http.Client) (sdkcopilot.DeviceCode, error)
	complete func(context.Context, *http.Client, sdkcopilot.DeviceCode) (*coreauth.Auth, error)
}

var _ auth.Authenticator = copilotAuthenticator{}

func (copilotAuthenticator) Provider() string { return sdkcopilot.Provider }

func (copilotAuthenticator) RefreshLead() *time.Duration {
	lead := 5 * time.Minute
	return &lead
}

func (a copilotAuthenticator) Login(ctx context.Context, cfg *config.Config, _ *auth.LoginOptions) (*coreauth.Auth, error) {
	if cfg == nil {
		return nil, NewAppError(ErrCodeLoginFailed, "GitHub Copilot 配置不可用", "", map[string]string{"provider": "GitHub Copilot", "reason": "config"})
	}
	if ctx == nil {
		ctx = context.Background()
	}
	client := a.client
	if client == nil {
		proxy, err := outboundConfig(cfg.ProxyURL)
		if err != nil {
			return nil, err
		}
		client = outboundClient(30*time.Second, proxy.ProxyFunc())
		defer client.CloseIdleConnections()
	}

	start := a.start
	if start == nil {
		start = sdkcopilot.StartDeviceFlow
	}
	complete := a.complete
	if complete == nil {
		complete = auth.CompleteCopilotDeviceLogin
	}

	device, err := start(ctx, client)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, WrapAppError(ErrCodeLoginFailed, "获取 GitHub Copilot 验证码失败", "", map[string]string{"provider": "GitHub Copilot", "reason": "code_request"}, err)
	}
	verificationURL := strings.TrimSpace(device.VerificationURI)
	if strings.TrimSpace(device.DeviceCode) == "" || strings.TrimSpace(device.UserCode) == "" || verificationURL == "" {
		return nil, NewAppError(ErrCodeLoginFailed, "GitHub Copilot 没有返回有效的验证码或验证链接", "", map[string]string{"provider": "GitHub Copilot", "reason": "invalid_code"})
	}
	parsedURL, err := url.Parse(verificationURL)
	if err != nil || parsedURL.Scheme != "https" || parsedURL.User != nil || !copilotVerificationHost(parsedURL.Hostname()) {
		return nil, NewAppError(ErrCodeLoginFailed, "GitHub Copilot 返回了无效的验证链接", "", map[string]string{"provider": "GitHub Copilot", "reason": "invalid_url"})
	}
	if a.emit != nil && ctx.Err() == nil {
		a.emit(copilotSubscription{}.DeviceEvent(), CopilotLoginCode{Code: device.UserCode, URL: verificationURL})
	}

	limit := 15 * time.Minute
	if device.ExpiresIn > 0 {
		limit = min(limit, time.Duration(device.ExpiresIn)*time.Second)
	}
	pollCtx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()

	record, err := complete(pollCtx, client, device)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if pollCtx.Err() != nil {
			return nil, NewAppError(ErrCodeDeviceCodeExpired, "GitHub Copilot 验证码已过期", "", map[string]string{"provider": "GitHub Copilot"})
		}
		if strings.Contains(err.Error(), "denied") {
			return nil, NewAppError(ErrCodeDeviceAuthDenied, "GitHub Copilot 授权已拒绝", "", map[string]string{"provider": "GitHub Copilot"})
		}
		return nil, WrapAppError(ErrCodeLoginFailed, "GitHub Copilot 授权失败", "", map[string]string{"provider": "GitHub Copilot"}, err)
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return record, nil
}

func copilotVerificationHost(host string) bool {
	host = strings.ToLower(host)
	return host == "github.com" || strings.HasSuffix(host, ".github.com")
}
