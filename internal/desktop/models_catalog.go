package desktop

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	modelsDevDefaultURL          = "https://models.dev/api.json"
	modelsCatalogCacheFilename   = "models-dev-cache.json"
	modelsCatalogRefreshInterval = 12 * time.Hour
	modelsCatalogFetchTimeout    = 20 * time.Second
	modelsCatalogMaxBodyBytes    = 32 << 20

	catalogProviderOpenCodeGo  = "opencode-go"
	catalogProviderCommandCode = "commandcode"
	catalogProviderOpenAI      = "openai"
	catalogProviderAnthropic   = "anthropic"
)

var trackedCatalogProviders = []string{
	catalogProviderOpenCodeGo,
	catalogProviderCommandCode,
	catalogProviderOpenAI,
	catalogProviderAnthropic,
}

// CatalogModel is one normalized model entry from models.dev.
type CatalogModel struct {
	ID               string   `json:"id"`
	Name             string   `json:"name"`
	API              string   `json:"api,omitempty"`
	NPM              string   `json:"npm,omitempty"`
	ContextLimit     int      `json:"contextLimit,omitempty"`
	OutputLimit      int      `json:"outputLimit,omitempty"`
	Reasoning        bool     `json:"reasoning,omitempty"`
	Status           string   `json:"status,omitempty"`
	InputModalities  []string `json:"inputModalities,omitempty"`
	OutputModalities []string `json:"outputModalities,omitempty"`
}

// CatalogProvider is one normalized provider directory from models.dev.
type CatalogProvider struct {
	ID     string         `json:"id"`
	Name   string         `json:"name"`
	API    string         `json:"api"`
	NPM    string         `json:"npm"`
	Doc    string         `json:"doc,omitempty"`
	Models []CatalogModel `json:"models"`
}

// ModelsCatalogCache is the compact on-disk cache of tracked models.dev providers.
type ModelsCatalogCache struct {
	FetchedAt string                     `json:"fetchedAt"`
	Providers map[string]CatalogProvider `json:"providers"`
}

// ModelsCatalog manages fetching, caching, and periodic syncing of models.dev metadata.
type ModelsCatalog struct {
	cachePath string
	sourceURL string
	client    *http.Client
	ttl       time.Duration
	now       func() time.Time

	mu        sync.RWMutex
	cache     ModelsCatalogCache
	loaded    bool
	onRefresh []func(ModelsCatalogCache)
	stopCh    chan struct{}
	stopOne   sync.Once
}

// NewModelsCatalog initializes a catalog manager backed by cachePath.
func NewModelsCatalog(cachePath string) *ModelsCatalog {
	return &ModelsCatalog{
		cachePath: cachePath,
		sourceURL: modelsDevDefaultURL,
		client:    &http.Client{Timeout: modelsCatalogFetchTimeout},
		ttl:       modelsCatalogRefreshInterval,
		now:       time.Now,
		stopCh:    make(chan struct{}),
	}
}

// OnRefresh registers a callback invoked after Refresh successfully updates the catalog cache.
func (c *ModelsCatalog) OnRefresh(fn func(ModelsCatalogCache)) {
	if fn == nil {
		return
	}
	c.mu.Lock()
	c.onRefresh = append(c.onRefresh, fn)
	c.mu.Unlock()
}

// CachedProvider loads the on-disk cache if needed and returns the cached provider without network I/O.
func (c *ModelsCatalog) CachedProvider(providerID string) (CatalogProvider, bool) {
	c.loadFromDisk()
	return c.cachedProvider(providerID)
}

// Start loads any local cache immediately and launches a non-blocking periodic sync loop.
func (c *ModelsCatalog) Start() {
	c.loadFromDisk()
	go func() {
		if c.isStale() || c.missingTrackedProviders() {
			ctx, cancel := context.WithTimeout(context.Background(), modelsCatalogFetchTimeout)
			_, _ = c.Refresh(ctx)
			cancel()
		}
		interval := c.ttl
		if interval <= 0 {
			interval = modelsCatalogRefreshInterval
		}
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-c.stopCh:
				return
			case <-ticker.C:
				ctx, cancel := context.WithTimeout(context.Background(), modelsCatalogFetchTimeout)
				_, _ = c.Refresh(ctx)
				cancel()
			}
		}
	}()
}

// Stop halts the background sync loop.
func (c *ModelsCatalog) Stop() {
	c.stopOne.Do(func() {
		if c.stopCh != nil {
			close(c.stopCh)
		}
	})
}

func (c *ModelsCatalog) isStale() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if len(c.cache.Providers) == 0 || c.cache.FetchedAt == "" {
		return true
	}
	fetchedAt, err := time.Parse(time.RFC3339, c.cache.FetchedAt)
	if err != nil {
		return true
	}
	ttl := c.ttl
	if ttl <= 0 {
		ttl = modelsCatalogRefreshInterval
	}
	return c.now().Sub(fetchedAt) >= ttl
}

func (c *ModelsCatalog) missingTrackedProviders() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	for _, providerID := range trackedCatalogProviders {
		if p, ok := c.cache.Providers[providerID]; !ok || len(p.Models) == 0 {
			return true
		}
	}
	return false
}

// Provider returns a provider catalog, refreshing on demand when requested or when no cache exists.
// On network failure, any available local cache is returned as fallback so offline usage is not blocked.
func (c *ModelsCatalog) Provider(ctx context.Context, providerID string, forceRefresh bool) (CatalogProvider, error) {
	c.loadFromDisk()

	if forceRefresh || c.isStale() {
		if _, err := c.Refresh(ctx); err != nil {
			if cached, ok := c.cachedProvider(providerID); ok {
				return cached, nil
			}
			return CatalogProvider{}, err
		}
	}
	if cached, ok := c.cachedProvider(providerID); ok {
		return cached, nil
	}
	if _, err := c.Refresh(ctx); err != nil {
		return CatalogProvider{}, err
	}
	if cached, ok := c.cachedProvider(providerID); ok {
		return cached, nil
	}
	return CatalogProvider{}, fmt.Errorf("models.dev 中未找到 %s 目录", providerID)
}

func (c *ModelsCatalog) cachedProvider(providerID string) (CatalogProvider, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	p, ok := c.cache.Providers[providerID]
	if !ok || len(p.Models) == 0 {
		return CatalogProvider{}, false
	}
	return p, true
}

// Refresh downloads models.dev/api.json, extracts tracked providers, and atomically persists the cache.
func (c *ModelsCatalog) Refresh(ctx context.Context) (ModelsCatalogCache, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.sourceURL, nil)
	if err != nil {
		return ModelsCatalogCache{}, fmt.Errorf("models.dev 地址无效: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	client := c.client
	if client == nil {
		client = &http.Client{Timeout: modelsCatalogFetchTimeout}
	}
	resp, err := client.Do(req)
	if err != nil {
		return ModelsCatalogCache{}, fmt.Errorf("拉取 models.dev 失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return ModelsCatalogCache{}, fmt.Errorf("models.dev 返回 HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, modelsCatalogMaxBodyBytes+1))
	if err != nil {
		return ModelsCatalogCache{}, fmt.Errorf("读取 models.dev 响应失败: %w", err)
	}
	if len(body) > modelsCatalogMaxBodyBytes {
		return ModelsCatalogCache{}, fmt.Errorf("models.dev 响应过大")
	}

	providers, err := parseModelsDevCatalog(body)
	if err != nil {
		return ModelsCatalogCache{}, err
	}
	next := ModelsCatalogCache{
		FetchedAt: c.now().UTC().Format(time.RFC3339),
		Providers: providers,
	}
	if err := c.saveToDisk(next); err != nil {
		return ModelsCatalogCache{}, err
	}
	c.mu.Lock()
	c.cache = next
	c.loaded = true
	listeners := slices.Clone(c.onRefresh)
	c.mu.Unlock()
	for _, fn := range listeners {
		fn(next)
	}
	return next, nil
}

func (c *ModelsCatalog) loadFromDisk() {
	c.mu.RLock()
	alreadyLoaded := c.loaded
	c.mu.RUnlock()
	if alreadyLoaded || strings.TrimSpace(c.cachePath) == "" {
		return
	}
	data, err := os.ReadFile(c.cachePath)
	if err != nil {
		return
	}
	var cached ModelsCatalogCache
	if err := json.Unmarshal(data, &cached); err != nil || len(cached.Providers) == 0 {
		return
	}
	c.mu.Lock()
	if !c.loaded {
		c.cache = cached
		c.loaded = true
	}
	c.mu.Unlock()
}

func (c *ModelsCatalog) saveToDisk(cache ModelsCatalogCache) error {
	if strings.TrimSpace(c.cachePath) == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(c.cachePath), 0o700); err != nil {
		return fmt.Errorf("创建模型缓存目录失败: %w", err)
	}
	data, err := json.MarshalIndent(cache, "", "  ")
	if err != nil {
		return fmt.Errorf("序列化模型缓存失败: %w", err)
	}
	tmp := c.cachePath + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return fmt.Errorf("写入模型缓存失败: %w", err)
	}
	if err := os.Rename(tmp, c.cachePath); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("保存模型缓存失败: %w", err)
	}
	return nil
}

type rawModelsDevProvider struct {
	ID     string                       `json:"id"`
	Name   string                       `json:"name"`
	API    string                       `json:"api"`
	NPM    string                       `json:"npm"`
	Doc    string                       `json:"doc"`
	Models map[string]rawModelsDevModel `json:"models"`
}

type rawModelsDevModel struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Status     string `json:"status"`
	Reasoning  bool   `json:"reasoning"`
	Modalities struct {
		Input  []string `json:"input"`
		Output []string `json:"output"`
	} `json:"modalities"`
	Limit struct {
		Context int `json:"context"`
		Output  int `json:"output"`
	} `json:"limit"`
	Provider struct {
		API string `json:"api"`
		NPM string `json:"npm"`
	} `json:"provider"`
}

func parseModelsDevCatalog(data []byte) (map[string]CatalogProvider, error) {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("解析 models.dev JSON 失败: %w", err)
	}
	out := make(map[string]CatalogProvider, len(trackedCatalogProviders))
	for _, providerID := range trackedCatalogProviders {
		chunk, ok := raw[providerID]
		if !ok || len(chunk) == 0 {
			continue
		}
		var rp rawModelsDevProvider
		if err := json.Unmarshal(chunk, &rp); err != nil {
			continue
		}
		models := make([]CatalogModel, 0, len(rp.Models))
		for key, rm := range rp.Models {
			id := strings.TrimSpace(rm.ID)
			if id == "" {
				id = strings.TrimSpace(key)
			}
			if id == "" {
				continue
			}
			name := strings.TrimSpace(rm.Name)
			if name == "" {
				name = id
			}
			models = append(models, CatalogModel{
				ID:              id,
				Name:            name,
				API:             strings.TrimSpace(rm.Provider.API),
				NPM:             strings.TrimSpace(rm.Provider.NPM),
				ContextLimit:     rm.Limit.Context,
				OutputLimit:      rm.Limit.Output,
				Reasoning:        rm.Reasoning,
				Status:           strings.ToLower(strings.TrimSpace(rm.Status)),
				InputModalities:  slices.Clone(rm.Modalities.Input),
				OutputModalities: slices.Clone(rm.Modalities.Output),
			})
		}
		slices.SortFunc(models, func(a, b CatalogModel) int {
			return strings.Compare(a.ID, b.ID)
		})
		if len(models) == 0 {
			continue
		}
		out[providerID] = CatalogProvider{
			ID:     providerID,
			Name:   strings.TrimSpace(rp.Name),
			API:    strings.TrimRight(strings.TrimSpace(rp.API), "/"),
			NPM:    strings.TrimSpace(rp.NPM),
			Doc:    strings.TrimSpace(rp.Doc),
			Models: models,
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("models.dev 响应中缺少可用目录数据")
	}
	return out, nil
}
