package plugins

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"maps"
	"slices"
	"sync"
	"time"
)

type Method struct {
	Type, Label      string
	Prompts          json.RawMessage
	Keyless, Dynamic bool
}
type ProviderInfo struct {
	MaxConcurrency                  int
	NPM                             string
	StaticAPIs                      map[string]modelAPI
	ID, Name                        string
	Models                          []string
	Methods                         []Method
	SignedIn, Usage, Refresh, OAuth bool
	RefreshLead                     int64
}

// Keep the ordered public keys and private routing data in one snapshot.
// Only the API fields needed by the Chat adapter cross the VM boundary.
type discovery struct {
	Keys []string
	APIs map[string]modelAPI `json:",omitempty"`
}

type modelAPI struct {
	ID  string `json:"id,omitempty"`
	URL string `json:"url,omitempty"`
	NPM string `json:"npm,omitempty"`
}

func (d *discovery) UnmarshalJSON(b []byte) error {
	if len(b) > 0 && b[0] == '[' {
		// Older state files cached just the keys.
		*d = discovery{}
		return json.Unmarshal(b, &d.Keys)
	}
	type plain discovery
	return json.Unmarshal(b, (*plain)(d))
}

type Provider struct {
	slots chan struct{}
	ProviderInfo
	Package      string
	s            *Service
	v            *instance
	credential   json.RawMessage
	renewal      *renewal
	due          int64
	login        uint64
	credentialID string
	apis         map[string]modelAPI
}

// CredentialID identifies a login across refreshes and restarts. The ID is
// scoped to this installation and never depends on a token or API key.
func (p Provider) CredentialID() string { return p.credentialID }

func loginRef(salt []byte, pkg, id string, generation uint64) string {
	mac := hmac.New(sha256.New, salt)
	mac.Write([]byte(encode([]any{"login", pkg, id, generation})))
	return hex.EncodeToString(mac.Sum(nil)[:16])
}

func (p Provider) open(ctx context.Context) (*session, error) {
	s, err := start(ctx, p.v.provider, p.s.client)
	if err != nil {
		return nil, err
	}
	if err = s.call(ctx, object{"op": "init", "provider": p.ID, "credential": p.credential, "options": p.v.Options}, nil); err != nil {
		s.close()
		return nil, err
	}
	return s, nil
}
func (e *entry) invalidateLogin(id string) {
	e.Logins = maps.Clone(e.Logins)
	if e.Logins == nil {
		e.Logins = make(map[string]uint64)
	}
	e.Logins[id]++
	e.Models = maps.Clone(e.Models)
	delete(e.Models, id)
}

func (p Provider) save(ctx context.Context, r *session, models *discovery) error {
	return p.commit(ctx, r, models, false)
}
func (p Provider) commit(ctx context.Context, r *session, models *discovery, newLogin bool) error {
	if newLogin && r.changed == nil {
		return Invalid
	}
	if r.changed == nil && models == nil {
		return nil
	}
	return p.s.change(ctx, p.Package, "credentials", func(_ *state, e *entry) error {
		if p.s.loaded[p.Package] != p.v || e.Logins[p.ID] != p.login || !bytes.Equal(p.credential, e.Credentials[p.ID]) {
			return Conflict
		}
		if newLogin {
			e.invalidateLogin(p.ID)
		}
		if r.changed != nil {
			if len(r.changed) > 1<<20 {
				return Invalid
			}
			e.Credentials = maps.Clone(e.Credentials)
			if e.Credentials == nil {
				e.Credentials = map[string]json.RawMessage{}
			}
			e.Credentials[p.ID] = r.changed
		}
		if models != nil {
			e.Models = maps.Clone(e.Models)
			if e.Models == nil {
				e.Models = map[string]discovery{}
			}
			e.Models[p.ID] = *models
		}
		return nil
	})
}
func (s *Service) Forget(ctx context.Context, name, id string) error {
	return s.change(ctx, name, "forget", func(_ *state, e *entry) error {
		e.Credentials = maps.Clone(e.Credentials)
		delete(e.Credentials, id)
		e.invalidateLogin(id)
		return nil
	})
}

// LoginFields evaluates callbacks in the provider VM, never in the renderer.
// Answers are ephemeral and are not part of Directory or a query key.
func (p Provider) LoginFields(ctx context.Context, method int, inputs map[string]string) (string, error) {
	if method < 0 || method >= len(p.Methods) {
		return "", Invalid
	}
	r, err := p.open(ctx)
	if err != nil {
		return "", err
	}
	defer r.close()
	var fields json.RawMessage
	err = r.call(ctx, object{"op": "fields", "method": method, "inputs": inputs}, &fields)
	return string(fields), err
}

type Authorization struct{ URL, Method, Instructions string }
type Complete func(code string) (Authorization, error)

// Login retains an OAuth callback only inside the login's VM. The caller can
// cancel the context at any point, including while waiting for a code.
func (p Provider) Login(parent context.Context, method int, key string, inputs map[string]string) (Authorization, Complete, error) {
	ctx, cancel := context.WithTimeout(parent, 15*time.Minute)
	r, err := p.open(ctx)
	if err != nil {
		cancel()
		return Authorization{}, nil, err
	}
	release := func() { cancel(); r.close() }
	var a Authorization
	err = r.call(ctx, object{"op": "login", "method": method, "key": key, "inputs": inputs}, &a)
	if err != nil || r.changed != nil {
		if err == nil {
			err = p.commit(ctx, r, nil, true)
		}
		release()
		return a, nil, err
	}
	var once sync.Once
	context.AfterFunc(ctx, func() { once.Do(release) })
	complete := func(code string) (Authorization, error) {
		err := error(Unavailable)
		once.Do(func() {
			err = r.call(ctx, object{"op": "callback", "code": code}, nil)
			if ctx.Err() != nil {
				release()
				return
			}
			if err == nil {
				err = p.commit(ctx, r, nil, true)
			}
			cancel()
			// Sign-in is complete. Leave any local result page to the plugin
			// without making the UI wait for the listener to close.
			go func() {
				defer r.close()
				_, _ = r.send(context.Background(), 4, "")
			}()
		})
		return Authorization{}, err
	}
	return a, complete, nil
}
func (p Provider) Discover(ctx context.Context) ([]string, error) {
	if err := p.renew(ctx, false); err != nil {
		return nil, err
	}
	r, err := p.open(ctx)
	if err != nil {
		return nil, err
	}
	defer r.close()
	var models discovery
	if err = r.call(ctx, object{"op": "models"}, &models); err != nil {
		return nil, err
	}
	if err = p.save(ctx, r, &models); err != nil {
		return nil, err
	}
	return slices.Clone(models.Keys), nil
}

// A renewal belongs to an immutable credential, so only requests for that
// sign-in share a refresh. A later login cannot inherit its result.
type renewal struct {
	gate     chan struct{}
	updated  json.RawMessage
	retry    time.Time
	failures int
}

func (p *Provider) renew(ctx context.Context, force bool) error {
	if !force && (p.due == 0 || time.Now().UnixMilli() < p.due) {
		return nil
	}
	if !p.Refresh || !p.SignedIn {
		return Unavailable
	}
	slot := p.renewal
	select {
	case <-ctx.Done():
		return ctx.Err()
	case slot.gate <- struct{}{}:
	}
	defer func() { <-slot.gate }()
	if slot.updated != nil {
		p.credential = slot.updated
		return nil
	}
	if !force && time.Now().Before(slot.retry) {
		return nil
	}
	sub, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	next, err := p.refresh(sub)
	if err == nil {
		slot.updated = next
		p.credential = next
		return nil
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	slot.retry = time.Now().Add(min(30*time.Second<<min(slot.failures, 6), 30*time.Minute))
	slot.failures++
	if force {
		return err
	}
	// A failed preemptive renewal leaves the old token for the loader.
	return nil
}
func (p Provider) RefreshAuth(ctx context.Context) error { return p.renew(ctx, true) }
func (p Provider) refresh(ctx context.Context) (json.RawMessage, error) {
	r, err := p.open(ctx)
	if err != nil {
		return nil, err
	}
	defer r.close()
	if err = r.call(ctx, object{"op": "refresh"}, nil); err != nil {
		return nil, err
	}
	return r.changed, p.save(ctx, r, nil)
}
func (p Provider) ReadUsage(ctx context.Context) (json.RawMessage, error) {
	if err := p.renew(ctx, false); err != nil {
		return nil, err
	}
	r, err := p.open(ctx)
	if err != nil {
		return nil, err
	}
	defer r.close()
	var usage json.RawMessage
	if err = r.call(ctx, object{"op": "usage"}, &usage); err != nil {
		return nil, err
	}
	return usage, p.save(ctx, r, nil)
}

type upstream struct {
	close func()
	r     *session
	ctx   context.Context
	buf   []byte
}

func (u *upstream) Read(b []byte) (int, error) {
	for len(u.buf) == 0 {
		var chunk struct {
			Done bool
			Data []byte
		}
		if err := u.r.call(u.ctx, object{"op": "next"}, &chunk); err != nil {
			return 0, err
		}
		if chunk.Done {
			return 0, io.EOF
		}
		u.buf = chunk.Data
	}
	n := copy(b, u.buf)
	u.buf = u.buf[n:]
	return n, nil
}
func (u *upstream) Close() error { u.close(); return nil }

type HTTPError int

func (e HTTPError) Error() string   { return "plugin upstream request failed" }
func (e HTTPError) StatusCode() int { return int(e) }

// RequestInfo contains the only inbound client context visible to a provider.
// No request headers or CPA authentication state cross the boundary.
type RequestInfo struct {
	Stream    bool    `json:"-"`
	Caller    *Caller `json:"caller,omitempty"`
	SessionID string  `json:"sessionID,omitempty"`
	// CPA selects the model independently of the translated JSON body.
	ModelKey        string `json:"modelKey,omitempty"`
	ReasoningEffort string `json:"reasoningEffort,omitempty"`
}
type Caller struct {
	Agent string   `json:"agent"`
	Name  string   `json:"name"`
	Via   []string `json:"via"`
}

func (p Provider) Execute(ctx context.Context, body []byte) (io.ReadCloser, error) {
	return p.ExecuteWithInfo(ctx, body, RequestInfo{})
}
func (p Provider) ExecuteWithInfo(ctx context.Context, body []byte, info RequestInfo) (io.ReadCloser, error) {
	// Hold a declared account slot through the last response pull, not
	// just until the upstream has returned headers.
	if p.slots != nil {
		select {
		case p.slots <- struct{}{}:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	u, err := p.execute(ctx, body, info)
	release := func() {
		if p.slots != nil {
			<-p.slots
		}
	}
	if err != nil {
		release()
		return nil, err
	}
	u.close = sync.OnceFunc(func() { defer release(); u.r.close() })
	return u, nil
}
func (p Provider) execute(ctx context.Context, body []byte, info RequestInfo) (*upstream, error) {
	if err := p.renew(ctx, false); err != nil {
		return nil, err
	}
	r, err := p.open(ctx)
	if err != nil {
		return nil, err
	}
	var response struct{ Status int }
	args, err := p.prepare(body, &info)
	if err == nil {
		err = r.call(ctx, args, &response)
	}
	if err == nil {
		err = p.save(ctx, r, nil)
	}
	if err == nil && (response.Status < 200 || response.Status >= 300) {
		if response.Status < 400 || response.Status > 599 {
			response.Status = 502
		}
		err = HTTPError(response.Status)
	}
	if err != nil {
		r.close()
		return nil, err
	}
	return &upstream{r: r, ctx: ctx}, nil
}
