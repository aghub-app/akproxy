package desktop

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/auth"
	coreauth "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/config"
)

var errDeviceUnavailable = errors.New("device authorization unavailable")

// These SDK authenticators print the user prompt instead of returning it.
// Keep their stdout out of the server process, and credentials off stdout.
type workerDevice interface{ deviceOptions() *auth.LoginOptions }

func (codexSubscription) deviceOptions() *auth.LoginOptions {
	return &auth.LoginOptions{NoBrowser: true, Metadata: map[string]string{"codex_login_mode": "device"}}
}
func (grokSubscription) deviceOptions() *auth.LoginOptions {
	return &auth.LoginOptions{NoBrowser: true}
}

// RunDeviceWorker uses only the registered device authenticators. No account
// files or configuration are read or written here. Results use a private pipe.
func RunDeviceWorker(provider string) error {
	route := defaultRegistry.providers[provider]
	if route.service == nil {
		return errDeviceUnavailable
	}
	worker, ok := route.service.remote.(workerDevice)
	if !ok {
		return errDeviceUnavailable
	}
	pipe := deviceResultPipe()
	if pipe == nil {
		return errDeviceUnavailable
	}
	defer pipe.Close()
	var cfg config.Config
	if err := json.NewDecoder(os.Stdin).Decode(&cfg.ProxyURL); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	record, err := route.Authenticator.Login(ctx, &cfg, worker.deviceOptions())
	if err != nil {
		return err
	}
	record.Metadata, err = auth.LoginCredentialMetadata(record)
	if err != nil {
		return err
	}
	return json.NewEncoder(pipe).Encode(record)
}

func workerGrant(ctx context.Context, cfg *config.Config, provider string, s *remoteSession) (*coreauth.Auth, error) {
	executable, err := os.Executable()
	if err != nil {
		return nil, err
	}
	workerCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	// A stalled device endpoint must not block Codex's browser fallback.
	timer := time.AfterFunc(20*time.Second, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.status.Phase == "pending" {
			cancel()
		}
	})
	defer timer.Stop()
	cmd := exec.CommandContext(workerCtx, executable, "--device-login", provider)
	// Do not inherit the management password or put proxy credentials in argv.
	cmd.Env = []string{"HOME=" + os.Getenv("HOME"), "SSL_CERT_FILE=" + os.Getenv("SSL_CERT_FILE"), "SSL_CERT_DIR=" + os.Getenv("SSL_CERT_DIR")}
	proxy, err := json.Marshal(cfg.ProxyURL)
	if err != nil {
		return nil, err
	}
	cmd.Stdin = bytes.NewReader(proxy)
	return runDeviceCommand(cmd, provider, s)
}

func runDeviceCommand(cmd *exec.Cmd, provider string, s *remoteSession) (*coreauth.Auth, error) {
	result, writer, err := os.Pipe()
	if err != nil {
		return nil, err
	}

	if err := attachDeviceResult(cmd, writer); err != nil {
		writer.Close()
		result.Close()
		return nil, err
	}
	output, err := cmd.StdoutPipe()
	if err == nil {
		err = cmd.Start()
	}
	writer.Close()
	if err != nil {
		result.Close()
		return nil, err
	}
	// Drain both pipes concurrently so a large credential cannot stall Wait.
	var record coreauth.Auth
	decoded := make(chan error, 1)
	go func() {
		defer result.Close()
		decoded <- json.NewDecoder(io.LimitReader(result, 1<<20)).Decode(&record)
	}()
	shown := readDevicePrompt(output, s)
	err = cmd.Wait()
	decodeErr := <-decoded
	if !shown {
		return nil, errDeviceUnavailable
	}
	if err != nil || decodeErr != nil || record.Provider != provider || record.ID == "" || len(record.Metadata) == 0 {
		return nil, errors.New("device login failed")
	}
	record.FileName = record.ID
	return &record, nil
}

// Prompt formats are pinned to CLIProxyAPI v8.1.31. Ignore unrelated lines,
// including SDK errors, and never forward terminal output to the browser.
func readDevicePrompt(output io.Reader, s *remoteSession) bool {
	scanner := bufio.NewScanner(output)
	var link string
	shown := false
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if shown {
			continue
		}
		if value, ok := strings.CutPrefix(line, "Codex device URL: "); ok {
			link = value
		}
		if strings.HasPrefix(line, "https://") {
			link = line
		}
		for _, prefix := range []string{"Codex device code: ", "Then enter this code: "} {
			if value, ok := strings.CutPrefix(line, prefix); ok {
				shown = s.showDevice(strings.TrimSpace(value), link)
			}
		}
	}
	return shown
}
