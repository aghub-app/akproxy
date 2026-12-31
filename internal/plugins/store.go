package plugins

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"maps"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"time"
)

// Status has no credentials. Options are returned only to the trusted Go caller.
type Status struct {
	Metadata
	Enabled, Loaded, Auto, Pinned, Local bool
	Error                                Code
	Options                              json.RawMessage
	Hooks                                []string
	ProvidersInfo                        []ProviderInfo
}
type Event struct {
	Package, Action string
	Error           Code
}
type entry struct {
	Meta                       Metadata
	Source                     string
	Files                      files
	Options                    json.RawMessage
	Off, Removed, Auto, Pinned bool
	Credentials                map[string]json.RawMessage
	Models                     map[string]discovery
	RemovedDigest              []byte            `json:",omitempty"`
	Logins                     map[string]uint64 `json:",omitempty"`
}
type state struct {
	Version int
	Salt    []byte
	Entries []entry
	Prefer  map[string]string
}
type instance struct {
	entry
	provider string
	gateway  *gatewayProgram
	hooks    []string
	info     []ProviderInfo
	err      Code
}
type Snapshot struct {
	salt      []byte
	gateways  []*instance
	providers map[string]Provider
	installed []Status
	owner     *Service
}
type Service struct {
	dir              string
	client           *http.Client
	emit             func(Event)
	mu               sync.Mutex
	disk             state
	loaded           map[string]*instance
	current          atomic.Pointer[Snapshot]
	dist             distCache
	catalogMu        sync.Mutex
	catalog, details map[string]Metadata
	preview          Approval
	previewFiles     files
}

func New(ctx context.Context, dir string, client *http.Client, emit func(Event)) (*Service, error) {
	if emit == nil {
		emit = func(Event) {}
	}
	s := &Service{dir: dir, client: client, emit: emit, loaded: map[string]*instance{}, catalog: map[string]Metadata{}, details: map[string]Metadata{}}
	b, err := os.ReadFile(filepath.Join(dir, "state.json"))
	if os.IsNotExist(err) {
		s.disk = state{Version: 1, Salt: make([]byte, 32), Prefer: map[string]string{}}
		rand.Read(s.disk.Salt)
	} else if err != nil || json.Unmarshal(b, &s.disk) != nil || s.disk.Version != 1 || len(s.disk.Salt) != 32 || s.disk.Prefer == nil {
		return nil, Storage
	}
	if b, err := os.ReadFile(filepath.Join(dir, "catalog.json")); err == nil {
		var catalog map[string]Metadata
		if json.Unmarshal(b, &catalog) == nil && catalog != nil {
			s.catalog = catalog
		}
	}
	if b, err := os.ReadFile(filepath.Join(dir, "details.json")); err == nil {
		var m map[string]Metadata
		if json.Unmarshal(b, &m) == nil && m != nil {
			s.details = m
		}
	}
	for _, e := range s.disk.Entries {
		if e.Removed || e.Off {
			continue
		}
		v, err := s.compile(ctx, e)
		if err != nil {
			v = &instance{entry: e, err: code(err)}
		}
		s.loaded[e.Meta.Package] = v
	}
	s.publish()
	return s, nil
}
func (s *Service) write(name string, v any) error {
	if os.MkdirAll(s.dir, 0700) != nil {
		return Storage
	}
	f, err := os.CreateTemp(s.dir, ".stage-")
	if err != nil {
		return Storage
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(v)
	if err == nil {
		err = f.Sync()
	}
	if f.Close() != nil || err != nil || os.Rename(f.Name(), filepath.Join(s.dir, name)) != nil {
		return Storage
	}
	return nil
}
func (s *Service) compile(parent context.Context, e entry) (*instance, error) {
	ctx, cancel := context.WithTimeout(parent, 15*time.Second)
	defer cancel()
	p, err := e.Files.manifest()
	if err != nil || p.Name != e.Meta.Package || p.Version != e.Meta.Version {
		return nil, Invalid
	}
	v := &instance{entry: e}
	if gw := first(p.Magpie.Middleware, p.Magpie.Gateway); gw != "" {
		src, err := e.Files.bundleGateway(gw)
		if err != nil {
			return nil, err
		}
		v.gateway = &gatewayProgram{source: gatewayHost + "(async register=>{\n" + src + "\n})"}
		probe, err := v.gateway.acquire(ctx, e.Options, nil, &v.hooks)
		if err != nil {
			return nil, err
		}
		v.gateway.release(probe)
		if !p.hasCompanion() {
			return v, nil
		}
	}
	root, err := e.Files.materialize(s.dir)
	if err != nil {
		return nil, err
	}
	probe := func(src string, out any) error {
		r, err := start(ctx, src, s.client)
		if err != nil {
			return err
		}
		defer r.close()
		return r.call(ctx, object{"op": "init", "companion": v.gateway != nil, "options": e.Options}, out)
	}
	last := error(Invalid)
	for _, file := range p.entries() {
		src, err := e.Files.module(root, file)
		if err != nil {
			continue
		}
		var info []ProviderInfo
		if err = probe(src, &info); err != nil {
			last = err
			continue
		}
		if len(info) == 0 {
			if v.gateway != nil {
				return v, nil
			}
			continue
		}
		var limit float64
		_ = json.Unmarshal(p.Magpie.MaxConcurrency, &limit)
		for i, a := range info {
			if a.MaxConcurrency == 0 && limit > 0 && limit == math.Trunc(limit) {
				info[i].MaxConcurrency = int(min(limit, 1000))
			}
			if !token.MatchString(a.ID) {
				return nil, Invalid
			}
		}
		v.provider = src
		v.info = info
		return v, nil
	}
	return nil, last
}
func clone[T any](x T) T { var y T; b, _ := json.Marshal(x); _ = json.Unmarshal(b, &y); return y }
func (s *Service) publish() {
	snap := &Snapshot{owner: s, salt: s.disk.Salt, providers: map[string]Provider{}}
	for _, e := range s.disk.Entries {
		if e.Removed {
			continue
		}
		name := e.Meta.Package
		st := Status{Metadata: e.Meta, Enabled: !e.Off, Options: e.Options, Local: e.Source != "npm", Auto: e.Auto, Pinned: e.Pinned}
		v := s.loaded[name]
		if v != nil && !e.Off {
			st.Error = v.err
			st.Loaded = v.err == ""
			st.Hooks = v.hooks
			if v.gateway != nil {
				snap.gateways = append(snap.gateways, v)
			}
			if len(v.info) > 0 {
				st.Providers = nil
			}
			for _, a := range v.info {
				id := a.ID
				st.Providers = append(st.Providers, id)
				a.SignedIn = len(e.Credentials[id]) != 0
				var cred struct {
					Type    string
					Expires int64
				}
				if a.SignedIn {
					_ = json.Unmarshal(e.Credentials[id], &cred)
					a.OAuth = cred.Type == "oauth"
				}
				discovered, ok := e.Models[id]
				if ok {
					a.Models = discovered.Keys
				}
				st.ProvidersInfo = append(st.ProvidersInfo, a)
				old, held := snap.providers[id]
				pref := s.disk.Prefer[id]
				if held && pref != name && (pref == old.Package || old.v.Meta.Community && !e.Meta.Community && !st.Local) {
					continue
				}
				p := Provider{ProviderInfo: a, Package: name, v: v, s: s, credential: e.Credentials[id], login: e.Logins[id]}
				p.apis = discovered.APIs
				if a.SignedIn {
					p.credentialID = loginRef(snap.salt, name, id, p.login)
				}
				if p.OAuth && p.Refresh && cred.Expires > 0 {
					p.due = max(1, cred.Expires-a.RefreshLead)
				}
				if old := s.current.Load(); old != nil {
					prev := old.providers[id]
					if prev.Package == p.Package && prev.login == p.login && prev.MaxConcurrency == p.MaxConcurrency {
						p.slots = prev.slots
					}
					if prev.v == v && prev.login == p.login && bytes.Equal(prev.credential, p.credential) {
						p.renewal = prev.renewal
					}
				}
				if p.slots == nil && p.MaxConcurrency > 0 {
					p.slots = make(chan struct{}, p.MaxConcurrency)
				}
				if p.renewal == nil {
					p.renewal = &renewal{gate: make(chan struct{}, 1)}
				}
				snap.providers[id] = p
			}
		}
		snap.installed = append(snap.installed, st)
	}
	s.current.Store(snap)
}
func (s *Service) Snapshot() *Snapshot { return s.current.Load() }
func (s *Service) List() []Status      { return clone(s.Snapshot().installed) }
func (s *Service) Installed(name string) (Status, bool) {
	for _, v := range s.List() {
		if v.Package == name {
			return v, true
		}
	}
	return Status{}, false
}
func (s *Snapshot) Providers() []Provider {
	out := make([]Provider, 0, len(s.providers))
	for _, p := range s.providers {
		p.ProviderInfo = clone(p.ProviderInfo)
		out = append(out, p)
	}
	return out
}
func (s *Snapshot) Provider(id string) (Provider, bool) {
	p, ok := s.providers[id]
	p.ProviderInfo = clone(p.ProviderInfo)
	return p, ok
}
func (s *Snapshot) Active() bool { return len(s.providers) > 0 || len(s.gateways) > 0 }
func (s *Service) change(ctx context.Context, name, action string, edit func(*state, *entry) error) (err error) {
	s.mu.Lock()
	defer func() { s.mu.Unlock(); s.emit(Event{name, action, code(err)}) }()
	d := s.disk
	d.Entries = slices.Clone(d.Entries)
	d.Prefer = clone(d.Prefer)
	i := slices.IndexFunc(d.Entries, func(e entry) bool { return e.Meta.Package == name })
	if i < 0 {
		if action != "install" {
			return Unavailable
		}
		i = len(d.Entries)
		d.Entries = append(d.Entries, entry{})
	}
	e := &d.Entries[i]
	if e.Removed && action != "install" && action != "forget" {
		return Unavailable
	}
	if err = edit(&d, e); err != nil {
		return err
	}
	v := s.loaded[name]
	if action != "order" {
		if e.Off || e.Removed {
			v = nil
		} else if action == "install" || action == "enable" || action == "configure" || action == "update" {
			v, err = s.compile(ctx, *e)
			if err != nil {
				return err
			}
		}
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	if err = s.write("state.json", d); err != nil {
		return err
	}
	s.disk = d
	s.loaded[name] = v
	s.publish()
	return nil
}

type Grant struct{ Trusted bool }

// InspectLocal reads only the package snapshot and never opens the VM.
func (s *Service) InspectLocal(dir string) (Metadata, error) {
	f, err := local(dir)
	if err != nil {
		return Metadata{}, err
	}
	p, err := f.manifest()
	if err != nil {
		return Metadata{}, err
	}
	s.catalogMu.Lock()
	defer s.catalogMu.Unlock()
	return clone(p.meta(s.catalog[p.Name])), nil
}
func (s *Service) InstallLocal(ctx context.Context, dir string, g Grant) error {
	if !g.Trusted {
		return Denied
	}
	src, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return Invalid
	}
	src, err = filepath.Abs(src)
	if err != nil {
		return Invalid
	}
	f, err := local(src)
	if err != nil {
		return err
	}
	return s.install(ctx, f, src, g, false, nil, false)
}
func (s *Service) install(ctx context.Context, f files, src string, g Grant, pin bool, previous *entry, fresh bool) error {
	p, err := f.manifest()
	if err != nil {
		return err
	}
	s.catalogMu.Lock()
	listing := s.catalog[p.Name]
	s.catalogMu.Unlock()
	meta := p.meta(listing)
	action := "install"
	if previous != nil {
		action = "update"
	}
	return s.change(ctx, p.Name, action, func(d *state, e *entry) error {
		if fresh {
			if e.Source != "" && !e.Removed {
				return Conflict
			}
			e.Off, e.Auto = false, false
		}
		sameCode := maps.Equal(e.Files, f)
		if e.Removed && len(e.Models) > 0 {
			sameCode = bytes.Equal(e.RemovedDigest, packageDigest(f))
		}
		if e.Off && !e.Removed && !sameCode {
			return Conflict
		}
		if previous != nil && (e.Off || e.Pinned || !e.Auto || e.Meta.Version != previous.Meta.Version) {
			return Conflict
		}
		if e.Source != "" && e.Source != src {
			return Conflict
		}
		if !sameCode {
			e.Models = nil
		}
		e.RemovedDigest = nil
		e.Meta = meta
		e.Files = f
		e.Source = src
		e.Removed = false
		e.Pinned = pin
		return nil
	})
}
func (s *Service) Enable(ctx context.Context, name string, on bool) error {
	return s.change(ctx, name, "enable", func(_ *state, e *entry) error { e.Off = !on; return nil })
}
func (s *Service) Configure(ctx context.Context, name string, options map[string]any) error {
	b, err := json.Marshal(options)
	if err != nil || len(b) > 1<<20 {
		return Invalid
	}
	return s.change(ctx, name, "configure", func(_ *state, e *entry) error {
		if !bytes.Equal(e.Options, b) {
			e.Models = nil
			e.Options = b
		}
		return nil
	})
}

// Only retain the digest of removed code. It lets an identical reinstall
// recover its discovery cache without trusting a reused version label.
func packageDigest(f files) []byte {
	sum := sha256.Sum256([]byte(encode(f)))
	return sum[:]
}
func (s *Service) Remove(ctx context.Context, name string) error {
	return s.change(ctx, name, "remove", func(_ *state, e *entry) error {
		if len(e.Models) > 0 {
			e.RemovedDigest = packageDigest(e.Files)
		}
		e.Removed = true
		e.Files = nil
		return nil
	})
}
func (s *Service) Move(ctx context.Context, name string, to int) error {
	return s.change(ctx, name, "order", func(d *state, e *entry) error {
		var positions []int
		var active []entry
		for i, x := range d.Entries {
			if !x.Removed {
				positions = append(positions, i)
				if x.Meta.Package != name {
					active = append(active, x)
				}
			}
		}
		if to < 0 || to > len(active) {
			return Invalid
		}
		active = slices.Insert(active, to, *e)
		for i, x := range positions {
			d.Entries[x] = active[i]
		}
		return nil
	})
}
func (s *Service) Prefer(ctx context.Context, name, id string) error {
	return s.change(ctx, name, "prefer", func(d *state, e *entry) error {
		v := s.loaded[name]
		if v == nil || !slices.ContainsFunc(v.info, func(a ProviderInfo) bool { return a.ID == id }) {
			return Invalid
		}
		d.Prefer[id] = name
		return nil
	})
}
func (s *Service) Updates(ctx context.Context, name string, auto, pin bool) error {
	return s.change(ctx, name, "updates", func(_ *state, e *entry) error {
		if e.Source != "npm" {
			return Invalid
		}
		e.Auto = auto
		e.Pinned = pin
		return nil
	})
}

func (s *Snapshot) HasGateways() bool { return len(s.gateways) > 0 }
