package desktop

import (
	"akproxy/internal/plugins"
	"fmt"
	"github.com/MoeForge/moego/ojson"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
)

// Use the actual CPA router and translator. A successful provider initialization
// or an HTTP 200 from a mock is not proof that the client can read the reply.
func TestPluginSDKProtocol(t *testing.T) {
	ctx := t.Context()
	_, s, addr, _ := identityProxy(t, func(r *http.Request) (*http.Response, error) {
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			return nil, err
		}
		stream := ojson.GetBytesNoCopy(raw, "stream").Bool() || r.URL.Query().Get("alt") == "sse"
		var key, shape, body string
		switch r.URL.Path {
		case "/v1/messages":
			key, shape = "X-Api-Key", "messages"
			body = `{"id":"msg_a","type":"message","role":"assistant","model":"claude-test","content":[{"type":"text","text":"success"}],"stop_reason":"end_turn","usage":{"input_tokens":1,"output_tokens":1}}`
			if stream {
				body = `event: message_start
data: {"type":"message_start","message":{"id":"msg_a","type":"message","role":"assistant","model":"claude-test","content":[],"usage":{"input_tokens":1,"output_tokens":0}}}

event: content_block_start
data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}

event: content_block_delta
data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"success"}}

event: content_block_stop
data: {"type":"content_block_stop","index":0}

event: message_delta
data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":1}}

event: message_stop
data: {"type":"message_stop"}

`
			}
		case "/v1/responses":
			key, shape = "Authorization", "input"
			body = `{"id":"resp_a","object":"response","model":"resp-test","status":"completed","output":[{"id":"msg_1","type":"message","role":"assistant","content":[{"type":"output_text","text":"success"}]}]}`
			if stream {
				body = `event: response.created
data: {"type":"response.created","response":{"id":"resp_a","model":"resp-test","created_at":1,"output":[]}}

event: response.output_text.delta
data: {"type":"response.output_text.delta","delta":"success","output_index":0,"content_index":0,"item_id":"msg_1"}

event: response.completed
data: {"type":"response.completed","response":` + body + "}\n\n"
			}
		case "/v1/models/gemini-test:generateContent", "/v1/models/gemini-test:streamGenerateContent":
			key, shape = "X-Goog-Api-Key", "contents"
			body = `{"modelVersion":"gemini-test","candidates":[{"index":0,"content":{"parts":[{"text":"success"}],"role":"model"},"finishReason":"STOP"}]}`
			if stream {
				body = "data: " + body + "\n\n"
			}
		default:
			t.Errorf("wrong plugin endpoint %s", r.URL.Path)
			return nil, plugins.Invalid
		}
		want := "fake"
		if key == "Authorization" {
			want = "Bearer fake"
		} else if r.Header.Get("Authorization") != "" {
			t.Error("unexpected bearer header")
		}
		if r.Header.Get(key) != want || !ojson.GetBytesNoCopy(raw, shape).Exists() {
			t.Errorf("wrong credentials or request format for %s: %s", r.URL.Path, raw)
		}
		h := http.Header{}
		if stream {
			h.Set("Content-Type", "text/event-stream")
		} else {
			h.Set("Content-Type", "application/json")
		}
		return &http.Response{StatusCode: 200, Header: h, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	path := filepath.Join(t.TempDir(), "sdk.mjs")
	sourceWrite(t, path, `export default async()=>({
  config(c){c.provider.sdk={api:"https://api.example.org/v1",models:{
    "resp-test":{provider:{npm:"@ai-sdk/openai"}},
    "claude-test":{provider:{npm:"@ai-sdk/anthropic"}},
    "gemini-test":{provider:{npm:"@ai-sdk/google"}}
  }}},auth:{provider:"sdk",methods:[{type:"api"}]}
 })`)
	pluginCheck(t, s.InstallLocal(ctx, path, plugins.Grant{Trusted: true}))
	p, _ := s.Snapshot().Provider("sdk")
	_, _, err := p.Login(ctx, 0, "fake", nil)
	pluginCheck(t, err)
	models := []string{"resp-test", "claude-test", "gemini-test"}
	awaitSourceModels(t, addr, "client", models, nil)
	for _, model := range models {
		for _, path := range []string{"/v1/chat/completions", "/v1/messages", "/v1/responses"} {
			for _, stream := range []bool{false, true} {
				payload := fmt.Sprintf(`{"model":%q,"messages":[{"role":"user","content":"hi"}],"max_tokens":80,"stream":%t}`, model, stream)
				if path == "/v1/responses" {
					payload = fmt.Sprintf(`{"model":%q,"input":"hi","stream":%t}`, model, stream)
				}
				status, body := identityPost(t, addr, path, "test/1", payload)
				if stream {
					terminal := map[string]string{"/v1/chat/completions": "[DONE]", "/v1/messages": "message_stop", "/v1/responses": "response.completed"}[path]
					if !strings.Contains(body, terminal) {
						t.Errorf("%s %s missing terminal %s: %.300s", model, path, terminal, body)
					}
				}
				if status != 200 || !strings.Contains(body, "success") || strings.Contains(body, `"type":"error"`) {
					t.Errorf("%s %s stream=%t got %d %.300s", model, path, stream, status, body)
				}
			}
		}
	}
}
