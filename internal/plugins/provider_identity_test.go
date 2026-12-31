package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func requireProvider(t *testing.T, s *Service, id string) Provider {
	t.Helper()
	p, ok := s.Snapshot().Provider(id)
	if !ok {
		t.Fatalf("missing provider %s", id)
	}
	return p
}

func TestDiscoveryScope(t *testing.T) {
	needEngine(t)
	ctx := t.Context()
	dir := t.TempDir()
	path := fixture(t, t.TempDir(), "catalog")
	s, err := New(ctx, dir, nil, nil)
	check(t, err)
	g := Grant{Trusted: true}
	check(t, s.InstallLocal(ctx, path, g))
	current := func() Provider { return requireProvider(t, s, "test") }
	expect := func(name string) {
		t.Helper()
		if got := current().Models; !slices.Equal(got, []string{name}) {
			t.Fatalf("models %v, want %s", got, name)
		}
	}
	discover := func() { t.Helper(); _, err := current().Discover(ctx); check(t, err); expect("two") }
	oauth := func(code string) {
		t.Helper()
		_, done, err := current().Login(ctx, 1, "", nil)
		check(t, err)
		_, err = done(code)
		check(t, err)
	}
	oauth("A")
	discover()
	check(t, current().RefreshAuth(ctx))
	expect("two")
	oauth("B")
	expect("one")
	s, err = New(ctx, dir, nil, nil)
	check(t, err)
	expect("one")
	if !current().SignedIn {
		t.Fatal("lost login")
	}
	discover()
	check(t, s.Configure(ctx, "catalog", object{"region": "west"}))
	expect("one")
	discover()
	check(t, s.Configure(ctx, "catalog", object{"region": "west"}))
	expect("two")
	// A failed upgrade must not retire the current account's valid models.
	file := filepath.Join(path, "p.js")
	original, err := os.ReadFile(file)
	check(t, err)
	check(t, os.WriteFile(file, []byte("throw Error()"), 0600))
	if s.InstallLocal(ctx, path, g) == nil {
		t.Fatal("bad upgrade accepted")
	}
	expect("two")
	check(t, os.WriteFile(file, original, 0600))
	manifest := filepath.Join(path, "package.json")
	b, err := os.ReadFile(manifest)
	check(t, err)
	check(t, os.WriteFile(manifest, []byte(strings.Replace(string(b), "1.0.0", "1.0.1", 1)), 0600))
	check(t, s.InstallLocal(ctx, path, g))
	expect("one")
	discover()
	check(t, s.Remove(ctx, "catalog"))
	check(t, os.WriteFile(file, append(original, []byte("\n// other build")...), 0600))
	check(t, s.InstallLocal(ctx, path, g))
	expect("one")
	discover()
	check(t, s.InstallLocal(ctx, path, Grant{Trusted: true, Hosts: []string{"example.org"}}))
	expect("one")
}

func TestLateDiscoveryAfterLogin(t *testing.T) {
	needEngine(t)
	for _, key := range []string{"different", "same"} {
		t.Run(key, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			started, resume := make(chan struct{}), make(chan struct{})
			client := &http.Client{Transport: transport(func(req *http.Request) (*http.Response, error) {
				close(started)
				select {
				case <-resume:
					return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("{}"))}, nil
				case <-req.Context().Done():
					return nil, req.Context().Err()
				}
			})}
			s, err := New(ctx, t.TempDir(), client, nil)
			check(t, err)
			path := filepath.Join(t.TempDir(), "late.mjs")
			check(t, os.WriteFile(path, []byte(`export default async()=>({
                auth:{provider:"late",methods:[{type:"api"}]},
                provider:{models:async()=>{await fetch("https://example.org/models");return {old:{}}}}
            })`), 0600))
			check(t, s.InstallLocal(ctx, path, Grant{Trusted: true, Hosts: []string{"example.org"}}))
			p := requireProvider(t, s, "late")
			_, _, err = p.Login(ctx, 0, "same", nil)
			check(t, err)
			p = requireProvider(t, s, "late")
			result := make(chan error, 1)
			go func() {
				models, err := p.Discover(ctx)
				if len(models) != 0 {
					t.Error("returned models from a superseded login")
				}
				result <- err
			}()
			select {
			case <-started:
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			_, _, err = p.Login(ctx, 0, key, nil)
			check(t, err)
			close(resume)
			select {
			case err := <-result:
				if !errors.Is(err, Conflict) || len(requireProvider(t, s, "late").Models) != 0 {
					t.Fatal("late discovery committed", err)
				}
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
		})
	}
}

func TestLoginMetadataAndChatHeaders(t *testing.T) {
	needEngine(t)
	ctx := t.Context()
	dir := t.TempDir()
	// Deliberately use two packages with the same provider ID and distinct
	// credentials. One uses host fetch, the other supplies its own wrapper.
	var want string
	var count int
	client := &http.Client{Transport: transport(func(req *http.Request) (*http.Response, error) {
		count++
		zone, custom := "east", ""
		if want == "beta" {
			zone, custom = "west", "yes"
		}
		h := req.Header
		var body struct{ Model string }
		if req.URL.String() != "https://example.org/v1/chat/completions" ||
			json.NewDecoder(req.Body).Decode(&body) != nil || body.Model != "wire-test" ||
			h.Get("X-Zone") != zone || h.Get("Authorization") != "Bearer fake-"+want ||
			h.Get("X-Example") != "review/test" || h.Get("X-Owner") != want || h.Get("X-Custom") != custom ||
			h.Get("Proxy-Authorization") != "" || req.Host != "example.org" {
			t.Error("incorrect loader metadata, header precedence or package isolation")
			return nil, Denied
		}
		return &http.Response{Header: http.Header{}, StatusCode: 200, Body: io.NopCloser(strings.NewReader("{}"))}, nil
	})}
	s, err := New(ctx, dir, client, nil)
	check(t, err)
	for i, name := range []string{"alpha", "beta"} {
		file := filepath.Join(t.TempDir(), name+".mjs")
		src := strings.ReplaceAll(`
        const owner="OWNER"
        const prompts=[{key:"zone",type:"select"},{key:"plan",type:"select"},{key:"typed",type:"password"},{key:"duplicate",type:"text"}]
        export default async()=>({
            config(c){c.provider.review={api:"https://example.org/v1",name:"Demo",models:{test:{name:"Sample",id:"wire-test"}}}},
            auth:{
                provider:"review",
                methods:[{type:"api",prompts},{type:"api",prompts,authorize:async inputs=>({
                    type:"success",key:"fake-beta",metadata:{zone:"west",extra:"explicit"},ignored:inputs.typed
                })}],
                usage:async get=>(await get()).metadata,
                loader:async get=>{
                    const a=await get()
                    const o={apiKey:a.key,headers:{"x-zone":a.metadata.zone,"x-owner":"loader"}}
                    if(owner==="beta") o.fetch=(url,init)=>{
                        if(init.headers.get("x-example")!=="review/test")throw Error()
                        init.headers.set("x-custom","yes")
                        return fetch(url,init)
                    }
                    return o
                }
            },
            "chat.headers":async(i,o)=>{
                await Promise.resolve()
                if(i.provider.source!=="custom"||i.provider.info.name!=="Demo"||i.provider.info.id!=="review"||
                   i.provider.options.apiKey!=="fake-"+owner||i.model.name!=="Sample"||
                   i.provider.info.models.test!==i.model||i.model.api.id!=="wire-test"||
                   i.message.model.modelID!==i.model.id||i.sessionID!==""||i.caller)throw Error()
                o.headers["x-example"]=i.model.providerID+"/"+i.model.id
                o.headers["x-owner"]=owner
                o.headers.host="elsewhere.example"
                o.headers["proxy-authorization"]="forbidden"
            }
        })`, "OWNER", name)
		check(t, os.WriteFile(file, []byte(src), 0600))
		check(t, s.InstallLocal(ctx, file, Grant{Trusted: true, Hosts: []string{"example.org"}}))
		key := "fake-" + name
		typed := "auxiliary"
		if i == 1 {
			typed = "do-not-store"
		}
		p := requireProvider(t, s, "review")
		_, _, err = p.Login(ctx, i, key, map[string]string{"zone": "east", "plan": "team", "typed": typed, "duplicate": key, "unknown": "unexpected-value"})
		check(t, err)
	}
	state, err := os.ReadFile(filepath.Join(dir, "state.json"))
	check(t, err)
	if strings.Contains(string(state), "do-not-store") || strings.Contains(string(state), "unexpected-value") {
		t.Fatal("sensitive input copied into state")
	}
	s, err = New(ctx, dir, client, nil)
	check(t, err)
	for _, name := range []string{"alpha", "beta", "alpha"} {
		want = name
		check(t, s.Prefer(ctx, name+".mjs", "review"))
		p := requireProvider(t, s, "review")
		metadata, err := p.ReadUsage(ctx)
		check(t, err)
		expected := `{"zone":"east","plan":"team","typed":"auxiliary"}`
		if name == "beta" {
			expected = `{"zone":"west","plan":"team","extra":"explicit"}`
		}
		if !same(metadata, []byte(expected), nil) {
			t.Error("unexpected saved metadata")
		}
		b, err := p.Execute(ctx, []byte(`{"model":"test","messages":[]}`))
		check(t, err)
		check(t, b.Close())
	}
	if count != 3 {
		t.Fatal("unexpected upstream call count", count)
	}
}

// The stock Zen fetch uses the chat.headers session when it is in OpenCode
// format and otherwise makes up its own. No request may leave the test.
func TestCommunityZenSession(t *testing.T) {
	needEngine(t)
	root := os.Getenv("AK_TEST_PACKAGES")
	if root == "" {
		t.Skip("set AK_TEST_PACKAGES")
	}
	const session = "ses_123456789ffeabcdefghijklmn"
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	called := false
	client := &http.Client{Transport: transport(func(req *http.Request) (*http.Response, error) {
		called = true
		if req.URL.String() != "https://example.org/v1/chat/completions" || req.Header.Get("X-Opencode-Session") != session || req.Header.Get("X-Session-Id") != session {
			t.Error("missing original session in Zen upstream request")
		}
		return &http.Response{Header: http.Header{"Content-Type": {"text/event-stream"}}, StatusCode: 200, Body: io.NopCloser(strings.NewReader("data: [DONE]\n\n"))}, nil
	})}
	s, err := New(ctx, t.TempDir(), client, nil)
	check(t, err)
	check(t, s.InstallLocal(ctx, filepath.Join(root, "zen-free"), Grant{Trusted: true, Hosts: []string{"example.org"}}))
	check(t, s.Configure(ctx, "@magpie-community/opencode-zen-free-auth", object{"baseURL": "https://example.org/v1"}))
	p := requireProvider(t, s, "opencode-zen-free")
	_, _, err = p.Login(ctx, 0, "", nil)
	check(t, err)
	p = requireProvider(t, s, p.ID)
	body, err := p.ExecuteWithInfo(ctx, []byte(`{"model":"big-pickle","stream":true,"messages":[{"role":"user","content":"hi"}]}`), RequestInfo{SessionID: session})
	check(t, err)
	check(t, body.Close())
	if !called {
		t.Fatal("no Zen fetch")
	}
}

// A fresh Service has no access to the old VM. Only the saved route may
// supply the model ID and URL, and only for the login which discovered it.
func TestModelRouteRestore(t *testing.T) {
	needEngine(t)
	ctx := t.Context()
	dir := t.TempDir()
	path := filepath.Join(t.TempDir(), "restore.mjs")
	check(t, os.WriteFile(path, []byte(`export default async()=>({
		config(c){c.provider.demo={api:"https://example.org/default",options:{baseURL:"https://example.org/options"},
			models:{item:{id:"static",provider:{api:"https://example.org/static"}}}}},
		auth:{provider:"demo",methods:[{type:"api"}]},
		provider:{models:async(p,{auth})=>({
			item:auth.key==="first"?{api:{id:"dynamic",url:"https://example.org/live",extra:"do-not-cache"}}:{}
		})}
	})`), 0600))
	type target struct{ key, model, path string }
	var got target
	client := &http.Client{Transport: transport(func(req *http.Request) (*http.Response, error) {
		var body struct{ Model string }
		if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
			return nil, err
		}
		got = target{req.Header.Get("Authorization"), body.Model, req.URL.Path}
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("{}"))}, nil
	})}
	s, err := New(ctx, dir, client, nil)
	check(t, err)
	check(t, s.InstallLocal(ctx, path, Grant{Trusted: true, Hosts: []string{"example.org"}}))
	p := func() Provider { return requireProvider(t, s, "demo") }
	login := func(key string) {
		t.Helper()
		_, _, err := p().Login(ctx, 0, key, nil)
		check(t, err)
	}
	send := func(key, model, path string) {
		t.Helper()
		got = target{}
		body, err := p().Execute(ctx, []byte(`{"model":"item","messages":[]}`))
		check(t, err)
		check(t, body.Close())
		if got != (target{"Bearer " + key, model, path + "/chat/completions"}) {
			t.Error("wrong login, wire model or address")
		}
	}
	login("first")
	before := p().CredentialID()
	keys, err := p().Discover(ctx)
	check(t, err)
	keys[0] = "unrelated"
	if p().Models[0] != "item" {
		t.Fatal("caller mutated discovery snapshot")
	}
	raw, err := os.ReadFile(filepath.Join(dir, "state.json"))
	check(t, err)
	if strings.Contains(string(raw), `"extra":"do-not-cache"`) {
		t.Fatal("unexpected model metadata saved")
	}
	s, err = New(ctx, dir, client, nil)
	check(t, err)
	if p().CredentialID() != before {
		t.Fatal("restart lost login identity")
	}
	send("first", "dynamic", "/live")
	login("second")
	if p().CredentialID() == before {
		t.Fatal("login reused identity")
	}
	send("second", "static", "/static")
	_, err = p().Discover(ctx)
	check(t, err)
	// A dynamic model without an API override uses the key and provider
	// defaults, not the static alias which happened to use the same key.
	send("second", "item", "/options")
	check(t, s.Configure(ctx, "restore.mjs", object{"region": "other"}))
	send("second", "static", "/static")
}

func TestLegacyDiscovery(t *testing.T) {
	var e entry
	check(t, json.Unmarshal([]byte(`{"Models":{"demo":["first","second"]}}`), &e))
	d := e.Models["demo"]
	if !slices.Equal(d.Keys, []string{"first", "second"}) || d.APIs != nil || e.Logins["demo"] != 0 {
		t.Fatal("legacy model list or login generation changed")
	}
}
