package desktop

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/config"
	"gopkg.in/yaml.v3"
)

type cachedLegacySources struct {
	raw  []byte
	file apiSourcesFile
}

func cloneSourcesFile(file apiSourcesFile) apiSourcesFile {
	out := apiSourcesFile{
		Version: file.Version,
		Legacy:  slices.Clone(file.Legacy),
	}
	if file.Sources != nil {
		out.Sources = make([]apiSourceRecord, len(file.Sources))
		for i, rec := range file.Sources {
			cp := rec
			if rec.Endpoints != nil {
				cp.Endpoints = make([]Endpoint, len(rec.Endpoints))
				for j, ep := range rec.Endpoints {
					epCopy := ep
					if ep.Models != nil {
						epCopy.Models = make([]endpointModel, len(ep.Models))
						for k, m := range ep.Models {
							mCopy := m
							mCopy.InputModalities = slices.Clone(m.InputModalities)
							epCopy.Models[k] = mCopy
						}
					}
					cp.Endpoints[j] = epCopy
				}
			}
			if rec.Bindings != nil {
				cp.Bindings = &managedConfigBinding{
					OpenAINames: slices.Clone(rec.Bindings.OpenAINames),
					ClaudeURLs:  slices.Clone(rec.Bindings.ClaudeURLs),
					GeminiURLs:  slices.Clone(rec.Bindings.GeminiURLs),
				}
			}
			out.Sources[i] = cp
		}
	}
	return out
}

type apiSourcesFile struct {
	Version int               `json:"version"`
	Sources []apiSourceRecord `json:"sources"`
	// Identify only unchanged v1 copies, even after the corresponding card is gone.
	Legacy []string `json:"legacy,omitempty"`
}

type managedConfigBinding struct {
	OpenAINames []string `json:"openaiNames,omitempty"`
	ClaudeURLs  []string `json:"claudeUrls,omitempty"`
	GeminiURLs  []string `json:"geminiUrls,omitempty"`
}

func (r *Runtime) sourcesPath() string { return filepath.Join(r.paths.Root, "sources.json") }

func (r *Runtime) sourceRecords() ([]apiSourceRecord, error) {
	r.editMu.Lock()
	defer r.editMu.Unlock()
	file, err := r.readSourcesLocked()
	return file.Sources, err
}

// readSourcesLocked decodes sources.json into its v2 in-memory view without
// writing to disk. Read-only operations must use this path so legacy v1 files
// are never implicitly mutated.
func (r *Runtime) readSourcesLocked() (apiSourcesFile, error) {
	file, _, err := r.decodeSourcesLocked()
	return file, err
}

// decodeConfigYAMLQuiet validates config.yaml via (*config.Config).UnmarshalYAML
// and the SDK's non-logging semantic validators without triggering ParseConfigBytes's
// logrus stderr warnings.
func decodeConfigYAMLQuiet(raw []byte) error {
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	var doc yaml.Node
	if err := dec.Decode(&doc); err != nil {
		return WrapAppError(ErrCodeConfigRead, "配置无法读取", "", nil, err)
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return NewAppError(ErrCodeConfigRead, "配置无法读取", "", nil)
	}
	for {
		var extra yaml.Node
		err := dec.Decode(&extra)
		if err == io.EOF {
			break
		}
		if err != nil {
			return WrapAppError(ErrCodeConfigRead, "配置无法读取", "", nil, err)
		}
	}
	var cfg config.Config
	// Mirror SDK validateStartupConfig defaults required by CredentialInFlight.Validate().
	cfg.CredentialInFlight.SnapshotInterval = "2s"
	cfg.CredentialInFlight.StaleAfter = "10s"
	cfg.CredentialInFlight.MaxPartBytes = 256 * 1024
	cfg.CredentialInFlight.MaxPartCount = 64
	cfg.CredentialInFlight.MaxRevisionBytes = 16 * 1024 * 1024
	cfg.CredentialInFlight.MaxAggregateGroups = 100000
	cfg.CredentialInFlight.MaxDetails = 10000
	cfg.CredentialInFlight.MaxStringBytes = 256
	cfg.CredentialInFlight.StagingRetention = "1m"

	if err := doc.Content[0].Decode(&cfg); err != nil {
		return WrapAppError(ErrCodeConfigRead, "配置无法读取", "", nil, err)
	}
	for _, entry := range cfg.TrustedProxies {
		if entry == "" || strings.TrimSpace(entry) != entry {
			return NewAppError(ErrCodeConfigRead, "配置无法读取", "", nil)
		}
		if net.ParseIP(entry) == nil {
			if _, _, err := net.ParseCIDR(entry); err != nil {
				return WrapAppError(ErrCodeConfigRead, "配置无法读取", "", nil, err)
			}
		}
	}
	cfg.CredentialConcurrency = cfg.CredentialConcurrency.WithDefaults()
	if err := cfg.CredentialInFlight.Validate(); err != nil {
		return WrapAppError(ErrCodeConfigRead, "配置无法读取", "", nil, err)
	}
	if err := cfg.ValidateCredentialWeights(); err != nil {
		return WrapAppError(ErrCodeConfigRead, "配置无法读取", "", nil, err)
	}
	if err := cfg.Codex.LiveMediaRelay.Validate(); err != nil {
		return WrapAppError(ErrCodeConfigRead, "配置无法读取", "", nil, err)
	}
	if err := cfg.Antigravity.Validate(); err != nil {
		return WrapAppError(ErrCodeConfigRead, "配置无法读取", "", nil, err)
	}
	if err := cfg.Meta.Validate(); err != nil {
		return WrapAppError(ErrCodeConfigRead, "配置无法读取", "", nil, err)
	}
	cfg.KVStore.ThoughtSignatureTTL = strings.TrimSpace(cfg.KVStore.ThoughtSignatureTTL)
	cfg.KVStore.SyncMode = strings.ToLower(strings.TrimSpace(cfg.KVStore.SyncMode))
	cfg.KVStore.SyncInterval = strings.TrimSpace(cfg.KVStore.SyncInterval)
	if err := cfg.KVStore.Validate(); err != nil {
		return WrapAppError(ErrCodeConfigRead, "配置无法读取", "", nil, err)
	}
	if secret := cfg.RemoteManagement.SecretKey; len(secret) > 72 && !strings.HasPrefix(secret, "$2") {
		return NewAppError(ErrCodeConfigRead, "配置无法读取", "", nil)
	}
	return nil
}

func (r *Runtime) decodeSourcesLocked() (apiSourcesFile, bool, error) {
	var file apiSourcesFile
	raw, err := os.ReadFile(r.sourcesPath())
	if os.IsNotExist(err) {
		r.legacySources = nil
		return apiSourcesFile{Version: 2, Sources: []apiSourceRecord{}}, false, nil
	}
	if err != nil {
		return file, false, WrapAppError(ErrCodeConfigRead, "读取 API 上游列表失败", "", map[string]string{"resource": "sources"}, err)
	}
	if r.legacySources != nil {
		if bytes.Equal(r.legacySources.raw, raw) {
			base, err := os.ReadFile(r.paths.Config)
			if err != nil {
				return file, false, err
			}
			if err := decodeConfigYAMLQuiet(base); err != nil {
				return file, false, err
			}
			return cloneSourcesFile(r.legacySources.file), true, nil
		}
		r.legacySources = nil
	}
	if err := json.Unmarshal(raw, &file); err != nil || file.Sources == nil || file.Version < 0 || file.Version > 2 {
		return file, false, NewAppError(ErrCodeConfigRead, "解析 API 上游列表失败，文件损坏或版本不支持", "", map[string]string{"resource": "sources"})
	}
	seen := map[string]bool{}
	for _, rec := range file.Sources {
		if rec.ID == "" || seen[rec.ID] || strings.TrimSpace(rec.APIKey) == "" || (file.Version == 2 && rec.Endpoints == nil) {
			return file, false, NewAppError(ErrCodeConfigRead, "解析 API 上游列表失败，来源记录无效", "", map[string]string{"resource": "sources"})
		}
		for _, e := range rec.Endpoints {
			if !e.valid() {
				return file, false, NewAppError(ErrCodeConfigRead, "解析 API 上游列表失败，来源端点无效", "", map[string]string{"resource": "sources"})
			}
		}
		seen[rec.ID] = true
	}
	if file.Version < 2 {
		base, err := os.ReadFile(r.paths.Config)
		if err != nil {
			return file, false, err
		}
		if err := decodeConfigYAMLQuiet(base); err != nil {
			return file, false, err
		}
		if err := file.upgrade(base); err != nil {
			return file, false, err
		}
		r.legacySources = &cachedLegacySources{
			raw:  bytes.Clone(raw),
			file: cloneSourcesFile(file),
		}
		return file, true, nil
	}
	return file, false, nil
}

// loadSourcesLocked decodes sources.json into its v2 in-memory view without
// writing to disk. Mutating callers persist via commitSourcesLocked, and
// reloadLocked persists a legacy v1 upgrade only after projection succeeds.
func (r *Runtime) loadSourcesLocked() (apiSourcesFile, error) {
	file, _, err := r.decodeSourcesLocked()
	return file, err
}

func (r *Runtime) saveSourcesLocked(file apiSourcesFile) error {
	data, err := json.MarshalIndent(file, "", "  ")
	if err != nil {
		return err
	}
	if err := writeAtomic(r.sourcesPath(), data); err != nil {
		return WrapAppError(ErrCodeConfigWrite, "保存 API 上游列表失败", "", nil, err)
	}
	r.legacySources = nil
	return nil
}

// Validate before the sole durable commit. If publishing the disposable copy
// fails, restore the exact previous source bytes while still holding editMu.
func (r *Runtime) commitSourcesLocked(file apiSourcesFile) error {
	data, _, err := r.project(file)
	if err != nil {
		return err
	}
	previous, err := os.ReadFile(r.sourcesPath())
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	prevCache := r.legacySources
	if err := r.saveSourcesLocked(file); err != nil {
		return err
	}
	if r.effectivePath != "" {
		if err := writeAtomic(r.effectivePath, data); err != nil {
			r.legacySources = prevCache
			if previous == nil {
				return errors.Join(err, os.Remove(r.sourcesPath()))
			}
			return errors.Join(err, writeAtomic(r.sourcesPath(), previous))
		}
	}
	return nil
}

type providerKey struct {
	Key string `yaml:"api-key"`
}

type providerEntry struct {
	Endpoint `yaml:",inline"`
	APIKey   string        `yaml:"api-key,omitempty"`
	Keys     []providerKey `yaml:"api-key-entries,omitempty"`
}

// Recognize only entries the v1 writer could fully represent. Hash the
// typed values so reformatting and comments do not change ownership.
func legacyEndpoint(family string, node *yaml.Node) (providerEntry, string) {
	var item providerEntry
	raw, err := yaml.Marshal(node)
	if err != nil {
		return item, ""
	}
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	dec.KnownFields(true)
	if dec.Decode(&item) != nil || item.BaseURL == "" || len(item.Models) == 0 {
		return item, ""
	}
	item.Family = family
	if !item.valid() || (family == "openai" && item.APIKey != "") ||
		(family != "openai" && (len(item.Keys) > 0 || item.Name != "")) {
		return item, ""
	}
	normalized, err := yaml.Marshal(item)
	if err != nil {
		return item, ""
	}
	return item, fmt.Sprintf("%s:%x", family, sha256.Sum256(normalized))
}

func (file *apiSourcesFile) upgrade(base []byte) error {
	root, err := readUpstreams(base)
	if err != nil {
		return err
	}
	type binding struct{ family, id, key string }
	owners := map[binding][]*apiSourceRecord{}
	for i := range file.Sources {
		rec := &file.Sources[i]
		b := rec.Bindings
		rec.Bindings = nil
		if len(rec.Endpoints) > 0 {
			continue
		}
		rec.Endpoints = []Endpoint{}
		if b == nil {
			continue
		}
		for family, ids := range map[string][]string{"openai": b.OpenAINames, "claude": b.ClaudeURLs, "gemini": b.GeminiURLs} {
			for _, id := range ids {
				k := binding{family, id, rec.APIKey}
				owners[k] = append(owners[k], rec)
			}
		}
	}
	for _, family := range []string{"openai", "claude", "gemini"} {
		list := yamlField(root, upstreamKeys[family])
		if list == nil {
			continue
		}
		matches := map[binding][]*yaml.Node{}
		var order []binding
		for _, node := range list.Content {
			var item providerEntry
			if node.Decode(&item) != nil {
				continue
			}
			k := binding{family, item.BaseURL, item.APIKey}
			if family == "openai" {
				if len(item.Keys) != 1 {
					continue
				}
				k = binding{family, item.Name, item.Keys[0].Key}
			}
			order = append(order, k)
			matches[k] = append(matches[k], node)
		}
		for _, k := range order {
			nodes := matches[k]
			if len(owners[k]) != 1 || len(nodes) != 1 {
				continue
			}
			item, fingerprint := legacyEndpoint(family, nodes[0])
			if fingerprint == "" {
				continue
			}
			rec := owners[k][0]
			rec.Endpoints = append(rec.Endpoints, item.Endpoint)
			file.Legacy = append(file.Legacy, fingerprint)
		}
	}
	file.Version = 2
	return nil
}
