package plugins

import (
	"context"
	"crypto/sha512"
	"encoding/base64"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"golang.org/x/mod/semver"
)

const communityURL = "https://raw.githubusercontent.com/magpie-community/plugins/main/registry.json"

func (s *Service) get(ctx context.Context, addr string) ([]byte, error) {
	if s.client == nil {
		return nil, Unavailable
	}
	req, err := http.NewRequestWithContext(ctx, "GET", addr, nil)
	if err != nil || req.URL.User != nil || req.URL.Scheme != "https" {
		return nil, Denied
	}
	file := strings.TrimPrefix(addr, distBase+"tgz/")
	archive := file != addr && strings.HasPrefix(file, "magpie-community-") && strings.HasSuffix(file, ".tgz") && !strings.ContainsAny(file, "/\\%?#")
	if req.URL.Host != "registry.npmjs.org" && addr != communityURL && addr != distIndexURL && !archive {
		return nil, Denied
	}
	client := *s.client
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := client.Do(req)
	if err != nil {
		return nil, Unavailable
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound && req.URL.Host == "registry.npmjs.org" {
		return nil, NotPublished
	}
	if resp.StatusCode != 200 {
		return nil, Unavailable
	}
	limit := maxPackage
	if addr == distIndexURL {
		limit = 32 << 20
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, int64(limit)+1))
	if err != nil || len(b) > limit {
		return nil, Invalid
	}
	return b, nil
}
func (s *Service) RefreshCatalog(ctx context.Context) error {
	b, err := s.get(ctx, communityURL)
	if err != nil {
		return err
	}
	var list struct {
		Version int
		Plugins []Metadata
	}
	if json.Unmarshal(b, &list) != nil || list.Version != 1 || len(list.Plugins) == 0 {
		return Invalid
	}
	items := map[string]Metadata{}
	for _, m := range list.Plugins {
		if !packageID.MatchString(m.Package) {
			continue
		}
		switch m.Kind {
		case "", "provider":
			m.Kind = "provider"
		case "gateway", "middleware":
			m.Kind = "middleware"
		default:
			continue
		}
		m.Name = clean(m.Name, 120)
		m.Icon = icon(m.Icon)
		for k, v := range m.Summary {
			if clean(k, 12) == "" || clean(v, 1200) == "" {
				delete(m.Summary, k)
			}
		}
		items[m.Package] = m
	}
	if len(items) == 0 {
		return Invalid
	}
	s.enrich(ctx, items)
	s.catalogMu.Lock()
	defer s.catalogMu.Unlock()
	if err = s.write("catalog.json", items); err != nil {
		return err
	}
	s.catalog = items
	return nil
}
func (s *Service) Search(q string) []Metadata {
	s.catalogMu.Lock()
	defer s.catalogMu.Unlock()
	q = strings.ToLower(strings.TrimSpace(q))
	var out []Metadata
	items := maps.Clone(s.catalog)
	for name, m := range s.details {
		if listing, ok := items[name]; ok {
			m.Name = first(listing.Name, m.Name)
			m.Icon = first(listing.Icon, m.Icon)
			summary := maps.Clone(m.Summary)
			if summary == nil {
				summary = map[string]string{}
			}
			maps.Copy(summary, listing.Summary)
			m.Summary = summary
			if len(listing.Providers) > 0 {
				m.Providers = listing.Providers
			}
			m.Community = listing.Community
		}
		items[name] = m
	}
	for _, m := range items {
		m.Name = first(m.Name, m.Package)
		if strings.Contains(strings.ToLower(strings.Join([]string{m.Name, m.Package, m.Description, m.Author, encode(m.Summary), strings.Join(m.Providers, " ")}, " ")), q) {
			out = append(out, clone(m))
		}
	}
	slices.SortFunc(out, func(a, b Metadata) int { return strings.Compare(a.Package, b.Package) })
	return out
}

type Release struct {
	Metadata
	Integrity string
	tarball   string
}

func (s *Service) npmManifest(ctx context.Context, name, version string) (manifest, error) {
	b, err := s.get(ctx, "https://registry.npmjs.org/"+url.PathEscape(name)+"/"+first(version, "latest"))
	if err != nil {
		return manifest{}, err
	}
	var p manifest
	if json.Unmarshal(b, &p) != nil || p.Name != name || !semver.IsValid("v"+p.Version) || version != "" && version != p.Version {
		return manifest{}, Invalid
	}
	u, err := url.Parse(p.Dist.Tarball)
	if err != nil || u.Scheme != "https" || u.Host != "registry.npmjs.org" || u.User != nil {
		return manifest{}, Denied
	}
	return p, nil
}

func (s *Service) Detail(ctx context.Context, name, version string) (Release, error) {
	if !packageID.MatchString(name) || version != "" && !semver.IsValid("v"+version) {
		return Release{}, Invalid
	}
	s.catalogMu.Lock()
	listing := s.catalog[name]
	cached, hasCache := s.details[name]
	s.catalogMu.Unlock()
	p, err := s.resolveManifest(ctx, listing, name, version)
	if err != nil {
		if hasCache && (version == "" || cached.Version == version) {
			return Release{Metadata: clone(cached)}, err
		}
		return Release{Metadata: clone(listing)}, err
	}
	m := p.meta(listing)
	s.catalogMu.Lock()
	defer s.catalogMu.Unlock()
	if version == "" {
		next := maps.Clone(s.details)
		next[name] = m
		if err = s.write("details.json", next); err != nil {
			return Release{}, err
		}
		s.details = next
	}
	return Release{clone(m), p.Dist.Integrity, p.Dist.Tarball}, nil
}

// InstallNPM binds the caller's approval to one exact registry artifact.
// Neither a catalog listing nor an update check is an installation grant.
func (s *Service) InstallNPM(ctx context.Context, name, version, integrity string, g Grant, pin bool) error {
	if !g.Trusted || version == "" || integrity == "" {
		return Denied
	}
	r, err := s.Detail(ctx, name, version)
	if err != nil {
		return err
	}
	if r.Integrity != integrity {
		return Denied
	}
	return s.download(ctx, r, g, pin, nil)
}
func (s *Service) download(ctx context.Context, r Release, g Grant, pin bool, old *entry) error {
	f, err := s.verifiedFiles(ctx, r)
	if err != nil {
		return err
	}
	return s.install(ctx, f, "npm", g, pin, old, false)
}

func (s *Service) verifiedFiles(ctx context.Context, r Release) (files, error) {
	b, err := s.get(ctx, r.tarball)
	// A missing npm archive may be mirrored, but only the exact approved
	// bytes are acceptable. Never retry failed integrity checks.
	if (err == NotPublished || err == Unavailable) && r.Community && strings.HasPrefix(r.Package, distScope) && !strings.HasPrefix(r.tarball, distBase) {
		if alt, e := s.communityManifest(ctx, r.Package, r.Version); e == nil && alt.Dist.Integrity == r.Integrity {
			b, err = s.get(ctx, alt.Dist.Tarball)
		}
	}
	if err != nil {
		return nil, err
	}
	hash := sha512.Sum512(b)
	if "sha512-"+base64.StdEncoding.EncodeToString(hash[:]) != r.Integrity {
		return nil, Denied
	}
	f, err := unpack(b)
	if err != nil {
		return nil, err
	}
	p, err := f.manifest()
	if err != nil || p.Name != r.Package || p.Version != r.Version || p.meta(Metadata{}).Kind != r.Kind {
		return nil, Invalid
	}
	return f, nil
}
func (s *Service) Check(ctx context.Context, name string) (Release, bool, error) {
	e, ok := s.Installed(name)
	if !ok || e.Local {
		return Release{}, false, Unavailable
	}
	r, err := s.Detail(ctx, name, "")
	return r, err == nil && semver.Compare("v"+r.Version, "v"+e.Version) > 0, err
}
func (s *Service) AutoUpdate(ctx context.Context) map[string]Code {
	s.mu.Lock()
	entries := s.disk.Entries
	s.mu.Unlock()
	out := map[string]Code{}
	for _, e := range entries {
		if e.Removed || e.Off || e.Pinned || !e.Auto || e.Source != "npm" {
			continue
		}
		r, newer, err := s.Check(ctx, e.Meta.Package)
		if newer {
			err = s.download(ctx, r, Grant{true, e.Hosts}, false, &e)
		}
		out[e.Meta.Package] = code(err)
	}
	return out
}

// WatchUpdates follows only packages whose future versions were approved.
func (s *Service) WatchUpdates(ctx context.Context) {
	ticker := time.NewTicker(time.Hour)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			for name, c := range s.AutoUpdate(ctx) {
				if c != "" {
					s.emit(Event{name, "check", c})
				}
			}
		}
	}
}
