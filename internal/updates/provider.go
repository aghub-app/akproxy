package updates

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"time"

	"github.com/wailsapp/wails/v3/pkg/updater"
	"github.com/wailsapp/wails/v3/pkg/updater/providers/github"
)

const (
	updateRepo        = "aghub-app/akproxy"
	defaultAPIBaseURL = "https://api.github.com"
)

var ErrMissingChecksum = errors.New("更新缺少有效的 SHA-256 校验信息")

type providerOptions struct {
	tokenFunc  func(context.Context) string
	webBaseURL string
	webSet     bool
}

// Option customizes update provider authentication and fallback behavior.
type Option func(*providerOptions)

// WithTokenProvider supplies an optional GitHub token resolver (e.g. via gh CLI).
func WithTokenProvider(fn func(context.Context) string) Option {
	return func(o *providerOptions) {
		o.tokenFunc = fn
	}
}

// WithWebBaseURL overrides the GitHub web origin used as a fallback when the
// REST API is rate-limited. Empty disables web fallback.
func WithWebBaseURL(webBaseURL string) Option {
	return func(o *providerOptions) {
		o.webBaseURL = strings.TrimRight(strings.TrimSpace(webBaseURL), "/")
		o.webSet = true
	}
}

// Provider requires the checksum that the official GitHub provider treats as optional.
type Provider struct {
	*github.Provider // stable checks and downloads for both channels, using the selected asset URL
	rc               *github.Provider
	webClient        *http.Client
	webBaseURL       string
	preview          atomic.Bool
}

func NewProvider(baseURL string, client *http.Client, opts ...Option) (*Provider, error) {
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Minute}
	}
	var cfgOpts providerOptions
	for _, opt := range opts {
		if opt != nil {
			opt(&cfgOpts)
		}
	}

	effectiveAPI := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if effectiveAPI == "" {
		effectiveAPI = defaultAPIBaseURL
	}
	apiHost := ""
	if parsed, err := url.Parse(effectiveAPI); err == nil {
		apiHost = parsed.Host
	}

	webBase := cfgOpts.webBaseURL
	if !cfgOpts.webSet && strings.TrimSpace(baseURL) == "" {
		webBase = defaultWebBaseURL
	}

	baseTransport := client.Transport
	apiRT := &apiTransport{
		base:    baseTransport,
		apiHost: apiHost,
		tokens:  newTokenCache(cfgOpts.tokenFunc),
	}

	// Keep the caller's redirect, cookie and timeout policies on every client copy.
	stableClient := *client
	stableClient.Transport = apiRT

	cfg := github.Config{
		Repository:    updateRepo,
		ChecksumAsset: "SHA256SUMS",
		BaseURL:       baseURL,
		AssetMatcher:  MatchAsset,
		HTTPClient:    &stableClient,
	}
	stable, err := github.New(cfg)
	if err != nil {
		return nil, err
	}

	rcClient := *client
	rcClient.Transport = releaseListTransport{base: apiRT}
	cfg.Prerelease = true
	cfg.HTTPClient = &rcClient
	rc, err := github.New(cfg)
	if err != nil {
		return nil, err
	}

	webClient := *client
	webClient.Transport = baseTransport

	return &Provider{
		Provider:   stable,
		rc:         rc,
		webClient:  &webClient,
		webBaseURL: webBase,
	}, nil
}

func (p *Provider) SetChannel(channel string) {
	p.preview.Store(channel == "rc")
}

func (p *Provider) Channel() string {
	if p.preview.Load() {
		return "rc"
	}
	return "stable"
}

func (p *Provider) Check(ctx context.Context, req updater.CheckRequest) (*updater.Release, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	channel := p.Channel()
	source := p.Provider
	if channel == "rc" {
		source = p.rc
	}
	release, err := source.Check(ctx, req)
	if err != nil {
		if errors.Is(err, ErrRateLimited) && p.webBaseURL != "" {
			fallbackRel, fallbackErr := p.checkWebFallback(ctx, channel, req)
			if fallbackErr == nil {
				return fallbackRel, nil
			}
			if errors.Is(fallbackErr, ErrMissingChecksum) {
				return nil, fallbackErr
			}
		}
		return nil, err
	}
	if release == nil {
		return nil, nil
	}
	if !acceptsRelease(channel, "v"+release.Version, release.Channel) {
		return nil, nil
	}
	if release.Verification == nil || release.Verification.DigestAlgo != "sha256" || len(release.Verification.Digest) != sha256.Size {
		return nil, ErrMissingChecksum
	}
	return release, nil
}

func assetFilename(req updater.CheckRequest) string {
	arch := req.Arch
	if req.Platform == "darwin" && (arch == "arm64" || arch == "amd64") {
		arch = "universal"
	}
	ext := ".zip"
	if req.Platform == "linux" {
		ext = ".tar.gz"
	}
	return fmt.Sprintf("akproxy-%s-%s%s", req.Platform, arch, ext)
}

func MatchAsset(req updater.CheckRequest, assets []github.ReleaseAsset) int {
	name := assetFilename(req)
	for i, asset := range assets {
		if asset.Name == name {
			return i
		}
	}
	return -1
}
