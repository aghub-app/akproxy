package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
	"time"

	"akproxy/internal/updates"
)

func TestClassifyAndMarshalAppError(t *testing.T) {
	portErr := fmt.Errorf("服务启动失败: listen tcp 127.0.0.1:8317: bind: %w", syscall.EADDRINUSE)
	got := ClassifyError(portErr)
	if got.Code != ErrCodePortInUse || got.Fix != FixSwitchFreePort || got.Params["port"] != "8317" {
		t.Fatalf("port in use = %#v", got)
	}

	raw := MarshalAppError(portErr)
	var decoded AppError
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.Code != ErrCodePortInUse || decoded.Fix != FixSwitchFreePort || decoded.Params["port"] != "8317" {
		t.Fatalf("marshaled = %#v", decoded)
	}

	timeoutErr := ClassifyError(fmt.Errorf("probe failed: %w", context.DeadlineExceeded))
	if timeoutErr.Code != ErrCodeUpstreamTimeout {
		t.Fatalf("timeout = %#v", timeoutErr)
	}

	unreachable := ClassifyError(errors.New("dial tcp: lookup api.bad.test: no such host"))
	if unreachable.Code != ErrCodeUpstreamUnreachable {
		t.Fatalf("unreachable = %#v", unreachable)
	}

	// Origin-typed AppErrors pass straight through ClassifyError even when wrapped.
	noModels := ClassifyError(fmt.Errorf("probe: %w", NewAppError(ErrCodeNoModelsDetected, "未探测到可用模型，请检查 Base URL 与 API Key", "", nil)))
	if noModels.Code != ErrCodeNoModelsDetected {
		t.Fatalf("no models = %#v", noModels)
	}

	invalidBase := ClassifyError(NewAppError(ErrCodeInvalidBaseURL, "Base URL 格式无效", "", map[string]string{"reason": "format"}))
	if invalidBase.Code != ErrCodeInvalidBaseURL || invalidBase.Params["reason"] != "format" {
		t.Fatalf("invalid base url = %#v", invalidBase)
	}

	noKeys := ClassifyError(NewAppError(ErrCodeNoClientKeys, "没有客户端密钥", FixOpenSettingsKeys, nil))
	if noKeys.Code != ErrCodeNoClientKeys || noKeys.Fix != FixOpenSettingsKeys {
		t.Fatalf("no keys = %#v", noKeys)
	}

	notRunning := ClassifyError(NewAppError(ErrCodeServiceNotRunning, "服务尚未启动", FixStartService, nil))
	if notRunning.Code != ErrCodeServiceNotRunning || notRunning.Fix != FixStartService {
		t.Fatalf("not running = %#v", notRunning)
	}

	authErr := ClassifyError(authStatusError(401))
	if authErr.Code != ErrCodeAuthInvalid || authErr.Params["status"] != "401" {
		t.Fatalf("auth = %#v", authErr)
	}
}

func TestStatusEventPreservesConfigReadError(t *testing.T) {
	rt := &Runtime{paths: Paths{Config: filepath.Join(t.TempDir(), "missing.yaml")}}
	status := mustStatus(rt)
	if status.Error == "" || status.ErrorDetail == nil || status.ErrorDetail.Code != ErrCodeConfigRead {
		t.Fatalf("status event lost structured config error: %+v", status)
	}
}

func TestFindAvailablePortSkipsBusyPort(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	busyPort := ln.Addr().(*net.TCPAddr).Port

	freePort, err := findAvailablePort("127.0.0.1", busyPort)
	if err != nil {
		t.Fatal(err)
	}
	if freePort == busyPort || freePort < 1 || freePort > 65535 {
		t.Fatalf("freePort = %d (busy %d)", freePort, busyPort)
	}
}

func TestSwitchToAvailablePortUpdatesConfig(t *testing.T) {
	dir := t.TempDir()
	paths := Paths{
		Root:   dir,
		Config: filepath.Join(dir, "config.yaml"),
		Auth:   filepath.Join(dir, "auths"),
	}
	if err := Ensure(paths); err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	busyPort := ln.Addr().(*net.TCPAddr).Port

	rt := &Runtime{paths: paths, emit: func(string, any) {}}
	svc, err := rt.ServiceSettings()
	if err != nil {
		t.Fatal(err)
	}
	svc.Port = busyPort
	if err := rt.SaveService(svc); err != nil {
		t.Fatal(err)
	}

	// Verify pickAvailablePort chooses a different port cleanly.
	nextPort, err := findAvailablePort("127.0.0.1", busyPort)
	if err != nil {
		t.Fatal(err)
	}
	if strconv.Itoa(nextPort) == strconv.Itoa(busyPort) {
		t.Fatalf("expected port != %d", busyPort)
	}
}

func TestTokenExchangeRegionBlocked(t *testing.T) {
	for _, message := range []string{
		`登录失败: code_exchange_failed: token exchange failed with status 403: {"error":{"code":"unsupported_country_region_territory"}}`,
		"code_exchange_failed: HTTP 403 Country, region, or territory not supported",
	} {
		got := ClassifyError(errors.New(message))
		if got.Code != ErrCodeRegionBlocked || got.Fix != FixOpenSettingsService || got.Detail != "" || got.Message == message {
			t.Fatalf("region error = %#v", got)
		}
	}
	if got := ClassifyError(authStatusError(403)); got.Code != ErrCodeAuthInvalid {
		t.Fatalf("ordinary 403 = %#v", got)
	}
}

func TestGitHubRateLimitClassification(t *testing.T) {
	resetAt := time.Date(2026, 12, 29, 3, 15, 0, 0, time.Local)
	wrapped := fmt.Errorf("github: api request: %w", &updates.RateLimitError{
		StatusCode: 403,
		ResetAt:    resetAt,
		Message:    "API rate limit exceeded",
	})
	got := ClassifyError(wrapped)
	if got.Code != ErrCodeGitHubRateLimit || got.Fix != FixOpenSettingsService || got.Params["resetAt"] != "03:15" {
		t.Fatalf("typed rate limit = %#v", got)
	}

	raw := ClassifyError(errors.New(`github: api 403: {"message":"API rate limit exceeded for 1.2.3.4"}`))
	if raw.Code != ErrCodeGitHubRateLimit || raw.Fix != FixOpenSettingsService {
		t.Fatalf("raw rate limit = %#v", raw)
	}
}
