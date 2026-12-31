package plugins

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Use the unmodified provider for the listener, state check and result page.
// Only the two external account requests are simulated.
func TestCommandCodeBrowserLogin(t *testing.T) {
	needEngine(t)
	root := os.Getenv("AK_TEST_PACKAGES")
	if root == "" {
		t.Skip("requires the pinned Magpie community packages")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	calls := make(chan string, 8)
	client := &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "api.commandcode.ai" {
			t.Errorf("unexpected host %s", r.URL.Host)
			return nil, Denied
		}
		var body string
		switch r.URL.Path {
		case "/v1/whoami":
			body = `{"user":{"email":"fixture@example.test"}}`
		case "/v1/billing/subscriptions":
			body = `{"subscriptions":[]}`
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
			return nil, Denied
		}
		calls <- r.URL.Path
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body)), ContentLength: int64(len(body)), Request: r}, nil
	})}
	s, err := New(ctx, t.TempDir(), client, nil)
	check(t, err)
	check(t, s.InstallLocal(ctx, filepath.Join(root, "commandcode"), Grant{Trusted: true}))
	p := requireProvider(t, s, "commandcode-plan")
	auth, complete, err := p.Login(ctx, 0, "", nil)
	check(t, err)
	target, err := url.Parse(auth.URL)
	check(t, err)
	q := target.Query()
	cb, err := url.Parse(q.Get("callback"))
	check(t, err)
	if target.Host != "commandcode.ai" || auth.Method != "auto" || complete == nil || cb.Scheme != "http" || cb.Hostname() != "127.0.0.1" || cb.Port() == "" || cb.Path != "/callback" || q.Get("state") == "" || len(calls) != 0 {
		t.Fatal("missing local browser login challenge")
	}
	finished := make(chan error, 1)
	go func() { _, err := complete(""); finished <- err }()
	browser := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}, Timeout: 5 * time.Second}
	post := func(state string) (int, string) {
		t.Helper()
		resp, err := browser.PostForm(cb.String(), url.Values{"apiKey": {"fixture"}, "state": {state}})
		if err != nil {
			t.Fatalf("browser callback failed (%T)", err)
		}
		defer resp.Body.Close()
		b, err := io.ReadAll(resp.Body)
		check(t, err)
		return resp.StatusCode, string(b)
	}
	if status, _ := post("wrong"); status != 403 || len(calls) != 0 || requireProvider(t, s, p.ID).SignedIn {
		t.Fatal("wrong state accepted", status)
	}
	status, body := post(q.Get("state"))
	if status != 200 || !strings.Contains(body, "fixture@example.test") {
		t.Fatalf("missing final sign-in page, status %d", status)
	}
	check(t, <-finished)
	if !requireProvider(t, s, p.ID).SignedIn || len(calls) != 2 || <-calls != "/v1/whoami" || <-calls != "/v1/billing/subscriptions" {
		t.Fatal("sign-in did not persist the verified account")
	}
}

func TestCancelBrowserLoginClosesListener(t *testing.T) {
	needEngine(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	s, err := New(ctx, t.TempDir(), nil, nil)
	check(t, err)
	f := files{"package.json": `{"name":"test-browser","main":"index.mjs"}`, "index.mjs": `
 import {createServer} from "node:http"
 export default async()=>({auth:{provider:"test-browser",methods:[{
   type:"oauth",async authorize(){
     const server=createServer((_,res)=>res.end("ready"))
     await new Promise(resolve=>server.listen(0,"127.0.0.1",resolve))
     return {url:"http://127.0.0.1:"+server.address().port,method:"auto",callback:()=>new Promise(()=>{})}
   }
 }]}})`}
	check(t, s.install(ctx, f, "npm", Grant{Trusted: true}, false, nil, true))
	p := requireProvider(t, s, "test-browser")
	auth, complete, err := p.Login(ctx, 0, "", nil)
	check(t, err)
	browser := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}, Timeout: 2 * time.Second}
	finished := make(chan error, 1)
	go func() { _, err := complete(""); finished <- err }()
	response, err := browser.Get(auth.URL)
	check(t, err)
	response.Body.Close()
	cancel()
	select {
	case err = <-finished:
		if err == nil || requireProvider(t, s, p.ID).SignedIn {
			t.Fatal("canceled login saved an account")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("login cancellation did not stop the listener")
	}
	u, err := url.Parse(auth.URL)
	check(t, err)
	listener, err := net.Listen("tcp", u.Host)
	check(t, err)
	listener.Close()
}
