package desktop

import (
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"akproxy/internal/plugins"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy"
)

const loginChat = `{"model":"shared-model","messages":[{"role":"user","content":"hi"}]}`
const loginReply = `{"id":"reply","object":"chat.completion","model":"shared-model","choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`

func loginResponse(code int) *http.Response {
	return &http.Response{StatusCode: code, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(loginReply))}
}

func installLoginPlugin(t *testing.T, s *plugins.Service, name string) {
	t.Helper()
	file := filepath.Join(t.TempDir(), name+".mjs")
	sourceWrite(t, file, `export default async()=>({
		config(c){c.provider.shared={api:"https://example.org/v1",models:{"shared-model":{}}}},
		auth:{provider:"shared",methods:[{type:"api"},{type:"oauth",
			prompts:[{key:"account",type:"text"}],
			authorize:async i=>({type:"success",access:i.account,refresh:"fake-refresh"})}],
			refresh:async a=>({access:a.access+"-renewed"}),
			loader:async get=>({apiKey:(await get()).access})}
	})`)
	pluginCheck(t, s.InstallLocal(t.Context(), file, plugins.Grant{Trusted: true, Hosts: []string{"example.org"}}))
}

func loginAs(t *testing.T, s *plugins.Service, method int, key string) plugins.Provider {
	t.Helper()
	p, ok := s.Snapshot().Provider("shared")
	if !ok {
		t.Fatal("missing provider")
	}
	_, _, err := p.Login(t.Context(), method, key, map[string]string{"account": key})
	pluginCheck(t, err)
	p, _ = s.Snapshot().Provider("shared")
	return p
}

// Check the CPA state itself, not just /v1/models, which deduplicates IDs.
func checkPluginRegistration(t *testing.T, r *Runtime, want string, retired ...string) {
	t.Helper()
	r.mu.Lock()
	routes := r.pluginRoutes
	r.mu.Unlock()
	routes.mu.Lock()
	defer routes.mu.Unlock()
	registry := cliproxy.GlobalModelRegistry()
	count := 0
	for _, a := range routes.manager.List() {
		if strings.HasPrefix(a.ID, "akplugin-") {
			count++
			if a.ID != want || a.Provider != want {
				t.Fatal("unexpected CPA credential")
			}
		}
	}
	expected := 0
	if want != "" {
		expected = 1
		if e, ok := routes.manager.Executor(want); !ok || e != routes.routes[want] || len(registry.GetModelsForClient(want)) != 1 || !registry.ClientSupportsModel(want, "shared-model") {
			t.Fatal("missing executor or model")
		}
	}
	if count != expected || len(routes.routes) != expected {
		t.Fatal("duplicate or missing registration", count, len(routes.routes))
	}
	for _, id := range retired {
		_, auth := routes.manager.GetByID(id)
		_, exec := routes.manager.Executor(id)
		if auth || exec || len(registry.GetModelsForClient(id)) != 0 {
			t.Fatal("retired route still present")
		}
	}
}

func TestPluginLoginCooldown(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		late   bool
	}{
		{"unauthorized", 401, false}, {"quota", 429, false}, {"late-quota", 429, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			entered, release := make(chan struct{}), make(chan struct{})
			var a, b atomic.Int32
			r, s, addr, _ := identityProxy(t, func(req *http.Request) (*http.Response, error) {
				switch req.Header.Get("Authorization") {
				case "Bearer fake-first":
					if a.Add(1) == 1 && tc.late {
						close(entered)
						select {
						case <-release:
						case <-req.Context().Done():
							return nil, req.Context().Err()
						}
					}
					return loginResponse(tc.status), nil
				case "Bearer fake-second":
					b.Add(1)
					return loginResponse(200), nil
				default:
					t.Error("unexpected credentials")
					return nil, plugins.Denied
				}
			})
			installLoginPlugin(t, s, "account")
			first := loginAs(t, s, 0, "fake-first")
			old := pluginRouteID(first)
			awaitSourceModels(t, addr, "client", []string{"shared-model"}, nil)
			checkPluginRegistration(t, r, old)
			post := func() int {
				status, _ := identityPost(t, addr, "/v1/chat/completions", "generic/1", loginChat)
				return status
			}
			result := make(chan int, 1)
			resume := sync.OnceFunc(func() { close(release) })
			if tc.late {
				defer resume()
				// Do not use testing.T fatal helpers on the request goroutine.
				req, err := http.NewRequestWithContext(t.Context(), "POST", addr+"/v1/chat/completions", strings.NewReader(loginChat))
				pluginCheck(t, err)
				req.Header.Set("Authorization", "Bearer client")
				req.Header.Set("Content-Type", "application/json")
				go func() {
					resp, err := (&http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}).Do(req)
					if err != nil {
						result <- 0
						return
					}
					resp.Body.Close()
					result <- resp.StatusCode
				}()
				select {
				case <-entered:
				case <-time.After(5 * time.Second):
					t.Fatal("first login never reached upstream")
				}
			} else {
				if got := post(); got != tc.status {
					t.Fatal("first status", got)
				}
				// An ordinary discovery must not clear the original cooldown.
				_, err := first.Discover(t.Context())
				pluginCheck(t, err)
				if post() == 200 || a.Load() != 1 {
					t.Fatal("cooldown bypassed")
				}
			}
			current := pluginRouteID(loginAs(t, s, 0, "fake-second"))
			checkPluginRegistration(t, r, current, old)
			if got := post(); got != 200 {
				t.Fatal("new login blocked", got)
			}
			if tc.late {
				resume()
				if got := <-result; got != 429 {
					t.Fatal("late response", got)
				}
				if got := post(); got != 200 {
					t.Fatal("late error applied to new login", got)
				}
			}
			want := int32(1)
			if tc.late {
				want++
			}
			if a.Load() != 1 || b.Load() != want {
				t.Fatal("wrong account hit count", a.Load(), b.Load())
			}
			checkPluginRegistration(t, r, current, old)
			pluginCheck(t, s.Remove(t.Context(), "account.mjs"))
			checkPluginRegistration(t, r, "", old, current)
		})
	}
}

func TestPluginLoginReferences(t *testing.T) {
	ctx := t.Context()
	var throttle atomic.Bool
	var hits atomic.Int32
	r, s, addr, _ := identityProxy(t, func(req *http.Request) (*http.Response, error) {
		hits.Add(1)
		if throttle.Swap(false) {
			return loginResponse(429), nil
		}
		return loginResponse(200), nil
	})
	gate := filepath.Join(t.TempDir(), "ref.gateway.mjs")
	sourceWrite(t, gate, `export function onAccount(a,c){c.state.ref=a.ref}
		export function onResponse(b,c){return {...b,ref:c.state.ref}}`)
	pluginCheck(t, s.InstallLocal(ctx, gate, plugins.Grant{Trusted: true}))
	ref := func() string {
		t.Helper()
		code, b := identityPost(t, addr, "/v1/chat/completions", "generic/1", loginChat)
		var out struct{ Ref string }
		if code != 200 || json.Unmarshal([]byte(b), &out) != nil || len(out.Ref) != 32 {
			t.Fatal("missing anonymous account ref", code)
		}
		if _, err := hex.DecodeString(out.Ref); err != nil {
			t.Fatal("ref is not opaque")
		}
		return out.Ref
	}
	installLoginPlugin(t, s, "one")
	first := loginAs(t, s, 1, "same-token")
	id1 := pluginRouteID(first)
	ref1 := ref()
	if ref1 == first.CredentialID() || len(first.CredentialID()) != 32 {
		t.Fatal("expected separately scoped IDs")
	}
	pluginCheck(t, first.RefreshAuth(ctx))
	cfg, err := r.ServiceSettings()
	pluginCheck(t, err)
	cfg.RoutingStrategy = strategyFillFirst
	pluginCheck(t, r.SaveService(cfg))
	awaitSourceModels(t, addr, "client", []string{"shared-model"}, nil)
	renewed, _ := s.Snapshot().Provider("shared")
	_, err = renewed.Discover(ctx)
	pluginCheck(t, err)
	if ref() != ref1 {
		t.Fatal("renewal or config reload changed reference")
	}
	checkPluginRegistration(t, r, id1)
	// A second package with the very same provider, login generation and key.
	installLoginPlugin(t, s, "two")
	second := loginAs(t, s, 1, "same-token")
	id2 := pluginRouteID(second)
	ref2 := ref()
	if ref2 == ref1 {
		t.Fatal("different packages shared account ref")
	}
	checkPluginRegistration(t, r, id2, id1)
	throttle.Store(true)
	if code, _ := identityPost(t, addr, "/v1/chat/completions", "generic/1", loginChat); code != 429 {
		t.Fatal("missing cooldown", code)
	}
	before := hits.Load()
	pluginCheck(t, s.Prefer(ctx, "one.mjs", "shared"))
	if ref() != ref1 || hits.Load() != before+1 {
		t.Fatal("cooldown or reference crossed packages")
	}
	checkPluginRegistration(t, r, id1, id2)
	third := loginAs(t, s, 1, "same-token")
	id3 := pluginRouteID(third)
	ref3 := ref()
	if ref3 == ref1 || ref3 == ref2 {
		t.Fatal("re-login reused anonymous reference")
	}
	checkPluginRegistration(t, r, id3, id1, id2)
	pluginCheck(t, r.Restart())
	awaitSourceModels(t, addr, "client", []string{"shared-model"}, nil)
	if ref() != ref3 {
		t.Fatal("restart changed reference")
	}
	checkPluginRegistration(t, r, id3, id1, id2)
}
