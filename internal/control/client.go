package control

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"time"

	"akproxy/internal/desktop"
)

const Prefix = "/api/v1/"

type Client struct {
	base, token string
	http        *http.Client
}

func unavailable() error {
	return desktop.NewAppError(desktop.ErrCodeServiceNotRunning, "Host unavailable", "", map[string]string{"reason": "host"})
}

func Local(root string) (*Client, error) {
	root, err := filepath.Abs(root)
	if err != nil {
		return nil, unavailable()
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		return nil, unavailable()
	}
	d, err := readDiscovery(filepath.Join(root, "runtime.json"))
	if err != nil || d.AppName != desktop.AppName() || !validEndpoint(root, d.Endpoint) || (d.Mode != "desktop" && d.Mode != "server") {
		return nil, unavailable()
	}
	return newClient("http://local", "", &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return dialLocal(ctx, d)
	}}), nil
}

func Remote(server, token string, allowHTTP bool) (*Client, error) {
	base, err := RemoteURL(server, allowHTTP)
	if err != nil {
		return nil, err
	}
	return newClient(base, token, &http.Transport{DialContext: (&net.Dialer{Timeout: 5 * time.Second}).DialContext}), nil
}

// RemoteURL applies the same transport policy to the management password
// and to the client key handed off to a local coding agent.
func RemoteURL(raw string, allowHTTP bool) (string, error) {
	base, err := desktop.ParsePublicURL(raw)
	if err != nil || base == "" {
		return "", desktop.NewAppError(desktop.ErrCodeInvalidBaseURL, "Invalid server URL", "", nil)
	}
	u, _ := url.Parse(base)
	if u.Scheme != "https" && !allowHTTP && !strings.EqualFold(u.Hostname(), "localhost") && !net.ParseIP(u.Hostname()).IsLoopback() {
		return "", desktop.NewAppError("HTTPS_REQUIRED", "HTTPS required", "", nil)
	}
	return base, nil
}

func newClient(base, token string, tr *http.Transport) *Client {
	return &Client{base + Prefix, token, &http.Client{Transport: tr, Timeout: 45 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

func (c *Client) Close() { c.http.CloseIdleConnections() }

// Call never retries a mutation. Only a valid JSON control response is accepted.
func (c *Client) Call(ctx context.Context, path string, in, out any) error {
	var body io.Reader
	method := http.MethodGet
	if in != nil {
		data, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(data)
		method = http.MethodPost
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, body)
	if err != nil {
		return err
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.token != "" {
		req.SetBasicAuth("akproxy", c.token)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return unavailable()
	}
	defer resp.Body.Close()
	dec := json.NewDecoder(io.LimitReader(resp.Body, 32<<20))
	if resp.StatusCode != 200 {
		var failure desktop.AppError
		if dec.Decode(&failure) == nil && failure.Code != "" {
			return &failure
		}
		if resp.StatusCode == 401 {
			return desktop.NewAppError("REMOTE_AUTH_FAILED", "Unauthorized", "", nil)
		}
		return unavailable()
	}
	if out == nil {
		out = new(json.RawMessage)
	}
	if dec.Decode(out) != nil {
		return unavailable()
	}
	return nil
}
