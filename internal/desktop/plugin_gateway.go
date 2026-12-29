package desktop

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strings"

	"akproxy/internal/plugins"
	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/api/handlers"
)

var protocols = map[string]string{"/v1/chat/completions": "chat", "/v1/responses": "responses", "/v1/messages": "anthropic"}

// Client identity is a compatibility hint, never an authorization decision.
// Only known product names cross the boundary, never arbitrary UA text or
// client-supplied forwarding chains.
func pluginCaller(ua string) *plugins.Caller {
	product, _, _ := strings.Cut(strings.TrimSpace(ua), " ")
	product = strings.ToLower(product)
	product = strings.TrimPrefix(product, "@agentclientprotocol/")
	name, _, _ := strings.Cut(product, "/")
	c := &plugins.Caller{Via: []string{}}
	switch name {
	case "codex_cli_rs", "codex", "codex-cli", "codex_vscode", "codex_desktop", "acp-extension-codex", "codex-acp":
		c.Agent, c.Name = "codex", "Codex"
	case "claude-cli", "claude-code":
		c.Agent, c.Name = "claude", "Claude Code"
	case "opencode", "opencode-cli":
		c.Agent, c.Name = "opencode", "OpenCode"
	case "pi", "pi-coding-agent":
		c.Agent, c.Name = "pi", "Pi"
	case "cursor", "cursor-cli":
		c.Agent, c.Name = "cursor-local", "Cursor"
	default:
		return nil
	}
	return c
}

var sessionToken = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,128}$`)

func pluginSession(h http.Header, principal string) string {
	auth := strings.Fields(h.Get("Authorization"))
	for _, name := range []string{
		"X-Magpie-Session", "X-Opencode-Session", "X-Session-Affinity", "X-Session-Id",
		"Session_id", "Session-Id", "X-Claude-Code-Session-Id", "X-Conversation-Id",
		"X-Deepseek-Harness-Session-Id", "Agent-Session-Id", "X-Mavis-Session-Id",
	} {
		id := strings.TrimSpace(h.Get(name))
		if sessionToken.MatchString(id) && id != principal && id != h.Get("X-Api-Key") && id != h.Get("X-Goog-Api-Key") && !slices.Contains(auth, id) {
			return id
		}
	}
	return ""
}

func (r *pluginRoutes) middleware(g *gin.Context) {
	if r.backend == nil || g.Request.Method != "POST" {
		g.Next()
		return
	}
	snap := r.backend.Snapshot()
	if !snap.Active() {
		g.Next()
		return
	}
	protocol := protocols[g.Request.URL.Path]
	if protocol == "" {
		g.Next()
		return
	}
	ctx := g.Request.Context()
	// CPA installs router authentication after extra middleware. Validate with
	// its live manager before exposing even the model or parsing the body.
	result, authErr := r.access.Authenticate(ctx, g.Request)
	if authErr != nil || result == nil {
		g.Next()
		return
	}
	p := &pluginRequest{snap: snap, info: plugins.RequestInfo{
		Caller:    pluginCaller(g.Request.UserAgent()),
		SessionID: pluginSession(g.Request.Header, result.Principal),
	}}
	g.Set(requestKey, p)
	if !snap.HasGateways() {
		g.Next()
		return
	}
	body, err := handlers.ReadRequestBody(g)
	g.Request.Body.Close()
	if err != nil {
		g.AbortWithStatus(http.StatusRequestEntityTooLarge)
		return
	}
	var req struct {
		Model  string
		Stream bool
	}
	if json.Unmarshal(body, &req) == nil {
		info := map[string]any{"protocol": protocol, "model": req.Model, "stream": req.Stream, "path": g.Request.URL.Path}
		if caller := p.info.Caller; caller != nil {
			info["agent"], info["caller"] = caller.Agent, caller
		}
		p.run = snap.Begin(info)
		defer p.run.Close()
		out := p.run.Request(ctx, body)
		if j := out.Reject; j != nil {
			detail := gin.H{"message": j.Message, "type": "invalid_request_error"}
			reply := gin.H{"error": detail}
			if protocol == "anthropic" {
				reply["type"] = "error"
			}
			g.AbortWithStatusJSON(j.Status, reply)
			return
		}
		body = out.Data
		w := &gatewayWriter{ResponseWriter: g.Writer, ctx: ctx, run: p.run}
		// The SDK gzip middleware runs inside this wrapper. Ask it for plain
		// frames so hooks never receive compressed fragments.
		g.Request.Header.Set("Accept-Encoding", "identity")
		g.Writer = w
		defer w.finish()
	}
	g.Request.Body = io.NopCloser(bytes.NewReader(body))
	g.Request.ContentLength = int64(len(body))
	g.Request.Header.Del("Content-Length")
	g.Request.Header.Del("Content-Encoding")
	g.Next()
}

const frameLimit = 8 << 20

// frames retains at most one unfinished SSE event. A frame can span many
// writes, including between CR and LF or in a UTF-8 sequence.
type frames struct {
	buf  []byte
	line int
}

func (f *frames) feed(p []byte, emit func([]byte) error) error {
	for len(p) > 0 {
		i := bytes.IndexByte(p, '\n')
		n := i + 1
		if i < 0 {
			n = len(p)
		}
		if len(f.buf)+n > frameLimit {
			return plugins.Invalid
		}
		f.buf = append(f.buf, p[:n]...)
		p = p[n:]
		if i < 0 {
			break
		}
		if len(bytes.TrimSuffix(f.buf[f.line:len(f.buf)-1], []byte("\r"))) == 0 {
			if err := emit(f.buf); err != nil {
				return err
			}
			f.buf = f.buf[:0]
			f.line = 0
		} else {
			f.line = len(f.buf)
		}
	}
	return nil
}
func eventData(frame []byte) (string, []byte) {
	var name string
	var data []byte
	for line := range bytes.SplitSeq(frame, []byte("\n")) {
		line = bytes.TrimSuffix(line, []byte("\r"))
		k, v, ok := bytes.Cut(line, []byte(":"))
		if !ok {
			continue
		}
		v = bytes.TrimPrefix(v, []byte(" "))
		switch string(k) {
		case "event":
			name = string(v)
		case "data":
			if data != nil {
				data = append(data, '\n')
			}
			data = append(data, v...)
		}
	}
	return name, data
}
func replaceData(frame, data []byte) []byte {
	var out bytes.Buffer
	written := false
	for line := range bytes.SplitAfterSeq(frame, []byte("\n")) {
		if !bytes.HasPrefix(line, []byte("data:")) {
			out.Write(line)
			continue
		}
		if !written {
			out.WriteString("data: ")
			out.Write(data)
			if bytes.HasSuffix(line, []byte("\r\n")) {
				out.WriteByte('\r')
			}
			out.WriteByte('\n')
			written = true
		}
	}
	return out.Bytes()
}

type gatewayWriter struct {
	gin.ResponseWriter
	ctx         context.Context
	run         *plugins.Run
	frames      frames
	json        bytes.Buffer
	passthrough bool
}

func (w *gatewayWriter) WriteHeader(code int) {
	w.Header().Del("Content-Length")
	w.ResponseWriter.WriteHeader(code)
}
func (w *gatewayWriter) WriteString(s string) (int, error) { return w.Write([]byte(s)) }
func (w *gatewayWriter) Write(p []byte) (int, error) {
	if err := w.ctx.Err(); err != nil {
		return 0, err
	}
	h := w.Header()
	kind := h.Get("Content-Type")
	if w.passthrough || h.Get("Content-Encoding") != "" && h.Get("Content-Encoding") != "identity" {
		return w.ResponseWriter.Write(p)
	}
	h.Del("Content-Length")
	switch {
	case strings.Contains(kind, "event-stream"):
		if err := w.frames.feed(p, w.event); err != nil {
			return 0, err
		}
		return len(p), nil
	case strings.Contains(kind, "json"):
		if w.json.Len()+len(p) > 32<<20 {
			w.passthrough = true
			if _, err := w.json.WriteTo(w.ResponseWriter); err != nil {
				return 0, err
			}
			return w.ResponseWriter.Write(p)
		}
		return w.json.Write(p)
	default:
		return w.ResponseWriter.Write(p)
	}
}
func (w *gatewayWriter) event(frame []byte) error {
	name, data := eventData(frame)
	if json.Valid(data) {
		o := w.run.Event(w.ctx, data, name, w.Status())
		if o.Drop {
			return nil
		}
		if !bytes.Equal(o.Data, data) {
			frame = replaceData(frame, o.Data)
		}
	}
	_, err := w.ResponseWriter.Write(frame)
	return err
}
func (w *gatewayWriter) Flush() {
	if w.json.Len() == 0 {
		w.ResponseWriter.Flush()
	}
}
func (w *gatewayWriter) finish() {
	if w.ctx.Err() != nil {
		return
	}
	if len(w.frames.buf) > 0 {
		_ = w.event(w.frames.buf)
	}
	if w.json.Len() > 0 {
		b := w.json.Bytes()
		if json.Valid(b) {
			b = w.run.Response(w.ctx, b, w.Status())
		}
		_, _ = w.ResponseWriter.Write(b)
	}
}
