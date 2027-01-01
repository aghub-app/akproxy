package desktop

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"akproxy/internal/plugins"
	"github.com/MoeForge/moego/ojson"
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

func upstreamFormat(protocol plugins.Protocol) tr.Format {
	switch protocol {
	case plugins.Messages:
		return tr.FormatClaude
	case plugins.Responses:
		return tr.FormatOpenAIResponse
	case plugins.Gemini:
		return tr.FormatGemini
	default:
		return tr.FormatOpenAI
	}
}
func (e *pluginExecutor) send(ctx context.Context, req executor.Request, opts executor.Options, stream bool) ([]byte, io.ReadCloser, tr.Format, error) {
	snap := e.backend.Snapshot()
	var info plugins.RequestInfo
	if p := pluginContext(ctx); p != nil {
		snap = p.snap
		info = p.info
	}
	p, ok := snap.Provider(e.provider)
	// CPA can still be reconciling an older route when login publishes.
	// Never execute against a different login, even for identical models.
	if !ok || !p.SignedIn || pluginRouteID(p) != e.id {
		return nil, nil, "", plugins.Unavailable
	}
	key, ok := providerModel(p.Models, req.Model)
	if !ok {
		return nil, nil, "", plugins.Unavailable
	}
	info.ModelKey = key
	if key != req.Model {
		// CPA resolves levels and numeric budgets before dispatch. A literal
		// registered key must never acquire effort from its spelling.
		info.ReasoningEffort, _ = opts.Metadata[executor.ReasoningEffortMetadataKey].(string)
		if info.ReasoningEffort == "" {
			return nil, nil, "", plugins.Unavailable
		}
	}
	info.Stream = stream
	format := upstreamFormat(p.Protocol(key))
	// CPA registers conversions *to* Responses under Codex. Native
	// Responses requests pass through without the Codex-specific defaults.
	if format == tr.FormatOpenAIResponse && opts.SourceFormat != format {
		format = tr.FormatCodex
	}
	b := tr.TranslateRequest(opts.SourceFormat, format, key, req.Payload, stream)
	if format == tr.FormatCodex {
		var err error
		if b, err = ojson.SetBytes(b, "stream", stream); err != nil {
			return nil, nil, "", plugins.Invalid
		}
	}
	body, err := p.ExecuteWithInfo(ctx, b, info)
	return b, body, format, err
}

// Match the provider snapshot once. CPA v8.1.31's suffix parser is internal,
// and effort metadata alone can also come from the request body.
func providerModel(models []string, model string) (string, bool) {
	if slices.Contains(models, model) {
		return model, true
	}
	i := strings.LastIndexByte(model, '(')
	if i <= 0 || !strings.HasSuffix(model, ")") || !slices.Contains(models, model[:i]) {
		return "", false
	}
	suffix := model[i+1 : len(model)-1]
	switch strings.ToLower(suffix) {
	case "minimal", "low", "medium", "high", "xhigh", "max", "none", "auto", "-1":
	default:
		if budget, err := strconv.Atoi(suffix); err != nil || budget < 0 {
			return "", false
		}
	}
	return model[:i], true
}

// A translator can echo either the API ID or the resolved key. Restore the
// client's full parenthesized name without adding model fields to deltas.
func pluginResponseModel(data []byte, name string) []byte {
	if !strings.HasSuffix(name, ")") {
		return data
	}
	if m := ojson.GetBytesNoCopy(data, "model"); m.Type == ojson.String && m.String() != name {
		if out, err := ojson.SetBytes(data, "model", name); err == nil {
			return out
		}
	}
	return data
}

func (e *pluginExecutor) Execute(ctx context.Context, _ *auth.Auth, req executor.Request, opts executor.Options) (executor.Response, error) {
	b, body, format, err := e.send(ctx, req, opts, false)
	if err != nil {
		return executor.Response{}, err
	}
	defer body.Close()
	data, err := io.ReadAll(io.LimitReader(body, (32<<20)+1))
	if err != nil || len(data) > 32<<20 || !json.Valid(data) {
		return executor.Response{}, plugins.HTTPError(502)
	}
	var state any
	if format == tr.FormatCodex {
		// CPA's Codex translator consumes a terminal stream event.
		event := "response.completed"
		switch ojson.GetBytesNoCopy(data, "status").String() {
		case "failed":
			event = "response.failed"
		case "incomplete":
			event = "response.incomplete"
		}
		data = append(append([]byte(`{"type":"`+event+`","response":`), data...), '}')
	}
	out := tr.TranslateNonStream(ctx, format, opts.SourceFormat, req.Model, opts.OriginalRequest, b, data, &state)
	return executor.Response{Payload: pluginResponseModel(out, req.Model)}, nil
}
func (e *pluginExecutor) ExecuteStream(ctx context.Context, _ *auth.Auth, req executor.Request, opts executor.Options) (*executor.StreamResult, error) {
	b, body, format, err := e.send(ctx, req, opts, true)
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
			if !end {
				if !json.Valid(data) {
					return plugins.HTTPError(502)
				}
				data = pluginResponseModel(data, req.Model)
			}
			if opts.SourceFormat == format {
				if !end {
					payload := data
					if format == tr.FormatClaude || format == tr.FormatOpenAIResponse {
						payload = bytes.Clone(frame)
					}
					if err := push(executor.StreamChunk{Payload: payload}); err != nil {
						return err
					}
				}
			} else {
				input := append([]byte("data: "), data...)
				if format == tr.FormatGemini {
					input = data
				}
				for _, chunk := range tr.TranslateStream(ctx, format, opts.SourceFormat, req.Model, opts.OriginalRequest, b, input, &state) {
					if len(chunk) > 0 {
						if err := push(executor.StreamChunk{Payload: chunk}); err != nil {
							return err
						}
					}
				}
			}
			if !end && format != tr.FormatOpenAI && format != tr.FormatGemini {
				switch ojson.GetBytesNoCopy(data, "type").String() {
				case "message_stop", "response.completed", "response.incomplete", "response.failed", "error":
					end = true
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
				if readErr == io.EOF {
					if len(f.buf) > 0 {
						if last := forward(f.buf); last != nil {
							if !errors.Is(last, io.EOF) {
								_ = push(executor.StreamChunk{Err: last})
							}
							return
						}
					}
					if format == tr.FormatGemini {
						if err := forward([]byte("data: [DONE]\n\n")); err != nil && !errors.Is(err, io.EOF) {
							_ = push(executor.StreamChunk{Err: err})
						}
						return
					}
				}
				_ = push(executor.StreamChunk{Err: plugins.HTTPError(502)})
				return
			}
		}
	}()
	return &executor.StreamResult{Chunks: out}, nil
}
