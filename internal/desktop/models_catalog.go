package desktop

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"
)

const (
	modelsDevDefaultURL           = "https://models.dev/api.json"
	modelsCatalogCacheFilename    = "models-dev-cache.json"
	modelsCatalogRefreshInterval  = 12 * time.Hour
	modelsCatalogFetchTimeout     = 20 * time.Second
	modelsCatalogMaxBodyBytes     = 32 << 20
	modelsCatalogTemplatesVersion = 1
)

var popularTemplateOrder = []string{
	"deepseek",
	"openrouter",
	"minimax",
	"minimax-cn",
	"minimax-coding-plan",
	"minimax-cn-coding-plan",
	"siliconflow",
	"siliconflow-cn",
	"alibaba",
	"alibaba-cn",
	"zhipuai",
	"zhipuai-coding-plan",
	"moonshotai",
	"moonshotai-cn",
	"volcengine",
	"opencode",
	"fireworks-ai",
	"nvidia",
	"poe",
	"ollama-cloud",
	"huggingface",
	"zenmux",
	"novita-ai",
}

// ProviderTemplate is the frontend-safe summary of a proxyable models.dev provider template.
type ProviderTemplate struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	BaseURL        string `json:"baseUrl"`
	Doc            string `json:"doc,omitempty"`
	KeyPlaceholder string `json:"keyPlaceholder"`
	ModelCount     int    `json:"modelCount"`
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
	Env    []string       `json:"env,omitempty"`
	Doc    string         `json:"doc,omitempty"`
	Models []CatalogModel `json:"models"`
}

// ModelsCatalogCache is the compact on-disk cache of tracked and template models.dev providers.
type ModelsCatalogCache struct {
	FetchedAt        string                     `json:"fetchedAt"`
	TemplatesVersion int                        `json:"templatesVersion,omitempty"`
	Providers        map[string]CatalogProvider `json:"providers"`
}

// ModelsCatalog manages fetching, caching, and periodic syncing of models.dev metadata.
type ModelsCatalog struct {
	subscriptions *Registry
	cachePath     string
	sourceURL     string
	client        *http.Client
	ttl           time.Duration
	now           func() time.Time

	mu        sync.RWMutex
	cache     ModelsCatalogCache
	loaded    bool
	onRefresh []func(ModelsCatalogCache)
	refresh   singleflight.Group
	lifetime  context.Context
	stop      context.CancelFunc
}

// NewModelsCatalog initializes a catalog manager backed by cachePath.
func NewModelsCatalog(cachePath string) *ModelsCatalog {
	return Paths{}.newModelsCatalog(cachePath)
}

func (p Paths) newModelsCatalog(cachePath string) *ModelsCatalog {
	lifetime, stop := context.WithCancel(context.Background())
	return &ModelsCatalog{
		subscriptions: defaultRegistry,
		cachePath:     cachePath,
		sourceURL:     modelsDevDefaultURL,
		client:        p.OutboundClient(modelsCatalogFetchTimeout),
		ttl:           modelsCatalogRefreshInterval,
		now:           time.Now,
		lifetime:      lifetime,
		stop:          stop,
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

var canonicalModelLookupProviders = []string{
	"openai",
	"anthropic",
	"google",
	"deepseek",
	"xai",
	"moonshotai",
	"moonshotai-cn",
	"minimax",
	"minimax-cn",
	"zhipuai",
	"alibaba",
	"alibaba-cn",
	"volcengine",
	"openrouter",
}

// CachedModel looks up one model's metadata from the local cache without network I/O.
// When providerID is provided it is checked first; otherwise canonical and remaining cached providers are scanned deterministically.
func (c *ModelsCatalog) CachedModel(providerID, modelID string) (CatalogModel, bool) {
	modelID = strings.TrimSpace(modelID)
	if modelID == "" {
		return CatalogModel{}, false
	}
	c.loadFromDisk()
	c.mu.RLock()
	defer c.mu.RUnlock()

	findIn := func(pid string) (CatalogModel, bool) {
		p, ok := c.cache.Providers[pid]
		if !ok {
			return CatalogModel{}, false
		}
		for _, m := range p.Models {
			if m.ID == modelID {
				return m, true
			}
		}
		return CatalogModel{}, false
	}

	if providerID = strings.TrimSpace(providerID); providerID != "" {
		if m, ok := findIn(providerID); ok {
			return m, true
		}
	}
	seen := make(map[string]bool, len(canonicalModelLookupProviders)+1)
	if providerID != "" {
		seen[providerID] = true
	}
	for _, pid := range canonicalModelLookupProviders {
		if seen[pid] {
			continue
		}
		seen[pid] = true
		if m, ok := findIn(pid); ok {
			return m, true
		}
	}
	remaining := make([]string, 0, len(c.cache.Providers))
	for pid := range c.cache.Providers {
		if !seen[pid] {
			remaining = append(remaining, pid)
		}
	}
	slices.Sort(remaining)
	for _, pid := range remaining {
		if m, ok := findIn(pid); ok {
			return m, true
		}
	}
	return CatalogModel{}, false
}

// Start loads any local cache immediately and launches a non-blocking periodic sync loop.
func (c *ModelsCatalog) Start() {
	c.loadFromDisk()
	go func() {
		if c.isStale() || c.missingTrackedProviders() {
			_, _ = c.Refresh(c.lifetime)
		}
		interval := c.ttl
		if interval <= 0 {
			interval = modelsCatalogRefreshInterval
		}
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-c.lifetime.Done():
				return
			case <-ticker.C:
				_, _ = c.Refresh(c.lifetime)
			}
		}
	}()
}

// Stop halts periodic syncing and cancels any shared download.
func (c *ModelsCatalog) Stop() {
	c.stop()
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
	if c.cache.TemplatesVersion < modelsCatalogTemplatesVersion {
		return true
	}
	for providerID := range c.subscriptions.tracked {
		if p, ok := c.cache.Providers[providerID]; !ok || len(p.Models) == 0 {
			return true
		}
	}
	return false
}

// Templates returns all proxyable, non-duplicate models.dev provider templates ordered by popularity then name.
func (c *ModelsCatalog) Templates(ctx context.Context, forceRefresh bool) ([]ProviderTemplate, error) {
	c.loadFromDisk()

	needsFetch := forceRefresh || c.isStale() || c.needsTemplateCache()
	if needsFetch {
		if _, err := c.Refresh(ctx); err != nil {
			if cached := c.cachedTemplates(); len(cached) > 0 {
				return cached, nil
			}
			return nil, err
		}
	}
	templates := c.cachedTemplates()
	if len(templates) == 0 {
		if _, err := c.Refresh(ctx); err != nil {
			return nil, err
		}
		templates = c.cachedTemplates()
	}
	return templates, nil
}

// TemplateProvider returns the full cached/refreshed CatalogProvider for a proxyable template ID.
func (c *ModelsCatalog) TemplateProvider(ctx context.Context, templateID string, forceRefresh bool) (CatalogProvider, error) {
	templateID = strings.TrimSpace(templateID)
	if templateID == "" {
		return CatalogProvider{}, NewAppError(ErrCodeTemplateNotSelected, "未选择提供商模板", "", nil)
	}
	if c.subscriptions.excluded[templateID] {
		return CatalogProvider{}, NewAppError(ErrCodeUnsupportedProvider, "不支持的提供商模板", "", map[string]string{"provider": templateID})
	}
	provider, err := c.Provider(ctx, templateID, forceRefresh)
	if err != nil {
		return CatalogProvider{}, err
	}
	if !c.subscriptions.isProxyableCatalogProvider(provider) {
		return CatalogProvider{}, NewAppError(ErrCodeTemplateNotProxy, "该提供商模板不支持反代", "", map[string]string{"provider": templateID})
	}
	return provider, nil
}

func (c *ModelsCatalog) needsTemplateCache() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.cache.TemplatesVersion < modelsCatalogTemplatesVersion
}

func (c *ModelsCatalog) cachedTemplates() []ProviderTemplate {
	c.mu.RLock()
	defer c.mu.RUnlock()
	out := make([]ProviderTemplate, 0, len(c.cache.Providers))
	for _, p := range c.cache.Providers {
		if !c.subscriptions.isProxyableCatalogProvider(p) {
			continue
		}
		out = append(out, p.toTemplate())
	}
	sortProviderTemplates(out)
	return out
}

func (p CatalogProvider) toTemplate() ProviderTemplate {
	name := strings.TrimSpace(p.Name)
	if name == "" {
		name = p.ID
	}
	placeholder := "sk-..."
	for _, env := range p.Env {
		if trimmed := strings.TrimSpace(env); trimmed != "" {
			placeholder = trimmed
			break
		}
	}
	return ProviderTemplate{
		ID:             p.ID,
		Name:           name,
		BaseURL:        p.API,
		Doc:            p.Doc,
		KeyPlaceholder: placeholder,
		ModelCount:     len(p.Models),
	}
}

func sortProviderTemplates(items []ProviderTemplate) {
	rank := make(map[string]int, len(popularTemplateOrder))
	for i, id := range popularTemplateOrder {
		rank[id] = i
	}
	slices.SortFunc(items, func(a, b ProviderTemplate) int {
		ra, oka := rank[a.ID]
		rb, okb := rank[b.ID]
		if oka && okb {
			return ra - rb
		}
		if oka {
			return -1
		}
		if okb {
			return 1
		}
		if cmp := strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)); cmp != 0 {
			return cmp
		}
		return strings.Compare(a.ID, b.ID)
	})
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
	return CatalogProvider{}, NewAppError(ErrCodeCatalogUnavailable, fmt.Sprintf("models.dev 中未找到 %s 目录", providerID), "", map[string]string{"provider": providerID})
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
	if err := ctx.Err(); err != nil {
		return ModelsCatalogCache{}, err
	}
	// The catalog owns the shared download. A caller may stop waiting independently.
	result := c.refresh.DoChan("models.dev", func() (any, error) {
		fetchCtx, cancel := context.WithTimeout(c.lifetime, modelsCatalogFetchTimeout)
		defer cancel()
		return c.download(fetchCtx)
	})
	select {
	case <-ctx.Done():
		return ModelsCatalogCache{}, ctx.Err()
	case r := <-result:
		if err := ctx.Err(); err != nil {
			return ModelsCatalogCache{}, err
		}
		return r.Val.(ModelsCatalogCache), r.Err
	}
}

func (c *ModelsCatalog) download(ctx context.Context) (ModelsCatalogCache, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.sourceURL, nil)
	if err != nil {
		return ModelsCatalogCache{}, WrapAppError(ErrCodeCatalogUnavailable, "models.dev 地址无效", "", nil, err)
	}
	req.Header.Set("Accept", "application/json")
	client := c.client
	if client == nil {
		client = Paths{}.OutboundClient(modelsCatalogFetchTimeout)
	}
	resp, err := client.Do(req)
	if err != nil {
		return ModelsCatalogCache{}, WrapAppError(ErrCodeCatalogUnavailable, "拉取 models.dev 失败", "", nil, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return ModelsCatalogCache{}, NewAppError(ErrCodeCatalogUnavailable, fmt.Sprintf("models.dev 返回 HTTP %d", resp.StatusCode), "", map[string]string{"status": strconv.Itoa(resp.StatusCode)})
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, modelsCatalogMaxBodyBytes+1))
	if err != nil {
		return ModelsCatalogCache{}, WrapAppError(ErrCodeCatalogUnavailable, "读取 models.dev 响应失败", "", nil, err)
	}
	if len(body) > modelsCatalogMaxBodyBytes {
		return ModelsCatalogCache{}, NewAppError(ErrCodeCatalogUnavailable, "models.dev 响应过大", "", nil)
	}

	providers, err := c.subscriptions.parseModelsDevCatalog(body)
	if err != nil {
		return ModelsCatalogCache{}, err
	}
	next := ModelsCatalogCache{
		FetchedAt:        c.now().UTC().Format(time.RFC3339),
		TemplatesVersion: modelsCatalogTemplatesVersion,
		Providers:        providers,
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
		return WrapAppError(ErrCodeConfigWrite, "创建模型缓存目录失败", "", nil, err)
	}
	data, err := json.MarshalIndent(cache, "", "  ")
	if err != nil {
		return WrapAppError(ErrCodeConfigWrite, "序列化模型缓存失败", "", nil, err)
	}
	if err := writeAtomic(c.cachePath, data); err != nil {
		return WrapAppError(ErrCodeConfigWrite, "保存模型缓存失败", "", nil, err)
	}
	return nil
}

type rawModelsDevProvider struct {
	ID     string                       `json:"id"`
	Name   string                       `json:"name"`
	API    string                       `json:"api"`
	NPM    string                       `json:"npm"`
	Env    []string                     `json:"env"`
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

func isSupportedTemplateNPM(providerID, npm string) bool {
	switch strings.ToLower(strings.TrimSpace(npm)) {
	case "", "@ai-sdk/openai-compatible", "@ai-sdk/openai", "@ai-sdk/anthropic":
		return true
	case "@openrouter/ai-sdk-provider":
		return providerID == "openrouter"
	default:
		return false
	}
}

func isProxyableTemplateEndpoint(rawAPI string) bool {
	api := strings.TrimSpace(rawAPI)
	if api == "" || strings.ContainsAny(api, "${<>") {
		return false
	}
	parsed, err := url.Parse(api)
	if err != nil {
		return false
	}
	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "http" && scheme != "https" {
		return false
	}
	host := strings.TrimSpace(parsed.Host)
	if host == "" || isLocalAddress(host) {
		return false
	}
	return true
}

func (registry *Registry) isProxyableCatalogProvider(p CatalogProvider) bool {
	if p.ID == "" || registry.excluded[p.ID] || len(p.Models) == 0 {
		return false
	}
	if !isSupportedTemplateNPM(p.ID, p.NPM) {
		return false
	}
	return isProxyableTemplateEndpoint(p.API)
}

func (registry *Registry) parseModelsDevCatalog(data []byte) (map[string]CatalogProvider, error) {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, WrapAppError(ErrCodeCatalogUnavailable, "解析 models.dev JSON 失败", "", nil, err)
	}
	out := make(map[string]CatalogProvider, len(registry.tracked))
	for providerID, chunk := range raw {
		if len(chunk) == 0 {
			continue
		}
		var rp rawModelsDevProvider
		if err := json.Unmarshal(chunk, &rp); err != nil {
			continue
		}
		id := strings.TrimSpace(rp.ID)
		if id == "" {
			id = strings.TrimSpace(providerID)
		}
		if id == "" {
			continue
		}
		tracked := registry.tracked[id]
		candidate := CatalogProvider{
			ID:   id,
			Name: strings.TrimSpace(rp.Name),
			API:  strings.TrimRight(strings.TrimSpace(rp.API), "/"),
			NPM:  strings.TrimSpace(rp.NPM),
			Env:  cleanStringSlice(rp.Env),
			Doc:  strings.TrimSpace(rp.Doc),
		}
		if !tracked && (!isSupportedTemplateNPM(id, candidate.NPM) || registry.excluded[id] || !isProxyableTemplateEndpoint(candidate.API)) {
			continue
		}
		models := make([]CatalogModel, 0, len(rp.Models))
		for key, rm := range rp.Models {
			modelID := strings.TrimSpace(rm.ID)
			if modelID == "" {
				modelID = strings.TrimSpace(key)
			}
			if modelID == "" {
				continue
			}
			name := strings.TrimSpace(rm.Name)
			if name == "" {
				name = modelID
			}
			models = append(models, CatalogModel{
				ID:               modelID,
				Name:             name,
				API:              strings.TrimSpace(rm.Provider.API),
				NPM:              strings.TrimSpace(rm.Provider.NPM),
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
		candidate.Models = models
		out[id] = candidate
	}
	if len(out) == 0 {
		return nil, NewAppError(ErrCodeCatalogUnavailable, "models.dev 响应中缺少可用目录数据", "", nil)
	}
	return out, nil
}

func cleanStringSlice(items []string) []string {
	if len(items) == 0 {
		return nil
	}
	out := make([]string, 0, len(items))
	for _, item := range items {
		if s := strings.TrimSpace(item); s != "" {
			out = append(out, s)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
