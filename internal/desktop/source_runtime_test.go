package desktop

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	coreauth "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
)

func sourceBytes(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func sourceWrite(t *testing.T, path, body string) {
	t.Helper()
	if err := writeAtomic(path, []byte(body)); err != nil {
		t.Fatal(err)
	}
}

func sourceTestAddress(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	t.Setenv(EnvPortKey, strconv.Itoa(l.Addr().(*net.TCPAddr).Port))
	return "http://" + l.Addr().String()
}

func awaitSourceModels(t *testing.T, address, key string, want, absent []string) {
	t.Helper()
	var models []string
	var err error
	for deadline := time.Now().Add(6 * time.Second); time.Now().Before(deadline); {
		models, err = FetchModels(address, key)
		ok := err == nil
		for _, m := range want {
			ok = ok && slices.Contains(models, m)
		}
		for _, m := range absent {
			ok = ok && !slices.Contains(models, m)
		}
		if ok {
			return
		}
		time.Sleep(40 * time.Millisecond)
	}
	t.Fatalf("models = %v (%v), want %v without %v", models, err, want, absent)
}

func checkSourceChat(t *testing.T, address, key string, models ...string) {
	t.Helper()
	client := http.Client{Timeout: 4 * time.Second, Transport: &http.Transport{}}
	defer client.CloseIdleConnections()
	for _, model := range models {
		payload := fmt.Sprintf(`{"model":%q,"messages":[{"role":"user","content":"ping"}]}`, model)
		req, err := http.NewRequestWithContext(t.Context(), "POST", address+"/v1/chat/completions", strings.NewReader(payload))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+key)
		req.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		var reply struct {
			Choices []struct{ Message struct{ Content string } }
		}
		if err != nil || resp.StatusCode != 200 || json.Unmarshal(body, &reply) != nil || len(reply.Choices) != 1 || reply.Choices[0].Message.Content != "pong-"+model {
			t.Fatalf("%s chat HTTP %d: %s (%v)", model, resp.StatusCode, body, err)
		}
	}
}

// The same loopback server is the SDK's forward proxy. Reject CONNECT so
// background version and catalog checks never reach the public network.
func sourceUpstream(t *testing.T, rev *atomic.Int32) *httptest.Server {
	t.Helper()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "CONNECT" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		base := "http://" + r.Host
		switch r.URL.Path {
		case "/usage":
			fmt.Fprint(w, `{"usage":{}}`)
		case "/catalog":
			fmt.Fprintf(w, `{"opencode-go":{"id":"opencode-go","api":"%[1]s/openai/v1","npm":"@ai-sdk/openai-compatible","models":{
   "test-o%[2]d":{"name":"OpenAI test","modalities":{"input":["text","image"]},"limit":{"context":8000}},
   "test-c%[2]d":{"provider":{"npm":"@ai-sdk/anthropic","api":"%[1]s/claude/v1"}},
   "test-g%[2]d":{"provider":{"npm":"@ai-sdk/google","api":"%[1]s/google/v1beta"}}}}}`, base, rev.Load())
		case "/v1/models":
			fmt.Fprint(w, `{"data":[{"id":"test-manual"}]}`)
		case "/openai/v1/chat/completions", "/v1/chat/completions":
			var body struct{ Model string }
			if json.NewDecoder(r.Body).Decode(&body) != nil || r.Header.Get("Authorization") != "Bearer fixture" {
				w.WriteHeader(401)
				return
			}
			fmt.Fprintf(w, `{"id":"chatcmpl-test","object":"chat.completion","model":"%s","choices":[{"index":0,"message":{"role":"assistant","content":"pong-%s"},"finish_reason":"stop"}]}`, body.Model, body.Model)
		case "/claude/v1/messages":
			var body struct{ Model string }
			if json.NewDecoder(r.Body).Decode(&body) != nil || !strings.HasPrefix(body.Model, "test-c") {
				w.WriteHeader(400)
				return
			}
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprintf(w, `event: message_start
data: {"type":"message_start","message":{"id":"msg_test","type":"message","role":"assistant","model":"%s","content":[],"usage":{"input_tokens":1,"output_tokens":0}}}

event: content_block_start
data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}

event: content_block_delta
data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"pong-%s"}}

event: content_block_stop
data: {"type":"content_block_stop","index":0}

event: message_delta
data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":2}}

event: message_stop
data: {"type":"message_stop"}

`, body.Model, body.Model)
		default:
			model, ok := strings.CutPrefix(r.URL.Path, "/google/v1beta/models/")
			if !ok || !strings.HasSuffix(model, ":generateContent") {
				http.NotFound(w, r)
				return
			}
			fmt.Fprintf(w, `{"candidates":[{"content":{"role":"model","parts":[{"text":"pong-%s"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":1,"candidatesTokenCount":2}}`, strings.TrimSuffix(model, ":generateContent"))
		}
	}))
	t.Cleanup(s.Close)
	return s
}

func TestSourceRuntime(t *testing.T) {
	var rev atomic.Int32
	upstream := sourceUpstream(t, &rev)
	stubKeyValidation(t, upstream.URL+"/usage")
	r := newTestRuntimeWithCatalog(t, upstream)
	r.catalog.sourceURL = upstream.URL + "/catalog"
	address := sourceTestAddress(t)
	base := strings.Replace(defaultConfig(r.paths.Auth, "client"), `proxy-url: ""`, "proxy-url: "+upstream.URL, 1)
	base = strings.Replace(base, "request-retry: 3", "request-retry: 0", 1)
	sourceWrite(t, r.paths.Config, base)
	unchanged := func() {
		t.Helper()
		if sha256.Sum256(sourceBytes(t, r.paths.Config)) != sha256.Sum256([]byte(base)) {
			t.Fatal("config.yaml SHA-256 changed")
		}
	}
	if err := r.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.Shutdown)
	done := r.done
	effective := r.effectivePath
	for path, mode := range map[string]os.FileMode{effective: 0600, filepath.Dir(effective): 0700} {
		info, err := os.Stat(path)
		if err != nil || (runtime.GOOS != "windows" && info.Mode().Perm() != mode) {
			t.Fatalf("private mode %o: %v", mode, err)
		}
	}
	original := []string{"test-o0", "test-c0", "test-g0"}
	updated := []string{"test-o1", "test-c1", "test-g1"}
	add := func() APISource {
		t.Helper()
		src, err := r.AddCatalogSource(pageOpenCodeGo, "fixture")
		if err != nil {
			t.Fatal(err)
		}
		if home, err := r.Home(); err != nil || !home.HasCredentials {
			t.Fatalf("source-only home: %v", err)
		}
		unchanged()
		return src
	}
	src := add()
	awaitSourceModels(t, address, "client", original, nil)
	checkSourceChat(t, address, "client", original...)
	rev.Store(1)
	if _, err := r.RefreshAPISource(src.ID); err != nil {
		t.Fatal(err)
	}
	awaitSourceModels(t, address, "client", updated, original)
	checkSourceChat(t, address, "client", updated...)
	unchanged()
	if err := r.DeleteAPISource(src.ID); err != nil {
		t.Fatal(err)
	}
	awaitSourceModels(t, address, "client", nil, updated)
	unchanged()
	if home, err := r.Home(); err != nil || home.HasCredentials {
		t.Fatalf("last source still present: %v", err)
	}
	src = add()
	awaitSourceModels(t, address, "client", updated, original)

	// Both invalid input and a real failed rename must keep the previous files and routes.
	snapshot := sourceBytes(t, r.sourcesPath())
	previous := sourceBytes(t, effective)
	sourceWrite(t, r.paths.Config, base+"trusted-proxies: [not-an-ip]\n")
	if err := r.DeleteAPISource(src.ID); err == nil {
		t.Fatal("accepted invalid projection")
	}
	// Give both debounced watchers time to consume the invalid external edit.
	time.Sleep(400 * time.Millisecond)
	if !bytes.Equal(previous, sourceBytes(t, effective)) || !bytes.Equal(snapshot, sourceBytes(t, r.sourcesPath())) {
		t.Fatal("invalid edit changed a healthy snapshot")
	}
	checkSourceChat(t, address, "client", updated...)
	sourceWrite(t, r.paths.Config, base)
	failedTarget := t.TempDir()
	r.editMu.Lock()
	r.effectivePath = failedTarget // replacing a directory with a file must fail
	r.editMu.Unlock()
	err := r.DeleteAPISource(src.ID)
	r.editMu.Lock()
	r.effectivePath = effective
	r.editMu.Unlock()
	if err == nil || !bytes.Equal(snapshot, sourceBytes(t, r.sourcesPath())) {
		t.Fatal("failed publication changed durable sources")
	}
	checkSourceChat(t, address, "client", updated...)
	unchanged()

	// An atomic external YAML edit and a Settings save must retain both owners.
	manual := fmt.Sprintf(`
# preserved hand-written upstream
openai-compatibility:
  - name: user
    base-url: %s/v1
    api-key-entries: [{api-key: fixture}]
    models: [{name: test-manual, alias: test-manual}]
`, upstream.URL)
	sourceWrite(t, r.paths.Config, base+manual)
	all := append(slices.Clone(updated), "test-manual")
	awaitSourceModels(t, address, "client", all, original)
	svc, err := r.ServiceSettings()
	if err != nil {
		t.Fatal(err)
	}
	svc.ClientAPIKeys = []string{"rotated"}
	svc.RoutingStrategy = strategyFillFirst
	if err := r.SaveService(svc); err != nil {
		t.Fatal(err)
	}
	awaitSourceModels(t, address, "rotated", all, original)
	if _, err := FetchModels(address, "client"); err == nil || !strings.Contains(err.Error(), "401") {
		t.Fatalf("old key: %v", err)
	}
	if _, ok := r.coreAuth.Selector().(*coreauth.FillFirstSelector); !ok {
		t.Fatal("live CPA routing strategy did not update")
	}
	cfg, err := loadConfig(effective)
	if err != nil || cfg.Routing.Strategy != strategyFillFirst || !bytes.Contains(sourceBytes(t, r.paths.Config), []byte("# preserved hand-written upstream")) {
		t.Fatalf("settings projection: %v", err)
	}
	checkSourceChat(t, address, "rotated", all...)

	// Exercise both login and delete entry points. CPA must actually observe the file.
	route := r.subscriptions().logins["codex"]
	const account = "source-test.json"
	route.Authenticator = fixtureLogin{"codex", func(context.Context) (*coreauth.Auth, error) {
		a := fixtureAccount("codex", account)
		a.Metadata["expired"] = "2099-01-01T00:00:00Z"
		return a, nil
	}}
	if err := r.login(route, nil); err != nil {
		t.Fatal(err)
	}
	waitForCondition(t, 5*time.Second, func() bool { return r.activeAccount(account) != nil }, "OAuth file not picked up")
	checkSourceChat(t, address, "rotated", all...)
	if err := r.DeleteAccount(account); err != nil {
		t.Fatal(err)
	}
	waitForCondition(t, 5*time.Second, func() bool { a := r.activeAccount(account); return a == nil || a.Disabled }, "OAuth file still active")
	checkSourceChat(t, address, "rotated", all...)
	if r.done != done || !bytes.Equal(snapshot, sourceBytes(t, r.sourcesPath())) {
		t.Fatal("hot changes restarted CPA or rewrote sources")
	}
	if err := r.Stop(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Dir(effective)); !os.IsNotExist(err) {
		t.Fatal("effective directory leaked")
	}
	// Cold boot with no hand-written upstream or network catalog lookup.
	sourceWrite(t, r.paths.Config, base)
	if err := r.Start(); err != nil {
		t.Fatal(err)
	}
	awaitSourceModels(t, address, "client", updated, []string{"test-manual"})
	checkSourceChat(t, address, "client", updated...)
	unchanged()
}
