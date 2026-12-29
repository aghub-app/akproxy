package desktop

import (
	"context"
	"io"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"akproxy/internal/plugins"
)

func identityProxy(t *testing.T, transport pluginTransport) (*Runtime, *plugins.Service, string, string) {
	t.Helper()
	root := pluginEngine(t)
	var rev atomic.Int32
	proxy := sourceUpstream(t, &rev)
	r := newTestRuntimeWithCatalog(t, proxy)
	addr := sourceTestAddress(t)
	base := strings.Replace(defaultConfig(r.paths.Auth, "client"), `proxy-url: ""`, "proxy-url: "+proxy.URL, 1)
	sourceWrite(t, r.paths.Config, strings.Replace(base, "request-retry: 3", "request-retry: 0", 1))
	if transport == nil {
		transport = func(*http.Request) (*http.Response, error) {
			t.Error("unexpected provider fetch")
			return nil, plugins.Denied
		}
	}
	r.pluginClient = &http.Client{Transport: transport}
	pluginCheck(t, r.Start())
	t.Cleanup(r.Shutdown)
	s, err := r.Plugins()
	pluginCheck(t, err)
	awaitSourceModels(t, addr, "client", nil, nil)
	return r, s, addr, root
}

func identityPost(t *testing.T, addr, path, ua, body string) (int, string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "POST", addr+path, strings.NewReader(body))
	pluginCheck(t, err)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer client")
	req.Header.Set("User-Agent", ua)
	req.Header.Set("Session_id", "sample-thread")
	req.Header.Set("X-Magpie-Caller-Agent", "codex")
	req.Header.Set("X-Private", "never-forward")
	resp, err := (&http.Client{Transport: &http.Transport{DisableKeepAlives: true}}).Do(req)
	pluginCheck(t, err)
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	pluginCheck(t, err)
	return resp.StatusCode, string(raw)
}

func TestPluginCodexImageHistory(t *testing.T) {
	_, s, addr, root := identityProxy(t, nil)
	ctx := t.Context()
	pluginCheck(t, s.InstallLocal(ctx, filepath.Join(root, "codex-image-history"), plugins.Grant{Trusted: true}))
	pluginCheck(t, s.Configure(ctx, "@magpie-community/middleware-codex-image-history", map[string]any{"mode": "enforce"}))
	// Observe the unmodified community package's output immediately before routing.
	gate := filepath.Join(t.TempDir(), "observe.gateway.mjs")
	sourceWrite(t, gate, `
    export function onRequest(b,c) {
        const old=b.input[0].content[0], current=b.input[1].content[0]
        if (current.type!=="input_image" || current.image_url!=="data:image/png;base64,NOW")
            return c.reject(409,"current image changed")
        if (c.headers || c.sessionID || /never-forward|Bearer client|0\.169\.0|sample-thread/.test(JSON.stringify(c)))
            return c.reject(409,"private header leaked")
        if (c.agent==="codex" && c.caller?.agent==="codex" && c.caller.name==="Codex" && !c.caller.via.length &&
            old.type==="input_text" && !old.image_url) return c.reject(418,"replaced history")
        if (!c.caller && c.agent!=="codex" && old.image_url==="data:image/png;base64,OLD")
            return c.reject(422,"history intact")
        c.reject(409,"incorrect caller or history")
    }`)
	pluginCheck(t, s.InstallLocal(ctx, gate, plugins.Grant{Trusted: true}))
	const body = `{"model":"fake","client_metadata":{"turn_id":"current"},"input":[
      {"role":"user","content":[{"type":"input_image","image_url":"data:image/png;base64,OLD"}],"internal_chat_message_metadata_passthrough":{"turn_id":"past"}},
      {"role":"user","content":[{"type":"input_image","image_url":"data:image/png;base64,NOW"}],"internal_chat_message_metadata_passthrough":{"turn_id":"current"}}]}`
	for _, tc := range []struct {
		ua   string
		want int
	}{{"generic/1", 422}, {"codex_cli_rs/0.169.0", 418}, {"other/1 codex_cli_rs/0.169.0", 422}, {"codex-impostor/1", 422}} {
		status, b := identityPost(t, addr, "/v1/responses", tc.ua, body)
		if status != tc.want {
			t.Fatalf("%s: %d %.160s", tc.ua, status, b)
		}
	}
}

func TestPluginAccountRoutes(t *testing.T) {
	var hits atomic.Int32
	r, s, addr, _ := identityProxy(t, func(req *http.Request) (*http.Response, error) {
		hits.Add(1)
		if req.URL.String() != "https://route.example.org/v1/chat/completions" || req.Header.Get("Authorization") != "Bearer second" ||
			req.Header.Get("X-Identity") != "demo/work/Codex/sample-thread" || req.Header.Get("X-Private") != "" || req.Header.Get("X-Magpie-Caller-Agent") != "" {
			t.Error("wrong account, model or filtered caller context")
			return nil, plugins.Denied
		}
		return &http.Response{Header: http.Header{}, StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"id":"reply","object":"chat.completion","model":"work","choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`))}, nil
	})
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "switch.mjs")
	sourceWrite(t, path, `export default async()=>({
        config(c){c.provider.demo={api:"https://route.example.org/v1"}},
        provider:{models:async(info,{auth})=>({[auth.key==="first"?"personal":"work"]:{}})},
        auth:{provider:"demo",methods:[{type:"api"}]},
        "chat.headers":async(i,o)=>{
            if(i.message.sessionID===i.sessionID && i.agent==="build" && i.message.model.providerID===i.model.providerID)
                o.headers["x-identity"]=[i.provider.info.id,i.model.id,i.caller.name,i.sessionID].join("/")
        }
    })`)
	pluginCheck(t, s.InstallLocal(ctx, path, plugins.Grant{Trusted: true, Hosts: []string{"route.example.org"}}))
	current := func() plugins.Provider {
		t.Helper()
		p, ok := s.Snapshot().Provider("demo")
		if !ok {
			t.Fatal("missing provider")
		}
		return p
	}
	login := func(key string) error { _, _, err := current().Login(ctx, 0, key, nil); return err }
	pluginCheck(t, login("first"))
	_, err := current().Discover(ctx)
	pluginCheck(t, err)
	awaitSourceModels(t, addr, "client", []string{"personal"}, nil)
	if login("") == nil {
		t.Fatal("empty key accepted")
	}
	awaitSourceModels(t, addr, "client", []string{"personal"}, nil)
	pluginCheck(t, login("second"))
	models, err := FetchModels(addr, "client")
	pluginCheck(t, err)
	if slices.Contains(models, "personal") || len(current().Models) != 0 {
		t.Fatal("previous account still routed")
	}
	pluginCheck(t, r.Restart())
	awaitSourceModels(t, addr, "client", nil, []string{"personal", "work"})
	_, err = current().Discover(ctx)
	pluginCheck(t, err)
	awaitSourceModels(t, addr, "client", []string{"work"}, []string{"personal"})
	post := func(model string) int {
		code, _ := identityPost(t, addr, "/v1/chat/completions", "codex_cli_rs/0.169.0", `{"model":"`+model+`","messages":[{"role":"user","content":"hi"}]}`)
		return code
	}
	if post("personal") == 200 || hits.Load() != 0 {
		t.Fatal("old model sent to new account")
	}
	if post("work") != 200 || hits.Load() != 1 {
		t.Fatal("new model not usable")
	}
	pluginCheck(t, s.Configure(ctx, "switch.mjs", map[string]any{"region": "west"}))
	awaitSourceModels(t, addr, "client", nil, []string{"work", "personal"})
}

func TestPluginSessionFiltering(t *testing.T) {
	for _, v := range []string{"bearer-secret", "principal", "alternate-secret", "unsafe value", strings.Repeat("s", 129)} {
		h := http.Header{"Authorization": {"bearer bearer-secret"}, "X-Api-Key": {"alternate-secret"}, "Session-Id": {v}}
		if pluginSession(h, "principal") != "" {
			t.Error("invalid session accepted")
		}
	}
}
