package desktop

import (
	"akproxy/internal/plugins"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func pluginCheck(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

type pluginTransport func(*http.Request) (*http.Response, error)

func (f pluginTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func pluginEngine(t *testing.T) string {
	t.Helper()
	src, root := os.Getenv("AK_TEST_ENGINE"), os.Getenv("AK_TEST_PACKAGES")
	if src == "" || root == "" {
		t.Skip("set AK_TEST_ENGINE and AK_TEST_PACKAGES")
	}
	// Install into the disposable go test binary directory, as in a distribution.
	dst, err := plugins.EnginePath()
	pluginCheck(t, err)
	if _, err := os.Stat(dst); os.IsNotExist(err) {
		b, err := os.ReadFile(src)
		pluginCheck(t, err)
		f, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0700)
		pluginCheck(t, err)
		_, err = f.Write(b)
		pluginCheck(t, err)
		pluginCheck(t, f.Close())
		t.Cleanup(func() { os.Remove(dst) })
	}
	return root
}
func TestPluginProxy(t *testing.T) {
	root := pluginEngine(t)
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	var rev, hits atomic.Int32
	proxy := sourceUpstream(t, &rev)
	r := newTestRuntimeWithCatalog(t, proxy)
	addr := sourceTestAddress(t)
	base := strings.Replace(defaultConfig(r.paths.Auth, "client"), `proxy-url: ""`, "proxy-url: "+proxy.URL, 1)
	base = strings.Replace(base, "request-retry: 3", "request-retry: 0", 1)
	sourceWrite(t, r.paths.Config, base)
	r.pluginClient = &http.Client{Transport: pluginTransport(func(req *http.Request) (*http.Response, error) {
		hits.Add(1)
		var got struct {
			ModelConfiguration struct{ ModelID string }
			Message            string
		}
		if req.URL.String() != "https://api.v0.dev/v1/chats" || req.Header.Get("Authorization") != "Bearer fake-v0" || json.NewDecoder(req.Body).Decode(&got) != nil || got.ModelConfiguration.ModelID != "v0-pro" || !strings.Contains(got.Message, "hello") {
			t.Error("unexpected upstream model, content or credential")
			return nil, plugins.Denied
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"id":"chat-one","messages":[{"role":"assistant","content":"fine","finishReason":"stop"}]}`))}, nil
	})}
	pluginCheck(t, r.Start())
	defer r.Shutdown()
	s, err := r.Plugins()
	pluginCheck(t, err)
	const v0 = "@magpie-community/opencode-v0-auth"
	const mapping = "@magpie-community/middleware-model-map"
	pluginCheck(t, s.InstallLocal(ctx, filepath.Join(root, "v0"), plugins.Grant{Trusted: true, Hosts: []string{"api.v0.dev"}}))
	p, ok := s.Snapshot().Provider("v0")
	if !ok {
		t.Fatal("v0 absent")
	}
	_, _, err = p.Login(ctx, 0, "fake-v0", nil)
	pluginCheck(t, err)
	pluginCheck(t, s.InstallLocal(ctx, filepath.Join(root, "model-map"), plugins.Grant{Trusted: true}))
	pluginCheck(t, s.Configure(ctx, mapping, map[string]any{"mapping": map[string]string{"fast": "v0-pro"}}))
	gate := filepath.Join(t.TempDir(), "guard.gateway.mjs")
	sourceWrite(t, gate, `
 export function onRequest(b,c){if(b.model==="blocked") c.reject(418,"no");c.state.drop=b.user==="drop"}
 export function onProvider(b,c){if(c.provider.id!=="v0")return; if(b.input)b.input="hello";else b.messages[0].content="hello";return b}
 export function onEvent(d,c){if(c.state.drop && d.choices?.[0]?.delta?.content)return null}
 `)
	pluginCheck(t, s.InstallLocal(ctx, gate, plugins.Grant{Trusted: true}))
	models := []string{"v0-pro", "v0-mini"}
	awaitSourceModels(t, addr, "client", models, nil)
	do := func(key, path, model, user string, stream bool) (int, string) {
		t.Helper()
		b := fmt.Sprintf(`{"model":%q,"messages":[{"role":"user","content":"original"}],"max_tokens":40,"stream":%t,"user":%q}`, model, stream, user)
		if path == "/v1/responses" {
			b = fmt.Sprintf(`{"model":%q,"input":"original","stream":%t}`, model, stream)
		}
		req, err := http.NewRequestWithContext(ctx, "POST", addr+path, strings.NewReader(b))
		pluginCheck(t, err)
		req.Header.Set("Content-Type", "application/json")
		if path == "/v1/messages" {
			req.Header.Set("X-Api-Key", key)
			req.Header.Set("Anthropic-Version", "2023-06-01")
		} else {
			req.Header.Set("Authorization", "Bearer "+key)
		}
		resp, err := (&http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}).Do(req)
		pluginCheck(t, err)
		defer resp.Body.Close()
		data, err := io.ReadAll(resp.Body)
		pluginCheck(t, err)
		return resp.StatusCode, string(data)
	}
	chat := "/v1/chat/completions"
	if code, _ := do("wrong", chat, "blocked", "", false); code != 401 {
		t.Fatal("unauthenticated", code)
	}
	if code, _ := do("client", chat, "blocked", "", false); code != 418 || hits.Load() != 0 {
		t.Fatal("reject", code, hits.Load())
	}
	success := func(key, path string, stream bool) {
		t.Helper()
		code, b := do(key, path, "fast", "", stream)
		if code != 200 || !strings.Contains(b, "fine") || !strings.Contains(b, "fast") || strings.Contains(b, "v0-pro") || stream && path == chat && !strings.Contains(b, "[DONE]") {
			t.Fatalf("%s stream=%t status=%d body %.650s", path, stream, code, b)
		}
		t.Logf("%s stream=%t 200 fast -> v0-pro -> fast", path, stream)
	}
	for _, path := range []string{chat, "/v1/messages", "/v1/responses"} {
		success("client", path, false)
		success("client", path, true)
	}
	if code, b := do("client", chat, "fast", "drop", true); code != 200 || strings.Contains(b, "fine") || !strings.Contains(b, "[DONE]") {
		t.Fatal("drop", code, b)
	}
	if string(sourceBytes(t, r.paths.Config)) != base {
		t.Fatal("rewrote user yaml")
	}
	svc, err := r.ServiceSettings()
	pluginCheck(t, err)
	svc.ClientAPIKeys = []string{"rotated"}
	svc.RoutingStrategy = strategyFillFirst
	pluginCheck(t, r.SaveService(svc))
	awaitSourceModels(t, addr, "rotated", models, nil)
	if code, _ := do("client", chat, "blocked", "", false); code != 401 {
		t.Fatal("old key", code)
	}
	success("rotated", chat, false)
	pluginCheck(t, s.Enable(ctx, mapping, false))
	if code, _ := do("rotated", chat, "fast", "", false); code == 200 {
		t.Fatal("alias still routed")
	}
	pluginCheck(t, s.Enable(ctx, mapping, true))
	pluginCheck(t, s.Enable(ctx, v0, false))
	awaitSourceModels(t, addr, "rotated", nil, models)
	pluginCheck(t, s.Enable(ctx, v0, true))
	awaitSourceModels(t, addr, "rotated", models, nil)
	pluginCheck(t, r.Restart())
	awaitSourceModels(t, addr, "rotated", models, nil)
	success("rotated", chat, true)
	pluginCheck(t, s.Remove(ctx, v0))
	awaitSourceModels(t, addr, "rotated", nil, models)
}
