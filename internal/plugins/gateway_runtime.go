package plugins

import (
	"context"
	_ "embed"
	"encoding/json"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/evanw/esbuild/pkg/api"
)

//go:embed gateway.js
var gatewayHost string

// A program belongs to one package revision. Each borrowed VM is exclusive
// to a Run, including all its attempts and streamed events.
type gatewayProgram struct {
	source string
	mu     sync.Mutex
	idle   map[*session]*time.Timer
}

func (p *gatewayProgram) acquire(ctx context.Context, options json.RawMessage, info object, hooks any) (*session, error) {
	var s *session
	p.mu.Lock()
	for candidate, timer := range p.idle {
		timer.Stop()
		delete(p.idle, candidate)
		s = candidate
		break
	}
	p.mu.Unlock()
	if s == nil {
		vm, err := createVM(ctx, gatewayVM, p.source)
		if err != nil {
			return nil, err
		}
		s = &session{vm: vm}
	}
	if err := s.call(ctx, object{"op": "init", "options": options, "info": info}, hooks); err != nil {
		s.close()
		return nil, err
	}
	return s, nil
}

// Each VM pins an OS thread. Retire only idle leases, even if an expiry
// callback races a checkout or the entire snapshot has been replaced.
func (p *gatewayProgram) release(s *session) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if s.call(ctx, object{"op": "end"}, nil) != nil {
		s.close()
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.idle == nil {
		p.idle = make(map[*session]*time.Timer)
	}
	var timer *time.Timer
	timer = time.AfterFunc(30*time.Second, func() {
		p.mu.Lock()
		if p.idle[s] != timer {
			p.mu.Unlock()
			return
		}
		delete(p.idle, s)
		p.mu.Unlock()
		s.close()
	})
	p.idle[s] = timer
}

// esbuild only sees a virtual package. Never invoke the default disk resolver,
// even for absolute paths, computed imports, package exports or source maps.
func (f files) bundleGateway(entry string) (string, error) {
	name := strings.TrimPrefix(strings.TrimSpace(entry), "./")
	if !safe(name) || f[name] == "" {
		return "", Invalid
	}
	quoted, _ := json.Marshal("./" + name)
	src := "import * as mod from " + string(quoted) + "; register(mod)"
	loader := api.Plugin{Name: "snapshot", Setup: func(b api.PluginBuild) {
		b.OnResolve(api.OnResolveOptions{Filter: ".*"}, func(a api.OnResolveArgs) (api.OnResolveResult, error) {
			if !strings.HasPrefix(a.Path, "./") && !strings.HasPrefix(a.Path, "../") {
				return api.OnResolveResult{}, Denied
			}
			key := path.Join(path.Dir(a.Importer), a.Path)
			if !safe(key) {
				return api.OnResolveResult{}, Denied
			}
			for _, suffix := range []string{"", ".js", ".mjs", ".ts", ".json", "/index.js"} {
				if _, ok := f[key+suffix]; ok {
					return api.OnResolveResult{Path: key + suffix, Namespace: "snapshot"}, nil
				}
			}
			return api.OnResolveResult{}, Invalid
		})
		b.OnLoad(api.OnLoadOptions{Filter: ".*", Namespace: "snapshot"}, func(a api.OnLoadArgs) (api.OnLoadResult, error) {
			s := f[a.Path]
			loader := api.LoaderJS
			if strings.HasSuffix(a.Path, ".ts") {
				loader = api.LoaderTS
			} else if strings.HasSuffix(a.Path, ".json") {
				loader = api.LoaderJSON
			}
			return api.OnLoadResult{Contents: &s, Loader: loader}, nil
		})
	}}
	r := api.Build(api.BuildOptions{Stdin: &api.StdinOptions{Contents: src, Sourcefile: "entry.js"}, Bundle: true, Plugins: []api.Plugin{loader}, Format: api.FormatESModule, Platform: api.PlatformNeutral, LogLevel: api.LogLevelSilent, LegalComments: api.LegalCommentsInline})
	if len(r.Errors) > 0 || len(r.OutputFiles) != 1 || len(r.OutputFiles[0].Contents) > maxPackage {
		return "", Invalid
	}
	return string(r.OutputFiles[0].Contents), nil
}
