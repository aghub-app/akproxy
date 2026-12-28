package updates

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"golang.org/x/mod/semver"
)

var releaseTag = regexp.MustCompile(`^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-rc\.[1-9][0-9]*)?$`)

func acceptsRelease(channel, tag, kind string) bool {
	if !releaseTag.MatchString(tag) {
		return false
	}
	if semver.Prerelease(tag) == "" {
		return kind == "stable"
	}
	return channel == "rc" && kind == "prerelease"
}

// Wails 3.2 takes the first non-draft entry, even if a newer stable
// release follows an RC, or a beta hides both. Narrow only the list
// response. Wails still resolves the asset, checksums and current version.
type releaseListTransport struct {
	base http.RoundTripper
}

func (t releaseListTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	base := t.base
	if base == nil {
		base = http.DefaultTransport
	}
	if !strings.HasSuffix(req.URL.Path, "/releases") {
		return base.RoundTrip(req)
	}
	// Wails requests only ten items. Keep the original origin, transport
	// and check deadline across pages. A partial feed can't decide a winner.
	var best releaseCandidate
	for page := 1; ; page++ {
		next := req.Clone(req.Context())
		query := next.URL.Query()
		query.Set("per_page", "100")
		query.Set("page", strconv.Itoa(page))
		next.URL.RawQuery = query.Encode()
		resp, err := base.RoundTrip(next)
		if err != nil {
			return nil, err
		}
		if resp.StatusCode != http.StatusOK {
			if page == 1 {
				return resp, nil
			}
			resp.Body.Close()
			return nil, fmt.Errorf("github: releases page %d: HTTP %d", page, resp.StatusCode)
		}
		err = best.consider(resp.Body)
		resp.Body.Close()
		if err != nil {
			return nil, err
		}
		if strings.Contains(resp.Header.Get("Link"), `rel="next"`) {
			continue
		}
		body := append(append([]byte{'['}, best.raw...), ']')
		resp.Body = io.NopCloser(bytes.NewReader(body))
		resp.ContentLength = int64(len(body))
		resp.Header.Del("Content-Length")
		return resp, nil
	}
}

type releaseCandidate struct {
	tag string
	raw json.RawMessage
}

func (best *releaseCandidate) consider(body io.Reader) error {
	var list []json.RawMessage
	if err := json.NewDecoder(body).Decode(&list); err != nil {
		return err
	}
	for _, raw := range list {
		var r struct {
			Tag        string `json:"tag_name"`
			Prerelease bool   `json:"prerelease"`
			Draft      bool   `json:"draft"`
		}
		if err := json.Unmarshal(raw, &r); err != nil {
			return err
		}
		kind := "stable"
		if r.Prerelease {
			kind = "prerelease"
		}
		if !r.Draft && acceptsRelease("rc", r.Tag, kind) && semver.Compare(r.Tag, best.tag) > 0 {
			best.raw, best.tag = raw, r.Tag
		}
	}
	return nil
}
