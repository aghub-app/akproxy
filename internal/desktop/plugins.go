package desktop

import (
	"bytes"
	"context"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"akproxy/internal/plugins"
	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/access"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy"
	auth "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/executor"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

// Plugins is a trusted Go API only. It is intentionally not a Wails service.
func (r *Runtime) Plugins() (*plugins.Service, error) {
	r.pluginOnce.Do(func() {
		client := r.paths.OutboundClient(5 * time.Minute)
		if r.pluginClient != nil {
			client = r.pluginClient
		}
		r.plugins, r.pluginErr = plugins.New(context.Background(), filepath.Join(r.paths.Root, "plugins"), client, func(e plugins.Event) {
			if e.Error == "" {
				r.mu.Lock()
				live := r.pluginRoutes
				r.mu.Unlock()
				if live != nil {
					live.sync()
				}
			}
			if r.emit != nil {
				r.emit("plugins:status", e)
			}
		})
	})
	return r.plugins, r.pluginErr
}

// PluginSummary deliberately excludes options, credentials and provider metadata.
type PluginSummary struct {
	Package string `json:"package"`
	Version string `json:"version"`
	Enabled bool   `json:"enabled"`
	Loaded  bool   `json:"loaded"`
}

// RunningPlugins reads the existing snapshot without initializing a plugin VM.
func (r *Runtime) RunningPlugins() ([]PluginSummary, error) {
	r.mu.Lock()
	routes, running := r.pluginRoutes, r.running
	r.mu.Unlock()
	if !running || routes == nil {
		return nil, NewAppError(ErrCodeServiceNotRunning, "Proxy is not running", "", nil)
	}
	if routes.backend == nil {
		return nil, NewAppError(ErrCodePlugin, "Plugin service unavailable", "", nil)
	}
	installed := routes.backend.List()
	out := make([]PluginSummary, 0, len(installed))
	for _, p := range installed {
		out = append(out, PluginSummary{Package: p.Package, Version: p.Version, Enabled: p.Enabled, Loaded: p.Loaded})
	}
	return out, nil
}

type pluginRoutes struct {
	models  *modelsDevSync
	mu      sync.Mutex
	stopped bool
	backend *plugins.Service
	manager *auth.Manager
	access  *access.Manager
	routes  map[string]*pluginExecutor
}

func (r *pluginRoutes) stop() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.stopped = true
	for id := range r.routes {
		r.remove(id)
	}
}
func (r *pluginRoutes) remove(id string) {
	cliproxy.GlobalModelRegistry().UnregisterClient(id)
	r.manager.Remove(context.Background(), id)
	r.manager.UnregisterExecutor(id)
	delete(r.routes, id)
}

func pluginRouteID(p plugins.Provider) string { return "akplugin-" + p.CredentialID() }

// Reconcile from the latest snapshot under one lock. No file or network I/O
// is allowed in CPA's config-applied hook.
func (r *pluginRoutes) sync() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.stopped || r.backend == nil {
		return
	}
	registry := cliproxy.GlobalModelRegistry()
	wanted := map[string]plugins.Provider{}
	for _, p := range r.backend.Snapshot().Providers() {
		if p.SignedIn && len(p.Models) > 0 {
			wanted[pluginRouteID(p)] = p
		}
	}
	// Retire the old credential first. CPA attributes late failures to the
	// selected auth ID even when the provider and model names haven't changed.
	for id := range r.routes {
		if _, ok := wanted[id]; !ok {
			r.remove(id)
		}
	}
	for id, p := range wanted {
		exec := r.routes[id]
		if exec == nil {
			if _, exists := r.manager.GetByID(id); exists {
				continue
			}
			if _, exists := r.manager.Executor(id); exists {
				continue
			}
			exec = &pluginExecutor{id: id, provider: p.ID, backend: r.backend}
			r.routes[id] = exec
		}
		if active, ok := r.manager.Executor(id); !ok || active != exec {
			r.manager.RegisterExecutor(exec)
		}
		if _, ok := r.manager.GetByID(id); !ok {
			_, err := r.manager.Register(auth.WithSkipPersist(context.Background()), &auth.Auth{ID: id, Provider: id, Label: p.ID, Status: auth.StatusActive, Attributes: map[string]string{"runtime_only": "true"}})
			if err != nil {
				r.remove(id)
				continue
			}
		}
		existing := registry.GetModelsForClient(id)
		models := make([]*cliproxy.ModelInfo, 0, len(p.Models))
		same := len(existing) == len(p.Models)
		for i, m := range p.Models {
			if same && existing[i].ID != m {
				same = false
			}
			models = append(models, &cliproxy.ModelInfo{ID: m, DisplayName: m, Type: id, OwnedBy: p.ID, Object: "model"})
		}
		if !same {
			registry.RegisterClient(id, id, models)
			r.manager.RefreshSchedulerEntry(id)
		}
	}
}

type pluginRequest struct {
	info plugins.RequestInfo
	snap *plugins.Snapshot
	run  *plugins.Run
}

const requestKey = "akproxy.magpie"

func pluginContext(ctx context.Context) *pluginRequest {
	if g, ok := ctx.Value("gin").(*gin.Context); ok && g != nil {
		v, _ := g.Get(requestKey)
		p, _ := v.(*pluginRequest)
		return p
	}
	return nil
}
func (r *pluginRoutes) HasRequestInterceptors() bool {
	return r.backend != nil && r.backend.Snapshot().HasGateways()
}
func (*pluginRoutes) HasResponseInterceptors() bool { return false }
func (*pluginRoutes) HasStreamInterceptors() bool   { return false }
func (*pluginRoutes) InterceptRequestBeforeAuth(context.Context, pluginapi.RequestInterceptRequest) pluginapi.RequestInterceptResponse {
	return pluginapi.RequestInterceptResponse{}
}
func (*pluginRoutes) InterceptResponse(context.Context, pluginapi.ResponseInterceptRequest) pluginapi.ResponseInterceptResponse {
	return pluginapi.ResponseInterceptResponse{}
}
func (*pluginRoutes) InterceptStreamChunk(context.Context, pluginapi.StreamChunkInterceptRequest) pluginapi.StreamChunkInterceptResponse {
	return pluginapi.StreamChunkInterceptResponse{}
}
func (r *pluginRoutes) InterceptRequestAfterAuth(ctx context.Context, req pluginapi.RequestInterceptRequest) pluginapi.RequestInterceptResponse {
	var resp pluginapi.RequestInterceptResponse
	p := pluginContext(ctx)
	if p == nil || p.run == nil {
		return resp
	}
	id, _ := req.Metadata[executor.SelectedAuthMetadataKey].(string)
	a, ok := r.manager.GetByID(id)
	if !ok {
		return resp
	}
	key := a.Provider
	oauth := a.AuthKind() == auth.AuthKindOAuth
	if id == a.Provider && strings.HasPrefix(id, "akplugin-") && a.Attributes["runtime_only"] == "true" {
		key = a.Label
		provider, found := p.snap.Provider(key)
		if !found || pluginRouteID(provider) != id {
			return pluginapi.RequestInterceptResponse{Terminate: true, TerminateScope: "credential", StatusCode: http.StatusServiceUnavailable}
		}
		oauth = provider.OAuth
	}
	target := plugins.Target{ID: key, Name: key, Model: req.Model}
	account := ""
	if oauth {
		account = a.ID
		target.Account = key
	}
	out := p.run.Attempt(ctx, target, account, req.Body)
	if out.Skip {
		return pluginapi.RequestInterceptResponse{Terminate: true, TerminateScope: "credential", StatusCode: http.StatusForbidden, ResponseBody: []byte(`{"error":{"message":"account skipped"}}`)}
	}
	if !bytes.Equal(out.Data, req.Body) {
		resp.Body = out.Data
	}
	return resp
}

// CPA performs a second model sync after its watcher starts, and can also
// refresh provider catalogs independently of OnConfigApplied. Reconcile a
// removed runtime client only if it is still in the current snapshot.
func (r *pluginRoutes) OnModelsRegistered(ctx context.Context, provider, id string, models []*cliproxy.ModelInfo) {
	r.models.OnModelsRegistered(ctx, provider, id, models)
}
func (r *pluginRoutes) OnModelsUnregistered(ctx context.Context, provider, id string) {
	r.models.OnModelsUnregistered(ctx, provider, id)
	if strings.HasPrefix(id, "akplugin-") {
		r.sync()
	}
}
