package updates

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/wailsapp/wails/v3/pkg/updater"
	"github.com/wailsapp/wails/v3/pkg/updater/providers/github"
)

var ErrMissingChecksum = errors.New("更新缺少有效的 SHA-256 校验信息")

// Provider requires the checksum that the official GitHub provider treats as optional.
type Provider struct {
	*github.Provider // stable checks and downloads for both channels, using the selected asset URL
	rc               *github.Provider
	preview          atomic.Bool
}

func NewProvider(baseURL string, client *http.Client) (*Provider, error) {
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Minute}
	}
	cfg := github.Config{
		Repository: "aghub-app/akproxy", ChecksumAsset: "SHA256SUMS",
		BaseURL:      baseURL,
		AssetMatcher: MatchAsset,
		HTTPClient:   client,
	}
	stable, err := github.New(cfg)
	if err != nil {
		return nil, err
	}
	// Keep the caller's redirect, cookie and timeout policies on both channels.
	rcClient := *client
	rcClient.Transport = releaseListTransport{base: client.Transport}
	cfg.Prerelease = true
	cfg.HTTPClient = &rcClient
	rc, err := github.New(cfg)
	if err != nil {
		return nil, err
	}
	return &Provider{Provider: stable, rc: rc}, nil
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
	if err != nil || release == nil {
		return release, err
	}
	if !acceptsRelease(channel, "v"+release.Version, release.Channel) {
		return nil, nil
	}
	if release.Verification == nil || release.Verification.DigestAlgo != "sha256" || len(release.Verification.Digest) != sha256.Size {
		return nil, ErrMissingChecksum
	}
	return release, nil
}

func MatchAsset(req updater.CheckRequest, assets []github.ReleaseAsset) int {
	arch := req.Arch
	if req.Platform == "darwin" && (arch == "arm64" || arch == "amd64") {
		arch = "universal"
	}
	ext := ".zip"
	if req.Platform == "linux" {
		ext = ".tar.gz"
	}
	name := fmt.Sprintf("akproxy-%s-%s%s", req.Platform, arch, ext)
	for i, asset := range assets {
		if asset.Name == name {
			return i
		}
	}
	return -1
}
