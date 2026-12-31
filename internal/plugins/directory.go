package plugins

import (
	"context"
	"encoding/json"
	"maps"
	"net"
	"regexp"
	"slices"
	"strings"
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
	Hosts         []string      `json:"hosts"`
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
			x.Hosts = slices.Clone(e.Hosts)
			x.Options, x.Example = string(e.Options), string(e.Meta.Example)
			for _, p := range st.ProvidersInfo {
				a, ok := snap.providers[p.ID]
				item := ServiceInfo{ID: p.ID, Name: p.Name, Active: ok && a.Package == name, Models: slices.Clone(p.Models), Usage: p.Usage}
				for _, m := range p.Methods {
					item.Methods = append(item.Methods, LoginMethod{Type: m.Type, Label: m.Label, Prompts: string(m.Prompts), Keyless: m.Keyless})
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
	RequiresLocalService bool     `json:"requiresLocalService"`
	Package              string   `json:"package"`
	Version              string   `json:"version"`
	Integrity            string   `json:"integrity"`
	Kind                 string   `json:"kind"`
	Hosts                []string `json:"hosts"`
}

var literalHost = regexp.MustCompile(`https://([A-Za-z0-9.-]+)(?:[/?"'` + "\x60" + `]|$)`)
var dnsHost = regexp.MustCompile(`^(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$`)

func validHost(h string) bool {
	return len(h) <= 253 && dnsHost.MatchString(h) && net.ParseIP(h) == nil && !strings.HasSuffix(h, ".localhost")
}
func (s *Service) listed(name string) bool {
	s.catalogMu.Lock()
	defer s.catalogMu.Unlock()
	_, ok := s.catalog[name]
	return ok
}

// Inspect only authenticated bytes. Literal HTTPS names are suggestions,
// never grants. Dynamic endpoints require an explicit edit on the review form.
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
	if r.Kind != "middleware" {
		hosts := map[string]bool{}
		for path, src := range f {
			if !strings.HasSuffix(path, "js") && !strings.HasSuffix(path, ".ts") {
				continue
			}
			// Local MCP endpoint discovery needs capabilities the host does not grant.
			// This is a compatibility hint only, never an authorization decision.
			if strings.Contains(src, "mcp-endpoint.json") && strings.Contains(src, "node:fs") && strings.Contains(src, "127.0.0.1") {
				a.RequiresLocalService = true
			}
			for _, m := range literalHost.FindAllStringSubmatch(src, 128) {
				h := strings.ToLower(m[1])
				if validHost(h) && !strings.HasSuffix(h, ".invalid") && !strings.HasSuffix(h, ".test") && h != "example.com" {
					hosts[h] = true
				}
			}
		}
		a.Hosts = slices.Sorted(maps.Keys(hosts))
		if len(a.Hosts) > 64 {
			return Approval{}, Invalid
		}
	}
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

func validateHosts(hosts []string) error {
	if len(hosts) > 64 {
		return Invalid
	}
	for _, host := range hosts {
		if !validHost(host) {
			return Invalid
		}
	}
	return nil
}

func (s *Service) Approve(ctx context.Context, a Approval) error {
	if !s.listed(a.Package) || a.Version == "" || a.Integrity == "" {
		return Denied
	}
	if err := validateHosts(a.Hosts); err != nil {
		return err
	}
	r, err := s.Detail(ctx, a.Package, a.Version)
	if err != nil {
		return reviewError(err)
	}
	if r.Integrity != a.Integrity || r.Kind != a.Kind {
		return Denied
	}
	f, err := s.verifiedFiles(ctx, r)
	if err != nil {
		return reviewError(err)
	}
	return s.install(ctx, f, "npm", Grant{Trusted: true, Hosts: a.Hosts}, false, nil, true)
}

// Save desktop preferences together so that failed compilation cannot partially
// persist automatic updates or a change of network permissions.
func (s *Service) SaveSettings(ctx context.Context, name, options string, hosts []string, auto bool) error {
	if err := validateHosts(hosts); err != nil {
		return err
	}
	var obj map[string]any
	if options != "" && (len(options) > 1<<20 || json.Unmarshal([]byte(options), &obj) != nil || obj == nil) {
		return Invalid
	}
	return s.change(ctx, name, "configure", func(_ *state, e *entry) error {
		if e.Source != "npm" && auto {
			return Invalid
		}
		if !slices.Equal(hosts, e.Hosts) || options != string(e.Options) {
			e.Models = nil
		}
		if options == "" {
			e.Options = nil
		} else {
			e.Options = json.RawMessage(options)
		}
		e.Hosts = slices.Clone(hosts)
		if auto {
			e.Pinned = false
		}
		e.Auto = auto
		return nil
	})
}
