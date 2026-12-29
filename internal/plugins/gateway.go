package plugins

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"sync"
	"time"
)

type Reject struct {
	Status  int
	Message string
}
type Outcome struct {
	Data       json.RawMessage
	Reject     *Reject
	Drop, Skip bool
}
type Target struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Model   string `json:"model"`
	Account string `json:"account,omitempty"`
}
type stage struct {
	v   *instance
	r   *session
	out bool
}
type Run struct {
	mu     sync.Mutex
	s      *Snapshot
	info   object
	stages []stage
}

func (s *Snapshot) Begin(info map[string]any) *Run {
	r := &Run{s: s, info: info}
	for _, v := range s.gateways {
		r.stages = append(r.stages, stage{v: v})
	}
	return r
}
func (r *Run) Close() {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, g := range r.stages {
		if g.r != nil {
			g.r.close()
		}
	}
	r.stages = nil
}
func (r *Run) Request(ctx context.Context, body []byte) Outcome {
	return r.apply(ctx, "onRequest", body, "", 0, nil, "")
}
func (r *Run) Event(ctx context.Context, data []byte, name string, status int) Outcome {
	return r.apply(ctx, "onEvent", data, name, status, nil, "")
}
func (r *Run) Response(ctx context.Context, body []byte, status int) []byte {
	return r.apply(ctx, "onResponse", body, "", status, nil, "").Data
}
func (r *Run) Attempt(ctx context.Context, to Target, account string, body []byte) Outcome {
	if o := r.apply(ctx, "onAccount", nil, "", 0, &to, account); o.Skip {
		return o
	}
	return r.apply(ctx, "onProvider", body, "", 0, &to, "")
}
func (r *Run) apply(ctx context.Context, hook string, body []byte, event string, status int, to *Target, account string) Outcome {
	r.mu.Lock()
	defer r.mu.Unlock()
	limit := 15 * time.Second
	switch hook {
	case "onEvent":
		limit = time.Second
	case "onResponse":
		limit = 5 * time.Second
	}
	for i := range r.stages {
		g := &r.stages[i]
		if g.out || !slices.Contains(g.v.hooks, hook) || ctx.Err() != nil {
			continue
		}
		if hook == "onAccount" && account == "" && g.r == nil {
			continue
		}
		sub, cancel := context.WithTimeout(ctx, limit)
		var err error
		if g.r == nil {
			g.r, err = start(sub, g.v.gateway, nil, nil)
			if err == nil {
				err = g.r.call(sub, object{"op": "init", "gateway": true, "options": g.v.Options, "info": r.info}, nil)
			}
			if err != nil {
				g.out = true
			}
		}
		var data any = json.RawMessage(body)
		if hook == "onAccount" && account != "" {
			mac := hmac.New(sha256.New, r.s.salt)
			mac.Write([]byte(g.v.Meta.Package + "\x00" + to.ID + "\x00" + account))
			data = object{"ref": hex.EncodeToString(mac.Sum(nil)[:16]), "provider": to.ID, "model": to.Model, "kind": to.Account, "name": to.Name}
		}
		var result Outcome
		if err == nil {
			err = g.r.call(sub, object{"op": "hook", "hook": hook, "data": data, "provider": to, "event": event, "status": status}, &result)
		}
		if sub.Err() != nil {
			g.out = true
			err = sub.Err()
		}
		cancel()
		if err != nil {
			r.s.owner.emit(Event{g.v.Meta.Package, hook, code(err)})
			continue
		}
		if result.Reject != nil || result.Drop || result.Skip {
			return result
		}
		if result.Data != nil {
			body = result.Data
		}
	}
	return Outcome{Data: body}
}
