package plugins

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
)

// Listing deliberately omits package files, credentials, raw options examples
// from the registry and all of the host's private routing information.
type Listing struct {
	Package       string        `json:"package"`
	Name          string        `json:"name"`
	Kind          string        `json:"kind"`
	Version       string        `json:"version"`
	Description   string        `json:"description"`
	Icon          string        `json:"icon"`
	DescriptionEN string        `json:"descriptionEN"`
	Installed     bool          `json:"installed"`
	Local         bool          `json:"local"`
	Enabled       bool          `json:"enabled"`
	Loaded        bool          `json:"loaded"`
	Auto          bool          `json:"auto"`
	Error         string        `json:"error"`
	Options       string        `json:"options"`
	Example       string        `json:"example"`
	Services      []ServiceInfo `json:"services"`
}

type ServiceInfo struct {
	ID      string        `json:"id"`
	Name    string        `json:"name"`
	Active  bool          `json:"active"`
	Account string        `json:"account"`
	Models  []string      `json:"models"`
	Usage   bool          `json:"usage"`
	Methods []LoginMethod `json:"methods"`
}

type LoginMethod struct {
	Type    string `json:"type"`
	Label   string `json:"label"`
	Prompts string `json:"prompts"`
	Dynamic bool   `json:"dynamic"`
	Keyless bool   `json:"keyless"`
}

func listing(m Metadata) Listing {
	return Listing{Package: m.Package, Name: first(m.Name, m.Package), Kind: m.Kind, Version: m.Version, Icon: m.Icon, Description: m.Text("zh-CN"), DescriptionEN: m.Text("en")}
}

// Directory is a read of one login generation. A disabled or removed package
// still owns its saved accounts, but none of its providers may be invoked.
func (s *Service) Directory() []Listing {
	s.catalogMu.Lock()
	catalog := maps.Clone(s.catalog)
	s.catalogMu.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	snap := s.Snapshot()
	byPackage := make(map[string]Status, len(snap.installed))
	for _, st := range snap.installed {
		byPackage[st.Package] = st
	}
	var result []Listing
	for _, e := range s.disk.Entries {
		name := e.Meta.Package
		x := listing(e.Meta)
		if m, ok := catalog[name]; ok {
			x.Icon = first(m.Icon, x.Icon)
		}
		x.Local = e.Source != "npm"
		if !e.Removed {
			st := byPackage[name]
			x.Installed, x.Enabled, x.Loaded, x.Auto, x.Error = true, st.Enabled, st.Loaded, st.Auto && !st.Pinned, string(st.Error)
			x.Options, x.Example = string(e.Options), string(e.Meta.Example)
			for _, p := range st.ProvidersInfo {
				a, ok := snap.providers[p.ID]
				item := ServiceInfo{ID: p.ID, Name: p.Name, Active: ok && a.Package == name, Models: slices.Clone(p.Models), Usage: p.Usage}
				for _, m := range p.Methods {
					item.Methods = append(item.Methods, LoginMethod{Type: m.Type, Label: m.Label, Prompts: string(m.Prompts), Keyless: m.Keyless, Dynamic: m.Dynamic})
				}
				x.Services = append(x.Services, item)
			}
		}
		for _, id := range slices.Sorted(maps.Keys(e.Credentials)) {
			var c struct {
				Key   string
				Email string
			}
			if len(e.Credentials[id]) == 0 {
				continue
			}
			_ = json.Unmarshal(e.Credentials[id], &c)
			label := first(clean(c.Email, 180), x.Name)
			if c.Key != "" {
				label = "••••••••"
				if len(c.Key) > 8 {
					label += c.Key[len(c.Key)-4:]
				}
			}
			i := slices.IndexFunc(x.Services, func(p ServiceInfo) bool { return p.ID == id })
			if i < 0 {
				x.Services = append(x.Services, ServiceInfo{ID: id, Name: id})
				i = len(x.Services) - 1
			}
			x.Services[i].Account = label
		}
		if x.Installed || len(x.Services) > 0 {
			result = append(result, x)
			delete(catalog, name)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(catalog)) {
		result = append(result, listing(catalog[name]))
	}
	return result
}

func (s *Snapshot) HasLogin() bool {
	for _, p := range s.providers {
		if p.SignedIn {
			return true
		}
	}
	return false
}

type Approval struct {
	Package   string `json:"package"`
	Version   string `json:"version"`
	Integrity string `json:"integrity"`
	Kind      string `json:"kind"`
}

func (s *Service) listed(name string) bool {
	s.catalogMu.Lock()
	defer s.catalogMu.Unlock()
	_, ok := s.catalog[name]
	return ok
}

// Review never executes a package. Keep one authenticated snapshot so that
// confirmation can succeed even if the registry goes offline.
func (s *Service) Review(ctx context.Context, name string) (Approval, error) {
	if !s.listed(name) {
		return Approval{}, Denied
	}
	r, err := s.Detail(ctx, name, "")
	if err != nil {
		return Approval{}, reviewError(err)
	}
	f, err := s.verifiedFiles(ctx, r)
	if err != nil {
		return Approval{}, reviewError(err)
	}
	a := Approval{Package: name, Version: r.Version, Integrity: r.Integrity, Kind: r.Kind}
	s.catalogMu.Lock()
	s.preview, s.previewFiles = a, f
	s.catalogMu.Unlock()
	return a, nil
}

func reviewError(err error) error {
	switch err {
	case Unavailable:
		return DownloadFailed
	case Invalid, Denied:
		return VerificationFailed
	default:
		return err
	}
}

func (s *Service) Approve(ctx context.Context, a Approval) error {
	if !s.listed(a.Package) || a.Version == "" || a.Integrity == "" {
		return Denied
	}
	s.catalogMu.Lock()
	var f files
	if a == s.preview {
		f = s.previewFiles
	}
	s.catalogMu.Unlock()
	if f == nil {
		r, err := s.Detail(ctx, a.Package, a.Version)
		if err != nil {
			return reviewError(err)
		}
		if r.Integrity != a.Integrity || r.Kind != a.Kind {
			return Denied
		}
		f, err = s.verifiedFiles(ctx, r)
		if err != nil {
			return reviewError(err)
		}
	}
	return s.install(ctx, f, "npm", Grant{Trusted: true}, false, nil, true)
}

// Save desktop preferences together so that failed compilation cannot partially
// persist automatic updates or plugin options.
func (s *Service) SaveSettings(ctx context.Context, name, options string, auto bool) error {
	var obj map[string]any
	if options != "" && (len(options) > 1<<20 || json.Unmarshal([]byte(options), &obj) != nil || obj == nil) {
		return Invalid
	}
	return s.change(ctx, name, "configure", func(_ *state, e *entry) error {
		if e.Source != "npm" && auto {
			return Invalid
		}
		if options != string(e.Options) {
			e.Models = nil
		}
		if options == "" {
			e.Options = nil
		} else {
			e.Options = json.RawMessage(options)
		}

		if auto {
			e.Pinned = false
		}
		e.Auto = auto
		return nil
	})
}
