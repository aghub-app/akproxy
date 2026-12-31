package plugins

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"
)

//go:embed host.js
var host string

type object = map[string]any
type session struct {
	*vm
	client  *http.Client
	streams map[int]io.ReadCloser
	changed json.RawMessage
}

func start(ctx context.Context, script string, client *http.Client) (*session, error) {
	v, err := createVM(ctx, providerVM, host+"(async()=>{\n"+script+"\n})")
	if err != nil {
		return nil, err
	}
	if client == nil {
		client = http.DefaultClient
	}
	return &session{vm: v, client: client, streams: map[int]io.ReadCloser{}}, nil
}
func (s *session) close() {
	for _, v := range s.streams {
		v.Close()
	}
	s.vm.close()
}

type task struct {
	Op, URL, Method, Redirect string
	Body                      []byte
	Headers                   map[string]string
	Stream, ID                int
}

func (s *session) handle(ctx context.Context, t task) (object, error) {
	switch t.Op {
	case "fetch":
		req, err := http.NewRequestWithContext(ctx, t.Method, t.URL, bytes.NewReader(t.Body))
		if err != nil {
			return nil, Denied
		}
		for k, v := range t.Headers {
			switch strings.ToLower(k) {
			case "host", "proxy-authorization", "connection", "transfer-encoding", "content-length", "upgrade":
				continue
			}
			req.Header.Set(k, v)
		}
		client := *s.client
		client.CheckRedirect = redirectPolicy(t.Redirect)
		client.Jar = nil
		resp, err := client.Do(req)
		if err != nil {
			if errors.Is(err, Denied) {
				return nil, Denied
			}
			if errors.Is(err, context.DeadlineExceeded) {
				return nil, Timeout
			}
			return nil, Network
		}
		defer func() {
			if resp.Body != nil {
				resp.Body.Close()
			}
		}()
		headers := map[string]string{}
		for k := range resp.Header {
			headers[k] = resp.Header.Get(k)
		}
		reply := object{"stream": t.ID, "status": resp.StatusCode, "headers": headers, "url": t.URL}
		if resp.Request != nil {
			reply["url"] = resp.Request.URL.String()
		}
		if resp.Body == http.NoBody || req.Method == "HEAD" || resp.StatusCode == 204 || resp.StatusCode == 205 || resp.StatusCode == 304 {
			reply["empty"] = true
		} else if resp.ContentLength > 0 && resp.ContentLength <= 32<<10 && !strings.HasPrefix(strings.ToLower(resp.Header.Get("Content-Type")), "text/event-stream") {
			// Small responses, including status-only probes, release their connection
			// even when the plugin never reads the body. Keep unknown/SSE bodies pull-based.
			b, err := io.ReadAll(io.LimitReader(resp.Body, resp.ContentLength+1))
			if err != nil || int64(len(b)) != resp.ContentLength {
				return nil, Network
			}
			reply["data"] = b
		} else {
			s.streams[t.ID] = resp.Body
			resp.Body = nil
		}
		return reply, nil
	case "read", "close":
		reader := s.streams[t.Stream]
		if reader == nil {
			return nil, Failed
		}
		if t.Op == "read" {
			buf := make([]byte, 16<<10)
			n, err := reader.Read(buf)
			if n > 0 {
				return object{"data": buf[:n]}, nil
			}
			if err == nil {
				return object{"data": []byte{}}, nil
			}
			if err != io.EOF {
				reader.Close()
				delete(s.streams, t.Stream)
				return nil, Network
			}
		}
		reader.Close()
		delete(s.streams, t.Stream)
		return object{"done": true}, nil
	}
	return nil, Denied
}
func encode(x any) string { b, _ := json.Marshal(x); return string(b) }
func (s *session) call(ctx context.Context, args object, out any) error {
	in := encode(args)
	if in == "" {
		return Invalid
	}
	for {
		raw, err := s.send(ctx, 1, in)
		if err != nil {
			return err
		}
		if raw == "" {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Millisecond):
			}
			in = ""
			continue
		}
		var r struct {
			Failed         Code
			Task           *task
			Value, Changed json.RawMessage
		}
		if json.Unmarshal([]byte(raw), &r) != nil {
			return Failed
		}
		switch r.Failed {
		case "":
		case Network, Denied, Timeout, BadInput:
			return r.Failed
		default:
			return Failed
		}
		if r.Task != nil {
			if s.client == nil {
				return Failed
			}
			reply, err := s.handle(ctx, *r.Task)
			if err != nil {
				reply = object{"error": code(err)}
			}
			reply["reply"] = r.Task.ID
			in = encode(reply)
			continue
		}
		if len(r.Changed) > 0 && !bytes.Equal(r.Changed, []byte("null")) {
			s.changed = r.Changed
		}
		if out != nil && json.Unmarshal(r.Value, out) != nil {
			return Failed
		}
		return nil
	}
}
