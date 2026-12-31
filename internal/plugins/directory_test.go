package plugins

import (
	"crypto/sha512"
	"encoding/base64"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
)

func TestDesktopDirectory(t *testing.T) {
	ctx := t.Context()
	manifest := object{"name": "demo", "version": "1.0.0", "main": "p.js"}
	archive := tarball(t, files{"package.json": encode(manifest), "p.js": `
 export default {server:async()=>({
   config(c){c.provider.demo={api:"https://api.demo.org/v1",models:{first:{}}}},
   auth:{provider:"demo",methods:[
     {type:"api",label:"Key"},
     {type:"api",keyless:true,authorize:async()=>({type:"success",key:"test-public"})},
     {type:"api",prompts:[{key:"access",type:"password",message:"Token"}],
      authorize:async input=>({type:"success",key:input.access})},
     {type:"api",prompts:[{key:"session",type:"password",message:"Cookie"}]},
     {type:"api",keyless:false,prompts:[{key:"alias",type:"input",message:"Alias"}],
      authorize:async()=>({type:"success"})}
   ]}
 })}
 `})
	digest := sha512.Sum512(archive)
	integrity := "sha512-" + base64.StdEncoding.EncodeToString(digest[:])
	manifest["dist"] = object{"integrity": integrity, "tarball": "https://registry.npmjs.org/demo.tgz"}
	client := &http.Client{Transport: transport(func(req *http.Request) (*http.Response, error) {
		var body string
		switch req.URL.String() {
		case communityURL:
			body = `{"version":1,"plugins":[{"package":"demo","name":"Demo","summary":{"zh":"测试","en":"Test"}}]}`
		case "https://registry.npmjs.org/demo/latest", "https://registry.npmjs.org/demo/1.0.0":
			body = encode(manifest)
		case "https://registry.npmjs.org/demo.tgz":
			body = string(archive)
		default:
			t.Fatalf("unexpected network call: %s", req.URL)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	root := t.TempDir()
	s, err := New(ctx, root, client, nil)
	check(t, err)
	check(t, s.RefreshCatalog(ctx))
	if _, err = s.Review(ctx, "unlisted"); err != Denied {
		t.Fatal("outside catalog")
	}
	a, err := s.Review(ctx, "demo")
	check(t, err)
	if !slices.Equal(a.Hosts, []string{"api.demo.org"}) || s.Snapshot().Active() || s.Directory()[0].Description != "测试" {
		t.Fatal("review must not run code", a)
	}
	bad := a
	bad.Integrity = "wrong"
	if s.Approve(ctx, bad) != Denied {
		t.Fatal("tampered approval")
	}
	for _, h := range []string{"*.demo.org", "api.demo.org:443", "localhost", "127.0.0.1", "foo.localhost", "a/b"} {
		bad = a
		bad.Hosts = []string{h}
		if s.Approve(ctx, bad) != Invalid {
			t.Fatal(h)
		}
	}
	t.Run("login lifecycle", func(t *testing.T) {
		needEngine(t)
		check(t, s.Approve(ctx, a))
		if s.Approve(ctx, a) != Conflict {
			t.Fatal("replayed install")
		}
		p, ok := s.Snapshot().Provider("demo")
		if !ok {
			t.Fatal("missing provider")
		}
		methods := s.Directory()[0].Services[0].Methods
		for i, want := range []bool{false, true, true, false, false} {
			if len(methods) <= i || methods[i].Keyless != want {
				t.Fatalf("method %d: expected keyless=%t, got %+v", i, want, methods)
			}
		}
		if _, _, err := p.Login(ctx, 2, "", map[string]string{"access": "dummy-token-abcd"}); err != nil {
			t.Fatal(err)
		}
		if !strings.HasSuffix(s.Directory()[0].Services[0].Account, "abcd") {
			t.Fatal("custom login did not use its own token field")
		}
		p, _ = s.Snapshot().Provider("demo")
		_, _, err := p.Login(ctx, 0, "do-not-expose-keys-w9a2", nil)
		check(t, err)
		info := s.Directory()
		if len(info) != 1 || !info[0].Loaded || info[0].Auto || !strings.HasSuffix(info[0].Services[0].Account, "w9a2") || strings.Contains(encode(info), "do-not-expose") {
			t.Fatal("account projection")
		}
		if s.SaveSettings(ctx, "demo", "[]", nil, true) != Invalid || s.Directory()[0].Auto {
			t.Fatal("partial options")
		}
		check(t, s.SaveSettings(ctx, "demo", `{"x":1}`, a.Hosts, true))
		check(t, s.Enable(ctx, "demo", false))
		s, err = New(ctx, root, client, nil)
		check(t, err)
		st := s.Directory()[0]
		if st.Loaded || st.Enabled || !st.Auto || st.Services[0].Active || !strings.HasSuffix(st.Services[0].Account, "w9a2") {
			t.Fatal("paused account not retained")
		}
		check(t, s.Remove(ctx, "demo"))
		if s.Directory()[0].Installed {
			t.Fatal("still installed")
		}
		check(t, s.Approve(ctx, a))
		st = s.Directory()[0]
		if !st.Enabled || st.Auto || !st.Services[0].Active || st.Options != `{"x":1}` || st.Services[0].Account == "" {
			t.Fatal("reinstall did not restore", st)
		}
		check(t, s.Remove(ctx, "demo"))
		check(t, s.Forget(ctx, "demo", "demo"))
		if len(s.Directory()[0].Services) > 0 {
			t.Fatal("forgotten login retained")
		}
	})
}
