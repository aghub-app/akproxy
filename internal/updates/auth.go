package updates

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"akproxy/internal/probe"
)

// ErrRateLimited indicates GitHub rejected an update API request due to rate limiting.
var ErrRateLimited = errors.New("GitHub 请求频率受限")

// RateLimitError carries structured metadata from a GitHub rate-limit response.
type RateLimitError struct {
	StatusCode int
	ResetAt    time.Time
	Message    string
}

func (e *RateLimitError) Error() string {
	if e == nil {
		return ""
	}
	if !e.ResetAt.IsZero() {
		return fmt.Sprintf("GitHub 请求频率受限（HTTP %d，预计 %s 恢复）", e.StatusCode, e.ResetAt.Local().Format("15:04"))
	}
	if e.StatusCode > 0 {
		return fmt.Sprintf("GitHub 请求频率受限（HTTP %d）", e.StatusCode)
	}
	return ErrRateLimited.Error()
}

func (e *RateLimitError) Unwrap() error {
	return ErrRateLimited
}

const (
	ghTokenTimeout   = 2 * time.Second
	tokenHitTTL      = 5 * time.Minute
	tokenMissTTL     = 1 * time.Minute
	rateLimitPeekMax = 4096
)

// GHTokenProvider resolves an optional github.com token via the user's installed gh CLI.
// Missing gh binaries, unauthenticated sessions, or command failures silently return "".
func GHTokenProvider(findBinary func(string) (string, bool)) func(context.Context) string {
	return func(ctx context.Context) string {
		if findBinary == nil {
			return ""
		}
		ghPath, ok := findBinary("gh")
		if !ok || strings.TrimSpace(ghPath) == "" {
			return ""
		}
		runCtx, cancel := context.WithTimeout(ctx, ghTokenTimeout)
		defer cancel()
		out, err := probe.CommandContext(runCtx, ghPath, "auth", "token", "--hostname", "github.com").Output()
		if err != nil {
			return ""
		}
		return strings.TrimSpace(string(out))
	}
}

type tokenCache struct {
	fetch func(context.Context) string
	now   func() time.Time

	mu        sync.Mutex
	token     string
	expiresAt time.Time
}

func newTokenCache(fetch func(context.Context) string) *tokenCache {
	if fetch == nil {
		return nil
	}
	return &tokenCache{fetch: fetch, now: time.Now}
}

func (c *tokenCache) get(ctx context.Context) string {
	if c == nil || c.fetch == nil {
		return ""
	}
	now := c.now()
	c.mu.Lock()
	if !c.expiresAt.IsZero() && now.Before(c.expiresAt) {
		token := c.token
		c.mu.Unlock()
		return token
	}
	c.mu.Unlock()

	token := strings.TrimSpace(c.fetch(ctx))
	ttl := tokenMissTTL
	if token != "" {
		ttl = tokenHitTTL
	}
	c.mu.Lock()
	c.token = token
	c.expiresAt = c.now().Add(ttl)
	c.mu.Unlock()
	return token
}

func (c *tokenCache) invalidate() {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.token = ""
	c.expiresAt = time.Time{}
	c.mu.Unlock()
}

// apiTransport attaches an optional gh CLI token exclusively to requests targeting apiHost,
// self-heals expired tokens on HTTP 401 by retrying anonymously once, and turns GitHub
// rate-limit responses into typed *RateLimitError values.
type apiTransport struct {
	base    http.RoundTripper
	apiHost string
	tokens  *tokenCache
}

func (t *apiTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	base := t.base
	if base == nil {
		base = http.DefaultTransport
	}
	if !t.matchesAPIHost(req) {
		return base.RoundTrip(req)
	}

	sentToken := false
	attempt := req
	if req.Header.Get("Authorization") == "" && t.tokens != nil {
		if token := t.tokens.get(req.Context()); token != "" {
			attempt = req.Clone(req.Context())
			attempt.Header.Set("Authorization", "Bearer "+token)
			sentToken = true
		}
	}

	resp, err := base.RoundTrip(attempt)
	if err != nil {
		return nil, err
	}

	// If a locally cached gh token was revoked or expired, drop it and retry once anonymously.
	if resp.StatusCode == http.StatusUnauthorized && sentToken && req.Body == nil {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, rateLimitPeekMax))
		resp.Body.Close()
		t.tokens.invalidate()

		anon := req.Clone(req.Context())
		anon.Header.Del("Authorization")
		resp, err = base.RoundTrip(anon)
		if err != nil {
			return nil, err
		}
	}

	if rlErr := detectRateLimit(resp); rlErr != nil {
		return nil, rlErr
	}
	return resp, nil
}

func (t *apiTransport) matchesAPIHost(req *http.Request) bool {
	if req == nil || req.URL == nil || t.apiHost == "" {
		return false
	}
	return strings.EqualFold(req.URL.Host, t.apiHost)
}

func detectRateLimit(resp *http.Response) *RateLimitError {
	if resp == nil {
		return nil
	}
	if resp.StatusCode != http.StatusForbidden && resp.StatusCode != http.StatusTooManyRequests {
		return nil
	}

	remainingZero := strings.TrimSpace(resp.Header.Get("X-RateLimit-Remaining")) == "0"
	isRateLimit := resp.StatusCode == http.StatusTooManyRequests || remainingZero

	snippet, readErr := io.ReadAll(io.LimitReader(resp.Body, rateLimitPeekMax))
	if readErr == nil && !isRateLimit {
		lower := strings.ToLower(string(snippet))
		if strings.Contains(lower, "rate limit") {
			isRateLimit = true
		}
	}

	if !isRateLimit {
		// Restore the unread body so the upstream caller sees the original 403 response intact.
		resp.Body = struct {
			io.Reader
			io.Closer
		}{
			Reader: io.MultiReader(bytes.NewReader(snippet), resp.Body),
			Closer: resp.Body,
		}
		return nil
	}

	resp.Body.Close()
	return &RateLimitError{
		StatusCode: resp.StatusCode,
		ResetAt:    parseRateLimitReset(resp.Header),
		Message:    strings.TrimSpace(string(snippet)),
	}
}

func parseRateLimitReset(headers http.Header) time.Time {
	if raw := strings.TrimSpace(headers.Get("X-RateLimit-Reset")); raw != "" {
		if unixSec, err := strconv.ParseInt(raw, 10, 64); err == nil && unixSec > 0 {
			return time.Unix(unixSec, 0)
		}
	}
	if raw := strings.TrimSpace(headers.Get("Retry-After")); raw != "" {
		if secs, err := strconv.ParseInt(raw, 10, 64); err == nil && secs > 0 {
			return time.Now().Add(time.Duration(secs) * time.Second)
		}
		if when, err := http.ParseTime(raw); err == nil {
			return when
		}
	}
	return time.Time{}
}
