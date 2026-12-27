package desktop

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/config"
)

const (
	pageOpenCodeGo  = "opencode-go"
	pageCommandCode = "commandcode"
	pageCustom      = "custom"

	sourcesFilename = "sources.json"
)

// APISource is the frontend-safe representation of an API-key upstream card.
// Plaintext API keys are never exposed in this struct.
type APISource struct {
	ID         string `json:"id"`
	Page       string `json:"page"`
	TemplateID string `json:"templateId,omitempty"`
	Label      string `json:"label"`
	KeyMask    string `json:"keyMask"`
	BaseURL    string `json:"baseUrl"`
	Protocol   string `json:"protocol"`
	ModelCount int    `json:"modelCount"`
	UpdatedAt  string `json:"updatedAt"`
}

type managedConfigBinding struct {
	OpenAINames []string `json:"openaiNames,omitempty"`
	ClaudeURLs  []string `json:"claudeUrls,omitempty"`
	GeminiURLs  []string `json:"geminiUrls,omitempty"`
}

type apiSourceRecord struct {
	ID         string               `json:"id"`
	Page       string               `json:"page"`
	TemplateID string               `json:"templateId,omitempty"`
	Label      string               `json:"label"`
	APIKey     string               `json:"apiKey"`
	BaseURL    string               `json:"baseUrl"`
	Protocol   string               `json:"protocol"`
	Models     []string             `json:"models"`
	Bindings   managedConfigBinding `json:"bindings"`
	UpdatedAt  string               `json:"updatedAt"`
}

type apiSourcesFile struct {
	Sources []apiSourceRecord `json:"sources"`
}

type configModelSpec struct {
	Name             string   `json:"name"`
	Alias            string   `json:"alias"`
	DisplayName      string   `json:"display-name,omitempty"`
	MaxContextLength int      `json:"max-context-length,omitempty"`
	IsCompat         bool     `json:"is-compat,omitempty"`
	InputModalities  []string `json:"input-modalities,omitempty"`
}

// MaskAPIKey returns a short masked representation of an API key safe for display.
func MaskAPIKey(key string) string {
	key = strings.TrimSpace(key)
	runes := []rune(key)
	n := len(runes)
	if n == 0 {
		return ""
	}
	if n <= 8 {
		if n <= 2 {
			return "••••"
		}
		return string(runes[:1]) + "••••" + string(runes[n-1:])
	}
	prefixLen := 4
	if strings.HasPrefix(key, "sk-") && n > 10 {
		prefixLen = 5
	}
	return string(runes[:prefixLen]) + "…" + string(runes[n-4:])
}

func (rec apiSourceRecord) toDTO() APISource {
	return APISource{
		ID:         rec.ID,
		Page:       rec.Page,
		TemplateID: rec.TemplateID,
		Label:      rec.displayText(rec.Label),
		KeyMask:    MaskAPIKey(rec.APIKey),
		BaseURL:    rec.displayBaseURL(),
		Protocol:   rec.Protocol,
		ModelCount: len(rec.Models),
		UpdatedAt:  rec.UpdatedAt,
	}
}

func (r *Runtime) sourcesPath() string {
	return filepath.Join(r.paths.Root, sourcesFilename)
}

func (r *Runtime) loadSourcesLocked() ([]apiSourceRecord, error) {
	data, err := os.ReadFile(r.sourcesPath())
	if err != nil {
		if os.IsNotExist(err) {
			return []apiSourceRecord{}, nil
		}
		return nil, fmt.Errorf("读取 API 上游列表失败: %w", err)
	}
	var file apiSourcesFile
	if err := json.Unmarshal(data, &file); err != nil {
		return nil, fmt.Errorf("解析 API 上游列表失败: %w", err)
	}
	if file.Sources == nil {
		return []apiSourceRecord{}, nil
	}
	return file.Sources, nil
}

func (r *Runtime) saveSourcesLocked(records []apiSourceRecord) error {
	if err := os.MkdirAll(filepath.Dir(r.sourcesPath()), 0o700); err != nil {
		return fmt.Errorf("创建数据目录失败: %w", err)
	}
	data, err := json.MarshalIndent(apiSourcesFile{Sources: records}, "", "  ")
	if err != nil {
		return fmt.Errorf("序列化 API 上游列表失败: %w", err)
	}
	tmp := r.sourcesPath() + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return fmt.Errorf("写入 API 上游列表失败: %w", err)
	}
	if err := os.Rename(tmp, r.sourcesPath()); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("保存 API 上游列表失败: %w", err)
	}
	return nil
}

// APISources reads all managed cards in one snapshot, or filters to one page.
func (r *Runtime) APISources(page string) ([]APISource, error) {
	if page != "all" && !isAPISourcePage(page) {
		return []APISource{}, nil
	}
	r.sourcesMu.Lock()
	records, err := r.loadSourcesLocked()
	r.sourcesMu.Unlock()
	if err != nil {
		return nil, err
	}
	out := make([]APISource, 0, len(records))
	for _, rec := range records {
		if isAPISourcePage(rec.Page) && (page == "all" || rec.Page == page) {
			out = append(out, rec.toDTO())
		}
	}
	return out, nil
}

func isAPISourcePage(page string) bool {
	return page == pageOpenCodeGo || page == pageCommandCode || page == pageCustom
}

func newSourceID() (string, error) {
	buf := make([]byte, 8)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("生成来源 ID 失败: %w", err)
	}
	return "src_" + hex.EncodeToString(buf), nil
}

// ProviderTemplates returns filtered proxyable models.dev provider templates for the Custom page.
func (r *Runtime) ProviderTemplates(forceRefresh bool) ([]ProviderTemplate, error) {
	ctx, cancel := context.WithTimeout(context.Background(), modelsCatalogFetchTimeout)
	defer cancel()
	return r.catalog.Templates(ctx, forceRefresh)
}

// AddTemplateSource adds a custom-page provider from a models.dev template using probe-first with catalog fallback.
func (r *Runtime) AddTemplateSource(templateID, apiKey string) (APISource, error) {
	templateID = strings.TrimSpace(templateID)
	if templateID == "" {
		return APISource{}, fmt.Errorf("未选择提供商模板")
	}
	apiKey = strings.TrimSpace(apiKey)
	if apiKey == "" {
		return APISource{}, fmt.Errorf("API Key 不能为空")
	}

	ctx, cancel := context.WithTimeout(context.Background(), modelsCatalogFetchTimeout)
	defer cancel()

	catalog, err := r.catalog.TemplateProvider(ctx, templateID, false)
	if err != nil {
		return APISource{}, err
	}

	probe, fallbackToCatalog, err := ProbeTemplateEndpoint(ctx, r.probeHTTPClient(), apiKey, catalog)
	if err != nil {
		return APISource{}, err
	}

	id, err := newSourceID()
	if err != nil {
		return APISource{}, err
	}

	r.sourcesMu.Lock()
	defer r.sourcesMu.Unlock()
	records, err := r.loadSourcesLocked()
	if err != nil {
		return APISource{}, err
	}
	for _, existing := range records {
		if existing.Page == pageCustom && existing.TemplateID == catalog.ID && existing.APIKey == apiKey {
			return APISource{}, fmt.Errorf("该账号已添加")
		}
	}

	var rec apiSourceRecord
	if fallbackToCatalog {
		rec = buildTemplateCatalogSourceRecord(id, apiKey, catalog)
		if err := r.applyCatalogSourceToConfig(nil, &rec, catalog); err != nil {
			return APISource{}, err
		}
	} else {
		rec = buildTemplateProbedSourceRecord(id, apiKey, catalog, probe)
		if err := r.applySourceToConfigWithMetadata(nil, &rec, catalogModelIndex(catalog)); err != nil {
			return APISource{}, err
		}
	}
	records = append(records, rec)
	if err := r.saveSourcesLocked(records); err != nil {
		return APISource{}, err
	}
	return rec.toDTO(), nil
}

// AddCustomSource normalizes Base URL, concurrently probes OpenAI & Anthropic, and registers the models.
func (r *Runtime) AddCustomSource(apiKey, rawBaseURL string) (APISource, error) {
	apiKey = strings.TrimSpace(apiKey)
	if apiKey == "" {
		return APISource{}, fmt.Errorf("API Key 不能为空")
	}
	ctx, cancel := context.WithTimeout(context.Background(), customProbeTimeout)
	defer cancel()

	probe, err := ProbeCustomEndpoint(ctx, r.probeHTTPClient(), apiKey, rawBaseURL)
	if err != nil {
		return APISource{}, err
	}

	id, err := newSourceID()
	if err != nil {
		return APISource{}, err
	}

	r.sourcesMu.Lock()
	defer r.sourcesMu.Unlock()
	records, err := r.loadSourcesLocked()
	if err != nil {
		return APISource{}, err
	}
	for _, existing := range records {
		if existing.Page == pageCustom && existing.APIKey == apiKey && existing.BaseURL == probe.BaseURL {
			return APISource{}, fmt.Errorf("该自定义 API 已添加")
		}
	}

	rec := buildCustomSourceRecord(id, apiKey, probe)
	if err := r.applySourceToConfig(nil, &rec); err != nil {
		return APISource{}, err
	}
	records = append(records, rec)
	if err := r.saveSourcesLocked(records); err != nil {
		return APISource{}, err
	}
	return rec.toDTO(), nil
}

// AddCatalogSource validates the API key, syncs models from models.dev, and registers the provider.
func (r *Runtime) AddCatalogSource(page, apiKey string) (APISource, error) {
	if page != pageOpenCodeGo && page != pageCommandCode {
		return APISource{}, fmt.Errorf("不支持的上游类型")
	}
	apiKey = strings.TrimSpace(apiKey)
	if apiKey == "" {
		return APISource{}, fmt.Errorf("API Key 不能为空")
	}

	ctx, cancel := context.WithTimeout(context.Background(), modelsCatalogFetchTimeout)
	defer cancel()

	catalog, err := r.catalog.Provider(ctx, page, false)
	if err != nil {
		return APISource{}, err
	}
	if err := r.validateCatalogKey(ctx, page, apiKey, catalog); err != nil {
		return APISource{}, err
	}

	id, err := newSourceID()
	if err != nil {
		return APISource{}, err
	}

	r.sourcesMu.Lock()
	defer r.sourcesMu.Unlock()
	records, err := r.loadSourcesLocked()
	if err != nil {
		return APISource{}, err
	}
	for _, existing := range records {
		if existing.Page == page && existing.APIKey == apiKey {
			return APISource{}, fmt.Errorf("该账号已添加")
		}
	}

	rec := buildCatalogSourceRecord(id, page, apiKey, catalog)
	if err := r.applyCatalogSourceToConfig(nil, &rec, catalog); err != nil {
		return APISource{}, err
	}
	records = append(records, rec)
	if err := r.saveSourcesLocked(records); err != nil {
		return APISource{}, err
	}
	return rec.toDTO(), nil
}

// RefreshAPISource re-probes a custom source or re-syncs models.dev for a catalog source.
func (r *Runtime) RefreshAPISource(id string) (APISource, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return APISource{}, fmt.Errorf("没有指定来源")
	}

	r.sourcesMu.Lock()
	records, err := r.loadSourcesLocked()
	if err != nil {
		r.sourcesMu.Unlock()
		return APISource{}, err
	}
	idx := -1
	for i, rec := range records {
		if rec.ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		r.sourcesMu.Unlock()
		return APISource{}, fmt.Errorf("来源不存在")
	}
	current := records[idx]
	r.sourcesMu.Unlock()

	if current.Page == pageCustom && current.TemplateID != "" {
		ctx, cancel := context.WithTimeout(context.Background(), modelsCatalogFetchTimeout)
		defer cancel()
		catalog, err := r.catalog.TemplateProvider(ctx, current.TemplateID, true)
		if err != nil {
			return APISource{}, err
		}
		probe, fallbackToCatalog, err := ProbeTemplateEndpoint(ctx, r.probeHTTPClient(), current.APIKey, catalog)
		if err != nil {
			return APISource{}, err
		}
		var updated apiSourceRecord
		if fallbackToCatalog {
			updated = buildTemplateCatalogSourceRecord(current.ID, current.APIKey, catalog)
		} else {
			updated = buildTemplateProbedSourceRecord(current.ID, current.APIKey, catalog, probe)
		}

		r.sourcesMu.Lock()
		defer r.sourcesMu.Unlock()
		records, err = r.loadSourcesLocked()
		if err != nil {
			return APISource{}, err
		}
		idx = findSourceIndex(records, id)
		if idx < 0 {
			return APISource{}, fmt.Errorf("来源不存在")
		}
		prev := records[idx]
		if fallbackToCatalog {
			if err := r.applyCatalogSourceToConfig(&prev, &updated, catalog); err != nil {
				return APISource{}, err
			}
		} else {
			if err := r.applySourceToConfigWithMetadata(&prev, &updated, catalogModelIndex(catalog)); err != nil {
				return APISource{}, err
			}
		}
		records[idx] = updated
		if err := r.saveSourcesLocked(records); err != nil {
			return APISource{}, err
		}
		return updated.toDTO(), nil
	}

	if current.Page == pageCustom {
		ctx, cancel := context.WithTimeout(context.Background(), customProbeTimeout)
		defer cancel()
		probe, err := ProbeCustomEndpoint(ctx, r.probeHTTPClient(), current.APIKey, current.BaseURL)
		if err != nil {
			return APISource{}, err
		}
		updated := buildCustomSourceRecord(current.ID, current.APIKey, probe)

		r.sourcesMu.Lock()
		defer r.sourcesMu.Unlock()
		records, err = r.loadSourcesLocked()
		if err != nil {
			return APISource{}, err
		}
		idx = findSourceIndex(records, id)
		if idx < 0 {
			return APISource{}, fmt.Errorf("来源不存在")
		}
		prev := records[idx]
		if err := r.applySourceToConfig(&prev, &updated); err != nil {
			return APISource{}, err
		}
		records[idx] = updated
		if err := r.saveSourcesLocked(records); err != nil {
			return APISource{}, err
		}
		return updated.toDTO(), nil
	}

	ctx, cancel := context.WithTimeout(context.Background(), modelsCatalogFetchTimeout)
	defer cancel()
	catalog, err := r.catalog.Provider(ctx, current.Page, true)
	if err != nil {
		return APISource{}, err
	}
	updated := buildCatalogSourceRecord(current.ID, current.Page, current.APIKey, catalog)

	r.sourcesMu.Lock()
	defer r.sourcesMu.Unlock()
	records, err = r.loadSourcesLocked()
	if err != nil {
		return APISource{}, err
	}
	idx = findSourceIndex(records, id)
	if idx < 0 {
		return APISource{}, fmt.Errorf("来源不存在")
	}
	prev := records[idx]
	if err := r.applyCatalogSourceToConfig(&prev, &updated, catalog); err != nil {
		return APISource{}, err
	}
	records[idx] = updated
	if err := r.saveSourcesLocked(records); err != nil {
		return APISource{}, err
	}
	return updated.toDTO(), nil
}

// DeleteAPISource removes one managed source and cleans only its managed entries from config.yaml.
func (r *Runtime) DeleteAPISource(id string) error {
	id = strings.TrimSpace(id)
	if id == "" {
		return fmt.Errorf("没有指定来源")
	}
	r.sourcesMu.Lock()
	defer r.sourcesMu.Unlock()
	records, err := r.loadSourcesLocked()
	if err != nil {
		return err
	}
	idx := findSourceIndex(records, id)
	if idx < 0 {
		return fmt.Errorf("来源不存在")
	}
	target := records[idx]
	if err := r.edit(func(cfg *config.Config) error {
		removeManagedConfigEntries(cfg, target)
		cfg.AuthDir = r.paths.Auth
		return nil
	}); err != nil {
		return err
	}
	records = append(records[:idx], records[idx+1:]...)
	return r.saveSourcesLocked(records)
}

func findSourceIndex(records []apiSourceRecord, id string) int {
	for i, rec := range records {
		if rec.ID == id {
			return i
		}
	}
	return -1
}

func (r *Runtime) probeHTTPClient() *http.Client {
	if r.httpClient != nil {
		return r.httpClient
	}
	return &http.Client{Timeout: customProbeTimeout}
}

func (r *Runtime) validateCatalogKey(ctx context.Context, page, apiKey string, catalog CatalogProvider) error {
	if r.validateKeyFn != nil {
		return r.validateKeyFn(ctx, page, apiKey, catalog)
	}
	switch page {
	case pageOpenCodeGo:
		_, statusCode, err := doOpenCodeGoUsageRequest(ctx, openCodeGoUsageURL, apiKey)
		if err == nil {
			return nil
		}
		if statusCode == http.StatusUnauthorized || statusCode == http.StatusForbidden {
			return fmt.Errorf("API Key 无效或无权限（HTTP %d）", statusCode)
		}
		// Fallback to models endpoint if usage endpoint returned 404/5xx.
		if catalog.API != "" {
			attempt := probeOpenAIModels(ctx, r.probeHTTPClient(), catalog.API, apiKey)
			if attempt.err == nil {
				return nil
			}
			if attempt.statusCode == http.StatusUnauthorized || attempt.statusCode == http.StatusForbidden {
				return fmt.Errorf("API Key 无效或无权限（HTTP %d）", attempt.statusCode)
			}
		}
		return fmt.Errorf("校验 OpenCode Go API Key 失败，请检查密钥与网络")

	case pageCommandCode:
		_, statusCode, err := doCommandCodeRequest(ctx, commandCodeCreditsURL, apiKey)
		if err == nil {
			return nil
		}
		if statusCode == http.StatusUnauthorized || statusCode == http.StatusForbidden {
			return fmt.Errorf("API Key 无效或无权限（HTTP %d）", statusCode)
		}
		if catalog.API != "" {
			req, reqErr := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(catalog.API, "/")+"/models", nil)
			if reqErr == nil {
				req.Header.Set("Authorization", "Bearer "+apiKey)
				req.Header.Set("User-Agent", commandCodeUserAgent)
				req.Header.Set("Accept", "application/json")
				attempt := executeModelsProbe(r.probeHTTPClient(), req, protocolOpenAI, catalog.API)
				if attempt.err == nil {
					return nil
				}
				if attempt.statusCode == http.StatusUnauthorized || attempt.statusCode == http.StatusForbidden {
					return fmt.Errorf("API Key 无效或无权限（HTTP %d）", attempt.statusCode)
				}
			}
		}
		return fmt.Errorf("校验 Command Code Goat API Key 失败，请检查密钥与网络")
	default:
		return fmt.Errorf("不支持的上游类型")
	}
}

func buildCustomSourceRecord(id, apiKey string, probe CustomProbeResult) apiSourceRecord {
	label := hostLabel(probe.BaseURL)
	if label == "" {
		label = MaskAPIKey(apiKey)
	}
	rec := apiSourceRecord{
		ID:        id,
		Page:      pageCustom,
		Label:     label,
		APIKey:    apiKey,
		BaseURL:   probe.BaseURL,
		Protocol:  probe.Protocol,
		Models:    slices.Clone(probe.Models),
		UpdatedAt: time.Now().UTC().Format(time.RFC3339),
	}
	if probe.Protocol == protocolAnthropic {
		rec.Bindings = managedConfigBinding{
			ClaudeURLs: []string{probe.BaseURL},
		}
	} else {
		rec.Bindings = managedConfigBinding{
			OpenAINames: []string{"akproxy-custom-" + id},
		}
	}
	return rec
}

func hostLabel(rawURL string) string {
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(parsed.Host)
}

type catalogModelBuckets struct {
	openAIByBase    map[string][]CatalogModel
	anthropicByBase map[string][]CatalogModel
	geminiByBase    map[string][]CatalogModel
	allModelIDs     []string
}

func partitionCatalogModels(catalog CatalogProvider) catalogModelBuckets {
	buckets := catalogModelBuckets{
		openAIByBase:    map[string][]CatalogModel{},
		anthropicByBase: map[string][]CatalogModel{},
		geminiByBase:    map[string][]CatalogModel{},
		allModelIDs:     make([]string, 0, len(catalog.Models)),
	}
	defaultAPI := strings.TrimRight(strings.TrimSpace(catalog.API), "/")
	for _, m := range catalog.Models {
		buckets.allModelIDs = append(buckets.allModelIDs, m.ID)
		npm := strings.ToLower(strings.TrimSpace(m.NPM))
		if npm == "" {
			npm = strings.ToLower(strings.TrimSpace(catalog.NPM))
		}
		api := strings.TrimRight(strings.TrimSpace(m.API), "/")
		if api == "" {
			api = defaultAPI
		}
		switch {
		case strings.Contains(npm, "anthropic"):
			base := stripTrailingV1(api)
			buckets.anthropicByBase[base] = append(buckets.anthropicByBase[base], m)
		case strings.Contains(npm, "google"):
			base := stripTrailingV1Beta(api)
			buckets.geminiByBase[base] = append(buckets.geminiByBase[base], m)
		default:
			buckets.openAIByBase[api] = append(buckets.openAIByBase[api], m)
		}
	}
	slices.Sort(buckets.allModelIDs)
	buckets.allModelIDs = slices.Compact(buckets.allModelIDs)
	return buckets
}

func stripTrailingV1Beta(base string) string {
	trimmed := strings.TrimRight(base, "/")
	lower := strings.ToLower(trimmed)
	if strings.HasSuffix(lower, "/v1beta") {
		return strings.TrimRight(trimmed[:len(trimmed)-7], "/")
	}
	return trimmed
}

func buildCatalogSourceRecord(id, page, apiKey string, catalog CatalogProvider) apiSourceRecord {
	buckets := partitionCatalogModels(catalog)
	openAINames := make([]string, 0, len(buckets.openAIByBase))
	openAIBases := sortedKeys(buckets.openAIByBase)
	for i := range openAIBases {
		name := fmt.Sprintf("akproxy-%s-%s", page, id)
		if i > 0 {
			name = fmt.Sprintf("%s-%d", name, i+1)
		}
		openAINames = append(openAINames, name)
	}
	claudeURLs := sortedKeys(buckets.anthropicByBase)
	geminiURLs := sortedKeys(buckets.geminiByBase)

	protoCount := 0
	proto := protocolOpenAI
	if len(openAIBases) > 0 {
		protoCount++
		proto = protocolOpenAI
	}
	if len(claudeURLs) > 0 {
		protoCount++
		if protoCount == 1 {
			proto = protocolAnthropic
		}
	}
	if len(geminiURLs) > 0 {
		protoCount++
	}
	if protoCount > 1 {
		proto = protocolMulti
	}

	return apiSourceRecord{
		ID:       id,
		Page:     page,
		Label:    MaskAPIKey(apiKey),
		APIKey:   apiKey,
		BaseURL:  catalog.API,
		Protocol: proto,
		Models:   buckets.allModelIDs,
		Bindings: managedConfigBinding{
			OpenAINames: openAINames,
			ClaudeURLs:  claudeURLs,
			GeminiURLs:  geminiURLs,
		},
		UpdatedAt: time.Now().UTC().Format(time.RFC3339),
	}
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

func templateDisplayName(catalog CatalogProvider) string {
	if name := strings.TrimSpace(catalog.Name); name != "" {
		return name
	}
	if host := hostLabel(catalog.API); host != "" {
		return host
	}
	return catalog.ID
}

func catalogModelIndex(catalog CatalogProvider) map[string]CatalogModel {
	if len(catalog.Models) == 0 {
		return nil
	}
	index := make(map[string]CatalogModel, len(catalog.Models))
	for _, m := range catalog.Models {
		index[m.ID] = m
	}
	return index
}

func buildTemplateProbedSourceRecord(id, apiKey string, catalog CatalogProvider, probe CustomProbeResult) apiSourceRecord {
	rec := buildCustomSourceRecord(id, apiKey, probe)
	rec.TemplateID = catalog.ID
	rec.Label = templateDisplayName(catalog)
	return rec
}

func buildTemplateCatalogSourceRecord(id, apiKey string, catalog CatalogProvider) apiSourceRecord {
	rec := buildCatalogSourceRecord(id, pageCustom, apiKey, catalog)
	rec.TemplateID = catalog.ID
	rec.Label = templateDisplayName(catalog)
	return rec
}

func (r *Runtime) applySourceToConfig(prev, next *apiSourceRecord) error {
	return r.applySourceToConfigWithMetadata(prev, next, nil)
}

func (r *Runtime) applySourceToConfigWithMetadata(prev, next *apiSourceRecord, metadata map[string]CatalogModel) error {
	return r.edit(func(cfg *config.Config) error {
		if prev != nil {
			removeManagedConfigEntries(cfg, *prev)
		}
		if next != nil {
			if next.Protocol == protocolAnthropic {
				entry := config.ClaudeKey{
					APIKey:  next.APIKey,
					BaseURL: next.BaseURL,
				}
				specs := make([]configModelSpec, 0, len(next.Models))
				for _, id := range next.Models {
					spec := configModelSpec{Name: id, Alias: id, IsCompat: true}
					if m, ok := metadata[id]; ok {
						spec.DisplayName = m.Name
						spec.MaxContextLength = m.ContextLimit
						spec.InputModalities = slices.Clone(m.InputModalities)
					}
					specs = append(specs, spec)
				}
				if err := assignModelsJSON(&entry.Models, specs); err != nil {
					return err
				}
				cfg.ClaudeKey = append(cfg.ClaudeKey, entry)
			} else {
				models := make([]config.OpenAICompatibilityModel, 0, len(next.Models))
				for _, id := range next.Models {
					item := config.OpenAICompatibilityModel{Name: id, Alias: id}
					if m, ok := metadata[id]; ok {
						item.DisplayName = m.Name
						item.MaxContextLength = m.ContextLimit
						item.InputModalities = slices.Clone(m.InputModalities)
					}
					models = append(models, item)
				}
				name := "akproxy-custom-" + next.ID
				if len(next.Bindings.OpenAINames) > 0 {
					name = next.Bindings.OpenAINames[0]
				}
				cfg.OpenAICompatibility = append(cfg.OpenAICompatibility, config.OpenAICompatibility{
					Name:    name,
					BaseURL: next.BaseURL,
					APIKeyEntries: []config.OpenAICompatibilityAPIKey{
						{APIKey: next.APIKey},
					},
					Models: models,
				})
			}
		}
		cfg.AuthDir = r.paths.Auth
		return nil
	})
}

func (r *Runtime) applyCatalogSourceToConfig(prev, next *apiSourceRecord, catalog CatalogProvider) error {
	buckets := partitionCatalogModels(catalog)
	openAIBases := sortedKeys(buckets.openAIByBase)
	claudeBases := sortedKeys(buckets.anthropicByBase)
	geminiBases := sortedKeys(buckets.geminiByBase)

	return r.edit(func(cfg *config.Config) error {
		if prev != nil {
			removeManagedConfigEntries(cfg, *prev)
		}
		if next != nil {
			for i, base := range openAIBases {
				name := next.Bindings.OpenAINames[i]
				catModels := buckets.openAIByBase[base]
				models := make([]config.OpenAICompatibilityModel, 0, len(catModels))
				for _, m := range catModels {
					models = append(models, config.OpenAICompatibilityModel{
						Name:             m.ID,
						Alias:            m.ID,
						DisplayName:      m.Name,
						MaxContextLength: m.ContextLimit,
						InputModalities:  slices.Clone(m.InputModalities),
					})
				}
				cfg.OpenAICompatibility = append(cfg.OpenAICompatibility, config.OpenAICompatibility{
					Name:    name,
					BaseURL: base,
					APIKeyEntries: []config.OpenAICompatibilityAPIKey{
						{APIKey: next.APIKey},
					},
					Models: models,
				})
			}

			for _, base := range claudeBases {
				catModels := buckets.anthropicByBase[base]
				entry := config.ClaudeKey{
					APIKey:  next.APIKey,
					BaseURL: base,
				}
				specs := make([]configModelSpec, 0, len(catModels))
				for _, m := range catModels {
					specs = append(specs, configModelSpec{
						Name:             m.ID,
						Alias:            m.ID,
						DisplayName:      m.Name,
						MaxContextLength: m.ContextLimit,
						IsCompat:         true,
					})
				}
				if err := assignModelsJSON(&entry.Models, specs); err != nil {
					return err
				}
				cfg.ClaudeKey = append(cfg.ClaudeKey, entry)
			}

			for _, base := range geminiBases {
				catModels := buckets.geminiByBase[base]
				entry := config.GeminiKey{
					APIKey:  next.APIKey,
					BaseURL: base,
				}
				specs := make([]configModelSpec, 0, len(catModels))
				for _, m := range catModels {
					specs = append(specs, configModelSpec{
						Name:             m.ID,
						Alias:            m.ID,
						DisplayName:      m.Name,
						MaxContextLength: m.ContextLimit,
						IsCompat:         true,
					})
				}
				if err := assignModelsJSON(&entry.Models, specs); err != nil {
					return err
				}
				cfg.GeminiKey = append(cfg.GeminiKey, entry)
			}
		}
		cfg.AuthDir = r.paths.Auth
		return nil
	})
}

func assignModelsJSON(dst any, specs []configModelSpec) error {
	data, err := json.Marshal(specs)
	if err != nil {
		return fmt.Errorf("编码模型配置失败: %w", err)
	}
	if err := json.Unmarshal(data, dst); err != nil {
		return fmt.Errorf("写入模型配置失败: %w", err)
	}
	return nil
}

func removeManagedConfigEntries(cfg *config.Config, rec apiSourceRecord) {
	if len(rec.Bindings.OpenAINames) > 0 {
		drop := make(map[string]bool, len(rec.Bindings.OpenAINames))
		for _, n := range rec.Bindings.OpenAINames {
			drop[n] = true
		}
		kept := cfg.OpenAICompatibility[:0]
		for _, item := range cfg.OpenAICompatibility {
			if drop[item.Name] {
				continue
			}
			kept = append(kept, item)
		}
		cfg.OpenAICompatibility = kept
	}

	if len(rec.Bindings.ClaudeURLs) > 0 {
		drop := make(map[string]bool, len(rec.Bindings.ClaudeURLs))
		for _, u := range rec.Bindings.ClaudeURLs {
			drop[u] = true
		}
		kept := cfg.ClaudeKey[:0]
		for _, item := range cfg.ClaudeKey {
			if item.APIKey == rec.APIKey && drop[item.BaseURL] {
				continue
			}
			kept = append(kept, item)
		}
		cfg.ClaudeKey = kept
	}

	if len(rec.Bindings.GeminiURLs) > 0 {
		drop := make(map[string]bool, len(rec.Bindings.GeminiURLs))
		for _, u := range rec.Bindings.GeminiURLs {
			drop[u] = true
		}
		kept := cfg.GeminiKey[:0]
		for _, item := range cfg.GeminiKey {
			if item.APIKey == rec.APIKey && drop[item.BaseURL] {
				continue
			}
			kept = append(kept, item)
		}
		cfg.GeminiKey = kept
	}
}
