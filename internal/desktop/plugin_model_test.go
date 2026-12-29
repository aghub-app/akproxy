package desktop

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"akproxy/internal/plugins"
)

func TestPluginWireRouting(t *testing.T) {
	ctx := t.Context()
	type sent struct {
		Model                 string
		Stream                bool
		URL, Key, API, Custom string
	}
	requests := make(chan sent, 1)
	r, s, addr, root := identityProxy(t, func(req *http.Request) (*http.Response, error) {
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
			plain:{}, denied:{provider:{api:"https://unapproved.example.org/v1"}}
		}}},
		provider:{models:async (info,{auth})=>{
			if(info.models.test.id!=="test"||info.models.test.api.id!=="wire-test")throw Error()
			return {test:{api:{id:"wire-live",url:"https://live.example.org/list"}},
				other:{api:{id:"wire-other",url:"https://live.example.org/second"}},
				denied:{api:{url:"https://unapproved.example.org/list"}}}
		}},
		auth:{provider:"models",methods:[{type:"api"}],loader:async (get,info)=>{
			const {key}=await get()
			if(key==="plain")return {}
			const baseURL=key==="override"?"https://loader.example.org/takeover//":
				key==="blocked"?"https://unapproved.example.org/loader":""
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
	pluginCheck(t, s.InstallLocal(ctx, path, plugins.Grant{Trusted: true, Hosts: []string{"base.example.org", "static.example.org", "live.example.org", "loader.example.org"}}))
	pluginCheck(t, s.InstallLocal(ctx, filepath.Join(root, "model-map"), plugins.Grant{Trusted: true}))
	pluginCheck(t, s.Configure(ctx, "@magpie-community/middleware-model-map", map[string]any{"mapping": map[string]string{"client-model": "test"}}))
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
	post := func(model string, stream bool) (int, string) {
		return identityPost(t, addr, "/v1/chat/completions", "generic/1", fmt.Sprintf(`{"model":%q,"messages":[{"role":"user","content":"hi"}],"stream":%t}`, model, stream))
	}
	check := func(model, key, wire, base, custom string) {
		t.Helper()
		for _, stream := range []bool{false, true} {
			code, b := post(model, stream)
			if code != 200 || !strings.Contains(b, "ok") || stream && strings.Count(b, "[DONE]") != 1 {
				t.Fatalf("%s stream=%v failed with %d %.360q", model, stream, code, b)
			}
			if model == "client-model" && (!strings.Contains(b, model) || strings.Contains(b, wire)) {
				t.Fatal("gateway did not restore model name")
			}
			want := sent{Model: wire, Stream: stream, URL: "https://" + base + "/chat/completions", Key: key, API: wire, Custom: custom}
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
	denied := func(model string) {
		t.Helper()
		if code, _ := post(model, false); code < 400 || len(requests) != 0 {
			t.Fatal("unapproved host reached transport", code)
		}
	}
	login("plain")
	awaitSourceModels(t, addr, "client", []string{"test", "plain"}, []string{"wire-test"})
	check("test", "test", "wire-test", "static.example.org/chat", "")
	check("plain", "plain", "plain", "base.example.org/v1", "")
	denied("denied")
	discover()
	check("client-model", "test", "wire-live", "live.example.org/list", "")
	login("custom")
	check("client-model", "test", "wire-test", "static.example.org/chat", "yes")
	discover()
	check("other", "other", "wire-other", "live.example.org/second", "yes")
	denied("denied")
	pluginCheck(t, r.Restart())
	awaitSourceModels(t, addr, "client", []string{"test", "other"}, []string{"wire-live", "plain"})
	check("client-model", "test", "wire-live", "live.example.org/list", "yes")
	login("override")
	check("test", "test", "wire-test", "loader.example.org/takeover", "yes")
	discover()
	check("client-model", "test", "wire-live", "loader.example.org/takeover", "yes")
	login("blocked")
	denied("test")
}
