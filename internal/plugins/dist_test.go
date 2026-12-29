package plugins

import (
	"crypto/sha512"
	"encoding/base64"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
)

func TestCommunityDistribution(t *testing.T) {
	const name, version = distScope + "demo", "1.2.3"
	const file = "tgz/magpie-community-demo-1.2.3.tgz"
	m := object{"name": name, "version": version, "main": "index.js", "magpie": object{"icon": "kiro-color"}}
	data := tarball(t, files{"package.json": encode(m), "index.js": `
        import fs from "node:fs";
        const endpoint = "mcp-endpoint.json", loopback = "127.0.0.1", api = "https://api.demo.org/v1";
        throw Error("review must not execute")
    `})
	h := sha512.Sum512(data)
	digest := "sha512-" + base64.StdEncoding.EncodeToString(h[:])
	index := encode(object{"version": 1, "packages": object{name: object{"latest": version, "versions": object{version: object{"file": file, "integrity": digest, "manifest": m}}}}})
	for _, mode := range []string{"missing", "stale", "unavailable", "corrupt", "off-scope", "bad-path", "wrong-package", "absent", "invalid-npm", "missing-archive"} {
		t.Run(mode, func(t *testing.T) {
			var indexes, archives atomic.Int32
			client := &http.Client{Transport: transport(func(req *http.Request) (*http.Response, error) {
				status, body := 200, ""
				switch req.URL.String() {
				case communityURL:
					body = encode(object{"version": 1, "plugins": []Metadata{{Package: name, Name: "Demo", Community: mode != "off-scope"}}})
				case distIndexURL:
					indexes.Add(1)
					body = index
					switch mode {
					case "bad-path":
						body = strings.Replace(body, file, "tgz/../other.tgz", 1)
					case "wrong-package":
						body = strings.Replace(body, `"name":"`+name+`"`, `"name":"another"`, 1)
					case "absent":
						body = strings.Replace(body, name, "missing", 1)
					}
				case distBase + file:
					archives.Add(1)
					body = string(data)
					if mode == "corrupt" {
						body += "!"
					}
				default:
					if req.URL.Host != "registry.npmjs.org" {
						t.Errorf("unexpected request to %s", req.URL)
						status = 403
						break
					}
					status = 404
					switch mode {
					case "stale", "missing-archive":
						if req.URL.Path == "/demo.tgz" {
							break
						}
						v := "1.0.0"
						if mode == "missing-archive" {
							v = version
						}
						if !strings.HasSuffix(req.URL.Path, "/latest") && !strings.HasSuffix(req.URL.Path, "/"+v) {
							break
						}
						status = 200
						body = encode(object{"name": name, "version": v, "dist": object{"integrity": digest, "tarball": "https://registry.npmjs.org/demo.tgz"}})
					case "unavailable":
						status = 503
					case "invalid-npm":
						status = 200
						body = "{}"
					}
				}
				return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}, nil
			})}
			ctx := t.Context()
			s, err := New(ctx, t.TempDir(), client, nil)
			check(t, err)
			check(t, s.RefreshCatalog(ctx))
			a, err := s.Review(ctx, name)
			var want error
			switch mode {
			case "off-scope", "absent":
				want = NotPublished
			case "corrupt", "bad-path", "wrong-package", "invalid-npm":
				want = VerificationFailed
			}
			if err != want || s.Snapshot().Active() {
				t.Fatalf("review %v, expected %v, active %v", err, want, s.Snapshot().Active())
			}
			if mode == "off-scope" && indexes.Load() != 0 {
				t.Fatal("untrusted listing queried community")
			}
			if want != nil {
				if mode != "corrupt" && archives.Load() != 0 {
					t.Fatal("download before verification")
				}
				return
			}
			if s.Directory()[0].Icon != "kiro-color" || !a.RequiresLocalService || a.Version != version || a.Integrity != digest || !slices.Equal(a.Hosts, []string{"api.demo.org"}) {
				t.Fatal("incorrect preview", a)
			}
			pinned, err := s.Detail(ctx, name, a.Version)
			check(t, err)
			if pinned.Integrity != a.Integrity || pinned.Version != a.Version {
				t.Fatal("changed on confirmation")
			}
			a.Integrity = "changed"
			if s.Approve(ctx, a) != Denied || indexes.Load() != 1 || archives.Load() != 1 {
				t.Fatal("approval, artifact or index reuse failed")
			}
		})
	}
}
