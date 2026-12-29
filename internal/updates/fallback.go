package updates

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/wailsapp/wails/v3/pkg/updater"
	"golang.org/x/mod/semver"
)

const (
	defaultWebBaseURL = "https://github.com"
	maxFallbackBody   = 2 << 20
)

type atomFeed struct {
	Entries []atomEntry `xml:"entry"`
}

type atomEntry struct {
	ID    string     `xml:"id"`
	Links []atomLink `xml:"link"`
}

type atomLink struct {
	Rel  string `xml:"rel,attr"`
	Href string `xml:"href,attr"`
}

// checkWebFallback resolves the target release via GitHub web/Atom + CDN SHA256SUMS
// when the GitHub REST API is rate-limited. Strict SemVer ordering and SHA-256
// verification are preserved.
func (p *Provider) checkWebFallback(ctx context.Context, channel string, req updater.CheckRequest) (*updater.Release, error) {
	if p.webBaseURL == "" {
		return nil, ErrRateLimited
	}

	var (
		tag  string
		kind string
		err  error
	)
	if channel == "rc" {
		tag, kind, err = p.resolveRCFromAtom(ctx)
	} else {
		tag, kind, err = p.resolveStableFromRedirect(ctx)
	}
	if err != nil {
		return nil, err
	}
	if tag == "" || !acceptsRelease(channel, tag, kind) {
		return nil, nil
	}

	current := normalizeSemverTag(req.CurrentVersion)
	if semver.IsValid(current) && semver.Compare(tag, current) <= 0 {
		return nil, nil
	}

	assetName := assetFilename(req)
	digest, err := p.fetchWebChecksum(ctx, tag, assetName)
	if err != nil {
		return nil, err
	}
	if len(digest) != sha256.Size {
		return nil, ErrMissingChecksum
	}

	downloadURL := fmt.Sprintf("%s/%s/releases/download/%s/%s", p.webBaseURL, updateRepo, url.PathEscape(tag), url.PathEscape(assetName))
	htmlURL := fmt.Sprintf("%s/%s/releases/tag/%s", p.webBaseURL, updateRepo, url.PathEscape(tag))

	return &updater.Release{
		Version: strings.TrimPrefix(tag, "v"),
		Channel: kind,
		Artifact: updater.Artifact{
			Filename: assetName,
			Filetype: fileExtOf(assetName),
			Platform: req.Platform,
			Arch:     req.Arch,
		},
		Metadata: map[string]any{
			"github.asset.url":       downloadURL,
			"github.release.tag":     tag,
			"github.release.htmlURL": htmlURL,
		},
		Verification: &updater.Verification{
			DigestAlgo: "sha256",
			Digest:     digest,
		},
	}, nil
}

func (p *Provider) resolveStableFromRedirect(ctx context.Context) (string, string, error) {
	client := *p.webClient
	client.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	endpoint := fmt.Sprintf("%s/%s/releases/latest", p.webBaseURL, updateRepo)
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return "", "", err
	}
	resp, err := client.Do(httpReq)
	if err != nil {
		return "", "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		return "", "", nil
	}
	if resp.StatusCode < 300 || resp.StatusCode >= 400 {
		return "", "", fmt.Errorf("github web latest: HTTP %d", resp.StatusCode)
	}
	tag := extractReleaseTag(resp.Header.Get("Location"))
	if tag == "" {
		return "", "", nil
	}
	return tag, "stable", nil
}

func (p *Provider) resolveRCFromAtom(ctx context.Context) (string, string, error) {
	endpoint := fmt.Sprintf("%s/%s/releases.atom", p.webBaseURL, updateRepo)
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return "", "", err
	}
	resp, err := p.webClient.Do(httpReq)
	if err != nil {
		return "", "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		return "", "", nil
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", "", fmt.Errorf("github releases atom: HTTP %d", resp.StatusCode)
	}

	var feed atomFeed
	if err := xml.NewDecoder(io.LimitReader(resp.Body, maxFallbackBody)).Decode(&feed); err != nil {
		return "", "", fmt.Errorf("github releases atom: %w", err)
	}

	var bestTag, bestKind string
	for _, entry := range feed.Entries {
		tag := extractAtomEntryTag(entry)
		if tag == "" {
			continue
		}
		kind := "stable"
		if semver.Prerelease(tag) != "" {
			kind = "prerelease"
		}
		if !acceptsRelease("rc", tag, kind) {
			continue
		}
		if bestTag == "" || semver.Compare(tag, bestTag) > 0 {
			bestTag, bestKind = tag, kind
		}
	}
	return bestTag, bestKind, nil
}

func (p *Provider) fetchWebChecksum(ctx context.Context, tag, assetName string) ([]byte, error) {
	endpoint := fmt.Sprintf("%s/%s/releases/download/%s/SHA256SUMS", p.webBaseURL, updateRepo, url.PathEscape(tag))
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	resp, err := p.webClient.Do(httpReq)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		return nil, ErrMissingChecksum
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("github web checksums: HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	digest, err := parseSHA256Sums(string(body), assetName)
	if err != nil || len(digest) != sha256.Size {
		return nil, ErrMissingChecksum
	}
	return digest, nil
}

func extractAtomEntryTag(entry atomEntry) string {
	for _, link := range entry.Links {
		if tag := extractReleaseTag(link.Href); tag != "" {
			return tag
		}
	}
	if i := strings.LastIndex(entry.ID, "/"); i >= 0 && i+1 < len(entry.ID) {
		return strings.TrimSpace(entry.ID[i+1:])
	}
	return ""
}

func extractReleaseTag(rawURL string) string {
	const marker = "/releases/tag/"
	idx := strings.Index(rawURL, marker)
	if idx < 0 {
		return ""
	}
	tail := rawURL[idx+len(marker):]
	if cut := strings.IndexAny(tail, "?#/"); cut >= 0 {
		tail = tail[:cut]
	}
	unescaped, err := url.PathUnescape(tail)
	if err == nil {
		tail = unescaped
	}
	return strings.TrimSpace(tail)
}

func parseSHA256Sums(body, target string) ([]byte, error) {
	for _, line := range strings.Split(body, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		name := fields[len(fields)-1]
		name = strings.TrimPrefix(name, "*")
		name = strings.TrimPrefix(name, "./")
		if name != target {
			continue
		}
		return hex.DecodeString(fields[0])
	}
	return nil, nil
}

func normalizeSemverTag(v string) string {
	v = strings.TrimSpace(v)
	if v == "" {
		return ""
	}
	if !strings.HasPrefix(v, "v") {
		return "v" + v
	}
	return v
}

func fileExtOf(name string) string {
	if i := strings.LastIndex(name, "."); i >= 0 {
		return strings.ToLower(name[i+1:])
	}
	return ""
}
