package control

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"akproxy/internal/desktop"
)

const (
	defaultClientTimeout = 65 * time.Second
	defaultProbeTimeout  = 3 * time.Second
	maxResponseBytes     = 4 << 20
)

var lookupIPAddr = func(ctx context.Context, host string) ([]net.IPAddr, error) {
	return net.DefaultResolver.LookupIPAddr(ctx, host)
}

func dialLoopbackOnly(dialer *net.Dialer) func(ctx context.Context, network, addr string) (net.Conn, error) {
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, fmt.Errorf("%w: invalid dial address", ErrControlUnavailable)
		}
		if ip := net.ParseIP(host); ip != nil {
			if !ip.IsLoopback() {
				return nil, fmt.Errorf("%w: refused non-loopback IP %s", ErrControlUnavailable, ip.String())
			}
			return dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
		}
		ips, err := lookupIPAddr(ctx, host)
		if err != nil {
			return nil, err
		}
		if len(ips) == 0 {
			return nil, fmt.Errorf("%w: no addresses resolved for %s", ErrControlUnavailable, host)
		}
		for _, ipAddr := range ips {
			if !ipAddr.IP.IsLoopback() {
				return nil, fmt.Errorf("%w: refused non-loopback resolved IP %s", ErrControlUnavailable, ipAddr.IP.String())
			}
		}
		var lastErr error
		for _, ipAddr := range ips {
			conn, dialErr := dialer.DialContext(ctx, network, net.JoinHostPort(ipAddr.IP.String(), port))
			if dialErr == nil {
				return conn, nil
			}
			lastErr = dialErr
		}
		return nil, lastErr
	}
}

// Client calls a local Tier 1 loopback control plane over an isolated Proxy: nil
// transport that refuses redirects and validates X-Akproxy-Control-Version.
type Client struct {
	baseURL   string
	addr      string
	token     string
	discovery desktop.RuntimeDiscovery
	transport *http.Transport
	http      *http.Client
}

// NewClient constructs a Tier 1 loopback control client targeting addr (host:port or http://host:port).
// Non-loopback hosts are rejected so per-boot control tokens are never transmitted off-machine.
func NewClient(addr, token string) (*Client, error) {
	addr = strings.TrimSpace(addr)
	token = strings.TrimSpace(token)
	if addr == "" || token == "" {
		return nil, ErrControlUnavailable
	}
	rawURL := addr
	if !strings.Contains(rawURL, "://") {
		rawURL = "http://" + rawURL
	}
	u, err := url.Parse(rawURL)
	if err != nil || u.Scheme != "http" || u.Host == "" || u.User != nil {
		return nil, fmt.Errorf("%w: invalid control address", ErrControlUnavailable)
	}
	host := strings.TrimSpace(u.Hostname())
	if host != "127.0.0.1" && !strings.EqualFold(host, "localhost") {
		return nil, fmt.Errorf("%w: non-loopback control address", ErrControlUnavailable)
	}
	if u.Port() == "" {
		return nil, fmt.Errorf("%w: control address missing port", ErrControlUnavailable)
	}

	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	transport.DialContext = dialLoopbackOnly(&net.Dialer{
		Timeout:   5 * time.Second,
		KeepAlive: 30 * time.Second,
	})
	httpClient := &http.Client{
		Timeout:   defaultClientTimeout,
		Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	return &Client{
		baseURL:   "http://" + u.Host,
		addr:      u.Host,
		token:     token,
		transport: transport,
		http:      httpClient,
	}, nil
}

// Addr returns the normalized loopback host:port targeted by this client.
func (c *Client) Addr() string {
	if c == nil {
		return ""
	}
	return c.addr
}

// Discovery returns the RuntimeDiscovery snapshot that produced this client (if created via ProbeLive).
func (c *Client) Discovery() desktop.RuntimeDiscovery {
	if c == nil {
		return desktop.RuntimeDiscovery{}
	}
	return c.discovery
}

// CloseIdleConnections closes any idle loopback connections held by the client transport.
func (c *Client) CloseIdleConnections() {
	if c != nil && c.transport != nil {
		c.transport.CloseIdleConnections()
	}
}

// Status fetches live mutable host status from GET /_akproxy/v1/status.
func (c *Client) Status(ctx context.Context) (*StatusPayload, error) {
	var out StatusPayload
	if err := c.doJSON(ctx, http.MethodGet, PathStatus, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// StartService invokes POST /_akproxy/v1/service/start and returns updated host status.
func (c *Client) StartService(ctx context.Context) (*StatusPayload, error) {
	var out StatusPayload
	if err := c.doJSON(ctx, http.MethodPost, PathServiceStart, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// StopService invokes POST /_akproxy/v1/service/stop and returns updated host status.
func (c *Client) StopService(ctx context.Context) (*StatusPayload, error) {
	var out StatusPayload
	if err := c.doJSON(ctx, http.MethodPost, PathServiceStop, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// RestartService invokes POST /_akproxy/v1/service/restart and returns updated host status.
func (c *Client) RestartService(ctx context.Context) (*StatusPayload, error) {
	var out StatusPayload
	if err := c.doJSON(ctx, http.MethodPost, PathServiceRestart, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// PortFix invokes POST /_akproxy/v1/service/port-fix and returns updated host status.
func (c *Client) PortFix(ctx context.Context) (*StatusPayload, error) {
	var out StatusPayload
	if err := c.doJSON(ctx, http.MethodPost, PathServicePortFix, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// DoJSON sends an authenticated JSON request to a Tier 1 endpoint and validates
// protocol version headers and structured desktop.AppError responses.
func (c *Client) DoJSON(ctx context.Context, method, path string, reqBody, respBody any) error {
	return c.doJSON(ctx, method, path, reqBody, respBody)
}

func (c *Client) doJSON(ctx context.Context, method, path string, reqBody, respBody any) error {
	return c.doJSONWithClient(ctx, c.http, method, path, reqBody, respBody)
}

func (c *Client) doJSONWithClient(ctx context.Context, httpClient *http.Client, method, path string, reqBody, respBody any) error {
	if c == nil || httpClient == nil {
		return ErrControlUnavailable
	}
	if ctx == nil {
		ctx = context.Background()
	}
	var bodyReader io.Reader
	if reqBody != nil {
		encoded, err := json.Marshal(reqBody)
		if err != nil {
			return err
		}
		bodyReader = bytes.NewReader(encoded)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, bodyReader)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Accept", "application/json")
	if reqBody != nil {
		req.Header.Set("Content-Type", "application/json; charset=utf-8")
	}

	resp, err := httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	body, readErr := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if readErr != nil {
		return readErr
	}
	if len(body) > maxResponseBytes {
		return errors.New("control plane response exceeded size limit")
	}

	ctrlVer := strings.TrimSpace(resp.Header.Get(HeaderControlVersion))
	if ctrlVer == "" || ctrlVer != ControlVersion {
		return fmt.Errorf("%w: unexpected control version %q (HTTP %d)", ErrStaleDaemon, ctrlVer, resp.StatusCode)
	}

	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		if respBody != nil {
			if err := json.Unmarshal(body, respBody); err != nil {
				return fmt.Errorf("decode control plane response: %w", err)
			}
		}
		return nil
	}

	var errResp ErrorResponse
	decodedErr := json.Unmarshal(body, &errResp) == nil && errResp.Error.Code != ""

	if resp.StatusCode == http.StatusNotFound {
		// Distinguish domain resource-not-found (e.g. source/account/key/setting)
		// from an unregistered route on a stale daemon.
		if decodedErr && errResp.Error.Code == desktop.ErrCodeNotFound &&
			errResp.Error.Params != nil &&
			errResp.Error.Params["resource"] != "" &&
			errResp.Error.Params["resource"] != "endpoint" {
			appErr := errResp.Error
			if errResp.Outcome != "" {
				return desktop.WrapOutcomeError(errResp.Outcome, &appErr)
			}
			return &appErr
		}
		return fmt.Errorf("%w: endpoint %s returned 404", ErrStaleDaemon, path)
	}

	if decodedErr {
		appErr := errResp.Error
		if errResp.Outcome != "" {
			return desktop.WrapOutcomeError(errResp.Outcome, &appErr)
		}
		return &appErr
	}
	return fmt.Errorf("control plane returned HTTP %d", resp.StatusCode)
}

// ProbeLive reads <root>/runtime.json, validates appName and host identity,
// pings GET /_akproxy/v1/status with a short timeout over a Proxy: nil transport,
// and returns the connected Client and live StatusPayload.
func ProbeLive(ctx context.Context, paths desktop.Paths) (*Client, *StatusPayload, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	disc, exists, err := desktop.ReadRuntimeDiscovery(paths)
	if !exists {
		return nil, nil, ErrControlUnavailable
	}
	if err != nil {
		return nil, nil, fmt.Errorf("%w: %v", ErrControlUnavailable, err)
	}
	if strings.TrimSpace(disc.AppName) != desktop.AppName() {
		return nil, nil, fmt.Errorf("%w: appName mismatch", ErrControlUnavailable)
	}
	if disc.ProtocolVersion != 0 && disc.ProtocolVersion != desktop.RuntimeProtocolVersion {
		return nil, nil, fmt.Errorf("%w: protocol version %d", ErrStaleDaemon, disc.ProtocolVersion)
	}
	discHost := strings.TrimSpace(disc.Host)
	if discHost == "" {
		return nil, nil, fmt.Errorf("%w: empty discovery host", ErrControlUnavailable)
	}
	curHost, _ := os.Hostname()
	curHost = strings.TrimSpace(curHost)
	if curHost == "" {
		curHost = "localhost"
	}
	if !strings.EqualFold(discHost, curHost) {
		return nil, nil, fmt.Errorf("%w: host mismatch", ErrControlUnavailable)
	}
	if _, _, splitErr := net.SplitHostPort(strings.TrimSpace(disc.ControlAddr)); splitErr != nil {
		return nil, nil, fmt.Errorf("%w: invalid controlAddr", ErrControlUnavailable)
	}

	client, err := NewClient(disc.ControlAddr, disc.ControlToken)
	if err != nil {
		return nil, nil, err
	}
	client.discovery = disc

	probeCtx := ctx
	var cancel context.CancelFunc
	if deadline, hasDeadline := ctx.Deadline(); !hasDeadline || time.Until(deadline) > defaultProbeTimeout {
		probeCtx, cancel = context.WithTimeout(ctx, defaultProbeTimeout)
		defer cancel()
	}

	status, err := client.Status(probeCtx)
	if err != nil {
		client.CloseIdleConnections()
		if errors.Is(err, ErrStaleDaemon) {
			return nil, nil, err
		}
		if ctx.Err() != nil {
			return nil, nil, ctx.Err()
		}
		return nil, nil, fmt.Errorf("%w: %v", ErrControlUnavailable, err)
	}
	return client, status, nil
}
