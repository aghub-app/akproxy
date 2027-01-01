package desktop

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"akproxy/internal/plugins"
)

func TestPluginModelKey(t *testing.T) {
	models := []string{"test", "test(low)", "test(beta)"}
	for _, suffix := range []string{"minimal", "LOW", "medium", "high", "xhigh", "MAX", "auto", "none", "-1", "0", "08192"} {
		if key, ok := providerModel(models, "test("+suffix+")"); !ok || key != "test" {
			t.Errorf("unresolved CPA suffix %q: %q", suffix, key)
		}
	}
	for _, model := range models {
		if key, ok := providerModel(models, model); !ok || key != model {
			t.Errorf("lost exact model %q: %q", model, key)
		}
	}
	if key, ok := providerModel(models, "test(beta)(high)"); !ok || key != "test(beta)" {
		t.Errorf("lost parenthesized base: %q", key)
	}
	for _, model := range []string{"test()", "test(beta2)", "test(high)x", "test(-2)", "test(1.2)", "test( high )", "test(high)(low)", "absent(high)", "test(99999999999999999999)"} {
		if key, ok := providerModel(models, model); ok {
			t.Errorf("routed unknown model %q to %q", model, key)
		}
	}
}

func TestPluginWireRouting(t *testing.T) {
	ctx := t.Context()
	type sent struct {
		Model                 string
		Stream                bool
		Effort                string `json:"reasoning_effort"`
		URL, Key, API, Custom string
	}
	requests := make(chan sent, 1)
	var defaultCalls atomic.Int32
	r, s, addr, root := identityProxy(t, func(req *http.Request) (*http.Response, error) {
		if req.URL.Host == "base.example.org" {
			defaultCalls.Add(1)
		}
		var got sent
		if err := json.NewDecoder(req.Body).Decode(&got); err != nil {
			return nil, err
		}
		got.URL = req.URL.String()
		got.Key = req.Header.Get("X-Model-Key")
		got.API = req.Header.Get("X-Model-API")
		got.Custom = req.Header.Get("X-Custom")
		select {
		case requests <- got:
		default:
			t.Error("unexpected extra upstream call")
			return nil, plugins.Denied
		}
		contentType, body := "application/json", strings.Replace(loginReply, "shared-model", got.Model, 1)
		if got.Stream {
			contentType = "text/event-stream"
			body = fmt.Sprintf("data: {\"id\":\"reply\",\"model\":%q,\"choices\":[{\"delta\":{\"content\":\"ok\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n", got.Model)
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {contentType}}, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	path := filepath.Join(t.TempDir(), "models.mjs")
	sourceWrite(t, path, `export default async()=>({
		config(c){c.provider.models={api:"https://base.example.org/v1",models:{
			test:{id:"wire-test",provider:{api:"https://static.example.org/chat/"}},
			"test(low)":{id:"wire-literal",provider:{api:"https://static.example.org/literal"}},
			"test(beta)":{id:"wire-beta",provider:{api:"https://static.example.org/beta"}},
			plain:{}, extra:{provider:{api:"https://alternate.example.org/v1"}}
		}}},
		provider:{models:async (info,{auth})=>{
			if(info.models.test.id!=="test"||info.models.test.api.id!=="wire-test")throw Error()
			return {test:{api:{id:"wire-live",url:"https://live.example.org/list"}},
				other:{api:{id:"wire-other",url:"https://live.example.org/second"}},
				extra:{api:{url:"https://alternate.example.org/list"}}}
		}},
		auth:{provider:"models",methods:[{type:"api"}],loader:async (get,info)=>{
			const {key}=await get()
			if(key==="plain")return {}
			const baseURL=key==="override"?"https://loader.example.org/takeover//":
				key==="alternate"?"https://alternate.example.org/loader":""
			return {baseURL,fetch:(url,init)=>{
				const key=init.headers.get("x-model-key")
				if(JSON.parse(init.body).model!==info.models[key].api.id)throw Error()
				init.headers.set("x-custom","yes")
				return fetch(url,init)
			}}
		}},
		"chat.headers"(input,out){
			out.headers["x-model-key"]=input.model.id
			out.headers["x-model-api"]=input.model.api.id
		}
	})`)
	pluginCheck(t, s.InstallLocal(ctx, path, plugins.Grant{Trusted: true}))
	pluginCheck(t, s.InstallLocal(ctx, filepath.Join(root, "model-map"), plugins.Grant{Trusted: true}))
	pluginCheck(t, s.Configure(ctx, "@magpie-community/middleware-model-map", map[string]any{"mapping": map[string]string{"client-model": "test", "client-high": "test(high)"}}))
	current := func() plugins.Provider {
		p, ok := s.Snapshot().Provider("models")
		if !ok {
			t.Fatal("missing provider")
		}
		return p
	}
	login := func(key string) {
		t.Helper()
		_, _, err := current().Login(ctx, 0, key, nil)
		pluginCheck(t, err)
	}
	discover := func() {
		t.Helper()
		_, err := current().Discover(ctx)
		pluginCheck(t, err)
		awaitSourceModels(t, addr, "client", []string{"test", "other"}, []string{"plain", "wire-live", "wire-other", "wire-test"})
	}
	const chat = "/v1/chat/completions"
	post := func(path, model string, stream bool) (int, string) {
		// Exercise suffix-only intent as well as its priority over a body value.
		effort := `"reasoning_effort":"medium",`
		if model == "test(high)" && !stream {
			effort = ""
		}
		payload := fmt.Sprintf(`{"model":%q,%s"messages":[{"role":"user","content":"hi"}],"stream":%t}`, model, effort, stream)
		switch path {
		case "/v1/responses":
			payload = fmt.Sprintf(`{"model":%q,"input":"hi","stream":%t}`, model, stream)
		case "/v1/messages":
			payload = fmt.Sprintf(`{"model":%q,"messages":[{"role":"user","content":"hi"}],"max_tokens":80,"stream":%t}`, model, stream)
		}
		return identityPost(t, addr, path, "generic/1", payload)
	}
	verify := func(path, model string, want sent) {
		t.Helper()
		for _, stream := range []bool{false, true} {
			code, b := post(path, model, stream)
			if code != 200 || !strings.Contains(b, "ok") || stream && path == chat && strings.Count(b, "[DONE]") != 1 {
				t.Fatalf("%s %s stream=%v failed with %d %.360q", path, model, stream, code, b)
			}
			if strings.HasPrefix(model, "client-") || strings.HasSuffix(model, ")") {
				hasModel := func(id string) bool { return strings.Contains(b, `"model":"`+id+`"`) }
				if !hasModel(model) || hasModel(want.Model) || want.Key != model && hasModel(want.Key) {
					t.Fatalf("%s missing client model %s stream=%v: %.500q", path, model, stream, b)
				}
			}
			want.Stream = stream
			select {
			case got := <-requests:
				if got != want {
					t.Fatalf("upstream %+v, want %+v", got, want)
				}
			default:
				t.Fatal("missing upstream request")
			}
		}
	}
	target := func(key, wire, base, custom, effort string) sent {
		return sent{Model: wire, Effort: effort, URL: "https://" + base + "/chat/completions", Key: key, API: wire, Custom: custom}
	}
	check := func(model, key, wire, base, custom string) {
		t.Helper()
		verify(chat, model, target(key, wire, base, custom, "medium"))
	}
	// The transport records
	// every call, including any accidental fallback that also returns 200.
	suffix := func(name, wire, base, custom string) {
		t.Helper()
		before := defaultCalls.Load()
		for _, path := range []string{chat, "/v1/messages", "/v1/responses"} {
			verify(path, "test(high)", target("test", wire, base, custom, "high"))
		}
		calls := defaultCalls.Load() - before
		if calls != 0 {
			t.Fatalf("%s: %d requests reached the default host", name, calls)
		}
		t.Logf("%s test(high) -> %s at %s, 3 protocols JSON + SSE, effort=high, default calls=%d", name, wire, base, calls)
	}
	denied := func(model string) {
		t.Helper()
		if code, _ := post(chat, model, false); code < 400 || len(requests) != 0 {
			t.Fatalf("%s: expected rejection without transport, status=%d calls=%d", model, code, len(requests))
		}
	}
	login("plain")
	awaitSourceModels(t, addr, "client", []string{"test", "plain"}, []string{"wire-test"})
	check("test", "test", "wire-test", "static.example.org/chat", "")
	suffix("static", "wire-test", "static.example.org/chat", "")
	check("test(low)", "test(low)", "wire-literal", "static.example.org/literal", "")
	check("test(beta)", "test(beta)", "wire-beta", "static.example.org/beta", "")
	check("plain", "plain", "plain", "base.example.org/v1", "")
	check("extra", "extra", "extra", "alternate.example.org/v1", "")
	discover()
	check("client-model", "test", "wire-live", "live.example.org/list", "")
	suffix("dynamic", "wire-live", "live.example.org/list", "")
	verify(chat, "test(512)", target("test", "wire-live", "live.example.org/list", "", "minimal"))
	verify(chat, "test(-1)", target("test", "wire-live", "live.example.org/list", "", "auto"))
	verify(chat, "test(0)", target("test", "wire-live", "live.example.org/list", "", "none"))
	denied("test(unknown)")
	login("custom")
	suffix("custom-static", "wire-test", "static.example.org/chat", "yes")
	check("client-model", "test", "wire-test", "static.example.org/chat", "yes")
	discover()
	suffix("custom-dynamic", "wire-live", "live.example.org/list", "yes")
	verify(chat, "client-high", target("test", "wire-live", "live.example.org/list", "yes", "high"))
	check("other", "other", "wire-other", "live.example.org/second", "yes")
	check("extra", "extra", "extra", "alternate.example.org/list", "yes")
	pluginCheck(t, r.Restart())
	awaitSourceModels(t, addr, "client", []string{"test", "other"}, []string{"wire-live", "plain"})
	check("client-model", "test", "wire-live", "live.example.org/list", "yes")
	login("override")
	check("test", "test", "wire-test", "loader.example.org/takeover", "yes")
	discover()
	check("client-model", "test", "wire-live", "loader.example.org/takeover", "yes")
	login("alternate")
	check("test", "test", "wire-test", "alternate.example.org/loader", "yes")
}
