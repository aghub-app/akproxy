package updates

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"regexp"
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
	resp, err := base.RoundTrip(req)
	if err != nil || resp.StatusCode != http.StatusOK || !strings.HasSuffix(req.URL.Path, "/releases") {
		return resp, err
	}
	defer resp.Body.Close()
	var list []json.RawMessage
	if err := json.NewDecoder(resp.Body).Decode(&list); err != nil {
		return nil, err
	}
	var best json.RawMessage
	var version string
	for _, raw := range list {
		var r struct {
			Tag        string `json:"tag_name"`
			Prerelease bool   `json:"prerelease"`
			Draft      bool   `json:"draft"`
		}
		if err := json.Unmarshal(raw, &r); err != nil {
			return nil, err
		}
		kind := "stable"
		if r.Prerelease {
			kind = "prerelease"
		}
		if !r.Draft && acceptsRelease("rc", r.Tag, kind) && semver.Compare(r.Tag, version) > 0 {
			best, version = raw, r.Tag
		}
	}
	body := append(append([]byte{'['}, best...), ']')
	resp.Body = io.NopCloser(bytes.NewReader(body))
	resp.ContentLength = int64(len(body))
	resp.Header.Del("Content-Length")
	return resp, nil
}
