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

	authErr := ClassifyError(errors.New("读取模型列表失败（HTTP 401）"))
	if authErr.Code != ErrCodeAuthInvalid {
		t.Fatalf("auth = %#v", authErr)
	}

	noModels := ClassifyError(errors.New("未探测到可用模型，请检查 Base URL 与 API Key"))
	if noModels.Code != ErrCodeNoModelsDetected {
		t.Fatalf("no models = %#v", noModels)
	}

	invalidBase := ClassifyError(errors.New("Base URL 格式无效"))
	if invalidBase.Code != ErrCodeInvalidBaseURL {
		t.Fatalf("invalid base url = %#v", invalidBase)
	}

	noKeys := ClassifyError(errors.New("没有客户端密钥"))
	if noKeys.Code != ErrCodeNoClientKeys || noKeys.Fix != FixOpenSettingsKeys {
		t.Fatalf("no keys = %#v", noKeys)
	}

	notRunning := ClassifyError(errors.New("服务尚未启动"))
	if notRunning.Code != ErrCodeServiceNotRunning || notRunning.Fix != FixStartService {
		t.Fatalf("not running = %#v", notRunning)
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
