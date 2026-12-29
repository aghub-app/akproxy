package desktop

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"

	"akproxy/internal/plugins"
	auth "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/executor"
	tr "github.com/router-for-me/CLIProxyAPI/v8/sdk/translator"
)

type pluginExecutor struct {
	id, provider string
	backend      *plugins.Service
}

func (e *pluginExecutor) Identifier() string { return e.id }
func (e *pluginExecutor) Refresh(ctx context.Context, a *auth.Auth) (*auth.Auth, error) {
	p, ok := e.backend.Snapshot().Provider(e.provider)
	if !ok || a == nil || pluginRouteID(p) != e.id || a.ID != e.id {
		return nil, plugins.Unavailable
	}
	if p.Refresh {
		return a, p.RefreshAuth(ctx)
	}
	return a, nil
}
func (e *pluginExecutor) CountTokens(context.Context, *auth.Auth, executor.Request, executor.Options) (executor.Response, error) {
	return executor.Response{}, plugins.HTTPError(501)
}
func (e *pluginExecutor) HttpRequest(context.Context, *auth.Auth, *http.Request) (*http.Response, error) {
	return nil, plugins.Denied
}

func (e *pluginExecutor) send(ctx context.Context, req executor.Request, opts executor.Options, stream bool) ([]byte, io.ReadCloser, error) {
	snap := e.backend.Snapshot()
	var info plugins.RequestInfo
	if p := pluginContext(ctx); p != nil {
		snap = p.snap
		info = p.info
	}
	p, ok := snap.Provider(e.provider)
	// CPA can still be reconciling an older route when login publishes.
	// Never execute against a different login, even for identical models.
	if !ok || !p.SignedIn || pluginRouteID(p) != e.id || !providerModel(p.Models, req.Model) {
		return nil, nil, plugins.Unavailable
	}
	b := tr.TranslateRequest(opts.SourceFormat, tr.FormatOpenAI, req.Model, req.Payload, stream)
	body, err := p.ExecuteWithInfo(ctx, b, info)
	return b, body, err
}
func providerModel(models []string, model string) bool {
	if slices.Contains(models, model) {
		return true
	}
	// CPA preserves a requested reasoning suffix on the routed model.
	i := strings.LastIndexByte(model, '(')
	return i > 0 && strings.HasSuffix(model, ")") && slices.Contains(models, model[:i])
}

func (e *pluginExecutor) Execute(ctx context.Context, _ *auth.Auth, req executor.Request, opts executor.Options) (executor.Response, error) {
	b, body, err := e.send(ctx, req, opts, false)
	if err != nil {
		return executor.Response{}, err
	}
	defer body.Close()
	data, err := io.ReadAll(io.LimitReader(body, (32<<20)+1))
	if err != nil || len(data) > 32<<20 || !json.Valid(data) {
		return executor.Response{}, plugins.HTTPError(502)
	}
	var state any
	out := tr.TranslateNonStream(ctx, tr.FormatOpenAI, opts.SourceFormat, req.Model, opts.OriginalRequest, b, data, &state)
	return executor.Response{Payload: out}, nil
}
func (e *pluginExecutor) ExecuteStream(ctx context.Context, _ *auth.Auth, req executor.Request, opts executor.Options) (*executor.StreamResult, error) {
	b, body, err := e.send(ctx, req, opts, true)
	if err != nil {
		return nil, err
	}
	out := make(chan executor.StreamChunk)
	go func() {
		defer close(out)
		defer body.Close()
		push := func(c executor.StreamChunk) error {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case out <- c:
				return nil
			}
		}
		var state any
		forward := func(frame []byte) error {
			_, data := eventData(frame)
			if len(data) == 0 {
				return nil
			}
			end := bytes.Equal(data, []byte("[DONE]"))
			if !end && !json.Valid(data) {
				return plugins.HTTPError(502)
			}
			if opts.SourceFormat == tr.FormatOpenAI {
				if !end {
					return push(executor.StreamChunk{Payload: data})
				}
			} else {
				for _, chunk := range tr.TranslateStream(ctx, tr.FormatOpenAI, opts.SourceFormat, req.Model, opts.OriginalRequest, b, append([]byte("data: "), data...), &state) {
					if len(chunk) > 0 {
						if err := push(executor.StreamChunk{Payload: chunk}); err != nil {
							return err
						}
					}
				}
			}
			if end {
				return io.EOF
			}
			return nil
		}
		var f frames
		buf := make([]byte, 16<<10)
		for {
			n, readErr := body.Read(buf)
			if err := f.feed(buf[:n], forward); err != nil {
				if !errors.Is(err, io.EOF) {
					_ = push(executor.StreamChunk{Err: err})
				}
				return
			}
			if readErr != nil {
				if readErr == io.EOF && len(f.buf) > 0 && forward(f.buf) == io.EOF {
					return
				}
				_ = push(executor.StreamChunk{Err: plugins.HTTPError(502)})
				return
			}
		}
	}()
	return &executor.StreamResult{Chunks: out}, nil
}
