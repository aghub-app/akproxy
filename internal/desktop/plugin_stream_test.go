package desktop

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"akproxy/internal/plugins"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/executor"
	tr "github.com/router-for-me/CLIProxyAPI/v8/sdk/translator"
)

func TestPluginFrames(t *testing.T) {
	input := ": keep\r\nid: 1\r\nevent: delta\r\ndata: {\r\ndata: \"a\":\"好\"}\r\n\r\ndata: [DONE]\n\n"
	var f frames
	var events []string
	for _, b := range []byte(input) {
		pluginCheck(t, f.feed([]byte{b}, func(frame []byte) error {
			name, data := eventData(frame)
			events = append(events, name+":"+string(data))
			if name == "delta" && string(replaceData(frame, []byte("{}"))) != ": keep\r\nid: 1\r\nevent: delta\r\ndata: {}\r\n\r\n" {
				t.Error("lost fields")
			}
			return nil
		}))
	}
	if len(events) != 2 || events[0] != "delta:{\n\"a\":\"好\"}" || events[1] != ":[DONE]" || len(f.buf) != 0 {
		t.Fatal(events)
	}
	if f.feed(make([]byte, frameLimit+1), nil) != plugins.Invalid {
		t.Fatal("unbounded event")
	}
}

// The upstream never sends its last frame until the caller has the first.
type pausedBody struct {
	ctx                      context.Context
	reads                    atomic.Int32
	waiting, release, closed chan struct{}
	once                     sync.Once
	tail                     string
}

func (b *pausedBody) Read(dst []byte) (int, error) {
	switch b.reads.Add(1) {
	case 1:
		return copy(dst, "data: {\"choices\":[{\"delta\":{\"cont"), nil
	case 2:
		return copy(dst, "ent\":\"first\"}}]}\r\n\r\n"), nil
	case 3:
		close(b.waiting)
		select {
		case <-b.ctx.Done():
			return 0, b.ctx.Err()
		case <-b.release:
			return copy(dst, b.tail), nil
		}
	}
	return 0, io.EOF
}
func (b *pausedBody) Close() error { b.once.Do(func() { close(b.closed) }); return nil }

func TestPluginStreaming(t *testing.T) {
	pluginEngine(t)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	var rev atomic.Int32
	proxy := sourceUpstream(t, &rev)
	r := newTestRuntimeWithCatalog(t, proxy)
	addr := sourceTestAddress(t)
	sourceWrite(t, r.paths.Config, strings.Replace(defaultConfig(r.paths.Auth, "client"), `proxy-url: ""`, "proxy-url: "+proxy.URL, 1))
	bodies := make(chan *pausedBody, 4)
	r.pluginClient = &http.Client{Transport: pluginTransport(func(req *http.Request) (*http.Response, error) {
		if req.URL.String() != "https://stream.example.org/v1/chat/completions" || req.Header.Get("Authorization") != "Bearer fresh" {
			t.Error("wrong target or stale credential")
			return nil, plugins.Denied
		}
		b := &pausedBody{ctx: req.Context(), waiting: make(chan struct{}), release: make(chan struct{}), closed: make(chan struct{})}
		bodies <- b
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: b}, nil
	})}
	pluginCheck(t, r.Start())
	defer r.Shutdown()
	s, err := r.Plugins()
	pluginCheck(t, err)
	path := filepath.Join(t.TempDir(), "stream.mjs")
	sourceWrite(t, path, `
    export default async()=>({
        config(c){c.provider.stream={api:"https://stream.example.org/v1",models:{"stream-test":{}}}},
        auth:{provider:"stream",
            methods:[{type:"oauth",authorize:async()=>({type:"success",refresh:"fake",access:"stale",expires:1})}],
            refresh:async()=>({access:"fresh",expires:Date.now()+3600000}),
            loader:async get=>({apiKey:(await get()).access})}
    })`)
	pluginCheck(t, s.InstallLocal(ctx, path, plugins.Grant{Trusted: true, Hosts: []string{"stream.example.org"}}))
	provider, _ := s.Snapshot().Provider("stream")
	_, _, err = provider.Login(ctx, 0, "", nil)
	pluginCheck(t, err)
	const name = "events.gateway.mjs"
	gate := filepath.Join(t.TempDir(), name)
	sourceWrite(t, gate, `
    export function onRequest(b,c){c.state.skip=b.user==="skip"}
    export function onAccount(a,c){if(c.state.skip)return {skip:true};c.state.safe=a.kind==="stream"&&a.ref.length===32&&!JSON.stringify(a).includes("fake")}
    export function onEvent(b,c){if(c.state.safe)b.mark="safe"; return b}
    `)
	pluginCheck(t, s.InstallLocal(ctx, gate, plugins.Grant{Trusted: true}))
	awaitSourceModels(t, addr, "client", []string{"stream-test"}, nil)
	const data = `{"model":"stream-test","messages":[{"role":"user","content":"hey"}],"stream":true}`
	await := func(ch <-chan struct{}) {
		t.Helper()
		select {
		case <-ch:
		case <-time.After(4 * time.Second):
			t.Fatal("stream stalled")
		}
	}
	client := &http.Client{Timeout: 8 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
	skipReq, err := http.NewRequestWithContext(ctx, "POST", addr+"/v1/chat/completions", strings.NewReader(strings.Replace(data, `"stream":true`, `"stream":false,"user":"skip"`, 1)))
	pluginCheck(t, err)
	skipReq.Header.Set("Authorization", "Bearer client")
	skipReq.Header.Set("Content-Type", "application/json")
	skipped, err := client.Do(skipReq)
	pluginCheck(t, err)
	skipped.Body.Close()
	if skipped.StatusCode < 400 || len(bodies) > 0 {
		t.Fatal("skipped credential reached upstream", skipped.StatusCode)
	}
	t.Log("skipped account", skipped.StatusCode)
	for _, abort := range []bool{true, false} {
		requestCtx, disconnect := context.WithCancel(ctx)
		defer disconnect()
		req, err := http.NewRequestWithContext(requestCtx, "POST", addr+"/v1/chat/completions", strings.NewReader(data))
		pluginCheck(t, err)
		req.Header.Set("Authorization", "Bearer client")
		req.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(req)
		pluginCheck(t, err)
		defer resp.Body.Close()
		reader := bufio.NewReader(resp.Body)
		first, err := reader.ReadString('\n')
		if err != nil || !strings.Contains(first, "first") || !strings.Contains(first, "safe") {
			t.Fatalf("first frame %d %.240s %v", resp.StatusCode, first, err)
		}
		b := <-bodies
		await(b.waiting)
		if abort {
			disconnect()
			await(b.closed)
			continue
		}
		pluginCheck(t, s.Enable(ctx, name, false))
		b.tail = "data: {\"choices\":[{\"delta\":{\"content\":\"last\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n"
		close(b.release)
		rest, err := io.ReadAll(reader)
		pluginCheck(t, err)
		if !strings.Contains(string(rest), "last") || !strings.Contains(string(rest), "safe") || strings.Count(string(rest), "[DONE]") != 1 {
			t.Fatalf("lost tail %s", rest)
		}
		await(b.closed)
	}
	// At the executor boundary an unread downstream chunk must block the
	// next upstream pull. EOF without [DONE] and malformed JSON are errors.
	provider, _ = s.Snapshot().Provider("stream")
	e := pluginExecutor{id: pluginRouteID(provider), provider: "stream", backend: s}
	for _, tail := range []string{"data: broken\n\n", ""} {
		out, err := e.ExecuteStream(ctx, nil, executor.Request{Model: "stream-test", Payload: []byte(data)}, executor.Options{SourceFormat: tr.FormatOpenAI, OriginalRequest: []byte(data)})
		pluginCheck(t, err)
		b := <-bodies
		select {
		case <-b.waiting:
			t.Fatal("read ahead despite blocked consumer")
		case <-time.After(60 * time.Millisecond):
		}
		if got := <-out.Chunks; !strings.Contains(string(got.Payload), "first") {
			t.Fatal("missing first")
		}
		await(b.waiting)
		b.tail = tail
		close(b.release)
		if got := <-out.Chunks; !errors.Is(got.Err, plugins.HTTPError(502)) {
			t.Fatal("expected stream error", got.Err)
		}
		await(b.closed)
	}
}
