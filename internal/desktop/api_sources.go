package desktop

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

const pageCustom = "custom"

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

type apiSourceRecord struct {
	ID         string                `json:"id"`
	Page       string                `json:"page"`
	TemplateID string                `json:"templateId,omitempty"`
	Label      string                `json:"label"`
	APIKey     string                `json:"apiKey"`
	BaseURL    string                `json:"baseUrl"`
	Protocol   string                `json:"protocol"`
	Endpoints  []Endpoint            `json:"endpoints"`
	Bindings   *managedConfigBinding `json:"bindings,omitempty"`
	UpdatedAt  string                `json:"updatedAt"`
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
		ModelCount: len(rec.modelIDs()),
		UpdatedAt:  rec.UpdatedAt,
	}
}

// APISources reads all managed cards in one snapshot, or filters to one page.
func (r *Runtime) APISources(page string) ([]APISource, error) {
	if page != "all" && !r.subscriptions().isAPISourcePage(page) {
		return []APISource{}, nil
	}
	records, err := r.sourceRecords()
	if err != nil {
		return nil, err
	}
	out := make([]APISource, 0, len(records))
	for _, rec := range records {
		if r.subscriptions().isAPISourcePage(rec.Page) && (page == "all" || rec.Page == page) {
			out = append(out, rec.toDTO())
		}
	}
	return out, nil
}

func (registry *Registry) isAPISourcePage(page string) bool {
	service := registry.byID[page]
	return page == pageCustom || service != nil && service.keyPlan != nil
}

func newSourceID() (string, error) {
	buf := make([]byte, 8)
	if _, err := rand.Read(buf); err != nil {
		return "", WrapAppError(ErrCodeConfigWrite, "生成来源 ID 失败", "", nil, err)
	}
	return "src_" + hex.EncodeToString(buf), nil
}

// ProviderTemplates returns filtered proxyable models.dev provider templates for the Custom page.
func (r *Runtime) ProviderTemplates(forceRefresh bool) ([]ProviderTemplate, error) {
	ctx, cancel := context.WithTimeout(context.Background(), modelsCatalogFetchTimeout)
	defer cancel()
	return r.catalog.Templates(ctx, forceRefresh)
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
	return r.paths.OutboundClient(customProbeTimeout)
}

func hostLabel(rawURL string) string {
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(parsed.Host)
}

func stripTrailingV1Beta(base string) string {
	trimmed := strings.TrimRight(base, "/")
	lower := strings.ToLower(trimmed)
	if strings.HasSuffix(lower, "/v1beta") {
		return strings.TrimRight(trimmed[:len(trimmed)-7], "/")
	}
	return trimmed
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

// Endpoint is one provider route, shared by catalog and probed sources.
type Endpoint struct {
	Family  string          `json:"family" yaml:"-"`
	Name    string          `json:"name,omitempty" yaml:"name,omitempty"`
	BaseURL string          `json:"baseUrl" yaml:"base-url"`
	Models  []endpointModel `json:"models" yaml:"models"`
}

type endpointModel struct {
	Name             string   `json:"name" yaml:"name"`
	Alias            string   `json:"alias" yaml:"alias"`
	DisplayName      string   `json:"displayName,omitempty" yaml:"display-name,omitempty"`
	MaxContextLength int      `json:"maxContextLength,omitempty" yaml:"max-context-length,omitempty"`
	InputModalities  []string `json:"inputModalities,omitempty" yaml:"input-modalities,omitempty"`
	IsCompat         bool     `json:"isCompat,omitempty" yaml:"is-compat,omitempty"`
}

func (e Endpoint) valid() bool {
	if upstreamKeys[e.Family] == "" || strings.TrimSpace(e.BaseURL) == "" || len(e.Models) == 0 || e.Family == "openai" && strings.TrimSpace(e.Name) == "" {
		return false
	}
	for _, m := range e.Models {
		if strings.TrimSpace(m.Name) == "" {
			return false
		}
	}
	return true
}

func (rec apiSourceRecord) modelIDs() []string {
	var ids []string
	for _, e := range rec.Endpoints {
		for _, m := range e.Models {
			ids = append(ids, m.Name)
		}
	}
	slices.Sort(ids)
	return slices.Compact(ids)
}

func (r *Runtime) AddTemplateSource(templateID, apiKey string) (APISource, error) {
	if strings.TrimSpace(templateID) == "" {
		return APISource{}, NewAppError(ErrCodeTemplateNotSelected, "未选择提供商模板", "", nil)
	}
	return r.putSource(apiSourceRecord{Page: pageCustom, TemplateID: strings.TrimSpace(templateID), APIKey: apiKey}, false)
}

func (r *Runtime) AddCustomSource(apiKey, rawBaseURL string) (APISource, error) {
	return r.putSource(apiSourceRecord{Page: pageCustom, BaseURL: rawBaseURL, APIKey: apiKey}, false)
}

func (r *Runtime) AddCatalogSource(page, apiKey string) (APISource, error) {
	if page == pageCustom {
		return APISource{}, NewAppError(ErrCodeUnsupportedProvider, "不支持的上游类型", "", nil)
	}
	return r.putSource(apiSourceRecord{Page: page, APIKey: apiKey}, false)
}

func (r *Runtime) RefreshAPISource(id string) (APISource, error) {
	records, err := r.sourceRecords()
	if err != nil {
		return APISource{}, err
	}
	i := findSourceIndex(records, strings.TrimSpace(id))
	if i < 0 {
		return APISource{}, NewAppError(ErrCodeNotFound, "来源不存在", "", map[string]string{"resource": "source"})
	}
	return r.putSource(records[i], true)
}

func (r *Runtime) putSource(rec apiSourceRecord, refresh bool) (APISource, error) {
	rec.APIKey = strings.TrimSpace(rec.APIKey)
	if rec.APIKey == "" {
		return APISource{}, NewAppError(ErrCodeEmptyAPIKey, "API Key 不能为空", "", nil)
	}
	if !refresh {
		id, err := newSourceID()
		if err != nil {
			return APISource{}, err
		}
		rec.ID = id
	}
	// Do network I/O outside the lock. Re-read the latest file before committing.
	if err := r.planSource(&rec, refresh); err != nil {
		return APISource{}, err
	}
	rec.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	r.editMu.Lock()
	defer r.editMu.Unlock()
	file, err := r.loadSourcesLocked()
	if err != nil {
		return APISource{}, err
	}
	if refresh {
		idx := findSourceIndex(file.Sources, rec.ID)
		if idx < 0 {
			return APISource{}, NewAppError(ErrCodeNotFound, "来源不存在", "", map[string]string{"resource": "source"})
		}
		file.Sources[idx] = rec
	} else {
		for _, existing := range file.Sources {
			if existing.Page != rec.Page || existing.APIKey != rec.APIKey {
				continue
			}
			if rec.Page != pageCustom || (rec.TemplateID != "" && existing.TemplateID == rec.TemplateID) {
				return APISource{}, NewAppError(ErrCodeDuplicateSource, "该账号已添加", "", map[string]string{"kind": "account"})
			}
			if rec.TemplateID == "" && existing.BaseURL == rec.BaseURL {
				return APISource{}, NewAppError(ErrCodeDuplicateSource, "该自定义 API 已添加", "", map[string]string{"kind": "custom"})
			}
		}
		file.Sources = append(file.Sources, rec)
	}
	if err := r.commitSourcesLocked(file); err != nil {
		return APISource{}, err
	}
	return rec.toDTO(), nil
}

func (r *Runtime) DeleteAPISource(id string) error {
	r.editMu.Lock()
	defer r.editMu.Unlock()
	file, err := r.loadSourcesLocked()
	if err != nil {
		return err
	}
	idx := findSourceIndex(file.Sources, strings.TrimSpace(id))
	if idx < 0 {
		return NewAppError(ErrCodeNotFound, "来源不存在", "", map[string]string{"resource": "source"})
	}
	file.Sources = slices.Delete(file.Sources, idx, idx+1)
	return r.commitSourcesLocked(file)
}

func (r *Runtime) planSource(rec *apiSourceRecord, refresh bool) error {
	ctx, cancel := context.WithTimeout(context.Background(), modelsCatalogFetchTimeout)
	defer cancel()
	var catalog CatalogProvider
	var probe CustomProbeResult
	var err error
	switch {
	case rec.Page != pageCustom:
		service := r.subscriptions().byID[rec.Page]
		if service == nil || service.keyPlan == nil {
			return NewAppError(ErrCodeUnsupportedProvider, "不支持的上游类型", "", nil)
		}
		catalog, err = r.catalog.Provider(ctx, service.catalogID, refresh)
		if err == nil && !refresh {
			err = service.keyPlan.ValidateKey(ctx, r.probeHTTPClient(), rec.APIKey, catalog)
		}
		rec.Label = MaskAPIKey(rec.APIKey)
	case rec.TemplateID != "":
		catalog, err = r.catalog.TemplateProvider(ctx, rec.TemplateID, refresh)
		if err == nil {
			probe, _, err = ProbeTemplateEndpoint(ctx, r.probeHTTPClient(), rec.APIKey, catalog)
		}
		rec.Label = templateDisplayName(catalog)
	default:
		hintAnthropic := !refresh && rec.Protocol == protocolAnthropic
		if hintAnthropic {
			probe, _, err = probeEndpointInternal(ctx, r.probeHTTPClient(), rec.APIKey, rec.BaseURL, true)
		} else {
			probe, err = ProbeCustomEndpoint(ctx, r.probeHTTPClient(), rec.APIKey, rec.BaseURL)
		}
		if strings.TrimSpace(rec.Label) == "" {
			rec.Label = hostLabel(probe.BaseURL)
		}
	}
	if err != nil {
		return err
	}
	if len(probe.Models) > 0 {
		// A successful probe owns routing. Only copy metadata for returned IDs.
		index := make(map[string]CatalogModel, len(catalog.Models))
		for _, m := range catalog.Models {
			index[m.ID] = m
		}
		catalog = CatalogProvider{API: probe.BaseURL, NPM: probe.Protocol}
		for _, id := range probe.Models {
			m := index[id]
			m.ID, m.NPM, m.API = id, "", ""
			catalog.Models = append(catalog.Models, m)
		}
	}
	rec.BaseURL = catalog.API
	rec.Endpoints = planEndpoints("akproxy-"+rec.Page+"-"+rec.ID, catalog)
	if len(rec.Endpoints) == 0 {
		return NewAppError(ErrCodeNoModelsDetected, "未探测到可用模型", "", nil)
	}
	rec.Protocol = rec.Endpoints[0].Family
	for _, e := range rec.Endpoints {
		if e.Family != rec.Protocol {
			rec.Protocol = protocolMulti
			break
		}
	}
	if rec.Protocol == "claude" {
		rec.Protocol = protocolAnthropic
	}
	return nil
}

func planEndpoints(name string, catalog CatalogProvider) []Endpoint {
	groups := map[string]*Endpoint{}
	for _, m := range catalog.Models {
		npm := strings.ToLower(strings.TrimSpace(m.NPM))
		if npm == "" {
			npm = strings.ToLower(catalog.NPM)
		}
		base := strings.TrimSpace(m.API)
		if base == "" {
			base = strings.TrimSpace(catalog.API)
		}
		base = strings.TrimRight(base, "/")
		family := protocolOpenAI
		switch {
		case strings.Contains(npm, "anthropic"):
			family, base = "claude", stripTrailingV1(base)
		case strings.Contains(npm, "google"):
			family, base = "gemini", stripTrailingV1Beta(base)
		}
		key := family + ":" + base
		e := groups[key]
		if e == nil {
			e = &Endpoint{Family: family, BaseURL: base}
			groups[key] = e
		}
		e.Models = append(e.Models, endpointModel{
			Name: m.ID, Alias: m.ID, DisplayName: m.Name, MaxContextLength: m.ContextLimit,
			InputModalities: m.InputModalities, IsCompat: family != protocolOpenAI,
		})
	}
	out := make([]Endpoint, 0, len(groups))
	n := 0
	for _, key := range slices.Sorted(maps.Keys(groups)) {
		e := groups[key]
		if e.Family == protocolOpenAI {
			n++
			e.Name = name
			if n > 1 {
				e.Name = fmt.Sprintf("%s-%d", name, n)
			}
		}
		out = append(out, *e)
	}
	return out
}
