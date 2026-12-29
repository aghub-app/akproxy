package plugins

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

//go:embed host.js
var host string

type object = map[string]any
type session struct {
	*vm
	client  *http.Client
	hosts   []string
	streams map[int]io.ReadCloser
	changed json.RawMessage
}

func start(ctx context.Context, script string, client *http.Client, hosts []string) (*session, error) {
	v, err := openVM(ctx, host+"(async()=>{\n"+script+"\n})")
	if err != nil {
		return nil, err
	}
	return &session{vm: v, client: client, hosts: hosts, streams: map[int]io.ReadCloser{}}, nil
}
func (s *session) close() {
	for _, v := range s.streams {
		v.Close()
	}
	s.vm.close()
}

type task struct {
	Op, URL, Method, Body string
	Headers               map[string]string
	Stream, ID            int
}

func (s *session) handle(ctx context.Context, t task) (object, error) {
	switch t.Op {
	case "fetch":
		u, err := url.Parse(t.URL)
		if err != nil || s.client == nil || u.Scheme != "https" || u.User != nil || u.Port() != "" || !slices.Contains(s.hosts, u.Host) || net.ParseIP(u.Hostname()) != nil || !strings.Contains(u.Hostname(), ".") || strings.HasSuffix(u.Hostname(), ".localhost") || len(s.streams) >= 8 {
			return nil, Denied
		}
		req, err := http.NewRequestWithContext(ctx, t.Method, t.URL, strings.NewReader(t.Body))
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
		client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
		client.Jar = nil
		resp, err := client.Do(req)
		if err != nil {
			return nil, Failed
		}
		s.streams[t.ID] = resp.Body
		headers := map[string]string{}
		for k := range resp.Header {
			headers[k] = resp.Header.Get(k)
		}
		return object{"stream": t.ID, "status": resp.StatusCode, "headers": headers}, nil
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
			if err != io.EOF {
				return nil, Failed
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
			Failed         bool
			Task           *task
			Value, Changed json.RawMessage
		}
		if json.Unmarshal([]byte(raw), &r) != nil || r.Failed {
			return Failed
		}
		if r.Task != nil {
			reply, err := s.handle(ctx, *r.Task)
			if err != nil {
				reply = object{"error": true}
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
