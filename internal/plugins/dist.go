package plugins

import (
	"context"
	"crypto/sha512"
	"encoding/base64"
	"encoding/json"
	"strings"
	"time"

	"golang.org/x/mod/semver"
	"golang.org/x/sync/singleflight"
)

const (
	distBase     = "https://raw.githubusercontent.com/magpie-community/plugins/dist/"
	distIndexURL = distBase + "index.json"
	distScope    = "@magpie-community/"
)

type distPackage struct {
	Latest   string
	Versions map[string]struct {
		File, Integrity string
		Manifest        json.RawMessage
	}
}

// Read the common index once, without retaining READMEs or blocking local
// directory reads. Each caller can leave without canceling another review.
type distCache struct {
	flight   singleflight.Group
	packages map[string]distPackage
	expires  time.Time
}

func (s *Service) communityIndex(ctx context.Context) (map[string]distPackage, error) {
	result := s.dist.flight.DoChan("index", func() (any, error) {
		if time.Now().Before(s.dist.expires) {
			return s.dist.packages, nil
		}
		download, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
		defer cancel()
		b, err := s.get(download, distIndexURL)
		if err != nil {
			return nil, err
		}
		var index struct {
			Version  int
			Packages map[string]distPackage
		}
		if json.Unmarshal(b, &index) != nil || index.Version != 1 || len(index.Packages) == 0 {
			return nil, Invalid
		}
		s.dist.packages, s.dist.expires = index.Packages, time.Now().Add(30*time.Minute)
		return index.Packages, nil
	})
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case r := <-result:
		if r.Err != nil {
			return nil, r.Err
		}
		return r.Val.(map[string]distPackage), nil
	}
}

func communityListing(m Metadata) bool {
	return m.Community && strings.HasPrefix(m.Package, distScope) && packageID.MatchString(m.Package)
}

// Fill gaps in registry.json without a separate request per plugin. The
// catalog remains usable when the optional distribution index is offline.
func (s *Service) enrich(ctx context.Context, items map[string]Metadata) {
	var index map[string]distPackage
	for name, item := range items {
		if !communityListing(item) {
			continue
		}
		if index == nil {
			var err error
			index, err = s.communityIndex(ctx)
			if err != nil {
				return
			}
		}
		p, err := index[name].manifest(name, "")
		if err != nil {
			continue
		}
		m := p.meta(item)
		item.Icon, item.Description, item.Summary = m.Icon, clean(m.Description, 1200), m.Summary
		items[name] = item
	}
}

func (s *Service) communityManifest(ctx context.Context, name, version string) (manifest, error) {
	index, err := s.communityIndex(ctx)
	if err != nil {
		return manifest{}, err
	}
	return index[name].manifest(name, version)
}

func (pkg distPackage) manifest(name, version string) (manifest, error) {
	if len(pkg.Versions) == 0 {
		return manifest{}, NotPublished
	}
	v := first(version, pkg.Latest)
	if !semver.IsValid("v" + v) {
		return manifest{}, Invalid
	}
	entry, ok := pkg.Versions[v]
	if !ok {
		return manifest{}, NotPublished
	}
	// Reconstruct the path from the package and version. Never follow a URL
	// or a relative path supplied by an index or a package manifest.
	file := "tgz/magpie-community-" + strings.TrimPrefix(name, distScope) + "-" + v + ".tgz"
	hash, e := base64.StdEncoding.DecodeString(strings.TrimPrefix(entry.Integrity, "sha512-"))
	var p manifest
	if entry.File != file || e != nil || len(hash) != sha512.Size || !strings.HasPrefix(entry.Integrity, "sha512-") ||
		json.Unmarshal(entry.Manifest, &p) != nil || p.Name != name || p.Version != v {
		return manifest{}, Invalid
	}
	p.Dist.Tarball, p.Dist.Integrity = distBase+file, entry.Integrity
	return p, nil
}

// Only trusted community listings qualify. npm remains the sole registry
// for every other package. A malformed reply must not trigger a fallback.
func (s *Service) resolveManifest(ctx context.Context, listing Metadata, name, version string) (manifest, error) {
	if !communityListing(listing) {
		return s.npmManifest(ctx, name, version)
	}
	// Reserve time for the community mirror even if npm is unreachable.
	lookup, cancel := context.WithTimeout(ctx, 6*time.Second)
	p, err := s.npmManifest(lookup, name, version)
	cancel()
	if ctx.Err() != nil ||
		(err != nil && err != NotPublished && err != Unavailable) || (err == nil && version != "") {
		return p, err
	}
	alt, other := s.communityManifest(ctx, name, version)
	if other == nil && (err != nil || semver.Compare("v"+alt.Version, "v"+p.Version) > 0) {
		return alt, nil
	}
	if err == nil {
		return p, nil
	}
	if other == NotPublished {
		return p, err
	}
	return manifest{}, other
}
