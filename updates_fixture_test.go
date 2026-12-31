package main

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"testing"

	"golang.org/x/mod/semver"
)

const releasesPath = "/repos/aghub-app/akproxy/releases"

type releaseFeed struct {
	t        *testing.T
	versions []string // in API order, optionally prefixed by "draft:"
	asset    string
	archives map[string][]byte
	midAsset func(string)

	mu       sync.Mutex
	fault    string
	requests []string
}

func (f *releaseFeed) setFault(fault string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.fault = fault
}

func (f *releaseFeed) trace() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.requests...)
}

func (f *releaseFeed) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.requests = append(f.requests, r.URL.RequestURI())
	fault := f.fault
	f.mu.Unlock()
	path := r.URL.Path
	if path == releasesPath || path == releasesPath+"/latest" {
		page, _ := strconv.Atoi(r.URL.Query().Get("page"))
		page = max(1, page)
		if fault == "api-500" || fault == "page-500" && page > 1 {
			http.Error(w, "fixture", 500)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		// GitHub designates a published stable release as latest. Only the
		// list endpoint paginates, and must honor the client's page size.
		versions := f.versions
		if path == releasesPath+"/latest" {
			latest := ""
			for _, v := range versions {
				if !strings.ContainsAny(v, ":-") && semver.Compare("v"+v, "v"+latest) > 0 {
					latest = v
				}
			}
			if latest == "" {
				w.WriteHeader(404)
				return
			}
			versions = []string{latest}
		} else {
			size, _ := strconv.Atoi(r.URL.Query().Get("per_page"))
			if size < 1 || size > 100 {
				f.t.Errorf("unexpected per_page %d", size)
				w.WriteHeader(400)
				return
			}
			start := min(len(versions), (page-1)*size)
			end := min(len(versions), start+size)
			if end < len(versions) {
				w.Header().Set("Link", fmt.Sprintf(`<http://%s%s?per_page=%d&page=%d>; rel="next", <http://%s%s?page=1>; rel="first"`, r.Host, path, size, page+1, r.Host, path))
			}
			versions = versions[start:end]
		}
		list := make([]map[string]any, 0, len(versions))
		for _, raw := range versions {
			v := strings.TrimPrefix(raw, "draft:")
			base := "http://" + r.Host + "/" + v + "/"
			assets := []map[string]any{
				{"name": "akproxy.dmg", "url": base + "wrong"},
				{"name": f.asset, "size": len(f.archives[v]), "url": base + f.asset},
			}
			if fault != "missing-sums" {
				assets = append(assets, map[string]any{"name": "SHA256SUMS", "url": base + "SHA256SUMS"})
			}
			list = append(list, map[string]any{"tag_name": "v" + v, "draft": raw != v,
				"prerelease": strings.Contains(v, "-"), "body": "Notes " + v, "assets": assets})
		}
		if path == releasesPath+"/latest" {
			_ = json.NewEncoder(w).Encode(list[0])
		} else {
			_ = json.NewEncoder(w).Encode(list)
		}
		return
	}
	v, name, _ := strings.Cut(strings.TrimPrefix(path, "/"), "/")
	payload, ok := f.archives[v]
	if !ok || r.Header.Get("Accept") != "application/octet-stream" {
		f.t.Errorf("unexpected asset request %s", path)
		http.NotFound(w, r)
		return
	}
	if fault == "corrupt" {
		payload = []byte("invalid archive with matching checksum")
	}
	switch name {
	case "SHA256SUMS":
		if fault == "sums-500" {
			http.Error(w, "fixture", 500)
			return
		}
		digest := sha256.Sum256(payload)
		if fault == "bad-sha" {
			digest[0] ^= 1
		}
		fmt.Fprintf(w, "%064x  akproxy.dmg\n%x  %s\n", 0, digest, f.asset)
	case f.asset:
		if fault == "asset-500" {
			http.Error(w, "fixture", 500)
			return
		}
		if f.midAsset != nil {
			n := len(payload) / 2
			_, _ = w.Write(payload[:n])
			w.(http.Flusher).Flush()
			f.midAsset(v)
			payload = payload[n:]
		}
		_, _ = w.Write(payload)
	default:
		f.t.Errorf("wrong asset %s", path)
		http.NotFound(w, r)
	}
}

type updateTarget struct {
	platform, arch, asset, entry string
}

var updateTargets = []updateTarget{
	{"darwin", "arm64", "akproxy-darwin-universal.zip", "akproxy.app/Contents/MacOS/akproxy"},
	{"darwin", "amd64", "akproxy-darwin-universal.zip", "akproxy.app/Contents/MacOS/akproxy"},
	{"windows", "amd64", "akproxy-windows-amd64.zip", "akproxy.exe"},
	{"linux", "amd64", "akproxy-linux-amd64.tar.gz", "akproxy"},
}

func makeArchive(t *testing.T, target updateTarget, version string, siblings ...string) []byte {
	t.Helper()
	check := func(err error) {
		if err != nil {
			t.Fatal(err)
		}
	}
	var buf bytes.Buffer
	if target.platform == "linux" {
		gz := gzip.NewWriter(&buf)
		tw := tar.NewWriter(gz)
		check(tw.WriteHeader(&tar.Header{Name: target.entry, Mode: 0755, Size: int64(len(version))}))
		_, err := tw.Write([]byte(version))
		check(err)
		for _, name := range siblings {
			check(tw.WriteHeader(&tar.Header{Name: name, Mode: 0644}))
		}
		check(tw.Close())
		check(gz.Close())
	} else {
		zw := zip.NewWriter(&buf)
		h := zip.FileHeader{Name: target.entry}
		h.SetMode(0755)
		entry, err := zw.CreateHeader(&h)
		check(err)
		_, err = entry.Write([]byte(version))
		check(err)
		for _, name := range siblings {
			_, err := zw.Create(name)
			check(err)
		}
		check(zw.Close())
	}
	return buf.Bytes()
}
