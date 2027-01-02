package updates

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wailsapp/wails/v3/pkg/updater"
	"github.com/wailsapp/wails/v3/pkg/updater/providers/github"
)

type markedTransport struct{ http.RoundTripper }

func (m markedTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	req.Header.Set("X-Test-Outbound", "true")
	return m.RoundTripper.RoundTrip(req)
}

func TestOfficialUpdaterWithGitHubReleases(t *testing.T) {
	for _, tc := range []struct {
		name, tag, checksum, wantError             string
		status                                     int
		prerelease, noAsset, noUpdate, corrupt, rc bool
	}{
		{name: "verified download waits for restart", tag: "v1.1.0"},
		{name: "verified RC uses outbound transport and waits for restart", tag: "v1.1.0-rc.1", prerelease: true, rc: true},
		{name: "corrupt RC", tag: "v1.1.0-rc.1", prerelease: true, rc: true, checksum: strings.Repeat("0", 64), wantError: "digest mismatch"},
		{name: "current", tag: "v1.0.0", noUpdate: true},
		{name: "no downgrade", tag: "v0.9.0", noUpdate: true},
		{name: "prerelease ignored", tag: "v1.1.0-beta.1", prerelease: true, noUpdate: true},
		{name: "draft only or no releases", status: 404, noUpdate: true},
		{name: "missing checksum", tag: "v1.1.0", checksum: "missing", wantError: "SHA-256"},
		{name: "malformed checksum", tag: "v1.1.0", checksum: "00", wantError: "SHA-256"},
		{name: "corrupt download", tag: "v1.1.0", checksum: strings.Repeat("0", 64), wantError: "digest mismatch"},
		{name: "invalid archive", tag: "v1.1.0", corrupt: true, wantError: "zip"},
		{name: "wrong architecture", tag: "v1.1.0", noAsset: true, wantError: "no asset"},
		{name: "rate limited", status: 403, wantError: "403"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Official updater staging is contained in this test's disposable directory.
			for _, env := range []string{"TMPDIR", "TMP", "TEMP"} {
				t.Setenv(env, t.TempDir())
			}
			var archive bytes.Buffer
			zw := zip.NewWriter(&archive)
			entry, err := zw.Create("akproxy.app/Contents/MacOS/akproxy")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := entry.Write([]byte("new executable")); err != nil {
				t.Fatal(err)
			}
			if err := zw.Close(); err != nil {
				t.Fatal(err)
			}
			payload := archive.Bytes()
			if tc.corrupt {
				payload = []byte("not a zip")
			}
			digest := fmt.Sprintf("%x", sha256.Sum256(payload))
			if tc.checksum != "" {
				digest = tc.checksum
			}
			const asset = "akproxy-darwin-universal.zip"
			downloads := 0
			var server *httptest.Server
			server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("X-Test-Outbound") != "true" {
					t.Errorf("%s bypassed the injected outbound transport", r.URL.Path)
				}
				if (r.URL.Path == "/sums" || r.URL.Path == "/asset") && r.Header.Get("Accept") != "application/octet-stream" {
					t.Errorf("expected binary asset request for %s", r.URL.Path)
					http.Error(w, "expected binary download", http.StatusNotAcceptable)
					return
				}
				switch r.URL.Path {
				case "/repos/aghub-app/akproxy/releases/latest", "/repos/aghub-app/akproxy/releases":
					if tc.status != 0 {
						w.WriteHeader(tc.status)
						return
					}
					assets := []map[string]any{}
					if !tc.noAsset {
						assets = append(assets, map[string]any{"name": asset, "size": len(payload), "url": server.URL + "/asset"})
					}
					if tc.checksum != "missing" {
						assets = append(assets, map[string]any{"name": "SHA256SUMS", "url": server.URL + "/sums"})
					}
					release := map[string]any{"tag_name": tc.tag, "prerelease": tc.prerelease, "assets": assets}
					if tc.rc {
						_ = json.NewEncoder(w).Encode([]any{release})
					} else {
						_ = json.NewEncoder(w).Encode(release)
					}
				case "/sums":
					fmt.Fprintf(w, "%s  %s\n", digest, asset)
				case "/asset":
					downloads++
					_, _ = w.Write(payload)
				default:
					http.NotFound(w, r)
				}
			}))
			defer server.Close()
			client := server.Client()
			client.Transport = markedTransport{client.Transport}
			provider, err := NewProvider(server.URL, client)
			if err != nil {
				t.Fatal(err)
			}
			if tc.rc {
				provider.SetChannel("rc")
			}
			host := &testHost{}
			u := updater.New(host)
			if err := u.Init(updater.Config{CurrentVersion: "1.0.0", Platform: "darwin", Arch: "arm64", Providers: []updater.Provider{provider}, Window: updater.WindowNone}); err != nil {
				t.Fatal(err)
			}
			err = u.CheckAndInstall(context.Background())
			if tc.wantError != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantError) {
					t.Fatalf("error = %v, want %s", err, tc.wantError)
				}
				if u.DownloadedPath() != "" || u.State() != updater.StateError {
					t.Fatal("failed update became installable")
				}
			} else if err != nil {
				t.Fatal(err)
			} else if tc.noUpdate {
				if u.State() != updater.StateUpToDate || downloads != 0 {
					t.Fatal("downloaded an excluded release")
				}
			} else {
				if u.State() != updater.StateReady || downloads != 1 {
					t.Fatalf("state %s, downloads %d", u.State(), downloads)
				}
				data, err := os.ReadFile(filepath.Join(u.DownloadedPath(), "Contents", "MacOS", "akproxy"))
				if err != nil || string(data) != "new executable" {
					t.Fatalf("staged content: %q, %v", data, err)
				}
			}
			if host.quit {
				t.Fatal("download must not restart the application")
			}
		})
	}
}

func TestExactPlatformAssets(t *testing.T) {
	assets := []github.ReleaseAsset{
		{Name: "akproxy.dmg"}, {Name: "akproxy-darwin-universal.zip"},
		{Name: "akproxy-windows-amd64-setup.exe"}, {Name: "akproxy-linux-amd64.deb"},
		{Name: "akproxy-windows-amd64-full.zip"}, {Name: "akproxy-linux-amd64-full.tar.gz"},
		{Name: "akproxy-windows-amd64.zip"}, {Name: "akproxy-linux-amd64.tar.gz"},
	}
	for _, tc := range []struct {
		platform, arch string
		index          int
	}{
		{"darwin", "arm64", 1}, {"darwin", "amd64", 1}, {"windows", "amd64", 6}, {"linux", "amd64", 7}, {"linux", "arm64", -1},
	} {
		if got := MatchAsset(updater.CheckRequest{Platform: tc.platform, Arch: tc.arch}, assets); got != tc.index {
			t.Fatalf("%s/%s = %d", tc.platform, tc.arch, got)
		}
	}
}

type testHost struct{ quit bool }

func (*testHost) Emit(string, ...any) bool         { return true }
func (*testHost) OnEvent(string, func(any)) func() { return func() {} }
func (*testHost) OpenWindow(updater.WindowOptions) updater.WindowHandle {
	panic("headless test opened a window")
}
func (h *testHost) Quit() { h.quit = true }

func TestReleaseChannels(t *testing.T) {
	const asset = "akproxy-darwin-universal.zip"
	for _, tc := range []struct {
		name, channel, current string
		tags                   []string
		want                   string
		missing                bool
	}{
		{"stable skips RC", "stable", "1.0.0", []string{"v1.2.0-rc.1"}, "", false},
		{"stable skips mislabeled RC", "stable", "1.0.0", []string{"v1.2.0-rc.1!"}, "", false},
		{"newer RC", "rc", "1.0.0", []string{"v1.1.0", "v1.2.0-rc.1"}, "1.2.0-rc.1", false},
		{"numeric RC order", "rc", "1.2.0-rc.2", []string{"v1.2.0-rc.9", "v1.2.0-rc.10"}, "1.2.0-rc.10", false},
		{"graduate", "rc", "1.2.0-rc.2", []string{"v1.2.0-rc.2", "v1.2.0"}, "1.2.0", false},
		{"back to stable", "stable", "1.2.0-rc.2", []string{"v1.2.0"}, "1.2.0", false},
		{"never downgrade", "stable", "1.2.0-rc.2", []string{"v1.1.0"}, "", false},
		{"no preview of same version", "rc", "1.2.0", []string{"v1.2.0-rc.2"}, "", false},
		{"other previews and drafts", "rc", "1.0.0", []string{"v2.0.0-alpha.1", "v2.0.0-beta.3", "v2.0.0-rc.0", "v2.0.0-rc.01", "draft:v3.0.0"}, "", false},
		{"alpha does not mask stable", "rc", "1.0.0", []string{"v2.0.0-alpha.1", "v1.1.0"}, "1.1.0", false},
		{"stable checksum", "stable", "1.0.0", []string{"v1.1.0"}, "", true},
		{"RC checksum", "rc", "1.0.0", []string{"v1.2.0-rc.1", "v1.1.0"}, "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/sums" {
					fmt.Fprintf(w, "%s  %s\n", strings.Repeat("a", 64), asset)
					return
				}
				var list []map[string]any
				for _, value := range tc.tags {
					tag := strings.TrimSuffix(strings.TrimPrefix(value, "draft:"), "!")
					assets := []map[string]string{{"name": asset, "url": "http://" + r.Host + "/asset"}}
					if !tc.missing {
						assets = append(assets, map[string]string{"name": "SHA256SUMS", "url": "http://" + r.Host + "/sums"})
					}
					list = append(list, map[string]any{"tag_name": tag, "draft": strings.HasPrefix(value, "draft:"), "prerelease": strings.Contains(tag, "-") && !strings.HasSuffix(value, "!"), "assets": assets})
				}
				switch r.URL.Path {
				case "/repos/aghub-app/akproxy/releases/latest":
					_ = json.NewEncoder(w).Encode(list[0])
				case "/repos/aghub-app/akproxy/releases":
					_ = json.NewEncoder(w).Encode(list)
				default:
					http.NotFound(w, r)
				}
			}))
			defer server.Close()
			p, err := NewProvider(server.URL, nil)
			if err != nil {
				t.Fatal(err)
			}
			p.SetChannel("rc")
			p.SetChannel(tc.channel)
			if p.Channel() != tc.channel {
				t.Fatalf("channel = %s", p.Channel())
			}
			rel, err := p.Check(context.Background(), updater.CheckRequest{CurrentVersion: tc.current, Platform: "darwin", Arch: "arm64"})
			if tc.missing {
				if !errors.Is(err, ErrMissingChecksum) || rel != nil {
					t.Fatalf("missing checksum: %v %v", rel, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if tc.want == "" && rel != nil || tc.want != "" && (rel == nil || rel.Version != tc.want) {
				t.Fatalf("release = %+v, want %q", rel, tc.want)
			}
		})
	}
}

func testZipArchive(t *testing.T, content string) ([]byte, string) {
	t.Helper()
	var archive bytes.Buffer
	zw := zip.NewWriter(&archive)
	entry, err := zw.Create("akproxy.app/Contents/MacOS/akproxy")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := entry.Write([]byte(content)); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	payload := archive.Bytes()
	return payload, fmt.Sprintf("%x", sha256.Sum256(payload))
}

func TestGHTokenInjectionHostScopedAnd401SelfHeal(t *testing.T) {
	const asset = "akproxy-darwin-universal.zip"
	payload, digest := testZipArchive(t, "gh-token-payload")

	var cdnSawAuth atomic.Bool
	cdn := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			cdnSawAuth.Store(true)
		}
		switch r.URL.Path {
		case "/sums":
			fmt.Fprintf(w, "%s  %s\n", digest, asset)
		case "/asset":
			_, _ = w.Write(payload)
		default:
			http.NotFound(w, r)
		}
	}))
	defer cdn.Close()

	var apiSawAuth atomic.Int32
	var rejectAuth atomic.Bool
	var api *httptest.Server
	api = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if auth := r.Header.Get("Authorization"); auth != "" {
			apiSawAuth.Add(1)
			if rejectAuth.Load() {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
		}
		switch r.URL.Path {
		case "/repos/aghub-app/akproxy/releases/latest":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"tag_name": "v1.1.0",
				"assets": []map[string]any{
					{"name": asset, "size": len(payload), "url": api.URL + "/redirect-asset"},
					{"name": "SHA256SUMS", "url": api.URL + "/redirect-sums"},
				},
			})
		case "/redirect-sums":
			http.Redirect(w, r, cdn.URL+"/sums", http.StatusFound)
		case "/redirect-asset":
			http.Redirect(w, r, cdn.URL+"/asset", http.StatusFound)
		default:
			http.NotFound(w, r)
		}
	}))
	defer api.Close()

	for _, env := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(env, t.TempDir())
	}

	var tokenCalls atomic.Int32
	provider, err := NewProvider(api.URL, api.Client(), WithTokenProvider(func(context.Context) string {
		tokenCalls.Add(1)
		return "gho_test_secret_token"
	}))
	if err != nil {
		t.Fatal(err)
	}

	u := updater.New(&testHost{})
	if err := u.Init(updater.Config{CurrentVersion: "1.0.0", Platform: "darwin", Arch: "arm64", Providers: []updater.Provider{provider}, Window: updater.WindowNone}); err != nil {
		t.Fatal(err)
	}
	if err := u.CheckAndInstall(context.Background()); err != nil {
		t.Fatalf("CheckAndInstall with gh token failed: %v", err)
	}
	if apiSawAuth.Load() == 0 {
		t.Fatal("expected gh token to be attached to API requests")
	}
	if cdnSawAuth.Load() {
		t.Fatal("gh token leaked to redirected CDN host")
	}
	if tokenCalls.Load() != 1 {
		t.Fatalf("expected cached token lookup once, got %d", tokenCalls.Load())
	}

	// Simulate an expired/revoked gh token: 401 should invalidate cache and retry anonymously.
	rejectAuth.Store(true)
	rel, err := provider.Check(context.Background(), updater.CheckRequest{CurrentVersion: "1.0.0", Platform: "darwin", Arch: "arm64"})
	if err != nil || rel == nil || rel.Version != "1.1.0" {
		t.Fatalf("expected 401 self-heal anonymous retry to succeed, got rel=%+v err=%v", rel, err)
	}
}

func TestRateLimitDetectionAndWebFallback(t *testing.T) {
	const asset = "akproxy-darwin-universal.zip"
	payload, digest := testZipArchive(t, "fallback-payload")
	resetUnix := time.Now().Add(45 * time.Minute).Truncate(time.Second).Unix()

	rateLimitedAPI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Mode") == "429" {
			w.Header().Set("Retry-After", "120")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"message":"You have exceeded a secondary rate limit"}`))
			return
		}
		w.Header().Set("X-RateLimit-Remaining", "0")
		w.Header().Set("X-RateLimit-Reset", fmt.Sprintf("%d", resetUnix))
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"message":"API rate limit exceeded for 1.2.3.4"}`))
	}))
	defer rateLimitedAPI.Close()

	t.Run("typed rate limit error without fallback", func(t *testing.T) {
		p, err := NewProvider(rateLimitedAPI.URL, rateLimitedAPI.Client())
		if err != nil {
			t.Fatal(err)
		}
		_, err = p.Check(context.Background(), updater.CheckRequest{CurrentVersion: "1.0.0", Platform: "darwin", Arch: "arm64"})
		var rlErr *RateLimitError
		if !errors.Is(err, ErrRateLimited) || !errors.As(err, &rlErr) {
			t.Fatalf("expected RateLimitError, got %v", err)
		}
		if rlErr.StatusCode != http.StatusForbidden || rlErr.ResetAt.Unix() != resetUnix {
			t.Fatalf("unexpected rate limit metadata: %+v", rlErr)
		}
	})

	t.Run("stable fallback via web latest redirect and SHA256SUMS", func(t *testing.T) {
		for _, env := range []string{"TMPDIR", "TMP", "TEMP"} {
			t.Setenv(env, t.TempDir())
		}
		var web *httptest.Server
		web = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "" {
				t.Errorf("fallback request leaked Authorization header")
			}
			switch r.URL.Path {
			case "/aghub-app/akproxy/releases/latest":
				http.Redirect(w, r, web.URL+"/aghub-app/akproxy/releases/tag/v1.1.0", http.StatusFound)
			case "/aghub-app/akproxy/releases/download/v1.1.0/SHA256SUMS":
				fmt.Fprintf(w, "%s  %s\n", digest, asset)
			case "/aghub-app/akproxy/releases/download/v1.1.0/" + asset:
				_, _ = w.Write(payload)
			default:
				http.NotFound(w, r)
			}
		}))
		defer web.Close()

		p, err := NewProvider(rateLimitedAPI.URL, rateLimitedAPI.Client(), WithWebBaseURL(web.URL))
		if err != nil {
			t.Fatal(err)
		}
		u := updater.New(&testHost{})
		if err := u.Init(updater.Config{CurrentVersion: "1.0.0", Platform: "darwin", Arch: "arm64", Providers: []updater.Provider{p}, Window: updater.WindowNone}); err != nil {
			t.Fatal(err)
		}
		if err := u.CheckAndInstall(context.Background()); err != nil {
			t.Fatalf("stable fallback CheckAndInstall failed: %v", err)
		}
		if u.State() != updater.StateReady {
			t.Fatalf("state = %s, want ready", u.State())
		}
	})

	t.Run("rc fallback via releases.atom selects highest valid SemVer", func(t *testing.T) {
		for _, env := range []string{"TMPDIR", "TMP", "TEMP"} {
			t.Setenv(env, t.TempDir())
		}
		var web *httptest.Server
		web = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/aghub-app/akproxy/releases.atom":
				_, _ = fmt.Fprintf(w, `<?xml version="1.0" encoding="UTF-8"?>
<feed xmlns="http://www.w3.org/2005/Atom">
  <entry><id>tag:github.com,2008:Repository/1/v2.0.0-beta.1</id><link rel="alternate" href="%s/aghub-app/akproxy/releases/tag/v2.0.0-beta.1"/></entry>
  <entry><id>tag:github.com,2008:Repository/1/v1.2.0-rc.2</id><link rel="alternate" href="%s/aghub-app/akproxy/releases/tag/v1.2.0-rc.2"/></entry>
  <entry><id>tag:github.com,2008:Repository/1/v1.2.0-rc.10</id><link rel="alternate" href="%s/aghub-app/akproxy/releases/tag/v1.2.0-rc.10"/></entry>
  <entry><id>tag:github.com,2008:Repository/1/v1.1.0</id><link rel="alternate" href="%s/aghub-app/akproxy/releases/tag/v1.1.0"/></entry>
</feed>`, web.URL, web.URL, web.URL, web.URL)
			case "/aghub-app/akproxy/releases/download/v1.2.0-rc.10/SHA256SUMS":
				fmt.Fprintf(w, "%s  %s\n", digest, asset)
			case "/aghub-app/akproxy/releases/download/v1.2.0-rc.10/" + asset:
				_, _ = w.Write(payload)
			default:
				http.NotFound(w, r)
			}
		}))
		defer web.Close()

		p, err := NewProvider(rateLimitedAPI.URL, rateLimitedAPI.Client(), WithWebBaseURL(web.URL))
		if err != nil {
			t.Fatal(err)
		}
		p.SetChannel("rc")

		rel, err := p.Check(context.Background(), updater.CheckRequest{CurrentVersion: "1.2.0-rc.2", Platform: "darwin", Arch: "arm64"})
		if err != nil || rel == nil || rel.Version != "1.2.0-rc.10" {
			t.Fatalf("rc atom fallback = %+v, %v", rel, err)
		}
		// Never downgrade when already on newer stable.
		rel, err = p.Check(context.Background(), updater.CheckRequest{CurrentVersion: "1.2.0", Platform: "darwin", Arch: "arm64"})
		if err != nil || rel != nil {
			t.Fatalf("expected up-to-date on 1.2.0, got %+v, %v", rel, err)
		}
	})

	t.Run("fallback enforces missing checksum and preserves rate limit error when web fails", func(t *testing.T) {
		var mode string
		var web *httptest.Server
		web = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if mode == "down" {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			switch r.URL.Path {
			case "/aghub-app/akproxy/releases/latest":
				http.Redirect(w, r, web.URL+"/aghub-app/akproxy/releases/tag/v1.1.0", http.StatusFound)
			default:
				http.NotFound(w, r)
			}
		}))
		defer web.Close()

		p, err := NewProvider(rateLimitedAPI.URL, rateLimitedAPI.Client(), WithWebBaseURL(web.URL))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := p.Check(context.Background(), updater.CheckRequest{CurrentVersion: "1.0.0", Platform: "darwin", Arch: "arm64"}); !errors.Is(err, ErrMissingChecksum) {
			t.Fatalf("missing checksum in fallback = %v", err)
		}

		mode = "down"
		if _, err := p.Check(context.Background(), updater.CheckRequest{CurrentVersion: "1.0.0", Platform: "darwin", Arch: "arm64"}); !errors.Is(err, ErrRateLimited) {
			t.Fatalf("when fallback also fails, expected original ErrRateLimited, got %v", err)
		}
	})
}
