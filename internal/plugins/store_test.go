package plugins

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha512"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

func check(t *testing.T, e error) {
	t.Helper()
	if e != nil {
		t.Fatal(e)
	}
}
func fixture(t *testing.T, dir, name string) string {
	t.Helper()
	check(t, os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{"name":"`+name+`","version":"1.0.0","main":"p.js","exports":{"./server":"missing.js"},"magpie":{"gateway":"g.js","options":{"x":3}}}`), 0600))
	check(t, os.WriteFile(filepath.Join(dir, "g.js"), []byte(`
 export function onRequest(b,c){c.state.x=c.options.x;return {...b,value:c.state.x}}
 export function onProvider(b,c){return {...b,provider:c.provider.id}}
 export function onAccount(a,c){return {skip:a.kind==="demo"}}
 export function onEvent(b,c){if(b.drop)return null;return {...b,value:c.state.x}}
 export function onResponse(b){b.mutation=true;throw Error("secret")}
 `), 0600))
	check(t, os.WriteFile(filepath.Join(dir, "p.js"), []byte(`
 export default {server: async ({client})=>({
 config(c){c.provider.test={models:{one:{}},api:"https://example.org"}},
 provider:{models:async()=>({two:{}})},
 auth:{provider:"test",methods:[{type:"api"},{type:"oauth",authorize:async()=>({url:"https://example.org",method:"code",callback:async(code)=>({type:"success",refresh:"fake",access:code})})}],
 refresh:async a=>({...a,access:"new"}), usage:async get=>({fresh:(await get()).access==="new"})}
 })}
 `), 0600))
	return dir
}
func TestLifecycle(t *testing.T) {
	needEngine(t)
	ctx := t.Context()
	root := t.TempDir()
	s, err := New(ctx, root, nil, func(e Event) {
		if strings.Contains(encode(e), "secret") {
			t.Error("leaked")
		}
	})
	check(t, err)
	a := fixture(t, t.TempDir(), "a")
	g := Grant{Trusted: true}
	if !errors.Is(s.InstallLocal(ctx, a, Grant{}), Denied) {
		t.Fatal("untrusted")
	}
	check(t, s.InstallLocal(ctx, a, g))
	check(t, s.Configure(ctx, "a", object{"x": 7}))
	p, _ := s.Snapshot().Provider("test")
	_, finish, err := p.Login(ctx, 1, "", nil)
	check(t, err)
	_, err = finish("secret")
	check(t, err)
	p, _ = s.Snapshot().Provider("test")
	check(t, p.RefreshAuth(ctx))
	p, _ = s.Snapshot().Provider("test")
	u, err := p.ReadUsage(ctx)
	check(t, err)
	if string(u) != `{"fresh":true}` {
		t.Fatal("refresh")
	}
	_, err = p.Discover(ctx)
	check(t, err)
	r := s.Snapshot().Begin(nil)
	defer r.Close()
	if string(r.Request(ctx, []byte("{}")).Data) != `{"value":7}` {
		t.Fatal("options")
	}
	if !r.Attempt(ctx, Target{Account: "demo"}, "secret", []byte("{}")).Skip {
		t.Fatal("skip")
	}
	if !r.Event(ctx, []byte(`{"drop":true}`), "", 200).Drop {
		t.Fatal("drop")
	}
	if string(r.Response(ctx, []byte("{}"), 200)) != "{}" {
		t.Fatal("throw")
	}
	check(t, s.Enable(ctx, "a", false))
	check(t, s.Remove(ctx, "a"))
	if s.Snapshot().Active() || string(r.Event(ctx, []byte("{}"), "", 200).Data) != `{"value":7}` {
		t.Fatal("in flight")
	}
	check(t, s.InstallLocal(ctx, a, g))
	if s.List()[0].Enabled {
		t.Fatal("lost switch")
	}
	check(t, s.Enable(ctx, "a", true))
	check(t, s.InstallLocal(ctx, fixture(t, t.TempDir(), "b"), g))
	if q, _ := s.Snapshot().Provider("test"); q.Package != "b" || q.SignedIn {
		t.Fatal("credential isolation")
	}
	check(t, s.Prefer(ctx, "a", "test"))
	check(t, s.Move(ctx, "b", 0))
	s, err = New(ctx, root, nil, nil)
	check(t, err)
	if q, _ := s.Snapshot().Provider("test"); !q.SignedIn || q.Models[0] != "two" || q.Package != "a" {
		t.Fatal("restore")
	}
	check(t, os.WriteFile(filepath.Join(a, "g.js"), []byte("throw Error()"), 0600))
	if s.InstallLocal(ctx, a, g) == nil || !s.List()[1].Loaded {
		t.Fatal("rollback")
	}
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Go(func() {
			for range 5 {
				_ = s.List()
				if err := s.Move(ctx, "a", 1); err != nil {
					t.Error(err)
				}
			}
		})
	}
	wg.Wait()
	check(t, s.Forget(ctx, "a", "test"))
	if q, _ := s.Snapshot().Provider("test"); q.SignedIn {
		t.Fatal("forgotten")
	}
}

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func tarball(t *testing.T, items files) []byte {
	var b bytes.Buffer
	gz := gzip.NewWriter(&b)
	tw := tar.NewWriter(gz)
	var keys []string
	for k := range items {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		v := items[k]
		check(t, tw.WriteHeader(&tar.Header{Name: "package/" + k, Size: int64(len(v)), Mode: 0600}))
		_, err := tw.Write([]byte(v))
		check(t, err)
	}
	check(t, tw.Close())
	check(t, gz.Close())
	return b.Bytes()
}
func TestMetadataAndArchive(t *testing.T) {
	if _, err := unpack(tarball(t, files{"../escape": "x"})); err == nil {
		t.Fatal("archive escape")
	}
	p, err := (files{"package.json": `{"name":"x","description":"desc","author":{"name":"Me"},"magpie":{"name":"own","summary":{"zh":"简","ja":"日","en":"own"},"options":{"sample":1}}}`}).manifest()
	check(t, err)
	m := p.meta(Metadata{Name: "community", Summary: map[string]string{"en": "curated"}})
	if m.Text("zh-CN") != "简" || m.Text("fr") != "curated" || m.Name != "community" || m.Author != "Me" {
		t.Fatal(m)
	}
	if _, err := bind(filepath.Join(t.TempDir(), "missing")); err != Missing {
		t.Fatal(err)
	}
}
func TestRegistry(t *testing.T) {
	needEngine(t)
	ctx := t.Context()
	dir := t.TempDir()
	version := "1.0.0"
	var hit int
	bad := false
	client := &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
		hit++
		meta := object{"name": "demo", "version": version, "magpie": object{"middleware": "g.js"}, "scripts": object{"install": "exit 1"}}
		src := "export function onRequest(b){return b}"
		if bad {
			src = "throw Error()"
		}
		pkg := tarball(t, files{"package.json": encode(meta), "g.js": src})
		hash := sha512.Sum512(pkg)
		meta["dist"] = object{"integrity": "sha512-" + base64.StdEncoding.EncodeToString(hash[:]), "tarball": "https://registry.npmjs.org/demo.tgz"}
		body := encode(meta)
		if r.URL.String() == communityURL {
			body = `{"version":1,"plugins":[{"package":"demo","kind":"middleware","name":"A"},{"package":"bad","kind":"agent"}]}`
		}
		if r.URL.Path == "/demo.tgz" {
			body = string(pkg)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	s, err := New(ctx, dir, client, nil)
	check(t, err)
	check(t, s.RefreshCatalog(ctx))
	if len(s.Search("")) != 1 {
		t.Fatal("filter")
	}
	rel, err := s.Detail(ctx, "demo", "")
	check(t, err)
	if err = s.InstallNPM(ctx, "demo", version, "wrong", Grant{Trusted: true}, false); err != Denied {
		t.Fatal("integrity")
	}
	check(t, s.InstallNPM(ctx, "demo", version, rel.Integrity, Grant{Trusted: true}, false))
	check(t, s.Updates(ctx, "demo", true, true))
	version = "2.0.0"
	before := hit
	s.AutoUpdate(ctx)
	if hit != before {
		t.Fatal("pin")
	}
	check(t, s.Updates(ctx, "demo", true, false))
	check(t, s.Enable(ctx, "demo", false))
	s.AutoUpdate(ctx)
	if hit != before || !s.List()[0].Auto {
		t.Fatal("off")
	}
	check(t, s.Enable(ctx, "demo", true))
	bad = true
	s.AutoUpdate(ctx)
	if s.List()[0].Version != "1.0.0" {
		t.Fatal("rollback")
	}
	bad = false
	s.AutoUpdate(ctx)
	if s.List()[0].Version != version {
		t.Fatal("upgrade")
	}
	again, err := New(ctx, dir, nil, nil)
	check(t, err)
	if len(again.Search("demo")) != 1 {
		t.Fatal("cache")
	}
}

func TestConcurrentRenewal(t *testing.T) {
	needEngine(t)
	ctx := t.Context()
	var changes atomic.Int32
	s, err := New(ctx, t.TempDir(), nil, func(e Event) {
		if e.Action == "credentials" && e.Error == "" {
			changes.Add(1)
		}
	})
	check(t, err)
	path := filepath.Join(t.TempDir(), "renew.js")
	check(t, os.WriteFile(path, []byte(`export default async()=>({auth:{provider:"renew",methods:[{type:"oauth",authorize:async()=>({access:"old",refresh:"fake",expires:1})}],refresh:async()=>({access:"new",expires:Date.now()+3600000}),usage:async get=>({fresh:(await get()).access==="new"})}})`), 0600))
	check(t, s.InstallLocal(ctx, path, Grant{Trusted: true}))
	p, _ := s.Snapshot().Provider("renew")
	_, _, err = p.Login(ctx, 0, "", nil)
	check(t, err)
	p, _ = s.Snapshot().Provider("renew")
	var wg sync.WaitGroup
	for range 6 {
		wg.Go(func() {
			b, err := p.ReadUsage(ctx)
			if err != nil || string(b) != `{"fresh":true}` {
				t.Error("stale credential", err)
			}
		})
	}
	wg.Wait()
	if n := changes.Load(); n != 2 {
		t.Fatalf("want one login + one refresh, got %d", n)
	}
}

func TestPassiveMetadataAndRestore(t *testing.T) {
	// No engine is required to inspect, list or reopen a disabled package.
	before := nextID.Load()
	ctx := t.Context()
	dir := t.TempDir()
	s, err := New(ctx, dir, nil, nil)
	check(t, err)
	path := fixture(t, t.TempDir(), "passive")
	check(t, os.WriteFile(filepath.Join(path, "p.js"), []byte("throw Error()"), 0600))
	meta, err := s.InspectLocal(path)
	check(t, err)
	if meta.Package != "passive" || meta.Kind != "dual" {
		t.Fatal(meta)
	}
	f, err := local(path)
	check(t, err)
	s.disk.Entries = []entry{{Meta: meta, Source: path, Files: f, Off: true}}
	check(t, s.write("state.json", s.disk))
	s, err = New(ctx, dir, nil, nil)
	check(t, err)
	if s.Snapshot().Active() || s.List()[0].Loaded || nextID.Load() != before {
		t.Fatal("passive VM use")
	}
	s.disk.Entries[0].Off = false
	check(t, s.write("state.json", s.disk))
	s, err = New(ctx, dir, nil, nil)
	check(t, err)
	result := s.List()[0]
	if !result.Enabled || result.Loaded || result.Error == "" || s.Snapshot().Active() {
		t.Fatal("load failure changed intent")
	}
	if os.Getenv("AK_TEST_ENGINE") == "" && result.Error != Missing {
		t.Fatal(result.Error)
	}
}

func TestGatewayTimeoutAndOrder(t *testing.T) {
	needEngine(t)
	var failed atomic.Int32
	s, err := New(t.Context(), t.TempDir(), nil, func(e Event) {
		if e.Action == "onEvent" && e.Error == Timeout {
			failed.Add(1)
		}
	})
	check(t, err)
	for k, js := range []string{
		`export function onEvent(){return new Promise(()=>{})}; export function onResponse(){return {ran:true}}`,
		`export function onResponse(b){return {...b,k:(b.k||"")+"b"}}`,
		`export function onResponse(b){return {...b,k:(b.k||"")+"c"}}`,
	} {
		path := filepath.Join(t.TempDir(), string(rune('a'+k))+".gateway.js")
		check(t, os.WriteFile(path, []byte(js), 0600))
		check(t, s.InstallLocal(t.Context(), path, Grant{Trusted: true}))
	}
	check(t, s.Move(t.Context(), "c.gateway.js", 0))
	r := s.Snapshot().Begin(nil)
	defer r.Close()
	for range 2 {
		if raw := r.Event(t.Context(), []byte(`{"x": 1}`), "", 200); string(raw.Data) != `{"x": 1}` {
			t.Fatal("changed timed out frame")
		}
	}
	if failed.Load() != 1 || string(r.Response(t.Context(), []byte("{}"), 200)) != `{"k":"cb"}` {
		t.Fatal("timeout or order")
	}
}
